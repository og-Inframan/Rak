package rakkit

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// writeError answers {"error": a sentence a person can act on, "code": a
// word a program can}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// readJSON reads r's JSON body of at most 16 KiB into v; false once the
// refusal is written.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "The request's body is not the JSON this call takes.")
		return false
	}
	return true
}

// writeKitError passes the kit's refusal on to the browser: its status, its
// sentence and its code, and retry_after where it gave one. A key the kit
// refused is the app's setup, not the visitor's doing, so it is a 502 (a 401
// would read as signed out).
func (k *kit) writeKitError(w http.ResponseWriter, what string, err error) {
	var ke *kitError
	if errors.As(err, &ke) {
		status := ke.Status
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			k.log.Error("rakkit: RAK Kit refused the app's key; check RAK_KIT_URL and RAK_KIT_KEY", "call", what, "code", ke.Code)
			status = http.StatusBadGateway
		}
		msg := ke.Message
		if msg == "" {
			msg = "RAK Kit refused the request."
		}
		body := map[string]any{"error": msg, "code": ke.Code}
		if len(ke.RetryAfter) > 0 && string(ke.RetryAfter) != "null" {
			body["retry_after"] = ke.RetryAfter
		}
		writeJSON(w, status, body)
		return
	}
	k.log.Warn("rakkit: RAK Kit did not answer", "call", what, "error", err)
	writeError(w, http.StatusBadGateway, "kit_unavailable", "This is not working right now. Try again in a minute.")
}

// notConfigured answers a call to the kit in an app with no RAK_KIT_URL or
// RAK_KIT_KEY.
func notConfigured(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "not_configured",
		"Sign-in and uploads are not set up for this app yet (RAK_KIT_URL and RAK_KIT_KEY).")
}

// visitor is the address a request came from: the last of X-Forwarded-For,
// which the app's ingress appends, else the connection's.
func visitor(r *http.Request) string {
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(xff[len(xff)-1], ",")
		if v := strings.TrimSpace(parts[len(parts)-1]); v != "" {
			return v
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// visitorSendsAnHour is how many codes one visitor may have sent an hour,
// so no one visitor spends the app's daily allowance at the kit.
const visitorSendsAnHour = 10

// limiter allows n events a key within a window, in memory.
type limiter struct {
	mu     sync.Mutex
	now    func() time.Time
	n      int
	window time.Duration
	seen   map[string][]time.Time
}

func newLimiter(now func() time.Time, n int, window time.Duration) *limiter {
	return &limiter{now: now, n: n, window: window, seen: map[string][]time.Time{}}
}

// allow records an event for key and says whether it is within the limit;
// where not, how long until it would be.
func (l *limiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.seen) > 10000 {
		for k, ts := range l.seen {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= l.window {
				delete(l.seen, k)
			}
		}
	}
	ts := l.seen[key]
	kept := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.n {
		l.seen[key] = kept
		return false, l.window - now.Sub(kept[0])
	}
	l.seen[key] = append(kept, now)
	return true, 0
}
