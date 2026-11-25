package rakkit

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"time"
)

const (
	// sessionCookie holds a session's token. __Host- keeps it to the app's
	// own host: no other app under the same domain can set or read it.
	sessionCookie = "__Host-rak_session"
	// sessionTTL is how long a session lasts from sign-in.
	sessionTTL = 30 * 24 * time.Hour
)

// randomToken is 32 random bytes, base64url: 43 characters.
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("rakkit: no randomness: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// tokenHash is what a session is kept under: the token's SHA-256, so the
// sessions table alone signs no one in.
func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// sessionToken is r's session cookie's token, "" where it has none that
// could be one.
func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) != 43 {
		return ""
	}
	if _, err := base64.RawURLEncoding.DecodeString(c.Value); err != nil {
		return ""
	}
	return c.Value
}

// sessionUser is the user of r's session, while it lasts.
func (k *kit) sessionUser(r *http.Request) (User, bool, error) {
	token := sessionToken(r)
	if token == "" {
		return User{}, false, nil
	}
	return k.userOfSession(r.Context(), tokenHash(token))
}

// startSession signs u in on w: a new session, and its cookie. The session
// r had, if any, ends, so a sign-in never keeps a token from before it.
func (k *kit) startSession(w http.ResponseWriter, r *http.Request, u User) error {
	if old := sessionToken(r); old != "" {
		if err := k.endSession(r.Context(), tokenHash(old)); err != nil {
			return err
		}
	}
	token := randomToken()
	expires := k.now().Add(sessionTTL)
	if err := k.newSession(r.Context(), u.ID, tokenHash(token), expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(sessionTTL / time.Second),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// clearCookie tells the browser to forget the cookie name.
func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// me is GET /api/auth/me: the signed-in user, or 401 signed_out.
func (k *kit) me(w http.ResponseWriter, r *http.Request) {
	u, ok, err := k.sessionUser(r)
	if err != nil {
		k.log.Warn("rakkit: could not read the session", "error", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Sign-in is not available right now. Try again in a minute.")
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "signed_out", "You are not signed in.")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// logout is POST /api/auth/logout: the session ends and its cookie goes.
// It answers 204 whether or not there was one.
func (k *kit) logout(w http.ResponseWriter, r *http.Request) {
	if token := sessionToken(r); token != "" {
		if err := k.endSession(r.Context(), tokenHash(token)); err != nil {
			k.log.Warn("rakkit: could not end a session", "error", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable", "Signing out did not work. Try again in a minute.")
			return
		}
	}
	clearCookie(w, sessionCookie)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
