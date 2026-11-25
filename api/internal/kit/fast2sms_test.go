package kit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The Fast2SMS client on its own, against the fake.

func TestFast2SMSIsSentTheOTPRoutesRequest(t *testing.T) {
	f := newFakeFast2SMS(t)
	if err := f.sender(0).SendOTP(context.Background(), "9876543210", "042917"); err != nil {
		t.Fatal(err)
	}
	got := f.sent()
	if len(got) != 1 || got[0] != (fast2smsRequest{Route: "otp", Values: "042917", Numbers: "9876543210"}) {
		t.Errorf("Fast2SMS was sent %+v", got)
	}
}

func TestNewFast2SMSIsHeldToTenSecondsAndFollowsNoRedirect(t *testing.T) {
	s, ok := NewFast2SMS(testFast2SMSKey).(*Fast2SMS)
	if !ok {
		t.Fatal("NewFast2SMS is not a *Fast2SMS")
	}
	if s.BaseURL != "https://www.fast2sms.com" {
		t.Errorf("the base URL is %q", s.BaseURL)
	}
	if s.Client == nil || s.Client.Timeout != 10*time.Second || s.Client.CheckRedirect == nil {
		t.Errorf("the client is %+v, want a 10s timeout and no redirects", s.Client)
	}

	// A redirect is not followed, so its target is never sent the key.
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a redirect was followed, with %q", r.Header.Get("Authorization"))
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/dev/bulkV2", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	s.BaseURL = redirect.URL
	err := s.SendOTP(context.Background(), "9876543210", "123456")
	if err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Errorf("a redirect: %v, want it refused as HTTP 307", err)
	}
}

func TestFast2SMSNeverSaysItsKey(t *testing.T) {
	s := NewFast2SMS(testFast2SMSKey)
	var logs bytes.Buffer
	slog.New(slog.NewTextHandler(&logs, nil)).Info("sender", "sms", s)
	for _, said := range []string{fmt.Sprint(s), fmt.Sprintf("%+v", s), fmt.Sprintf("%#v", s), fmt.Sprintf("%v", *s.(*Fast2SMS)), logs.String()} {
		if strings.Contains(said, testFast2SMSKey) {
			t.Errorf("the sender says its key: %s", said)
		}
	}
}

func TestFast2SMSRefusals(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   []string
	}{
		{"a refusal with its status code", http.StatusBadRequest,
			`{"return":false,"status_code":997,"message":"Only numeric variable_values is allowed in OTP route"}`,
			[]string{"HTTP 400", "status 997", "Only numeric variable_values"}},
		{"a key refused", http.StatusUnauthorized,
			`{"return":false,"status_code":412,"message":"Invalid Authentication, Check Authorization Key"}`,
			[]string{"HTTP 401", "status 412", "Invalid Authentication"}},
		{"a 200 that did not send", http.StatusOK,
			`{"return":false,"status_code":416,"message":["You don't have sufficient wallet balance"]}`,
			[]string{"HTTP 200", "status 416", "wallet balance"}},
		{"an answer that is not its JSON", http.StatusBadGateway,
			`<html>Bad gateway</html>`, []string{"HTTP 502", "not with its JSON"}},
		{"JSON that is not its answer", http.StatusOK, `{"ok":true}`, []string{"HTTP 200", "not with its JSON"}},
		{"its message echoing the key", http.StatusUnauthorized,
			`{"return":false,"status_code":413,"message":"Key ` + testFast2SMSKey + ` disabled"}`,
			[]string{"status 413", "Key [key] disabled"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeFast2SMS(t)
			f.setAnswer(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			err := f.sender(0).SendOTP(context.Background(), "9876543210", "123456")
			if err == nil {
				t.Fatal("a refusal was taken for a send")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("the error %q does not say %q", err, w)
				}
			}
			if strings.Contains(err.Error(), testFast2SMSKey) || strings.Contains(err.Error(), "123456") {
				t.Errorf("the error says the key or the code: %q", err)
			}
		})
	}
}

func TestFast2SMSNotAnswering(t *testing.T) {
	f := newFakeFast2SMS(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	start := time.Now()
	err := f.sender(50*time.Millisecond).SendOTP(context.Background(), "9876543210", "123456")
	if err == nil || err.Error() != "fast2sms: no answer in time" {
		t.Errorf("a silent Fast2SMS: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the send took %v", took)
	}

	// A caller's own deadline is no answer in time too.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := f.sender(0).SendOTP(ctx, "9876543210", "123456"); err == nil || err.Error() != "fast2sms: no answer in time" {
		t.Errorf("a deadline: %v", err)
	}

	// Nothing listening.
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	s := NewFast2SMS(testFast2SMSKey).(*Fast2SMS)
	s.BaseURL = gone.URL
	err = s.SendOTP(context.Background(), "9876543210", "123456")
	if err == nil || !strings.Contains(err.Error(), "no answer") || strings.Contains(err.Error(), testFast2SMSKey) {
		t.Errorf("no Fast2SMS at all: %v", err)
	}
}

func TestFast2SMSSendsNothingItCannotSend(t *testing.T) {
	f := newFakeFast2SMS(t)
	noKey := NewFast2SMS("").(*Fast2SMS)
	noKey.BaseURL = f.srv.URL
	if err := noKey.SendOTP(context.Background(), "9876543210", "123456"); err == nil {
		t.Error("a sender with no key sent")
	}
	s := f.sender(0)
	for _, c := range []struct{ phone, code string }{
		{"+919876543210", "123456"}, {"98765", "123456"}, {"9876543210", ""}, {"9876543210", "12a456"},
	} {
		if err := s.SendOTP(context.Background(), c.phone, c.code); err == nil {
			t.Errorf("SendOTP(%q, %q) sent", c.phone, c.code)
		}
	}
	if n := len(f.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d requests, want none", n)
	}
}
