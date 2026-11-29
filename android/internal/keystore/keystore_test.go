package keystore

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func certificate(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "Apni Dukaan"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func TestSHA256FingerprintIsUpperCaseHexWithColons(t *testing.T) {
	der := certificate(t)
	got := SHA256Fingerprint(der)
	if !regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`).MatchString(got) {
		t.Fatalf("%q is not 32 bytes of upper-case hex with colons", got)
	}
	sum := sha256.Sum256(der)
	if want := strings.ToUpper(hex.EncodeToString(sum[:])); strings.ReplaceAll(got, ":", "") != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestExportedCertificateReadsKeytoolsOutput(t *testing.T) {
	der := certificate(t)
	out := "Picked up JAVA_TOOL_OPTIONS: -Dfoo=bar\n" +
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	got, err := ExportedCertificate([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(der) {
		t.Error("not the certificate printed")
	}
	if _, err := ExportedCertificate([]byte("keytool error: java.lang.Exception: Alias <x> does not exist")); err == nil {
		t.Error("no certificate read as one")
	}
	bad := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not DER")})
	if _, err := ExportedCertificate(bad); err == nil {
		t.Error("a block that is no certificate read as one")
	}
}

func TestDistinguishedName(t *testing.T) {
	for in, want := range map[string]string{
		"Apni Dukaan":            "CN=Apni Dukaan",
		"Apni Dukaan · Sidhpura": "CN=Apni Dukaan · Sidhpura",
		`Ram, Shyam & "Sons"`:    `CN=Ram\, Shyam & \"Sons\"`,
		"a+b=c;d<e>f\\g":         `CN=a\+b\=c\;d\<e\>f\\g`,
		"#1 Shop":                `CN=\#1 Shop`,
		"Shop #1":                "CN=Shop #1",
	} {
		if got := DistinguishedName(in); got != want {
			t.Errorf("DistinguishedName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewPassword(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p, err := NewPassword()
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^[A-Za-z0-9]{32}$`).MatchString(p) {
			t.Fatalf("%q", p)
		}
		if seen[p] {
			t.Fatalf("%q twice", p)
		}
		seen[p] = true
	}
}

func TestCommonNameProblem(t *testing.T) {
	for cn, ok := range map[string]bool{
		"Apni Dukaan":           true,
		"अपनी दुकान":            true,
		"":                      false,
		"   ":                   false,
		"two\nlines":            false,
		strings.Repeat("a", 64): true,
		strings.Repeat("a", 65): false,
	} {
		if got := CommonNameProblem(cn) == ""; got != ok {
			t.Errorf("CommonNameProblem(%q) = %q", cn, CommonNameProblem(cn))
		}
	}
}

func TestKeytoolMessage(t *testing.T) {
	out := "Picked up JAVA_TOOL_OPTIONS: -Dx=y\nkeytool error: java.io.IOException: keystore password was incorrect\n"
	if got := keytoolMessage(out); got != "java.io.IOException: keystore password was incorrect" {
		t.Errorf("%q", got)
	}
	if got := keytoolMessage("Picked up _JAVA_OPTIONS: -X\nsomething else\n"); got != "something else" {
		t.Errorf("%q", got)
	}
}

func tool(t *testing.T) Tool {
	t.Helper()
	if _, err := exec.LookPath("keytool"); err != nil {
		t.Skip("keytool is not installed")
	}
	return Tool{TempDir: t.TempDir()}
}

func TestGenerateMakesAnUploadKey(t *testing.T) {
	kt := tool(t)
	ctx := context.Background()
	ks, err := kt.Generate(ctx, "Apni Dukaan · Sidhpura, Gujarat")
	if err != nil {
		t.Fatal(err)
	}
	if ks.Alias != Alias || len(ks.Password) != PasswordLength || len(ks.P12) == 0 {
		t.Fatalf("%+v", ks)
	}

	// The fingerprint keytool's own certificate has, read again from the keystore.
	sha, err := kt.Fingerprint(ctx, ks.P12, ks.Password, ks.Alias)
	if err != nil {
		t.Fatal(err)
	}
	if sha != ks.SHA256 {
		t.Errorf("fingerprint %s, then %s", ks.SHA256, sha)
	}

	// RSA 2048, 25 years, the common name as written.
	dir := t.TempDir()
	out, err := kt.run(ctx, ks.Password, "-exportcert", "-rfc", "-alias", Alias,
		"-keystore", writeTemp(t, dir, ks.P12), "-storetype", "PKCS12", "-storepass:env", passwordEnv)
	if err != nil {
		t.Fatal(err)
	}
	der, err := ExportedCertificate(out)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Subject.CommonName != "Apni Dukaan · Sidhpura, Gujarat" {
		t.Errorf("common name %q", cert.Subject.CommonName)
	}
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok || pub.N.BitLen() != 2048 {
		t.Errorf("key %T", cert.PublicKey)
	}
	if years := cert.NotAfter.Sub(cert.NotBefore).Hours() / 24; years < ValidityDays-1 || years > ValidityDays+1 {
		t.Errorf("valid %.0f days, want %d", years, ValidityDays)
	}

	for name, call := range map[string]func() error{
		"a wrong password": func() error {
			_, err := kt.Fingerprint(ctx, ks.P12, "the wrong password", ks.Alias)
			return err
		},
		"a wrong alias": func() error {
			_, err := kt.Fingerprint(ctx, ks.P12, ks.Password, "another")
			return err
		},
		"not a keystore": func() error {
			_, err := kt.Fingerprint(ctx, []byte("not a keystore"), ks.Password, ks.Alias)
			return err
		},
	} {
		err := call()
		if !errors.Is(err, ErrOpen) {
			t.Errorf("%s: %v, want ErrOpen", name, err)
		} else if strings.Contains(err.Error(), ks.Password) {
			t.Errorf("%s: the error holds the password", name)
		}
	}
}

func writeTemp(t *testing.T, dir string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, "k.p12")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
