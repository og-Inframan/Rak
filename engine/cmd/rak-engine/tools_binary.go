package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"
)

// GET /v1/binary is this rak-engine itself, gzipped: how a builder's or a
// checker's run gets the engine to run its app on (the template's
// .rak/engine.sh, through RAK's MCP server's rak_engine_binary, which reads
// it a range at a time). The tools service runs the engine of RAK's release,
// which an app's own image is made FROM, so the engine a run boots is the
// one its app would be released on (or a newer one, while an app's image is
// pinned to an older digest). The gzip is made once, as it is first asked
// for, and kept: about 11 MB of a 31 MB binary. X-Engine-Sha256 is the
// gzip's SHA-256, which the script checks the whole of once it is read.

// binaryGzip is the gzip of this executable, made once.
var binaryGzip = struct {
	once sync.Once
	data []byte
	sum  string
	at   time.Time
	err  error
}{}

// executablePath is this executable's path; tests replace it.
var executablePath = os.Executable

// engineBinary is the gzip of this executable and its SHA-256, made once.
func engineBinary() ([]byte, string, time.Time, error) {
	binaryGzip.once.Do(func() {
		path, err := executablePath()
		if err != nil {
			binaryGzip.err = err
			return
		}
		f, err := os.Open(path)
		if err != nil {
			binaryGzip.err = err
			return
		}
		defer f.Close()
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if _, err := io.Copy(zw, f); err != nil {
			binaryGzip.err = err
			return
		}
		if err := zw.Close(); err != nil {
			binaryGzip.err = err
			return
		}
		sum := sha256.Sum256(buf.Bytes())
		binaryGzip.data, binaryGzip.sum, binaryGzip.at = buf.Bytes(), hex.EncodeToString(sum[:]), time.Now()
	})
	return binaryGzip.data, binaryGzip.sum, binaryGzip.at, binaryGzip.err
}

// serveBinary answers GET /v1/binary: the gzip whole, or the range asked
// (http.ServeContent's Range, which says the whole's length in its
// Content-Range).
func serveBinary(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
	data, sum, at, err := engineBinary()
	if err != nil {
		log.Error("rak-engine tools: its own executable could not be read", "error", err.Error())
		writeError(w, http.StatusInternalServerError, "The engine's binary could not be read.")
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Engine-Sha256", sum)
	http.ServeContent(w, r, "rak-engine.gz", at, bytes.NewReader(data))
}
