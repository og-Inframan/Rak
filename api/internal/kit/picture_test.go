package kit

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"testing"
)

// ReadPicture is the kit's own reading of an image, held to the limits it
// is given: its longest side, the pixels it reads, and a budget of its own.
func TestReadPictureIsHeldToItsLimits(t *testing.T) {
	ctx := context.Background()
	var opaque bytes.Buffer
	if err := jpeg.Encode(&opaque, image.NewRGBA(image.Rect(0, 0, 3000, 1500)), nil); err != nil {
		t.Fatal(err)
	}
	budget := NewMemoryBudget(64 << 20)
	pic, err := ReadPicture(ctx, opaque.Bytes(), PictureLimits{MaxSide: 1568, MaxPixels: 5_000_000, Memory: budget})
	if err != nil || pic.Width != 1568 || pic.Height != 784 || pic.ContentType != "image/jpeg" || pic.Ext != "jpg" {
		t.Fatalf("read %+v, %v", pic, err)
	}
	if _, err := ReadPicture(ctx, opaque.Bytes(), PictureLimits{MaxSide: 1568, MaxPixels: 4_000_000, Memory: budget}); err == nil {
		t.Fatal("past its pixels")
	} else if status, code, _, ok := PictureRefusalOf(err); !ok || status != http.StatusRequestEntityTooLarge || code != "too_large" {
		t.Fatalf("past its pixels: %v", err)
	}
	// Transparency is kept, as a PNG; the kit's own limits where none are
	// given.
	var clear bytes.Buffer
	if err := png.Encode(&clear, image.NewNRGBA(image.Rect(0, 0, 2400, 100))); err != nil {
		t.Fatal(err)
	}
	if pic, err := ReadPicture(ctx, clear.Bytes(), PictureLimits{}); err != nil || pic.ContentType != "image/png" || pic.Width != mediaMaxSide {
		t.Fatalf("a transparent one: %+v, %v", pic, err)
	}
	if _, err := ReadPicture(ctx, []byte("GIF? no, a script"), PictureLimits{}); err == nil {
		t.Fatal("no image")
	} else if _, code, _, ok := PictureRefusalOf(err); !ok || code != "not_an_image" {
		t.Fatalf("no image: %v", err)
	}
	if PictureFormat(opaque.Bytes()) != "jpeg" || PictureFormat(clear.Bytes()) != "png" || PictureFormat([]byte("x")) != "" {
		t.Fatal("PictureFormat")
	}
}
