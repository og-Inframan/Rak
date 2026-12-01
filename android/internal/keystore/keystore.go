// Package keystore makes an app's upload key, a PKCS#12 keystore of keytool's, and
// reads the SHA-256 fingerprint of a keystore's certificate, the one Digital Asset
// Links names.
package keystore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The upload key's shape.
const (
	Alias          = "upload"
	ValidityDays   = 9125 // 25 years, what Google Play asks of an upload key
	PasswordLength = 32
	MaxCommonName  = 64 // X.520's upper bound on a common name
)

// passwordEnv carries the keystore's password to keytool: in its environment,
// which only its own user can read, never on its command line.
const passwordEnv = "RAK_KEYSTORE_PASSWORD"

// Keystore is an upload key.
type Keystore struct {
	P12      []byte
	Password string
	Alias    string
	SHA256   string // the certificate's fingerprint: upper case, colon-separated
}

// Tool runs keytool.
type Tool struct {
	Keytool string // "keytool" unless set
	TempDir string // where a keystore is written while keytool reads it; os.TempDir() unless set
}

// ErrOpen is a keystore keytool cannot open with the password and alias it is given.
var ErrOpen = errors.New("the keystore could not be opened with this password and alias")

func (t Tool) keytool() string {
	if t.Keytool != "" {
		return t.Keytool
	}
	return "keytool"
}

// CommonNameProblem says what is wrong with a certificate's common name, or "".
func CommonNameProblem(cn string) string {
	switch {
	case strings.TrimSpace(cn) == "":
		return "is required"
	case !utf8.ValidString(cn):
		return "is not UTF-8"
	case utf8.RuneCountInString(cn) > MaxCommonName:
		return fmt.Sprintf("must be at most %d characters", MaxCommonName)
	}
	for _, c := range cn {
		if unicode.IsControl(c) {
			return "must be one line, with no control characters"
		}
	}
	return ""
}

// Generate makes an upload key: RSA 2048, a self-signed certificate of 25 years
// for the common name, in a PKCS#12 keystore under a new random password.
func (t Tool) Generate(ctx context.Context, commonName string) (*Keystore, error) {
	if msg := CommonNameProblem(commonName); msg != "" {
		return nil, fmt.Errorf("common_name %s", msg)
	}
	dir, err := os.MkdirTemp(t.TempDir, "rak-keystore-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	password, err := NewPassword()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "upload.p12")
	_, err = t.run(ctx, password,
		"-genkeypair", "-keyalg", "RSA", "-keysize", "2048", "-validity", fmt.Sprint(ValidityDays),
		"-storetype", "PKCS12", "-alias", Alias, "-keystore", path,
		"-dname", DistinguishedName(strings.TrimSpace(commonName)),
		"-storepass:env", passwordEnv, "-keypass:env", passwordEnv, "-noprompt")
	if err != nil {
		return nil, fmt.Errorf("keytool -genkeypair: %w", err)
	}
	p12, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sha, err := t.fingerprintFile(ctx, path, password, Alias)
	if err != nil {
		return nil, err
	}
	return &Keystore{P12: p12, Password: password, Alias: Alias, SHA256: sha}, nil
}

// Fingerprint is the SHA-256 fingerprint of the certificate under alias in a
// PKCS#12 keystore, read by keytool with the password: ErrOpen where it cannot.
func (t Tool) Fingerprint(ctx context.Context, p12 []byte, password, alias string) (string, error) {
	dir, err := os.MkdirTemp(t.TempDir, "rak-keystore-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "upload.p12")
	if err := os.WriteFile(path, p12, 0o600); err != nil {
		return "", err
	}
	return t.fingerprintFile(ctx, path, password, alias)
}

func (t Tool) fingerprintFile(ctx context.Context, path, password, alias string) (string, error) {
	out, err := t.run(ctx, password, "-exportcert", "-rfc", "-alias", alias,
		"-keystore", path, "-storetype", "PKCS12", "-storepass:env", passwordEnv)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w (%v)", ErrOpen, err)
	}
	der, err := ExportedCertificate(out)
	if err != nil {
		return "", err
	}
	return SHA256Fingerprint(der), nil
}

// run runs keytool with the password in its environment. Its error carries
// keytool's own words, which never hold the password.
func (t Tool) run(ctx context.Context, password string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, t.keytool(), args...)
	// A name past ASCII reaches keytool as it was written only under a UTF-8 locale.
	cmd.Env = append(os.Environ(), passwordEnv+"="+password, "LC_ALL=C.UTF-8")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := keytoolMessage(stdout.String() + "\n" + stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return stdout.Bytes(), nil
}

// keytoolMessage is keytool's error line: its "keytool error: …", without the
// JVM's own notes (JAVA_TOOL_OPTIONS and the like).
func keytoolMessage(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "keytool error:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "keytool error:"))
		}
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "Picked up ") {
			return line
		}
	}
	return ""
}

// ExportedCertificate is the DER of the certificate keytool -exportcert -rfc
// prints, checked to be one.
func ExportedCertificate(out []byte) ([]byte, error) {
	rest := out
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, errors.New("keytool printed no certificate")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return nil, fmt.Errorf("keytool's certificate: %w", err)
		}
		return block.Bytes, nil
	}
}

// SHA256Fingerprint is a certificate's SHA-256, as keytool and the Play Console
// write it: upper-case hex, its bytes separated by colons.
func SHA256Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// DistinguishedName is a certificate subject of one common name, escaped as
// RFC 2253 escapes it, which keytool -dname reads.
func DistinguishedName(cn string) string {
	var b strings.Builder
	b.WriteString("CN=")
	runes := []rune(cn)
	for i, c := range runes {
		switch {
		case strings.ContainsRune(`,+"\<>;=`, c):
			b.WriteByte('\\')
		case c == '#' && i == 0:
			b.WriteByte('\\')
		case c == ' ' && (i == 0 || i == len(runes)-1):
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

const passwordAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// NewPassword is 32 random letters and digits: about 190 bits.
func NewPassword() (string, error) {
	var b strings.Builder
	max := big.NewInt(int64(len(passwordAlphabet)))
	for i := 0; i < PasswordLength; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(passwordAlphabet[n.Int64()])
	}
	return b.String(), nil
}
