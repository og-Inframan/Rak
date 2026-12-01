package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// The service's API.
//
//	GET  /livez     200 while the process runs: its liveness, which never
//	                waits for Chromium (starting it takes a while on a cold node)
//	GET  /healthz   200 once Chromium runs, 503 otherwise: its readiness
//	POST /v1/shot   {"html", "width", "height", "scale", "quality"} → image/jpeg
//
// A picture is of the page's first screen, width by height CSS pixels at
// scale (390 by 844 at 2 unless asked: a phone), as a JPEG of quality (80).
// At most MaxRenders pictures are taken at once; one more is answered 429,
// with Retry-After.

// Bounds of a request.
const (
	MaxHTML      = 2 << 20
	MinWidth     = 200
	MaxWidth     = 1600
	MinHeight    = 200
	MaxHeight    = 3000
	MinScale     = 1.0
	MaxScale     = 3.0
	MinQuality   = 30
	MaxQuality   = 95
	DefaultWidth = 390
	// DefaultHeight is an iPhone's screen at 390 CSS pixels wide.
	DefaultHeight  = 844
	DefaultScale   = 2.0
	DefaultQuality = 80
)

// renderer takes the pictures (Renderer).
type renderer interface {
	Render(ctx context.Context, s Shot) ([]byte, error)
	Ready() bool
}

// Server is the service's HTTP API.
type Server struct {
	r   renderer
	sem chan struct{}
	log *slog.Logger
}

// NewServer serves r, taking at most maxRenders pictures at once (2).
func NewServer(r renderer, maxRenders int, log *slog.Logger) *Server {
	if maxRenders <= 0 {
		maxRenders = 2
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Server{r: r, sem: make(chan struct{}, maxRenders), log: log}
}

// Handler is the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", live)
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /v1/shot", s.shot)
	return mux
}

// live says the process runs. It asks nothing of Chromium: Chromium is
// started after the server listens, and while it starts (a minute or more on a
// cold node) the pod is alive, only not ready.
func live(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "ok\n")
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.r.Ready() {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "Chromium is not running yet.")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "ok\n")
}

// shotRequest is a picture asked for.
type shotRequest struct {
	HTML    string   `json:"html"`
	Width   *int     `json:"width"`
	Height  *int     `json:"height"`
	Scale   *float64 `json:"scale"`
	Quality *int     `json:"quality"`
}

// Read is the request as a Shot, each value its default where left out, or
// a sentence of what is wrong.
func (q shotRequest) Read() (Shot, string) {
	s := Shot{HTML: q.HTML, Width: DefaultWidth, Height: DefaultHeight, Scale: DefaultScale, Quality: DefaultQuality}
	switch {
	case q.HTML == "":
		return s, "html is empty: send the page to take a picture of."
	case len(q.HTML) > MaxHTML:
		return s, "html is more than 2 MiB."
	}
	if q.Width != nil {
		if *q.Width < MinWidth || *q.Width > MaxWidth {
			return s, "width is " + strconv.Itoa(*q.Width) + ": it is " + strconv.Itoa(MinWidth) + " to " + strconv.Itoa(MaxWidth) + " CSS pixels."
		}
		s.Width = *q.Width
	}
	if q.Height != nil {
		if *q.Height < MinHeight || *q.Height > MaxHeight {
			return s, "height is " + strconv.Itoa(*q.Height) + ": it is " + strconv.Itoa(MinHeight) + " to " + strconv.Itoa(MaxHeight) + " CSS pixels."
		}
		s.Height = *q.Height
	}
	if q.Scale != nil {
		if !(*q.Scale >= MinScale && *q.Scale <= MaxScale) {
			return s, "scale is 1 to 3."
		}
		s.Scale = *q.Scale
	}
	if q.Quality != nil {
		if *q.Quality < MinQuality || *q.Quality > MaxQuality {
			return s, "quality is " + strconv.Itoa(MinQuality) + " to " + strconv.Itoa(MaxQuality) + "."
		}
		s.Quality = *q.Quality
	}
	return s, ""
}

func (s *Server) shot(w http.ResponseWriter, r *http.Request) {
	// The page, escaped in JSON (a character as six, at worst), with room
	// for the other fields.
	r.Body = http.MaxBytesReader(w, r.Body, 6*MaxHTML+4096)
	var q shotRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The request is too large: html is 2 MiB at most.")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_request", "The request is not the JSON of a picture: {\"html\": \"<!doctype html>…\"}.")
		return
	}
	shot, problem := q.Read()
	if problem != "" {
		status := http.StatusBadRequest
		if len(q.HTML) > MaxHTML {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, "bad_request", problem)
		return
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		w.Header().Set("Retry-After", "2")
		writeError(w, http.StatusTooManyRequests, "busy", "Pictures are being taken already: ask again in a moment.")
		return
	}
	start := time.Now()
	jpeg, err := s.r.Render(r.Context(), shot)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.log.Warn("shots: a picture could not be taken", "error", err.Error(), "ms", time.Since(start).Milliseconds())
		status := http.StatusInternalServerError
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		writeError(w, status, "render_failed", "The picture could not be taken.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", strconv.Itoa(len(jpeg)))
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(jpeg)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message, "code": code})
}
