// Package push sends Web Push messages (RFC 8030) the way every browser's
// push service takes them: the application server identified with VAPID
// (RFC 8292), the message encrypted for the browser with the aes128gcm
// content coding (RFC 8291). It uses the standard library alone.
//
// A browser subscribes with RAK's VAPID public key and hands RAK its
// subscription: the push service's endpoint (a URL that names the browser)
// and the browser's two keys, p256dh and auth. RAK posts each message to the
// endpoint; the push service delivers it to the browser's service worker,
// which shows it even while no page of RAK is open.
package push

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Keys is the application server's VAPID key pair: an ECDSA key on P-256. Its
// private key is RAK_VAPID_PRIVATE_KEY, the 32-byte scalar in base64url (as
// every Web Push library keeps one); its public key is what a browser
// subscribes with.
type Keys struct {
	priv *ecdsa.PrivateKey
	pub  []byte // the 65-byte uncompressed point
}

// GenerateKeys makes a new key pair.
func GenerateKeys() (Keys, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Keys{}, err
	}
	return keysOf(priv)
}

// ParsePrivateKey reads a private key written by PrivateKey (base64url, with
// or without padding; standard base64 is read too). Its error never quotes
// the key.
func ParsePrivateKey(s string) (Keys, error) {
	raw, err := decodeBase64(strings.TrimSpace(s))
	if err != nil {
		return Keys{}, errors.New("push: the VAPID private key is not base64url")
	}
	if len(raw) != 32 {
		return Keys{}, fmt.Errorf("push: the VAPID private key is %d bytes; it must be 32 (the P-256 scalar)", len(raw))
	}
	priv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return Keys{}, errors.New("push: the VAPID private key is not a P-256 private key")
	}
	return keysOf(priv)
}

func keysOf(priv *ecdsa.PrivateKey) (Keys, error) {
	pub, err := priv.PublicKey.Bytes()
	if err != nil {
		return Keys{}, err
	}
	return Keys{priv: priv, pub: pub}, nil
}

// Valid says the keys were made or read, not left zero.
func (k Keys) Valid() bool { return k.priv != nil }

// PrivateKey is the private key as RAK_VAPID_PRIVATE_KEY holds it: base64url
// with no padding.
func (k Keys) PrivateKey() string {
	if k.priv == nil {
		return ""
	}
	raw, err := k.priv.Bytes()
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// PublicKey is the public key a browser subscribes with
// (applicationServerKey): the uncompressed point in base64url, no padding.
func (k Keys) PublicKey() string { return base64.RawURLEncoding.EncodeToString(k.pub) }

// PublicKeyBytes is the uncompressed point.
func (k Keys) PublicKeyBytes() []byte { return append([]byte(nil), k.pub...) }

// decodeBase64 reads base64url or standard base64, padded or not: browsers
// hand their keys over in base64url, and a person may paste either.
func decodeBase64(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	return base64.RawURLEncoding.DecodeString(s)
}
