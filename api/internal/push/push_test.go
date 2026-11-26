package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeBase64(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b
}

// RFC 8291, section 5 and appendix A: the example message, encrypted with
// the example's salt and sender key, is the example's body byte for byte.
func TestEncryptIsRFC8291sExample(t *testing.T) {
	plaintext := []byte("When I grow up, I want to be a watermelon")
	if got := base64.RawURLEncoding.EncodeToString(plaintext); got != "V2hlbiBJIGdyb3cgdXAsIEkgd2FudCB0byBiZSBhIHdhdGVybWVsb24" {
		t.Fatalf("the plaintext %s", got)
	}
	auth := b64(t, "BTBZMqHH6r4Tts7J_aSIgg")
	uaPublic := b64(t, `BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcx
		aOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4`)
	uaPrivate := b64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94")
	asPrivate := b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	asPublic := b64(t, `BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIg
		Dll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8`)
	salt := b64(t, "DGv6ra1nlYgDCS1FRnbzlw")

	as, err := ecdh.P256().NewPrivateKey(asPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(as.PublicKey().Bytes(), asPublic) {
		t.Fatal("the sender's public key is not the example's")
	}
	ua, err := ecdh.P256().NewPrivateKey(uaPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ua.PublicKey().Bytes(), uaPublic) {
		t.Fatal("the receiver's public key is not the example's")
	}

	// The intermediate values of appendix A.
	shared, err := as.ECDH(ua.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if want := b64(t, "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs"); !bytes.Equal(shared, want) {
		t.Fatalf("ecdh_secret %x", shared)
	}
	cek, nonce, err := deriveKeys(shared, auth, uaPublic, asPublic, salt)
	if err != nil {
		t.Fatal(err)
	}
	if want := b64(t, "oIhVW04MRdy2XN9CiKLxTg"); !bytes.Equal(cek, want) {
		t.Fatalf("CEK %x", cek)
	}
	if want := b64(t, "4h_95klXJ5E_qnoN"); !bytes.Equal(nonce, want) {
		t.Fatalf("NONCE %x", nonce)
	}

	body, err := encrypt(uaPublic, auth, plaintext, salt, as)
	if err != nil {
		t.Fatal(err)
	}
	want := b64(t, `DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml
		mlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPT
		pK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN`)
	// The example's Content-Length says 145, but its body is 144 bytes: the
	// 86-octet header, the 41 bytes of the plaintext with its delimiter, and
	// the 16-byte tag (appendix A's ciphertext is 58 bytes).
	if len(want) != 144 {
		t.Fatalf("the example's body is %d bytes", len(want))
	}
	if !bytes.Equal(body, want) {
		t.Fatalf("the body\n got %s\nwant %s", base64.RawURLEncoding.EncodeToString(body), base64.RawURLEncoding.EncodeToString(want))
	}
	if !bytes.Equal(body[:86], b64(t, `DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z 9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml
		mlMoZIIgDll6e3vCYLocInmYWAmS6Tlz AC8wEqKK6PBru3jl7A8`)) {
		t.Fatal("the 86-octet header is not the example's")
	}

	// The browser opens it.
	got, err := Decrypt(ua, auth, body)
	if err != nil || string(got) != string(plaintext) {
		t.Fatalf("decrypted %q, %v", got, err)
	}
}

func TestEncryptIsFreshEachTimeAndOpens(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(nil)
	auth := []byte("0123456789abcdef")
	msg := []byte(`{"title":"Step 2 of 4 is live 🛒"}`)
	a, err := Encrypt(ua.PublicKey().Bytes(), auth, msg)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Encrypt(ua.PublicKey().Bytes(), auth, msg)
	if bytes.Equal(a, b) || bytes.Equal(a[:16], b[:16]) {
		t.Fatal("two messages share a salt or a body")
	}
	for _, body := range [][]byte{a, b} {
		if got, err := Decrypt(ua, auth, body); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("decrypted %q, %v", got, err)
		}
	}
	// Another browser's secret does not open it.
	if _, err := Decrypt(ua, []byte("fedcba9876543210"), a); err == nil {
		t.Fatal("opened with another auth secret")
	}
	if _, err := Encrypt(ua.PublicKey().Bytes(), auth, make([]byte, MaxPayload+1)); err != ErrPayloadTooLarge {
		t.Fatalf("a payload too large: %v", err)
	}
	if body, err := Encrypt(ua.PublicKey().Bytes(), auth, make([]byte, MaxPayload)); err != nil || len(body) != 4096 {
		t.Fatalf("the largest payload is %d bytes, %v", len(body), err)
	}
}

func TestKeysRoundTrip(t *testing.T) {
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(k.PublicKeyBytes()) != 65 || k.PublicKeyBytes()[0] != 4 {
		t.Fatal("the public key is not an uncompressed point")
	}
	again, err := ParsePrivateKey(k.PrivateKey())
	if err != nil || again.PublicKey() != k.PublicKey() {
		t.Fatalf("read back: %v", err)
	}
	// Padded standard base64 reads the same.
	raw, _ := decodeBase64(k.PrivateKey())
	if padded, err := ParsePrivateKey(base64.StdEncoding.EncodeToString(raw)); err != nil || padded.PublicKey() != k.PublicKey() {
		t.Fatalf("standard base64: %v", err)
	}
	for _, bad := range []string{"", "not base64!", base64.RawURLEncoding.EncodeToString(make([]byte, 31))} {
		_, err := ParsePrivateKey(bad)
		if err == nil {
			t.Fatalf("%q was read", bad)
		}
		if bad != "" && strings.Contains(err.Error(), bad) {
			t.Fatalf("the error quotes the key: %v", err)
		}
	}
}

func TestTokenIsAVAPIDJWT(t *testing.T) {
	k, _ := GenerateKeys()
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	h, err := k.Authorization("https://fcm.googleapis.com/fcm/send/abc:def", "mailto:hello@rak.example", now)
	if err != nil {
		t.Fatal(err)
	}
	t1, k1, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !strings.HasPrefix(h, "vapid t=") || !ok || k1 != k.PublicKey() {
		t.Fatalf("the header %q", h)
	}
	head, _ := base64.RawURLEncoding.DecodeString(strings.Split(t1, ".")[0])
	if string(head) != `{"typ":"JWT","alg":"ES256"}` {
		t.Fatalf("the JWT's header %s", head)
	}
	c, err := VerifyToken(t1, k.PublicKeyBytes())
	if err != nil {
		t.Fatal(err)
	}
	if c.Aud != "https://fcm.googleapis.com" || c.Sub != "mailto:hello@rak.example" || c.Exp != now.Add(12*time.Hour).Unix() {
		t.Fatalf("the claims %+v", c)
	}
	if c.Exp-now.Unix() > 24*3600 {
		t.Fatal("exp is more than 24 hours on")
	}
	other, _ := GenerateKeys()
	if _, err := VerifyToken(t1, other.PublicKeyBytes()); err == nil {
		t.Fatal("verified with another key")
	}
}

// RFC 8292, section 2.4: the example's token verifies with its key, so the
// verifier above (and the token's form) is the RFC's.
func TestRFC8292sExampleVerifies(t *testing.T) {
	token := strings.Join(strings.Fields(`eyJ0eXAiOiJKV1QiLCJhbGciOiJFUzI1NiJ9.eyJhdWQiOiJodHRwczovL3
        B1c2guZXhhbXBsZS5uZXQiLCJleHAiOjE0NTM1MjM3NjgsInN1YiI6Im1ha
        Wx0bzpwdXNoQGV4YW1wbGUuY29tIn0.i3CYb7t4xfxCDquptFOepC9GAu_H
        LGkMlMuCGSK2rpiUfnK9ojFwDXb1JrErtmysazNjjvW2L9OkSSHzvoD1oA`), "")
	key := b64(t, `BA1Hxzyi1RUM1b5wjxsn7nGxAszw2u61m164i3MrAIxHF6YK5h4SDYic-dR
        uU_RCPCfA5aq9ojSwk5Y2EmClBPs`)
	c, err := VerifyToken(token, key)
	if err != nil {
		t.Fatal(err)
	}
	if c.Aud != "https://push.example.net" || c.Sub != "mailto:push@example.com" || c.Exp != 1453523768 {
		t.Fatalf("the claims %+v", c)
	}
}

func TestSubjects(t *testing.T) {
	for _, ok := range []string{"mailto:hello@rak.example", "https://rak.inframan.live"} {
		if err := CheckSubject(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "hello@rak.example", "http://rak.example", "mailto:nobody", "https://"} {
		if CheckSubject(bad) == nil {
			t.Errorf("%q passed", bad)
		}
	}
}

func TestOnlyKnownPushServices(t *testing.T) {
	s := &Sender{}
	for _, ok := range []string{
		"https://fcm.googleapis.com/fcm/send/x:y",
		"https://updates.push.services.mozilla.com/wpush/v2/abc",
		"https://web.push.apple.com/QGuQyavXut",
		"https://wns2-par02p.notify.windows.com/w/?token=abc",
	} {
		if err := s.CheckEndpoint(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "http://fcm.googleapis.com/fcm/send/x", "https://fcm.googleapis.com:8443/x",
		"https://evil.example/fcm.googleapis.com", "https://fcm.googleapis.com.evil.example/x",
		"https://notify.windows.com/x", "https://user@fcm.googleapis.com/x",
		"http://api.rak.svc.cluster.local/api/admin", "https://" + strings.Repeat("a", 2048) + ".push.apple.com/",
	} {
		if err := s.CheckEndpoint(bad); err == nil {
			t.Errorf("%q passed", bad)
		} else if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("the error quotes the endpoint: %v", err)
		}
	}
}

func TestTopicIs32URLSafeCharacters(t *testing.T) {
	a, b := Topic("project-1"), Topic("project-2")
	if len(a) != 32 || a == b || a != Topic("project-1") {
		t.Fatalf("topics %q %q", a, b)
	}
	if strings.ContainsAny(a, "+/=") {
		t.Fatalf("not base64url: %q", a)
	}
}

// pushService is a push service in a test: it keeps what each request
// carried, and answers status.
type pushService struct {
	status int
	got    []*http.Request
	bodies [][]byte
}

func (p *pushService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.got = append(p.got, r)
	p.bodies = append(p.bodies, body)
	w.WriteHeader(p.status)
}

func TestSendPostsAnEncryptedMessage(t *testing.T) {
	ps := &pushService{status: http.StatusCreated}
	srv := httptest.NewTLSServer(ps)
	defer srv.Close()
	keys, _ := GenerateKeys()
	ua, _ := ecdh.P256().GenerateKey(nil)
	auth := []byte("abcdefghijklmnop")
	sub := Subscription{
		Endpoint: srv.URL + "/push/abc",
		P256DH:   base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(auth),
	}
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	s := &Sender{Keys: keys, Subject: "https://rak.example", Client: srv.Client(), Now: func() time.Time { return now },
		AllowEndpoint: func(u *url.URL) bool { return "https://"+u.Host == srv.URL }}

	res, err := s.Send(context.Background(), sub, Message{Payload: []byte(`{"title":"hi"}`), Topic: Topic("p1"), Urgency: "high"})
	if err != nil || !res.Accepted || res.Gone {
		t.Fatalf("%+v %v", res, err)
	}
	r := ps.got[0]
	if r.Method != "POST" || r.URL.Path != "/push/abc" {
		t.Fatalf("%s %s", r.Method, r.URL)
	}
	for h, want := range map[string]string{
		"Content-Encoding": "aes128gcm", "Content-Type": "application/octet-stream",
		"TTL": "43200", "Urgency": "high", "Topic": Topic("p1"),
	} {
		if got := r.Header.Get(h); got != want {
			t.Errorf("%s: %q, want %q", h, got, want)
		}
	}
	tok, key, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Authorization"), "vapid t="), ", k=")
	if key != keys.PublicKey() {
		t.Fatal("the header's k is not RAK's key")
	}
	if c, err := VerifyToken(tok, keys.PublicKeyBytes()); err != nil || c.Aud != srv.URL {
		t.Fatalf("the token's audience %+v %v", c, err)
	}
	if got, err := Decrypt(ua, auth, ps.bodies[0]); err != nil || string(got) != `{"title":"hi"}` {
		t.Fatalf("the browser read %q, %v", got, err)
	}

	for _, gone := range []int{http.StatusNotFound, http.StatusGone} {
		ps.status = gone
		res, err := s.Send(context.Background(), sub, Message{Payload: []byte("x")})
		if err != nil || !res.Gone || res.Accepted {
			t.Fatalf("%d: %+v %v", gone, res, err)
		}
	}
	ps.status = http.StatusTooManyRequests
	res, err = s.Send(context.Background(), sub, Message{Payload: []byte("x")})
	if err == nil || res.Gone || res.Accepted || strings.Contains(err.Error(), "/push/abc") {
		t.Fatalf("429: %+v %v", res, err)
	}

	// An endpoint RAK does not send to is never asked.
	s.AllowEndpoint = nil
	before := len(ps.got)
	if _, err := s.Send(context.Background(), sub, Message{Payload: []byte("x")}); err == nil || len(ps.got) != before {
		t.Fatal("posted to an endpoint that is no push service")
	}
}
