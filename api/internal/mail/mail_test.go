package mail

import (
	"bytes"
	"context"
	"crypto/x509"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/mail/mailtest"
)

func testMailer(t *testing.T, f *mailtest.Server, pool *x509.CertPool, password string) *Mailer {
	t.Helper()
	m, err := New(Config{Host: "127.0.0.1", Port: f.Port, Username: "rak@example.com", Password: password,
		From: "hello@rak.example", FromName: "RAK", HelloName: "rak.example", RootCAs: pool, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC) }
	return m
}

var testMessage = Message{
	To:          "rosie@example.com",
	Subject:     "Rosie's Bakery is live 🎉",
	Text:        "Your app is live.\nOpen it: https://rak.example/projects/p1\n",
	HTML:        `<p>Your app is live. <a href="https://rak.example/projects/p1">Open it</a></p>`,
	Unsubscribe: "https://rak.example/api/email/unsubscribe?t=abc.def",
	ID:          "moment-42",
}

func TestSendOverSTARTTLS(t *testing.T) {
	f, pool := mailtest.New(t, false, true)
	m := testMailer(t, f, pool, "app-password-1234")
	if err := m.Send(context.Background(), testMessage); err != nil {
		t.Fatal(err)
	}
	s := f.Last()
	if s.AuthBeforeTLS || !s.TLS {
		t.Fatal("signed in before TLS")
	}
	if s.User != "rak@example.com" || s.Pass != "app-password-1234" {
		t.Fatalf("signed in as %q", s.User)
	}
	if s.From != "MAIL FROM:<hello@rak.example>" || !strings.HasPrefix(s.To, "RCPT TO:<rosie@example.com>") {
		t.Fatalf("envelope %q %q", s.From, s.To)
	}
	checkMessage(t, s.Data)
}

func TestSendOverImplicitTLS(t *testing.T) {
	f, pool := mailtest.New(t, true, false)
	m := testMailer(t, f, pool, "app-password-1234")
	// Port 465's way, on the listener's port.
	m.cfg.ImplicitTLS = true
	if err := m.Send(context.Background(), testMessage); err != nil {
		t.Fatal(err)
	}
	s := f.Last()
	if !s.TLS || s.AuthBeforeTLS || s.Pass != "app-password-1234" {
		t.Fatalf("session %+v", s)
	}
	checkMessage(t, s.Data)
	if m465, _ := New(Config{Host: "smtp.gmail.com", Port: 465, Username: "a@b.co", Password: "x"}); !m465.cfg.ImplicitTLS {
		t.Fatal("port 465 is not TLS from the first byte")
	}
}

func TestNeverSignsInWithoutTLS(t *testing.T) {
	f, pool := mailtest.New(t, false, false)
	m := testMailer(t, f, pool, "app-password-1234")
	err := m.Send(context.Background(), testMessage)
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("sent without TLS: %v", err)
	}
	if s := f.Last(); s == nil || s.AuthBeforeTLS || s.Pass != "" {
		t.Fatal("the password went in the clear")
	}
}

func TestACertificateNotTrustedIsRefused(t *testing.T) {
	f, _ := mailtest.New(t, false, true)
	m := testMailer(t, f, x509.NewCertPool(), "app-password-1234")
	if err := m.Send(context.Background(), testMessage); err == nil {
		t.Fatal("sent to a server whose certificate is not trusted")
	}
	if s := f.Last(); s != nil && s.Pass != "" {
		t.Fatal("the password went to an untrusted server")
	}
}

func TestARefusedPasswordIsNeverInTheError(t *testing.T) {
	f, pool := mailtest.New(t, false, true)
	m := testMailer(t, f, pool, "wrong-secret-9876")
	err := m.Send(context.Background(), testMessage)
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), "wrong-secret-9876") {
		t.Fatal("the error has the password")
	}
}

func TestNewNeedsAUsernameAndPassword(t *testing.T) {
	for _, c := range []Config{
		{Host: "smtp.gmail.com", Port: 587, Username: "a@b.co"},
		{Host: "smtp.gmail.com", Port: 587, Password: "x"},
		{Host: "", Port: 587, Username: "a@b.co", Password: "x"},
		{Host: "smtp.gmail.com", Port: 0, Username: "a@b.co", Password: "x"},
		{Host: "smtp.gmail.com", Port: 587, Username: "a@b.co", Password: "secret-1", From: "not an address"},
	} {
		_, err := New(c)
		if err == nil {
			t.Errorf("%+v made a mailer", c)
		} else if c.Password != "" && strings.Contains(err.Error(), c.Password) {
			t.Errorf("the error has the password: %v", err)
		}
	}
	m, err := New(Config{Host: "smtp.gmail.com", Port: 587, Username: "rak@gmail.com", Password: "x"})
	if err != nil || m.From() != "rak@gmail.com" {
		t.Fatalf("the username is the sending address: %v", err)
	}
}

func TestHeadersCannotBeInjected(t *testing.T) {
	m, _ := New(Config{Host: "h", Port: 587, Username: "rak@example.com", Password: "x"})
	for _, msg := range []Message{
		{To: "rosie@example.com\r\nBcc: all@example.com", Subject: "s"},
		{To: "Rosie <rosie@example.com>", Subject: "s"},
		{To: "rosie@example.com", Subject: "s\r\nBcc: all@example.com"},
		{To: "rosie@example.com", Subject: "s", Unsubscribe: "https://x>\r\nBcc: a"},
		{To: "rosie@example.com", Subject: "s", Unsubscribe: "javascript:alert(1)"},
	} {
		if _, err := m.Build(msg); err == nil {
			t.Errorf("built %+v", msg)
		}
	}
}

// checkMessage reads a message as a mail client does: its headers, and its
// text and HTML parts.
func checkMessage(t *testing.T, data []byte) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	h := msg.Header
	dec := new(mime.WordDecoder)
	subject, _ := dec.DecodeHeader(h.Get("Subject"))
	from, _ := mail.ParseAddress(h.Get("From"))
	for name, ok := range map[string]bool{
		"Subject":               subject == "Rosie's Bakery is live 🎉",
		"From":                  from != nil && from.Name == "RAK" && from.Address == "hello@rak.example",
		"To":                    h.Get("To") == "rosie@example.com",
		"Message-ID":            h.Get("Message-ID") == "<moment-42@rak.example>",
		"List-Unsubscribe":      h.Get("List-Unsubscribe") == "<https://rak.example/api/email/unsubscribe?t=abc.def>",
		"List-Unsubscribe-Post": h.Get("List-Unsubscribe-Post") == "List-Unsubscribe=One-Click",
		"MIME-Version":          h.Get("MIME-Version") == "1.0",
		"Date":                  h.Get("Date") == "Thu, 26 Nov 2026 10:00:00 +0000",
		"Auto-Submitted":        h.Get("Auto-Submitted") == "auto-generated",
	} {
		if !ok {
			t.Errorf("%s: %q", name, h.Get(name))
		}
	}
	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("Content-Type %q", h.Get("Content-Type"))
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var kinds []string
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		// multipart.Reader decodes quoted-printable itself.
		body, _ := io.ReadAll(p)
		kind, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		kinds = append(kinds, kind)
		switch kind {
		case "text/plain":
			if string(body) != "Your app is live.\r\nOpen it: https://rak.example/projects/p1\r\n" {
				t.Errorf("the text %q", body)
			}
		case "text/html":
			if !strings.Contains(string(body), `<a href="https://rak.example/projects/p1">Open it</a>`) {
				t.Errorf("the HTML %q", body)
			}
		}
	}
	if strings.Join(kinds, ",") != "text/plain,text/html" {
		t.Fatalf("the parts %v", kinds)
	}
}
