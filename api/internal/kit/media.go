package kit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Image and video uploads (track K3, docs/plans/kit.md).
//
// An app's backend asks for a ticket with its key (POST /v1/media/tickets),
// the browser posts the file with it (POST /v1/media?ticket=…), and the kit
// reads the image itself, writes it again (which drops whatever the file
// carried) and keeps it under the app's slug, from where anyone may read it
// (GET /media/{slug}/{file}). A ticket is signed, names its app, and is good
// for one upload within ten minutes; the bytes kept count against the app's
// quota for the day.
//
// A ticket asked for with ?kind=video is for a short video instead, kept as
// it came (media_video.go) and counted against a quota of its own.
//
// The answer to an upload carries a key that deletes that one image (DELETE
// /media/{slug}/{file}). The app's own key would not do: it is publishable,
// and an image's address is in the app's pages, so anyone could delete it.

const (
	// mediaTicketTTL is how long a ticket may wait for its upload.
	mediaTicketTTL = 10 * time.Minute
	// mediaMaxBytes is the most an uploaded file may be.
	mediaMaxBytes = 10 << 20
	// mediaKindVideo is the kind of a video's ticket; an image's has none.
	mediaKindVideo = "video"
	// mediaMultipartSlack is what a multipart body may carry beside its file:
	// its boundaries, its part headers, a field or two.
	mediaMultipartSlack = 64 << 10
)

// mediaMaxOf is the most a file of kind may be, 0 for a kind the kit does not
// take.
func mediaMaxOf(kind string) int64 {
	switch kind {
	case "":
		return mediaMaxBytes
	case mediaKindVideo:
		return videoMaxBytes
	}
	return 0
}

// MediaStore keeps each upload's record (the app, its object, its size) and
// the upload tickets used.
type MediaStore interface {
	// UseTicket records the ticket's nonce as used, at now: fresh is false
	// where it was used before. (Each store also has Sweep(ctx, before),
	// which forgets the nonces of tickets that expired before before: a
	// ticket that old is refused for its expiry whatever the store says.)
	UseTicket(ctx context.Context, t MediaTicket, now time.Time) (fresh bool, err error)
	// AddMedia records an upload kept in Blobs.
	AddMedia(ctx context.Context, m Media) error
	// Media is the upload kept as object ("apps/<slug>/<file>"), ErrNoMedia
	// where there is none.
	Media(ctx context.Context, object string) (Media, error)
	// RemoveMedia forgets the upload kept as object; there being none is no
	// error.
	RemoveMedia(ctx context.Context, object string) error
}

// Media is one upload as the kit kept it: an image written again, or a video
// the kit read, so its type, size and dimensions are what the kit found.
type Media struct {
	// Object is its name in Blobs, "apps/<slug>/<file>".
	Object      string
	Slug        string
	ContentType string
	Width       int
	Height      int
	Bytes       int64
	CreatedAt   time.Time
}

// ErrNoMedia is an upload the kit has no record of.
var ErrNoMedia = errors.New("kit: no such upload")

// Blobs is where an upload's bytes are kept: a Cloud Storage bucket, or a
// folder in tests.
type Blobs interface {
	Put(ctx context.Context, name, contentType string, body io.Reader, size int64) error
	Get(ctx context.Context, name string) (io.ReadCloser, string, int64, error)
	// GetFrom is the object from its byte offset on, which is before its end.
	GetFrom(ctx context.Context, name string, offset int64) (io.ReadCloser, error)
	// Delete removes the object and every version of it kept; there being
	// none is no error.
	Delete(ctx context.Context, name string) error
}

// ErrBlobNotFound is an object Blobs does not have.
var ErrBlobNotFound = errors.New("kit: no such object")

func (s *Server) mountMedia(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/media/tickets", s.handleMediaTicket)
	mux.HandleFunc("POST /v1/media", s.handleMediaUpload)
	mux.HandleFunc("OPTIONS /v1/media", s.handleMediaPreflight)
	mux.HandleFunc("GET /media/{slug}/{file}", s.handleMediaFile)
	mux.HandleFunc("DELETE /media/{slug}/{file}", s.handleMediaDelete)
}

// handleMediaTicket is POST /v1/media/tickets: a ticket for one upload,
// asked for by the app's backend with its key: an image's, or with
// ?kind=video a video's.
func (s *Server) handleMediaTicket(w http.ResponseWriter, r *http.Request) {
	app, ok := s.appOfRequest(w, r)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind == "image" {
		kind = ""
	}
	most := mediaMaxOf(kind)
	if most == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "A ticket is for an image or a video: ask with ?kind=image or ?kind=video.")
		return
	}
	nonce, err := mediaRandom(16)
	if err != nil {
		s.log.Error("kit: a ticket's nonce could not be made", "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not make a ticket just now. Try again in a moment.")
		return
	}
	t := MediaTicket{
		Slug:     app.Slug,
		Nonce:    nonce,
		Expires:  s.cfg.Now().Add(mediaTicketTTL).Truncate(time.Second),
		MaxBytes: most,
		Kind:     kind,
	}
	ticket := signMediaTicket(s.cfg.KeySecret, t)
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":     ticket,
		"upload_url": s.cfg.PublicURL + "/v1/media?ticket=" + url.QueryEscape(ticket),
		"expires_at": t.Expires.UTC().Format(time.RFC3339),
		"max_bytes":  t.MaxBytes,
	})
}

// mediaTicketApp reads the request's ticket and finds its app, and holds the
// request to the app's origins; ok false once the refusal is written. A
// ticket past its expiry is still read here, so a browser on the app's own
// origin is told it expired rather than shown a network error; the caller
// refuses it.
func (s *Server) mediaTicketApp(w http.ResponseWriter, r *http.Request) (MediaTicket, App, bool) {
	t, err := parseMediaTicket(s.cfg.KeySecret, r.URL.Query().Get("ticket"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_ticket", "This upload's ticket is missing or not one RAK made. Ask the app for a new one.")
		return MediaTicket{}, App{}, false
	}
	app, err := s.apps.App(r.Context(), t.Slug)
	if errors.Is(err, ErrUnknownApp) {
		writeError(w, http.StatusBadRequest, "bad_ticket", "This upload's ticket names an app RAK no longer serves.")
		return MediaTicket{}, App{}, false
	}
	if err != nil {
		s.log.Error("kit: an app could not be read", "slug", t.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not read the app just now. Try again in a moment.")
		return MediaTicket{}, App{}, false
	}
	w.Header().Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	if origin == "" || !app.Allows(origin) {
		writeError(w, http.StatusForbidden, "bad_origin", "Uploads to this app are taken only from the app's own pages.")
		return MediaTicket{}, App{}, false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type")
	h.Set("Access-Control-Max-Age", "600")
	return t, app, true
}

// handleMediaPreflight is the browser's OPTIONS before a cross-origin upload.
func (s *Server) handleMediaPreflight(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.mediaTicketApp(w, r); !ok {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleMediaUpload is POST /v1/media?ticket=…: the file, from the browser.
func (s *Server) handleMediaUpload(w http.ResponseWriter, r *http.Request) {
	// The ticket and the origin first, so that every later refusal carries
	// the CORS headers the browser needs to show it.
	t, app, ok := s.mediaTicketApp(w, r)
	if !ok {
		return
	}
	now := s.cfg.Now()
	if !now.Before(t.Expires) {
		writeError(w, http.StatusBadRequest, "bad_ticket", "This upload's ticket has expired. Ask the app for a new one.")
		return
	}
	// The ticket is spent before the file is read: one ticket is one try,
	// so a ticket held by someone else cannot be used to make the kit read
	// file after file.
	fresh, err := s.media.UseTicket(r.Context(), t, now)
	if err != nil {
		s.log.Error("kit: a ticket could not be recorded", "slug", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not take the upload just now. Try again in a moment.")
		return
	}
	if !fresh {
		writeError(w, http.StatusBadRequest, "bad_ticket", "This upload's ticket was used already. Ask the app for a new one.")
		return
	}

	var (
		img     *mediaImage
		seconds float64
		what    = "image"
	)
	if t.Kind == mediaKindVideo {
		what = "video"
		// Read whole into a buffer that grows, and held until it is kept:
		// wait for room for twice its size.
		release, err := videoMemory.acquire(r.Context(), 2*t.MaxBytes)
		if err != nil {
			return // the sender went away while it waited its turn
		}
		defer release()
		if img, seconds, ok = s.takeVideo(w, r, t.MaxBytes); !ok {
			return
		}
	} else if img, ok = s.takeImage(w, r, app.Slug, t.MaxBytes); !ok {
		return
	}

	size := int64(len(img.data))
	if !s.useUploadQuota(w, r, app.Slug, what, size) {
		return
	}

	file, err := mediaRandom(16)
	if err != nil {
		s.log.Error("kit: an upload's name could not be made", "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not keep the "+what+" just now. Try again in a moment.")
		return
	}
	file += "." + img.ext
	m := Media{
		Object:      mediaObject(app.Slug, file),
		Slug:        app.Slug,
		ContentType: img.contentType,
		Width:       img.width,
		Height:      img.height,
		Bytes:       size,
		CreatedAt:   now.UTC(),
	}
	if err := s.blobs.Put(r.Context(), m.Object, m.ContentType, bytes.NewReader(img.data), size); err != nil {
		s.log.Error("kit: an upload could not be kept", "slug", app.Slug, "object", m.Object, "error", err.Error())
		writeError(w, http.StatusBadGateway, "storage_failed", "RAK could not keep the "+what+" just now. Try again in a moment.")
		return
	}
	if err := s.media.AddMedia(r.Context(), m); err != nil {
		s.log.Error("kit: an upload could not be recorded", "slug", app.Slug, "object", m.Object, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not record the "+what+" just now. Try again in a moment.")
		return
	}
	s.log.Info("kit: an upload was kept", "kind", what, "slug", app.Slug, "object", m.Object,
		"bytes", size, "width", img.width, "height", img.height, "seconds", seconds)
	answer := map[string]any{
		"url":          s.cfg.PublicURL + "/media/" + app.Slug + "/" + file,
		"width":        img.width,
		"height":       img.height,
		"bytes":        size,
		"content_type": img.contentType,
		"delete_key":   mediaDeleteKey(s.cfg.KeySecret, m.Object),
	}
	if t.Kind == mediaKindVideo {
		answer["seconds"] = seconds
	}
	writeJSON(w, http.StatusOK, answer)
}

// takeImage reads an upload that is to be an image and writes it again; false
// once the refusal is written.
func (s *Server) takeImage(w http.ResponseWriter, r *http.Request, slug string, max int64) (*mediaImage, bool) {
	src, ok := readMediaFile(w, r, max, "image")
	if !ok {
		return nil, false
	}
	img, err := processImage(r.Context(), src)
	var refused *imageRefusal
	switch {
	case errors.As(err, &refused):
		writeError(w, refused.status, refused.code, refused.message)
		return nil, false
	case r.Context().Err() != nil:
		return nil, false // the browser went away while the image waited its turn
	case err != nil:
		s.log.Error("kit: an image could not be written again", "slug", slug, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "image_failed", "RAK could not write the image again. Try another file.")
		return nil, false
	}
	return img, true
}

// handleMediaDelete is DELETE /media/{slug}/{file}: the image, gone for good,
// for whoever holds the key its upload was answered with. One that is gone
// already answers the same, so an app may ask again when it is not sure.
func (s *Server) handleMediaDelete(w http.ResponseWriter, r *http.Request) {
	slug, file := r.PathValue("slug"), r.PathValue("file")
	if _, ok := mediaFileType(slug, file); !ok {
		writeError(w, http.StatusNotFound, "not_found", "There is no such image.")
		return
	}
	object := mediaObject(slug, file)
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || !hmac.Equal([]byte(mediaDeleteKey(s.cfg.KeySecret, object)), []byte(strings.TrimSpace(key))) {
		writeError(w, http.StatusForbidden, "bad_delete_key", "This image is deleted with the delete_key its upload was answered with. The app's own key does not delete.")
		return
	}
	// The file first: a record without its file is found by asking again, a
	// file without its record by nobody.
	if err := s.blobs.Delete(r.Context(), object); err != nil {
		s.log.Error("kit: an image could not be deleted", "slug", slug, "object", object, "error", err.Error())
		writeError(w, http.StatusBadGateway, "storage_failed", "RAK could not delete the image just now. Try again in a moment.")
		return
	}
	if err := s.media.RemoveMedia(r.Context(), object); err != nil {
		s.log.Error("kit: a deleted image's record could not be removed", "slug", slug, "object", object, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not delete the image just now. Try again in a moment.")
		return
	}
	s.log.Info("kit: an image was deleted", "slug", slug, "object", object)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// mediaDeleteKey is what deletes the upload kept as object, and nothing else:
// "rkd1.<mac>", the mac HMAC-SHA256(KeySecret, "rak-kit-media-delete:" +
// object), base64url. The kit keeps none of them; it works one out again.
func mediaDeleteKey(secret []byte, object string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak-kit-media-delete:" + object))
	return "rkd1." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// readMediaFile is the multipart body's field "file", at most max bytes; ok
// false once the refusal, of an image or a video, is written.
func readMediaFile(w http.ResponseWriter, r *http.Request, max int64, what string) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, max+mediaMultipartSlack)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Send the "+what+" as multipart/form-data, in the field \"file\".")
		return nil, false
	}
	tooLarge := func() ([]byte, bool) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("The %s is larger than %d MiB.", what, max>>20))
		return nil, false
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			writeError(w, http.StatusBadRequest, "bad_request", "The upload has no field \"file\".")
			return nil, false
		}
		if err != nil {
			if isMaxBytes(err) {
				return tooLarge()
			}
			writeError(w, http.StatusBadRequest, "bad_request", "The upload's body could not be read.")
			return nil, false
		}
		if part.FormName() != "file" {
			if _, err := io.Copy(io.Discard, part); err != nil && isMaxBytes(err) {
				return tooLarge()
			}
			continue
		}
		data, err := readPart(part, max)
		switch {
		case errors.Is(err, errPartTooLarge) || isMaxBytes(err):
			return tooLarge()
		case err != nil:
			writeError(w, http.StatusBadRequest, "bad_request", "The upload's body could not be read.")
			return nil, false
		}
		return data, true
	}
}

var errPartTooLarge = errors.New("kit: the part is too large")

func readPart(p *multipart.Part, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(p, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errPartTooLarge
	}
	return data, nil
}

func isMaxBytes(err error) bool {
	var mb *http.MaxBytesError
	return errors.As(err, &mb)
}

// useUploadQuota counts n bytes against the app's uploads of images or videos for the UTC day;
// false once the refusal is written: 429 quota_reached, saying which
// allowance and when it starts again, or 503 where it could not be counted.
// (The shape of the kit's own useQuota, which it can give way to.)
func (s *Server) useUploadQuota(w http.ResponseWriter, r *http.Request, slug, what string, n int64) bool {
	now := s.cfg.Now().UTC()
	kind := KindUpload
	if what == "video" {
		kind = KindVideo
	}
	limit := s.limitOf(kind)
	taken, err := s.quota.Take(r.Context(), slug, kind, n, limit, now)
	if err != nil {
		s.log.Error("kit: a quota could not be counted", "slug", slug, "kind", kind, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK Kit could not count this app's use just now. Try again in a moment.")
		return false
	}
	if taken {
		return true
	}
	next := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
	wait := int64(next.Sub(now).Seconds() + 0.999)
	mib := strconv.FormatFloat(float64(limit)/(1<<20), 'f', -1, 64)
	w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error": fmt.Sprintf("This app has used its %s MiB of %s uploads for today. Uploads start again at %s (midnight UTC).",
			mib, what, next.Format("2006-01-02 15:04 MST")),
		"code":        "quota_reached",
		"retry_after": wait,
	})
	return false
}

// handleMediaFile is GET /media/{slug}/{file}: an image or a video, to anyone.
func (s *Server) handleMediaFile(w http.ResponseWriter, r *http.Request) {
	slug, file := r.PathValue("slug"), r.PathValue("file")
	contentType, ok := mediaFileType(slug, file)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "There is no such image.")
		return
	}
	if contentType == "video/mp4" {
		s.serveVideo(w, r, slug, file)
		return
	}
	body, _, size, err := s.blobs.Get(r.Context(), mediaObject(slug, file))
	if errors.Is(err, ErrBlobNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such image.")
		return
	}
	if err != nil {
		s.log.Error("kit: an image could not be read", "slug", slug, "file", file, "error", err.Error())
		writeError(w, http.StatusBadGateway, "storage_failed", "RAK could not read the image just now. Try again in a moment.")
		return
	}
	defer body.Close()
	h := w.Header()
	// The type is the name's, which the kit chose for what it wrote.
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
	if size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, body); err != nil && r.Context().Err() == nil {
		s.log.Warn("kit: an image was cut off", "slug", slug, "file", file, "error", err.Error())
	}
}

var (
	// mediaSlugPattern is a project's slug, as RAK makes them.
	mediaSlugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	// mediaFilePattern is a name the kit gives an upload: 26 characters of
	// lower-case base32 (128 random bits) and its type.
	mediaFilePattern = regexp.MustCompile(`^[a-z2-7]{26}\.(jpg|png|mp4)$`)
)

// mediaFileType is the content type of the upload a path names, ok false for
// a name the kit never gives (which covers every way out of apps/<slug>/).
func mediaFileType(slug, file string) (string, bool) {
	if !mediaSlugPattern.MatchString(slug) || !mediaFilePattern.MatchString(file) {
		return "", false
	}
	switch {
	case strings.HasSuffix(file, ".png"):
		return "image/png", true
	case strings.HasSuffix(file, ".mp4"):
		return "video/mp4", true
	}
	return "image/jpeg", true
}

func mediaObject(slug, file string) string { return "apps/" + slug + "/" + file }

var mediaBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// mediaRandom is n random bytes as lower-case base32.
func mediaRandom(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return strings.ToLower(mediaBase32.EncodeToString(b)), nil
}
