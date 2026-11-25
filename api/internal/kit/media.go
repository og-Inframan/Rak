package kit

import (
	"context"
	"io"
	"net/http"
)

// Image uploads (track K3, docs/plans/kit.md).

// MediaStore keeps each upload's record (the app, its object, its size) and
// the upload tickets an app's backend asks for.
type MediaStore interface {
	// TODO(K3)
}

// Blobs is where an upload's bytes are kept: a Cloud Storage bucket, or a
// folder in tests.
type Blobs interface {
	Put(ctx context.Context, name, contentType string, body io.Reader, size int64) error
	Get(ctx context.Context, name string) (io.ReadCloser, string, int64, error)
}

func (s *Server) mountMedia(mux *http.ServeMux) {
	// TODO(K3): POST /v1/media/tickets, POST /v1/media, GET /media/{slug}/{file}.
}
