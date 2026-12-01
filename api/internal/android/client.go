// Package android is the api's side of an Android app of every live app
// (docs/plans/android-app.md): the client of RAK's Android service, which
// makes an app's upload key and packages the web app as a Trusted Web
// Activity; the sealing of the key RAK keeps; and the rules of what an
// Android app is named and says (its package, its version, its site's
// assetlinks.json).
package android

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Timeouts of the service's two calls. A keystore is a key made and
// answered; a build is Gradle's, which the service gives 4 minutes, and the
// file back, after the service has started (it scales to zero).
const (
	KeystoreTimeout = 2 * time.Minute
	BuildTimeout    = 5 * time.Minute
)

// MaxFile is the largest file a build answers that is passed on: a TWA's
// APK or bundle is a few megabytes.
const MaxFile = 200 << 20

// UploadAlias is the keystore's key's alias.
const UploadAlias = "upload"

// Client is RAK's Android service (ANDROID_URL, the connection
// service/rak/android).
type Client struct {
	base string
	http *http.Client
}

// NewClient is the service at base, asked with hc (one of no timeout where
// nil: each call has its own).
func NewClient(base string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("android: %q is not the Android service's address", base)
	}
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{base: strings.TrimRight(u.String(), "/"), http: hc}, nil
}

// Error is the service's refusal: its status, and its {"error": {"code",
// "message", "log"}}. Log is the build log's end, for RAK's own log alone.
type Error struct {
	Status  int
	Code    string
	Message string
	Log     string
}

func (e *Error) Error() string {
	if e.Status == 0 {
		return "android: the Android service did not answer: " + e.Message
	}
	return fmt.Sprintf("android: the Android service answered %d %s: %s", e.Status, e.Code, e.Message)
}

// Busy says the service is building another app (429 busy).
func (e *Error) Busy() bool { return e.Status == http.StatusTooManyRequests }

// Keystore is a new upload key: the PKCS#12 keystore, its password, its key's
// alias and its certificate's SHA-256 (AB:CD:…).
type Keystore struct {
	P12      []byte
	Password string
	Alias    string
	SHA256   string
}

// Keystore asks the service for a new upload key whose certificate names
// commonName.
func (c *Client) Keystore(ctx context.Context, commonName string) (Keystore, error) {
	ctx, cancel := context.WithTimeout(ctx, KeystoreTimeout)
	defer cancel()
	resp, err := c.post(ctx, "/v1/keystore", map[string]string{"common_name": commonName})
	if err != nil {
		return Keystore{}, err
	}
	defer resp.Body.Close()
	var out struct {
		P12      string `json:"p12"`
		Password string `json:"password"`
		Alias    string `json:"alias"`
		SHA256   string `json:"sha256"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return Keystore{}, &Error{Status: resp.StatusCode, Code: "unreadable", Message: "its keystore could not be read: " + err.Error()}
	}
	p12, err := base64.StdEncoding.DecodeString(out.P12)
	if err != nil || len(p12) == 0 {
		return Keystore{}, &Error{Status: resp.StatusCode, Code: "unreadable", Message: "its keystore is not base64"}
	}
	sha, err := NormalizeFingerprint(out.SHA256)
	if err != nil || sha == "" {
		return Keystore{}, &Error{Status: resp.StatusCode, Code: "unreadable", Message: fmt.Sprintf("its certificate's SHA-256 %q is not one", out.SHA256)}
	}
	if out.Password == "" {
		return Keystore{}, &Error{Status: resp.StatusCode, Code: "unreadable", Message: "its keystore has no password"}
	}
	if out.Alias == "" {
		out.Alias = UploadAlias
	}
	return Keystore{P12: p12, Password: out.Password, Alias: out.Alias, SHA256: sha}, nil
}

// Kind is what a build makes.
type Kind string

const (
	// APK is a file to install on a phone, to try the app.
	APK Kind = "apk"
	// AAB is the bundle Google Play's console takes.
	AAB Kind = "aab"
)

// Valid says k is one of the kinds.
func (k Kind) Valid() bool { return k == APK || k == AAB }

// ContentType is the file's type, as the service answers it.
func (k Kind) ContentType() string {
	if k == APK {
		return "application/vnd.android.package-archive"
	}
	return "application/octet-stream"
}

// Signing is the upload key a build signs with.
type Signing struct {
	P12      []byte `json:"-"`
	Password string `json:"password"`
	Alias    string `json:"alias"`
}

// BuildRequest is what the service packages: the live app at Host, its
// names, colours, icon and version, signed with Signing.
type BuildRequest struct {
	Kind            Kind   `json:"kind"`
	PackageID       string `json:"package_id"`
	AppName         string `json:"app_name"`
	LauncherName    string `json:"launcher_name"`
	Host            string `json:"host"`
	StartPath       string `json:"start_path"`
	ThemeColor      string `json:"theme_color"`
	BackgroundColor string `json:"background_color"`
	// IconSVG is the app's icon; "" for none, which the service makes of the
	// name's first letter in the theme colour.
	IconSVG     string  `json:"icon_svg,omitempty"`
	VersionCode int     `json:"version_code"`
	VersionName string  `json:"version_name"`
	Signing     Signing `json:"-"`
}

// MarshalJSON writes the request as the service reads it, the keystore in
// base64.
func (r BuildRequest) MarshalJSON() ([]byte, error) {
	type plain BuildRequest
	return json.Marshal(struct {
		plain
		Signing signingJSON `json:"signing"`
	}{plain(r), signingJSON{base64.StdEncoding.EncodeToString(r.Signing.P12), r.Signing.Password, r.Signing.Alias}})
}

type signingJSON struct {
	P12      string `json:"p12"`
	Password string `json:"password"`
	Alias    string `json:"alias"`
}

// File is a build's file, its body read as it comes: Close it.
type File struct {
	Body        io.ReadCloser
	ContentType string
	// Length is its size in bytes, -1 where the service did not say.
	Length int64
	// UploadSHA256 is the certificate the service signed with, as it says.
	UploadSHA256 string
}

// Build asks the service to package the app, and answers its file. The
// build and the file's reading have BuildTimeout between them.
func (c *Client) Build(ctx context.Context, req BuildRequest) (*File, error) {
	ctx, cancel := context.WithTimeout(ctx, BuildTimeout)
	resp, err := c.post(ctx, "/v1/build", req)
	if err != nil {
		cancel()
		return nil, err
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = req.Kind.ContentType()
	}
	return &File{
		Body:         &cancelOnClose{ReadCloser: resp.Body, cancel: cancel},
		ContentType:  ct,
		Length:       resp.ContentLength,
		UploadSHA256: resp.Header.Get("X-Upload-SHA256"),
	}, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// post sends body as JSON to path and answers a 200's response; any other
// status is its *Error, and a call that reached no answer an *Error of
// status 0.
func (c *Client) post(ctx context.Context, path string, body any) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			msg = "it took too long"
		}
		return nil, &Error{Message: msg}
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Log     string `json:"log"`
		} `json:"error"`
	}
	e := &Error{Status: resp.StatusCode}
	if json.Unmarshal(raw, &out) == nil && out.Error.Code != "" {
		e.Code, e.Message, e.Log = out.Error.Code, out.Error.Message, out.Error.Log
	} else {
		e.Code = "status_" + strconv.Itoa(resp.StatusCode)
		e.Message = strings.TrimSpace(string(raw))
		if len(e.Message) > 300 {
			e.Message = e.Message[:300]
		}
	}
	return nil, e
}
