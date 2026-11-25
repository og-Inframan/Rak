package kit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// The one-time codes' tests: the routes against a fake Fast2SMS that checks
// the exact request the kit's client sends, the memory stores, an in-memory
// app directory and a clock the test moves.

var testKeySecret = []byte("the kit's key secret, for tests")

const testFast2SMSKey = "f2s-test-key-0123456789abcdef"

// testApps is an AppDirectory of the apps a test names.
type testApps map[string]App

func (a testApps) App(_ context.Context, slug string) (App, error) {
	app, ok := a[slug]
	if !ok {
		return App{}, ErrUnknownApp
	}
	return app, nil
}

// testClock is a clock a test moves.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// lockedBuffer is a log the server writes to and the test reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakeFast2SMS is Fast2SMS's OTP route as its documentation describes it.
// It fails the test on any request but the one the kit should send, and
// answers success unless the test says otherwise.
type fakeFast2SMS struct {
	t   *testing.T
	srv *httptest.Server

	mu     sync.Mutex
	got    []fast2smsRequest
	answer func(w http.ResponseWriter, r *http.Request)
}

var otpBody = regexp.MustCompile(`^\{"route":"otp","variables_values":"[0-9]{6}","numbers":"[6-9][0-9]{9}"\}$`)

func newFakeFast2SMS(t *testing.T) *fakeFast2SMS {
	t.Helper()
	f := &fakeFast2SMS{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case r.Method != http.MethodPost:
			t.Errorf("Fast2SMS was asked %s, want POST", r.Method)
		case r.URL.Path != "/dev/bulkV2":
			t.Errorf("Fast2SMS was asked for %s, want /dev/bulkV2", r.URL.Path)
		case r.URL.RawQuery != "":
			t.Errorf("Fast2SMS's URL carries %q, want nothing: the key goes in a header, the code in the body", r.URL.RawQuery)
		case r.Header.Get("Authorization") != testFast2SMSKey:
			t.Errorf("Fast2SMS was given the key %q, want the account's", r.Header.Get("Authorization"))
		case r.Header.Get("Content-Type") != "application/json":
			t.Errorf("Fast2SMS was sent %q, want application/json", r.Header.Get("Content-Type"))
		case !otpBody.Match(raw):
			t.Errorf("Fast2SMS was sent %s, want {route: otp, variables_values: the code, numbers: the 10 digits}", raw)
		}
		var req fast2smsRequest
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			t.Errorf("Fast2SMS's body: %v", err)
		}
		f.mu.Lock()
		f.got = append(f.got, req)
		answer := f.answer
		f.mu.Unlock()
		if answer != nil {
			answer(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"return":true,"request_id":"lwdtp7cjyqxvfe9","message":["SMS sent successfully."]}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// sender is the kit's own client, pointed at the fake.
func (f *fakeFast2SMS) sender(timeout time.Duration) *Fast2SMS {
	s := NewFast2SMS(testFast2SMSKey).(*Fast2SMS)
	s.BaseURL = f.srv.URL
	if timeout > 0 {
		s.Client.Timeout = timeout
	}
	return s
}

func (f *fakeFast2SMS) setAnswer(a func(w http.ResponseWriter, r *http.Request)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = a
}

func (f *fakeFast2SMS) sent() []fast2smsRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fast2smsRequest(nil), f.got...)
}

// last is the code Fast2SMS was last asked to text, and to which number.
func (f *fakeFast2SMS) last() (numbers, code string) {
	f.t.Helper()
	got := f.sent()
	if len(got) == 0 {
		f.t.Fatal("Fast2SMS was sent nothing")
	}
	return got[len(got)-1].Numbers, got[len(got)-1].Values
}

type otpHarness struct {
	t       *testing.T
	server  *Server
	h       http.Handler
	clock   *testClock
	fast    *fakeFast2SMS
	store   *MemoryOTPStore
	quota   *MemoryQuota
	billing *fakeBilling
	numbers *MemoryTestNumbers
	logs    *lockedBuffer
}

type otpOptions struct {
	quotas  Quotas
	quota   Quota
	store   OTPStore
	timeout time.Duration
	// plans are the apps' plans by slug; an app it does not name is on Go
	// Live, which texts codes. Each app's owner is "owner-<slug>", with the
	// credits fakeBilling gives one it is not told of.
	plans map[string]plans.ID
	rates plans.Rates
	// billing is the kit's billing: a fakeBilling where nil, and none at
	// all where noBilling.
	billing   Billing
	noBilling bool
	// numbers is the apps' test numbers: a MemoryTestNumbers where nil.
	numbers TestNumbers
}

// testApp is an app of the harness's: its origin, its owner and its plan.
func testApp(slug string, plan plans.ID) App {
	return App{Slug: slug, Origins: []string{"https://" + slug + ".example"},
		ProjectID: "project-" + slug, Owner: "owner-" + slug, Plan: plans.Of(plan)}
}

func newOTPHarness(t *testing.T, opt otpOptions) *otpHarness {
	t.Helper()
	h := &otpHarness{
		t:       t,
		clock:   &testClock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)},
		fast:    newFakeFast2SMS(t),
		store:   &MemoryOTPStore{},
		quota:   &MemoryQuota{},
		billing: newFakeBilling(),
		numbers: &MemoryTestNumbers{},
		logs:    &lockedBuffer{},
	}
	var billing Billing = h.billing
	switch {
	case opt.noBilling:
		billing = nil
	case opt.billing != nil:
		billing = opt.billing
	}
	var numbers TestNumbers = h.numbers
	if opt.numbers != nil {
		numbers = opt.numbers
	}
	planOf := func(slug string) plans.ID {
		if p, ok := opt.plans[slug]; ok {
			return p
		}
		return plans.GoLive
	}
	var store OTPStore = h.store
	if opt.store != nil {
		store = opt.store
	}
	var quota Quota = h.quota
	if opt.quota != nil {
		quota = opt.quota
	}
	h.server = New(Config{
		PublicURL:   "https://kit.example",
		KeySecret:   testKeySecret,
		Fast2SMSKey: testFast2SMSKey,
		Quotas:      opt.quotas,
		Rates:       opt.rates,
		Now:         h.clock.Now,
	}, Deps{
		Apps: testApps{
			"bakery": testApp("bakery", planOf("bakery")),
			"salon":  testApp("salon", planOf("salon")),
		},
		Quota:       quota,
		OTP:         store,
		SMS:         h.fast.sender(opt.timeout),
		Billing:     billing,
		TestNumbers: numbers,
		Log:         slog.New(slog.NewTextHandler(h.logs, nil)),
	})
	h.h = h.server.Handler()
	return h
}

// call posts body to path with the app's key, from address (the last
// X-Forwarded-For entry; "" for none), and is the status and the answer.
func (h *otpHarness) call(path, slug, address string, body any) (int, map[string]any, http.Header) {
	h.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	if slug != "" {
		r.Header.Set("Authorization", "Bearer "+AppKey(testKeySecret, slug))
	}
	if address != "" {
		r.Header.Set("X-Forwarded-For", "198.51.100.200, "+address)
	}
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		h.t.Fatalf("%s answered %d with %q, not JSON", path, w.Code, w.Body.String())
	}
	return w.Code, out, w.Header()
}

func (h *otpHarness) send(slug, address, phone string) (int, map[string]any) {
	h.t.Helper()
	status, out, _ := h.call("/v1/otp/send", slug, address, map[string]string{"phone": phone})
	return status, out
}

func (h *otpHarness) verify(slug, phone, code string) (int, map[string]any) {
	h.t.Helper()
	status, out, _ := h.call("/v1/otp/verify", slug, "203.0.113.1", map[string]string{"phone": phone, "code": code})
	return status, out
}

// mustSend sends a code and is it, failing the test unless it went.
func (h *otpHarness) mustSend(slug, address, phone string) string {
	h.t.Helper()
	status, out := h.send(slug, address, phone)
	if status != http.StatusOK || out["sent"] != true {
		h.t.Fatalf("send to %s: %d %v", phone, status, out)
	}
	_, code := h.fast.last()
	return code
}

func wrongCode(code string) string {
	if code == "000000" {
		return "111111"
	}
	return "000000"
}

func wantJSON(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if !bytes.Equal(g, w) {
		t.Errorf("answered %s, want %s", g, w)
	}
}

func TestACodeIsSentThenVerified(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	status, out := h.send("bakery", "203.0.113.1", "+91 98765 43210")
	if status != http.StatusOK {
		t.Fatalf("send: %d %v", status, out)
	}
	wantJSON(t, out, map[string]any{"sent": true, "expires_in": 300, "resend_after": 30})

	numbers, code := h.fast.last()
	if numbers != "9876543210" {
		t.Errorf("Fast2SMS was asked to text %q, want the 10 digits 9876543210", numbers)
	}
	if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
		t.Errorf("the code is %q, want 6 digits", code)
	}

	kept := h.store.Hash("bakery", "+919876543210")
	if len(kept) != 32 || bytes.Contains(kept, []byte(code)) {
		t.Errorf("the store keeps %x, want the code's 32-byte HMAC and never the code", kept)
	}
	if want := codeHash(testKeySecret, "bakery", "+919876543210", code); !bytes.Equal(kept, want) {
		t.Errorf("the store keeps %x, want HMAC(the key secret, the app, the phone, the code) %x", kept, want)
	}
	if used := h.quota.Used("bakery", KindOTP, h.clock.Now()); used != 1 {
		t.Errorf("the quota counts %d codes, want 1", used)
	}

	h.clock.Advance(time.Minute)
	status, out = h.verify("bakery", "098765 43210", code)
	if status != http.StatusOK {
		t.Fatalf("verify: %d %v", status, out)
	}
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})

	// The code is used up.
	_, out = h.verify("bakery", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})
	if h.store.Hash("bakery", "+919876543210") != nil {
		t.Error("a used code is still kept")
	}
}

func TestPhonesAreReadInEveryIndianForm(t *testing.T) {
	good := map[string]string{
		"+91 98765 43210":  "9876543210",
		"+919876543210":    "9876543210",
		"+91\t98765 43210": "9876543210",
		"098765 43210":     "9876543210",
		"09876543210":      "9876543210",
		"91 98765 43210":   "9876543210",
		"919876543210":     "9876543210",
		"9876543210":       "9876543210",
		" 6000000000 ":     "6000000000",
		"7123456789":       "7123456789",
		"8123456789":       "8123456789",
		"9198765432":       "9198765432", // ten digits that happen to start 91
	}
	for in, want := range good {
		got, ok := normalizePhone(in)
		if !ok || got != want {
			t.Errorf("normalizePhone(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	bad := []string{
		"", "   ", "12345", "5876543210", "0876543210", "1876543210",
		"+1 9876543210", "+44 7911 123456", "+9198765432101", "+91098765432",
		"+91 098765 43210", "0091 98765 43210", "00919876543210", "91 9876 54321 0 1",
		"98765-43210", "(987) 654-3210", "98765.43210", "987654321x", "९८७६५४३२१०",
		"+91", "0", "91", "+91 9876543210 ext 2",
	}
	for _, in := range bad {
		if got, ok := normalizePhone(in); ok {
			t.Errorf("normalizePhone(%q) = %q; want it refused", in, got)
		}
	}

	h := newOTPHarness(t, otpOptions{})
	// Each form, a number of its own so no limit refuses it.
	forms := []struct{ in, sent string }{
		{"+91 98765 43210", "9876543210"},
		{"098765 43211", "9876543211"},
		{"919876543212", "9876543212"},
		{"91 98765 43213", "9876543213"},
		{"9876543214", "9876543214"},
	}
	for _, f := range forms {
		h.mustSend("bakery", "", f.in)
		if numbers, _ := h.fast.last(); numbers != f.sent {
			t.Errorf("%q was texted as %q, want %q", f.in, numbers, f.sent)
		}
	}
	for _, in := range []string{"5876543210", "+1 9876543210", "98765-43210", "12345"} {
		status, out := h.send("bakery", "", in)
		if status != http.StatusBadRequest || out["code"] != "bad_phone" {
			t.Errorf("send to %q: %d %v, want 400 bad_phone", in, status, out)
		}
		status, out = h.verify("bakery", in, "123456")
		if status != http.StatusBadRequest || out["code"] != "bad_phone" {
			t.Errorf("verify of %q: %d %v, want 400 bad_phone", in, status, out)
		}
	}
	if n := len(h.fast.sent()); n != len(forms) {
		t.Errorf("Fast2SMS was sent %d texts, want %d: a bad number is texted nothing", n, len(forms))
	}
	if used := h.quota.Used("bakery", KindOTP, h.clock.Now()); used != int64(len(forms)) {
		t.Errorf("the quota counts %d, want %d: a bad number counts nothing", used, len(forms))
	}
}

func TestAWrongCodeSpendsATryAndFiveSpendTheCode(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	code := h.mustSend("bakery", "", "9876543210")
	wrong := wrongCode(code)
	for left := 4; left >= 0; left-- {
		status, out := h.verify("bakery", "9876543210", wrong)
		if status != http.StatusOK {
			t.Fatalf("verify: %d %v", status, out)
		}
		wantJSON(t, out, map[string]any{"verified": false, "attempts_left": left})
	}
	// Out of tries: even the right code no longer works.
	_, out := h.verify("bakery", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})

	// A code with tries left still works after wrong ones, and spaces in it
	// are taken off.
	h.clock.Advance(time.Minute)
	code = h.mustSend("bakery", "", "9876543210")
	_, out = h.verify("bakery", "9876543210", wrongCode(code))
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})
	_, out = h.verify("bakery", "9876543210", "12345")
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 3})
	_, out = h.verify("bakery", "9876543210", code[:3]+" "+code[3:])
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
}

func TestACodeExpiresAfterFiveMinutes(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	code := h.mustSend("bakery", "", "9876543210")
	h.clock.Advance(otpLifetime - time.Second)
	_, out := h.verify("bakery", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})

	code = h.mustSend("bakery", "", "9876543210")
	h.clock.Advance(otpLifetime)
	_, out = h.verify("bakery", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})

	// No code was ever sent to this one.
	_, out = h.verify("bakery", "9123456789", "123456")
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})
}

func TestANewCodeReplacesTheOneBefore(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	first := h.mustSend("bakery", "", "9876543210")
	h.clock.Advance(otpResendAfter)
	second := h.mustSend("bakery", "", "9876543210")
	if first == second {
		h.clock.Advance(otpResendAfter)
		second = h.mustSend("bakery", "", "9876543210")
	}
	if first != second {
		_, out := h.verify("bakery", "9876543210", first)
		wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})
	}
	_, out := h.verify("bakery", "9876543210", second)
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
}

func TestAnotherAppsKeyDoesNotVerifyThisAppsCode(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	code := h.mustSend("bakery", "", "9876543210")
	if bytes.Equal(codeHash(testKeySecret, "bakery", "+919876543210", code), codeHash(testKeySecret, "salon", "+919876543210", code)) {
		t.Fatal("one code hashes alike for two apps")
	}
	_, out := h.verify("salon", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})
	// The other app's try spent none of this app's.
	_, out = h.verify("bakery", "9876543210", code)
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
}

func TestAKeyIsNeeded(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	for _, path := range []string{"/v1/otp/send", "/v1/otp/verify"} {
		status, out, _ := h.call(path, "", "", map[string]string{"phone": "9876543210", "code": "123456"})
		if status != http.StatusUnauthorized || out["code"] != "bad_key" {
			t.Errorf("%s with no key: %d %v, want 401 bad_key", path, status, out)
		}
		// A key RAK made, for an app it has no project for.
		status, out, _ = h.call(path, "gone", "", map[string]string{"phone": "9876543210", "code": "123456"})
		if status != http.StatusUnauthorized || out["code"] != "bad_key" {
			t.Errorf("%s with an unknown app's key: %d %v, want 401 bad_key", path, status, out)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/otp/send", strings.NewReader(`{"phone":"9876543210"}`))
	r.Header.Set("Authorization", "Bearer "+AppKey([]byte("another secret"), "bakery"))
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("a key made with another secret: %d, want 401", w.Code)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts, want none", n)
	}
}

func TestARequestMustBeTheJSONTheRouteTakes(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	for _, body := range []any{
		map[string]any{"phone": "9876543210", "extra": true},
		map[string]any{"phone": 9876543210},
	} {
		status, out, _ := h.call("/v1/otp/send", "bakery", "", body)
		if status != http.StatusBadRequest || out["code"] != "bad_request" {
			t.Errorf("send %v: %d %v, want 400 bad_request", body, status, out)
		}
	}
	status, out, _ := h.call("/v1/otp/verify", "bakery", "", map[string]any{"phone": "9876543210", "code": 123456})
	if status != http.StatusBadRequest || out["code"] != "bad_request" {
		t.Errorf("verify with a number for the code: %d %v, want 400 bad_request", status, out)
	}
}

func TestOneSendAPhoneEveryThirtySeconds(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	h.mustSend("bakery", "", "9876543210")
	h.clock.Advance(10 * time.Second)
	status, out, header := h.call("/v1/otp/send", "bakery", "", map[string]string{"phone": "+91 98765 43210"})
	if status != http.StatusTooManyRequests || out["code"] != "too_many" || out["retry_after"] != float64(20) {
		t.Fatalf("a second send 10s on: %d %v, want 429 too_many, retry_after 20", status, out)
	}
	if header.Get("Retry-After") != "20" {
		t.Errorf("Retry-After is %q, want 20", header.Get("Retry-After"))
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "just sent") || !strings.Contains(msg, "20 seconds") {
		t.Errorf("the refusal says %q", msg)
	}
	// Another app asking for the same phone is held to the same limit: keys
	// are publishable, so a limit an app would not hold a phone.
	status, out = h.send("salon", "", "9876543210")
	if status != http.StatusTooManyRequests || out["code"] != "too_many" {
		t.Errorf("another app's send 10s on: %d %v, want 429 too_many", status, out)
	}
	if n := len(h.fast.sent()); n != 1 {
		t.Errorf("Fast2SMS was sent %d texts, want 1", n)
	}
	if used := h.quota.Used("bakery", KindOTP, h.clock.Now()) + h.quota.Used("salon", KindOTP, h.clock.Now()); used != 1 {
		t.Errorf("the quotas count %d, want 1: a refused send counts nothing", used)
	}
	h.clock.Advance(20 * time.Second)
	h.mustSend("bakery", "", "9876543210")
}

func TestFiveSendsAPhoneAnHour(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	for i := 0; i < 5; i++ {
		h.mustSend("bakery", "", "9876543210")
		h.clock.Advance(otpResendAfter)
	}
	// The sixth, 150s after the first: it may go once the first is an hour old.
	status, out := h.send("bakery", "", "9876543210")
	if status != http.StatusTooManyRequests || out["code"] != "too_many" || out["retry_after"] != float64(3600-150) {
		t.Fatalf("the sixth send in an hour: %d %v, want 429 too_many, retry_after 3450", status, out)
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "in an hour") || !strings.Contains(msg, "58 minutes") {
		t.Errorf("the refusal says %q", msg)
	}
	h.clock.Advance(3450*time.Second - time.Second)
	if status, _ := h.send("bakery", "", "9876543210"); status != http.StatusTooManyRequests {
		t.Errorf("a second before the hour is up: %d, want 429", status)
	}
	h.clock.Advance(time.Second)
	h.mustSend("bakery", "", "9876543210")
}

func TestTwentySendsAnAddressAnHour(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	phone := func(i int) string { return "98765432" + string(rune('0'+i/10)) + string(rune('0'+i%10)) }
	for i := 0; i < 20; i++ {
		// With no X-Forwarded-For the address is the connection's: httptest's
		// requests all come from 192.0.2.1.
		status, _, _ := h.call("/v1/otp/send", "bakery", "", map[string]string{"phone": phone(i)})
		if status != http.StatusOK {
			t.Fatalf("send %d with no address: %d", i, status)
		}
	}
	// Every app's backend comes from its cluster's one address, so another
	// app's send from it is held to a limit of its own.
	if status, out, _ := h.call("/v1/otp/send", "salon", "", map[string]string{"phone": phone(20)}); status != http.StatusOK {
		t.Fatalf("another app's send from the same address: %d %v, want 200", status, out)
	}
	status, out, _ := h.call("/v1/otp/send", "bakery", "", map[string]string{"phone": phone(21)})
	if status != http.StatusTooManyRequests || out["code"] != "too_many" || out["retry_after"] != float64(3600) {
		t.Fatalf("the app's 21st send from one address: %d %v, want 429 too_many, retry_after 3600", status, out)
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "address") {
		t.Errorf("the refusal says %q", msg)
	}

	// Through the ingress: the first entries of X-Forwarded-For are the
	// caller's to write, and only the last, the ingress's, is the address.
	for i := 0; i < 20; i++ {
		r := httptest.NewRequest(http.MethodPost, "/v1/otp/send", strings.NewReader(`{"phone":"`+phone(30+i)+`"}`))
		r.Header.Set("Authorization", "Bearer "+AppKey(testKeySecret, "bakery"))
		r.Header.Set("X-Forwarded-For", "10.0.0."+string(rune('0'+i%10))+", 203.0.113.7")
		w := httptest.NewRecorder()
		h.h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("send %d from 203.0.113.7: %d %s", i, w.Code, w.Body)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/otp/send", strings.NewReader(`{"phone":"`+phone(60)+`"}`))
	r.Header.Set("Authorization", "Bearer "+AppKey(testKeySecret, "bakery"))
	r.Header.Add("X-Forwarded-For", "203.0.113.99")
	r.Header.Add("X-Forwarded-For", "198.51.100.1, 203.0.113.7")
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("the 21st send from 203.0.113.7, an entry spoofed before it: %d, want 429", w.Code)
	}
	if status, _ := h.send("bakery", "203.0.113.8", phone(61)); status != http.StatusOK {
		t.Errorf("a send from another address: %d, want 200", status)
	}
}

// An app names the visitor it asks for: each visitor is held to twenty sends
// an hour, whatever address the app's backend comes from, and a visitor that
// is no address is refused.
func TestAnAppsVisitorIsHeldToTwentySendsAnHour(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	phone := func(i int) string { return "98765433" + string(rune('0'+i/10)) + string(rune('0'+i%10)) }
	send := func(visitor string, i int) (int, map[string]any) {
		status, out, _ := h.call("/v1/otp/send", "bakery", "", map[string]string{"phone": phone(i), "visitor": visitor})
		return status, out
	}
	for i := 0; i < 20; i++ {
		if status, out := send("203.0.113.5", i); status != http.StatusOK {
			t.Fatalf("send %d for 203.0.113.5: %d %v", i, status, out)
		}
	}
	if status, out := send("203.0.113.5", 20); status != http.StatusTooManyRequests || out["code"] != "too_many" {
		t.Fatalf("the visitor's 21st send: %d %v, want 429 too_many", status, out)
	}
	// The same visitor written another way is the same visitor.
	if status, _ := send("::ffff:203.0.113.5", 21); status != http.StatusTooManyRequests {
		t.Fatalf("the visitor as an IPv4-mapped address: %d, want 429", status)
	}
	if status, _ := send("203.0.113.6", 22); status != http.StatusOK {
		t.Fatalf("another visitor through the same backend: %d, want 200", status)
	}
	if status, out := send("not an address", 23); status != http.StatusBadRequest || out["code"] != "bad_request" {
		t.Fatalf("a visitor that is no address: %d %v, want 400 bad_request", status, out)
	}
}

func TestTheQuotaHoldsAnAppToItsCodesADay(t *testing.T) {
	h := newOTPHarness(t, otpOptions{quotas: Quotas{OTPs: 2}})
	h.clock.Advance(10 * time.Hour) // 20:00 UTC: midnight is four hours on
	h.mustSend("bakery", "", "9876543210")
	h.mustSend("bakery", "", "9876543211")
	status, out, header := h.call("/v1/otp/send", "bakery", "", map[string]string{"phone": "9876543212"})
	if status != http.StatusTooManyRequests || out["code"] != "quota_reached" || out["retry_after"] != float64(4*3600) {
		t.Fatalf("the third code of the day: %d %v, want 429 quota_reached, retry_after 14400", status, out)
	}
	if header.Get("Retry-After") != "14400" {
		t.Errorf("Retry-After is %q", header.Get("Retry-After"))
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "2 one-time codes") || !strings.Contains(msg, "midnight UTC") || !strings.Contains(msg, "4 hours") {
		t.Errorf("the refusal says %q", msg)
	}
	if n := len(h.fast.sent()); n != 2 {
		t.Errorf("Fast2SMS was sent %d texts, want 2", n)
	}
	// Another app has its own quota.
	h.mustSend("salon", "", "9876543213")

	// The refused send counted against no limit: with more quota the same
	// phone may be sent a code at once.
	h.server.cfg.Quotas.OTPs = 3
	h.mustSend("bakery", "", "9876543212")

	// A new UTC day, a new allowance.
	h.server.cfg.Quotas.OTPs = 2
	h.clock.Advance(4 * time.Hour)
	h.mustSend("bakery", "", "9876543214")
}

// brokenQuota cannot be read.
type brokenQuota struct{}

func (brokenQuota) Take(context.Context, string, string, int64, int64, time.Time) (bool, error) {
	return false, errors.New("the database went away")
}

func TestAQuotaThatCannotBeReadSendsNothing(t *testing.T) {
	h := newOTPHarness(t, otpOptions{quota: brokenQuota{}})
	status, out := h.send("bakery", "", "9876543210")
	if status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("send: %d %v, want 503 unavailable", status, out)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts", n)
	}
	// Nor did it count against the phone's limit.
	h.server.quota = h.quota
	h.mustSend("bakery", "", "9876543210")
}

func TestFast2SMSRefusingIsSMSFailed(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	h.fast.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"return":false,"status_code":996,"message":"Before using OTP SMS API, complete KYC."}`)
	})
	status, out := h.send("bakery", "", "9876543210")
	if status != http.StatusBadGateway || out["code"] != "sms_failed" {
		t.Fatalf("send: %d %v, want 502 sms_failed", status, out)
	}
	answer, _ := json.Marshal(out)
	if bytes.Contains(answer, []byte(testFast2SMSKey)) || bytes.Contains(answer, []byte("KYC")) || bytes.Contains(answer, []byte("996")) {
		t.Errorf("the answer says the key or the provider's reason: %s", answer)
	}
	logs := h.logs.String()
	if !strings.Contains(logs, "996") || !strings.Contains(logs, "complete KYC") {
		t.Errorf("the log does not say Fast2SMS's reason: %s", logs)
	}
	if strings.Contains(logs, testFast2SMSKey) || strings.Contains(logs, "9876543210") {
		t.Errorf("the log says the key or the whole number: %s", logs)
	}

	// A send Fast2SMS refused still counts against the phone's limit: it may
	// have gone, and a failing provider is not asked again at once.
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusTooManyRequests {
		t.Errorf("a send at once after a refusal: %d %v, want 429", status, out)
	}

	// Fast2SMS refusing the key itself, and echoing it.
	h.clock.Advance(otpResendAfter)
	h.fast.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"return":false,"status_code":412,"message":"Invalid Authentication, Check Authorization Key `+r.Header.Get("Authorization")+`"}`)
	})
	status, out = h.send("bakery", "", "9876543210")
	if status != http.StatusBadGateway || out["code"] != "sms_failed" {
		t.Fatalf("send: %d %v, want 502 sms_failed", status, out)
	}
	if logs := h.logs.String(); strings.Contains(logs, testFast2SMSKey) || !strings.Contains(logs, "412") {
		t.Errorf("the log: %s", logs)
	}
}

func TestFast2SMSNotAnsweringIsSMSFailed(t *testing.T) {
	h := newOTPHarness(t, otpOptions{timeout: 100 * time.Millisecond})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.fast.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	start := time.Now()
	status, out := h.send("bakery", "", "9876543210")
	if status != http.StatusBadGateway || out["code"] != "sms_failed" {
		t.Fatalf("send: %d %v, want 502 sms_failed", status, out)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the send took %v, want it given up at the client's timeout", took)
	}
	if logs := h.logs.String(); !strings.Contains(logs, "no answer in time") || strings.Contains(logs, testFast2SMSKey) {
		t.Errorf("the log: %s", logs)
	}
}

// brokenOTPStore keeps nothing.
type brokenOTPStore struct{}

func (brokenOTPStore) Put(context.Context, OTPCode) error {
	return errors.New("the database went away")
}
func (brokenOTPStore) Try(context.Context, string, string, []byte, time.Time, int) (OTPTry, error) {
	return OTPTry{}, errors.New("the database went away")
}

func TestAStoreThatCannotKeepACodeSendsNothing(t *testing.T) {
	h := newOTPHarness(t, otpOptions{store: brokenOTPStore{}})
	status, out := h.send("bakery", "", "9876543210")
	if status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("send: %d %v, want 503 unavailable", status, out)
	}
	status, out = h.verify("bakery", "9876543210", "123456")
	if status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("verify: %d %v, want 503 unavailable", status, out)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts", n)
	}
	// Nothing was texted, so nothing counts against the phone's limit.
	h.server.otp = h.store
	h.mustSend("bakery", "", "9876543210")
}
