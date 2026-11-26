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
// began.
func (s *Server) paceOf(ctx context.Context, b store.Build) (buildPace, error) {
	var p buildPace
	builds, err := s.store.BuildsOf(ctx, b.ProjectID)
	if err != nil {
		return p, err
	}
	sort.Slice(builds, func(i, j int) bool { return builds[i].CreatedAt.Before(builds[j].CreatedAt) })
	var took []time.Duration
	for _, bb := range builds {
		if bb.ID == b.ID {
			bb = b
		}
		spans, start, err := s.stepSpans(ctx, bb)
		if err != nil {
			return p, err
		}
		took = append(took, spans...)
		if bb.ID == b.ID {
			p.StepStartedAt = start
		}
	}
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
	return p, nil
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
