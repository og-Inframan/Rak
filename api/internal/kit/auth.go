package kit

import (
	"context"
	"net/http"
)

// Google sign-in, through RAK's own Google client (track K1, docs/plans/kit.md).

// AuthStore keeps a sign-in between its steps: the pending one (the app, its
// return_to, its state and its PKCE challenge) by the kit's own state, and
// the one-time code the app exchanges for who signed in.
type AuthStore interface {
	// TODO(K1): the methods the sign-in needs, a Postgres one and a memory one.
}

func (s *Server) mountAuth(mux *http.ServeMux) {
	// TODO(K1): GET /v1/auth/google/start, GET /v1/auth/google/callback,
	// POST /v1/auth/google/exchange.
	_ = context.Background
}
