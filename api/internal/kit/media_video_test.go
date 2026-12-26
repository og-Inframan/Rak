package kit

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// clip is a real MP4, made with ffmpeg: a second and a half of 64×36 H.264
// with AAC sound, a title, a place and the time it was made.
func clip(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type videoUploadAnswer struct {
	mediaUploadAnswer
	Seconds float64 `json:"seconds"`
}

// videoTicket is a ticket for a video of slug's.
func (k *mediaTestKit) videoTicket(slug string) mediaTicketAnswer {
	k.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/media/tickets?kind=video", nil)
	req.Header.Set("Authorization", "Bearer "+AppKey(k.secret, slug))
	rec := k.do(req)
	if rec.Code != http.StatusOK {
		k.t.Fatalf("a video ticket for %s: %d %s", slug, rec.Code, rec.Body)
	}
	var a mediaTicketAnswer
	mediaDecode(k.t, rec, &a)
	return a
}

func (k *mediaTestKit) uploadedVideo(slug, origin string, file []byte) videoUploadAnswer {
	k.t.Helper()
	rec := k.upload(k.videoTicket(slug).Ticket, origin, file)
	if rec.Code != http.StatusOK {
		k.t.Fatalf("the upload: %d %s", rec.Code, rec.Body)
	}
	var a videoUploadAnswer
	mediaDecode(k.t, rec, &a)
	return a
}

// part is GET of the upload's address, asking for a part of it.
func (k *mediaTestKit) part(rawURL, asked string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, strings.TrimPrefix(rawURL, mediaTestPublicURL), nil)
	req.Header.Set("Range", asked)
	return k.do(req)
}

func TestAVideoIsKeptWithoutWhatItCarried(t *testing.T) {
	k := newMediaTestKit(t, nil)
	src := clip(t)
	for _, s := range []string{"Secret title", "+12.9716+077.5946/"} {
		if !bytes.Contains(src, []byte(s)) {
			t.Fatalf("the test's own clip does not carry %q", s)
		}
	}
	if a := k.videoTicket("bakery"); a.MaxBytes != videoMaxBytes {
		t.Errorf("max_bytes %d", a.MaxBytes)
	}
	up := k.uploadedVideo("bakery", mediaBakeryOrigin, src)
	if up.Width != 64 || up.Height != 36 || up.Seconds < 1.4 || up.Seconds > 1.7 || up.ContentType != "video/mp4" ||
		up.Bytes != int64(len(src)) || !strings.HasSuffix(up.URL, ".mp4") || up.DeleteKey == "" {
		t.Fatalf("the answer: %+v", up)
	}
	rec := k.get(up.URL)
	got := rec.Body.Bytes()
	if rec.Code != http.StatusOK || len(got) != len(src) || rec.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("GET: %d, %d bytes, %q", rec.Code, len(got), rec.Header().Get("Content-Type"))
	}
	for _, s := range []string{"Secret title", "+12.9716+077.5946/", "udta", "meta"} {
		if bytes.Contains(got, []byte(s)) {
			t.Errorf("the video kept still carries %q", s)
		}
	}
	// Nothing moved, and the pictures and sound are as they came.
	at := bytes.Index(src, []byte("mdat"))
	if bytes.Index(got, []byte("mdat")) != at || !bytes.Equal(got[at:], src[at:]) {
		t.Error("the video's own data changed")
	}
	// The times it was made: 32 bits each, after mvhd's version.
	made := bytes.Index(got, []byte("mvhd")) + 8
	if binary.BigEndian.Uint64(src[made:]) == 0 || binary.BigEndian.Uint64(got[made:]) != 0 {
		t.Error("the times it was made are still there")
	}
	// Kept once more, it is the same: there is nothing left to take out.
	again := k.get(k.uploadedVideo("bakery", mediaBakeryOrigin, got).URL).Body.Bytes()
	if !bytes.Equal(again, got) {
		t.Error("read again, it changed again")
	}
	if rec := k.delete(up.URL, up.DeleteKey); rec.Code != http.StatusOK {
		t.Fatalf("the delete: %d %s", rec.Code, rec.Body)
	}
	mediaWantError(t, k.get(up.URL), http.StatusNotFound, "not_found")
	mediaWantError(t, k.part(up.URL, "bytes=0-1"), http.StatusNotFound, "not_found")
}

func TestAPlayerIsGivenThePartItAsksFor(t *testing.T) {
	f := newMediaFakeGCS(t)
	k := newMediaTestKit(t, nil)
	stored := New(Config{PublicURL: mediaTestPublicURL, KeySecret: k.secret, Now: func() time.Time { return k.now }}, Deps{
		Apps:  mediaTestApps{"bakery": {Slug: "bakery", Origins: []string{mediaBakeryOrigin}}},
		Quota: k.quota, Media: NewMemoryMediaStore(), Blobs: f.blobs(&k.now),
	})
	bucket := http.NewServeMux()
	stored.mountMedia(bucket)
	for where, h := range map[string]http.Handler{"a folder": k.h, "Cloud Storage": bucket} {
		t.Run(where, func(t *testing.T) {
			k.t, k.h = t, h
			up := k.uploadedVideo("bakery", mediaBakeryOrigin, clip(t))
			whole, n := k.get(up.URL).Body.Bytes(), int(up.Bytes)
			if len(whole) != n {
				t.Fatalf("%d bytes, want %d", len(whole), n)
			}
			for asked, want := range map[string][2]int{
				"bytes=0-1": {0, 2}, "bytes=0-": {0, n}, "bytes=1000-1999": {1000, 2000},
				"bytes=-10": {n - 10, n}, "bytes=" + strconv.Itoa(n-1) + "-": {n - 1, n}, "bytes=10-999999": {10, n},
			} {
				rec := k.part(up.URL, asked)
				if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), whole[want[0]:want[1]]) {
					t.Errorf("%s: %d, %d bytes", asked, rec.Code, rec.Body.Len())
				}
				says := "bytes " + strconv.Itoa(want[0]) + "-" + strconv.Itoa(want[1]-1) + "/" + strconv.Itoa(n)
				if got := rec.Header().Get("Content-Range"); got != says {
					t.Errorf("%s: Content-Range %q, want %q", asked, got, says)
				}
			}
			if rec := k.part(up.URL, "bytes="+strconv.Itoa(n)+"-"); rec.Code != http.StatusRequestedRangeNotSatisfiable {
				t.Errorf("past the end: %d", rec.Code)
			}
			head := k.do(httptest.NewRequest(http.MethodHead, strings.TrimPrefix(up.URL, mediaTestPublicURL), nil))
			if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(n) || head.Header().Get("Accept-Ranges") != "bytes" {
				t.Errorf("HEAD: %d %v", head.Code, head.Header())
			}
		})
	}
}

func TestAVideoNotEveryPhonePlaysIsRefused(t *testing.T) {
	k := newMediaTestKit(t, nil)
	src := clip(t)
	swap := func(from, to string, n int) []byte {
		return bytes.Replace(slices.Clone(src), []byte(from), []byte(to), n)
	}
	for name, file := range map[string][]byte{
		"an image":              mediaJPEG(t, mediaHalves(20, 10, mediaRed, mediaBlue)),
		"nothing":               {},
		"QuickTime's own":       append([]byte("\x00\x00\x00\x14ftypqt  \x00\x00\x02\x00qt  "), src[int(binary.BigEndian.Uint32(src)):]...),
		"H.265":                 swap("avc1\x00\x00\x00\x00", "hvc1\x00\x00\x00\x00", 1),
		"another sound":         swap("mp4a\x00\x00\x00\x00", "ac-3\x00\x00\x00\x00", 1),
		"a track of places":     swap("soun", "meta", 1),
		"sound alone":           swap("vide", "soun", 1),
		"no index":              swap("moov", "free", 1),
		"no pictures and sound": swap("mdat", "free", 1),
		"half of one":           src[:len(src)/2],
	} {
		t.Run(name, func(t *testing.T) {
			mediaWantError(t, k.upload(k.videoTicket("bakery").Ticket, mediaBakeryOrigin, file), http.StatusBadRequest, "not_a_video")
		})
	}
	big := append(slices.Clone(src), make([]byte, videoMaxBytes)...)
	e := mediaWantError(t, k.upload(k.videoTicket("bakery").Ticket, mediaBakeryOrigin, big), http.StatusRequestEntityTooLarge, "too_large")
	if e.Error != "The video is larger than 32 MiB." {
		t.Errorf("the refusal %q", e.Error)
	}
	// Each ticket is for its own kind.
	mediaWantError(t, k.upload(k.ticket("bakery").Ticket, mediaBakeryOrigin, src), http.StatusBadRequest, "not_an_image")
	req := httptest.NewRequest(http.MethodPost, "/v1/media/tickets?kind=song", nil)
	req.Header.Set("Authorization", "Bearer "+AppKey(k.secret, "bakery"))
	mediaWantError(t, k.do(req), http.StatusBadRequest, "bad_request")
	forged := signMediaTicket(k.secret, MediaTicket{Slug: "bakery", Nonce: "n", Expires: k.now.Add(time.Minute), MaxBytes: videoMaxBytes})
	mediaWantError(t, k.do(httptest.NewRequest(http.MethodPost, "/v1/media?ticket="+url.QueryEscape(forged), nil)), http.StatusBadRequest, "bad_ticket")
	if n := len(k.store.All()); n != 0 {
		t.Errorf("%d were kept", n)
	}
}

// A file made to trip the reader is refused or read, and never reaches past
// its own end.
func TestABrokenVideoIsOnlyRefused(t *testing.T) {
	src := clip(t)
	for n := range src {
		_, _ = readVideo(slices.Clone(src[:n]))
	}
	rng := rand.New(rand.NewPCG(1, 2))
	index := bytes.Index(src, []byte("mdat"))
	for range 20000 {
		b := slices.Clone(src)
		for range 1 + rng.IntN(4) {
			b[rng.IntN(index)] = []byte{0, 1, 8, 0x7f, 0xff, byte(rng.Uint32())}[rng.IntN(6)]
		}
		_, _ = readVideo(b)
	}
	sideways := slices.Clone(src)
	// The matrix of the first track: its rows a b u, c d v, x y w.
	at := bytes.Index(sideways, []byte("tkhd")) + 4 + 40
	for i, v := range []uint32{0, 1 << 16, 0, 0xFFFF0000, 0} {
		binary.BigEndian.PutUint32(sideways[at+4*i:], v)
	}
	if v, refused := readVideo(sideways); refused != nil || v.width != 36 || v.height != 64 {
		t.Errorf("filmed upright: %+v, %v", v, refused)
	}
}

func TestVideosHaveAQuotaOfTheirOwn(t *testing.T) {
	src := clip(t)
	k := newMediaTestKit(t, func(c *Config) { c.Quotas.VideoBytes = int64(len(src)) * 3 / 2 })
	k.uploadedVideo("bakery", mediaBakeryOrigin, src)
	e := mediaWantError(t, k.upload(k.videoTicket("bakery").Ticket, mediaBakeryOrigin, src), http.StatusTooManyRequests, "quota_reached")
	if !strings.Contains(e.Error, "MiB of video uploads for today") {
		t.Errorf("the refusal %q", e.Error)
	}
	if n := k.quota.Used("bakery", KindVideo, k.now); n != int64(len(src)) {
		t.Errorf("%d bytes counted", n)
	}
	if n := k.quota.Used("bakery", KindUpload, k.now); n != 0 {
		t.Errorf("%d bytes counted as images", n)
	}
	k.uploaded("bakery", mediaBakeryOrigin, mediaJPEG(t, mediaHalves(20, 10, mediaRed, mediaBlue)))
	if DefaultQuotas.VideoBytes != 500<<20 {
		t.Errorf("the default is %d", DefaultQuotas.VideoBytes)
	}
}
