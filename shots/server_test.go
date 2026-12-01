package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeRenderer is Chromium as the server sees it: each picture is the shot
// it was asked for, written out, and it can be made to wait.
type fakeRenderer struct {
	mu    sync.Mutex
	shots []Shot
	ready bool
	hold  chan struct{}
	in    chan struct{}
}

func (f *fakeRenderer) Ready() bool { return f.ready }

func (f *fakeRenderer) Render(ctx context.Context, s Shot) ([]byte, error) {
	f.mu.Lock()
	f.shots = append(f.shots, s)
	hold, in := f.hold, f.in
	f.mu.Unlock()
	if in != nil {
		in <- struct{}{}
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []byte("\xff\xd8jpeg\xff\xd9"), nil
}

func post(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/shot", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAShotIsAskedForWithItsDefaultsAndBounds(t *testing.T) {
	f := &fakeRenderer{ready: true}
	h := NewServer(f, 2, nil).Handler()

	rec := post(t, h, `{"html":"<!doctype html><html><body>hi</body></html>"}`)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.String() != "\xff\xd8jpeg\xff\xd9" {
		t.Fatalf("%d %v %q", rec.Code, rec.Header(), rec.Body.String())
	}
	if got := f.shots[0]; got.Width != 390 || got.Height != 844 || got.Scale != 2 || got.Quality != 80 {
		t.Fatalf("the defaults: %+v", got)
	}
	rec = post(t, h, `{"html":"x","width":1200,"height":630,"scale":1,"quality":60}`)
	if got := f.shots[1]; rec.Code != 200 || got.Width != 1200 || got.Height != 630 || got.Scale != 1 || got.Quality != 60 {
		t.Fatalf("%d %+v", rec.Code, got)
	}

	for body, status := range map[string]int{
		`{"html":""}`:                    400,
		`{}`:                             400,
		`{"html":"x","width":100}`:       400,
		`{"html":"x","width":5000}`:      400,
		`{"html":"x","height":10}`:       400,
		`{"html":"x","height":99999}`:    400,
		`{"html":"x","scale":0}`:         400,
		`{"html":"x","scale":4}`:         400,
		`{"html":"x","quality":5}`:       400,
		`{"html":"x","quality":100}`:     400,
		`{"html":"x","url":"http://a/"}`: 400, // nothing but the page
		`not json`:                       400,
		`{"html":"` + strings.Repeat("a", MaxHTML+1) + `"}`: 413,
	} {
		rec := post(t, h, body)
		var out map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != status || out["error"] == "" {
			if len(body) > 80 {
				body = body[:80] + "…"
			}
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if len(f.shots) != 2 {
		t.Fatalf("%d pictures taken", len(f.shots))
	}
	rec = post(t, h, `{"html":"`+strings.Repeat("a", MaxHTML)+`"}`)
	if rec.Code != 200 {
		t.Fatalf("2 MiB: %d", rec.Code)
	}
}

func TestTwoPicturesAtOnceAndNoMore(t *testing.T) {
	f := &fakeRenderer{ready: true, hold: make(chan struct{}), in: make(chan struct{}, 4)}
	srv := httptest.NewServer(NewServer(f, 2, nil).Handler())
	defer srv.Close()
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			resp, err := http.Post(srv.URL+"/v1/shot", "application/json", strings.NewReader(`{"html":"x"}`))
			if err != nil {
				results <- 0
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			results <- resp.StatusCode
		}()
	}
	<-f.in
	<-f.in
	resp, err := http.Post(srv.URL+"/v1/shot", "application/json", strings.NewReader(`{"html":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("a third at once: %d %v", resp.StatusCode, resp.Header)
	}
	close(f.hold)
	if a, b := <-results, <-results; a != 200 || b != 200 {
		t.Fatalf("the two: %d %d", a, b)
	}
	// Room again.
	if rec := post(t, NewServer(f, 2, nil).Handler(), `{"html":"x"}`); rec.Code != 200 {
		t.Fatalf("after: %d", rec.Code)
	}
}

// The pod is alive whether or not Chromium runs yet: only its readiness waits
// for Chromium, which takes a while to start on a cold node.
func TestLivenessAsksNothingOfChromium(t *testing.T) {
	h := NewServer(&fakeRenderer{}, 2, nil).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != 200 || rec.Body.String() != "ok\n" {
		t.Fatalf("alive while Chromium starts: %d %q", rec.Code, rec.Body.String())
	}
}

func TestHealthIsChromiumRunning(t *testing.T) {
	f := &fakeRenderer{}
	h := NewServer(f, 2, nil).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("not ready: %d", rec.Code)
	}
	f.ready = true
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("ready: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/shot", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /v1/shot: %d", rec.Code)
	}
}
