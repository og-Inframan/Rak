// Package web is RAK's API for its web app (docs/plans/rak-platform.md, C4):
// sign-in, a customer's projects, the chat with the planner relayed as
// server-sent events, and the builds a customer's Build it starts. Its errors
// are {error, code}; every mutation needs the session cookie and the header
// X-RAK: 1; every project route answers 404 for a project that is not the
// signed-in customer's.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/reference"
	"github.com/og-inframan/rak/api/internal/store"
)

// Config is the web API's limits.
type Config struct {
	// MaxApps is how many apps a customer may have across their projects,
	// whatever their plan gives but an internal one (RAK_MAX_APPS).
	MaxApps int
	// MessagesPerHour is how many messages a customer may send the planner in
	// an hour, across their projects (60).
	MessagesPerHour int
	// AnswerTimeout is the longest a planner's answer may take (20 minutes).
	// A customer who leaves does not end it: the answer is kept.
	AnswerTimeout time.Duration
	// Heartbeat is how often a quiet answer's stream sends a comment, so no
	// proxy between takes it for dead (15 s).
	Heartbeat time.Duration
	// CardPoll is how often an answer looks for the cards the planner keeps,
	// once it has called a card's tool, so each is shown as it is kept (1 s).
	CardPoll time.Duration
	// FreshAfter is how long the planner may have been quiet in a project
	// before its next message starts a new conversation, told in short what
	// was said (10 minutes). The model's prompt cache lasts minutes, so after
	// a pause the old conversation, every design's HTML in it, would be
	// written to the cache again whole; a short summary costs a fraction.
	FreshAfter time.Duration

	// Plans and credits (docs/plans/plans-and-credits.md).
	//
	// LitePlanner is the planner of the plans with the light agents
	// (PLANNER_LITE_URL); nil sends every project to the full one.
	LitePlanner planner.Client
	// Designer answers a design turn, the customer's palette choice
	// (DESIGNER_URL): the planner's instructions on Opus, which RAK keeps
	// for UI design. A Pro plan's design turn is the designer's where it is
	// set, a light plan's where FullDesignsForLite says too (relay,
	// designPlanner); nil leaves every design to the full planner.
	Designer planner.Client
	// FullDesignsForLite sends a light plan's design turn, the customer's
	// palette choice, to the designer, or to the full planner where there is
	// no designer (relay, designPlanner).
	FullDesignsForLite bool
	// Rates turn what RAK spends into credits (plans.DefaultRates when
	// zero).
	Rates plans.Rates
	// KnativeReady says Prod runs Knative, so a plan's scale-to-zero
	// hosting can be given (RAK_KNATIVE_READY).
	KnativeReady bool
	// AdminEmails may use /api/admin (RAK_ADMIN_EMAILS), compared without
	// case.
	AdminEmails []string
	// InframanConsoleURL is Inframan's console (INFRAMAN_URL without its
	// /api), where the admin console links a build's run; "" links none.
	InframanConsoleURL string
	// FreeDayCapPaise and FreeMonthCapPaise are the most RAK spends on Free
	// accounts in a day and a calendar month (IST), every Free account
	// together; past either, Free work waits (RAK_FREE_DAY_CAP_RUPEES,
	// RAK_FREE_MONTH_CAP_RUPEES; 0 is no cap).
	FreeDayCapPaise   int64
	FreeMonthCapPaise int64
	// KitKeySecret is the secret RAK Kit hashes codes with
	// (kit.TestCodeHash): RAK's session secret, which is the kit's
	// KIT_KEY_SECRET.
	KitKeySecret []byte
	// Payments is the payment gateway; nil, nothing can be bought yet.
	Payments Payments
	// Notify is what is offered of push and email notifications
	// (docs/plans/live-build/R4.md); its zero value offers nothing.
	Notify NotifyConfig
	// PreviewClient is what asks a live app whether RAK's page may frame
	// it (a 5 s time-out where nil).
	PreviewClient *http.Client
	// ProPreviews makes a project's Pro preview when its customer asks for
	// it (internal/previews.Runner); nil makes none, and offers none.
	ProPreviews ProPreviews

	// Adapting an existing app (docs/plans/adapt-existing-app.md).
	//
	// References reads a public repository a customer attaches
	// (reference.Reader); nil refuses one, saying RAK cannot read other
	// apps just now.
	References ReferenceReader
	// ProjectFiles reads a project's own repository (RAK's GitHub App), for
	// its routes and design notes as a reference is attached in the middle
	// of a project; nil reads none.
	ProjectFiles reference.FileReader
	// OwnGitHubOrg is the organization of RAK's own apps' repositories
	// (RAK_GITHUB_ORG): a repository of it is never attached.
	OwnGitHubOrg string

	// Android makes an Android app of a live app (docs/plans/android-app.md);
	// its zero value makes none.
	Android AndroidConfig

	// AppPayments connects a customer's own Razorpay account to their app
	// (payments.go); its zero value connects none.
	AppPayments AppPaymentsConfig

	// BuilderGitHub writes a project's builder instructions and tools to its
	// repository (RAK's GitHub App), as an admin refreshes them without a
	// build (admin_builders.go); nil refreshes none.
	BuilderGitHub githubapp.GitHub

	// Domains keeps the projects' own domains (internal/domains); nil, the
	// card says they are not set up here.
	Domains DomainKeeper

	// Answers tells a customer the planner's answer to a message they sent
	// on WhatsApp where it was given elsewhere: a retry's, asked on the web
	// or by an admin (retry.go; whatsapp.Bot). nil tells it nowhere else.
	Answers AnswerTeller

	// DataImports brings a customer's records into their live app
	// (data_import.go, internal/dataimport); nil offers none.
	DataImports DataImporter

	Logger *slog.Logger
	Now    func() time.Time
}

// Server is the web API.
type Server struct {
	cfg     Config
	store   store.Store
	planner planner.Client
	auth    *auth.Auth
	log     *slog.Logger
	limit   *messageLimit
	frames  *frameChecks
	paces   *paceCache
	gallery *gallery
	android *androidKit
	// uploads holds a slot for each .zip being read (UploadsAtOnce).
	uploads chan struct{}
	mux     *http.ServeMux
	handler http.Handler
}

// New is the web API's handler.
func New(cfg Config, st store.Store, pl planner.Client, au *auth.Auth) *Server {
	if cfg.MaxApps <= 0 {
		cfg.MaxApps = 5
	}
	if cfg.MessagesPerHour <= 0 {
		cfg.MessagesPerHour = 60
	}
	if cfg.AnswerTimeout <= 0 {
		cfg.AnswerTimeout = 20 * time.Minute
	}
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = 15 * time.Second
	}
	if cfg.CardPoll <= 0 {
		cfg.CardPoll = time.Second
	}
	if cfg.FreshAfter <= 0 {
		cfg.FreshAfter = 10 * time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Rates == (plans.Rates{}) {
		cfg.Rates = plans.DefaultRates
	}
	s := &Server{cfg: cfg, store: st, planner: pl, auth: au, log: cfg.Logger, mux: http.NewServeMux()}
	s.limit = newMessageLimit(st, cfg.MessagesPerHour, cfg.Now)
	s.frames = newFrameChecks(cfg.PreviewClient, cfg.Now)
	s.paces = newPaceCache(cfg.Now)
	s.gallery = newGallery(st, cfg.Now, cfg.Logger)
	s.android = newAndroidKit(cfg.Android, st, cfg.Now)
	s.uploads = make(chan struct{}, UploadsAtOnce)
	s.routes()
	s.handler = s.withCSRF(s.mux)
	return s
}

func (s *Server) routes() {
	m := s.mux
	s.auth.Register(m)
	m.HandleFunc("GET /healthz", s.handleHealthz)
	m.HandleFunc("GET /api/health", s.handleHealth)

	user := s.auth.RequireUser
	m.Handle("GET /api/projects", user(http.HandlerFunc(s.handleListProjects)))
	m.Handle("POST /api/projects", user(http.HandlerFunc(s.handleCreateProject)))
	m.Handle("GET /api/projects/{id}", user(s.ownProject(s.handleGetProject)))
	m.Handle("GET /api/projects/{id}/messages", user(s.ownProject(s.handleMessages)))
	m.Handle("POST /api/projects/{id}/messages", user(s.ownProject(s.handlePostMessage)))
	m.Handle("GET /api/projects/{id}/designs/{messageId}", user(s.ownProject(s.handleDesign)))
	m.Handle("GET /api/projects/{id}/pro-preview", user(s.ownProject(s.handleProPreview)))
	m.Handle("POST /api/projects/{id}/pro-preview", user(s.ownProject(s.handleMakeProPreview)))
	m.Handle("GET /api/projects/{id}/pro-preview/designs/{n}", user(s.ownProject(s.handleProPreviewDesign)))
	m.Handle("POST /api/projects/{id}/build", user(s.ownProject(s.handleBuild)))
	// A first build that stopped part-way, tried again from its step not live
	// (first_build_resume.go).
	m.Handle("POST /api/projects/{id}/build/resume", user(s.ownProject(s.handleResumeBuild)))
	m.Handle("GET /api/projects/{id}/changes", user(s.ownProject(s.handleListChanges)))
	m.Handle("POST /api/projects/{id}/changes/{changeId}/accept", user(s.ownProject(s.handleAcceptChange)))
	m.Handle("POST /api/projects/{id}/changes/{changeId}/resume", user(s.ownProject(s.handleResumeChange)))
	m.Handle("GET /api/projects/{id}/builds/{buildId}/events", user(s.ownProject(s.handleBuildEvents)))
	m.Handle("GET /api/projects/{id}/versions", user(s.ownProject(s.handleVersions)))
	m.Handle("POST /api/projects/{id}/versions/{versionId}/restore", user(s.ownProject(s.handleRestore)))
	s.accountRoutes(m)
	s.billingRoutes(m)
	s.notifyRoutes(m)
	s.imageRoutes(m)
	s.walkthroughRoutes(m)
	s.redesignRoutes(m)
	s.retryRoutes(m)
	s.showcaseRoutes(m)
	s.adminRoutes(m)
	s.androidRoutes(m)
	s.domainRoutes(m)
	s.dataImportRoutes(m)
	s.appPaymentsRoutes(m)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
	})
}

// ServeHTTP serves the API: every mutation checked for X-RAK first, a panic
// answered with a 500 rather than a dropped connection.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.log.Error("a request panicked", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
			writeError(w, http.StatusInternalServerError, "internal", "Something went wrong at RAK. Try again in a moment.")
		}
	}()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.handler.ServeHTTP(w, r)
}

// ServeAs serves r as u, whom another of RAK's channels (WhatsApp) signed
// in itself, in place of a session: the web API's own routes, with every
// check, limit and charge of theirs, and its CSRF check met (the request is
// RAK's own, made in this process).
func (s *Server) ServeAs(w http.ResponseWriter, r *http.Request, u store.User) {
	r.Header.Set(auth.CSRFHeader, "1")
	ctx := context.WithValue(auth.AsUser(r.Context(), u), servedAsKey{}, true)
	s.ServeHTTP(w, r.WithContext(ctx))
}

type servedAsKey struct{}

// servedOnWhatsApp says the request is RAK on WhatsApp's, as the person
// (ServeAs): a message it sends was sent on WhatsApp.
func servedOnWhatsApp(ctx context.Context) bool {
	v, _ := ctx.Value(servedAsKey{}).(bool)
	return v
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type pinger interface{ Ping(context.Context) error }

// handleHealth is the API's health as the web app reaches it: ok while the
// database answers.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if p, ok := s.store.(pinger); ok {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := p.Ping(ctx); err != nil {
			s.log.Warn("the database does not answer", "error", err.Error())
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "error": "The database does not answer.", "code": "unavailable"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type projectKey struct{}

// ownProject loads the {id} project and answers 404 where it is not the
// signed-in customer's, as for one that is not there: a customer learns
// nothing of another's.
func (s *Server) ownProject(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		pr, err := s.store.Project(r.Context(), r.PathValue("id"))
		if errors.Is(err, store.ErrNotFound) || (err == nil && pr.UserID != u.ID) {
			writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
			return
		}
		if err != nil {
			s.failed(w, "a project could not be read", err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), projectKey{}, pr)))
	})
}

func projectOf(r *http.Request) store.Project {
	pr, _ := r.Context().Value(projectKey{}).(store.Project)
	return pr
}

// failed answers a store's failure as RAK's, saying nothing of what it was.
func (s *Server) failed(w http.ResponseWriter, what string, err error) {
	s.log.Error(what, "error", err.Error())
	writeError(w, http.StatusInternalServerError, "internal", "Something went wrong at RAK. Try again in a moment.")
}

// readJSON reads a request's JSON body, at most 128 KiB, into v.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request's body could not be read as JSON.")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}
