package kit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDirBlobsKeepAnObjectAndItsType(t *testing.T) {
	ctx := context.Background()
	b := NewDirBlobs(filepath.Join(t.TempDir(), "not-made-yet"))
	if err := b.Put(ctx, "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("pixels"), 6); err != nil {
		t.Fatal(err)
	}
	body, ct, size, err := b.Get(ctx, "apps/bakery/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, _ := io.ReadAll(body)
	if string(data) != "pixels" || ct != "image/jpeg" || size != 6 {
		t.Errorf("got %q, %q, %d", data, ct, size)
	}
	if _, _, _, err := b.Get(ctx, "apps/bakery/b.jpg"); !errors.Is(err, ErrBlobNotFound) {
		t.Errorf("a missing object: %v", err)
	}
	// A body that is not the size said is not kept.
	if err := b.Put(ctx, "apps/bakery/c.jpg", "image/jpeg", strings.NewReader("short"), 99); err == nil {
		t.Error("a short body was kept")
	}
	if _, _, _, err := b.Get(ctx, "apps/bakery/c.jpg"); !errors.Is(err, ErrBlobNotFound) {
		t.Errorf("the short body: %v", err)
	}
}

func TestDirBlobsReachNothingOutsideTheirFolder(t *testing.T) {
	ctx := context.Background()
	top := t.TempDir()
	dir := filepath.Join(top, "blobs")
	b := NewDirBlobs(dir)
	if err := b.Put(ctx, "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "secret"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A link in the folder that leads out of it.
	if err := os.Symlink(filepath.Join(top, "secret"), filepath.Join(dir, "apps", "bakery", "link.jpg")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"../secret", "apps/../../secret", "/etc/passwd", "apps/bakery/../../../secret",
		"apps//bakery/a.jpg", "apps/bakery/", "", "apps\\bakery\\a.jpg", "./apps/bakery/a.jpg",
		"apps/bakery/.a.jpg.content-type", "apps/bakery/link.jpg",
	} {
		if r, _, _, err := b.Get(ctx, name); err == nil {
			r.Close()
			t.Errorf("Get(%q) answered", name)
		}
	}
	for _, name := range []string{"../escaped", "apps/../../escaped", "/tmp/escaped", "apps/.hidden", "apps/bakery/link.jpg/x"} {
		if err := b.Put(ctx, name, "image/jpeg", strings.NewReader("x"), 1); err == nil {
			t.Errorf("Put(%q) was kept", name)
		}
	}
	if _, err := os.Stat(filepath.Join(top, "escaped")); err == nil {
		t.Error("an object was written outside the folder")
	}
}

// mediaFakeGCS is Cloud Storage's JSON API and GKE's metadata server, as the
// kit uses them.
type mediaFakeGCS struct {
	t        *testing.T
	mu       sync.Mutex
	objects  map[string]mediaFakeObject
	versions map[string][]string // each name's generations, the live one and those put aside
	tokens   int                 // tokens the metadata server gave
	expires  int64               // the life it gives them, in seconds
	refuse   string              // a token storage answers 401 to
	noFlavor bool                // the metadata server leaves out Metadata-Flavor
	seen     []string
	storage  *httptest.Server
	metadata *httptest.Server
}

type mediaFakeObject struct {
	contentType string
	data        []byte
}

func newMediaFakeGCS(t *testing.T) *mediaFakeGCS {
	f := &mediaFakeGCS{t: t, objects: map[string]mediaFakeObject{}, versions: map[string][]string{}, expires: 3600}
	f.metadata = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/computeMetadata/v1/instance/service-accounts/default/token" || r.Header.Get("Metadata-Flavor") != "Google" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		f.mu.Lock()
		f.tokens++
		n, expires, noFlavor := f.tokens, f.expires, f.noFlavor
		f.mu.Unlock()
		if !noFlavor {
			w.Header().Set("Metadata-Flavor", "Google")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "token-" + strconv.Itoa(n), "expires_in": expires, "token_type": "Bearer",
		})
	}))
	f.storage = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		auth := r.Header.Get("Authorization")
		f.seen = append(f.seen, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery+" "+auth)
		if !strings.HasPrefix(auth, "Bearer token-") || auth == "Bearer "+f.refuse {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":401,"message":"Invalid Credentials"}}`))
			return
		}
		const upload, get = "/upload/storage/v1/b/media-bucket/o", "/storage/v1/b/media-bucket/o/"
		switch {
		case r.Method == http.MethodPost && r.URL.Path == upload:
			q := r.URL.Query()
			if q.Get("uploadType") != "media" || q.Get("ifGenerationMatch") != "0" || q.Get("name") == "" {
				http.Error(w, "bad query", http.StatusBadRequest)
				return
			}
			if _, ok := f.objects[q.Get("name")]; ok {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			data, _ := io.ReadAll(r.Body)
			if int64(len(data)) != r.ContentLength {
				http.Error(w, "length", http.StatusBadRequest)
				return
			}
			f.objects[q.Get("name")] = mediaFakeObject{r.Header.Get("Content-Type"), data}
			f.versions[q.Get("name")] = append(f.versions[q.Get("name")], "17"+strconv.Itoa(len(f.seen)))
			_, _ = w.Write([]byte(`{"kind":"storage#object"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.EscapedPath(), get) && r.URL.Query().Get("alt") == "media":
			// The object's name is one segment, its slashes escaped.
			escaped := strings.TrimPrefix(r.URL.EscapedPath(), get)
			if strings.Contains(escaped, "/") {
				http.Error(w, "the name's slashes were not escaped", http.StatusBadRequest)
				return
			}
			o, ok := f.objects[strings.TrimPrefix(r.URL.Path, get)]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":404,"message":"No such object"}}`))
				return
			}
			w.Header().Set("Content-Type", o.contentType)
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(o.data)) // whole, or the Range asked for
		case r.Method == http.MethodGet && r.URL.Path == strings.TrimSuffix(get, "/") && r.URL.Query().Get("versions") == "true":
			// A version a page, so that a second page is read too.
			var all []map[string]string
			for name, gens := range f.versions {
				for _, gen := range gens {
					if strings.HasPrefix(name, r.URL.Query().Get("prefix")) {
						all = append(all, map[string]string{"name": name, "generation": gen})
					}
				}
			}
			slices.SortFunc(all, func(a, b map[string]string) int {
				return strings.Compare(b["name"]+b["generation"], a["name"]+a["generation"])
			})
			after := r.URL.Query().Get("pageToken")
			answer := map[string]any{}
			for _, v := range all {
				if at := v["name"] + v["generation"]; after == "" || at < after {
					answer["items"], answer["nextPageToken"] = []any{v}, at
					break
				}
			}
			_ = json.NewEncoder(w).Encode(answer)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), get):
			name, gen := strings.TrimPrefix(r.URL.Path, get), r.URL.Query().Get("generation")
			i := slices.Index(f.versions[name], gen)
			if i < 0 || strings.Contains(strings.TrimPrefix(r.URL.EscapedPath(), get), "/") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.versions[name] = slices.Delete(f.versions[name], i, i+1)
			delete(f.objects, name)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotImplemented)
		}
	}))
	t.Cleanup(func() { f.storage.Close(); f.metadata.Close() })
	return f
}

// tokensGiven, requests and object read the fake under its lock, as its
// servers write it.
func (f *mediaFakeGCS) tokensGiven() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokens
}

func (f *mediaFakeGCS) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *mediaFakeGCS) object(name string) (mediaFakeObject, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.objects[name]
	return o, ok
}

func (f *mediaFakeGCS) set(change func(f *mediaFakeGCS)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *mediaFakeGCS) blobs(now *time.Time) *GCSBlobs {
	g := NewGCSBlobs("media-bucket")
	g.StorageURL, g.MetadataURL = f.storage.URL, f.metadata.URL+"/"
	g.Now = func() time.Time { return *now }
	return g
}

func TestGCSBlobsKeepAndReadAnObjectAsTheServiceAccount(t *testing.T) {
	ctx := context.Background()
	f := newMediaFakeGCS(t)
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	g := f.blobs(&now)

	if err := g.Put(ctx, "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("pixels"), 6); err != nil {
		t.Fatal(err)
	}
	body, ct, size, err := g.Get(ctx, "apps/bakery/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(body)
	body.Close()
	if string(data) != "pixels" || ct != "image/jpeg" || size != 6 {
		t.Errorf("got %q, %q, %d", data, ct, size)
	}
	if _, _, _, err := g.Get(ctx, "apps/bakery/missing.jpg"); !errors.Is(err, ErrBlobNotFound) {
		t.Errorf("a missing object: %v", err)
	}
	// One token for all of it, kept until near its expiry.
	if n := f.tokensGiven(); n != 1 {
		t.Errorf("%d tokens fetched, want 1", n)
	}
	seen := f.requests()
	if !strings.HasPrefix(seen[0], "POST /upload/storage/v1/b/media-bucket/o?") || !strings.HasSuffix(seen[0], " Bearer token-1") ||
		!strings.Contains(seen[0], "name=apps%2Fbakery%2Fa.jpg") {
		t.Errorf("the write was %q", seen[0])
	}
	if !strings.Contains(seen[1], "/o/apps%2Fbakery%2Fa.jpg?alt=media Bearer token-1") {
		t.Errorf("the read was %q", seen[1])
	}
	now = now.Add(54 * time.Minute)
	if _, _, _, err := g.Get(ctx, "apps/bakery/missing.jpg"); !errors.Is(err, ErrBlobNotFound) || f.tokensGiven() != 1 {
		t.Errorf("at 54 minutes: %v, %d tokens", err, f.tokensGiven())
	}
	now = now.Add(2 * time.Minute) // within five minutes of its end
	if _, _, _, err := g.Get(ctx, "apps/bakery/missing.jpg"); !errors.Is(err, ErrBlobNotFound) || f.tokensGiven() != 2 {
		t.Errorf("at 56 minutes: %v, %d tokens", err, f.tokensGiven())
	}

	// Never written over.
	if err := g.Put(ctx, "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("other!"), 6); err == nil {
		t.Error("an object was written over")
	}
}

func TestGCSBlobsFetchANewTokenWhenOneIsRefused(t *testing.T) {
	ctx := context.Background()
	f := newMediaFakeGCS(t)
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	g := f.blobs(&now)
	if err := g.Put(ctx, "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("pixels"), 6); err != nil {
		t.Fatal(err)
	}
	f.set(func(f *mediaFakeGCS) { f.refuse = "token-1" })
	body, _, _, err := g.Get(ctx, "apps/bakery/a.jpg")
	if err != nil {
		t.Fatalf("a read after its token was refused: %v", err)
	}
	body.Close()
	if n := f.tokensGiven(); n != 2 {
		t.Errorf("%d tokens, want a second", n)
	}
	// A write's refusal is said, without the token, and the next write
	// fetches another.
	f.set(func(f *mediaFakeGCS) { f.refuse = "token-2" })
	err = g.Put(ctx, "apps/bakery/b.jpg", "image/jpeg", strings.NewReader("pixels"), 6)
	if err == nil || !strings.Contains(err.Error(), "401 Invalid Credentials") || strings.Contains(err.Error(), "token-2") {
		t.Errorf("the refused write: %v", err)
	}
	if err := g.Put(ctx, "apps/bakery/b.jpg", "image/jpeg", strings.NewReader("pixels"), 6); err != nil || f.tokensGiven() != 3 {
		t.Errorf("the next write: %v, %d tokens", err, f.tokensGiven())
	}
}

func TestGCSBlobsTrustOnlyTheMetadataServer(t *testing.T) {
	f := newMediaFakeGCS(t)
	now := time.Now()
	f.set(func(f *mediaFakeGCS) { f.noFlavor = true })
	if err := f.blobs(&now).Put(context.Background(), "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("x"), 1); err == nil {
		t.Error("a token was taken from something that is not the metadata server")
	}
	if seen := f.requests(); len(seen) != 0 {
		t.Errorf("storage was called: %v", seen)
	}
	// And a metadata server that does not answer is said.
	g := f.blobs(&now)
	g.MetadataURL = "http://127.0.0.1:1"
	if err := g.Put(context.Background(), "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("x"), 1); err == nil ||
		!strings.Contains(err.Error(), "metadata server") {
		t.Errorf("no metadata server: %v", err)
	}
}

func TestTheKitServesItsUploadsFromCloudStorage(t *testing.T) {
	f := newMediaFakeGCS(t)
	k := newMediaTestKit(t, nil)
	srv := New(Config{PublicURL: mediaTestPublicURL, KeySecret: k.secret, Now: func() time.Time { return k.now }}, Deps{
		Apps:  mediaTestApps{"bakery": {Slug: "bakery", Origins: []string{mediaBakeryOrigin}}},
		Quota: k.quota,
		Media: k.store,
		Blobs: f.blobs(&k.now),
	})
	mux := http.NewServeMux()
	srv.mountMedia(mux)
	k.h = mux

	up := k.uploaded("bakery", mediaBakeryOrigin, mediaJPEG(t, mediaHalves(20, 10, mediaRed, mediaBlue)))
	object := "apps/bakery/" + up.URL[strings.LastIndex(up.URL, "/")+1:]
	if o, ok := f.object(object); !ok || o.contentType != "image/jpeg" || int64(len(o.data)) != up.Bytes {
		t.Fatalf("the bucket has no %s as uploaded (%v)", object, ok)
	}
	rec := k.get(up.URL)
	if rec.Code != http.StatusOK || int64(rec.Body.Len()) != up.Bytes || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("GET: %d, %d bytes, %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Type"))
	}
}

func TestDeleteLeavesNoVersionBehind(t *testing.T) {
	ctx := context.Background()
	f := newMediaFakeGCS(t)
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	g := f.blobs(&now)
	for _, name := range []string{"apps/bakery/a.jpg", "apps/bakery/a.jpg2", "apps/bakery/b.jpg"} {
		if err := g.Put(ctx, name, "image/jpeg", strings.NewReader("pixels"), 6); err != nil {
			t.Fatal(err)
		}
	}
	// One put aside earlier, as a versioned bucket keeps it.
	f.set(func(f *mediaFakeGCS) {
		f.versions["apps/bakery/a.jpg"] = append(f.versions["apps/bakery/a.jpg"], "1600")
	})
	for range 2 {
		if err := g.Delete(ctx, "apps/bakery/a.jpg"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := g.Get(ctx, "apps/bakery/a.jpg"); !errors.Is(err, ErrBlobNotFound) {
		t.Errorf("the deleted object: %v", err)
	}
	f.set(func(f *mediaFakeGCS) {
		if left := f.versions["apps/bakery/a.jpg"]; len(left) != 0 {
			t.Errorf("versions left: %v", left)
		}
		if len(f.versions["apps/bakery/a.jpg2"]) != 1 || len(f.versions["apps/bakery/b.jpg"]) != 1 {
			t.Errorf("another object went with it: %v", f.versions)
		}
	})
	// A token refused once is fetched again; a refusal that stays is told.
	f.set(func(f *mediaFakeGCS) { f.refuse = "token-1" })
	if err := g.Delete(ctx, "apps/bakery/b.jpg"); err != nil {
		t.Fatal(err)
	}
	f.storage.Close()
	if err := g.Delete(ctx, "apps/bakery/a.jpg2"); err == nil {
		t.Error("a delete Cloud Storage never heard was said to be done")
	}
}

func TestDirBlobsDelete(t *testing.T) {
	ctx := context.Background()
	b := NewDirBlobs(filepath.Join(t.TempDir(), "blobs"))
	if err := b.Delete(ctx, "apps/bakery/a.jpg"); err != nil {
		t.Errorf("before there is a folder: %v", err)
	}
	if err := b.Put(ctx, "apps/bakery/a.jpg", "image/jpeg", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := b.Delete(ctx, "apps/bakery/a.jpg"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := b.Get(ctx, "apps/bakery/a.jpg"); !errors.Is(err, ErrBlobNotFound) {
		t.Errorf("the deleted object: %v", err)
	}
	if err := b.Delete(ctx, "../a.jpg"); err == nil {
		t.Error("a name outside the folder was taken")
	}
}
