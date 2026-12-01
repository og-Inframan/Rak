package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Built with RAK (docs/plans/live-build/R5.md): RAK's gallery of what it has
// built, for every visitor. Every live app of an owner on a plan whose apps
// are shown (plans.Plan.Gallery: Free) is in it, newest first, unless RAK's
// staff hid it; and every live app RAK's staff featured, whatever its owner's
// plan, before the rest. A hide wins over a feature. Nothing of its owner is
// said.
//
// The gallery is read once a minute in each process, however many visitors
// ask, and each design's page once until it is pushed out: RAK's database has
// few connections, and the gallery adds no read per visitor. A card shows the
// app's design, never the app itself: a Free app sleeps when nobody visits,
// and a gallery of live frames would wake every one.

const (
	// galleryPage is how many apps a page of the gallery holds.
	galleryPage = 24
	// galleryTTL is how long a read of the gallery is kept.
	galleryTTL = time.Minute
	// galleryRetry is how long a read that failed is waited out before the
	// next is tried: a database in trouble is not asked once per visitor.
	galleryRetry = 10 * time.Second
	// galleryReadTimeout bounds a read, whichever visitor's request it is
	// made for.
	galleryReadTimeout = 10 * time.Second
	// galleryPreviews is how many designs' pages are kept at once.
	galleryPreviews = 256
	// galleryLineMax is the longest an app's line may be, in characters.
	galleryLineMax = 140
)

// GalleryCSP is the policy a gallery card's design is served under. It runs
// no script, sends no form, frames nothing, connects nowhere and loads
// nothing but what a design may use (mcpserver's checkDesignHTML): its own
// <style>, Google Fonts' stylesheets and fonts, and its pictures, inline
// (data:) or Unsplash's photos. It is framed by RAK's own page alone, and its
// document is sandboxed: it has no origin of its own, so it reaches nothing
// of RAK's.
const GalleryCSP = "sandbox; default-src 'none'; script-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com; " +
	"font-src https://fonts.gstatic.com; img-src data: https://images.unsplash.com; form-action 'none'; base-uri 'none'; " +
	"frame-ancestors 'self'"

// galleryItem is one app as the gallery says it: nothing of its owner.
type galleryItem struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	// Description is what the app is, in a line: its plan's summary's first
	// sentence.
	Description string    `json:"description"`
	LiveURL     string    `json:"live_url"`
	LiveAt      time.Time `json:"live_at"`
	// HasPreview says its design is served at /api/showcase/{slug}/preview.
	HasPreview bool `json:"has_preview"`
	// Featured says RAK's staff featured it: it comes before the rest.
	Featured bool `json:"featured"`
}

// galleryEntry is an item and where its design is, which is not said.
type galleryEntry struct {
	item      galleryItem
	projectID string
	specID    string
	messageID int64
}

// gallery keeps the gallery's read and its designs' pages.
type gallery struct {
	st   store.Gallery // nil for a store without one
	data store.Store
	now  func() time.Time
	log  *slog.Logger

	mu       sync.Mutex
	entries  []galleryEntry
	bySlug   map[string]int
	read     bool
	readAt   time.Time
	failedAt time.Time
	failure  error

	pmu      sync.Mutex
	previews map[string]*galleryPreview
}

// galleryPreview is a design's page, read or being read.
type galleryPreview struct {
	done chan struct{} // closed once read
	html string
	err  error
	used time.Time
}

func newGallery(st store.Store, now func() time.Time, log *slog.Logger) *gallery {
	g := &gallery{data: st, now: now, log: log, previews: map[string]*galleryPreview{}}
	g.st, _ = st.(store.Gallery)
	if g.st == nil {
		log.Warn("the store keeps no gallery: Built with RAK answers that it cannot be read")
	}
	return g
}

var (
	errNoGallery     = errors.New("web: the store keeps no gallery")
	errNotInGallery  = errors.New("web: no such app in the gallery")
	errGalleryCursor = errors.New("web: the gallery's cursor could not be read")
)

// list is the gallery, featured first and then newest first: the one kept, or read again once it is
// a minute old. Visitors who ask while it is read wait for that one read.
// A read that fails keeps the one before (said in the log), or fails each
// visitor for galleryRetry without asking the database again.
func (g *gallery) list(ctx context.Context) ([]galleryEntry, map[string]int, error) {
	if g.st == nil {
		return nil, nil, errNoGallery
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if age := now.Sub(g.readAt); g.read && age >= 0 && age < galleryTTL {
		return g.entries, g.bySlug, nil
	}
	if since := now.Sub(g.failedAt); !g.failedAt.IsZero() && since >= 0 && since < galleryRetry {
		if g.read {
			return g.entries, g.bySlug, nil
		}
		return nil, nil, g.failure
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), galleryReadTimeout)
	defer cancel()
	rows, err := g.st.GalleryProjects(rctx)
	if err != nil {
		g.failedAt, g.failure = now, err
		g.log.Warn("the gallery could not be read", "error", err.Error(), "kept", g.read)
		if g.read {
			return g.entries, g.bySlug, nil
		}
		return nil, nil, err
	}
	g.entries, g.bySlug = galleryEntries(rows, now)
	g.read, g.readAt, g.failedAt, g.failure = true, now, time.Time{}, nil
	return g.entries, g.bySlug, nil
}

// forget has the next visitor read the gallery again: a staff member's hide
// or feature is shown in this process at once (another's within galleryTTL).
func (g *gallery) forget() {
	g.mu.Lock()
	g.readAt, g.failedAt, g.failure = time.Time{}, time.Time{}, nil
	g.mu.Unlock()
}

// galleryShows says whether a project is in the gallery at now: shown by the
// store's rule (live, not hidden, featured or its owner's plan's apps shown)
// at an address a browser opens.
func galleryShows(p store.GalleryProject, now time.Time) bool {
	return p.Shown(now) && webAddress(p.LiveURL)
}

// webAddress says whether v is an http(s) address with a host.
func webAddress(v string) bool {
	u, err := url.Parse(v)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

// galleryEntries is what of rows the gallery shows, featured first and then
// newest live first, and where each slug is.
func galleryEntries(rows []store.GalleryProject, now time.Time) ([]galleryEntry, map[string]int) {
	out := []galleryEntry{}
	for _, p := range rows {
		if !galleryShows(p, now) {
			continue
		}
		out = append(out, galleryEntry{
			item: galleryItem{
				Slug: p.Slug, Name: p.Name, Description: oneLine(p.Summary), LiveURL: p.LiveURL,
				LiveAt: p.LiveAt.UTC(), HasPreview: p.HasDesign, Featured: p.Featured(),
			},
			projectID: p.ProjectID, specID: p.SpecID, messageID: p.DesignMessageID,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return galleryBefore(out[i].item, out[j].item) })
	bySlug := make(map[string]int, len(out))
	for i, e := range out {
		bySlug[e.item.Slug] = i
	}
	return out, bySlug
}

// galleryBefore is the gallery's order: featured first, then newest live
// first, then by slug.
func galleryBefore(a, b galleryItem) bool {
	if a.Featured != b.Featured {
		return a.Featured
	}
	at, bt := a.LiveAt.UnixMicro(), b.LiveAt.UnixMicro()
	if at != bt {
		return at > bt
	}
	return a.Slug < b.Slug
}

// oneLine is a summary's first sentence, cut to galleryLineMax characters at
// a word: what an app is, in a line. A sentence ends where a full stop (or !
// or ?) is followed by a capital, so "e.g. cakes" is read through.
func oneLine(summary string) string {
	s := strings.Join(strings.Fields(summary), " ")
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '.' && c != '!' && c != '?' {
			continue
		}
		if i+2 < len(s) && s[i+1] == ' ' {
			if r, _ := utf8.DecodeRuneInString(s[i+2:]); unicode.IsUpper(r) {
				s = s[:i+1]
				break
			}
		}
	}
	if utf8.RuneCountInString(s) <= galleryLineMax {
		return s
	}
	cut := string([]rune(s)[:galleryLineMax])
	if i := strings.LastIndex(cut, " "); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:-–—") + "…"
}

// galleryCursor is where a page of the gallery ends: whether the last app is
// featured, its live time and its slug, so the next page starts after it even
// where the gallery was read again between the two. A featured one's is
// written "f" first; a cursor from before features reads as not featured.
type galleryCursor struct {
	featured bool
	micro    int64
	slug     string
}

func cursorOf(it galleryItem) galleryCursor {
	return galleryCursor{featured: it.Featured, micro: it.LiveAt.UnixMicro(), slug: it.Slug}
}

func (c galleryCursor) String() string {
	v := strconv.FormatInt(c.micro, 10) + "." + c.slug
	if c.featured {
		v = "f" + v
	}
	return base64.RawURLEncoding.EncodeToString([]byte(v))
}

func parseGalleryCursor(v string) (galleryCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		return galleryCursor{}, errGalleryCursor
	}
	s, featured := strings.CutPrefix(string(raw), "f")
	micro, slug, ok := strings.Cut(s, ".")
	n, err := strconv.ParseInt(micro, 10, 64)
	if !ok || err != nil || slug == "" {
		return galleryCursor{}, errGalleryCursor
	}
	return galleryCursor{featured: featured, micro: n, slug: slug}, nil
}

// after says whether an app comes after the cursor in the gallery's order.
func (c galleryCursor) after(it galleryItem) bool {
	if it.Featured != c.featured {
		return c.featured
	}
	if at := it.LiveAt.UnixMicro(); at != c.micro {
		return at < c.micro
	}
	return it.Slug > c.slug
}

// preview is a design's page in the gallery: the app's chosen design, read
// once for every visitor until it is pushed out by others.
func (g *gallery) preview(ctx context.Context, slug string) (string, error) {
	entries, bySlug, err := g.list(ctx)
	if err != nil {
		return "", err
	}
	i, ok := bySlug[slug]
	if !ok || !entries[i].item.HasPreview {
		return "", errNotInGallery
	}
	e := entries[i]
	key := e.specID + "/" + strconv.FormatInt(e.messageID, 10)

	g.pmu.Lock()
	p, found := g.previews[key]
	if found {
		p.used = g.now()
		g.pmu.Unlock()
		select {
		case <-p.done:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return p.html, p.err
	}
	p = &galleryPreview{done: make(chan struct{}), used: g.now()}
	g.previews[key] = p
	g.pmu.Unlock()

	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), galleryReadTimeout)
	p.html, p.err = g.readPreview(rctx, e)
	cancel()
	if p.err == nil && p.html == "" {
		p.err = errNotInGallery
	}
	close(p.done)

	g.pmu.Lock()
	if p.err != nil {
		delete(g.previews, key) // not kept: the next visitor asks again
	} else {
		g.trimPreviews()
	}
	g.pmu.Unlock()
	return p.html, p.err
}

// readPreview is the design the app was built with: its card's page, or the
// spec's own copy where it names no card.
func (g *gallery) readPreview(ctx context.Context, e galleryEntry) (string, error) {
	if e.messageID > 0 {
		html, err := g.data.DesignHTML(ctx, e.projectID, e.messageID)
		if err == nil && html != "" {
			return html, nil
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
	}
	if e.specID == "" {
		return "", nil
	}
	spec, err := g.data.Spec(ctx, e.specID)
	if err != nil {
		return "", err
	}
	if spec.Design == nil {
		return "", nil
	}
	return spec.Design.HTML, nil
}

// trimPreviews pushes out the designs used longest ago, past galleryPreviews.
// The caller holds pmu.
func (g *gallery) trimPreviews() {
	for len(g.previews) > galleryPreviews {
		var oldest string
		var at time.Time
		for k, p := range g.previews {
			select {
			case <-p.done:
			default:
				continue // being read
			}
			if oldest == "" || p.used.Before(at) {
				oldest, at = k, p.used
			}
		}
		if oldest == "" {
			return
		}
		delete(g.previews, oldest)
	}
}

// ---- Routes ----

func (s *Server) showcaseRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/showcase", s.handleGallery)
	m.HandleFunc("GET /api/showcase/{slug}/preview", s.handleGalleryPreview)
	m.Handle("GET /api/admin/gallery", s.admin(s.handleAdminGallery))
	m.Handle("POST /api/admin/projects/{projectId}/gallery", s.admin(s.handleAdminGalleryHide))
	m.Handle("POST /api/admin/projects/{projectId}/gallery/featured", s.admin(s.handleAdminGalleryFeature))
}

// handleGallery is a page of the gallery, for anyone: up to 24 apps (limit
// for fewer), after cursor; next is the cursor of the page after, null at the
// end.
func (s *Server) handleGallery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := galleryPage
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "A page of the gallery holds 1 to 24 apps.")
			return
		}
		limit = min(n, galleryPage)
	}
	var after *galleryCursor
	if v := q.Get("cursor"); v != "" {
		c, err := parseGalleryCursor(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_cursor", "That page of the gallery could not be found. Start again from the first.")
			return
		}
		after = &c
	}
	entries, _, err := s.gallery.list(r.Context())
	if err != nil {
		// Said in the log where it was read, once, not for every visitor.
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK’s gallery couldn’t be read. Try again in a moment.")
		return
	}
	start := 0
	if after != nil {
		start = sort.Search(len(entries), func(i int) bool { return after.after(entries[i].item) })
	}
	end := min(start+limit, len(entries))
	apps := make([]galleryItem, 0, end-start)
	for _, e := range entries[start:end] {
		apps = append(apps, e.item)
	}
	var next *string
	if end < len(entries) && end > start {
		c := cursorOf(entries[end-1].item).String()
		next = &c
	}
	writeJSONAs(w, http.StatusOK, "public, max-age=60", map[string]any{"apps": apps, "next": next, "total": len(entries)})
}

// handleGalleryPreview is an app's design, for its card's frame: served
// under GalleryCSP, framed by RAK's own page alone.
func (s *Server) handleGalleryPreview(w http.ResponseWriter, r *http.Request) {
	page, err := s.gallery.preview(r.Context(), r.PathValue("slug"))
	switch {
	case errors.Is(err, errNotInGallery):
		writeGalleryPage(w, r, http.StatusNotFound, "no-store", galleryBlank)
		return
	case err != nil:
		if !errors.Is(err, context.Canceled) {
			s.log.Error("a gallery design could not be read", "slug", r.PathValue("slug"), "error", err.Error())
		}
		writeGalleryPage(w, r, http.StatusServiceUnavailable, "no-store", galleryBlank)
		return
	}
	writeGalleryPage(w, r, http.StatusOK, "public, max-age=300", page)
}

// galleryBlank is the page a design not shown is answered with: a frame that
// asked for one shows nothing.
const galleryBlank = "<!doctype html><html><head><meta charset=\"utf-8\"><title>Not here</title></head><body></body></html>"

func writeGalleryPage(w http.ResponseWriter, r *http.Request, status int, cache, page string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", GalleryCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", cache)
	h.Set("Content-Length", strconv.Itoa(len(page)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(page))
	}
}

// writeJSONAs is writeJSON with its own Cache-Control.
func writeJSONAs(w http.ResponseWriter, status int, cache string, v any) {
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// galleryOf is what the owner's page says of the project in the gallery,
// once it is live: whether it is shown. Nothing where it is not live, the
// store keeps no gallery, or the gallery's read failed (logged).
func (s *Server) galleryOf(ctx context.Context, pr store.Project) map[string]bool {
	if s.gallery.st == nil || pr.LiveURL == "" || (pr.Status != store.ProjectLive && pr.Status != store.ProjectChanging) {
		return nil
	}
	g, err := s.gallery.st.GalleryProject(ctx, pr.ID)
	if err != nil {
		s.log.Warn("a project's place in the gallery could not be read", "project", pr.ID, "error", err.Error())
		return nil
	}
	return map[string]bool{"shown": galleryShows(g, s.cfg.Now())}
}

// ---- Admin ----

// adminGalleryApp is a live app as RAK's admins see it in the gallery: whose
// it is, whether it is shown, and whether staff hid or featured it.
type adminGalleryApp struct {
	ProjectID   string     `json:"project_id"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug"`
	Description string     `json:"description"`
	LiveURL     string     `json:"live_url"`
	LiveAt      time.Time  `json:"live_at"`
	HasPreview  bool       `json:"has_preview"`
	Owner       adminUser  `json:"owner"`
	Plan        plans.ID   `json:"plan"`
	Shown       bool       `json:"shown"`
	Hidden      bool       `json:"hidden"`
	HiddenAt    *time.Time `json:"hidden_at"`
	Featured    bool       `json:"featured"`
	FeaturedAt  *time.Time `json:"featured_at"`
}

func adminGalleryAppOf(p store.GalleryProject, now time.Time) adminGalleryApp {
	return adminGalleryApp{
		ProjectID: p.ProjectID, Name: p.Name, Slug: p.Slug, Description: oneLine(p.Summary),
		LiveURL: p.LiveURL, LiveAt: p.LiveAt.UTC(), HasPreview: p.HasDesign,
		Owner: adminUser{ID: p.OwnerID, Email: p.OwnerEmail, Name: p.OwnerName},
		Plan:  p.Account(now).Plan, Shown: galleryShows(p, now), Hidden: p.HiddenAt != nil, HiddenAt: p.HiddenAt,
		Featured: p.Featured(), FeaturedAt: p.FeaturedAt,
	}
}

// handleAdminGallery is every live app, on every plan, shown or not: read as
// it is now, not as the gallery's minute-old read.
func (s *Server) handleAdminGallery(w http.ResponseWriter, r *http.Request) {
	if s.gallery.st == nil {
		writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
		return
	}
	rows, err := s.gallery.st.GalleryProjects(r.Context())
	if err != nil {
		s.failed(w, "the gallery could not be read", err)
		return
	}
	now := s.cfg.Now()
	out := make([]adminGalleryApp, 0, len(rows))
	for _, p := range rows {
		out = append(out, adminGalleryAppOf(p, now))
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

// handleAdminGalleryHide hides an app from the gallery, or shows it again:
// {"hidden": true|false}. A hide sticks, whatever plan its owner is on later.
func (s *Server) handleAdminGalleryHide(w http.ResponseWriter, r *http.Request) {
	if s.gallery.st == nil {
		writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
		return
	}
	var body struct {
		Hidden *bool `json:"hidden"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Hidden == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Say whether the app is hidden: {\"hidden\": true} or false.")
		return
	}
	ctx := r.Context()
	now := s.cfg.Now()
	p, err := s.gallery.st.SetGalleryHidden(ctx, r.PathValue("projectId"), *body.Hidden, now)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such app.")
		return
	}
	if err != nil {
		s.failed(w, "an app could not be hidden from the gallery", err)
		return
	}
	s.gallery.forget()
	admin, _ := auth.UserFrom(ctx)
	if *body.Hidden {
		s.log.Info("an admin hid an app from the gallery", "admin", admin.ID, "project", p.ProjectID)
	} else {
		s.log.Info("an admin showed an app in the gallery again", "admin", admin.ID, "project", p.ProjectID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": adminGalleryAppOf(p, now)})
}

// handleAdminGalleryFeature features an app in the gallery, or stops
// featuring it: {"featured": true|false}. A featured app is shown whatever
// plan its owner is on, before the rest, unless it is hidden: a hide wins.
func (s *Server) handleAdminGalleryFeature(w http.ResponseWriter, r *http.Request) {
	if s.gallery.st == nil {
		writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
		return
	}
	var body struct {
		Featured *bool `json:"featured"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Featured == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Say whether the app is featured: {\"featured\": true} or false.")
		return
	}
	ctx := r.Context()
	now := s.cfg.Now()
	p, err := s.gallery.st.SetGalleryFeatured(ctx, r.PathValue("projectId"), *body.Featured, now)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such app.")
		return
	}
	if err != nil {
		s.failed(w, "an app could not be featured in the gallery", err)
		return
	}
	s.gallery.forget()
	admin, _ := auth.UserFrom(ctx)
	if *body.Featured {
		s.log.Info("an admin featured an app in the gallery", "admin", admin.ID, "project", p.ProjectID)
	} else {
		s.log.Info("an admin stopped featuring an app in the gallery", "admin", admin.ID, "project", p.ProjectID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": adminGalleryAppOf(p, now)})
}
