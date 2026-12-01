package kit

import (
	"context"
	"errors"
)

// The kit's way of reading an image and writing it again, for RAK's own
// pictures as well as the apps': the images a customer sends RAK's planner in
// the chat (internal/web, chat_images.go) are read by it too, so nothing a
// file carried (EXIF, its location, comments, what follows the image) is
// kept, whatever the browser called it.

// Picture is an image written again: its bytes, as a JPEG where it is
// opaque and a PNG where it has transparency, upright, with nothing of the
// file it came from but its pixels.
type Picture struct {
	Data        []byte
	ContentType string // image/jpeg or image/png
	Ext         string // jpg or png
	Width       int
	Height      int
}

// PictureLimits are what ReadPicture holds an image to.
type PictureLimits struct {
	// MaxSide is the longest side it is written at (the kit's own, 2000,
	// where 0).
	MaxSide int
	// MaxPixels is the most pixels it may have, read from its header before
	// it is decoded (the kit's own, 40 million, where 0).
	MaxPixels int
	// Memory is the memory its decode may take at once with every other
	// decode of the same budget (the kit's own, where nil).
	Memory *MemoryBudget
}

// MemoryBudget is the memory a set of decodes may take at once: a decode
// waits until there is room for what it takes.
type MemoryBudget = memoryBudget

// NewMemoryBudget is a budget of total bytes.
func NewMemoryBudget(total int64) *MemoryBudget { return newMemoryBudget(total) }

// ReadPicture reads src as a JPEG, a PNG, a WebP or a GIF (its first frame),
// by what its bytes are and not what it is called, and writes it again within
// l. A file that is none of them, or past l.MaxPixels, is a refusal
// (PictureRefusalOf); waiting for memory ends with ctx.
func ReadPicture(ctx context.Context, src []byte, l PictureLimits) (Picture, error) {
	limits := imageLimits{maxSide: l.MaxSide, maxPixels: l.MaxPixels, memory: l.Memory}
	if limits.maxSide <= 0 {
		limits.maxSide = mediaMaxSide
	}
	if limits.maxPixels <= 0 {
		limits.maxPixels = mediaMaxPixels
	}
	if limits.memory == nil {
		limits.memory = mediaMemory
	}
	img, err := processImageWith(ctx, src, limits)
	if err != nil {
		return Picture{}, err
	}
	return Picture{Data: img.data, ContentType: img.contentType, Ext: img.ext, Width: img.width, Height: img.height}, nil
}

// PictureRefusalOf is a refusal of ReadPicture's, as the status, code and
// sentence it is answered with; ok is false for any other error.
func PictureRefusalOf(err error) (status int, code, message string, ok bool) {
	var r *imageRefusal
	if !errors.As(err, &r) {
		return 0, "", "", false
	}
	return r.status, r.code, r.message, true
}

// PictureFormat is what src's first bytes say it is: jpeg, png, gif or webp,
// "" for none the kit reads.
func PictureFormat(src []byte) string { return sniffImage(src) }
