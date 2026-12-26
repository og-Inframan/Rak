package kit

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// A video is kept as it came: the kit has nothing to decode one with, so an
// app's page writes the clip small before it sends it. What the kit does is
// read the MP4's own boxes. It takes one H.264 track and one of AAC sound,
// which every phone plays, and blanks every box that is not needed to play
// them (where it was filmed, on what, its title) and the times it was made.
// Blanked boxes keep their length, so nothing in the file moves.

const (
	// videoMaxBytes is the most an uploaded video may be: half a minute at
	// 720p is about 10 MiB.
	videoMaxBytes = 32 << 20
	// videoMaxSide is the longest side a video may have.
	videoMaxSide = 4096
	// videoUploadTime is how long a video's upload may take to arrive.
	videoUploadTime = 4 * time.Minute
	// videoMemoryBudget is the memory the videos arriving at once may take.
	// It is apart from the images', which a slow upload must not hold up.
	videoMemoryBudget = 256 << 20
)

var videoMemory = newMemoryBudget(videoMemoryBudget)

func notAVideo(why string) *imageRefusal {
	return &imageRefusal{http.StatusBadRequest, "not_a_video",
		"The file is not a video RAK can keep: send an MP4 of H.264 with AAC sound, or none. " + why}
}

// mediaVideo is an upload read as a video.
type mediaVideo struct {
	width, height int
	seconds       float64
}

// The boxes a video plays with, by the box they are in; any other is blanked.
var videoBoxes = map[string]map[string]bool{
	"":     boxSet("ftyp", "moov", "mdat"),
	"moov": boxSet("mvhd", "trak"),
	"trak": boxSet("tkhd", "edts", "mdia"),
	"edts": boxSet("elst"),
	"mdia": boxSet("mdhd", "hdlr", "minf"),
	"minf": boxSet("vmhd", "smhd", "dinf", "stbl"),
	"dinf": boxSet("dref"),
	"stbl": boxSet("stsd", "stts", "ctts", "cslg", "stsc", "stsz", "stz2", "stco", "co64", "stss", "sdtp", "sgpd", "sbgp"),
}

func boxSet(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

// mp4Box is one box: its name, and where it and its contents lie.
type mp4Box struct {
	name             string
	start, body, end int
}

// nextBox is the box at at, inside what ends at end.
func nextBox(b []byte, at, end int) (mp4Box, error) {
	if end-at < 8 {
		return mp4Box{}, errors.New("a box is cut short")
	}
	size := uint64(binary.BigEndian.Uint32(b[at:]))
	box := mp4Box{name: string(b[at+4 : at+8]), start: at, body: at + 8}
	switch size {
	case 0: // to the end of what it is in
		size = uint64(end - at)
	case 1:
		if end-at < 16 {
			return mp4Box{}, errors.New("a box is cut short")
		}
		size = binary.BigEndian.Uint64(b[at+8:])
		box.body = at + 16
	}
	if size < uint64(box.body-at) || size > uint64(end-at) {
		return mp4Box{}, errors.New("a box is longer than what holds it")
	}
	box.end = at + int(size)
	return box, nil
}

// videoTrack is what the kit learns of one track.
type videoTrack struct {
	handler       string
	formats       []string
	width, height int
}

type videoReader struct {
	b       []byte
	tracks  []videoTrack
	seconds float64
	seen    map[string]int
}

// readVideo reads b as an MP4 and blanks, in b, what is not needed to play it.
func readVideo(b []byte) (*mediaVideo, *imageRefusal) {
	first, err := nextBox(b, 0, len(b))
	if err != nil || first.name != "ftyp" || !mp4Brand(b[first.body:first.end]) {
		return nil, notAVideo("This one does not begin as an MP4 does.")
	}
	r := &videoReader{b: b, seen: map[string]int{}}
	if err := r.walk("", 0, len(b)); err != nil {
		return nil, notAVideo("In this one, " + err.Error() + ".")
	}
	if r.seen["moov"] != 1 || r.seen["mvhd"] != 1 || r.seen["mdat"] == 0 {
		return nil, notAVideo("This one has parts missing.")
	}
	var v *videoTrack
	sounds := 0
	for i, t := range r.tracks {
		switch {
		case t.handler == "vide" && v == nil && onlyFormats(t.formats, "avc1", "avc3"):
			v = &r.tracks[i]
		case t.handler == "soun" && sounds == 0 && onlyFormats(t.formats, "mp4a"):
			sounds++
		default:
			return nil, notAVideo("This one has a track of another kind.")
		}
	}
	if v == nil {
		return nil, notAVideo("This one has no picture.")
	}
	if v.width <= 0 || v.height <= 0 || v.width > videoMaxSide || v.height > videoMaxSide || r.seconds <= 0 {
		return nil, notAVideo("This one does not say its size and length.")
	}
	return &mediaVideo{width: v.width, height: v.height, seconds: r.seconds}, nil
}

func onlyFormats(have []string, want ...string) bool {
	for _, h := range have {
		if !slices.Contains(want, h) {
			return false
		}
	}
	return len(have) > 0
}

// mp4Brand is whether ftyp's contents name an MP4: QuickTime's own files,
// which not every phone plays, name none of these.
func mp4Brand(ftyp []byte) bool {
	for at := 0; at+4 <= len(ftyp); at += 4 {
		if at == 4 { // the major brand's version
			continue
		}
		switch b := string(ftyp[at : at+4]); {
		case strings.HasPrefix(b, "iso"), b == "mp41", b == "mp42", b == "avc1", b == "M4V ":
			return true
		}
	}
	return false
}

// walk reads the boxes of the one named in, from at to end. It goes no
// deeper than videoBoxes does.
func (r *videoReader) walk(in string, at, end int) error {
	for at < end {
		box, err := nextBox(r.b, at, end)
		if err != nil {
			return err
		}
		at = box.end
		if !videoBoxes[in][box.name] {
			copy(r.b[box.start+4:], "free")
			clear(r.b[box.body:box.end])
			continue
		}
		r.seen[box.name]++
		if box.name == "trak" {
			r.tracks = append(r.tracks, videoTrack{})
		}
		if _, holds := videoBoxes[box.name]; holds {
			if err := r.walk(box.name, box.body, box.end); err != nil {
				return err
			}
			continue
		}
		if err := r.read(box); err != nil {
			return err
		}
	}
	return nil
}

// read learns what the kit needs from a box, and takes out the times.
func (r *videoReader) read(box mp4Box) error {
	body := r.b[box.body:box.end]
	short := errors.New("the box " + box.name + " is cut short")
	var t *videoTrack
	if len(r.tracks) > 0 {
		t = &r.tracks[len(r.tracks)-1]
	}
	switch box.name {
	case "mvhd", "tkhd", "mdhd":
		// A version, then when it was made and changed: 32 bits each, or 64.
		times := 8
		if len(body) > 0 && body[0] == 1 {
			times = 16
		}
		if len(body) < 4+times+12 {
			return short
		}
		clear(body[4 : 4+times])
		rest := body[4+times:]
		if box.name == "mvhd" {
			scale, length := binary.BigEndian.Uint32(rest), uint64(binary.BigEndian.Uint32(rest[4:]))
			if times == 16 {
				length = binary.BigEndian.Uint64(rest[4:])
			}
			if scale > 0 {
				r.seconds = float64(length) / float64(scale)
			}
		}
		if box.name == "tkhd" {
			// It ends in a 3×3 matrix and the size, in 16.16 fixed point.
			if t == nil || len(body) < 84 {
				return short
			}
			tail := body[len(body)-44:]
			w, h := int(binary.BigEndian.Uint32(tail[36:])>>16), int(binary.BigEndian.Uint32(tail[40:])>>16)
			if binary.BigEndian.Uint32(tail) == 0 && binary.BigEndian.Uint32(tail[16:]) == 0 { // on its side
				w, h = h, w
			}
			t.width, t.height = w, h
		}
	case "hdlr":
		if t == nil || len(body) < 24 {
			return short
		}
		t.handler = string(body[8:12])
		clear(body[24:]) // its name: what wrote it
	case "stsd":
		if t == nil || len(body) < 8 {
			return short
		}
		for at := box.body + 8; at < box.end; {
			entry, err := nextBox(r.b, at, box.end)
			if err != nil {
				return err
			}
			t.formats = append(t.formats, entry.name)
			at = entry.end
		}
	}
	return nil
}

// takeVideo reads an upload that is to be a video; false once the refusal is
// written. The caller holds videoMemory for it.
func (s *Server) takeVideo(w http.ResponseWriter, r *http.Request, max int64) (*mediaImage, float64, bool) {
	// One that trickles must not hold its room for long. (A test's recorder
	// has no deadline to set.)
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(videoUploadTime))
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	src, ok := readMediaFile(w, r, max, "video")
	if !ok {
		return nil, 0, false
	}
	v, refused := readVideo(src)
	if refused != nil {
		writeError(w, refused.status, refused.code, refused.message)
		return nil, 0, false
	}
	return &mediaImage{data: src, contentType: "video/mp4", ext: "mp4", width: v.width, height: v.height}, v.seconds, true
}

// serveVideo is a kept video, whole or the part a player asks for: an iPhone
// plays none that it cannot ask for in parts.
func (s *Server) serveVideo(w http.ResponseWriter, r *http.Request, slug, file string) {
	m, err := s.media.Media(r.Context(), mediaObject(slug, file))
	if errors.Is(err, ErrNoMedia) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such video.")
		return
	}
	if err != nil {
		s.log.Error("kit: a video's record could not be read", "slug", slug, "file", file, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not read the video just now. Try again in a moment.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", m.ContentType)
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("ETag", `"`+file+`"`) // a name is never given twice
	body := &blobReader{ctx: r.Context(), blobs: s.blobs, name: m.Object, size: m.Bytes}
	defer body.close()
	http.ServeContent(w, r, "", time.Time{}, body)
	if body.err != nil && r.Context().Err() == nil {
		s.log.Error("kit: a video was cut off", "slug", slug, "file", file, "error", body.err.Error())
	}
}

// blobReader is an object as http.ServeContent reads one: it may seek
// anywhere, and Blobs is asked only once it reads, from there on.
type blobReader struct {
	ctx   context.Context
	blobs Blobs
	name  string
	size  int64
	at    int64 // where the next Read is from
	body  io.ReadCloser
	from  int64 // where body is
	err   error // why the last Read failed, but for the end
}

func (b *blobReader) Read(p []byte) (n int, err error) {
	if b.at >= b.size {
		return 0, io.EOF
	}
	if b.body != nil && b.from != b.at {
		b.close()
	}
	if b.body == nil {
		if b.body, err = b.blobs.GetFrom(b.ctx, b.name, b.at); err != nil {
			b.body, b.err = nil, err
			return 0, err
		}
		b.from = b.at
	}
	n, err = b.body.Read(p)
	b.at += int64(n)
	b.from = b.at
	if err != nil && (err != io.EOF || b.at < b.size) {
		b.err = fmt.Errorf("after %d of %d bytes: %w", b.at, b.size, err)
	}
	return n, err
}

func (b *blobReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += b.at
	case io.SeekEnd:
		offset += b.size
	}
	if offset < 0 {
		return 0, fmt.Errorf("kit: %d is before the start of %s", offset, b.name)
	}
	b.at = offset
	return offset, nil
}

func (b *blobReader) close() {
	if b.body != nil {
		_ = b.body.Close()
		b.body = nil
	}
}
