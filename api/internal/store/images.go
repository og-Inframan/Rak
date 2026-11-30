package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Images a customer sends RAK's planner in the chat: a screenshot of what is
// wrong, a design they like, their logo or photos of their products. The api
// reads each as it is uploaded and writes it again, smaller and with nothing
// of its file but its pixels (internal/kit's ReadPicture), and keeps it here
// with a thumbnail; the message the customer sends names the images it
// carries (its data, a MessageImages), and the planner is told each by its ID
// and looks at one with rak_get_image when it needs to.
//
// An image the planner marks as part of the app (rak_mark_asset: the logo, a
// product's photo) is an asset: it is given a path in the app's repository,
// under AssetDir, and the orchestrator commits it there before the next
// builder's run starts, so the builder finds it and uses it. Every other
// image stays in RAK's database and is never put in the app.

// The limits of a chat's images.
const (
	// MaxImagesPerMessage is the most images one message carries.
	MaxImagesPerMessage = 4
	// MaxImageName is the longest name an image is kept with, in
	// characters.
	MaxImageName = 80
	// MaxAssetUse is the longest an asset's use may be, in characters.
	MaxAssetUse = 120
)

// publicDir is the frontend's public folder, which the app serves at its
// root, and AssetDir where an app's assets are put in its repository: served
// at /uploads/….
const (
	publicDir = "frontend/public"
	AssetDir  = publicDir + "/uploads"
)

// AssetsManifest is the file of the repository that lists every asset with
// what it is for, which the builders read.
const AssetsManifest = ".rak/uploads.md"

// ChatImage is an image a customer uploaded to a project's chat.
type ChatImage struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	UserID    string `json:"-"`
	// MessageID is the message that carried it; nil while it is uploaded and
	// not sent yet.
	MessageID   *int64 `json:"message_id,omitempty"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Bytes       int    `json:"bytes"`
	// Data is the image, and Thumb a small one of it (ThumbType): read by
	// ChatImageData alone, never by the lists.
	Data      []byte `json:"-"`
	Thumb     []byte `json:"-"`
	ThumbType string `json:"-"`
	// AssetUse is what the planner marked it for in the app ("the app's
	// logo"), "" where it is no asset; AssetPath its file in the app's
	// repository, kept once given whatever the use becomes.
	AssetUse  string     `json:"asset_use,omitempty"`
	AssetPath string     `json:"asset_path,omitempty"`
	AssetAt   *time.Time `json:"asset_at,omitempty"`
	// CommittedAt is when the orchestrator put the asset in the app's
	// repository; nil while it is not there.
	CommittedAt *time.Time `json:"committed_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// IsAsset says the image is marked as part of the app.
func (c ChatImage) IsAsset() bool { return c.AssetUse != "" && c.AssetPath != "" }

// AssetURL is the asset's address in the app, from the site's root: its
// path under the frontend's public folder.
func (c ChatImage) AssetURL() string {
	rest, ok := strings.CutPrefix(c.AssetPath, publicDir+"/")
	if !ok {
		return ""
	}
	return "/" + rest
}

// MessageImages is a text message's data where it carries images: each by
// its ID, with what the transcript shows of it.
type MessageImages struct {
	Images []MessageImage `json:"images"`
}

// MessageImage is an image as a message names it.
type MessageImage struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
}

// ImagesOf are the images a message carries, none where it carries none.
func ImagesOf(m Message) []MessageImage {
	if m.Kind != KindText && m.Kind != "" {
		return nil
	}
	data := strings.TrimSpace(string(m.Data))
	if data == "" || data == "null" {
		return nil
	}
	var mi MessageImages
	if json.Unmarshal([]byte(data), &mi) != nil {
		return nil
	}
	return mi.Images
}

// checkMessageImages says a text message's data is the images it carries.
func checkMessageImages(data []byte) error {
	var mi MessageImages
	if json.Unmarshal(data, &mi) != nil {
		return errors.New("store: a text message's data is not its images")
	}
	if len(mi.Images) == 0 || len(mi.Images) > MaxImagesPerMessage {
		return fmt.Errorf("store: a message carries 1 to %d images, not %d", MaxImagesPerMessage, len(mi.Images))
	}
	for _, im := range mi.Images {
		if !ValidImageID(im.ID) {
			return fmt.Errorf("store: %q is no image's ID", im.ID)
		}
	}
	return nil
}

// Images are the chat's images (Store).
type Images interface {
	// AddChatImage keeps an uploaded image, not sent yet; its ID and time
	// are the store's. It is returned without its bytes.
	AddChatImage(ctx context.Context, img ChatImage) (ChatImage, error)
	// ChatImage is the project's image of that ID, without its bytes;
	// ErrNotFound for one that is not the project's.
	ChatImage(ctx context.Context, projectID, id string) (ChatImage, error)
	// ChatImageData is ChatImage with its bytes and its thumbnail's.
	ChatImageData(ctx context.Context, projectID, id string) (ChatImage, error)
	// ChatImages are the project's images that were sent, oldest first,
	// without their bytes.
	ChatImages(ctx context.Context, projectID string) ([]ChatImage, error)
	// AddMessageWithImages keeps the customer's text message carrying the
	// images ids (in that order) as one: its data names them, and each is
	// the message's. An image that is not the project's, or was sent with a
	// message already, refuses all of it with ErrConflict.
	AddMessageWithImages(ctx context.Context, m Message, ids []string) (Message, error)
	// MarkImageAsset marks a sent image as part of the app, for use: its
	// path in the repository is given the first time (AssetFileName, a
	// number added where another asset of the project has it), and kept.
	MarkImageAsset(ctx context.Context, projectID, id, use string) (ChatImage, error)
	// UnmarkImageAsset makes it no asset again; one put in the repository
	// already stays there.
	UnmarkImageAsset(ctx context.Context, projectID, id string) (ChatImage, error)
	// ProjectAssets are the project's assets, oldest first, with the bytes
	// of those not in the repository yet.
	ProjectAssets(ctx context.Context, projectID string) ([]ChatImage, error)
	// MarkAssetsCommitted records that the assets ids are in the project's
	// repository.
	MarkAssetsCommitted(ctx context.Context, projectID string, ids []string, at time.Time) error
	// ChatImageCounts are how many images the customer has uploaded since a
	// time, and how many the project keeps.
	ChatImageCounts(ctx context.Context, userID, projectID string, since time.Time) (byUser, inProject int, err error)
	// SweepChatImages deletes the project's images that were never sent,
	// uploaded before a time.
	SweepChatImages(ctx context.Context, projectID string, before time.Time) error
}

// NewImageID is a new image's ID: img_ and twelve letters and digits.
func NewImageID() (string, error) {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	out := make([]byte, 0, 16)
	out = append(out, "img_"...)
	for _, c := range b {
		out = append(out, alphabet[int(c)%len(alphabet)])
	}
	return string(out), nil
}

// ValidImageID says s is an image's ID as NewImageID makes them.
func ValidImageID(s string) bool {
	rest, ok := strings.CutPrefix(s, "img_")
	if !ok || len(rest) != 12 {
		return false
	}
	for _, c := range rest {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// CleanImageName is a file's name as an image is kept with: its base, with no
// control characters, at most MaxImageName characters, ending in ext (jpg or
// png, what it was written as); "image.<ext>" where nothing is left.
func CleanImageName(name, ext string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if dot := strings.LastIndex(name, "."); dot > 0 {
		name = name[:dot]
	} else if dot == 0 {
		name = ""
	}
	name = strings.Trim(name, " .")
	if name == "" {
		name = "image"
	}
	max := MaxImageName - len(ext) - 1
	if r := []rune(name); len(r) > max {
		name = strings.TrimSpace(string(r[:max]))
	}
	return name + "." + ext
}

// AssetFileName is the path in the app's repository an asset is given: a
// name of lower-case letters, digits and hyphens made from its use (else
// from its name), under AssetDir, with n (from 2) before its extension where
// the name is another asset's already.
func AssetFileName(use, name, contentType string, n int) string {
	ext := "jpg"
	if contentType == "image/png" {
		ext = "png"
	}
	base := assetSlug(use)
	if base == "" {
		base = assetSlug(strings.TrimSuffix(name, path.Ext(name)))
	}
	if base == "" {
		base = "image"
	}
	if n > 1 {
		base = fmt.Sprintf("%s-%d", base, n)
	}
	return AssetDir + "/" + base + "." + ext
}

// assetSlug is s in lower-case ASCII letters and digits, a hyphen between
// words, at most 40 characters.
func assetSlug(s string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if hyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			hyphen = false
			b.WriteRune(r)
		default:
			hyphen = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// AssetsManifestText is AssetsManifest's content for a project's assets:
// each by its address in the app and its file, with what it is for.
func AssetsManifestText(assets []ChatImage) string {
	var b strings.Builder
	b.WriteString("# The owner's images\n\n")
	b.WriteString("RAK writes this file. Each image below is one the app's owner gave RAK in the chat, " +
		"kept in " + AssetDir + "/ and served at its address from the site's root. Use each for what it says, " +
		"wherever SPEC.md, CHANGES.md or a task names that use, in place of any stock photo or placeholder. " +
		"Never move, rename, delete or rewrite them.\n\n")
	for _, a := range assets {
		if !a.IsAsset() {
			continue
		}
		fmt.Fprintf(&b, "- `%s` (%s, %d×%d): %s\n", a.AssetURL(), a.AssetPath, a.Width, a.Height, oneLine(a.AssetUse))
	}
	return b.String()
}

// AssetsBrief is what a builder is told of the owner's images among imgs
// (those that are assets), in its run's input and its next task: each by its
// address in the app, its file and what it is for; "" for none.
func AssetsBrief(imgs []ChatImage) string {
	var lines []string
	for _, a := range imgs {
		if a.IsAsset() {
			lines = append(lines, fmt.Sprintf("- %s (%s): %s", a.AssetURL(), a.AssetPath, oneLine(a.AssetUse)))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "The owner's own images, in the repository (" + AssetsManifest + " lists them): use each for what it is, " +
		"by its address from the site's root, wherever the task or SPEC.md needs it, never a stock photo or a placeholder " +
		"in its place, and never move, rename or rewrite them.\n" + strings.Join(lines, "\n")
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
