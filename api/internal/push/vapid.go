package push

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

// VAPID (RFC 8292): each request to a push service carries a JWT, signed
// with ES256 by the application server's key, naming the push service's
// origin (aud), when it expires (exp, at most 24 hours on) and who to write
// to about it (sub, a mailto: or https: URI).

// TokenLifetime is how long a VAPID token is good for: half the 24 hours the
// RFC allows, so a push service's clock running ahead never refuses one.
const TokenLifetime = 12 * time.Hour

// jwtHeader is the one header RAK's tokens have.
var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))

// Audience is the origin of a push resource URL: its scheme and host.
func Audience(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("push: the endpoint is not an absolute URL")
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

// CheckSubject says what is wrong with a VAPID subject: it must be a mailto:
// or an https: URI.
func CheckSubject(sub string) error {
	u, err := url.Parse(sub)
	switch {
	case err != nil:
		return errors.New("push: the VAPID subject is not a URI")
	case u.Scheme == "mailto" && strings.Contains(u.Opaque, "@"):
		return nil
	case u.Scheme == "https" && u.Host != "":
		return nil
	}
	return errors.New("push: the VAPID subject must be a mailto: address or an https: address")
}

// Token is a VAPID JWT for the push service at audience, from now.
func (k Keys) Token(audience, subject string, now time.Time) (string, error) {
	if k.priv == nil {
		return "", errors.New("push: no VAPID key")
	}
	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub,omitempty"`
	}{audience, now.Add(TokenLifetime).Unix(), subject})
	if err != nil {
		return "", err
	}
	signing := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, sum[:])
	if err != nil {
		return "", err
	}
	// JWS's ES256 signature is r and s, each 32 bytes, not ASN.1.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// Authorization is the request's Authorization header for endpoint: the
// "vapid" scheme, the token (t) and the public key (k).
func (k Keys) Authorization(endpoint, subject string, now time.Time) (string, error) {
	aud, err := Audience(endpoint)
	if err != nil {
		return "", err
	}
	t, err := k.Token(aud, subject, now)
	if err != nil {
		return "", err
	}
	return "vapid t=" + t + ", k=" + k.PublicKey(), nil
}

// Claims are a VAPID token's claims as VerifyToken reads them.
type Claims struct {
	Aud string `json:"aud"`
	Exp int64  `json:"exp"`
	Sub string `json:"sub"`
}

// VerifyToken checks a VAPID token's signature against the public key (the
// uncompressed point) and returns its claims: what a push service does with
// it. RAK's tests read its own tokens, and RFC 8292's example, with it.
func VerifyToken(token string, publicKey []byte) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, errors.New("push: a JWT is three parts")
	}
	head, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, errors.New("push: the JWT's header is not base64url")
	}
	var h struct {
		Typ string `json:"typ"`
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(head, &h); err != nil || h.Alg != "ES256" {
		return Claims{}, errors.New("push: the JWT is not ES256")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return Claims{}, errors.New("push: the JWT's signature is not 64 bytes")
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), publicKey)
	if err != nil {
		return Claims{}, errors.New("push: the public key is not a P-256 point")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return Claims{}, errors.New("push: the JWT's signature does not verify")
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, errors.New("push: the JWT's claims are not base64url")
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil {
		return Claims{}, fmt.Errorf("push: the JWT's claims are not JSON: %w", err)
	}
	return c, nil
}
