package kit

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The media tests' own helpers, named media* so that none meets a helper of
// the kit's other tracks.

const (
	mediaTestPublicURL = "https://kit.example.com"
	mediaBakeryOrigin  = "https://bakery.example.com"
	mediaFloristOrigin = "https://florist.example.com"
)

// mediaTestApps is an AppDirectory of fixed apps.
type mediaTestApps map[string]App

func (a mediaTestApps) App(_ context.Context, slug string) (App, error) {
	if app, ok := a[slug]; ok {
		return app, nil
	}
	return App{}, ErrUnknownApp
}

// mediaTestKit is the kit's media routes over memory stores and a folder,
// on a clock the test moves.
type mediaTestKit struct {
	t      *testing.T
	secret []byte
	now    time.Time
	quota  *MemoryQuota
	store  *MemoryMediaStore
	dir    string
	blobs  *DirBlobs
	h      http.Handler
}

func newMediaTestKit(t *testing.T, change func(*Config)) *mediaTestKit {
	t.Helper()
	k := &mediaTestKit{
		t:      t,
		secret: []byte("the kit's key secret, for tests"),
		now:    time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC),
		quota:  &MemoryQuota{},
		store:  NewMemoryMediaStore(),
		dir:    filepath.Join(t.TempDir(), "blobs"),
	}
	k.blobs = NewDirBlobs(k.dir)
	cfg := Config{PublicURL: mediaTestPublicURL, KeySecret: k.secret, Now: func() time.Time { return k.now }}
	if change != nil {
		change(&cfg)
	}
	srv := New(cfg, Deps{
		Apps: mediaTestApps{
			"bakery":  {Slug: "bakery", Origins: []string{mediaBakeryOrigin}},
			"florist": {Slug: "florist", Origins: []string{mediaFloristOrigin}},
		},
		Quota: k.quota,
		Media: k.store,
		Blobs: k.blobs,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	// The media routes alone, so these tests stand whatever the other
	// features mount.
	mux := http.NewServeMux()
	srv.mountMedia(mux)
	k.h = mux
	return k
}

func (k *mediaTestKit) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	k.h.ServeHTTP(rec, req)
	return rec
}

// mediaTicketAnswer is POST /v1/media/tickets's answer.
type mediaTicketAnswer struct {
	Ticket    string `json:"ticket"`
	UploadURL string `json:"upload_url"`
	ExpiresAt string `json:"expires_at"`
	MaxBytes  int64  `json:"max_bytes"`
}

// mediaUploadAnswer is POST /v1/media's answer.
type mediaUploadAnswer struct {
	URL         string `json:"url"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"content_type"`
	DeleteKey   string `json:"delete_key"`
}

type mediaErrorAnswer struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// askTicket asks for a ticket with key, as an app's backend does.
func (k *mediaTestKit) askTicket(key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/media/tickets", nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return k.do(req)
}

// ticket is a ticket for slug, which the test needs to be given.
func (k *mediaTestKit) ticket(slug string) mediaTicketAnswer {
	k.t.Helper()
	rec := k.askTicket(AppKey(k.secret, slug))
	if rec.Code != http.StatusOK {
		k.t.Fatalf("a ticket for %s: %d %s", slug, rec.Code, rec.Body)
	}
	var a mediaTicketAnswer
	mediaDecode(k.t, rec, &a)
	return a
}

// upload posts file as the browser does, from origin, with ticket.
func (k *mediaTestKit) upload(ticket, origin string, file []byte) *httptest.ResponseRecorder {
	body, contentType := mediaMultipart(k.t, "file", file)
	req := httptest.NewRequest(http.MethodPost, "/v1/media?ticket="+url.QueryEscape(ticket), body)
	req.Header.Set("Content-Type", contentType)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return k.do(req)
}

// uploaded uploads file for slug from its origin and wants it taken.
func (k *mediaTestKit) uploaded(slug, origin string, file []byte) mediaUploadAnswer {
	k.t.Helper()
	rec := k.upload(k.ticket(slug).Ticket, origin, file)
	if rec.Code != http.StatusOK {
		k.t.Fatalf("the upload: %d %s", rec.Code, rec.Body)
	}
	var a mediaUploadAnswer
	mediaDecode(k.t, rec, &a)
	return a
}

// get is GET of the path an upload's URL names.
func (k *mediaTestKit) delete(rawURL, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodDelete, strings.TrimPrefix(rawURL, mediaTestPublicURL), nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return k.do(req)
}

func (k *mediaTestKit) get(rawURL string) *httptest.ResponseRecorder {
	path := strings.TrimPrefix(rawURL, mediaTestPublicURL)
	return k.do(httptest.NewRequest(http.MethodGet, path, nil))
}

// mediaWantError wants the answer to be status with code.
func mediaWantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) mediaErrorAnswer {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	var e mediaErrorAnswer
	mediaDecode(t, rec, &e)
	if e.Code != code || e.Error == "" {
		t.Fatalf("answer %+v, want code %q and a sentence", e, code)
	}
	return e
}

func mediaDecode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("the answer %q is not JSON: %v", rec.Body, err)
	}
}

// mediaMultipart is a multipart body with file in field, under a name and
// a type that say nothing true about it.
func mediaMultipart(t *testing.T, field string, file []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("caption", "the shop at dawn")
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="`+field+`"; filename="notes.txt"`)
	h.Set("Content-Type", "text/plain")
	part, err := mw.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(file); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

// Images, made in memory.

var (
	mediaRed   = color.NRGBA{R: 230, G: 20, B: 30, A: 255}
	mediaBlue  = color.NRGBA{R: 20, G: 40, B: 230, A: 255}
	mediaGreen = color.NRGBA{R: 20, G: 200, B: 40, A: 255}
)

// mediaHalves is w×h, its left half left and its right half right.
func mediaHalves(w, h int, left, right color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				img.SetNRGBA(x, y, left)
			} else {
				img.SetNRGBA(x, y, right)
			}
		}
	}
	return img
}

// mediaNoise is w×h of random opaque pixels, which compress badly.
func mediaNoise(w, h int) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(r.UintN(256))
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	return img
}

func mediaJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mediaPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// mediaGIF is an animated GIF of w×h frames, one a colour.
func mediaGIF(t *testing.T, w, h int, frames ...color.NRGBA) []byte {
	t.Helper()
	anim := &gif.GIF{}
	for _, c := range frames {
		pal := color.Palette{color.NRGBA{A: 255}, c}
		img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		for i := range img.Pix {
			img.Pix[i] = 1
		}
		anim.Image = append(anim.Image, img)
		anim.Delay = append(anim.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// mediaWebP is a lossless WebP of w×h pixels of c. golang.org/x/image has
// no WebP encoder, so this writes the VP8L bitstream itself: no transform,
// no colour cache, and each of its five prefix codes a "simple" code of one
// symbol (the pixel's green, red, blue and alpha, and distance 0), which
// takes no bits at all, so every pixel decodes as c.
func mediaWebP(w, h int, c color.NRGBA) []byte {
	var bw mediaBitWriter
	bw.write(0x2f, 8) // VP8L's signature
	bw.write(uint64(w-1), 14)
	bw.write(uint64(h-1), 14)
	if c.A != 255 {
		bw.write(1, 1) // alpha is used
	} else {
		bw.write(0, 1)
	}
	bw.write(0, 3) // version 0
	bw.write(0, 1) // no transform
	bw.write(0, 1) // no colour cache
	bw.write(0, 1) // no meta prefix codes
	for _, symbol := range []uint8{c.G, c.R, c.B, c.A} {
		bw.write(1, 1) // a simple code
		bw.write(0, 1) // of one symbol
		bw.write(1, 1) // written in 8 bits
		bw.write(uint64(symbol), 8)
	}
	bw.write(1, 1) // distance: a simple code
	bw.write(0, 1) // of one symbol
	bw.write(0, 1) // written in 1 bit
	bw.write(0, 1) // 0
	data := bw.bytes()

	le32 := func(n int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(n)) }
	chunk := append(append([]byte("VP8L"), le32(len(data))...), data...)
	if len(data)%2 == 1 {
		chunk = append(chunk, 0)
	}
	riff := append(append([]byte("RIFF"), le32(4+len(chunk))...), "WEBP"...)
	return append(riff, chunk...)
}

// mediaBitWriter writes bits least significant first, as VP8L reads them.
type mediaBitWriter struct {
	buf []byte
	acc uint64
	n   uint
}

func (b *mediaBitWriter) write(v uint64, bits uint) {
	b.acc |= v << b.n
	b.n += bits
	for b.n >= 8 {
		b.buf = append(b.buf, byte(b.acc))
		b.acc >>= 8
		b.n -= 8
	}
}

func (b *mediaBitWriter) bytes() []byte {
	if b.n > 0 {
		b.buf = append(b.buf, byte(b.acc))
		b.acc, b.n = 0, 0
	}
	return b.buf
}

// mediaByteOrder is binary.LittleEndian or binary.BigEndian.
type mediaByteOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

// mediaWithEXIF is jpg with an EXIF segment after its SOI: the orientation
// given, and camera, the camera's name, as a person's file would carry their
// camera and where they were.
func mediaWithEXIF(jpg []byte, order mediaByteOrder, orientation uint16, camera string) []byte {
	var tiff []byte
	if order == binary.LittleEndian {
		tiff = append(tiff, 'I', 'I')
	} else {
		tiff = append(tiff, 'M', 'M')
	}
	tiff = order.AppendUint16(tiff, 42)
	tiff = order.AppendUint32(tiff, 8) // IFD0 just after the header
	tiff = order.AppendUint16(tiff, 2) // two entries
	// Make (0x010F), ASCII, its text after the IFD.
	text := append([]byte(camera), 0)
	tiff = order.AppendUint16(tiff, 0x010F)
	tiff = order.AppendUint16(tiff, 2)
	tiff = order.AppendUint32(tiff, uint32(len(text)))
	tiff = order.AppendUint32(tiff, 8+2+2*12+4)
	// Orientation (0x0112), SHORT, its value in the entry.
	tiff = order.AppendUint16(tiff, 0x0112)
	tiff = order.AppendUint16(tiff, 3)
	tiff = order.AppendUint32(tiff, 1)
	tiff = order.AppendUint16(tiff, orientation)
	tiff = order.AppendUint16(tiff, 0)
	tiff = order.AppendUint32(tiff, 0) // no next IFD
	tiff = append(tiff, text...)

	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, 0xFF, 0xE1)
	out = binary.BigEndian.AppendUint16(out, uint16(2+len(seg)))
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

// mediaPNGHeader is a PNG's signature and IHDR saying w×h, and nothing a
// decoder could make an image of: what a file claiming to be huge looks like
// to a header read.
func mediaPNGHeader(w, h uint32) []byte {
	ihdr := binary.BigEndian.AppendUint32(nil, w)
	ihdr = binary.BigEndian.AppendUint32(ihdr, h)
	ihdr = append(ihdr, 8, 2, 0, 0, 0) // 8 bits, truecolour, no interlace
	out := []byte("\x89PNG\r\n\x1a\n")
	out = binary.BigEndian.AppendUint32(out, uint32(len(ihdr)))
	typed := append([]byte("IHDR"), ihdr...)
	out = append(out, typed...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(typed))
	return append(out, bytes.Repeat([]byte{0}, 64)...)
}

// mediaIsNear says whether c is within 40 of want in each channel.
func mediaIsNear(c color.Color, want color.NRGBA) bool {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	near := func(a, b uint8) bool { return int(a)-int(b) < 40 && int(b)-int(a) < 40 }
	return near(n.R, want.R) && near(n.G, want.G) && near(n.B, want.B) && near(n.A, want.A)
}

// mediaDecodeAs decodes what the kit wrote as the type it said.
func mediaDecodeAs(t *testing.T, contentType string, data []byte) image.Image {
	t.Helper()
	var img image.Image
	var err error
	switch contentType {
	case "image/jpeg":
		img, err = jpeg.Decode(bytes.NewReader(data))
	case "image/png":
		img, err = png.Decode(bytes.NewReader(data))
	default:
		t.Fatalf("the kit wrote %q", contentType)
	}
	if err != nil {
		t.Fatalf("what the kit wrote as %s does not decode as one: %v", contentType, err)
	}
	return img
}
