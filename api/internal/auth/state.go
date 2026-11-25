package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// oauthState is what a Google sign-in carries from its start to its callback,
// in a cookie RAK signs: the state Google hands back, the ID token's nonce,
// the PKCE verifier, and the page to land on.
type oauthState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"r"`
	Expires  int64  `json:"e"`
}

const stateFor = 10 * time.Minute

func randomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// pkceChallenge is the S256 challenge of a verifier (RFC 7636).
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func stateMAC(secret []byte, payload string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak-oauth-state:"))
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// seal writes the state as payload.mac.
func (s oauthState) seal(secret []byte) string {
	raw, _ := json.Marshal(s)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + base64.RawURLEncoding.EncodeToString(stateMAC(secret, payload))
}

// openState reads a sealed state, refusing one RAK did not sign or that has
// run out.
func openState(secret []byte, sealed string, now time.Time) (oauthState, error) {
	payload, mac, ok := strings.Cut(sealed, ".")
	if !ok {
		return oauthState{}, errors.New("the sign-in's cookie is not RAK's")
	}
	got, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil || !hmac.Equal(got, stateMAC(secret, payload)) {
		return oauthState{}, errors.New("the sign-in's cookie is not RAK's")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return oauthState{}, errors.New("the sign-in's cookie could not be read")
	}
	var s oauthState
	if err := json.Unmarshal(raw, &s); err != nil {
		return oauthState{}, errors.New("the sign-in's cookie could not be read")
	}
	if now.Unix() > s.Expires {
		return oauthState{}, errors.New("the sign-in took too long")
	}
	return s, nil
}

// DefaultNext is where a sign-in lands when it names no page of RAK's.
const DefaultNext = "/projects"

// safeNext is a page of RAK's own to land on after signing in: a path that
// begins with one slash, else DefaultNext. "//host" and "/\host" are other
// sites to a browser.
func safeNext(next string) string {
	if next == "" || len(next) > 2048 || next[0] != '/' {
		return DefaultNext
	}
	if len(next) > 1 && (next[1] == '/' || next[1] == '\\') {
		return DefaultNext
	}
	for _, r := range next {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return DefaultNext
		}
	}
	return next
}
