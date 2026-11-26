package push

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Subscription is a browser's push subscription as its PushManager gives it:
// the push service's endpoint for the browser, and the browser's keys in
// base64url.
type Subscription struct {
	Endpoint string
	P256DH   string
	Auth     string
}

// Message is what is sent to a subscription.
type Message struct {
	// Payload is what the service worker reads (RAK's JSON), at most
	// MaxPayload bytes.
	Payload []byte
	// Topic collapses messages: a push service keeps only the newest of a
	// topic it has not delivered yet (Topic, RFC 8030 section 5.4).
	Topic string
	// TTL is how long the push service keeps the message for a browser
	// that is offline; 0 is TTL's default here, DefaultTTL.
	TTL time.Duration
	// Urgency is very-low, low, normal or high; "" is normal.
	Urgency string
}

// DefaultTTL is how long an undelivered message is kept: a phone switched
// off overnight still hears that its app went live.
const DefaultTTL = 12 * time.Hour

// Result is how the push service answered.
type Result struct {
	Status int
	// Accepted is a 201: the push service has the message.
	Accepted bool
	// Gone is a 404 or 410: the subscription is no more, and is forgotten.
	Gone bool
}

// Sender posts messages to push services.
type Sender struct {
	Keys Keys
	// Subject is the VAPID sub: a mailto: or https: contact.
	Subject string
	// Client sends the requests; one with a 10-second time-out where nil.
	Client *http.Client
	// AllowEndpoint says whether an endpoint is a push service RAK posts to;
	// KnownPushService where nil. Tests allow their own server.
	AllowEndpoint func(*url.URL) bool
	Now           func() time.Time
}

// MaxEndpoint is the longest endpoint RAK keeps.
const MaxEndpoint = 2048

// pushServices are the hosts of the push services browsers subscribe with:
// Google's (Chrome, Edge on Android, Samsung Internet, Opera, Brave),
// Mozilla's (Firefox), Apple's (Safari, and a site on an iPhone's Home
// Screen) and Microsoft's (Edge on Windows). RAK posts to these alone: an
// endpoint is a URL the customer's browser hands over, and RAK never posts
// where any page could point it.
var pushServices = []string{
	"fcm.googleapis.com",
	"android.googleapis.com",
	"updates.push.services.mozilla.com",
	"push.services.mozilla.com",
	"web.push.apple.com",
	".push.apple.com",
	".notify.windows.com",
}

// KnownPushService says whether u is https on a known push service's host,
// on the default port.
func KnownPushService(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, s := range pushServices {
		if strings.HasPrefix(s, ".") {
			if strings.HasSuffix(host, s) && len(host) > len(s) {
				return true
			}
		} else if host == s {
			return true
		}
	}
	return false
}

// CheckEndpoint says what is wrong with an endpoint a browser handed over,
// never quoting it (it names the browser to the push service).
func (s *Sender) CheckEndpoint(endpoint string) error {
	if endpoint == "" || len(endpoint) > MaxEndpoint {
		return fmt.Errorf("push: an endpoint is 1 to %d characters", MaxEndpoint)
	}
	u, err := url.Parse(endpoint)
	if err != nil || !u.IsAbs() {
		return errors.New("push: the endpoint is not an absolute URL")
	}
	allow := s.AllowEndpoint
	if allow == nil {
		allow = KnownPushService
	}
	if !allow(u) {
		return errors.New("push: the endpoint is not a push service RAK sends to")
	}
	return nil
}

// CheckKeys says what is wrong with a subscription's keys.
func CheckKeys(p256dh, auth string) error {
	pk, err := decodeBase64(p256dh)
	if err != nil || len(pk) != 65 || pk[0] != 0x04 {
		return errors.New("push: the p256dh key is not a P-256 point in base64url")
	}
	a, err := decodeBase64(auth)
	if err != nil || len(a) != 16 {
		return errors.New("push: the auth secret is not 16 bytes in base64url")
	}
	return nil
}

// Topic is a Topic header for key: at most 32 characters of base64url, as
// RFC 8030 allows, the same for the same key.
func Topic(key string) string {
	sum := sha256.Sum256([]byte(key))
	return base64.RawURLEncoding.EncodeToString(sum[:24]) // 32 characters
}

// Send encrypts and posts m to sub. An error is a message that did not reach
// the push service, or one it refused for a reason other than the
// subscription's end; it never quotes the endpoint.
func (s *Sender) Send(ctx context.Context, sub Subscription, m Message) (Result, error) {
	if err := s.CheckEndpoint(sub.Endpoint); err != nil {
		return Result{}, err
	}
	if err := CheckKeys(sub.P256DH, sub.Auth); err != nil {
		return Result{}, err
	}
	p256dh, _ := decodeBase64(sub.P256DH)
	auth, _ := decodeBase64(sub.Auth)
	body, err := Encrypt(p256dh, auth, m.Payload)
	if err != nil {
		return Result{}, err
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	authz, err := s.Keys.Authorization(sub.Endpoint, s.Subject, now())
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{}, errors.New("push: the request could not be made")
	}
	ttl := m.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	req.Header.Set("Authorization", authz)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.FormatInt(int64(ttl/time.Second), 10))
	if m.Urgency != "" {
		req.Header.Set("Urgency", m.Urgency)
	}
	if m.Topic != "" {
		req.Header.Set("Topic", m.Topic)
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	// A push service is never redirected from: the request would go where
	// its answer says.
	cl := *client
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cl.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		// The error quotes the URL: said without it.
		return Result{}, errors.New("push: the push service could not be reached")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	res := Result{Status: resp.StatusCode}
	switch {
	case resp.StatusCode == http.StatusCreated, resp.StatusCode == http.StatusOK, resp.StatusCode == http.StatusAccepted:
		res.Accepted = true
		return res, nil
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		res.Gone = true
		return res, nil
	}
	return res, fmt.Errorf("push: the push service answered %d", resp.StatusCode)
}
