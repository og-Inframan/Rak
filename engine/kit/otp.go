package kit

import (
	"math"
	"net/http"
	"strconv"
	"strings"
)

// otpSend is POST /api/auth/otp/send {"phone"}: the kit sends a 6-digit code
// to the phone by SMS. It answers the kit's {"sent": true, "expires_in",
// "resend_after"}, or the kit's refusal (bad_phone, too_many with
// retry_after, sms_failed, quota_reached) as it came.
func (k *Kit) otpSend(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Phone string `json:"phone"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Phone) == "" {
		writeError(w, http.StatusBadRequest, "bad_phone", "Enter your mobile number.")
		return
	}
	if !k.configured() {
		notConfigured(w)
		return
	}
	if ok, wait := k.sends.allow(visitor(r)); !ok {
		secs := int(math.Ceil(wait.Seconds()))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":       "Too many codes asked for from here. Try again in " + inWords(secs) + ".",
			"code":        "too_many",
			"retry_after": secs,
		})
		return
	}
	raw, err := k.client.sendOTP(r.Context(), in.Phone, visitor(r))
	if err != nil {
		k.writeKitError(w, "otp/send", err)
		return
	}
	writeJSON(w, http.StatusOK, raw)
}

// otpVerify is POST /api/auth/otp/verify {"phone", "code"}. On the right
// code it signs the person in as the user with that phone, made where there
// is none, and answers {"verified": true, "user"}. A wrong code is the
// kit's {"verified": false, "attempts_left"}, an ended one {"verified":
// false, "expired": true}, both 200.
func (k *Kit) otpVerify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Phone string `json:"phone"`
		Code  string `json:"code"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Phone) == "" || strings.TrimSpace(in.Code) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "Enter your mobile number and the code sent to it.")
		return
	}
	if !k.configured() {
		notConfigured(w)
		return
	}
	res, err := k.client.verifyOTP(r.Context(), in.Phone, strings.TrimSpace(in.Code))
	if err != nil {
		k.writeKitError(w, "otp/verify", err)
		return
	}
	if !res.Verified {
		writeJSON(w, http.StatusOK, res)
		return
	}
	if res.Phone == "" {
		k.writeKitError(w, "otp/verify", errKitUnavailable)
		return
	}
	var current *User
	if u, ok, err := k.sessionUser(r); err == nil && ok {
		current = &u
	}
	u, err := k.signInPhone(r.Context(), current, res.Phone)
	if err == nil {
		err = k.startSession(w, r, u)
	}
	if err != nil {
		k.log.Error("kit: could not sign in a phone user", "error", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Your number is confirmed, but signing in did not work. Try again in a minute.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"verified": true, "user": u})
}

// inWords is a wait of secs seconds as a person says it.
func inWords(secs int) string {
	switch {
	case secs <= 1:
		return "a second"
	case secs < 60:
		return strconv.Itoa(secs) + " seconds"
	case secs < 120:
		return "a minute"
	default:
		return strconv.Itoa((secs+59)/60) + " minutes"
	}
}
