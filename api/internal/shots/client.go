// Package shots is the api's client of RAK's picture taker (the shots
// service, shots/): a design's HTML in, a JPEG of its first screen at a
// phone's width out, which RAK's WhatsApp bot shows a design as.
package shots

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MaxJPEG is the most a picture may be: WhatsApp takes an image of 5 MB at
// most.
const MaxJPEG = 5 << 20

// Client asks the shots service (SHOTS_URL) for pictures.
type Client struct {
	// URL is the service's address, its connection's (no trailing slash).
	URL string
	// HTTP is held to Timeout a request: the service may be scaled to
	// zero, and its first picture waits for it to start.
	HTTP *http.Client
	// Tries is how many times a busy service (429, 503) is asked (4).
	Tries int
}

// Timeout is how long one request may take: a start from zero and a
// picture.
const Timeout = 60 * time.Second

// New is a client of the service at baseURL.
func New(baseURL string) *Client {
	return &Client{URL: strings.TrimRight(baseURL, "/"), HTTP: &http.Client{Timeout: Timeout}, Tries: 4}
}

// Error is the service refusing a picture.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("shots: %d %s: %s", e.Status, e.Code, e.Message)
}

// Shot is a JPEG of html's first screen, 390 by 844 CSS pixels at twice the
// density (a phone), at quality 80: the service's defaults.
func (c *Client) Shot(ctx context.Context, html string) ([]byte, error) {
	if c == nil || c.URL == "" {
		return nil, errors.New("shots: no service to ask (SHOTS_URL)")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// A page's < and > as they are: the request stays its page's size.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]string{"html": html}); err != nil {
		return nil, err
	}
	tries := c.Tries
	if tries <= 0 {
		tries = 4
	}
	wait := 2 * time.Second
	var last error
	for i := 0; i < tries; i++ {
		jpeg, retryAfter, err := c.once(ctx, buf.Bytes())
		if err == nil {
			return jpeg, nil
		}
		last = err
		if retryAfter < 0 || i == tries-1 {
			break
		}
		if retryAfter > 0 {
			wait = retryAfter
		}
		select {
		case <-ctx.Done():
			return nil, last
		case <-time.After(wait):
		}
		wait = min(wait*2, 15*time.Second)
	}
	return nil, last
}

// once asks once: the picture, or why not, and how long to wait before
// asking again (0: the usual; -1: not again).
func (c *Client) once(ctx context.Context, body []byte) ([]byte, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/shot", bytes.NewReader(body))
	if err != nil {
		return nil, -1, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "image/jpeg")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: Timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, -1, err
		}
		// The service starting (scaled to zero) or moving: once more.
		return nil, 0, fmt.Errorf("shots: no answer: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxJPEG+1))
	if err != nil {
		return nil, 0, fmt.Errorf("shots: the answer could not be read: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		switch {
		case len(raw) > MaxJPEG:
			return nil, -1, errors.New("shots: the picture is more than WhatsApp takes")
		case !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/jpeg") || len(raw) < 4 || raw[0] != 0xff || raw[1] != 0xd8:
			return nil, -1, errors.New("shots: the answer is not a JPEG")
		}
		return raw, 0, nil
	}
	e := &Error{Status: resp.StatusCode}
	var out struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(raw, &out) == nil {
		e.Code, e.Message = out.Code, out.Error
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusGatewayTimeout:
		after := time.Duration(0)
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s <= 30 {
			after = time.Duration(s) * time.Second
		}
		return nil, after, e
	}
	return nil, -1, e
}
