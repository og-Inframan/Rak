package whatsapp

import (
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// A design is shown on WhatsApp as a picture of its first screen at a
// phone's width: the shots service (shots/) takes it from the design's page,
// and WhatsApp fetches it from RAK for the message's header. Its address is
// public and unsigned-in, as WhatsApp's fetcher is no one, so it carries a
// token: the design (its project and its message) and when the address
// ends, signed with a key made from RAK's session secret for this alone.
// Anything else at that address is a 404.
//
// A picture is taken before its message is sent and kept a while (the
// cache below, bounded by its bytes), so WhatsApp's fetch finds it at once.
// A fetch that finds none (another replica, the api started again, an old
// picture let go) takes it again.

// ShotPath is where a design's picture is served: ShotPath + token + ".jpg".
const ShotPath = "/api/whatsapp/shots/"

// shotLabel names the key a picture's address is signed with.
const shotLabel = "rak whatsapp shot v1"

// shotMACLen is how much of the HMAC a token carries (144 bits).
const shotMACLen = 18

// shotPayloadLen is a token's design and end: a project's UUID, a message's
// ID and a Unix time, in bytes.
const shotPayloadLen = 16 + 8 + 8

func shotKey(secret []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(shotLabel))
	return m.Sum(nil)
}

func shotMAC(secret, payload []byte) []byte {
	m := hmac.New(sha256.New, shotKey(secret))
	m.Write(payload)
	return m.Sum(nil)[:shotMACLen]
}

// ShotToken is the token of a design's picture: its project, its message
// and when the address ends. false where the project's ID is not a UUID.
func ShotToken(secret []byte, projectID string, messageID int64, expires time.Time) (string, bool) {
	raw, err := hex.DecodeString(strings.ReplaceAll(projectID, "-", ""))
	if err != nil || len(raw) != 16 || len(projectID) != 36 || messageID <= 0 || len(secret) == 0 {
		return "", false
	}
	payload := make([]byte, 0, shotPayloadLen+shotMACLen)
	payload = append(payload, raw...)
	payload = binary.BigEndian.AppendUint64(payload, uint64(messageID))
	payload = binary.BigEndian.AppendUint64(payload, uint64(expires.Unix()))
	return base64.RawURLEncoding.EncodeToString(append(payload, shotMAC(secret, payload)...)), true
}

// ReadShotToken is the design a token names, where RAK signed it and it has
// not ended by now.
func ReadShotToken(secret []byte, token string, now time.Time) (projectID string, messageID int64, ok bool) {
	if len(secret) == 0 || len(token) > 100 {
		return "", 0, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != shotPayloadLen+shotMACLen {
		return "", 0, false
	}
	payload, mac := raw[:shotPayloadLen], raw[shotPayloadLen:]
	if !hmac.Equal(mac, shotMAC(secret, payload)) {
		return "", 0, false
	}
	id := binary.BigEndian.Uint64(payload[16:24])
	expires := int64(binary.BigEndian.Uint64(payload[24:32]))
	if id == 0 || id > 1<<62 || now.Unix() >= expires {
		return "", 0, false
	}
	u := payload[:16]
	projectID = hex.EncodeToString(u[0:4]) + "-" + hex.EncodeToString(u[4:6]) + "-" + hex.EncodeToString(u[6:8]) + "-" +
		hex.EncodeToString(u[8:10]) + "-" + hex.EncodeToString(u[10:16])
	return projectID, int64(id), true
}

// picturesOn says designs are sent as pictures: RAK has its picture taker
// and a key to sign their addresses with.
func (b *Bot) picturesOn() bool {
	return b.cfg.Shots != nil && len(b.cfg.ShotSecret) > 0 && b.cfg.PublicURL != ""
}

// pictureLink is the address WhatsApp fetches a design's picture from;
// false where it cannot be made.
func (b *Bot) pictureLink(projectID string, messageID int64) (string, bool) {
	token, ok := ShotToken(b.cfg.ShotSecret, projectID, messageID, b.cfg.Now().Add(b.cfg.ShotsFor))
	if !ok {
		return "", false
	}
	return b.cfg.PublicURL + ShotPath + token + ".jpg", true
}

// errNoDesign is a picture of a design that is not there.
var errNoDesign = errors.New("whatsapp: no such design")

// picture is the design's picture: kept, or taken now (one at a time a
// design, however many ask).
func (b *Bot) picture(ctx context.Context, projectID string, messageID int64) ([]byte, error) {
	if !b.picturesOn() {
		return nil, errors.New("whatsapp: designs are not drawn as pictures")
	}
	k := pictureKey{project: projectID, message: messageID}
	jpeg, f, leader := b.pics.claim(k)
	if jpeg != nil {
		return jpeg, nil
	}
	if !leader {
		select {
		case <-f.done:
			return f.jpeg, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	jpeg, err := b.takePicture(ctx, projectID, messageID)
	b.pics.finish(k, f, jpeg, err)
	return jpeg, err
}

func (b *Bot) takePicture(ctx context.Context, projectID string, messageID int64) ([]byte, error) {
	html, err := b.st.DesignHTML(ctx, projectID, messageID)
	switch {
	case errors.Is(err, store.ErrNotFound) || (err == nil && strings.TrimSpace(html) == ""):
		return nil, errNoDesign
	case err != nil:
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	start := b.cfg.Now()
	jpeg, err := b.cfg.Shots.Shot(sctx, html)
	if err != nil {
		b.log.Warn("whatsapp: a design's picture could not be taken", "project", projectID, "design", messageID, "error", err.Error())
		return nil, err
	}
	b.log.Info("whatsapp: a design's picture taken", "project", projectID, "design", messageID, "bytes", len(jpeg),
		"ms", b.cfg.Now().Sub(start).Milliseconds())
	return jpeg, nil
}

// handleShot serves a design's picture to WhatsApp's fetcher, by its
// token; a 404 for any address RAK did not sign, or signed and that has
// ended. The token is never logged.
func (b *Bot) handleShot(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutSuffix(r.PathValue("file"), ".jpg")
	projectID, messageID, valid := ReadShotToken(b.cfg.ShotSecret, token, b.cfg.Now())
	if !ok || !valid || !b.picturesOn() {
		writeError(w, http.StatusNotFound, "not_found", "There is no such picture.")
		return
	}
	jpeg, err := b.picture(r.Context(), projectID, messageID)
	switch {
	case errors.Is(err, errNoDesign):
		writeError(w, http.StatusNotFound, "not_found", "There is no such picture.")
		return
	case err != nil:
		w.Header().Set("Retry-After", "10")
		writeError(w, http.StatusServiceUnavailable, "not_taken", "The picture could not be taken just now.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", strconv.Itoa(len(jpeg)))
	// The address names the design and its end, and a design's page does
	// not change: it may be kept.
	h.Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(jpeg)
	}
}

// pictureKey is a design: its project and its message.
type pictureKey struct {
	project string
	message int64
}

// pictureCache keeps the pictures taken, the oldest let go first once they
// pass max bytes, and the pictures being taken, so a design is taken once
// however many ask at once.
type pictureCache struct {
	mu    sync.Mutex
	max   int
	size  int
	order *list.List // of *cached, newest first
	items map[pictureKey]*list.Element
	busy  map[pictureKey]*flight
}

type cached struct {
	key  pictureKey
	jpeg []byte
}

// flight is a picture being taken, which others wait for.
type flight struct {
	done chan struct{}
	jpeg []byte
	err  error
}

func newPictureCache(max int) *pictureCache {
	return &pictureCache{max: max, order: list.New(), items: map[pictureKey]*list.Element{}, busy: map[pictureKey]*flight{}}
}

// claim is k's picture where it is kept; else the flight that takes it, and
// whether the caller is the one to (leader) or one to wait for it.
func (c *pictureCache) claim(k pictureKey) (jpeg []byte, f *flight, leader bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[k]; ok {
		c.order.MoveToFront(e)
		return e.Value.(*cached).jpeg, nil, false
	}
	if f, ok := c.busy[k]; ok {
		return nil, f, false
	}
	f = &flight{done: make(chan struct{})}
	c.busy[k] = f
	return nil, f, true
}

// finish ends k's flight, keeping its picture where it was taken.
func (c *pictureCache) finish(k pictureKey, f *flight, jpeg []byte, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f.jpeg, f.err = jpeg, err
	delete(c.busy, k)
	close(f.done)
	if err != nil || len(jpeg) == 0 || len(jpeg) > c.max {
		return
	}
	if e, ok := c.items[k]; ok {
		c.size -= len(e.Value.(*cached).jpeg)
		c.order.Remove(e)
	}
	for c.size+len(jpeg) > c.max && c.order.Len() > 0 {
		old := c.order.Back()
		c.size -= len(old.Value.(*cached).jpeg)
		delete(c.items, old.Value.(*cached).key)
		c.order.Remove(old)
	}
	c.items[k] = c.order.PushFront(&cached{key: k, jpeg: jpeg})
	c.size += len(jpeg)
}

// get is k's picture where it is kept.
func (c *pictureCache) get(k pictureKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[k]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*cached).jpeg, true
}
