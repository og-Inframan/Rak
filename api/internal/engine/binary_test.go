package engine

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestTheBinaryIsReadARangeAtATime: Binary reads the tools' GET /v1/binary a
// range at a time, as rak_engine_binary hands it on, and past the end reads
// nothing; every chunk says the whole's length and its SHA-256.
func TestTheBinaryIsReadARangeAtATime(t *testing.T) {
	whole := bytes.Repeat([]byte("0123456789"), 1000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/binary" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Engine-Sha256", "abc")
		http.ServeContent(w, r, "rak-engine.gz", time.Unix(0, 0), bytes.NewReader(whole))
	}))
	defer srv.Close()
	tools, err := NewTools(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for off := int64(0); ; {
		c, err := tools.Binary(context.Background(), off, 4096)
		if err != nil {
			t.Fatal(err)
		}
		if c.Total != int64(len(whole)) || c.SHA256 != "abc" {
			t.Fatalf("a chunk says %d bytes, %q", c.Total, c.SHA256)
		}
		if len(c.Data) == 0 {
			break
		}
		got = append(got, c.Data...)
		off += int64(len(c.Data))
	}
	if !bytes.Equal(got, whole) {
		t.Fatalf("read %d bytes of %d", len(got), len(whole))
	}
	if _, err := tools.Binary(context.Background(), -1, 10); err == nil {
		t.Fatal("a range before the start was asked")
	}
}
