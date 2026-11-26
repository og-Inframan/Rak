package web

import (
	"errors"
	"html/template"
	"io"
	"net/http"
	"strings"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/push"
	"github.com/og-inframan/rak/api/internal/store"
)

// Notifications (docs/plans/live-build/R4.md): a browser's push subscription
// saved and deleted, the emails turned on or off, the project's page saying
// it is in front of the customer, and an email's unsubscribe link. Push is
// offered only where RAK has its VAPID key, email only where it can send.

// NotifyConfig is what the web API offers of notifications.
type NotifyConfig struct {
	// Push checks a browser's endpoint as the sender will (push.Sender);
	// nil, push is off.
	Push *push.Sender
	// Email says RAK can send emails.
	Email bool
	// Secret checks an unsubscribe link's token (RAK's session secret).
	Secret []byte
	// PublicURL is RAK's address, where an unsubscribe page links back.
	PublicURL string
}

func (s *Server) notifyRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.HandleFunc("GET /api/push/key", s.handlePushKey)
	m.Handle("GET /api/notifications", user(http.HandlerFunc(s.handleNotifications)))
	m.Handle("POST /api/push/subscriptions", user(http.HandlerFunc(s.handleSaveSubscription)))
	m.Handle("DELETE /api/push/subscriptions", user(http.HandlerFunc(s.handleDeleteSubscription)))
	m.Handle("PUT /api/notifications/email", user(http.HandlerFunc(s.handleEmailNotices)))
	m.Handle("POST /api/projects/{id}/presence", user(s.ownProject(s.handlePresence)))
	m.HandleFunc("GET "+notify.UnsubscribePath, s.handleUnsubscribePage)
	m.HandleFunc("POST "+notify.UnsubscribePath, s.handleUnsubscribe)
}

// notifications is the store's notifications, or nil for a store without
// them (push and email are off).
func (s *Server) notifications() store.Notifications {
	n, _ := s.store.(store.Notifications)
	return n
}

func (s *Server) pushOn() bool  { return s.cfg.Notify.Push != nil && s.notifications() != nil }
func (s *Server) emailOn() bool { return s.cfg.Notify.Email && s.notifications() != nil }

// handlePushKey is the VAPID public key a browser subscribes with; it needs
// no sign-in.
func (s *Server) handlePushKey(w http.ResponseWriter, r *http.Request) {
	if !s.pushOn() {
		writeJSON(w, http.StatusOK, map[string]any{"available": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "public_key": s.cfg.Notify.Push.Keys.PublicKey()})
}

type notificationsView struct {
	Push  pushView  `json:"push"`
	Email emailView `json:"email"`
}

type pushView struct {
	Available bool   `json:"available"`
	PublicKey string `json:"public_key,omitempty"`
	// Devices is how many browsers of the customer's get pushes.
	Devices int `json:"devices"`
}

type emailView struct {
	Available bool   `json:"available"`
	On        bool   `json:"on"`
	Address   string `json:"address,omitempty"`
}

func (s *Server) viewNotifications(r *http.Request, u store.User) (notificationsView, error) {
	v := notificationsView{}
	n := s.notifications()
	if s.pushOn() {
		v.Push.Available, v.Push.PublicKey = true, s.cfg.Notify.Push.Keys.PublicKey()
		subs, err := n.PushSubscriptionsOf(r.Context(), u.ID)
		if err != nil {
			return v, err
		}
		v.Push.Devices = len(subs)
	}
	if s.emailOn() && mail.ValidAddress(u.Email) {
		on, err := n.EmailNotices(r.Context(), u.ID)
		if err != nil {
			return v, err
		}
		v.Email = emailView{Available: true, On: on, Address: u.Email}
	}
	return v, nil
}

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	v, err := s.viewNotifications(r, u)
	if err != nil {
		s.failed(w, "the notifications could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// subscriptionBody is a PushSubscription as the browser's toJSON() writes
// it.
type subscriptionBody struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256DH string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

func (s *Server) handleSaveSubscription(w http.ResponseWriter, r *http.Request) {
	if !s.pushOn() {
		writeError(w, http.StatusServiceUnavailable, "push_off", "RAK can't send pings yet.")
		return
	}
	var body subscriptionBody
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.cfg.Notify.Push.CheckEndpoint(body.Endpoint); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_subscription", "This browser's push address isn't one RAK can send to.")
		return
	}
	if err := push.CheckKeys(body.Keys.P256DH, body.Keys.Auth); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_subscription", "This browser's push keys couldn't be read.")
		return
	}
	u, _ := auth.UserFrom(r.Context())
	sub, err := s.notifications().SavePushSubscription(r.Context(), store.PushSubscription{
		UserID: u.ID, Endpoint: body.Endpoint, P256DH: body.Keys.P256DH, Auth: body.Keys.Auth,
		UserAgent: r.UserAgent(),
	})
	if err != nil {
		s.failed(w, "a push subscription could not be saved", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"subscription": sub})
}

func (s *Server) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	n := s.notifications()
	if n == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"deleted": false})
		return
	}
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Endpoint == "" || len(body.Endpoint) > push.MaxEndpoint {
		writeError(w, http.StatusBadRequest, "invalid_subscription", "Say which browser's pings to stop.")
		return
	}
	u, _ := auth.UserFrom(r.Context())
	deleted, err := n.DeletePushSubscription(r.Context(), u.ID, body.Endpoint)
	if err != nil {
		s.failed(w, "a push subscription could not be deleted", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": deleted})
}

func (s *Server) handleEmailNotices(w http.ResponseWriter, r *http.Request) {
	if !s.emailOn() {
		writeError(w, http.StatusServiceUnavailable, "email_off", "RAK can't send emails yet.")
		return
	}
	var body struct {
		On *bool `json:"on"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.On == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Say on or off.")
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := s.notifications().SetEmailNotices(r.Context(), u.ID, *body.On); err != nil {
		s.failed(w, "the emails could not be turned on or off", err)
		return
	}
	v, err := s.viewNotifications(r, u)
	if err != nil {
		s.failed(w, "the notifications could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// handlePresence is the project's page saying it is in front of the
// customer (visible: true, every 30 seconds while it is) or not any more: a
// moment they are looking at is told on the page alone.
func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	n := s.notifications()
	if n == nil || (s.cfg.Notify.Push == nil && !s.cfg.Notify.Email) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var body struct {
		Visible bool `json:"visible"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := n.SeenProject(r.Context(), u.ID, projectOf(r).ID, body.Visible, s.cfg.Now()); err != nil {
		s.failed(w, "the project's page could not be noted", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// The unsubscribe page: an email's link opens it (GET, which changes
// nothing, as a mail scanner may follow it), and its button, or a mail
// client's one-click unsubscribe (RFC 8058: a POST with
// List-Unsubscribe=One-Click), turns the emails off. The token is all that
// says who: no sign-in, and no X-RAK (withCSRF lets it through).

var unsubscribeHTML = template.Must(template.New("unsubscribe").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Title}} · RAK</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#0b0b0d;color:#f4ede1;font:16px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Helvetica,Arial,sans-serif}main{max-width:440px;margin:24px;padding:28px 26px;background:#141416;border:1px solid #26252a;border-radius:18px}h1{font:600 26px/1.2 Georgia,serif;margin:0 0 12px}p{color:#b8b0a3;margin:0 0 20px}button,a.btn{display:inline-block;padding:12px 22px;border:0;border-radius:999px;background:#ffb547;color:#1a1206;font:700 16px/1 inherit;text-decoration:none;cursor:pointer}a{color:#ffcf85}</style></head>
<body><main><h1>{{.Title}}</h1><p>{{.Text}}</p>
{{if .Form}}<form method="post" action="{{.Action}}"><button type="submit">Stop these emails</button></form>{{else}}<a class="btn" href="{{.Account}}">Your notifications</a>{{end}}
</main></body></html>
`))

type unsubscribePage struct {
	Title, Text, Action, Account string
	Form                         bool
}

func (s *Server) writeUnsubscribePage(w http.ResponseWriter, status int, p unsubscribePage) {
	p.Account = strings.TrimSuffix(s.cfg.Notify.PublicURL, "/") + "/account"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = unsubscribeHTML.Execute(w, p)
}

func (s *Server) unsubscribeUser(r *http.Request) (string, bool) {
	return notify.ReadUnsubscribeToken(s.cfg.Notify.Secret, r.URL.Query().Get("t"))
}

var badUnsubscribe = unsubscribePage{
	Title: "This link doesn't work",
	Text:  "It may have been cut short. You can turn RAK's emails off on your account page.",
}

func (s *Server) handleUnsubscribePage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.unsubscribeUser(r); !ok || s.notifications() == nil {
		s.writeUnsubscribePage(w, http.StatusBadRequest, badUnsubscribe)
		return
	}
	s.writeUnsubscribePage(w, http.StatusOK, unsubscribePage{
		Title: "Stop RAK's emails?",
		Text:  "You'll stop getting emails about your apps: when a step goes live, when your app is ready, and when RAK needs you. You can turn them back on any time.",
		Form:  true, Action: notify.UnsubscribePath + "?t=" + r.URL.Query().Get("t"),
	})
}

func (s *Server) handleUnsubscribe(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 4<<10))
	id, ok := s.unsubscribeUser(r)
	n := s.notifications()
	if !ok || n == nil {
		s.writeUnsubscribePage(w, http.StatusBadRequest, badUnsubscribe)
		return
	}
	err := n.SetEmailNotices(r.Context(), id, false)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("an unsubscribe could not be kept", "error", err.Error())
		s.writeUnsubscribePage(w, http.StatusInternalServerError, unsubscribePage{
			Title: "That didn't work", Text: "Something went wrong at RAK. Try the link again in a moment.",
		})
		return
	}
	s.writeUnsubscribePage(w, http.StatusOK, unsubscribePage{
		Title: "Done. No more emails",
		Text:  "RAK won't email you about your apps. Pings on your phone, if you turned them on, stay as they are.",
	})
}
