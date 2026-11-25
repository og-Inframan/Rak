package kit

import "net/http"

// One-time codes by SMS, through Fast2SMS (track K2, docs/plans/kit.md).

// OTPStore keeps the code sent to a phone for an app, hashed, with its
// expiry and the tries at it.
type OTPStore interface {
	// TODO(K2)
}

// SMSSender sends a one-time code to an Indian mobile number (10 digits).
type SMSSender interface {
	SendOTP(r *http.Request, phone, code string) error
}

func (s *Server) mountOTP(mux *http.ServeMux) {
	// TODO(K2): POST /v1/otp/send, POST /v1/otp/verify.
}
