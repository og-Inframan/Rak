// Package mailtest is an SMTP server for tests: STARTTLS with a certificate
// of its own (or TLS from the first byte), AUTH PLAIN, and what it was sent.
package mailtest

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// Password is the one password the server takes.
const Password = "app-password-1234"

// testCert is a certificate for 127.0.0.1, and a pool that trusts it.
func testCert(t testing.TB) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "fake smtp"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// Server is an SMTP server in a test: STARTTLS (or TLS from the start),
// AUTH PLAIN taking the password "app-password-1234" alone, and what each
// session was sent.
type Server struct {
	// Addr and Port are where it listens.
	Addr     string
	Port     int
	implicit bool
	// starttls says the server offers STARTTLS.
	starttls bool
	cert     tls.Certificate

	mu       sync.Mutex
	sessions []*Session
}

// Session is what one connection did and was sent.
type Session struct {
	AuthBeforeTLS bool
	TLS           bool
	User, Pass    string
	From, To      string
	Data          []byte
}

// New is a server listening on 127.0.0.1: TLS from the first byte where
// implicit, offering STARTTLS where starttls. Pool trusts its certificate.
func New(t testing.TB, implicit, starttls bool) (*Server, *x509.CertPool) {
	t.Helper()
	cert, pool := testCert(t)
	f := &Server{implicit: implicit, starttls: starttls, cert: cert}
	var ln net.Listener
	var err error
	if implicit {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f.Addr = ln.Addr().String()
	f.Port = ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f, pool
}

func (f *Server) serve(conn net.Conn) {
	defer conn.Close()
	s := &Session{TLS: f.implicit}
	f.mu.Lock()
	f.sessions = append(f.sessions, s)
	f.mu.Unlock()
	rd := bufio.NewReader(conn)
	say := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
	say("220 fake.smtp ESMTP")
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch {
		case verb == "EHLO":
			if !s.TLS && f.starttls {
				say("250-fake.smtp")
				say("250 STARTTLS")
			} else if s.TLS {
				say("250-fake.smtp")
				say("250 AUTH PLAIN LOGIN")
			} else {
				// No STARTTLS, but sign-in offered in the clear.
				say("250-fake.smtp")
				say("250 AUTH PLAIN")
			}
		case verb == "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{f.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			conn, rd, s.TLS = tc, bufio.NewReader(tc), true
			say = func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
		case verb == "AUTH":
			if !s.TLS {
				s.AuthBeforeTLS = true
			}
			parts := strings.Fields(line)
			if len(parts) == 3 {
				raw, _ := base64.StdEncoding.DecodeString(parts[2])
				fields := strings.Split(string(raw), "\x00")
				if len(fields) == 3 {
					s.User, s.Pass = fields[1], fields[2]
				}
			}
			if s.Pass == Password {
				say("235 2.7.0 Accepted")
			} else {
				say("535 5.7.8 Username and Password not accepted")
			}
		case verb == "MAIL":
			s.From = line
			say("250 ok")
		case verb == "RCPT":
			s.To = line
			say("250 ok")
		case verb == "DATA":
			say("354 go on")
			var data bytes.Buffer
			for {
				l, err := rd.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(l)
			}
			s.Data = data.Bytes()
			say("250 2.0.0 queued")
		case verb == "QUIT":
			say("221 bye")
			return
		default:
			say("502 not here")
		}
	}
}

// Last is the newest session, or nil.
func (f *Server) Last() *Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sessions) == 0 {
		return nil
	}
	return f.sessions[len(f.sessions)-1]
}

// Sessions is every session so far.
func (f *Server) Sessions() []*Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*Session(nil), f.sessions...)
}
