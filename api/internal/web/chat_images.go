package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/store"
)

// Images in the chat (store/images.go): the customer attaches a screenshot,
// a design they like, their logo or photos of their products to a message.
// Each is uploaded on its own as it is chosen (POST /api/projects/:id/images,
// a form of one file), read by what its bytes are and written again by the
// kit's ReadPicture: at most ImageMaxSide on its longest side, as a JPEG (a
// PNG where it has transparency), with nothing of its file but its pixels, so
// no EXIF and no location is kept. The message then names the images it
// carries ({"text", "images": [ids]}), and the planner is told each by its ID
// (imageLines): it looks at one with rak_get_image when it needs to, so an
// image costs its tokens only where it is looked at. Only the project's owner
// reads them (GET /api/projects/:id/images/:imageId, ?size=thumb for its
// thumbnail).

const (
	// MaxImageUpload is the largest file taken, before it is written again.
	MaxImageUpload = 10 << 20
	// ImageMaxSide is the longest side an image is kept at: the most a model
	// takes in whole, and room for a logo or a photo in an app.
	ImageMaxSide = 1568
	// imageMaxBytes is the most an image is kept at: it is written again
	// smaller where it is larger, well within what a model takes of one.
	imageMaxBytes = 1536 << 10
	// ImageThumbSide is the longest side of an image's thumbnail.
	ImageThumbSide = 320
	// imageMaxPixels is the most pixels an upload may have, from its header:
	// a phone's photo, which the web app makes smaller before it sends it
	// where it can.
	imageMaxPixels = 25_000_000
	// ImagesPerHour is the most images a customer uploads in an hour, and
	// ImagesPerProject the most a project keeps.
	ImagesPerHour    = 40
	ImagesPerProject = 100
	// unsentImageAge is how long an image uploaded and never sent is kept.
	unsentImageAge = 24 * time.Hour
)

// imageMemory is what the api's image decodes take at once: one large photo
// at a time, within the api's memory.
var imageMemory = kit.NewMemoryBudget(96 << 20)

func (s *Server) imageRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("POST /api/projects/{id}/images", user(s.ownProject(s.handleUploadImage)))
	m.Handle("GET /api/projects/{id}/images", user(s.ownProject(s.handleListImages)))
	m.Handle("GET /api/projects/{id}/images/{imageId}", user(s.ownProject(s.handleImage)))
}

// imageView is an image as the web app shows it.
type imageView struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	ContentType string    `json:"content_type"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	Bytes       int       `json:"bytes"`
	URL         string    `json:"url"`
	ThumbURL    string    `json:"thumb_url"`
	Sent        bool      `json:"sent"`
	AssetUse    string    `json:"asset_use,omitempty"`
	AssetURL    string    `json:"asset_url,omitempty"`
	InApp       bool      `json:"in_app,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

func viewOfImage(c store.ChatImage) imageView {
	url := "/api/projects/" + c.ProjectID + "/images/" + c.ID
	v := imageView{ID: c.ID, Name: c.Name, ContentType: c.ContentType, Width: c.Width, Height: c.Height, Bytes: c.Bytes,
		URL: url, ThumbURL: url + "?size=thumb", Sent: c.MessageID != nil, CreatedAt: c.CreatedAt}
	if c.IsAsset() {
		v.AssetUse, v.AssetURL, v.InApp = c.AssetUse, c.AssetURL(), c.CommittedAt != nil
	}
	return v
}

// handleUploadImage takes one image for the project's next message.
func (s *Server) handleUploadImage(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	pr := projectOf(r)
	now := s.cfg.Now()
	byUser, inProject, err := s.store.ChatImageCounts(r.Context(), u.ID, pr.ID, now.Add(-time.Hour))
	if err != nil {
		s.failed(w, "the customer's images could not be counted", err)
		return
	}
	switch {
	case byUser >= ImagesPerHour:
		w.Header().Set("Retry-After", "600")
		writeError(w, http.StatusTooManyRequests, "images_rate_limited",
			fmt.Sprintf("You have sent %d images in the last hour. Try again in a little while.", ImagesPerHour))
		return
	case inProject >= ImagesPerProject:
		writeError(w, http.StatusConflict, "images_full",
			fmt.Sprintf("This project keeps %d images at most, and has them. Describe the next one in words.", ImagesPerProject))
		return
	}
	src, name, why := readImageForm(w, r)
	if why != nil {
		why.write(w)
		return
	}
	pic, thumb, err := writeImageAgain(r.Context(), src)
	src = nil
	if status, code, message, ok := kit.PictureRefusalOf(err); ok {
		writeError(w, status, imageRefusalCode(code), message)
		return
	}
	if r.Context().Err() != nil {
		return // the browser went away while the image waited its turn
	}
	if err != nil {
		s.log.Error("an image could not be written again", "project", pr.ID, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "image_failed", "RAK could not read that image. Try another file.")
		return
	}
	kept, err := s.store.AddChatImage(r.Context(), store.ChatImage{
		ProjectID: pr.ID, UserID: u.ID, Name: store.CleanImageName(name, pic.Ext), ContentType: pic.ContentType,
		Width: pic.Width, Height: pic.Height, Data: pic.Data, Thumb: thumb.Data, ThumbType: thumb.ContentType,
	})
	if err != nil {
		s.failed(w, "an image could not be kept", err)
		return
	}
	// An image uploaded and never sent is let go after a day.
	if err := s.store.SweepChatImages(r.Context(), pr.ID, now.Add(-unsentImageAge)); err != nil {
		s.log.Warn("the images never sent could not be swept", "project", pr.ID, "error", err.Error())
	}
	s.log.Info("an image was uploaded", "project", pr.ID, "image", kept.ID, "bytes", kept.Bytes,
		"width", kept.Width, "height", kept.Height)
	writeJSON(w, http.StatusOK, map[string]any{"image": viewOfImage(kept)})
}

// imageRefusalCode is the code a refusal of the kit's is answered with here.
func imageRefusalCode(code string) string {
	switch code {
	case "not_an_image":
		return "not_an_image"
	case "too_large":
		return "image_too_large"
	}
	return "image_refused"
}

// readImageForm is the form's one file and its name, MaxImageUpload at most,
// or why it is refused.
func readImageForm(w http.ResponseWriter, r *http.Request) ([]byte, string, *refusal) {
	if !isUpload(r) {
		return nil, "", refused(http.StatusBadRequest, "invalid_image", "Send the image as a form, in the field \"file\".")
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxImageUpload+maxUploadForm)
	tooLarge := refused(http.StatusRequestEntityTooLarge, "image_too_large",
		"That image is larger than %d MB. Choose a smaller one, or a screenshot of it.", MaxImageUpload>>20)
	unreadable := refused(http.StatusBadRequest, "invalid_image", "RAK could not read the upload. Choose the image again.")
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "", unreadable
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return nil, "", refused(http.StatusBadRequest, "invalid_image", "The upload has no image in the field \"file\".")
		}
		if err != nil {
			if isMaxBytes(err) {
				return nil, "", tooLarge
			}
			return nil, "", unreadable
		}
		if part.FormName() != "file" {
			if _, err := io.Copy(io.Discard, io.LimitReader(part, maxUploadForm)); err != nil && isMaxBytes(err) {
				return nil, "", tooLarge
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, MaxImageUpload+1))
		switch {
		case isMaxBytes(err) || len(data) > MaxImageUpload:
			return nil, "", tooLarge
		case err != nil:
			return nil, "", unreadable
		case len(data) == 0:
			return nil, "", refused(http.StatusBadRequest, "not_an_image", "That file is empty. Choose the image again.")
		}
		return data, part.FileName(), nil
	}
}

func isMaxBytes(err error) bool {
	var mb *http.MaxBytesError
	return errors.As(err, &mb)
}

// writeImageAgain is src written again as the chat keeps it, and its
// thumbnail: at ImageMaxSide, or smaller where that is past imageMaxBytes.
func writeImageAgain(ctx context.Context, src []byte) (pic, thumb kit.Picture, err error) {
	pic, err = kit.ReadPicture(ctx, src, kit.PictureLimits{MaxSide: ImageMaxSide, MaxPixels: imageMaxPixels, Memory: imageMemory})
	if err != nil {
		return kit.Picture{}, kit.Picture{}, err
	}
	for _, side := range []int{1280, 1024, 800} {
		if len(pic.Data) <= imageMaxBytes {
			break
		}
		smaller, err := kit.ReadPicture(ctx, pic.Data, kit.PictureLimits{MaxSide: side, MaxPixels: imageMaxPixels, Memory: imageMemory})
		if err != nil {
			return kit.Picture{}, kit.Picture{}, err
		}
		pic = smaller
	}
	thumb, err = kit.ReadPicture(ctx, pic.Data, kit.PictureLimits{MaxSide: ImageThumbSide, MaxPixels: imageMaxPixels, Memory: imageMemory})
	if err != nil {
		return kit.Picture{}, kit.Picture{}, err
	}
	return pic, thumb, nil
}

// handleListImages is the project's images that were sent, with what each
// is in the app.
func (s *Server) handleListImages(w http.ResponseWriter, r *http.Request) {
	imgs, err := s.store.ChatImages(r.Context(), projectOf(r).ID)
	if err != nil {
		s.failed(w, "the project's images could not be read", err)
		return
	}
	out := make([]imageView, 0, len(imgs))
	for _, c := range imgs {
		out = append(out, viewOfImage(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"images": out})
}

// handleImage is one of the project's images, or its thumbnail.
func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	c, err := s.store.ChatImageData(r.Context(), projectOf(r).ID, r.PathValue("imageId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "image_not_found", "This project has no such image.")
		return
	}
	if err != nil {
		s.failed(w, "an image could not be read", err)
		return
	}
	data, kind := c.Data, c.ContentType
	if r.URL.Query().Get("size") == "thumb" {
		data, kind = c.Thumb, c.ThumbType
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	// An image's ID is its bytes for good: kept by the customer's browser
	// alone.
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Content-Disposition", "inline; filename=\""+headerSafe(c.Name)+"\"")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// headerSafe is a name a quoted header value takes as it is: printable
// ASCII, no quote or backslash.
func headerSafe(name string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
}

// imagesBody is a message's images, by their IDs, as the web app sends
// them.
type imagesBody []string

// checkImages says the images a message names are some RAK could carry; the
// store checks that each is the project's and not sent yet.
func checkImages(ids imagesBody) *refusal {
	if len(ids) > store.MaxImagesPerMessage {
		return refused(http.StatusBadRequest, "too_many_images", "A message carries %d images at most.", store.MaxImagesPerMessage)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !store.ValidImageID(id) || seen[id] {
			return refused(http.StatusBadRequest, "invalid_images", "RAK could not read the message's images. Attach them again.")
		}
		seen[id] = true
	}
	return nil
}

// imagesGone is the refusal of a message whose images were not uploaded to
// the project, or were sent already.
func imagesGone() *refusal {
	return refused(http.StatusConflict, "images_gone",
		"An image of this message is no longer waiting to be sent. Attach it again.")
}

// promptOf is what the planner is sent of the customer's message: its words,
// and each image it carries by its ID (imageLines).
func promptOf(m store.Message, which string) string {
	lines := imageLines(store.ImagesOf(m), which)
	switch {
	case lines == "":
		return m.Text
	case strings.TrimSpace(m.Text) == "":
		return lines
	}
	return m.Text + "\n\n" + lines
}

// imageLines names a message's images for the planner, [image <id>: <name>,
// <width>×<height>] each, and says how it looks at one: a planner that
// cannot see images (the light one, whose model's endpoint takes no image
// through Inframan yet) is told so, and asks.
func imageLines(imgs []store.MessageImage, which string) string {
	if len(imgs) == 0 {
		return ""
	}
	var b strings.Builder
	if len(imgs) == 1 {
		b.WriteString("The customer attached an image:")
	} else {
		fmt.Fprintf(&b, "The customer attached %d images:", len(imgs))
	}
	for _, im := range imgs {
		fmt.Fprintf(&b, "\n%s", imageTag(im))
	}
	if which == store.PlannerLite {
		b.WriteString("\n(You cannot see images: where you need to know what one shows, ask the customer.)")
	} else {
		b.WriteString("\n(Look at one with rak_get_image when you need to see it.)")
	}
	return b.String()
}

// imageTag is an image as the planner is told of it.
func imageTag(im store.MessageImage) string {
	return fmt.Sprintf("[image %s: %s, %d×%d]", im.ID, im.Name, im.Width, im.Height)
}

// seedText is a message's words as a conversation started again is told
// them: with the images it carried named.
func seedText(m store.Message) string {
	text := strings.TrimSpace(m.Text)
	imgs := store.ImagesOf(m)
	if len(imgs) == 0 {
		return text
	}
	tags := make([]string, 0, len(imgs))
	for _, im := range imgs {
		tags = append(tags, imageTag(im))
	}
	if text == "" {
		return strings.Join(tags, " ")
	}
	return text + " " + strings.Join(tags, " ")
}
