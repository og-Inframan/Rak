// Package mail sends RAK's emails to its customers through an SMTP server
// (Gmail's, with an app password, or any other) with the standard library's
// net/smtp: TLS always, the server's certificate verified, and the password
// sent only once the connection is encrypted.
//
// Port 587 (and any port but 465) is STARTTLS, which the server must offer;
// port 465 is TLS from the first byte. Each message is a multipart/alternative
// of plain text and HTML, with List-Unsubscribe and List-Unsubscribe-Post
// (RFC 8058) where it names an unsubscribe address.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Config is the SMTP server and who the messages are from.
type Config struct {
	Host string
	Port int
	// Username and Password sign in (AUTH PLAIN). The password is never in
	// an error or a log.
	Username string
	Password string
	// From is the sending address; FromName the name shown beside it.
	From     string
	FromName string
	// HelloName is what RAK calls itself in EHLO: its domain.
	HelloName string
	// RootCAs verifies the server's certificate; the system's where nil.
	// Tests trust their own.
	RootCAs *x509.CertPool
	// Timeout is how long a message may take, from dialling to QUIT (30
	// seconds where 0).
	Timeout time.Duration
	// ImplicitTLS is TLS from the first byte, port 465's way: New sets it
	// for port 465. Without it the server must offer STARTTLS.
	ImplicitTLS bool
}

// Message is one email to one person.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// Unsubscribe is an https address that stops these emails with one
	// POST (RFC 8058); "" sends no List-Unsubscribe.
	Unsubscribe string
	// ID is the Message-ID's left part ("moment-42"), unique to the message;
	// a random one where "".
	ID string
}

// Mailer sends messages.
type Mailer struct {
	cfg Config
	now func() time.Time
}

// New is a Mailer for cfg, or why it cannot be one. Its error never quotes
// the password.
func New(cfg Config) (*Mailer, error) {
	cfg.Host = strings.TrimSpace(cfg.Host)
	switch {
	case cfg.Host == "":
		return nil, errors.New("mail: no SMTP host")
	case cfg.Port < 1 || cfg.Port > 65535:
		return nil, fmt.Errorf("mail: the SMTP port %d is not a port", cfg.Port)
	case cfg.Username == "" || cfg.Password == "":
		return nil, errors.New("mail: the SMTP username and password are both needed")
	}
	if cfg.From == "" {
		cfg.From = cfg.Username
	}
	if _, err := address(cfg.From); err != nil {
		return nil, errors.New("mail: the sending address is not an email address")
	}
	if strings.ContainsAny(cfg.FromName, "\r\n") {
		return nil, errors.New("mail: the sender's name is one line")
	}
	if cfg.HelloName == "" {
		cfg.HelloName = "localhost"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Port == 465 {
		cfg.ImplicitTLS = true
	}
	return &Mailer{cfg: cfg, now: time.Now}, nil
}

// From is the sending address.
func (m *Mailer) From() string { return m.cfg.From }

// address is a bare address (no name, no angle brackets), one line, or why
// it is not one.
func address(s string) (string, error) {
	if strings.ContainsAny(s, "\r\n<>\"") || strings.TrimSpace(s) != s {
		return "", errors.New("mail: not a plain address")
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" {
		return "", errors.New("mail: not a plain address")
	}
	return a.Address, nil
}

// ValidAddress says whether s is an address RAK can send to.
func ValidAddress(s string) bool {
	_, err := address(s)
	return err == nil
}

// Send sends msg. Its errors say which step of the conversation failed and
// what the server said, never the password.
func (m *Mailer) Send(ctx context.Context, msg Message) error {
	to, err := address(msg.To)
	if err != nil {
		return errors.New("mail: the recipient is not an email address")
	}
	body, err := m.Build(msg)
	if err != nil {
		return err
	}
	// The connection's deadline is the wall clock's, never the message's
	// date (m.now, which a test may fix).
	deadline := time.Now().Add(m.cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	addr := net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port))
	tlsConfig := &tls.Config{ServerName: m.cfg.Host, RootCAs: m.cfg.RootCAs, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: 15 * time.Second}

	var conn net.Conn
	if m.cfg.ImplicitTLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("mail: the SMTP server could not be reached: %w", err)
	}
	_ = conn.SetDeadline(deadline)
	// The connection's end with the context's: a stopped dispatcher stops
	// a message under way.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("mail: the SMTP server did not greet: %w", err)
	}
	defer c.Close()
	if err := c.Hello(m.cfg.HelloName); err != nil {
		return fmt.Errorf("mail: EHLO: %w", err)
	}
	if !m.cfg.ImplicitTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			// Never sign in in the clear.
			return errors.New("mail: the SMTP server does not offer STARTTLS; RAK sends nothing without TLS")
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("mail: STARTTLS: %w", err)
		}
	}
	if state, ok := c.TLSConnectionState(); !ok || !state.HandshakeComplete {
		return errors.New("mail: the connection is not encrypted; RAK sends nothing without TLS")
	}
	if ok, _ := c.Extension("AUTH"); !ok {
		return errors.New("mail: the SMTP server offers no sign-in (AUTH)")
	}
	if err := c.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)); err != nil {
		return fmt.Errorf("mail: the SMTP server refused RAK's sign-in: %s", redact(err.Error(), m.cfg.Password))
	}
	if err := c.Mail(m.cfg.From); err != nil {
		return fmt.Errorf("mail: MAIL FROM: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("mail: RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		_ = w.Close()
		return fmt.Errorf("mail: the message could not be written: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: the server did not take the message: %w", err)
	}
	// Taken: a QUIT that fails changes nothing.
	_ = c.Quit()
	return nil
}

// redact takes a secret out of words, should a server have echoed it.
func redact(words, secret string) string {
	if secret == "" {
		return words
	}
	return strings.ReplaceAll(words, secret, "[redacted]")
}

// Build is the message as it is sent: its headers and its two parts, with
// CRLF line ends.
func (m *Mailer) Build(msg Message) ([]byte, error) {
	to, err := address(msg.To)
	if err != nil {
		return nil, errors.New("mail: the recipient is not an email address")
	}
	if strings.ContainsAny(msg.Subject, "\r\n") {
		return nil, errors.New("mail: a subject is one line")
	}
	if u := msg.Unsubscribe; u != "" {
		web := strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://localhost")
		if !web || strings.ContainsAny(u, "\r\n<> ") {
			return nil, errors.New("mail: the unsubscribe address is not an https URL")
		}
	}
	id := msg.ID
	if id == "" {
		var b [12]byte
		_, _ = rand.Read(b[:])
		id = hex.EncodeToString(b[:])
	}
	if strings.ContainsAny(id, "\r\n<>@ ") {
		return nil, errors.New("mail: a message ID is one word")
	}
	domain := m.cfg.From[strings.LastIndex(m.cfg.From, "@")+1:]
	boundary := "rak-" + randomHex(12)

	var b bytes.Buffer
	header := func(name, value string) { b.WriteString(name + ": " + value + "\r\n") }
	from := (&mail.Address{Name: m.cfg.FromName, Address: m.cfg.From}).String()
	header("From", from)
	header("To", to)
	header("Subject", mime.QEncoding.Encode("utf-8", msg.Subject))
	header("Date", m.now().UTC().Format(time.RFC1123Z))
	header("Message-ID", "<"+id+"@"+domain+">")
	header("MIME-Version", "1.0")
	if msg.Unsubscribe != "" {
		header("List-Unsubscribe", "<"+msg.Unsubscribe+">")
		header("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
	}
	// Mail RAK sends by itself, about the customer's own build: not to be
	// answered by an auto-responder.
	header("Auto-Submitted", "auto-generated")
	header("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")
	for _, part := range []struct{ kind, body string }{{"text/plain", msg.Text}, {"text/html", msg.HTML}} {
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString("Content-Type: " + part.kind + "; charset=utf-8\r\n")
		b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		qp := quotedprintable.NewWriter(&b)
		if _, err := qp.Write([]byte(crlf(part.body))); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
		b.WriteString("\r\n")
	}
	b.WriteString("--" + boundary + "--\r\n")
	return b.Bytes(), nil
}

// crlf is text with every line ending in CRLF.
func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
