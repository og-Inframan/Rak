package web

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// The live view of a build (docs/plans/live-build.md, R2): beside the
// build's events, its live feed (what the builder does now, in the
// customer's words: store.Activity), how long a step takes here, and
// whether the live app may be shown in RAK's page.

// liveTail is how many of a feed's lines a first read of it gets.
const liveTail = 30

// buildPace is how long a step of the project's plan takes, from what its
// steps took: StepSeconds is their average (0 where none has been built
// yet), and StepStartedAt when the step being built began (nil where it
// has not, or the build builds no step).
type buildPace struct {
	StepSeconds   int        `json:"step_seconds,omitempty"`
	StepStartedAt *time.Time `json:"step_started_at,omitempty"`
	// Typical says StepSeconds is how long first steps usually take across
	// RAK, for a project's first step, which has none of its own before it.
	Typical bool `json:"typical,omitempty"`
}

// liveView is what handleBuildEvents answers beside the build's events.
type liveView struct {
	Activity []store.Activity `json:"activity"`
	Pace     buildPace        `json:"pace"`
	// LiveURL is the project's live address, "" before its first version;
	// LiveFrame says the app there lets RAK's page show it.
	LiveURL   string `json:"live_url"`
	LiveFrame bool   `json:"live_frame"`
}

// liveViewOf is a build's live view. A feed or a pace that cannot be read
// now is left out: the build's events are what the answer is about.
func (s *Server) liveViewOf(r *http.Request, pr store.Project, b store.Build) (liveView, bool) {
	ctx := r.Context()
	v := liveView{Activity: []store.Activity{}, LiveURL: pr.LiveURL}
	if acts, ok := s.store.(store.ActivityStore); ok {
		var after int64
		if q := r.URL.Query().Get("activity_after"); q != "" {
			n, err := strconv.ParseInt(q, 10, 64)
			if err != nil || n < 0 {
				return v, false
			}
			after = n
		}
		lines, err := acts.Activity(ctx, b.ID, after, liveTail)
		if err != nil {
			s.log.Warn("a build's live feed could not be read", "build", b.ID, "error", err.Error())
		} else {
			v.Activity = lines
		}
	}
	if b.Status == store.BuildQueued || b.Status == store.BuildRunning {
		p, err := s.paceOf(ctx, b)
		if err != nil {
			s.log.Warn("a build's pace could not be read", "build", b.ID, "error", err.Error())
		}
		v.Pace = p
	}
	if pr.LiveURL != "" {
		v.LiveFrame = s.frames.allowed(pr.LiveURL, requestOrigin(r))
	}
	return v, true
}

// paceSamples is how many of the newest steps built make the average.
const paceSamples = 6

// paceOf is how long the project's steps took, and when the build's step
// began. What the project's builds before this one took is kept a while
// (paceCache): only the build's own spans are read again at each look.
func (s *Server) paceOf(ctx context.Context, b store.Build) (buildPace, error) {
	var p buildPace
	took, err := s.paces.before(b, func() ([]time.Duration, error) { return s.spansBefore(ctx, b) })
	if err != nil {
		return p, err
	}
	own, start, err := s.stepSpans(ctx, b)
	if err != nil {
		return p, err
	}
	p.StepStartedAt = start
	took = append(append([]time.Duration{}, took...), own...)
	if len(took) > paceSamples {
		took = took[len(took)-paceSamples:]
	}
	if len(took) > 0 {
		var sum time.Duration
		for _, d := range took {
			sum += d
		}
		p.StepSeconds = int((sum / time.Duration(len(took))).Seconds())
	}
	if p.StepSeconds == 0 && p.StepStartedAt != nil && b.Kind == store.BuildInitial {
		// The project's first step: how long first steps take across RAK.
		if typical := s.paces.firstStep(ctx, s.store); typical > 0 {
			p.StepSeconds, p.Typical = int(typical.Seconds()), true
		}
	}
	return p, nil
}

// spansBefore is how long each step the project's builds before b put live
// took, oldest first.
func (s *Server) spansBefore(ctx context.Context, b store.Build) ([]time.Duration, error) {
	builds, err := s.store.BuildsOf(ctx, b.ProjectID)
	if err != nil {
		return nil, err
	}
	sort.Slice(builds, func(i, j int) bool { return builds[i].CreatedAt.Before(builds[j].CreatedAt) })
	var took []time.Duration
	for _, bb := range builds {
		if bb.ID == b.ID || !bb.CreatedAt.Before(b.CreatedAt) {
			continue
		}
		spans, _, err := s.stepSpans(ctx, bb)
		if err != nil {
			return nil, err
		}
		took = append(took, spans...)
	}
	return took, nil
}

// paceRecheck is how long what a project's earlier builds took is kept
// before it is read again: every viewer polls every few seconds, and it
// changes only as builds end. firstStepRecheck is how long RAK's typical
// first step is kept, and firstStepSamples how many of the newest first
// steps make it (at least firstStepLeast, else there is none).
const (
	paceRecheck      = 30 * time.Second
	firstStepRecheck = 10 * time.Minute
	firstStepSamples = 20
	firstStepLeast   = 3
)

// paceCache keeps, a while, what the builds before a build took, by the
// build; and RAK's typical first step.
type paceCache struct {
	now  func() time.Time
	mu   sync.Mutex
	seen map[string]paceEntry
	// first is RAK's typical first step, and firstAt when it was read.
	first   time.Duration
	firstAt time.Time
}

type paceEntry struct {
	took []time.Duration
	at   time.Time
}

func newPaceCache(now func() time.Time) *paceCache {
	return &paceCache{now: now, seen: map[string]paceEntry{}}
}

// before is what the builds before b took, as last read, or read now where
// that is old.
func (c *paceCache) before(b store.Build, read func() ([]time.Duration, error)) ([]time.Duration, error) {
	now := c.now()
	c.mu.Lock()
	e, ok := c.seen[b.ID]
	c.mu.Unlock()
	if ok && now.Sub(e.at) < paceRecheck {
		return e.took, nil
	}
	took, err := read()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seen) > 1000 {
		for k, e := range c.seen {
			if now.Sub(e.at) >= paceRecheck {
				delete(c.seen, k)
			}
		}
	}
	c.seen[b.ID] = paceEntry{took: took, at: now}
	return took, nil
}

// firstStep is how long RAK's first steps usually take: the median of the
// newest, read once every firstStepRecheck; 0 where too few have been
// built, or the store keeps no such times.
func (c *paceCache) firstStep(ctx context.Context, st store.Store) time.Duration {
	ps, ok := st.(store.PaceStore)
	if !ok {
		return 0
	}
	now := c.now()
	c.mu.Lock()
	if !c.firstAt.IsZero() && now.Sub(c.firstAt) < firstStepRecheck {
		d := c.first
		c.mu.Unlock()
		return d
	}
	c.mu.Unlock()
	times, err := ps.FirstStepTimes(ctx, firstStepSamples)
	if err != nil {
		return 0
	}
	var d time.Duration
	if len(times) >= firstStepLeast {
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		d = times[len(times)/2]
	}
	c.mu.Lock()
	c.first, c.firstAt = d, now
	c.mu.Unlock()
	return d
}

// stepSpans is how long each step a build put live took, and when its step
// now (the one it builds, for a build not ended) began. A step begins as
// its build does; a first build's, once the customer chose its design (its
// go stage's line); a steps run's next, as the one before went live.
func (s *Server) stepSpans(ctx context.Context, b store.Build) ([]time.Duration, *time.Time, error) {
	builds := b.Kind == store.BuildInitial || b.Kind == store.BuildStep || b.Kind == store.BuildSteps
	if !builds || b.ChangeID != "" || b.SpecID == "" || b.StartedAt == nil {
		return nil, nil, nil
	}
	start := *b.StartedAt
	var live []time.Time
	if b.Kind == store.BuildInitial || b.Kind == store.BuildSteps {
		events, err := s.store.BuildEvents(ctx, b.ID, 0)
		if err != nil {
			return nil, nil, err
		}
		waited := false
		for _, ev := range events {
			switch {
			case ev.Stage == store.StageGo && strings.HasPrefix(ev.Message, "Wrote "):
				start, waited = ev.At, false
			case ev.Stage == store.StageGo:
				// A background build waits here for a design: its step
				// begins only once one is chosen.
				waited = true
			case b.Kind == store.BuildSteps && strings.Contains(ev.Message, " is live at ") &&
				!strings.HasPrefix(ev.Message, "The change"):
				live = append(live, ev.At)
			}
		}
		if waited {
			return nil, nil, nil
		}
	}
	var spans []time.Duration
	from := start
	for _, at := range live {
		if d := at.Sub(from); d > 0 {
			spans = append(spans, d)
		}
		from = at
	}
	switch b.Status {
	case store.BuildSucceeded:
		if b.Kind != store.BuildSteps && b.FinishedAt != nil {
			if d := b.FinishedAt.Sub(start); d > 0 {
				spans = append(spans, d)
			}
		}
		return spans, nil, nil
	case store.BuildQueued, store.BuildRunning:
		return spans, &from, nil
	}
	return spans, nil, nil
}

// requestOrigin is RAK's own origin as the browser asking reaches it: the
// web's nginx passes on the host and scheme it was asked at.
func requestOrigin(r *http.Request) string {
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	scheme := r.Header.Get("X-Forwarded-Proto")
	if scheme == "" {
		scheme = "https"
	}
	host, _, _ = strings.Cut(host, ",")
	scheme, _, _ = strings.Cut(scheme, ",")
	return strings.ToLower(strings.TrimSpace(scheme) + "://" + strings.TrimSpace(host))
}

// frameRecheck is how long whether an app may be framed is kept.
const frameRecheck = 10 * time.Minute

// frameChecks keeps, by app and origin, whether the app lets a page of the
// origin frame it: read from its home page's headers, in the background,
// once every frameRecheck at most. Until it is known it is no.
type frameChecks struct {
	client *http.Client
	now    func() time.Time
	mu     sync.Mutex
	seen   map[string]frameCheck
}

type frameCheck struct {
	ok       bool
	at       time.Time
	checking bool
}

func newFrameChecks(client *http.Client, now func() time.Time) *frameChecks {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	// A redirect's headers are not the page's.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &frameChecks{client: &c, now: now, seen: map[string]frameCheck{}}
}

// allowed says whether the app at live lets origin frame it, as last read.
func (c *frameChecks) allowed(live, origin string) bool {
	key := live + " " + origin
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.seen[key]
	if ok && (ch.checking || c.now().Sub(ch.at) < frameRecheck) {
		return ch.ok
	}
	ch.checking = true
	c.seen[key] = ch
	go c.check(key, live, origin)
	return ch.ok
}

func (c *frameChecks) check(key, live, origin string) {
	ok := false
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, live, nil); err == nil {
		req.Header.Set("User-Agent", "rak-preview")
		if resp, err := c.client.Do(req); err == nil {
			resp.Body.Close()
			ok = resp.StatusCode < 400 && frameAllowed(resp.Header, origin)
		}
	}
	c.mu.Lock()
	c.seen[key] = frameCheck{ok: ok, at: c.now()}
	c.mu.Unlock()
}

// frameAllowed says whether a page with these headers may be framed by a
// page of origin: by its Content-Security-Policy's frame-ancestors where it
// has one (every policy that names it must allow origin), else by its
// X-Frame-Options, as browsers read them.
func frameAllowed(h http.Header, origin string) bool {
	named := false
	for _, policy := range h.Values("Content-Security-Policy") {
		for _, one := range strings.Split(policy, ",") {
			for _, directive := range strings.Split(one, ";") {
				fields := strings.Fields(strings.TrimSpace(directive))
				if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
					continue
				}
				named = true
				if !ancestorAllowed(fields[1:], origin) {
					return false
				}
			}
		}
	}
	if named {
		return true
	}
	switch strings.ToUpper(strings.TrimSpace(h.Get("X-Frame-Options"))) {
	case "DENY", "SAMEORIGIN":
		return false
	}
	return true
}

// ancestorAllowed says whether frame-ancestors' sources allow origin.
func ancestorAllowed(sources []string, origin string) bool {
	o, err := url.Parse(origin)
	if err != nil || o.Host == "" {
		return false
	}
	for _, src := range sources {
		src = strings.ToLower(strings.TrimSpace(src))
		switch {
		case src == "*":
			return true
		case src == o.Scheme+":":
			return true
		case strings.HasPrefix(src, "'"):
			// 'self' is the app's own origin, never RAK's; 'none' is none.
			continue
		}
		u, err := url.Parse(src)
		if err != nil || u.Host == "" {
			continue
		}
		if u.Scheme != "" && u.Scheme != o.Scheme {
			continue
		}
		host := u.Host
		if suffix, ok := strings.CutPrefix(host, "*."); ok {
			if strings.HasSuffix(o.Host, "."+suffix) {
				return true
			}
			continue
		}
		if host == o.Host {
			return true
		}
	}
	return false
}
