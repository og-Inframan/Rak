package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/whatsnew"
)

// RAK is released with RAK_RELEASE_WEBHOOK_SECRET commented out in its
// inframan.yaml until Prod holds the secret, so the api must start without
// it: the release webhook is mounted beside the web API's routes, answers
// that what's new is off, and takes no route of the web API's. With the
// secret set, the webhook asks for it.
func TestWhatsNewIsMountedAndOffUntilItsSecretIsSet(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	mux := func(cfg config.Config) *http.ServeMux {
		t.Helper()
		root := http.NewServeMux()
		newWhatsNew(cfg, nil, nil, log).Routes(root)
		root.Handle("/", web)
		return root
	}
	call := func(root *http.ServeMux, method, path, token string) (int, map[string]string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(`{"event":"release_success","revision":1}`))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		root.ServeHTTP(w, r)
		var out map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	off := mux(config.Config{PublicURL: "https://rak.inframan.live"})
	if code, out := call(off, http.MethodPost, whatsnew.WebhookPath, strings.Repeat("a1", 32)); code != http.StatusServiceUnavailable || out["code"] != "not_set_up" {
		t.Errorf("no secret set: %d %v", code, out)
	}
	if code, _ := call(off, http.MethodGet, "/api/projects", ""); code != http.StatusTeapot {
		t.Errorf("the web API's route went elsewhere: %d", code)
	}
	if code, _ := call(off, http.MethodGet, "/projects/p1", ""); code != http.StatusTeapot {
		t.Errorf("a page went elsewhere: %d", code)
	}

	on := mux(config.Config{PublicURL: "https://rak.inframan.live", ReleaseWebhookSecret: strings.Repeat("b2", 32)})
	if code, out := call(on, http.MethodPost, whatsnew.WebhookPath, strings.Repeat("a1", 32)); code != http.StatusUnauthorized {
		t.Errorf("a wrong secret: %d %v", code, out)
	}
	if code, _ := call(on, http.MethodPost, whatsnew.WebhookPath, ""); code != http.StatusUnauthorized {
		t.Errorf("no secret: %d", code)
	}
}
