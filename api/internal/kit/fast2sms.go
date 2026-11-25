package kit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// Fast2SMS's API, as its documentation says it (docs.fast2sms.com, read
// 2026-11-25): every request carries the account's API key in the
// Authorization header, GET and POST alike ("Authorization"), and
// POST /dev/bulkV2 takes a JSON body ("Quick SMS", POST), whose route, numbers
// and variables_values are the fields its SMS routes share ("DLT SMS"). An
// answer is {"return": true, "request_id", "message": [...]} on success, and
// HTTP 400 or 401 with {"return": false, "status_code", "message"} on a
// refusal ("Error Code List").
//
// The OTP route itself (route "otp", the code in variables_values, which "Only
// numeric variable_values is allowed in OTP route" holds to digits) is named
// by the error code list and the OTP webhook's payload ("route": "otp",
// sender "OTPSMS"), but no page of the current reference documents its
// request. UNCONFIRMED by the current reference, then: the request below is
// the bulkV2 POST with route "otp", the code in variables_values and the
// number in numbers, as the brief and Fast2SMS's earlier documentation give
// it, and Fast2SMS is said to text it as "Your OTP: <code>" from its own
// sender, needing no DLT template of the account's. (Fast2SMS's newer OTP API,
// POST /dev/otp/send, needs an OTP template made on the account first: an
// otp_id, a DLT sender and template.)
//
// What the account needs for the route, by the error code list: KYC done
// ("Before using OTP SMS API, complete KYC", 996), one wallet recharge of at
// least ₹100 (999), and the kit's address not blacklisted in the Dev API
// section (414).

// Fast2SMSURL is Fast2SMS's API.
const Fast2SMSURL = "https://www.fast2sms.com"

// fast2smsTimeout is how long a send may take before the kit gives up on it.
const fast2smsTimeout = 10 * time.Second

// Fast2SMS sends one-time codes through Fast2SMS's OTP route. Its key is
// unexported and it never prints it: not in an error, not as a value.
type Fast2SMS struct {
	// BaseURL is Fast2SMSURL, a test's server in tests.
	BaseURL string
	// Client is held to fast2smsTimeout and follows no redirect.
	Client *http.Client
	key    string
}

// NewFast2SMS is a sender of one-time codes on the Fast2SMS account whose API
// key is apiKey.
func NewFast2SMS(apiKey string) SMSSender {
	return &Fast2SMS{
		BaseURL: Fast2SMSURL,
		Client: &http.Client{
			Timeout: fast2smsTimeout,
			// A redirect is an answer that is not Fast2SMS's, and its next hop
			// would be sent the key.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		key: apiKey,
	}
}

// fast2smsRequest is POST /dev/bulkV2's body for the OTP route.
type fast2smsRequest struct {
	Route   string `json:"route"`
	Values  string `json:"variables_values"`
	Numbers string `json:"numbers"`
}

// fast2smsAnswer is what Fast2SMS answers, whether it sent or refused.
type fast2smsAnswer struct {
	Return     *bool           `json:"return"`
	RequestID  string          `json:"request_id"`
	StatusCode int             `json:"status_code"`
	Message    json.RawMessage `json:"message"`
}

// SendOTP texts code to phone (10 digits) on the OTP route.
func (f *Fast2SMS) SendOTP(ctx context.Context, phone, code string) error {
	if f.key == "" {
		return errors.New("fast2sms: no API key is set")
	}
	if len(phone) != 10 || !allDigits(phone) {
		return errors.New("fast2sms: the number is not 10 digits")
	}
	if code == "" || !allDigits(code) {
		return errors.New("fast2sms: the OTP route sends digits alone")
	}
	body, err := json.Marshal(fast2smsRequest{Route: "otp", Values: code, Numbers: phone})
	if err != nil {
		return fmt.Errorf("fast2sms: the request could not be written: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(f.BaseURL, "/")+"/dev/bulkV2", bytes.NewReader(body))
	if err != nil {
		return f.scrub(fmt.Errorf("fast2sms: the request could not be made: %w", err))
	}
	req.Header.Set("Authorization", f.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := f.Client
	if client == nil {
		client = &http.Client{Timeout: fast2smsTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		var nerr net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()) {
			return errors.New("fast2sms: no answer in time")
		}
		return f.scrub(fmt.Errorf("fast2sms: no answer: %w", err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return f.scrub(fmt.Errorf("fast2sms: the answer (HTTP %d) could not be read: %w", resp.StatusCode, err))
	}
	var answer fast2smsAnswer
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Return == nil {
		return fmt.Errorf("fast2sms: answered HTTP %d, and not with its JSON", resp.StatusCode)
	}
	if resp.StatusCode/100 == 2 && *answer.Return {
		return nil
	}
	return f.scrub(fmt.Errorf("fast2sms: refused (HTTP %d, status %d): %s", resp.StatusCode, answer.StatusCode, messageText(answer.Message)))
}

// scrub is err with the key, should any part of it carry it, taken out.
func (f *Fast2SMS) scrub(err error) error {
	if f.key == "" || !strings.Contains(err.Error(), f.key) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), f.key, "[key]"))
}

// String, GoString and LogValue say where the sender sends, never its key,
// whether it is printed as a pointer or a value.
func (f Fast2SMS) String() string       { return "Fast2SMS(" + f.BaseURL + ")" }
func (f Fast2SMS) GoString() string     { return f.String() }
func (f Fast2SMS) LogValue() slog.Value { return slog.StringValue(f.String()) }

// messageText is Fast2SMS's message, a string or a list of them, cut to a
// line a log can hold.
func messageText(raw json.RawMessage) string {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return cut(one)
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		return cut(strings.Join(many, "; "))
	}
	if len(raw) == 0 {
		return "no message"
	}
	return cut(string(raw))
}

func cut(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
