package kit

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// An upload is read by the kit whatever the browser called it, and written
// again: the pixels alone, so nothing the file carried (EXIF, its location,
// comments, an ICC profile, whatever follows the image) is kept.

const (
	// mediaMaxPixels is the most pixels an upload may have, checked from its
	// header before it is decoded.
	mediaMaxPixels = 40_000_000
	// mediaMaxSide is the longest side an upload is kept at.
	mediaMaxSide = 2000
	// mediaJPEGQuality is what an opaque image is written at.
	mediaJPEGQuality = 82
)

// mediaImage is an upload written again.
type mediaImage struct {
	data          []byte
	contentType   string
	ext           string
	width, height int
}

// imageRefusal is an upload the kit will not take, as the answer it gets.
type imageRefusal struct {
	status        int
	code, message string
}

func (e *imageRefusal) Error() string { return e.message }

func notAnImage() *imageRefusal {
	return &imageRefusal{http.StatusBadRequest, "not_an_image",
		"The file is not an image RAK can read: send a JPEG, PNG, WebP or GIF."}
}

// processImage reads src as an image and writes it again: at most
// mediaMaxSide on its longest side, upright (a JPEG's EXIF orientation
// applied), as a PNG where it has transparency and a JPEG otherwise.
func processImage(ctx context.Context, src []byte) (*mediaImage, error) {
	return processImageWith(ctx, src, imageLimits{maxSide: mediaMaxSide, maxPixels: mediaMaxPixels, memory: mediaMemory})
}

// imageLimits are what processImageWith holds an image to: its longest side
// written, the most pixels it reads, and the memory its decodes share.
type imageLimits struct {
	maxSide, maxPixels int
	memory             *memoryBudget
}

// processImageWith is processImage held to l.
func processImageWith(ctx context.Context, src []byte, l imageLimits) (*mediaImage, error) {
	format := sniffImage(src)
	if format == "" {
		return nil, notAnImage()
	}
	cfg, err := decodeImageConfig(format, src)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, notAnImage()
	}
	if px := int64(cfg.Width) * int64(cfg.Height); px > int64(l.maxPixels) {
		return nil, &imageRefusal{http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("The image is %d×%d, %.1f megapixels; the most is %d.",
				cfg.Width, cfg.Height, float64(px)/1e6, l.maxPixels/1_000_000)}
	}
	var facts jpegFacts
	if format == "jpeg" {
		facts = readJPEGFacts(src)
	}

	// Decoding takes memory in proportion to the pixels, whatever the file's
	// size: wait for room for this one rather than let a few large ones at
	// once take the kit down.
	release, err := l.memory.acquire(ctx, decodeEstimate(format, cfg, facts, src))
	if err != nil {
		return nil, err
	}
	defer release()

	img, err := decodeImage(format, src)
	if err != nil {
		return nil, notAnImage()
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || int64(b.Dx())*int64(b.Dy()) > int64(l.maxPixels) {
		return nil, notAnImage()
	}

	transparent := !isOpaque(img)
	out := fitImage(img, l.maxSide)
	if facts.orientation > 1 && facts.orientation <= 8 {
		out = orientImage(toRGBA(out), facts.orientation)
	}

	var buf bytes.Buffer
	res := &mediaImage{width: out.Bounds().Dx(), height: out.Bounds().Dy()}
	if transparent {
		enc := png.Encoder{CompressionLevel: png.DefaultCompression}
		err = enc.Encode(&buf, out)
		res.contentType, res.ext = "image/png", "png"
	} else {
		err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: mediaJPEGQuality})
		res.contentType, res.ext = "image/jpeg", "jpg"
	}
	if err != nil {
		return nil, fmt.Errorf("kit: the image could not be encoded: %w", err)
	}
	res.data = buf.Bytes()
	return res, nil
}

// sniffImage is the format src's first bytes say it is, "" for none the kit
// reads.
func sniffImage(src []byte) string {
	switch {
	case len(src) >= 3 && src[0] == 0xFF && src[1] == 0xD8 && src[2] == 0xFF:
		return "jpeg"
	case bytes.HasPrefix(src, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(src, []byte("GIF87a")) || bytes.HasPrefix(src, []byte("GIF89a")):
		return "gif"
	case len(src) >= 12 && string(src[:4]) == "RIFF" && string(src[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

// decodeImageConfig reads the image's header alone, with the decoder of the
// format sniffed: what image.DecodeConfig would do, without letting a file
// that starts as one format be read as another.
func decodeImageConfig(format string, src []byte) (image.Config, error) {
	r := bytes.NewReader(src)
	switch format {
	case "jpeg":
		return jpeg.DecodeConfig(r)
	case "png":
		return png.DecodeConfig(r)
	case "gif":
		return gif.DecodeConfig(r)
	case "webp":
		return webp.DecodeConfig(r)
	}
	return image.Config{}, fmt.Errorf("kit: no decoder for %q", format)
}

// decodeImage decodes src; a GIF's first frame alone.
func decodeImage(format string, src []byte) (image.Image, error) {
	r := bytes.NewReader(src)
	switch format {
	case "jpeg":
		return jpeg.Decode(r)
	case "png":
		return png.Decode(r)
	case "gif":
		return gif.Decode(r)
	case "webp":
		return webp.Decode(r)
	}
	return nil, fmt.Errorf("kit: no decoder for %q", format)
}

// decodeEstimate is about the most memory decoding src and writing it again
// takes: its pixels at what its decoder keeps for each, and the image written
// again (at most mediaMaxSide square, and its encoding).
func decodeEstimate(format string, cfg image.Config, facts jpegFacts, src []byte) int64 {
	px := int64(cfg.Width) * int64(cfg.Height)
	var per int64
	switch format {
	case "jpeg":
		comps := int64(facts.components)
		if comps <= 0 {
			comps = 4
		}
		per = comps // the image, every component at full size
		if facts.progressive || !facts.read {
			per += comps * 4 // a progressive JPEG's coefficients, int32 each
		}
	case "png":
		switch cfg.ColorModel {
		case color.GrayModel:
			per = 1
		case color.Gray16Model:
			per = 2
		case color.RGBAModel, color.NRGBAModel:
			per = 4
		default:
			if _, ok := cfg.ColorModel.(color.Palette); ok {
				per = 1
			} else {
				per = 8
			}
		}
		// An interlaced PNG is decoded a pass at a time beside the image.
		if len(src) > 28 && src[28] != 0 {
			per *= 2
		}
	case "gif":
		per = 1
	default: // webp: YCbCr, YCbCr with alpha, or a lossless image and its transforms
		per = 8
	}
	const written = 2 * mediaMaxSide * mediaMaxSide * 4
	return px*per + written
}

// isOpaque says whether every pixel of img is opaque.
func isOpaque(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// fitImage is img with its longest side at most max, scaled with
// Catmull-Rom; img itself where it fits.
func fitImage(img image.Image, max int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return img
	}
	nw, nh := max, max
	if w >= h {
		nh = int((int64(h)*int64(max) + int64(w)/2) / int64(w))
	} else {
		nw = int((int64(w)*int64(max) + int64(h)/2) / int64(h))
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// toRGBA is img as an *image.RGBA from (0, 0).
func toRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok && rgba.Rect.Min == (image.Point{}) {
		return rgba
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

// orientImage turns src upright as an EXIF orientation (2–8) says it is
// meant to be shown: where the stored image's first row and first column
// are to appear.
func orientImage(src *image.RGBA, orientation int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch orientation {
			case 2: // mirrored
				sx, sy = w-1-x, y
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4: // upside down, mirrored
				sx, sy = x, h-1-y
			case 5: // transposed
				sx, sy = y, x
			case 6: // turned a quarter clockwise to be shown
				sx, sy = y, h-1-x
			case 7: // transversed
				sx, sy = w-1-y, h-1-x
			case 8: // turned a quarter counter-clockwise to be shown
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			si := src.PixOffset(sx, sy)
			di := dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

// jpegFacts is what the kit reads of a JPEG's segments before decoding it:
// how it is to be shown (its EXIF orientation, 1 where it says none), and
// what its decoder will need (its components, and whether it is progressive).
type jpegFacts struct {
	read        bool // a frame header was found
	orientation int
	components  int
	progressive bool
}

// readJPEGFacts walks a JPEG's segments up to its first scan.
func readJPEGFacts(src []byte) jpegFacts {
	f := jpegFacts{orientation: 1}
	i := 2 // past SOI
	for i+4 <= len(src) {
		if src[i] != 0xFF {
			return f
		}
		marker := src[i+1]
		if marker == 0xFF { // fill byte
			i++
			continue
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i += 2
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // start of scan, or the end
			return f
		}
		n := int(binary.BigEndian.Uint16(src[i+2:]))
		if n < 2 || i+2+n > len(src) {
			return f
		}
		seg := src[i+4 : i+2+n]
		switch {
		case marker == 0xE1:
			if o := exifOrientation(seg); o != 0 {
				f.orientation = o
			}
		case marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC:
			if len(seg) >= 6 {
				f.read = true
				f.components = int(seg[5])
				f.progressive = marker == 0xC2 || marker == 0xC6 || marker == 0xCA || marker == 0xCE
			}
		}
		i += 2 + n
	}
	return f
}

// exifOrientation is the orientation an APP1 segment's EXIF records in its
// first IFD (tag 0x0112), 0 where it records none.
func exifOrientation(seg []byte) int {
	if len(seg) < 14 || string(seg[:6]) != "Exif\x00\x00" {
		return 0
	}
	tiff := seg[6:]
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	if order.Uint16(tiff[2:]) != 42 {
		return 0
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 0
	}
	count := int(order.Uint16(tiff[ifd:]))
	for e := 0; e < count; e++ {
		at := ifd + 2 + 12*e
		if at+12 > len(tiff) {
			return 0
		}
		if order.Uint16(tiff[at:]) == 0x0112 && order.Uint16(tiff[at+2:]) == 3 { // ORIENTATION, SHORT
			if o := int(order.Uint16(tiff[at+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}

// mediaMemoryBudget is the memory the kit lets its decodes take at once.
const mediaMemoryBudget = 512 << 20

var mediaMemory = newMemoryBudget(mediaMemoryBudget)

// memoryBudget is a weighted semaphore of bytes, first come first served: a
// decode waits until there is room for what it will take. One that would
// take more than the whole budget waits for all of it, and runs alone.
type memoryBudget struct {
	mu      sync.Mutex
	free    int64
	total   int64
	waiters []*memoryWaiter
}

type memoryWaiter struct {
	n     int64
	ready chan struct{}
}

func newMemoryBudget(total int64) *memoryBudget {
	return &memoryBudget{free: total, total: total}
}

// acquire takes n bytes of the budget, waiting while ctx lasts.
func (b *memoryBudget) acquire(ctx context.Context, n int64) (release func(), err error) {
	if n > b.total {
		n = b.total
	}
	if n < 0 {
		n = 0
	}
	release = func() { b.release(n) }
	b.mu.Lock()
	if len(b.waiters) == 0 && b.free >= n {
		b.free -= n
		b.mu.Unlock()
		return release, nil
	}
	w := &memoryWaiter{n: n, ready: make(chan struct{})}
	b.waiters = append(b.waiters, w)
	b.mu.Unlock()

	select {
	case <-w.ready:
		return release, nil
	case <-ctx.Done():
		b.mu.Lock()
		select {
		case <-w.ready: // granted as it was given up: hand it back
			b.mu.Unlock()
			b.release(n)
		default:
			for i, x := range b.waiters {
				if x == w {
					b.waiters = append(b.waiters[:i], b.waiters[i+1:]...)
					break
				}
			}
			b.grant() // the next in line may fit now
			b.mu.Unlock()
		}
		return nil, ctx.Err()
	}
}

func (b *memoryBudget) release(n int64) {
	b.mu.Lock()
	b.free += n
	b.grant()
	b.mu.Unlock()
}

// grant wakes the waiters at the head of the line that fit; b.mu held.
func (b *memoryBudget) grant() {
	for len(b.waiters) > 0 && b.free >= b.waiters[0].n {
		w := b.waiters[0]
		b.waiters = b.waiters[1:]
		b.free -= w.n
		close(w.ready)
	}
}
