package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/store"
)

// A live note says where to find what went live and the way to it, screen
// by screen, each with its picture from the app's walkthrough (store/
// walkthrough.go). On WhatsApp, inside the 24 hours, each screen is sent as
// its picture after the live message, its step as the caption; a screen
// with no picture, or where pictures cannot be sent, is said in words. Its
// picture's address is public and unsigned-in, as a design's is, so it
// carries a token signed for this alone: the project, the picture and when
// the address ends.

// WalkthroughPath is where a walkthrough's picture is served:
// WalkthroughPath + token + ".jpg".
const WalkthroughPath = "/api/whatsapp/walkthrough/"

// walkthroughLabel names the key a walkthrough picture's address is signed
// with: another than a design's or a palette's.
const walkthroughLabel = "rak whatsapp walkthrough v1"

// WalkthroughToken is the token of a walkthrough's picture: its project,
// the picture and when the address ends. false where it cannot be made.
func WalkthroughToken(secret []byte, projectID string, imageID int64, expires time.Time) (string, bool) {
	if imageID <= 0 {
		return "", false
	}
	return signedToken(secret, walkthroughLabel, projectID, uint64(imageID), expires)
}

// ReadWalkthroughToken is the picture a token names, where RAK signed it and
// it has not ended by now.
func ReadWalkthroughToken(secret []byte, token string, now time.Time) (projectID string, imageID int64, ok bool) {
	projectID, id, ok := readSignedToken(secret, walkthroughLabel, token, now)
	if !ok || id > 1<<62 {
		return "", 0, false
	}
	return projectID, int64(id), true
}

// walkthroughImages is a store that keeps the walkthroughs' pictures.
type walkthroughImages interface {
	WalkthroughImage(ctx context.Context, projectID string, id int64) (store.WalkthroughImage, error)
}

// walkthroughLink is the address WhatsApp fetches a walkthrough's picture
// from; false where it cannot be made (no key to sign it, no address, or a
// store that keeps no pictures).
func (b *Bot) walkthroughLink(projectID string, imageID int64) (string, bool) {
	if _, ok := b.st.(walkthroughImages); !ok || len(b.cfg.ShotSecret) == 0 || b.cfg.PublicURL == "" {
		return "", false
	}
	token, ok := WalkthroughToken(b.cfg.ShotSecret, projectID, imageID, b.cfg.Now().Add(b.cfg.ShotsFor))
	if !ok {
		return "", false
	}
	return b.cfg.PublicURL + WalkthroughPath + token + ".jpg", true
}

// WalkthroughRef is what a live note's screens are kept as sent for: not a
// moment's, so they count against no moment's hourly limit.
func WalkthroughRef(messageID int64) string { return fmt.Sprintf("walkthrough:%d", messageID) }

// tellWalkthrough sends a live moment's way to what went live, after its
// message: each screen's picture with its step as the caption, and the
// steps with no picture in words. Best effort: the moment is told already.
func (b *Bot) tellWalkthrough(ctx context.Context, phone string, m notify.WhatsAppMoment) {
	if m.Card == nil || len(m.Words.Steps) == 0 {
		return
	}
	ref := WalkthroughRef(m.MessageID)
	var words []string
	for i, step := range m.Words.Steps {
		var imageID int64
		if i < len(m.Card.Screens) {
			imageID = m.Card.Screens[i].ImageID
		}
		if link, ok := b.walkthroughLink(m.ProjectID, imageID); ok {
			if _, err := b.send(ctx, phone, ImageMessage(link, step), ref); err == nil {
				continue
			}
		}
		words = append(words, step)
	}
	if len(words) > 0 {
		b.sendText(ctx, phone, strings.Join(words, "\n"), ref)
	}
}

// handleWalkthroughPicture serves a walkthrough's picture to WhatsApp's
// fetcher, by its token; a 404 for any address RAK did not sign, or signed
// and that has ended. The token is never logged.
func (b *Bot) handleWalkthroughPicture(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	token, ok := strings.CutSuffix(file, ".jpg")
	projectID, imageID, valid := ReadWalkthroughToken(b.cfg.ShotSecret, token, b.cfg.Now())
	ws, keeps := b.st.(walkthroughImages)
	if !ok || !valid || !keeps {
		writeError(w, http.StatusNotFound, "not_found", "There is no such picture.")
		return
	}
	img, err := ws.WalkthroughImage(r.Context(), projectID, imageID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "There is no such picture.")
		return
	case err != nil:
		w.Header().Set("Retry-After", "10")
		writeError(w, http.StatusServiceUnavailable, "not_read", "The picture could not be read just now.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", img.ContentType)
	h.Set("Content-Length", strconv.Itoa(len(img.Data)))
	// A picture's ID is its bytes for good.
	h.Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(img.Data)
	}
}
