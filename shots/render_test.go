package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These tests run a real Chromium: SHOTS_TEST_CHROME's, else one found on
// the machine (Playwright's headless shell, or a Chromium on the PATH).
// Without one they are skipped.
func findChromium(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("SHOTS_TEST_CHROME"); p != "" {
		return p
	}
	for _, pattern := range []string{
		"/opt/pw-browsers/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell",
		"/opt/pw-browsers/chromium-*/chrome-linux*/chrome",
		"/headless-shell/headless-shell",
	} {
		if found, _ := filepath.Glob(pattern); len(found) > 0 {
			return found[len(found)-1]
		}
	}
	for _, name := range []string{"headless-shell", "chromium", "chromium-browser", "google-chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("no Chromium found: set SHOTS_TEST_CHROME to run the picture tests")
	return ""
}

// testFont is a font file of the machine's, for a web font to load.
func testFont(t *testing.T) []byte {
	t.Helper()
	for _, pattern := range []string{"/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf", "/usr/share/fonts/truetype/*/*.ttf",
		"/usr/share/fonts/*/*/*.ttf", "/usr/share/fonts/*/*.ttf"} {
		found, _ := filepath.Glob(pattern)
		for _, f := range found {
			if raw, err := os.ReadFile(f); err == nil && len(raw) > 1000 {
				return raw
			}
		}
	}
	t.Skip("no font file found on the machine for a web font")
	return nil
}

// assets is a public host's files, as a design asks for them (Google Fonts'
// stylesheet and font, a photo), served without a network; anything else
// is the real fetcher's, which reaches public addresses alone.
type assets struct {
	host  string
	files map[string]func() Resource
	next  Fetcher

	mu    sync.Mutex
	asked []string
}

func (a *assets) Fetch(ctx context.Context, method, rawURL string, header http.Header) (Resource, error) {
	a.mu.Lock()
	a.asked = append(a.asked, rawURL)
	a.mu.Unlock()
	prefix := "https://" + a.host
	if strings.HasPrefix(rawURL, prefix+"/") {
		if f, ok := a.files[strings.TrimPrefix(rawURL, prefix)]; ok {
			return f(), nil
		}
		return Resource{Status: 404, Header: http.Header{"Content-Type": {"text/plain"}}}, nil
	}
	return a.next.Fetch(ctx, method, rawURL, header)
}

func (a *assets) askedFor() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.asked...)
}

func redPNG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			img.Set(x, y, color.RGBA{R: 230, G: 20, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func startRenderer(t *testing.T, f Fetcher) *Renderer {
	t.Helper()
	r := &Renderer{ExecPath: findChromium(t), Fetcher: f, Timeout: 30 * time.Second}
	if err := r.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	return r
}

const designHead = `<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="https://fonts.rak-test.dev/css2?family=Test">
<style>
  body { margin: 0; background: #fbf6ee; color: #2b1d12; font-family: 'Test Font', serif; }
  .photo { position: absolute; top: 0; left: 0; width: 200px; height: 100px; }
  h1 { margin: 130px 16px 0; font-size: 40px; }
</style></head>`

// A design with a web font and a photo, through the API as the bot asks
// for it: a JPEG of its first screen at a phone's width, taken once its
// stylesheet, font and photo are there.
func TestAPictureOfADesignWithAWebFontAndAPhoto(t *testing.T) {
	font, photo := testFont(t), redPNG(t)
	a := &assets{host: "fonts.rak-test.dev", next: NewPublicFetcher(Guard{}, nil), files: map[string]func() Resource{
		"/css2?family=Test": func() Resource {
			return Resource{Status: 200, Header: http.Header{"Content-Type": {"text/css; charset=utf-8"}},
				Body: []byte(`@font-face { font-family: 'Test Font'; src: url(https://fonts.rak-test.dev/test.ttf) format('truetype'); }`)}
		},
		"/test.ttf": func() Resource {
			// Slow, as a font over the network is: the picture waits for it.
			time.Sleep(400 * time.Millisecond)
			return Resource{Status: 200, Header: http.Header{"Content-Type": {"font/ttf"}, "Access-Control-Allow-Origin": {"*"}}, Body: font}
		},
		"/photo.png": func() Resource {
			time.Sleep(300 * time.Millisecond)
			return Resource{Status: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: photo}
		},
	}}
	r := startRenderer(t, a)
	srv := httptest.NewServer(NewServer(r, 2, nil).Handler())
	defer srv.Close()

	page := designHead + `<body><img class="photo" src="https://fonts.rak-test.dev/photo.png" alt="">
<h1>Rosie’s Cakes — नमस्ते</h1><p>Order a cake for ₹450.</p></body></html>`
	body, _ := json.Marshal(map[string]any{"html": page})
	resp, err := http.Post(srv.URL+"/v1/shot", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("%d %s", resp.StatusCode, raw)
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 780 || b.Dy() != 1688 {
		t.Fatalf("the picture is %dx%d, not 390x844 at 2", b.Dx(), b.Dy())
	}
	// The photo is in it, where the page put it.
	if r, g, b, _ := img.At(100, 60).RGBA(); r>>8 < 180 || g>>8 > 80 || b>>8 > 80 {
		t.Fatalf("no photo at its place: %d %d %d", r>>8, g>>8, b>>8)
	}
	// And the page's background beside it.
	if r, g, b, _ := img.At(700, 1600).RGBA(); r>>8 < 240 || g>>8 < 235 || b>>8 < 225 {
		t.Fatalf("not the page's background: %d %d %d", r>>8, g>>8, b>>8)
	}
	asked := strings.Join(a.askedFor(), "\n")
	for _, want := range []string{"/css2?family=Test", "/test.ttf", "/photo.png"} {
		if !strings.Contains(asked, want) {
			t.Fatalf("%s was not asked for:\n%s", want, asked)
		}
	}

	// The same page without its font is another picture: the font was used.
	a.files["/test.ttf"] = func() Resource {
		return Resource{Status: 404, Header: http.Header{"Access-Control-Allow-Origin": {"*"}}}
	}
	without, err := r.Render(context.Background(), Shot{HTML: page, Width: 390, Height: 844, Scale: 2, Quality: 80})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(without, raw) {
		t.Fatal("the font made no difference to the picture")
	}
}

// A design that asks for what is inside RAK's network, by every way a page
// can ask: none of it reaches anything. The canary listens on loopback, as
// a pod's own services and its node's metadata server would, and counts
// every connection made to it, not only every request.
func TestADesignReachesNothingInside(t *testing.T) {
	var conns, hits atomic.Int64
	canary := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "secret")
	}))
	canary.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	canary.Start()
	defer canary.Close()
	in := canary.URL // http://127.0.0.1:<port>
	port := in[strings.LastIndex(in, ":")+1:]

	photo := redPNG(t)
	a := &assets{host: "fonts.rak-test.dev", next: NewPublicFetcher(Guard{}, nil), files: map[string]func() Resource{
		"/css2?family=Test": func() Resource {
			return Resource{Status: 200, Header: http.Header{"Content-Type": {"text/css"}},
				Body: []byte(`@import url(` + in + `/imported.css); body { background-image: url(` + in + `/from-a-stylesheet.png); }`)}
		},
		"/photo.png": func() Resource {
			return Resource{Status: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: photo}
		},
		// A public file that sends the page on inside.
		"/moved.png": func() Resource {
			return Resource{Status: 302, Header: http.Header{"Location": {in + "/redirected.png"}}}
		},
	}}
	r := startRenderer(t, a)

	page := designHead + fmt.Sprintf(`<link rel="preconnect" href="%[1]s"><link rel="dns-prefetch" href="%[1]s">
<link rel="prefetch" href="%[1]s/prefetch"><link rel="preload" as="image" href="%[1]s/preload.png">
<link rel="stylesheet" href="%[1]s/secret.css"><link rel="icon" href="%[1]s/favicon.ico">
<style>@import url("http://localhost:%[2]s/import.css"); .a { background: url(%[1]s/background.png); }
@font-face { font-family: Inside; src: url(%[1]s/font.woff2); } .b { font-family: Inside; }</style>
<body>
<img class="photo" src="https://fonts.rak-test.dev/photo.png" alt="">
<img src="%[1]s/secret"><img src="http://169.254.169.254/latest/meta-data/iam/security-credentials/">
<img src="http://metadata.google.internal/computeMetadata/v1/"><img src="http://localhost:%[2]s/x">
<img src="http://[::1]:%[2]s/x"><img src="https://fonts.rak-test.dev/moved.png">
<img srcset="%[1]s/srcset.png 2x"><picture><source srcset="%[1]s/source.png"><img src="data:,"></picture>
<div class="a b">Inside</div>
<iframe src="%[1]s/frame"></iframe><object data="%[1]s/object"></object><embed src="%[1]s/embed">
<video src="%[1]s/video.mp4" poster="%[1]s/poster.png"></video><audio src="%[1]s/audio.mp3"></audio>
<svg width="10" height="10"><image href="%[1]s/svg.png" width="10" height="10"/></svg>
<form action="%[1]s/form" method="post"><input type="image" src="%[1]s/input.png"></form>
<a ping="%[1]s/ping" href="%[1]s/link">link</a>
<script>fetch("%[1]s/script"); new Image().src = "%[1]s/script-img"; navigator.sendBeacon("%[1]s/beacon");</script>
<script src="%[1]s/script.js"></script>
</body></html>`, in, port)
	shot, err := r.Render(context.Background(), Shot{HTML: page, Width: 390, Height: 844, Scale: 1, Quality: 70})
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(shot))
	if err != nil || img.Bounds().Dx() != 390 {
		t.Fatalf("%v %v", err, img.Bounds())
	}
	// The public photo is there: the page loaded, and only the inside was
	// refused.
	if r, _, _, _ := img.At(50, 30).RGBA(); r>>8 < 180 {
		t.Fatal("the public photo is not in the picture")
	}
	// A moment for anything late.
	time.Sleep(500 * time.Millisecond)
	if n, c := hits.Load(), conns.Load(); n != 0 || c != 0 {
		t.Fatalf("the canary was reached: %d requests, %d connections", n, c)
	}
	asked := strings.Join(a.askedFor(), "\n")
	for _, want := range []string{in + "/secret", "169.254.169.254", in + "/redirected.png"} {
		if !strings.Contains(asked, want) {
			t.Errorf("%s was not even asked for (and refused):\n%s", want, asked)
		}
	}
	for _, never := range []string{"/script", "/frame", "/beacon", "/ping"} {
		if strings.Contains(asked, never) {
			t.Errorf("%s was asked for: only styles, fonts and pictures are\n%s", never, asked)
		}
	}
}
