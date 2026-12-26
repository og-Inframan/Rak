package kit

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MediaTicket is what an upload ticket says: the app it is for, a nonce that
// makes it single (MediaStore.UseTicket records it), when it expires, the
// most bytes its file may be, and whether that is an image (no kind) or a
// video.
type MediaTicket struct {
	Slug     string
	Nonce    string
	Expires  time.Time
	MaxBytes int64
	Kind     string
}

// A ticket is "rkt1.<payload>.<mac>": the payload base64url JSON, the mac
// HMAC-SHA256(KeySecret, "rak-kit-media-ticket:" + payload), base64url. The
// prefix keeps its macs apart from app keys', made from the same secret.
const (
	mediaTicketVersion = "rkt1"
	mediaTicketDomain  = "rak-kit-media-ticket:"
	// mediaTicketMaxLen is longer than any ticket the kit makes; a longer one
	// is refused before anything is worked out.
	mediaTicketMaxLen = 512
)

type mediaTicketClaims struct {
	App      string `json:"app"`
	Nonce    string `json:"n"`
	Expires  int64  `json:"exp"`
	MaxBytes int64  `json:"max"`
	Kind     string `json:"kind,omitempty"`
}

func signMediaTicket(secret []byte, t MediaTicket) string {
	claims, _ := json.Marshal(mediaTicketClaims{App: t.Slug, Nonce: t.Nonce, Expires: t.Expires.Unix(), MaxBytes: t.MaxBytes, Kind: t.Kind})
	payload := base64.RawURLEncoding.EncodeToString(claims)
	return mediaTicketVersion + "." + payload + "." + mediaTicketMAC(secret, payload)
}

func mediaTicketMAC(secret []byte, payload string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(mediaTicketDomain + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

var errBadTicket = errors.New("kit: not a ticket RAK made")

// parseMediaTicket is what a ticket says, once its mac is the kit's. Whether
// it expired, or was used, is the caller's to judge.
func parseMediaTicket(secret []byte, ticket string) (MediaTicket, error) {
	if ticket == "" || len(ticket) > mediaTicketMaxLen {
		return MediaTicket{}, errBadTicket
	}
	parts := strings.Split(ticket, ".")
	if len(parts) != 3 || parts[0] != mediaTicketVersion {
		return MediaTicket{}, errBadTicket
	}
	if !hmac.Equal([]byte(mediaTicketMAC(secret, parts[1])), []byte(parts[2])) {
		return MediaTicket{}, errBadTicket
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return MediaTicket{}, errBadTicket
	}
	var c mediaTicketClaims
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || dec.More() {
		return MediaTicket{}, errBadTicket
	}
	if !mediaSlugPattern.MatchString(c.App) || c.Nonce == "" || len(c.Nonce) > 64 ||
		c.Expires <= 0 || c.MaxBytes <= 0 || c.MaxBytes > mediaMaxOf(c.Kind) {
		return MediaTicket{}, errBadTicket
	}
	return MediaTicket{Slug: c.App, Nonce: c.Nonce, Expires: time.Unix(c.Expires, 0), MaxBytes: c.MaxBytes, Kind: c.Kind}, nil
}
