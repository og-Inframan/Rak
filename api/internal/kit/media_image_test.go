package kit

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"
)

func TestImagesAreKnownByTheirBytes(t *testing.T) {
	for name, c := range map[string]struct {
		src  []byte
		want string
	}{
		"jpeg":            {mediaJPEG(t, mediaHalves(4, 4, mediaRed, mediaRed)), "jpeg"},
		"png":             {mediaPNG(t, mediaHalves(4, 4, mediaRed, mediaRed)), "png"},
		"gif":             {mediaGIF(t, 4, 4, mediaRed), "gif"},
		"webp":            {mediaWebP(4, 4, mediaRed), "webp"},
		"text":            {[]byte("GIF? no."), ""},
		"a riff of audio": {[]byte("RIFF\x00\x00\x00\x00WAVE"), ""},
		"two bytes":       {[]byte{0xFF, 0xD8}, ""},
	} {
		if got := sniffImage(c.src); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestAJPEGsOrientationIsReadFromItsEXIF(t *testing.T) {
	plain := mediaJPEG(t, mediaHalves(16, 8, mediaRed, mediaBlue))
	if f := readJPEGFacts(plain); f.orientation != 1 || f.components != 3 || f.progressive || !f.read {
		t.Errorf("a plain JPEG: %+v", f)
	}
	for o := uint16(1); o <= 8; o++ {
		for _, order := range []mediaByteOrder{binary.LittleEndian, binary.BigEndian} {
			if f := readJPEGFacts(mediaWithEXIF(plain, order, o, "cam")); f.orientation != int(o) {
				t.Errorf("orientation %d (%v): read %d", o, order, f.orientation)
			}
		}
	}
	// An orientation out of range, and EXIF that is not, are no orientation.
	if f := readJPEGFacts(mediaWithEXIF(plain, binary.LittleEndian, 9, "cam")); f.orientation != 1 {
		t.Errorf("orientation 9 read as %d", f.orientation)
	}
	for _, seg := range [][]byte{
		[]byte("Exif\x00\x00II*\x00\xff\xff\xff\xff"), // its IFD past its end
		[]byte("Exif\x00\x00XX*\x00\x08\x00\x00\x00"), // no byte order
		[]byte("http://ns.adobe.com/xap/1.0/\x00"),    // XMP, not EXIF
		{},
	} {
		if o := exifOrientation(seg); o != 0 {
			t.Errorf("%q read as orientation %d", seg, o)
		}
	}
	// A progressive JPEG says so, for what decoding it will take.
	var prog bytes.Buffer
	prog.Write(plain[:2])
	prog.Write([]byte{0xFF, 0xC2, 0x00, 0x11, 8, 0, 8, 0, 16, 3, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1})
	if f := readJPEGFacts(prog.Bytes()); !f.progressive || f.components != 3 {
		t.Errorf("a progressive frame: %+v", f)
	}
}

func TestAnEstimateCoversWhatDecodingTakes(t *testing.T) {
	cfg := image.Config{Width: 4000, Height: 3000}
	baseline := decodeEstimate("jpeg", cfg, jpegFacts{read: true, components: 3}, nil)
	progressive := decodeEstimate("jpeg", cfg, jpegFacts{read: true, components: 3, progressive: true}, nil)
	if baseline < 3*12_000_000 || progressive < 15*12_000_000 {
		t.Errorf("12 megapixels: %d baseline, %d progressive", baseline, progressive)
	}
	cfg.ColorModel = color.NRGBA64Model
	if e := decodeEstimate("png", cfg, jpegFacts{}, nil); e < 8*12_000_000 {
		t.Errorf("a 16-bit PNG: %d", e)
	}
}

func TestDecodesWaitForRoomInTheirBudget(t *testing.T) {
	b := newMemoryBudget(100)
	ctx := context.Background()
	releaseA, err := b.acquire(ctx, 70)
	if err != nil {
		t.Fatal(err)
	}
	// 40 does not fit beside 70: it waits.
	got := make(chan func(), 1)
	go func() {
		r, err := b.acquire(ctx, 40)
		if err != nil {
			t.Error(err)
			return
		}
		got <- r
	}()
	select {
	case <-got:
		t.Fatal("40 was given beside 70 of 100")
	case <-time.After(50 * time.Millisecond):
	}
	// One that gives up waiting takes nothing.
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := b.acquire(short, 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a cancelled wait: %v", err)
	}
	releaseA()
	var releaseB func()
	select {
	case releaseB = <-got:
	case <-time.After(time.Second):
		t.Fatal("40 was not given once 70 came back")
	}
	// More than the whole budget waits for all of it.
	releaseB()
	releaseC, err := b.acquire(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel2 := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel2()
	if _, err := b.acquire(waitCtx, 1); err == nil {
		t.Error("something was given beside the whole budget")
	}
	releaseC()
	if b.free != 100 || len(b.waiters) != 0 {
		t.Errorf("after everything came back: %d free, %d waiting", b.free, len(b.waiters))
	}
}

func TestATicketSaysWhatItWasSignedWith(t *testing.T) {
	secret := []byte("s")
	exp := time.Date(2026, 11, 25, 10, 10, 0, 0, time.UTC)
	ticket := signMediaTicket(secret, MediaTicket{Slug: "bakery", Nonce: "n1", Expires: exp, MaxBytes: 10 << 20})
	got, err := parseMediaTicket(secret, ticket)
	if err != nil || got.Slug != "bakery" || got.Nonce != "n1" || !got.Expires.Equal(exp) || got.MaxBytes != 10<<20 {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := parseMediaTicket([]byte("t"), ticket); err == nil {
		t.Error("read with another secret")
	}
	// A ticket RAK signed, for more than it lets anyone upload, or for a
	// name that is no app's, is no ticket.
	for _, bad := range []MediaTicket{
		{Slug: "bakery", Nonce: "n", Expires: exp, MaxBytes: 11 << 20},
		{Slug: "../bakery", Nonce: "n", Expires: exp, MaxBytes: 1},
		{Slug: "bakery", Nonce: "", Expires: exp, MaxBytes: 1},
	} {
		if _, err := parseMediaTicket(secret, signMediaTicket(secret, bad)); err == nil {
			t.Errorf("%+v was read", bad)
		}
	}
	// And an app key, made from the same secret, is not a ticket.
	if _, err := parseMediaTicket(secret, AppKey(secret, "bakery")); err == nil {
		t.Error("an app key was read as a ticket")
	}
}

func TestAWrittenImageCarriesNoMetadataWhateverItCameAs(t *testing.T) {
	// A grey JPEG, a CMYK one's kin, stays a JPEG at its size.
	gray := image.NewGray(image.Rect(0, 0, 30, 20))
	for i := range gray.Pix {
		gray.Pix[i] = 128
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gray, nil); err != nil {
		t.Fatal(err)
	}
	img, err := processImage(context.Background(), mediaWithEXIF(buf.Bytes(), binary.BigEndian, 1, "SECRET"))
	if err != nil {
		t.Fatal(err)
	}
	if img.contentType != "image/jpeg" || img.width != 30 || img.height != 20 || bytes.Contains(img.data, []byte("SECRET")) {
		t.Errorf("%s %d×%d", img.contentType, img.width, img.height)
	}
}
