package android

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// SealLabel is what the sealing key is made from the session secret with:
// HMAC-SHA256(RAK_SESSION_SECRET, SealLabel), as the kit's app keys and the
// emails' unsubscribe tokens are made from it, each with a label of its own.
const SealLabel = "rak android keystore v1"

// Sealer seals an app's upload key and its password for the database:
// AES-256-GCM, a random nonce before each sealed value, the project's ID
// its additional data (with the app's name after it, for the Android app of
// another of the project's apps than its main one: web.sealedFor), so a
// value sealed for one project's app never opens as another's.
type Sealer struct {
	aead cipher.AEAD
}

// NewSealer is the sealer of the key made from secret (RAK's session
// secret); an error for none.
func NewSealer(secret []byte) (*Sealer, error) {
	if len(secret) == 0 {
		return nil, errors.New("android: no secret to seal upload keys with")
	}
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(SealLabel))
	block, err := aes.NewCipher(m.Sum(nil))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// Seal is plain sealed for projectID: the nonce, then the ciphertext and its
// tag.
func (s *Sealer) Seal(projectID string, plain []byte) []byte {
	nonce := make([]byte, s.aead.NonceSize(), s.aead.NonceSize()+len(plain)+s.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return s.aead.Seal(nonce, nonce, plain, []byte(projectID))
}

// Open is what Seal sealed for projectID; an error for anything else (another
// project's, another secret's, or a value changed).
func (s *Sealer) Open(projectID string, sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n+s.aead.Overhead() {
		return nil, errors.New("android: a sealed value too short to be one")
	}
	plain, err := s.aead.Open(nil, sealed[:n], sealed[n:], []byte(projectID))
	if err != nil {
		return nil, fmt.Errorf("android: a sealed value does not open: %w", err)
	}
	return plain, nil
}
