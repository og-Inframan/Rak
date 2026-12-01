package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	engine "github.com/og-inframan/rak/engine"
	"github.com/og-inframan/rak/engine/client"
	"github.com/og-inframan/rak/engine/spec"
)

// `rak-engine tools` is a small HTTP server, on PORT (8080), that answers
// about app.yaml files as `rak-engine check` and `rak-engine client` do,
// for RAK's MCP server to hand the builder (its rak_check_app_yaml and
// rak_engine_client tools):
//
//	POST /v1/check  {"app_yaml": "..."} → 200 {"problems": [{"path", "message"}]}, [] for a good file
//	POST /v1/client {"app_yaml": "..."} → 200 {"client": "<typescript>"}, or 422 {"problems": [...]}
//	GET  /v1/format                     → 200 {"markdown": "..."}: FORMAT.md, the whole file format
//	GET  /v1/binary                     → 200 this rak-engine, gzipped (Range taken; X-Engine-Sha256 the gzip's)
//	GET  /healthz                       → 200 ok
//
// A body is one JSON object of at most 1 MiB, and is never logged; any
// other answer that is not a success is {"error": "<sentence>"}. It keeps
// nothing between requests and reads no database.

// toolsBodyLimit is the most a request's body may be.
const toolsBodyLimit = 1 << 20

// tools serves the tools until SIGTERM.
func tools(args []string, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "rak-engine tools takes no arguments, not %s\n", strings.Join(args, " "))
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8080"
	}
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		log.Error("rak-engine tools: cannot listen", "error", err.Error())
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := serveTools(ctx, ln, log); err != nil {
		log.Error("rak-engine tools: stopped", "error", err.Error())
		return 1
	}
	return 0
}

// serveTools serves the tools on ln until ctx ends.
func serveTools(ctx context.Context, ln net.Listener, log *slog.Logger) error {
	srv := &http.Server{
		Handler:           toolsHandler(log),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// net/http's own complaints (a bad request line) never carry a body.
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	log.Info("rak-engine tools: listening", "addr", ln.Addr().String())
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	stopping, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(stopping); err != nil {
		_ = srv.Close()
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// toolsHandler is the tools' routes.
func toolsHandler(log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/healthz", only(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok"))
	}))
	mux.Handle("/v1/format", only(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"markdown": engine.Format})
	}))
	mux.Handle("/v1/binary", only(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		serveBinary(w, r, log)
	}))
	mux.Handle("/v1/check", only(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		data, ok := readAppYAML(w, r)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, problemsAnswer{Problems: problemsOf(checkData(data))})
	}))
	mux.Handle("/v1/client", only(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		data, ok := readAppYAML(w, r)
		if !ok {
			return
		}
		// A client is made only of a file the engine would serve.
		if problems := checkData(data); len(problems) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, problemsAnswer{Problems: problems})
			return
		}
		app, err := spec.Parse(data)
		var src []byte
		if err == nil {
			src, err = client.Generate(app)
		}
		if err != nil {
			// What went wrong is answered, never logged: it may quote the file.
			log.Error("rak-engine tools: the client of a good app.yaml could not be made")
			writeError(w, http.StatusInternalServerError, "The client could not be made: "+oneLine(err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"client": string(src)})
	}))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "There is nothing at "+r.URL.Path+": the tools are POST /v1/check, POST /v1/client, GET /v1/format and GET /v1/binary.")
	}))
	return recoverJSON(log, mux)
}

// problemsAnswer is /v1/check's answer, and /v1/client's refusal.
type problemsAnswer struct {
	Problems []spec.Problem `json:"problems"`
}

// problemsOf is ps, an empty list (never null) for none.
func problemsOf(ps []spec.Problem) []spec.Problem {
	if ps == nil {
		return []spec.Problem{}
	}
	return ps
}

// only serves h for method alone (GET takes HEAD too).
func only(method string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method && !(method == http.MethodGet && r.Method == http.MethodHead) {
			w.Header().Set("Allow", method)
			writeError(w, http.StatusMethodNotAllowed, r.URL.Path+" takes a "+method+", not a "+r.Method+".")
			return
		}
		h(w, r)
	})
}

// readAppYAML is the app.yaml a request sends ({"app_yaml": "..."}), or
// false with the refusal answered.
func readAppYAML(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, toolsBodyLimit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "The request is over 1 MiB; an app.yaml is sent as {\"app_yaml\": \"<the file>\"}, 1 MiB at most.")
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "The request's body could not be read.")
		return nil, false
	}
	var in struct {
		AppYAML *string `json:"app_yaml"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Send {\"app_yaml\": \"<the file>\"} as JSON: "+jsonProblem(err)+".")
		return nil, false
	}
	if dec.More() {
		writeError(w, http.StatusBadRequest, "Send one JSON object, {\"app_yaml\": \"<the file>\"}, and nothing after it.")
		return nil, false
	}
	if in.AppYAML == nil {
		writeError(w, http.StatusBadRequest, "Send the file as {\"app_yaml\": \"<the file>\"}: the body has no app_yaml.")
		return nil, false
	}
	return []byte(*in.AppYAML), true
}

// jsonProblem is a JSON decoding error as a phrase, saying nothing of the
// body but where it went wrong.
func jsonProblem(err error) string {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "the body is empty"
	case errors.As(err, &syn):
		return fmt.Sprintf("it is not JSON at byte %d", syn.Offset)
	case errors.As(err, &typ):
		if typ.Field != "" {
			return typ.Field + " is a string holding the file"
		}
		return "the body is one object, {\"app_yaml\": \"<the file>\"}"
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return strings.TrimPrefix(err.Error(), "json: ") + "; the one field is app_yaml"
	}
	return "it does not read as JSON"
}

// writeJSON answers v, never cached.
func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// writeError answers a refusal.
func writeError(w http.ResponseWriter, status int, sentence string) {
	writeJSON(w, status, map[string]string{"error": sentence})
}

// recoverJSON answers a request whose handler panicked with a 500, logging
// that it did and where, never what it was sent.
func recoverJSON(log *slog.Logger, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler {
					panic(p)
				}
				log.Error("rak-engine tools: a request failed inside", "method", r.Method, "path", r.URL.Path)
				writeError(w, http.StatusInternalServerError, "Something went wrong inside the tools. Try again in a minute.")
			}
		}()
		h.ServeHTTP(w, r)
	})
}
