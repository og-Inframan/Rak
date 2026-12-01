package kit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"time"
)

const (
	// SessionCookie holds a session's token. __Host- keeps it to the app's
	// own host: no other app under the same domain can set or read it.
	SessionCookie = "__Host-rak_session"
	// sessionCookie is SessionCookie, as the template's code names it.
	sessionCookie = SessionCookie
	// sessionTTL is how long a session lasts from sign-in.
	sessionTTL = 30 * 24 * time.Hour
)

// randomToken is 32 random bytes, base64url: 43 characters.
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("kit: no randomness: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// tokenHash is what a session is kept under: the token's SHA-256, so the
// sessions table alone signs no one in.
func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// ValidToken is whether s could be a session's token: 43 characters of
// base64url.
func ValidToken(s string) bool {
	if len(s) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil
}

// sessionToken is r's session cookie's token, "" where it has none that
// could be one.
func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil || !ValidToken(c.Value) {
		return ""
	}
	return c.Value
}

// sessionUser is the user of r's session, while it lasts.
func (k *Kit) sessionUser(r *http.Request) (User, bool, error) {
	return k.UserOfToken(r.Context(), sessionToken(r))
}

// startSession signs u in on w: a new session, and its cookie. The session
// r had, if any, ends, so a sign-in never keeps a token from before it.
func (k *Kit) startSession(w http.ResponseWriter, r *http.Request, u User) error {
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

func (k *Kit) newSession(ctx context.Context, userID string, hash []byte, expires time.Time) error {
	if err := k.ensureSchema(ctx); err != nil {
		return err
	}
	return k.store.NewSession(ctx, userID, hash, expires, k.now())
}

func (k *Kit) endSession(ctx context.Context, hash []byte) error {
	if err := k.ensureSchema(ctx); err != nil {
		return err
	}
	return k.store.EndSession(ctx, hash)
}

func (k *Kit) signInGoogle(ctx context.Context, current *User, g googleIdentity) (User, error) {
	if err := k.ensureSchema(ctx); err != nil {
		return User{}, err
	}
	return k.store.SignInGoogle(ctx, current, GoogleIdentity(g))
}

func (k *Kit) signInPhone(ctx context.Context, current *User, phone string) (User, error) {
	if err := k.ensureSchema(ctx); err != nil {
		return User{}, err
	}
	return k.store.SignInPhone(ctx, current, phone)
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
func (k *Kit) me(w http.ResponseWriter, r *http.Request) {
	u, ok, err := k.sessionUser(r)
	if err != nil {
		k.log.Warn("kit: could not read the session", "error", err)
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
func (k *Kit) logout(w http.ResponseWriter, r *http.Request) {
	if token := sessionToken(r); token != "" {
		if err := k.endSession(r.Context(), tokenHash(token)); err != nil {
			k.log.Warn("kit: could not end a session", "error", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable", "Signing out did not work. Try again in a minute.")
			return
		}
	}
	clearCookie(w, sessionCookie)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// answerTicket asks the kit for a ticket and answers it as it came.
func (k *Kit) answerTicket(w http.ResponseWriter, r *http.Request) {
	if !k.configured() {
		notConfigured(w)
		return
	}
	raw, err := k.client.mediaTicket(r.Context())
	if err != nil {
		k.writeKitError(w, "media/tickets", err)
		return
	}
	writeJSON(w, http.StatusOK, raw)
}

// LocalSession signs in, with a new session, the test person of name and
// phone (a users row made where there is none), for an engine run locally
// with its test sign-in on (ENGINE_LOCAL_SIGNIN, the api's /api/_local/
// signin): the session is the one a phone's sign-in makes, so the app's
// pages and its API take it as they take a real one. Never served to a
// request of an app people use: the engine serves its test sign-in only on
// loopback.
func (k *Kit) LocalSession(ctx context.Context, name, phone string) (u User, token string, expires time.Time, err error) {
	if u, err = k.TestUser(ctx, name, "", phone); err != nil {
		return User{}, "", time.Time{}, err
	}
	token = randomToken()
	expires = k.now().Add(sessionTTL)
	if err := k.newSession(ctx, u.ID, tokenHash(token), expires); err != nil {
		return User{}, "", time.Time{}, err
	}
	return u, token, expires, nil
}
