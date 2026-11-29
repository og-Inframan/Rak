package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// Shot is a picture to take: a page, its viewport in CSS pixels, its scale,
// and the JPEG's quality.
type Shot struct {
	HTML    string
	Width   int
	Height  int
	Scale   float64
	Quality int
}

// documentURL is the address the page is given: a name no resolver knows
// (.invalid), so nothing relative to it is anything, and the page has an
// origin of its own.
const documentURL = "https://design.shots.invalid/"

// documentPolicy is the page's own Content-Security-Policy, beside script
// being off in its tab: it runs nothing, frames nothing, connects nowhere
// and sends no form.
const documentPolicy = "script-src 'none'; object-src 'none'; frame-src 'none'; child-src 'none'; worker-src 'none'; " +
	"connect-src 'none'; form-action 'none'; base-uri 'none'"

// allowedTypes are what a page's resources may be for: its styles, its fonts
// and its pictures. A script, a frame, a fetch, a beacon or a prefetch is
// refused, whatever its address.
var allowedTypes = map[network.ResourceType]bool{
	network.ResourceTypeStylesheet: true,
	network.ResourceTypeFont:       true,
	network.ResourceTypeImage:      true,
}

// Renderer takes pictures of pages in one headless Chromium, each page in a
// browser context of its own (its own cookies, cache and storage), gone
// once its picture is taken.
type Renderer struct {
	// ExecPath is Chromium's (headless-shell's) binary.
	ExecPath string
	// Fetcher answers every request a page makes.
	Fetcher Fetcher
	// Timeout is the most one picture may take (20 s).
	Timeout time.Duration
	// StartTimeout is the most Chromium may take to start (2 minutes): on a
	// node just made, with the CPU the pod shares, it took over 30 s.
	StartTimeout time.Duration
	// LoadWait is how long a page's load is waited for (12 s); what has not
	// loaded by then is not in the picture.
	LoadWait time.Duration
	// MaxRequests and MaxBytes bound one page's resources (200 and 32 MiB).
	MaxRequests int
	MaxBytes    int64
	Logger      *slog.Logger

	mu       sync.Mutex
	alloc    context.CancelFunc
	browser  context.Context
	cancelBr context.CancelFunc
	lost     <-chan struct{}
	dataDir  string
}

func (r *Renderer) defaults() {
	if r.Timeout <= 0 {
		r.Timeout = 20 * time.Second
	}
	if r.StartTimeout <= 0 {
		r.StartTimeout = 2 * time.Minute
	}
	if r.LoadWait <= 0 {
		r.LoadWait = 12 * time.Second
	}
	if r.MaxRequests <= 0 {
		r.MaxRequests = 200
	}
	if r.MaxBytes <= 0 {
		r.MaxBytes = 32 << 20
	}
	if r.Logger == nil {
		r.Logger = slog.New(slog.DiscardHandler)
	}
}

// Start starts Chromium, and is called again by Render where it has stopped.
func (r *Renderer) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.startLocked(ctx)
}

func (r *Renderer) startLocked(ctx context.Context) error {
	r.defaults()
	r.stopLocked()
	dir, err := os.MkdirTemp("", "shots-chromium-")
	if err != nil {
		return fmt.Errorf("shots: a directory for Chromium: %w", err)
	}
	opts := []chromedp.ExecAllocatorOption{
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Headless,
		// A container has no user namespaces for Chromium's sandbox. A page
		// runs no script (its tab has script off), and reaches nothing of
		// the network itself: every request is paused and answered by the
		// fetcher.
		chromedp.NoSandbox,
		chromedp.DisableGPU,
		chromedp.UserDataDir(dir),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-component-update", true),
		chromedp.Flag("disable-default-apps", true),
		chromedp.Flag("disable-domain-reliability", true),
		chromedp.Flag("disable-extensions", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("disable-breakpad", true),
		chromedp.Flag("disable-client-side-phishing-detection", true),
		chromedp.Flag("disable-features", "Translate,OptimizationHints,MediaRouter,InterestFeedContentSuggestions,AutofillServerCommunication"),
		chromedp.Flag("metrics-recording-only", true),
		chromedp.Flag("no-pings", true),
		chromedp.Flag("mute-audio", true),
		chromedp.Flag("hide-scrollbars", true),
		chromedp.Flag("force-color-profile", "srgb"),
		chromedp.Flag("font-render-hinting", "none"),
		chromedp.Flag("password-store", "basic"),
		chromedp.Flag("use-mock-keychain", true),
		// Nothing of Chromium reaches the network by itself: a proxy that
		// never answers, used for loopback too, and a resolver that finds no
		// name. What a page asks for is the fetcher's to answer (Fetch).
		chromedp.Flag("proxy-server", "http://127.0.0.1:9"),
		chromedp.Flag("proxy-bypass-list", "<-loopback>"),
		chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND"),
	}
	if r.ExecPath != "" {
		opts = append(opts, chromedp.ExecPath(r.ExecPath))
	}
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	browser, cancel := chromedp.NewContext(allocCtx, chromedp.WithLogf(func(string, ...any) {}),
		chromedp.WithErrorf(func(f string, v ...any) { r.Logger.Debug("chromium: " + fmt.Sprintf(f, v...)) }))
	start, stop := context.WithTimeout(ctx, r.StartTimeout)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- chromedp.Do(browser) }()
	select {
	case err = <-done:
	case <-start.Done():
		err = start.Err()
	}
	if err != nil {
		cancel()
		allocCancel()
		_ = os.RemoveAll(dir)
		return fmt.Errorf("shots: Chromium did not start: %w", err)
	}
	r.alloc, r.browser, r.cancelBr, r.dataDir = allocCancel, browser, cancel, dir
	if c := chromedp.FromContext(browser); c != nil && c.Browser != nil {
		r.lost = c.Browser.LostConnection
	}
	return nil
}

// Stop stops Chromium.
func (r *Renderer) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopLocked()
}

func (r *Renderer) stopLocked() {
	if r.cancelBr != nil {
		r.cancelBr()
	}
	if r.alloc != nil {
		r.alloc()
	}
	if r.dataDir != "" {
		_ = os.RemoveAll(r.dataDir)
	}
	r.alloc, r.browser, r.cancelBr, r.lost, r.dataDir = nil, nil, nil, nil, ""
}

// Ready says Chromium is running.
func (r *Renderer) Ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.aliveLocked()
}

func (r *Renderer) aliveLocked() bool {
	if r.browser == nil || r.browser.Err() != nil {
		return false
	}
	if r.lost != nil {
		select {
		case <-r.lost:
			return false
		default:
		}
	}
	return true
}

// browserContext is Chromium's context, Chromium started again where it has
// stopped.
func (r *Renderer) browserContext(ctx context.Context) (context.Context, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.aliveLocked() {
		return r.browser, nil
	}
	r.Logger.Warn("shots: Chromium is not running; starting it again")
	if err := r.startLocked(ctx); err != nil {
		return nil, err
	}
	return r.browser, nil
}

// Render takes the picture: s.HTML at s.Width by s.Height CSS pixels, at
// s.Scale, as a JPEG of s.Quality, once its styles, fonts and pictures have
// loaded or LoadWait has passed.
func (r *Renderer) Render(ctx context.Context, s Shot) ([]byte, error) {
	r.mu.Lock()
	r.defaults()
	r.mu.Unlock()
	started := time.Now()
	browser, err := r.browserContext(ctx)
	if err != nil {
		return nil, err
	}
	tab, closeTab := chromedp.NewContext(browser, chromedp.WithNewBrowserContext())
	defer closeTab()
	// The render's deadline is the caller's or Timeout, whichever comes
	// first; a context derived from the tab's keeps the tab's chromedp
	// values.
	tctx, cancel := context.WithTimeout(tab, r.Timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()

	p := &pageLoad{r: r, ctx: tctx, html: s.HTML, loaded: make(chan struct{})}
	if err := chromedp.Listen(tctx, p.on); err != nil {
		return nil, r.failed(tctx, err)
	}
	if _, err := chromedp.Call(tctx, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true}); err != nil {
		return nil, r.failed(tctx, err)
	}
	if _, err := chromedp.Call(tctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
		Width: int64(s.Width), Height: int64(s.Height), DeviceScaleFactor: s.Scale, Mobile: true,
	}); err != nil {
		return nil, r.failed(tctx, err)
	}
	if _, err := chromedp.Call(tctx, page.Enable, page.EnableParams{}); err != nil {
		return nil, r.failed(tctx, err)
	}
	if _, err := chromedp.Call(tctx, fetch.Enable, fetch.EnableParams{
		Patterns: []*fetch.RequestPattern{{URLPattern: "*", RequestStage: fetch.RequestStageRequest}},
	}); err != nil {
		return nil, r.failed(tctx, err)
	}
	if _, err := chromedp.Call(tctx, page.Navigate, page.NavigateParams{URL: documentURL}); err != nil {
		return nil, r.failed(tctx, err)
	}
	// Its load (its styles and pictures), then quiet (what its styles asked
	// for: fonts, backgrounds), then its fonts, each within its bounds and
	// the render's.
	deadline, _ := tctx.Deadline()
	shootBy := deadline.Add(-2 * time.Second)
	loadBy := time.Now().Add(r.LoadWait)
	if loadBy.After(shootBy) {
		loadBy = shootBy
	}
	select {
	case <-p.loaded:
	case <-time.After(time.Until(loadBy)):
		r.Logger.Info("shots: a page did not load in time; taking it as it is")
	case <-tctx.Done():
		return nil, r.failed(tctx, tctx.Err())
	}
	p.quiet(shootBy)
	p.fonts(shootBy)
	if !p.served.Load() {
		return nil, errors.New("shots: the page was not loaded")
	}
	quality := int64(s.Quality)
	shot, err := chromedp.Call(tctx, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format: page.CaptureScreenshotFormatJpeg, Quality: &quality, FromSurface: ptr(true), CaptureBeyondViewport: ptr(false),
	})
	if err != nil {
		return nil, r.failed(tctx, err)
	}
	r.Logger.Info("shots: a picture taken", "requests", p.requests.Load(), "refused", p.refused.Load(),
		"bytes", len(shot.Data), "ms", time.Since(started).Milliseconds())
	return shot.Data, nil
}

func ptr[T any](v T) *T { return &v }

// failed is err as Render says it: the render's own deadline said so.
func (r *Renderer) failed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("shots: the picture took too long: %w", context.DeadlineExceeded)
	}
	return fmt.Errorf("shots: %w", err)
}

// pageLoad is one page as it loads: its requests answered, its load event.
type pageLoad struct {
	r    *Renderer
	ctx  context.Context
	html string

	loaded     chan struct{}
	loadOnce   sync.Once
	served     atomic.Bool
	requests   atomic.Int64
	refused    atomic.Int64
	bytes      atomic.Int64
	inflight   atomic.Int64
	lastChange atomic.Int64 // UnixNano
}

// on is Chromium's events of the tab: called on the loop that reads them,
// so it hands each paused request to a goroutine of its own.
func (p *pageLoad) on(ev any) {
	switch e := ev.(type) {
	case *fetch.EventRequestPaused:
		p.inflight.Add(1)
		p.lastChange.Store(time.Now().UnixNano())
		go p.answer(e)
	case *page.EventLoadEventFired:
		p.loadOnce.Do(func() { close(p.loaded) })
	}
}

// answer answers one paused request: the page itself, once; a data: address
// as Chromium reads it; a style, a font or a picture through the fetcher;
// anything else refused.
func (p *pageLoad) answer(e *fetch.EventRequestPaused) {
	defer func() {
		p.inflight.Add(-1)
		p.lastChange.Store(time.Now().UnixNano())
	}()
	req := e.Request
	if req == nil {
		return
	}
	rawURL := req.URL + req.URLFragment
	if e.ResourceType == network.ResourceTypeDocument {
		if rawURL == documentURL && p.served.CompareAndSwap(false, true) {
			p.fulfill(e.RequestID, http.StatusOK, http.Header{
				"Content-Type":            {"text/html; charset=utf-8"},
				"Content-Security-Policy": {documentPolicy},
			}, []byte(p.html))
			return
		}
		p.refuse(e.RequestID, network.ErrorReasonBlockedByClient)
		return
	}
	if strings.HasPrefix(req.URL, "data:") {
		// Read by Chromium alone: nothing goes over the network.
		_, _ = chromedp.Call(p.ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: e.RequestID})
		return
	}
	if !allowedTypes[e.ResourceType] {
		p.refuse(e.RequestID, network.ErrorReasonBlockedByClient)
		return
	}
	if n := p.requests.Add(1); n > int64(p.r.MaxRequests) {
		p.refuse(e.RequestID, network.ErrorReasonBlockedByClient)
		return
	}
	u, err := url.Parse(req.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		p.refuse(e.RequestID, network.ErrorReasonBlockedByClient)
		return
	}
	header := http.Header{}
	for k, v := range req.Headers {
		if s, ok := v.(string); ok {
			header.Set(k, s)
		}
	}
	fctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
	defer cancel()
	res, err := p.r.Fetcher.Fetch(fctx, req.Method, req.URL, header)
	if err != nil {
		p.r.Logger.Info("shots: a resource refused", "host", u.Hostname(), "type", string(e.ResourceType), "why", err.Error())
		p.refuse(e.RequestID, network.ErrorReasonAccessDenied)
		return
	}
	if p.bytes.Add(int64(len(res.Body))) > p.r.MaxBytes {
		p.refuse(e.RequestID, network.ErrorReasonBlockedByClient)
		return
	}
	p.fulfill(e.RequestID, res.Status, res.Header, res.Body)
}

func (p *pageLoad) fulfill(id fetch.RequestID, status int, h http.Header, body []byte) {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var headers []*fetch.HeaderEntry
	for _, k := range keys {
		for _, v := range h[k] {
			headers = append(headers, &fetch.HeaderEntry{Name: k, Value: v})
		}
	}
	if status < 100 || status > 599 {
		status = http.StatusBadGateway
	}
	_, _ = chromedp.Call(p.ctx, fetch.FulfillRequest, fetch.FulfillRequestParams{
		RequestID: id, ResponseCode: int64(status), ResponseHeaders: headers, Body: body,
	})
}

func (p *pageLoad) refuse(id fetch.RequestID, why network.ErrorReason) {
	p.refused.Add(1)
	_, _ = chromedp.Call(p.ctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: id, ErrorReason: why})
}

// quiet waits until no request has been in flight for 250 ms, or until by.
func (p *pageLoad) quiet(by time.Time) {
	const settle = 250 * time.Millisecond
	t := time.NewTicker(25 * time.Millisecond)
	defer t.Stop()
	for time.Now().Before(by) {
		if p.inflight.Load() == 0 && time.Since(time.Unix(0, p.lastChange.Load())) >= settle {
			return
		}
		select {
		case <-p.ctx.Done():
			return
		case <-t.C:
		}
	}
}

// fonts waits for the page's fonts to be ready, or until by (3 s at most).
// The page's own script is off; DevTools' evaluation is Chromium's, not the
// page's.
func (p *pageLoad) fonts(by time.Time) {
	wait := time.Until(by)
	if wait > 3*time.Second {
		wait = 3 * time.Second
	}
	if wait <= 0 {
		return
	}
	fctx, cancel := context.WithTimeout(p.ctx, wait)
	defer cancel()
	_, _ = chromedp.Call(fctx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: "document.fonts.ready.then(() => true)", AwaitPromise: ptr(true), ReturnByValue: ptr(true),
	})
}
