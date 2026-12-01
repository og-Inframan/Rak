package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/android/internal/keystore"
	"github.com/og-inframan/rak/android/internal/twa"
)

type fakeKeys struct {
	err error
}

func (k fakeKeys) Generate(_ context.Context, cn string) (*keystore.Keystore, error) {
	if k.err != nil {
		return nil, k.err
	}
	return &keystore.Keystore{P12: []byte("p12 of " + cn), Password: strings.Repeat("p", 32), Alias: "upload", SHA256: "AB:CD"}, nil
}

func (k fakeKeys) Fingerprint(_ context.Context, p12 []byte, password, alias string) (string, error) {
	if password != "a-password" || alias != "upload" {
		return "", keystore.ErrOpen
	}
	return "AB:CD:EF", nil
}

// fakeBuilder writes a file named for the request's kind, or does what its func says.
type fakeBuilder struct {
	build func(ctx context.Context, dir string, r *twa.Request) (string, error)
	dirs  []string
	mu    sync.Mutex
}

func (b *fakeBuilder) Build(ctx context.Context, dir string, r *twa.Request) (string, error) {
	b.mu.Lock()
	b.dirs = append(b.dirs, dir)
	b.mu.Unlock()
	if b.build != nil {
		return b.build(ctx, dir, r)
	}
	path := filepath.Join(dir, "app-release."+r.Kind)
	return path, os.WriteFile(path, []byte("the "+r.Kind+" of "+r.PackageID), 0o600)
}

func newServer(t *testing.T, b *fakeBuilder, keys Keys) (*httptest.Server, *Server) {
	t.Helper()
	if keys == nil {
		keys = fakeKeys{}
	}
	s := &Server{Keys: keys, Builder: b, WorkDir: t.TempDir(), Log: log.New(io.Discard, "", 0)}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s
}

func buildBody(t *testing.T, edit func(map[string]any)) []byte {
	t.Helper()
	r := twa.SampleRequest(twa.KindAPK, []byte("p12"), "a-password", "upload")
	b, _ := json.Marshal(r)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if edit != nil {
		edit(m)
	}
	b, _ = json.Marshal(m)
	return b
}

type refusal struct {
	Error struct{ Code, Message, Log string } `json:"error"`
}

func post(t *testing.T, url string, body []byte) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func refused(t *testing.T, resp *http.Response, data []byte, status int, code string) refusal {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("status %d, want %d: %s", resp.StatusCode, status, data)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	var r refusal
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	if r.Error.Code != code {
		t.Fatalf("code %q, want %q: %s", r.Error.Code, code, data)
	}
	return r
}

func TestHealthz(t *testing.T) {
	ts, _ := newServer(t, &fakeBuilder{}, nil)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "ok" {
		t.Errorf("%d %q", resp.StatusCode, body)
	}
	if resp, _ := http.Get(ts.URL + "/v1/build"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /v1/build: %d", resp.StatusCode)
	}
}

func TestKeystore(t *testing.T) {
	ts, _ := newServer(t, &fakeBuilder{}, nil)
	resp, data := post(t, ts.URL+"/v1/keystore", []byte(`{"common_name": "Apni Dukaan"}`))
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, data)
	}
	var got struct{ P12, Password, Alias, SHA256 string }
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	p12, _ := base64.StdEncoding.DecodeString(got.P12)
	if string(p12) != "p12 of Apni Dukaan" || got.Alias != "upload" || got.SHA256 != "AB:CD" || len(got.Password) != 32 {
		t.Errorf("%+v", got)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Error("a keystore's answer may be cached")
	}

	for name, body := range map[string]string{
		"no common name": `{}`,
		"a long name":    `{"common_name": "` + strings.Repeat("a", 65) + `"}`,
		"another field":  `{"common_name": "a", "password": "mine"}`,
		"not JSON":       `common_name=a`,
		"two objects":    `{"common_name": "a"}{"common_name": "b"}`,
		"empty":          ``,
	} {
		t.Run(name, func(t *testing.T) {
			resp, data := post(t, ts.URL+"/v1/keystore", []byte(body))
			refused(t, resp, data, 400, CodeInvalid)
		})
	}

	failing, _ := newServer(t, &fakeBuilder{}, fakeKeys{err: errors.New("keytool is not installed")})
	resp, data = post(t, failing.URL+"/v1/keystore", []byte(`{"common_name": "a"}`))
	refused(t, resp, data, 500, CodeKeystoreFailed)
}

func TestBuildAnswersTheFile(t *testing.T) {
	b := &fakeBuilder{}
	ts, s := newServer(t, b, nil)
	for kind, ctype := range map[string]string{
		"apk": "application/vnd.android.package-archive",
		"aab": "application/octet-stream",
	} {
		resp, data := post(t, ts.URL+"/v1/build", buildBody(t, func(m map[string]any) { m["kind"] = kind }))
		if resp.StatusCode != 200 {
			t.Fatalf("%d %s", resp.StatusCode, data)
		}
		if string(data) != "the "+kind+" of live.inframan.apnidukaan" {
			t.Errorf("body %q", data)
		}
		for h, want := range map[string]string{
			"Content-Type":    ctype,
			"X-Upload-SHA256": "AB:CD:EF",
			"Content-Length":  "",
		} {
			if got := resp.Header.Get(h); got == "" || (want != "" && got != want) {
				t.Errorf("%s: %q, want %q", h, got, want)
			}
		}
	}
	// Every request's directory is gone once it is answered.
	entries, _ := os.ReadDir(s.WorkDir)
	if len(entries) != 0 || len(b.dirs) != 2 {
		t.Errorf("left %v after %d builds", entries, len(b.dirs))
	}
}

func TestBuildRefusesAnInvalidRequest(t *testing.T) {
	b := &fakeBuilder{}
	ts, _ := newServer(t, b, nil)
	for name, tc := range map[string]struct {
		body string
		want []string
	}{
		"bad fields": {string(buildBody(t, func(m map[string]any) {
			m["package_id"] = "apnidukaan"
			m["theme_color"] = "green"
			m["version_code"] = 0
		})), []string{"package_id:", "theme_color:", "version_code:"}},
		"an unknown field": {string(buildBody(t, func(m map[string]any) { m["theme_colour"] = "#000000" })), []string{"theme_colour"}},
		"a wrong type":     {string(buildBody(t, func(m map[string]any) { m["version_code"] = "1" })), []string{"version_code"}},
		"a body too big":   {`{"icon_svg": "` + strings.Repeat("a", maxBuildBody) + `"}`, []string{"over"}},
		"the wrong key password": {string(buildBody(t, func(m map[string]any) {
			m["signing"].(map[string]any)["password"] = "another-password"
		})), []string{"signing:", "could not be opened"}},
	} {
		t.Run(name, func(t *testing.T) {
			resp, data := post(t, ts.URL+"/v1/build", []byte(tc.body))
			r := refused(t, resp, data, 400, CodeInvalid)
			for _, want := range tc.want {
				if !strings.Contains(r.Error.Message, want) {
					t.Errorf("message %q lacks %q", r.Error.Message, want)
				}
			}
		})
	}
	if len(b.dirs) != 0 {
		t.Errorf("%d builds ran", len(b.dirs))
	}
}

func TestBuildsRunOneAtATime(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	b := &fakeBuilder{build: func(ctx context.Context, dir string, r *twa.Request) (string, error) {
		close(started)
		<-release
		path := filepath.Join(dir, "app-release.apk")
		return path, os.WriteFile(path, []byte("apk"), 0o600)
	}}
	ts, _ := newServer(t, b, nil)

	first := make(chan int)
	go func() {
		resp, _ := post(t, ts.URL+"/v1/build", buildBody(t, nil))
		first <- resp.StatusCode
	}()
	<-started
	resp, data := post(t, ts.URL+"/v1/build", buildBody(t, nil))
	refused(t, resp, data, http.StatusTooManyRequests, CodeBusy)
	if resp.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	// A keystore is no build: it is made while one runs.
	if resp, data := post(t, ts.URL+"/v1/keystore", []byte(`{"common_name": "a"}`)); resp.StatusCode != 200 {
		t.Errorf("keystore while building: %d %s", resp.StatusCode, data)
	}
	close(release)
	if status := <-first; status != 200 {
		t.Errorf("the first build: %d", status)
	}
	// The slot is free again.
	b.build = nil
	if resp, data := post(t, ts.URL+"/v1/build", buildBody(t, nil)); resp.StatusCode != 200 {
		t.Errorf("after: %d %s", resp.StatusCode, data)
	}
}

func TestTheSlotIsFreeBeforeTheFileIsSent(t *testing.T) {
	b := &fakeBuilder{}
	ts, s := newServer(t, b, nil)
	first, err := http.Post(ts.URL+"/v1/build", "application/json", bytes.NewReader(buildBody(t, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Body.Close()
	if first.StatusCode != 200 {
		t.Fatalf("%d", first.StatusCode)
	}
	// The first answer's headers are here, its body not read: the next build is
	// taken all the same, and the first's directory is gone.
	if entries, _ := os.ReadDir(s.WorkDir); len(entries) != 0 {
		t.Errorf("the first build's directory is left while its file is sent: %v", entries)
	}
	if resp, data := post(t, ts.URL+"/v1/build", buildBody(t, nil)); resp.StatusCode != 200 {
		t.Fatalf("the next build: %d %s", resp.StatusCode, data)
	}
	if body, _ := io.ReadAll(first.Body); string(body) != "the apk of live.inframan.apnidukaan" {
		t.Errorf("the first file, read after its directory went: %q", body)
	}
}

func TestAFailedBuildsSlotIsFreeBeforeItIsAnswered(t *testing.T) {
	b := &fakeBuilder{}
	b.build = func(context.Context, string, *twa.Request) (string, error) {
		return "", &twa.BuildError{Message: "Gradle failed"}
	}
	ts, s := newServer(t, b, nil)
	for i := 0; i < 20; i++ {
		resp, data := post(t, ts.URL+"/v1/build", buildBody(t, nil))
		refused(t, resp, data, 500, CodeBuildFailed)
	}
	if entries, _ := os.ReadDir(s.WorkDir); len(entries) != 0 {
		t.Errorf("left %v", entries)
	}
}

func TestAFailedBuildCarriesItsLog(t *testing.T) {
	b := &fakeBuilder{build: func(context.Context, string, *twa.Request) (string, error) {
		return "", &twa.BuildError{Message: "Gradle failed: boom", Log: "the last lines\n"}
	}}
	ts, _ := newServer(t, b, nil)
	resp, data := post(t, ts.URL+"/v1/build", buildBody(t, nil))
	r := refused(t, resp, data, 500, CodeBuildFailed)
	if r.Error.Message != "Gradle failed: boom" || r.Error.Log != "the last lines\n" {
		t.Errorf("%+v", r.Error)
	}

	b.build = func(context.Context, string, *twa.Request) (string, error) {
		return "", twa.Invalid("icon_svg", "could not be drawn")
	}
	resp, data = post(t, ts.URL+"/v1/build", buildBody(t, nil))
	if r := refused(t, resp, data, 400, CodeInvalid); r.Error.Message != "icon_svg: could not be drawn" {
		t.Errorf("%q", r.Error.Message)
	}
}

func TestABuildHasItsTime(t *testing.T) {
	var deadline time.Time
	b := &fakeBuilder{build: func(ctx context.Context, dir string, r *twa.Request) (string, error) {
		deadline, _ = ctx.Deadline()
		return "", &twa.BuildError{Message: "x"}
	}}
	ts, s := newServer(t, b, nil)
	start := time.Now()
	post(t, ts.URL+"/v1/build", buildBody(t, nil))
	if d := deadline.Sub(start); d < DefaultBuildTimeout-5*time.Second || d > DefaultBuildTimeout+5*time.Second {
		t.Errorf("a build has %s, want %s", d, s.BuildTimeout)
	}
}

func TestAbortStopsTheBuildUnderWay(t *testing.T) {
	started := make(chan struct{})
	b := &fakeBuilder{build: func(ctx context.Context, dir string, r *twa.Request) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err() // as twa.Builder answers a build its caller stopped
	}}
	ts, s := newServer(t, b, nil)
	go func() { <-started; s.Abort() }()
	resp, data := post(t, ts.URL+"/v1/build", buildBody(t, nil))
	r := refused(t, resp, data, 500, CodeBuildFailed)
	if !strings.Contains(r.Error.Message, "stopping") {
		t.Errorf("%q", r.Error.Message)
	}
}

func TestRemoveLeftovers(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{WorkPrefix + "1", "rak-keystore-2", "another"} {
		if err := os.MkdirAll(filepath.Join(dir, name, "app"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	RemoveLeftovers(dir)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "another" {
		t.Errorf("%v", entries)
	}
}
