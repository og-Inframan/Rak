package rakkit

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// googleCookie holds a Google sign-in under way: its state, its PKCE
// verifier and where to go after, for 10 minutes.
const (
	googleCookie = "__Host-rak_google"
	googleTTL    = 10 * time.Minute
	// signInErrorCookie holds, for a minute, the kit's words for a sign-in
	// that failed (?error=server_error&error_description=…), for
	// GoogleButton to show. It is the one cookie the frontend reads.
	signInErrorCookie = "__Host-rak_signin_error"
)

type googleAttempt struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
	Next     string `json:"n"`
}

// googleStart is GET /api/auth/google/start?next=/path: it keeps a state and
// a PKCE verifier in a short cookie and sends the browser to the kit, which
// sends it to Google and back to /api/auth/google/callback.
func (k *kit) googleStart(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	if !k.configured() {
		k.log.Warn("rakkit: Google sign-in asked for, but RAK_KIT_URL or RAK_KIT_KEY is not set")
		redirect(w, withQuery(next, "signin_error", "unavailable"))
		return
	}
	origin := k.appOrigin(r)
	if origin == "" {
		k.log.Warn("rakkit: the app's own address is not known; set APP_PUBLIC_URL, or have nginx pass X-Forwarded-Host")
		redirect(w, withQuery(next, "signin_error", "unavailable"))
		return
	}
	att := googleAttempt{State: randomToken(), Verifier: randomToken(), Next: next}
	raw, _ := json.Marshal(att)
	http.SetCookie(w, &http.Cookie{
		Name:     googleCookie,
		Value:    base64.RawURLEncoding.EncodeToString(raw),
		Path:     "/",
		MaxAge:   int(googleTTL / time.Second),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	q := url.Values{
		"key":            {k.cfg.Key},
		"return_to":      {origin + "/api/auth/google/callback"},
		"state":          {att.State},
		"code_challenge": {challengeOf(att.Verifier)},
	}
	redirect(w, k.cfg.KitURL+"/v1/auth/google/start?"+q.Encode())
}

// googleCallback is GET /api/auth/google/callback, where the kit sends the
// browser back with ?code and ?state (or ?error): it checks the state,
// exchanges the code with the verifier, signs the person in and sends the
// browser to where the sign-in began. Anything that goes wrong goes there
// too, with ?signin_error=cancelled, expired or failed; where the kit gave
// words for the failure (?error=server_error&error_description=…), they go
// with it in a cookie for GoogleButton to show.
func (k *kit) googleCallback(w http.ResponseWriter, r *http.Request) {
	att, ok := readAttempt(r)
	clearCookie(w, googleCookie)
	if !ok {
		redirect(w, withQuery("/", "signin_error", "expired"))
		return
	}
	next := safeNext(att.Next)
	fail := func(code string) { redirect(w, withQuery(next, "signin_error", code)) }
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(att.State)) != 1 {
		k.log.Warn("rakkit: a Google sign-in came back with a state that is not its own")
		fail("failed")
		return
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			fail("cancelled")
			return
		}
		words := plainWords(q.Get("error_description"))
		k.log.Warn("rakkit: Google sign-in came back with an error", "error", e, "description", words)
		if words != "" {
			// The kit's words, for GoogleButton to show: in a cookie of this
			// host's own, not the URL, so no link can put words of its own
			// there.
			http.SetCookie(w, &http.Cookie{
				Name:     signInErrorCookie,
				Value:    url.QueryEscape(words),
				Path:     "/",
				MaxAge:   60,
				Secure:   true,
				SameSite: http.SameSiteLaxMode,
			})
		}
		fail("failed")
		return
	}
	code := q.Get("code")
	if code == "" || !k.configured() {
		fail("failed")
		return
	}
	id, err := k.client.googleExchange(r.Context(), code, att.Verifier)
	if err != nil {
		k.log.Warn("rakkit: the Google sign-in's exchange failed", "error", err)
		fail("failed")
		return
	}
	var current *User
	if u, ok, err := k.sessionUser(r); err == nil && ok {
		current = &u
	}
	u, err := k.signInGoogle(r.Context(), current, id)
	if err == nil {
		err = k.startSession(w, r, u)
	}
	if err != nil {
		k.log.Error("rakkit: could not sign in a Google user", "error", err)
		fail("failed")
		return
	}
	redirect(w, next)
}

// plainWords is s on one line, without control characters, at most 200
// characters.
func plainWords(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > 200 {
		s = strings.TrimSpace(string(r[:200])) + "…"
	}
	return s
}

func readAttempt(r *http.Request) (googleAttempt, bool) {
	var att googleAttempt
	c, err := r.Cookie(googleCookie)
	if err != nil {
		return att, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || json.Unmarshal(raw, &att) != nil || att.State == "" || att.Verifier == "" {
		return att, false
	}
	return att, true
}

// challengeOf is PKCE's S256 challenge of verifier.
func challengeOf(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// safeNext is s where it is a path of this app ("/orders?x=1"), else "/":
// never another site, so a link cannot use sign-in to send a person away.
func safeNext(s string) string {
	if s == "" || len(s) > 2000 || s[0] != '/' || strings.HasPrefix(s, "//") {
		return "/"
	}
	for _, c := range s {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || !strings.HasPrefix(u.Path, "/") ||
		strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	return s
}

// withQuery is the relative URL next with key=value added to its query.
func withQuery(next, key, value string) string {
	u, err := url.Parse(next)
	if err != nil {
		return "/?" + url.Values{key: {value}}.Encode()
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

// redirect sends the browser to location, 302, as it is (http.Redirect
// would clean it).
func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusFound)
}

// appOrigin is the app's own origin: PublicURL, else the X-Forwarded-Proto
// and X-Forwarded-Host the request came with (https where it says no
// scheme, but for a local address), else the request's Host. "" where none
// is an address.
func (k *kit) appOrigin(r *http.Request) string {
	if k.cfg.PublicURL != "" {
		return k.cfg.PublicURL
	}
	host := firstValue(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	proto := strings.ToLower(firstValue(r.Header.Get("X-Forwarded-Proto")))
	if proto != "http" && proto != "https" {
		proto = "https"
		if r.TLS == nil && isLocal(host) {
			proto = "http"
		}
	}
	return originOf(proto + "://" + host)
}

func firstValue(s string) string {
	s, _, _ = strings.Cut(s, ",")
	return strings.TrimSpace(s)
}

// isLocal is whether host (with or without a port) is this machine.
func isLocal(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.Trim(h, "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
