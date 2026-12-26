package kit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestATicketIsGivenForAnAppsKeyAndTakesOneUpload(t *testing.T) {
	k := newMediaTestKit(t, nil)
	tk := k.ticket("bakery")

	if tk.MaxBytes != 10<<20 {
		t.Errorf("max_bytes %d, want %d", tk.MaxBytes, 10<<20)
	}
	if want := k.now.Add(10 * time.Minute).Format(time.RFC3339); tk.ExpiresAt != want {
		t.Errorf("expires_at %q, want %q", tk.ExpiresAt, want)
	}
	if want := mediaTestPublicURL + "/v1/media?ticket=" + url.QueryEscape(tk.Ticket); tk.UploadURL != want {
		t.Errorf("upload_url %q, want %q", tk.UploadURL, want)
	}
	got, err := parseMediaTicket(k.secret, tk.Ticket)
	if err != nil || got.Slug != "bakery" || got.MaxBytes != 10<<20 || !got.Expires.Equal(k.now.Add(10*time.Minute)) {
		t.Fatalf("the ticket reads %+v, %v", got, err)
	}

	src := mediaJPEG(t, mediaHalves(64, 48, mediaRed, mediaBlue))
	rec := k.upload(tk.Ticket, mediaBakeryOrigin, src)
	if rec.Code != http.StatusOK {
		t.Fatalf("the upload: %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != mediaBakeryOrigin {
		t.Errorf("Access-Control-Allow-Origin %q, want the app's origin", got)
	}
	var up mediaUploadAnswer
	mediaDecode(t, rec, &up)
	if !strings.HasPrefix(up.URL, mediaTestPublicURL+"/media/bakery/") || !strings.HasSuffix(up.URL, ".jpg") {
		t.Errorf("url %q", up.URL)
	}
	if up.Width != 64 || up.Height != 48 || up.ContentType != "image/jpeg" || up.Bytes <= 0 {
		t.Errorf("answer %+v", up)
	}

	// It is kept, recorded, counted, and served.
	file := k.get(up.URL)
	if file.Code != http.StatusOK || int64(file.Body.Len()) != up.Bytes {
		t.Fatalf("GET %s: %d, %d bytes", up.URL, file.Code, file.Body.Len())
	}
	img := mediaDecodeAs(t, up.ContentType, file.Body.Bytes())
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 48 {
		t.Errorf("the image kept is %v", b)
	}
	object := "apps/bakery/" + up.URL[strings.LastIndex(up.URL, "/")+1:]
	m, err := k.store.Media(context.Background(), object)
	if err != nil || m.Slug != "bakery" || m.Bytes != up.Bytes || m.Width != 64 || m.Height != 48 ||
		m.ContentType != "image/jpeg" || !m.CreatedAt.Equal(k.now) {
		t.Errorf("the record %+v, %v", m, err)
	}
	if used := k.quota.Used("bakery", KindUpload, k.now); used != up.Bytes {
		t.Errorf("the quota counted %d, want %d", used, up.Bytes)
	}

	// Once.
	mediaWantError(t, k.upload(tk.Ticket, mediaBakeryOrigin, src), http.StatusBadRequest, "bad_ticket")
	if len(k.store.All()) != 1 {
		t.Errorf("%d uploads recorded, want 1", len(k.store.All()))
	}
}

func TestATicketNeedsTheAppsKey(t *testing.T) {
	k := newMediaTestKit(t, nil)
	mediaWantError(t, k.askTicket(""), http.StatusUnauthorized, "bad_key")
	mediaWantError(t, k.askTicket(AppKey([]byte("another secret"), "bakery")), http.StatusUnauthorized, "bad_key")
	// A key RAK made, for an app it has no project for.
	mediaWantError(t, k.askTicket(AppKey(k.secret, "nobody")), http.StatusUnauthorized, "bad_key")
}

func TestAnExpiredTicketIsRefused(t *testing.T) {
	k := newMediaTestKit(t, nil)
	tk := k.ticket("bakery")
	k.now = k.now.Add(10 * time.Minute)
	rec := k.upload(tk.Ticket, mediaBakeryOrigin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)))
	mediaWantError(t, rec, http.StatusBadRequest, "bad_ticket")
	// The app's own page is told why.
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != mediaBakeryOrigin {
		t.Errorf("Access-Control-Allow-Origin %q on an expired ticket's refusal", got)
	}
	if len(k.store.All()) != 0 {
		t.Error("an expired ticket's upload was kept")
	}
}

func TestAForgedTicketIsRefused(t *testing.T) {
	k := newMediaTestKit(t, nil)
	tk := k.ticket("bakery")
	parts := strings.Split(tk.Ticket, ".")

	// The florist's name written into the bakery's ticket, its mac kept.
	claims, _ := json.Marshal(mediaTicketClaims{App: "florist", Nonce: "aaaa", Expires: k.now.Add(time.Hour).Unix(), MaxBytes: 10 << 20})
	renamed := parts[0] + "." + base64.RawURLEncoding.EncodeToString(claims) + "." + parts[2]
	// A ticket signed with another secret.
	otherSecret := signMediaTicket([]byte("not the kit's"), MediaTicket{Slug: "bakery", Nonce: "bbbb", Expires: k.now.Add(time.Hour), MaxBytes: 10 << 20})
	// Its mac changed by a character.
	mac := []byte(parts[2])
	mac[0] ^= 1
	flipped := parts[0] + "." + parts[1] + "." + string(mac)

	for name, ticket := range map[string]string{
		"renamed":       renamed,
		"another key":   otherSecret,
		"a changed mac": flipped,
		"no mac":        parts[0] + "." + parts[1],
		"another kind":  "rkt2." + parts[1] + "." + parts[2],
		"nonsense":      "hello",
		"none":          "",
		"too long":      tk.Ticket + strings.Repeat("A", 600),
	} {
		t.Run(name, func(t *testing.T) {
			rec := k.upload(ticket, mediaFloristOrigin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)))
			mediaWantError(t, rec, http.StatusBadRequest, "bad_ticket")
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("Access-Control-Allow-Origin %q on a forged ticket", got)
			}
		})
	}
	if len(k.store.All()) != 0 {
		t.Error("a forged ticket's upload was kept")
	}
	// The bakery's own still works: the refusals spent nothing of it.
	if rec := k.upload(tk.Ticket, mediaBakeryOrigin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed))); rec.Code != http.StatusOK {
		t.Fatalf("the real ticket after the forgeries: %d %s", rec.Code, rec.Body)
	}
}

func TestAnotherAppsTicketIsRefusedFromThisAppsPages(t *testing.T) {
	k := newMediaTestKit(t, nil)
	florists := k.ticket("florist")

	rec := k.upload(florists.Ticket, mediaBakeryOrigin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)))
	mediaWantError(t, rec, http.StatusForbidden, "bad_origin")
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin %q for another app's page", got)
	}
	if len(k.store.All()) != 0 {
		t.Fatal("it was kept")
	}

	// Refused before it was spent: the florist's own page may still use it,
	// and what it uploads is the florist's.
	up := mediaUploadAnswer{}
	rec = k.upload(florists.Ticket, mediaFloristOrigin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)))
	if rec.Code != http.StatusOK {
		t.Fatalf("from the florist's page: %d %s", rec.Code, rec.Body)
	}
	mediaDecode(t, rec, &up)
	if !strings.HasPrefix(up.URL, mediaTestPublicURL+"/media/florist/") {
		t.Errorf("kept at %s", up.URL)
	}
	if k.quota.Used("florist", KindUpload, k.now) != up.Bytes || k.quota.Used("bakery", KindUpload, k.now) != 0 {
		t.Error("counted against the wrong app")
	}
}

func TestUploadsAreTakenOnlyFromTheAppsOrigins(t *testing.T) {
	k := newMediaTestKit(t, nil)
	tk := k.ticket("bakery")

	preflight := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodOptions, "/v1/media?ticket="+url.QueryEscape(tk.Ticket), nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "content-type")
		return k.do(req)
	}

	t.Run("the app's origin, preflight", func(t *testing.T) {
		rec := preflight(mediaBakeryOrigin)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status %d %s", rec.Code, rec.Body)
		}
		h := rec.Header()
		for name, want := range map[string]string{
			"Access-Control-Allow-Origin":  mediaBakeryOrigin,
			"Access-Control-Allow-Methods": "POST, OPTIONS",
			"Access-Control-Allow-Headers": "Content-Type",
			"Vary":                         "Origin",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s %q, want %q", name, got, want)
			}
		}
	})

	for name, origin := range map[string]string{
		"another site":         "https://evil.example.net",
		"its host over http":   "http://bakery.example.com",
		"another port":         "https://bakery.example.com:8443",
		"a subdomain of it":    "https://www.bakery.example.com",
		"a sandboxed frame":    "null",
		"no origin (no page)":  "",
		"another app's origin": mediaFloristOrigin,
	} {
		t.Run(name, func(t *testing.T) {
			rec := preflight(origin)
			mediaWantError(t, rec, http.StatusForbidden, "bad_origin")
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("Access-Control-Allow-Origin %q on a preflight", got)
			}
			rec = k.upload(tk.Ticket, origin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)))
			mediaWantError(t, rec, http.StatusForbidden, "bad_origin")
			for _, h := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Methods"} {
				if got := rec.Header().Get(h); got != "" {
					t.Errorf("%s %q on a refused upload", h, got)
				}
			}
		})
	}
	if len(k.store.All()) != 0 {
		t.Fatal("an upload from elsewhere was kept")
	}
	// None of those spent it.
	if rec := k.upload(tk.Ticket, mediaBakeryOrigin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed))); rec.Code != http.StatusOK {
		t.Fatalf("from the app's page afterwards: %d %s", rec.Code, rec.Body)
	}
}

func TestEachKindOfImageIsReadAndWrittenAgain(t *testing.T) {
	k := newMediaTestKit(t, nil)
	for _, c := range []struct {
		name   string
		file   []byte
		w, h   int
		colour color.NRGBA // of the image's middle
	}{
		{"jpeg", mediaJPEG(t, mediaHalves(120, 80, mediaRed, mediaRed)), 120, 80, mediaRed},
		{"an opaque png", mediaPNG(t, mediaHalves(90, 60, mediaBlue, mediaBlue)), 90, 60, mediaBlue},
		// A GIF's first frame alone.
		{"an animated gif", mediaGIF(t, 50, 40, mediaGreen, mediaRed, mediaBlue), 50, 40, mediaGreen},
		{"a lossless webp", mediaWebP(70, 30, mediaBlue), 70, 30, mediaBlue},
	} {
		t.Run(c.name, func(t *testing.T) {
			up := k.uploaded("bakery", mediaBakeryOrigin, c.file)
			if up.ContentType != "image/jpeg" || up.Width != c.w || up.Height != c.h {
				t.Fatalf("answer %+v", up)
			}
			file := k.get(up.URL)
			img := mediaDecodeAs(t, file.Header().Get("Content-Type"), file.Body.Bytes())
			if got := img.At(c.w/2, c.h/2); !mediaIsNear(got, c.colour) {
				t.Errorf("its middle is %v, want about %v", got, c.colour)
			}
		})
	}
}

func TestAnImageWithTransparencyStaysPNG(t *testing.T) {
	k := newMediaTestKit(t, nil)
	clear := color.NRGBA{R: 255, G: 255, B: 255, A: 0}
	half := color.NRGBA{R: 20, G: 40, B: 230, A: 128}
	for name, file := range map[string][]byte{
		"png":  mediaPNG(t, mediaHalves(40, 20, mediaRed, clear)),
		"webp": mediaWebP(40, 20, half),
	} {
		t.Run(name, func(t *testing.T) {
			up := k.uploaded("bakery", mediaBakeryOrigin, file)
			if up.ContentType != "image/png" || !strings.HasSuffix(up.URL, ".png") || up.Width != 40 || up.Height != 20 {
				t.Fatalf("answer %+v", up)
			}
			img := mediaDecodeAs(t, "image/png", k.get(up.URL).Body.Bytes())
			_, _, _, a := img.At(30, 10).RGBA()
			if name == "png" && (a != 0 || !mediaIsNear(img.At(5, 10), mediaRed)) {
				t.Errorf("the clear half's alpha is %d, the red half %v", a, img.At(5, 10))
			}
			if name == "webp" && !mediaIsNear(img.At(30, 10), half) {
				t.Errorf("the half-clear pixel is %v", img.At(30, 10))
			}
		})
	}
}

func TestWhatAJPEGCarriedIsDropped(t *testing.T) {
	k := newMediaTestKit(t, nil)
	const secret = "PhoneCam GPS 12.9716N 77.5946E"
	src := mediaWithEXIF(mediaJPEG(t, mediaHalves(40, 20, mediaRed, mediaBlue)), binary.LittleEndian, 1, secret)
	if !bytes.Contains(src, []byte(secret)) || readJPEGFacts(src).orientation != 1 {
		t.Fatal("the test's file carries no EXIF")
	}
	up := k.uploaded("bakery", mediaBakeryOrigin, src)
	kept := k.get(up.URL).Body.Bytes()
	for _, s := range []string{secret, "Exif", "GPS", "JFIF"} {
		if bytes.Contains(kept, []byte(s)) {
			t.Errorf("the image kept still carries %q", s)
		}
	}
	if up.Width != 40 || up.Height != 20 {
		t.Errorf("answer %+v", up)
	}
}

func TestAJPEGIsTurnedAsItsEXIFSays(t *testing.T) {
	k := newMediaTestKit(t, nil)
	// Stored 40×20, red on the left and blue on the right.
	stored := mediaJPEG(t, mediaHalves(40, 20, mediaRed, mediaBlue))
	for _, c := range []struct {
		orientation        uint16
		order              mediaByteOrder
		w, h               int
		first, second      image.Point // where red, then blue, are shown
		firstName, secName string
	}{
		{1, binary.LittleEndian, 40, 20, image.Pt(5, 10), image.Pt(35, 10), "left", "right"},
		{3, binary.BigEndian, 40, 20, image.Pt(35, 10), image.Pt(5, 10), "right", "left"},
		{6, binary.BigEndian, 20, 40, image.Pt(10, 5), image.Pt(10, 35), "top", "bottom"},
		{8, binary.LittleEndian, 20, 40, image.Pt(10, 35), image.Pt(10, 5), "bottom", "top"},
		{2, binary.LittleEndian, 40, 20, image.Pt(35, 10), image.Pt(5, 10), "right", "left"},
	} {
		up := k.uploaded("bakery", mediaBakeryOrigin, mediaWithEXIF(stored, c.order, c.orientation, "cam"))
		if up.Width != c.w || up.Height != c.h {
			t.Errorf("orientation %d: %d×%d, want %d×%d", c.orientation, up.Width, up.Height, c.w, c.h)
			continue
		}
		img := mediaDecodeAs(t, up.ContentType, k.get(up.URL).Body.Bytes())
		if !mediaIsNear(img.At(c.first.X, c.first.Y), mediaRed) || !mediaIsNear(img.At(c.second.X, c.second.Y), mediaBlue) {
			t.Errorf("orientation %d: red should be shown %s and blue %s; %v at %v, %v at %v", c.orientation,
				c.firstName, c.secName, img.At(c.first.X, c.first.Y), c.first, img.At(c.second.X, c.second.Y), c.second)
		}
	}
}

func TestAFileThatIsNoImageIsRefused(t *testing.T) {
	k := newMediaTestKit(t, nil)
	png := mediaPNG(t, mediaHalves(10, 10, mediaRed, mediaRed))
	for name, file := range map[string][]byte{
		"text":            []byte("Dear customer, this is not a photo."),
		"svg":             []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html":            []byte("<!doctype html><title>x</title>"),
		"empty":           {},
		"a png cut short": png[:40],
		"a jpeg's start":  {0xFF, 0xD8, 0xFF, 0xE0, 0, 16},
		"riff, not webp":  []byte("RIFF\x10\x00\x00\x00WAVEfmt "),
	} {
		t.Run(name, func(t *testing.T) {
			mediaWantError(t, k.upload(k.ticket("bakery").Ticket, mediaBakeryOrigin, file), http.StatusBadRequest, "not_an_image")
		})
	}
	if len(k.store.All()) != 0 || k.quota.Used("bakery", KindUpload, k.now) != 0 {
		t.Error("something was kept or counted")
	}
}

func TestAnUploadWithoutItsFileIsRefused(t *testing.T) {
	k := newMediaTestKit(t, nil)
	body, contentType := mediaMultipart(t, "photo", mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)))
	req := httptest.NewRequest(http.MethodPost, "/v1/media?ticket="+url.QueryEscape(k.ticket("bakery").Ticket), body)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Origin", mediaBakeryOrigin)
	mediaWantError(t, k.do(req), http.StatusBadRequest, "bad_request")

	req = httptest.NewRequest(http.MethodPost, "/v1/media?ticket="+url.QueryEscape(k.ticket("bakery").Ticket),
		bytes.NewReader(mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed))))
	req.Header.Set("Content-Type", "image/jpeg")
	req.Header.Set("Origin", mediaBakeryOrigin)
	mediaWantError(t, k.do(req), http.StatusBadRequest, "bad_request")
}

func TestAFileOverTenMiBIsRefused(t *testing.T) {
	k := newMediaTestKit(t, nil)
	big := append(mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)), make([]byte, 10<<20)...)
	mediaWantError(t, k.upload(k.ticket("bakery").Ticket, mediaBakeryOrigin, big), http.StatusRequestEntityTooLarge, "too_large")
	if len(k.store.All()) != 0 {
		t.Error("it was kept")
	}
}

func TestAnImageOverFortyMegapixelsIsRefusedBeforeItIsDecoded(t *testing.T) {
	k := newMediaTestKit(t, nil)
	start := time.Now()
	e := mediaWantError(t, k.upload(k.ticket("bakery").Ticket, mediaBakeryOrigin, mediaPNGHeader(8000, 5001)),
		http.StatusRequestEntityTooLarge, "too_large")
	if !strings.Contains(e.Error, "8000×5001") {
		t.Errorf("the refusal %q does not say how large", e.Error)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("it took long enough to have been decoded")
	}
	// Exactly 40 megapixels is let through to the decoder, which finds no
	// image there.
	mediaWantError(t, k.upload(k.ticket("bakery").Ticket, mediaBakeryOrigin, mediaPNGHeader(8000, 5000)),
		http.StatusBadRequest, "not_an_image")
}

func TestTheLongestSideIsBroughtDownTo2000(t *testing.T) {
	k := newMediaTestKit(t, nil)
	clear := color.NRGBA{}
	for _, c := range []struct {
		name        string
		file        []byte
		w, h        int
		contentType string
	}{
		{"a wide jpeg", mediaJPEG(t, mediaHalves(3000, 1200, mediaRed, mediaBlue)), 2000, 800, "image/jpeg"},
		{"a tall transparent png", mediaPNG(t, mediaHalves(300, 3000, mediaRed, clear)), 200, 2000, "image/png"},
		{"a side of exactly 2000", mediaPNG(t, mediaHalves(2000, 16, mediaBlue, mediaBlue)), 2000, 16, "image/jpeg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			up := k.uploaded("bakery", mediaBakeryOrigin, c.file)
			if up.Width != c.w || up.Height != c.h || up.ContentType != c.contentType {
				t.Fatalf("answer %+v, want %d×%d %s", up, c.w, c.h, c.contentType)
			}
			img := mediaDecodeAs(t, up.ContentType, k.get(up.URL).Body.Bytes())
			if b := img.Bounds(); b.Dx() != c.w || b.Dy() != c.h {
				t.Errorf("kept at %v", b)
			}
		})
	}
	// And turned after: a tall photo stored wide is brought down by its
	// longest side either way.
	turned := mediaWithEXIF(mediaJPEG(t, mediaHalves(3000, 1500, mediaRed, mediaBlue)), binary.BigEndian, 6, "cam")
	if up := k.uploaded("bakery", mediaBakeryOrigin, turned); up.Width != 1000 || up.Height != 2000 {
		t.Errorf("a turned photo: %d×%d, want 1000×2000", up.Width, up.Height)
	}
}

func TestUploadsAreHeldToTheirQuota(t *testing.T) {
	k := newMediaTestKit(t, func(c *Config) { c.Quotas.UploadBytes = 30 << 10 })
	small := mediaJPEG(t, mediaHalves(64, 64, mediaRed, mediaRed))
	first := k.uploaded("bakery", mediaBakeryOrigin, small)

	noisy := mediaJPEG(t, mediaNoise(200, 200)) // well past what is left
	rec := k.upload(k.ticket("bakery").Ticket, mediaBakeryOrigin, noisy)
	e := mediaWantError(t, rec, http.StatusTooManyRequests, "quota_reached")
	// Fourteen hours to midnight UTC.
	var wait struct {
		RetryAfter int64 `json:"retry_after"`
	}
	mediaDecode(t, rec, &wait)
	if wait.RetryAfter != 14*3600 || rec.Header().Get("Retry-After") != "50400" {
		t.Errorf("retry_after %d, Retry-After %q", wait.RetryAfter, rec.Header().Get("Retry-After"))
	}
	// Which allowance (30 KiB, said in MiB), and when it starts again.
	for _, s := range []string{"0.029296875 MiB of image uploads", "2026-11-26 00:00 UTC"} {
		if !strings.Contains(e.Error, s) {
			t.Errorf("the refusal %q does not say %q", e.Error, s)
		}
	}
	if used := k.quota.Used("bakery", KindUpload, k.now); used != first.Bytes {
		t.Errorf("used %d, want only the first upload's %d", used, first.Bytes)
	}
	if len(k.store.All()) != 1 {
		t.Errorf("%d kept", len(k.store.All()))
	}
	// Another app's allowance is its own, and tomorrow is another day.
	k.uploaded("florist", mediaFloristOrigin, noisy)
	k.now = k.now.Add(14 * time.Hour)
	k.uploaded("bakery", mediaBakeryOrigin, noisy)
}

func TestAnImageIsServedAsTheKitKeptIt(t *testing.T) {
	k := newMediaTestKit(t, nil)
	up := k.uploaded("bakery", mediaBakeryOrigin, mediaPNG(t, mediaHalves(30, 30, mediaRed, color.NRGBA{})))
	rec := k.get(up.URL)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET: %d", rec.Code)
	}
	for name, want := range map[string]string{
		"Content-Type":            "image/png",
		"Cache-Control":           "public, max-age=31536000, immutable",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'",
		"Content-Length":          strconv.FormatInt(up.Bytes, 10),
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s %q, want %q", name, got, want)
		}
	}
	// HEAD says the same and sends nothing.
	head := k.do(httptest.NewRequest(http.MethodHead, strings.TrimPrefix(up.URL, mediaTestPublicURL), nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Type") != "image/png" {
		t.Errorf("HEAD: %d, %d bytes, %q", head.Code, head.Body.Len(), head.Header().Get("Content-Type"))
	}

	missing := strings.Repeat("a", 26) + ".jpg"
	for _, path := range []string{
		"/media/bakery/" + missing,  // a name the kit could have given
		"/media/florist/" + missing, // another app's
		"/media/nobody/" + missing,
	} {
		mediaWantError(t, k.do(httptest.NewRequest(http.MethodGet, path, nil)), http.StatusNotFound, "not_found")
	}
	// Another app's path to this one's file.
	file := up.URL[strings.LastIndex(up.URL, "/")+1:]
	mediaWantError(t, k.do(httptest.NewRequest(http.MethodGet, "/media/florist/"+file, nil)), http.StatusNotFound, "not_found")
}

func TestNoPathLeavesTheApps(t *testing.T) {
	k := newMediaTestKit(t, nil)
	up := k.uploaded("bakery", mediaBakeryOrigin, mediaJPEG(t, mediaHalves(8, 8, mediaRed, mediaRed)))
	file := up.URL[strings.LastIndex(up.URL, "/")+1:]

	// Files a path out of apps/<slug>/ would reach, inside the folder and
	// beside it.
	const secret = "SECRET-NOT-AN-IMAGE"
	for _, p := range []string{
		filepath.Join(k.dir, "secret.jpg"),
		filepath.Join(k.dir, "apps", "secret.jpg"),
		filepath.Join(filepath.Dir(k.dir), "secret.jpg"),
		filepath.Join(k.dir, "apps", "bakery", "."+file+".content-type.jpg"),
	} {
		if err := os.WriteFile(p, []byte(secret), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{
		"/media/bakery/../secret.jpg",
		"/media/bakery/../../secret.jpg",
		"/media/bakery/..%2Fsecret.jpg",
		"/media/bakery/..%2F..%2Fsecret.jpg",
		"/media/bakery/%2e%2e%2f%2e%2e%2fsecret.jpg",
		"/media/..%2F..%2F/secret.jpg",
		"/media/../secret.jpg",
		"/media/bakery%2F..%2F../secret.jpg",
		"/media/apps/secret.jpg",
		"/media/bakery/secret.jpg",
		"/media/bakery/." + file + ".content-type.jpg",
		"/media/bakery/" + file + "%00.jpg",
		"/media/bakery/" + strings.ToUpper(file),
		"/media/Bakery/" + file,
		"/media/bakery/" + file + "/",
		"/media/bakery/" + strings.TrimSuffix(file, ".jpg") + ".svg",
	} {
		rec := k.do(httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusOK || bytes.Contains(rec.Body.Bytes(), []byte(secret)) {
			t.Errorf("GET %s: %d %q", path, rec.Code, rec.Body)
		}
	}
}

func TestAnUploadIsDeletedWithItsOwnKeyAlone(t *testing.T) {
	k := newMediaTestKit(t, nil)
	src := mediaJPEG(t, mediaHalves(16, 16, mediaRed, mediaBlue))
	one, other := k.uploaded("bakery", mediaBakeryOrigin, src), k.uploaded("bakery", mediaBakeryOrigin, src)
	if one.DeleteKey == "" || one.DeleteKey == other.DeleteKey {
		t.Fatalf("delete keys %q and %q", one.DeleteKey, other.DeleteKey)
	}
	// The app's key is publishable, and an image's address is in its pages.
	for name, key := range map[string]string{
		"none": "", "the app's key": AppKey(k.secret, "bakery"), "another image's": other.DeleteKey,
		"a ticket": k.ticket("bakery").Ticket, "one from another secret": mediaDeleteKey([]byte("another"), mediaObject("bakery", one.URL[strings.LastIndex(one.URL, "/")+1:])),
	} {
		mediaWantError(t, k.delete(one.URL, key), http.StatusForbidden, "bad_delete_key")
		if rec := k.get(one.URL); rec.Code != http.StatusOK {
			t.Fatalf("with %s the image went: %d", name, rec.Code)
		}
	}
	// Twice: an app that did not hear the first answer asks again.
	for range 2 {
		if rec := k.delete(one.URL, one.DeleteKey); rec.Code != http.StatusOK {
			t.Fatalf("the delete: %d %s", rec.Code, rec.Body)
		}
	}
	mediaWantError(t, k.get(one.URL), http.StatusNotFound, "not_found")
	if rec := k.get(other.URL); rec.Code != http.StatusOK {
		t.Errorf("the other image: %d", rec.Code)
	}
	if left := k.store.All(); len(left) != 1 || mediaTestPublicURL+"/media/"+strings.TrimPrefix(left[0].Object, "apps/") != other.URL {
		t.Errorf("the records left: %+v", left)
	}
	mediaWantError(t, k.delete(mediaTestPublicURL+"/media/bakery/..%2Fflorist.jpg", one.DeleteKey), http.StatusNotFound, "not_found")
}
