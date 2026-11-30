package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
)

// TestToolsServeTheEngineItself: GET /v1/binary is this executable,
// gzipped, its SHA-256 said, and read a range at a time as .rak/engine.sh
// (through rak_engine_binary) reads it.
func TestToolsServeTheEngineItself(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	a := callTools(t, &logs, "GET", "/v1/binary", "")
	if a.status != 200 || a.header.Get("Content-Type") != "application/gzip" {
		t.Fatalf("/v1/binary: %d %v", a.status, a.header)
	}
	sum := sha256.Sum256(a.body)
	if got := a.header.Get("X-Engine-Sha256"); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("X-Engine-Sha256 is %q, the gzip's is %x", got, sum)
	}
	zr, err := gzip.NewReader(bytes.NewReader(a.body))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(zr)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("the gzip is not this executable: %v (%d of %d bytes)", err, len(got), len(want))
	}

	// A range of it, as a chunk is read.
	h := toolsHandler(slog.New(slog.NewJSONHandler(io.Discard, nil)))
	r := httptest.NewRequest("GET", "/v1/binary", nil)
	r.Header.Set("Range", "bytes=10-19")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), a.body[10:20]) {
		t.Fatalf("a range: %d %q", w.Code, w.Body.Bytes())
	}
	if cr := w.Header().Get("Content-Range"); cr != "bytes 10-19/"+strconv.Itoa(len(a.body)) {
		t.Fatalf("Content-Range: %q", cr)
	}
	if a := callTools(t, &logs, "POST", "/v1/binary", ""); a.status != 405 {
		t.Fatalf("POST /v1/binary: %d", a.status)
	}
}
