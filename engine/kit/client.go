package kit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// kitTimeout is how long a call to the kit may take.
const kitTimeout = 10 * time.Second

// client calls RAK Kit's API with the app's key as a bearer token.
type client struct {
	base string
	key  string
	hc   *http.Client
}

// kitError is the kit's refusal: its status and its {"error", "code"}, with
// retry_after as the kit wrote it where it gave one.
type kitError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter json.RawMessage
}

func (e *kitError) Error() string {
	return fmt.Sprintf("RAK Kit answered %d %s: %s", e.Status, e.Code, e.Message)
}

// errKitUnavailable is a call to the kit that got no answer it could read.
var errKitUnavailable = errors.New("RAK Kit did not answer")

// googleIdentity is who signed in with Google, as the kit's exchange says.
type googleIdentity struct {
	Provider      string `json:"provider"`
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
}

// otpResult is the kit's answer to a code.
type otpResult struct {
	Verified     bool   `json:"verified"`
	Phone        string `json:"phone,omitempty"`
	AttemptsLeft *int   `json:"attempts_left,omitempty"`
	Expired      bool   `json:"expired,omitempty"`
}

// googleExchange is POST /v1/auth/google/exchange: Google's sign-in for the
// one-time code the kit sent the browser back with.
func (c *client) googleExchange(ctx context.Context, code, verifier string) (googleIdentity, error) {
	var id googleIdentity
	err := c.post(ctx, "/v1/auth/google/exchange", map[string]string{"code": code, "code_verifier": verifier}, &id)
	if err == nil && strings.TrimSpace(id.Sub) == "" {
		err = fmt.Errorf("%w: the exchange named no Google account", errKitUnavailable)
	}
	return id, err
}

// sendOTP is POST /v1/otp/send. Its answer ({"sent", "expires_in",
// "resend_after"}) is passed on to the browser as it is. visitor is the
// address of the person asking: every app reaches the kit from its
// cluster's one outbound address, so the kit holds each visitor the app
// names to a limit of its own. One that is no IP address is left out.
func (c *client) sendOTP(ctx context.Context, phone, visitor string) (json.RawMessage, error) {
	body := map[string]string{"phone": phone}
	if addr, err := netip.ParseAddr(visitor); err == nil {
		body["visitor"] = addr.Unmap().String()
	}
	var raw json.RawMessage
	err := c.post(ctx, "/v1/otp/send", body, &raw)
	return raw, err
}

// verifyOTP is POST /v1/otp/verify.
func (c *client) verifyOTP(ctx context.Context, phone, code string) (otpResult, error) {
	var res otpResult
	err := c.post(ctx, "/v1/otp/verify", map[string]string{"phone": phone, "code": code}, &res)
	return res, err
}

// mediaTicket is POST /v1/media/tickets. Its answer ({"ticket",
// "upload_url", "expires_at", "max_bytes"}) is passed on as it is.
func (c *client) mediaTicket(ctx context.Context) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := c.post(ctx, "/v1/media/tickets", struct{}{}, &raw); err != nil {
		return nil, err
	}
	var t struct {
		UploadURL string `json:"upload_url"`
	}
	if json.Unmarshal(raw, &t) != nil || t.UploadURL == "" {
		return nil, fmt.Errorf("%w: the ticket had no upload_url", errKitUnavailable)
	}
	return raw, nil
}

// post sends in as JSON to the kit's path and reads its 2xx answer into
// out. A refusal is a *kitError; no answer at all wraps errKitUnavailable.
// Nothing it returns holds the key.
func (c *client) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, kitTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %s is no address", errKitUnavailable, c.base)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %s %s: %v", errKitUnavailable, req.Method, path, unwrapURLError(err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("%w: reading %s: %v", errKitUnavailable, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Error      string          `json:"error"`
			Code       string          `json:"code"`
			RetryAfter json.RawMessage `json:"retry_after"`
		}
		if json.Unmarshal(data, &e) != nil || (e.Error == "" && e.Code == "") {
			return fmt.Errorf("%w: %s answered %d", errKitUnavailable, path, resp.StatusCode)
		}
		return &kitError{Status: resp.StatusCode, Code: e.Code, Message: e.Error, RetryAfter: e.RetryAfter}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: %s answered what is not its JSON", errKitUnavailable, path)
	}
	return nil
}

// unwrapURLError is a transport error without the url.Error's address.
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}
