package shots

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

var aJPEG = []byte("\xff\xd8\xff\xe0 a picture \xff\xd9")

func TestAShotIsAskedForWithThePageAsItIs(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = string(raw)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/shot" || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(aJPEG)
	}))
	defer srv.Close()
	page := `<!doctype html><html><body><h1>Rosie's & co</h1></body></html>`
	jpeg, err := New(srv.URL+"/").Shot(context.Background(), page)
	if err != nil || string(jpeg) != string(aJPEG) {
		t.Fatalf("%q %v", jpeg, err)
	}
	// The page's < and > as they are, and nothing but the page.
	if !strings.Contains(got, `<h1>Rosie's & co</h1>`) {
		t.Fatalf("sent %s", got)
	}
	var body map[string]any
	if json.Unmarshal([]byte(got), &body) != nil || len(body) != 1 || body["html"] != page {
		t.Fatalf("sent %s", got)
	}
}

func TestABusyServiceIsAskedAgainAndARefusalIsNot(t *testing.T) {
	var asked atomic.Int32
	status := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) < 3 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"Pictures are being taken already.","code":"busy"}`)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(aJPEG)
	}))
	defer srv.Close()
	c := New(srv.URL)
	if jpeg, err := c.Shot(context.Background(), "x"); err != nil || len(jpeg) == 0 || asked.Load() != 3 {
		t.Fatalf("%v, asked %d", err, asked.Load())
	}

	// A refusal of the page is the page's: not asked again.
	asked.Store(0)
	status = http.StatusBadRequest
	_, err := c.Shot(context.Background(), "x")
	var e *Error
	if !errors.As(err, &e) || e.Status != 400 || e.Code != "busy" || asked.Load() != 1 {
		t.Fatalf("%v, asked %d", err, asked.Load())
	}
}

func TestAnAnswerThatIsNoJPEGIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = io.WriteString(w, "<html>not a picture</html>")
	}))
	defer srv.Close()
	if _, err := New(srv.URL).Shot(context.Background(), "x"); err == nil {
		t.Fatal("taken")
	}
	if _, err := New("").Shot(context.Background(), "x"); err == nil {
		t.Fatal("no service, a picture")
	}
}
