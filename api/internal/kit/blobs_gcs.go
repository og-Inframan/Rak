package kit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// GCSBlobs is Blobs in a Cloud Storage bucket, through its JSON API, as the
// service's own Google account: on GKE, the Workload Identity its Kubernetes
// service account is bound to, whose access token the metadata server gives.
// No key file, and none of cloud.google.com's client.
type GCSBlobs struct {
	// Bucket is the bucket's name.
	Bucket string
	// StorageURL is Cloud Storage's JSON API, "https://storage.googleapis.com".
	StorageURL string
	// MetadataURL is the metadata server, "http://metadata.google.internal".
	MetadataURL string
	// HTTP calls Cloud Storage; Metadata calls the metadata server, never
	// through a proxy.
	HTTP, Metadata *http.Client
	// Now is the clock (time.Now where nil).
	Now func() time.Time

	mu      sync.Mutex
	token   string
	renewAt time.Time
}

// NewGCSBlobs is the bucket as Blobs, with Google's addresses.
func NewGCSBlobs(bucket string) *GCSBlobs {
	storage := http.DefaultTransport.(*http.Transport).Clone()
	storage.ResponseHeaderTimeout = 30 * time.Second
	return &GCSBlobs{
		Bucket:      bucket,
		StorageURL:  "https://storage.googleapis.com",
		MetadataURL: "http://metadata.google.internal",
		HTTP:        &http.Client{Transport: storage},
		Metadata: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				Proxy:       nil,
				DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
			},
		},
	}
}

func (g *GCSBlobs) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// accessToken is the service account's token, kept until near its expiry.
func (g *GCSBlobs) accessToken(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.token != "" && g.now().Before(g.renewAt) {
		return g.token, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(g.MetadataURL, "/")+"/computeMetadata/v1/instance/service-accounts/default/token", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	client := g.Metadata
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("kit: the metadata server could not be reached for a token: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("kit: the metadata server answered %d for a token (is the service's Workload Identity bound?)", resp.StatusCode)
	}
	if resp.Header.Get("Metadata-Flavor") != "Google" {
		return "", errors.New("kit: what answered for a token is not Google's metadata server")
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		TokenType   string `json:"token_type"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&tok); err != nil {
		return "", fmt.Errorf("kit: the metadata server's token could not be read: %w", err)
	}
	if tok.AccessToken == "" || (tok.TokenType != "" && !strings.EqualFold(tok.TokenType, "Bearer")) {
		return "", errors.New("kit: the metadata server gave no bearer token")
	}
	life := time.Duration(tok.ExpiresIn) * time.Second
	// Renewed five minutes before it expires, or half way through a shorter
	// life: never used near its end.
	margin := 5 * time.Minute
	if margin > life/2 {
		margin = life / 2
	}
	g.token, g.renewAt = tok.AccessToken, g.now().Add(life-margin)
	return g.token, nil
}

// forgetToken drops the kept token, once Cloud Storage refused it.
func (g *GCSBlobs) forgetToken() {
	g.mu.Lock()
	g.token = ""
	g.mu.Unlock()
}

// do sends the request made by build with the token; a 401 has the token
// fetched again and the request sent once more where retry allows it.
func (g *GCSBlobs) do(ctx context.Context, retry bool, build func() (*http.Request, error)) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		token, err := g.accessToken(ctx)
		if err != nil {
			return nil, err
		}
		req, err := build()
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		client := g.HTTP
		if client == nil {
			client = http.DefaultClient
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("kit: Cloud Storage could not be reached: %w", err)
		}
		if resp.StatusCode == http.StatusUnauthorized {
			g.forgetToken()
			if retry && attempt == 0 {
				resp.Body.Close()
				continue
			}
		}
		return resp, nil
	}
}

func (g *GCSBlobs) Put(ctx context.Context, name, contentType string, body io.Reader, size int64) error {
	q := url.Values{}
	q.Set("uploadType", "media")
	q.Set("name", name)
	// Never written over: every name is new.
	q.Set("ifGenerationMatch", "0")
	u := strings.TrimRight(g.StorageURL, "/") + "/upload/storage/v1/b/" + url.PathEscape(g.Bucket) + "/o?" + q.Encode()
	// The body is read once, so a refused token is not tried again here; the
	// next upload fetches a new one.
	resp, err := g.do(ctx, false, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", contentType)
		if size >= 0 {
			req.ContentLength = size
		}
		return req, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return gcsError("keep "+name, resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return nil
}

func (g *GCSBlobs) Get(ctx context.Context, name string) (io.ReadCloser, string, int64, error) {
	u := strings.TrimRight(g.StorageURL, "/") + "/storage/v1/b/" + url.PathEscape(g.Bucket) + "/o/" + url.PathEscape(name) + "?alt=media"
	resp, err := g.do(ctx, true, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return nil, "", 0, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, "", 0, ErrBlobNotFound
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, "", 0, gcsError("read "+name, resp)
	}
	return resp.Body, resp.Header.Get("Content-Type"), resp.ContentLength, nil
}

// GetFrom is the object from offset on.
func (g *GCSBlobs) GetFrom(ctx context.Context, name string, offset int64) (io.ReadCloser, error) {
	u := strings.TrimRight(g.StorageURL, "/") + "/storage/v1/b/" + url.PathEscape(g.Bucket) + "/o/" + url.PathEscape(name) + "?alt=media"
	resp, err := g.do(ctx, true, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err == nil && offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		return req, err
	})
	if err != nil {
		return nil, err
	}
	want := http.StatusOK
	if offset > 0 {
		want = http.StatusPartialContent
	}
	switch resp.StatusCode {
	case want:
		return resp.Body, nil
	case http.StatusNotFound:
		resp.Body.Close()
		return nil, ErrBlobNotFound
	}
	defer resp.Body.Close()
	return nil, gcsError(fmt.Sprintf("read %s from %d", name, offset), resp)
}

// Delete removes every version of the object. The bucket is versioned, so
// deleting the object alone would only put it aside, still kept.
func (g *GCSBlobs) Delete(ctx context.Context, name string) error {
	bucket := strings.TrimRight(g.StorageURL, "/") + "/storage/v1/b/" + url.PathEscape(g.Bucket) + "/o"
	for page := ""; ; {
		q := url.Values{}
		q.Set("versions", "true")
		q.Set("prefix", name)
		q.Set("fields", "items(name,generation),nextPageToken")
		if page != "" {
			q.Set("pageToken", page)
		}
		resp, err := g.do(ctx, true, func() (*http.Request, error) {
			return http.NewRequestWithContext(ctx, http.MethodGet, bucket+"?"+q.Encode(), nil)
		})
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			defer resp.Body.Close()
			return gcsError("list the versions of "+name, resp)
		}
		var list struct {
			Items []struct {
				Name       string `json:"name"`
				Generation string `json:"generation"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&list)
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("kit: the versions of %s could not be read: %w", name, err)
		}
		for _, v := range list.Items {
			if v.Name != name { // one whose name only begins with it
				continue
			}
			if err := g.deleteVersion(ctx, bucket, name, v.Generation); err != nil {
				return err
			}
		}
		if page = list.NextPageToken; page == "" {
			return nil
		}
	}
}

func (g *GCSBlobs) deleteVersion(ctx context.Context, bucket, name, generation string) error {
	resp, err := g.do(ctx, true, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodDelete, bucket+"/"+url.PathEscape(name)+"?generation="+url.QueryEscape(generation), nil)
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// 404: someone else deleted it first.
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return gcsError("delete "+name, resp)
	}
	return nil
}

// gcsError is Cloud Storage's refusal as an error: its status and its own
// message, never the request's token.
func gcsError(what string, resp *http.Response) error {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	msg := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &body) == nil && body.Error.Message != "" {
		msg = body.Error.Message
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return fmt.Errorf("kit: Cloud Storage would not %s: %d %s", what, resp.StatusCode, msg)
}
