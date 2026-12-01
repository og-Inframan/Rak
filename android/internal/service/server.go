// Package service is the Android service's HTTP API (docs/plans/android-app.md):
// GET /healthz, POST /v1/keystore and POST /v1/build. It keeps nothing: every
// request works in a directory of its own, removed when it is answered.
package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/android/internal/keystore"
	"github.com/og-inframan/rak/android/internal/twa"
)

// Limits of the service.
const (
	DefaultBuildTimeout = 4 * time.Minute
	KeystoreTimeout     = time.Minute
	maxKeystoreBody     = 16 << 10
	// A build's body holds an SVG or a PNG of up to 1 MiB, which JSON can write in
	// several times its size (Go escapes every < and > as <).
	maxBuildBody = 8 << 20
	// WorkPrefix names every directory a request works in.
	WorkPrefix = "rak-android-build-"
)

// Refusal codes.
const (
	CodeInvalid        = "invalid"
	CodeBusy           = "busy"
	CodeBuildFailed    = "build_failed"
	CodeKeystoreFailed = "keystore_failed"
)

// Keys makes upload keys and reads their fingerprints.
type Keys interface {
	Generate(ctx context.Context, commonName string) (*keystore.Keystore, error)
	Fingerprint(ctx context.Context, p12 []byte, password, alias string) (string, error)
}

// Builder builds a request in an empty directory of its own and answers the
// path of the file it made there.
type Builder interface {
	Build(ctx context.Context, dir string, r *twa.Request) (string, error)
}

// Server answers the Android service's API.
type Server struct {
	Keys         Keys
	Builder      Builder
	WorkDir      string        // where requests work; os.TempDir() unless set
	BuildTimeout time.Duration // DefaultBuildTimeout unless set
	Log          *log.Logger   // log.Default() unless set

	init  sync.Once
	slot  chan struct{} // one build at a time
	base  context.Context
	abort context.CancelFunc
}

func (s *Server) setup() {
	s.init.Do(func() {
		s.slot = make(chan struct{}, 1)
		s.base, s.abort = context.WithCancel(context.Background())
		if s.Log == nil {
			s.Log = log.Default()
		}
		if s.BuildTimeout == 0 {
			s.BuildTimeout = DefaultBuildTimeout
		}
	})
}

// Handler is the service's routes.
func (s *Server) Handler() http.Handler {
	s.setup()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "ok")
	})
	mux.HandleFunc("POST /v1/keystore", s.handleKeystore)
	mux.HandleFunc("POST /v1/build", s.handleBuild)
	return mux
}

// Abort stops the build under way, if one is, as the service shuts down.
func (s *Server) Abort() {
	s.setup()
	s.abort()
}

// errorBody is every refusal's body.
type errorBody struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Log     string `json:"log,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, status int, code, message, buildLog string) {
	writeJSON(w, status, errorBody{Error: apiError{Code: code, Message: message, Log: buildLog}})
}

// decode reads a JSON body strictly: one object, no field the contract lacks.
func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	body := http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			return fmt.Errorf("the body is over %d KiB", limit>>10)
		case errors.Is(err, io.EOF):
			return errors.New("the body is empty: it must be a JSON object")
		}
		return fmt.Errorf("the body is not the JSON this route takes: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("the body holds more than one JSON value")
	}
	return nil
}

type keystoreRequest struct {
	CommonName string `json:"common_name"`
}

type keystoreResponse struct {
	P12      string `json:"p12"`
	Password string `json:"password"`
	Alias    string `json:"alias"`
	SHA256   string `json:"sha256"`
}

func (s *Server) handleKeystore(w http.ResponseWriter, r *http.Request) {
	var req keystoreRequest
	if err := decode(w, r, maxKeystoreBody, &req); err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, err.Error(), "")
		return
	}
	if msg := keystore.CommonNameProblem(req.CommonName); msg != "" {
		refuse(w, http.StatusBadRequest, CodeInvalid, "common_name: "+msg, "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), KeystoreTimeout)
	defer cancel()
	start := time.Now()
	ks, err := s.Keys.Generate(ctx, req.CommonName)
	if err != nil {
		s.Log.Printf("keystore: failed after %s: %v", since(start), err)
		refuse(w, http.StatusInternalServerError, CodeKeystoreFailed, "the upload key could not be made: "+err.Error(), "")
		return
	}
	s.Log.Printf("keystore: made one in %s, sha256 %s", since(start), ks.SHA256)
	writeJSON(w, http.StatusOK, keystoreResponse{
		P12:      base64.StdEncoding.EncodeToString(ks.P12),
		Password: ks.Password,
		Alias:    ks.Alias,
		SHA256:   ks.SHA256,
	})
}

var contentTypes = map[string]string{
	twa.KindAPK: "application/vnd.android.package-archive",
	twa.KindAAB: "application/octet-stream",
}

func (s *Server) handleBuild(w http.ResponseWriter, r *http.Request) {
	var req twa.Request
	if err := decode(w, r, maxBuildBody, &req); err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, err.Error(), "")
		return
	}
	if err := req.Validate(); err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, err.Error(), "")
		return
	}

	select {
	case s.slot <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "30")
		refuse(w, http.StatusTooManyRequests, CodeBusy, "another build is running: this service builds one at a time", "")
		return
	}
	// The build is over once its file is open and its directory gone: the slot is
	// free before the file is sent, so a caller's next build, asked for the moment
	// this one's last byte arrives, finds it free.
	release := sync.OnceFunc(func() { <-s.slot })
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), s.BuildTimeout)
	defer cancel()
	stop := context.AfterFunc(s.base, cancel)
	defer stop()

	start := time.Now()
	what := twa.Describe(&req)
	removeDir := func() {}
	// fail answers a build that made no file, its slot free before the answer is.
	fail := func(err error) {
		removeDir()
		release()
		var invalid *twa.InvalidError
		var failed *twa.BuildError
		switch {
		case errors.As(err, &invalid):
			s.Log.Printf("build %s: refused: %v", what, invalid)
			refuse(w, http.StatusBadRequest, CodeInvalid, invalid.Error(), "")
		case errors.As(err, &failed):
			s.Log.Printf("build %s: failed after %s: %s", what, since(start), failed.Message)
			refuse(w, http.StatusInternalServerError, CodeBuildFailed, failed.Message, failed.Log)
		case r.Context().Err() != nil:
			s.Log.Printf("build %s: stopped after %s: its caller went away", what, since(start))
		case s.base.Err() != nil:
			s.Log.Printf("build %s: stopped after %s: the service is stopping", what, since(start))
			refuse(w, http.StatusInternalServerError, CodeBuildFailed, "the build was stopped: the Android service is stopping", "")
		default:
			s.Log.Printf("build %s: failed after %s: %v", what, since(start), err)
			refuse(w, http.StatusInternalServerError, CodeBuildFailed, err.Error(), "")
		}
	}

	sha, err := s.Keys.Fingerprint(ctx, req.Keystore(), req.Signing.Password, req.Signing.Alias)
	if err != nil {
		if errors.Is(err, keystore.ErrOpen) {
			err = twa.Invalid("signing", "%s", err)
		}
		fail(err)
		return
	}

	dir, err := os.MkdirTemp(s.WorkDir, WorkPrefix+"*")
	if err != nil {
		fail(err)
		return
	}
	removeDir = sync.OnceFunc(func() { _ = os.RemoveAll(dir) })
	defer removeDir()

	path, err := s.Builder.Build(ctx, dir, &req)
	if err != nil {
		fail(err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		fail(err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		fail(err)
		return
	}
	s.Log.Printf("build %s: made %s of %d bytes in %s", what, filepath.Base(path), fi.Size(), since(start))
	removeDir() // the open file stays readable
	release()

	h := w.Header()
	h.Set("Content-Type", contentTypes[req.Kind])
	h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	h.Set("X-Upload-SHA256", sha)
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, f); err != nil {
		s.Log.Printf("build %s: sending the file: %v", what, err)
	}
}

func since(t time.Time) time.Duration { return time.Since(t).Round(100 * time.Millisecond) }

// RemoveLeftovers removes what requests of an earlier run left in dir, had it
// stopped mid-build.
func RemoveLeftovers(dir string) {
	if dir == "" {
		dir = os.TempDir()
	}
	for _, pattern := range []string{WorkPrefix + "*", "rak-keystore-*"} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, m := range matches {
			_ = os.RemoveAll(m)
		}
	}
}
