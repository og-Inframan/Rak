package kit

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// One-time codes by SMS, through Fast2SMS (track K2, docs/plans/kit.md).
//
// A send makes a 6-digit code, keeps its HMAC (never the code) for the app
// and the phone, and has Fast2SMS text it. A verify spends one of the code's
// tries; the right code is used up at once, and so is one whose tries ran out.
// A new send to the same phone, by the same app, replaces the code before it.
//
// What the app's plan says of phone codes holds first (billing.go): a test
// number of the app's is texted nothing on any plan, and its code is the one
// its owner set; any other number is texted only on a plan with phone codes,
// while the owner has credits, and each code texted is charged to the owner.

const (
	// otpLifetime is how long a code may be used after it is sent.
	otpLifetime = 5 * time.Minute
	// otpMaxTries is how many times a code may be tried, the right try among
	// them.
	otpMaxTries = 5
	// otpResendAfter is the least time between two sends to one phone.
	otpResendAfter = 30 * time.Second
	// otpPhoneHourly is the most sends an hour to one phone, whichever app
	// asks. otpAddressHourly is the most an hour an app's one visitor may
	// ask for (or, where the app names none, its one caller's address).
	otpPhoneHourly   = 5
	otpAddressHourly = 20
	// testWrongTries is how many wrong codes a test number may be given in
	// testLockout: its code is fixed, and no send replaces it, so the tries
	// are held to a window instead of to a code.
	testWrongTries = 5
	testLockout    = 15 * time.Minute
)

// OTPCode is a code as the kit keeps it: the app's, for one phone, hashed.
type OTPCode struct {
	// ID is the code's own (a UUID): what a paid plan's charge for texting
	// it is made once for.
	ID string
	// Slug is the app's.
	Slug string
	// Phone is "+91" and the 10 digits.
	Phone string
	// Hash is codeHash of the code; the code itself is kept nowhere.
	Hash []byte
	// Sent is when it was made, Expires when it stops working.
	Sent, Expires time.Time
}

// OTPTry is what a try at a code came to: verified, or a wrong code with the
// tries it has left, or no code to try (none sent, expired, used, or its
// tries spent).
type OTPTry struct {
	Verified     bool
	Expired      bool
	AttemptsLeft int
}

// OTPStore keeps the code sent to a phone for an app, hashed, with its
// expiry and the tries at it. One code an app and phone: Put replaces the one
// before it, its tries with it. Try spends a try, and must be atomic, so two
// tries at once never count as one.
type OTPStore interface {
	// Put keeps code, replacing any code the app's phone had.
	Put(ctx context.Context, code OTPCode) error
	// Try compares hash with the app's phone's code at now, in constant
	// time, and spends a try: the code is used up if it matches or if it was
	// the last try; it is Expired if there is no code to try. maxTries is how
	// many tries a code has.
	Try(ctx context.Context, slug, phone string, hash []byte, now time.Time, maxTries int) (OTPTry, error)
}

// SMSSender sends a one-time code to an Indian mobile number: phone is its
// 10 digits, code the 6 the person types back. An error is the provider's
// refusal or its silence, and says neither the code nor any key.
type SMSSender interface {
	SendOTP(ctx context.Context, phone, code string) error
}

func (s *Server) mountOTP(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/otp/send", s.sendOTP)
	mux.HandleFunc("POST /v1/otp/verify", s.verifyOTP)
}

// sendOTP is POST /v1/otp/send, {"phone", "visitor"}.
func (s *Server) sendOTP(w http.ResponseWriter, r *http.Request) {
	app, ok := s.appOfRequest(w, r)
	if !ok {
		return
	}
	if s.otp == nil || s.sms == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Sign-in by text message is not set up on RAK Kit yet.")
		return
	}
	var req struct {
		Phone string `json:"phone"`
		// Visitor is the address of the person the app asks for, as the
		// app's own backend read it: every app's backend reaches the kit
		// from its cluster's one outbound address, so that address alone
		// would hold every app's visitors to one limit.
		Visitor string `json:"visitor"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	digits, ok := normalizePhone(req.Phone)
	if !ok {
		writeBadPhone(w)
		return
	}
	phone := "+91" + digits

	visitor, ok := visitorAddress(req.Visitor)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "visitor must be an IP address: the address of the person asking, as the app read it.")
		return
	}
	if visitor == "" {
		visitor = callerAddress(r)
	}

	// A test number is texted nothing, on any plan, and charged nothing:
	// its code is the one its owner set. The app is answered as a code sent
	// is, so its sign-in goes on to the code.
	if _, isTest, ok := s.testNumberOf(w, r, app, digits); !ok {
		return
	} else if isTest {
		writeSent(w)
		return
	}
	if app.PlanError != nil {
		s.log.Error("kit: an app's plan could not be read", "app", app.Slug, "error", app.PlanError.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not send a code just now. Try again in a moment.")
		return
	}
	if !app.Plan.PhoneCodes {
		writeError(w, http.StatusForbidden, "phone_codes_not_on_plan",
			"Phone codes are not on this app's plan. Sign in with Google.")
		return
	}
	// A code texted is charged to the owner, so none is texted while they
	// have nothing left. Refused here, it counts against no limit or quota.
	if s.billing == nil {
		s.log.Error("kit: a paid plan's code cannot be charged: the kit has no billing", "app", app.Slug)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not send a code just now. Try again in a moment.")
		return
	}
	period, err := s.billing.CurrentPeriod(r.Context(), app.Owner, s.cfg.Now())
	if err != nil {
		s.log.Error("kit: the credits of an app's owner could not be read", "app", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not send a code just now. Try again in a moment.")
		return
	}
	if period.BalanceMilli() <= 0 {
		writeError(w, http.StatusForbidden, "owner_out_of_credits",
			"Sign-in codes are paused until this app's owner has credits again.")
		return
	}

	// A phone's limits hold whichever app asks: an app's key is
	// publishable, so a limit an app's alone would let anyone with the keys
	// of many apps text one phone over and over. A visitor's is the app's:
	// the address is the app's word, and what it says can spend only its
	// own allowance (its daily quota holds that).
	rules := []limitRule{
		{key: "otp-send-30s:" + phone, max: 1, window: otpResendAfter, why: "A code was just sent to this number."},
		{key: "otp-send-hour:" + phone, max: otpPhoneHourly, window: time.Hour, why: "This number has been sent as many codes as it may be in an hour."},
		{key: "otp-send-visitor:" + app.Slug + ":" + visitor, max: otpAddressHourly, window: time.Hour, why: "This address has asked for as many codes as it may in an hour."},
	}
	allowed, wait, refusing, undo, err := s.limits.AllowAll(r.Context(), rules, s.cfg.Now())
	if err != nil {
		s.log.Error("kit: the one-time codes' limits could not be read", "app", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not send a code just now. Try again in a moment.")
		return
	}
	if !allowed {
		writeRetryAfter(w, "too_many", rules[refusing].why+" Another can be sent in "+waitWords(wait)+".", wait)
		return
	}

	now := s.cfg.Now()
	taken, err := s.quota.Take(r.Context(), app.Slug, KindOTP, 1, s.cfg.Quotas.OTPs, now)
	if err != nil {
		undo()
		s.log.Error("kit: the one-time codes' quota could not be read", "app", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not send a code just now. Try again in a moment.")
		return
	}
	if !taken {
		// A send the quota refuses sends nothing, so it counts against no
		// limit either.
		undo()
		until := nextUTCDay(now).Sub(now)
		writeRetryAfter(w, "quota_reached", fmt.Sprintf(
			"This app has sent the %d one-time codes it may send in a day. More can be sent from midnight UTC (5:30 AM in India), in %s.",
			s.cfg.Quotas.OTPs, waitWords(until)), until)
		return
	}

	// From here a send that texts nothing counts against no limit; the quota
	// is spent, as Quota has no way to give it back.
	code, err := newOTPCode()
	if err != nil {
		undo()
		s.log.Error("kit: a one-time code could not be made", "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal", "RAK could not make a code just now. Try again in a moment.")
		return
	}
	codeID, err := newCodeID()
	if err != nil {
		undo()
		s.log.Error("kit: a one-time code's ID could not be made", "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal", "RAK could not make a code just now. Try again in a moment.")
		return
	}
	if err := s.otp.Put(r.Context(), OTPCode{
		ID: codeID, Slug: app.Slug, Phone: phone, Hash: codeHash(s.cfg.KeySecret, app.Slug, phone, code),
		Sent: now, Expires: now.Add(otpLifetime),
	}); err != nil {
		undo()
		s.log.Error("kit: a one-time code could not be kept", "app", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not send a code just now. Try again in a moment.")
		return
	}
	// The text goes out even if the caller stops waiting: the code is kept,
	// the quota counted, and the person may still be given it. The sender
	// holds itself to a time. A send Fast2SMS refused, or did not answer, still
	// counts against the limits: it may have been sent, and a failing provider
	// is not asked again and again.
	if err := s.sms.SendOTP(context.WithoutCancel(r.Context()), digits, code); err != nil {
		s.log.Warn("kit: a one-time code was not sent", "app", app.Slug, "phone", maskPhone(phone), "error", err.Error())
		writeError(w, http.StatusBadGateway, "sms_failed", "The text message could not be sent just now. Try again in a moment.")
		return
	}
	// The code is texted, so it is charged: once, for its row, whether or
	// not the caller still waits. A charge that could not be kept is logged
	// with the code's ID, and the person still has their code.
	charge := s.smsCharge(app, codeID)
	cctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	_, _, err = s.billing.Charge(cctx, charge, s.cfg.Now())
	cancel()
	if err != nil {
		s.log.Error("kit: a code texted could not be charged", "app", app.Slug, "owner", app.Owner,
			"ref", string(charge.Ref), "ref_id", charge.RefID, "milli", charge.Milli, "error", err.Error())
	}
	writeSent(w)
}

// writeSent is a send's answer: the code is on its way, works for five
// minutes, and another may be asked for in 30 seconds.
func writeSent(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{
		"sent":         true,
		"expires_in":   int(otpLifetime / time.Second),
		"resend_after": int(otpResendAfter / time.Second),
	})
}

// testNumberOf is the app's test number for the phone's 10 digits; isTest
// false where it has none, and ok false once a store that could not be read
// is answered.
func (s *Server) testNumberOf(w http.ResponseWriter, r *http.Request, app App, digits string) (n TestNumber, isTest, ok bool) {
	if s.testNumbers == nil {
		return TestNumber{}, false, true
	}
	n, isTest, err := s.testNumbers.TestNumber(r.Context(), app.Slug, digits)
	if err != nil {
		s.log.Error("kit: an app's test numbers could not be read", "app", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not read this app's sign-in settings just now. Try again in a moment.")
		return TestNumber{}, false, false
	}
	return n, isTest, true
}

// verifyOTP is POST /v1/otp/verify, {"phone", "code"}.
func (s *Server) verifyOTP(w http.ResponseWriter, r *http.Request) {
	app, ok := s.appOfRequest(w, r)
	if !ok {
		return
	}
	if s.otp == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Sign-in by text message is not set up on RAK Kit yet.")
		return
	}
	var req struct {
		Phone string `json:"phone"`
		Code  string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	digits, ok := normalizePhone(req.Phone)
	if !ok {
		writeBadPhone(w)
		return
	}
	phone := "+91" + digits
	// Any code is a try, one that is not six digits among them: it is
	// hashed as given and cannot match.
	code := withoutSpaces(req.Code)
	n, isTest, ok := s.testNumberOf(w, r, app, digits)
	if !ok {
		return
	}
	if isTest {
		s.verifyTestNumber(w, r, app, digits, n, code)
		return
	}
	res, err := s.otp.Try(r.Context(), app.Slug, phone, codeHash(s.cfg.KeySecret, app.Slug, phone, code), s.cfg.Now(), otpMaxTries)
	if err != nil {
		s.log.Error("kit: a one-time code could not be checked", "app", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not check the code just now. Try again in a moment.")
		return
	}
	switch {
	case res.Verified:
		writeJSON(w, http.StatusOK, map[string]any{"verified": true, "phone": phone})
	case res.Expired:
		writeJSON(w, http.StatusOK, map[string]any{"verified": false, "expired": true})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"verified": false, "attempts_left": res.AttemptsLeft})
	}
}

// verifyTestNumber is a try at a test number's code: the one its owner set,
// which no send replaces. Its wrong tries are held to the kit's limits
// instead, five in 15 minutes: the sixth waits until the first is 15 minutes
// old. The right code is no wrong try, and is not used up.
func (s *Server) verifyTestNumber(w http.ResponseWriter, r *http.Request, app App, digits string, n TestNumber, code string) {
	phone := "+91" + digits
	key := "otp-test-try:" + app.Slug + ":" + phone
	rules := []limitRule{{key: key, max: testWrongTries, window: testLockout,
		why: "This number has been given too many wrong codes."}}
	allowed, wait, _, undo, err := s.limits.AllowAll(r.Context(), rules, s.cfg.Now())
	if err != nil {
		s.log.Error("kit: a test number's tries could not be read", "app", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not check the code just now. Try again in a moment.")
		return
	}
	if !allowed {
		writeRetryAfter(w, "too_many", rules[0].why+" It can be tried again in "+waitWords(wait)+".", wait)
		return
	}
	if testCodeMatches(s.cfg.KeySecret, app.Slug, digits, n, code) {
		undo()
		writeJSON(w, http.StatusOK, map[string]any{"verified": true, "phone": phone})
		return
	}
	tried, err := s.limits.Tries(r.Context(), key, testLockout, s.cfg.Now())
	if err != nil {
		s.log.Error("kit: a test number's tries could not be read", "app", app.Slug, "error", err.Error())
		tried = testWrongTries
	}
	writeJSON(w, http.StatusOK, map[string]any{"verified": false, "attempts_left": max(testWrongTries-tried, 0)})
}

func writeBadPhone(w http.ResponseWriter) {
	writeError(w, http.StatusBadRequest, "bad_phone",
		"That is not an Indian mobile number: 10 digits starting with 6, 7, 8 or 9, with or without +91 or a 0 before them.")
}

// writeRetryAfter is a 429 that says, in retry_after and Retry-After, how
// many seconds until a try may pass.
func writeRetryAfter(w http.ResponseWriter, code, message string, wait time.Duration) {
	secs := ceilSeconds(wait)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": message, "code": code, "retry_after": secs})
}

// normalizePhone is an Indian mobile number's 10 digits: spaces taken off,
// then a leading +91, or a 91 before 10 digits, or a 0 before 10 digits; ok
// false for anything but 10 digits starting 6 to 9.
func normalizePhone(raw string) (digits string, ok bool) {
	s := withoutSpaces(raw)
	switch {
	case strings.HasPrefix(s, "+91"):
		s = s[3:]
	case len(s) == 12 && strings.HasPrefix(s, "91"):
		s = s[2:]
	case len(s) == 11 && strings.HasPrefix(s, "0"):
		s = s[1:]
	}
	if len(s) != 10 || s[0] < '6' || s[0] > '9' {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	return s, true
}

func withoutSpaces(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// newOTPCode is six random digits, from crypto/rand.
func newOTPCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// codeHash is what is kept of a code: HMAC-SHA256 under the kit's key
// secret of the app, the phone and the code, so a copy of the table opens no
// code without the secret, and a code hashed for one app or phone matches no
// other's.
func codeHash(secret []byte, slug, phone, code string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak-kit-otp\x00" + slug + "\x00" + phone + "\x00" + code))
	return m.Sum(nil)
}

// judgeTry is a try at a code as a store has it, the same in every store:
// what to answer, and what becomes of the code.
func judgeTry(stored []byte, expires time.Time, attempts int, try []byte, now time.Time, maxTries int) (OTPTry, otpAfter) {
	if !now.Before(expires) || attempts >= maxTries {
		return OTPTry{Expired: true}, dropCode
	}
	if hmac.Equal(stored, try) {
		return OTPTry{Verified: true}, dropCode
	}
	left := maxTries - attempts - 1
	if left <= 0 {
		return OTPTry{AttemptsLeft: 0}, dropCode
	}
	return OTPTry{AttemptsLeft: left}, countTry
}

// otpAfter is what a try leaves of a code.
type otpAfter int

const (
	// dropCode: the code is used up, or no longer works.
	dropCode otpAfter = iota
	// countTry: the code stands, one try fewer.
	countTry
)

// visitorAddress is the visitor an app named, written as netip writes it,
// "" for none; false for one that is no IP address.
func visitorAddress(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", true
	}
	addr, err := netip.ParseAddr(v)
	if err != nil {
		return "", false
	}
	return addr.Unmap().String(), true
}

// callerAddress is who asks: the last X-Forwarded-For entry, the one the
// platform's own ingress appended, else the connection's address.
func callerAddress(r *http.Request) string {
	if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
		entries := strings.Split(values[len(values)-1], ",")
		if last := strings.TrimSpace(entries[len(entries)-1]); last != "" {
			return last
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// maskPhone is a phone as a log may say it: its last four digits.
func maskPhone(phone string) string {
	if len(phone) < 4 {
		return "****"
	}
	return "+91******" + phone[len(phone)-4:]
}

func nextUTCDay(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

func ceilSeconds(d time.Duration) int {
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return secs
}

// waitWords is a wait as a person reads it, rounded up: "30 seconds",
// "58 minutes", "3 hours and 5 minutes".
func waitWords(d time.Duration) string {
	secs := ceilSeconds(d)
	if secs < 60 {
		return plural(secs, "second")
	}
	mins := (secs + 59) / 60
	if mins < 60 {
		return plural(mins, "minute")
	}
	h, m := mins/60, mins%60
	if m == 0 {
		return plural(h, "hour")
	}
	return plural(h, "hour") + " and " + plural(m, "minute")
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// limitRule is one limit a try is held to: at most max tries of key a
// window. why is what a person is told when it refuses.
type limitRule struct {
	key    string
	max    int
	window time.Duration
	why    string
}

// allowAll is limiter.allow for several limits at once: a try is recorded
// against every rule's key only if each is within its max, so a try one
// limit refuses counts against none. wait is the longest a refusing rule asks
// for, refusing that rule's index. undo takes the recorded tries back, for a
// try refused after the limits (the quota).
func (l *limiter) allowAll(rules []limitRule) (ok bool, wait time.Duration, refusing int, undo func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	refusing = -1
	for i, rule := range rules {
		kept := l.hit[rule.key][:0]
		for _, t := range l.hit[rule.key] {
			if now.Sub(t) < rule.window {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.hit, rule.key)
		} else {
			l.hit[rule.key] = kept
		}
		if len(kept) >= rule.max {
			if w := rule.window - now.Sub(kept[0]); refusing < 0 || w > wait {
				wait, refusing = w, i
			}
		}
	}
	if refusing >= 0 {
		return false, wait, refusing, func() {}
	}
	for _, rule := range rules {
		l.hit[rule.key] = append(l.hit[rule.key], now)
	}
	return true, 0, -1, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, rule := range rules {
			hits := l.hit[rule.key]
			for i := len(hits) - 1; i >= 0; i-- {
				if hits[i].Equal(now) {
					hits = append(hits[:i], hits[i+1:]...)
					break
				}
			}
			if len(hits) == 0 {
				delete(l.hit, rule.key)
			} else {
				l.hit[rule.key] = hits
			}
		}
	}
}

// TestCodeHash is what is kept of a test number's fixed code
// (store.TestNumber.CodeHash): as codeHash, under its own label, so a test
// code's hash matches no sent code's. RAK's api keeps it as the owner sets
// the code; the kit compares a try against it (docs/plans/plans-and-credits.md,
// Kit).
func TestCodeHash(secret []byte, slug, phone, code string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak-kit-test-number\x00" + slug + "\x00" + phone + "\x00" + code))
	return m.Sum(nil)
}

// NormalizePhone is normalizePhone for RAK's api, which keeps test numbers as
// the kit reads them.
func NormalizePhone(raw string) (digits string, ok bool) { return normalizePhone(raw) }
