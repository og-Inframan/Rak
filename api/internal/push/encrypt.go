package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

// The aes128gcm content coding of RFC 8188 with Web Push's key derivation
// (RFC 8291): the message is encrypted for one browser, with its p256dh key
// and its auth secret, under a key pair made for this message alone.

const (
	// recordSize is the one record's size the header names: a message is
	// one record, at most this long.
	recordSize = 4096
	// headerLen is the coding's header: a salt of 16 bytes, the record size
	// (4), the key id's length (1) and the key id, the sender's public key
	// (65).
	headerLen = 16 + 4 + 1 + 65
	// tagLen is AES-GCM's tag.
	tagLen = 16
	// MaxPayload is the longest message: a push service takes a body of
	// 4096 bytes, and the header, the padding delimiter and the tag take the
	// rest.
	MaxPayload = recordSize - headerLen - tagLen - 1
)

// ErrPayloadTooLarge is a message longer than MaxPayload.
var ErrPayloadTooLarge = fmt.Errorf("push: a message is %d bytes at most", MaxPayload)

// Encrypt is plaintext encrypted for the browser whose p256dh key (the
// 65-byte uncompressed point) and auth secret (16 bytes) are given: the body
// of the push message, in the aes128gcm content coding.
func Encrypt(p256dh, auth, plaintext []byte) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return encrypt(p256dh, auth, plaintext, salt, as)
}

// encrypt is Encrypt with its salt and the sender's key pair given: RFC
// 8291's example is checked with them.
func encrypt(p256dh, auth, plaintext, salt []byte, as *ecdh.PrivateKey) ([]byte, error) {
	if len(plaintext) > MaxPayload {
		return nil, ErrPayloadTooLarge
	}
	if len(auth) != 16 {
		return nil, fmt.Errorf("push: the browser's auth secret is %d bytes; it must be 16", len(auth))
	}
	if len(salt) != 16 {
		return nil, errors.New("push: the salt must be 16 bytes")
	}
	ua, err := ecdh.P256().NewPublicKey(p256dh)
	if err != nil {
		return nil, errors.New("push: the browser's p256dh key is not a P-256 public key")
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()
	cek, nonce, err := deriveKeys(shared, auth, p256dh, asPublic, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// The one record, and so the last: its padding delimiter is 0x02, and it
	// is given no padding.
	record := append(append(make([]byte, 0, len(plaintext)+1), plaintext...), 0x02)
	var out bytes.Buffer
	out.Grow(headerLen + len(record) + tagLen)
	out.Write(salt)
	var rs [4]byte
	binary.BigEndian.PutUint32(rs[:], recordSize)
	out.Write(rs[:])
	out.WriteByte(byte(len(asPublic)))
	out.Write(asPublic)
	out.Write(gcm.Seal(nil, nonce, record, nil))
	return out.Bytes(), nil
}

// deriveKeys is RFC 8291's section 3.4: the input keying material from the
// shared secret and the browser's auth secret, then the content encryption
// key and the nonce from it and the salt (RFC 8188, section 2.2).
func deriveKeys(shared, auth, uaPublic, asPublic, salt []byte) (cek, nonce []byte, err error) {
	keyInfo := make([]byte, 0, 14+len(uaPublic)+len(asPublic))
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, uaPublic...)
	keyInfo = append(keyInfo, asPublic...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(keyInfo), 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	if nonce, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12); err != nil {
		return nil, nil, err
	}
	return cek, nonce, nil
}

// Decrypt is what the browser does with a message: the plaintext of body,
// for the browser whose private key and auth secret are given. RAK never
// decrypts a message; the tests check Encrypt with it.
func Decrypt(ua *ecdh.PrivateKey, auth, body []byte) ([]byte, error) {
	if len(body) < headerLen+tagLen+1 {
		return nil, errors.New("push: the body is shorter than a header and a record")
	}
	salt := body[:16]
	idLen := int(body[20])
	if idLen != 65 || len(body) < 21+idLen+tagLen+1 {
		return nil, errors.New("push: the header's key id is not a P-256 public key")
	}
	asPublic := body[21 : 21+idLen]
	as, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		return nil, err
	}
	shared, err := ua.ECDH(as)
	if err != nil {
		return nil, err
	}
	cek, nonce, err := deriveKeys(shared, auth, ua.PublicKey().Bytes(), asPublic, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	record, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	if err != nil {
		return nil, errors.New("push: the record does not open")
	}
	// The padding is zeros after the delimiter; the last record's is 0x02.
	i := len(record) - 1
	for i >= 0 && record[i] == 0 {
		i--
	}
	if i < 0 || record[i] != 0x02 {
		return nil, errors.New("push: the record has no last-record delimiter")
	}
	return record[:i], nil
}
