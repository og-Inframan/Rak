package whatsapp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/store"
)

// The web's side of WhatsApp: whether RAK has it, a web account's Connect
// WhatsApp (a one-time code to send from it), and the sign-in links the bot
// sends.

// LinkText is the message a Connect WhatsApp link types in for the person,
// its code after it.
const LinkText = "Connect my RAK account: "

// handleConfig says whether RAK is on WhatsApp, and its number, for anyone.
func (b *Bot) handleConfig(w http.ResponseWriter, r *http.Request) {
	on := b.On() && b.Ready()
	out := map[string]any{"available": on}
	if on {
		if n := b.businessNumber(); n != "" {
			out["number"] = "+" + n
			out["chat_url"] = "https://wa.me/" + n
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type statusView struct {
	Available bool `json:"available"`
	// Number is RAK's own, to say who to write to.
	Number string    `json:"number,omitempty"`
	Linked *linkView `json:"linked"`
	// WhatsAppOnly says the account was made on WhatsApp, and its number is
	// its only way in: it cannot be disconnected.
	WhatsAppOnly bool `json:"whatsapp_only"`
}

type linkView struct {
	// Number is the person's, its middle hidden.
	Number   string    `json:"number"`
	Updates  bool      `json:"updates"`
	LinkedAt time.Time `json:"linked_at"`
}

// handleStatus is the signed-in account's WhatsApp: whether RAK has it, and
// the number the account linked.
func (b *Bot) handleStatus(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	v := statusView{Available: b.On() && b.Ready(), WhatsAppOnly: u.IsWhatsAppOnly()}
	if n := b.businessNumber(); v.Available && n != "" {
		v.Number = "+" + n
	}
	n, err := b.st.WhatsAppOf(r.Context(), u.ID)
	switch {
	case err == nil:
		v.Linked = &linkView{Number: hiddenNumber(n.Phone), Updates: !n.OptedOut, LinkedAt: n.LinkedAt}
	case !errors.Is(err, store.ErrNotFound):
		b.log.Error("whatsapp: an account's number could not be read", "user", u.ID, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal", "Something went wrong at RAK. Try again in a moment.")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// handleNewLink is Connect WhatsApp: a one-time code, and the link that
// opens a chat with RAK with it typed in.
func (b *Bot) handleNewLink(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if !b.On() || !b.Ready() || b.businessNumber() == "" {
		writeError(w, http.StatusServiceUnavailable, "whatsapp_off", "RAK is not on WhatsApp just now.")
		return
	}
	code, expires, err := b.st.NewWhatsAppLinkCode(r.Context(), u.ID, b.cfg.LinkFor, b.cfg.Now())
	if err != nil {
		b.log.Error("whatsapp: a link code could not be made", "user", u.ID, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal", "Something went wrong at RAK. Try again in a moment.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"code":       code,
		"url":        b.chatLink(LinkText + code),
		"number":     "+" + b.businessNumber(),
		"expires_at": expires,
	})
}

// handleUnlink forgets the account's number. An account made on WhatsApp
// keeps it: it is its only way in.
func (b *Bot) handleUnlink(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if u.IsWhatsAppOnly() {
		writeError(w, http.StatusConflict, "whatsapp_only",
			"This account was made on WhatsApp, and its number is how you get in: it stays connected.")
		return
	}
	if _, err := b.st.UnlinkWhatsApp(r.Context(), u.ID); err != nil {
		b.log.Error("whatsapp: a number could not be disconnected", "user", u.ID, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal", "Something went wrong at RAK. Try again in a moment.")
		return
	}
	b.log.Info("whatsapp: a number disconnected", "user", u.ID)
	w.WriteHeader(http.StatusNoContent)
}

// handleSignIn spends a sign-in link's token and signs the browser in as its
// account, as signing in with Google does: {"token"} in, {"next"} out.
func (b *Bot) handleSignIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil || strings.TrimSpace(body.Token) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", `Send {"token": "..."}.`)
		return
	}
	userID, next, err := b.st.UseWhatsAppSignIn(r.Context(), strings.TrimSpace(body.Token), b.cfg.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusGone, "link_expired",
			"This link has run out or was used already. Send web to RAK on WhatsApp for a new one.")
		return
	}
	if err != nil {
		b.log.Error("whatsapp: a sign-in link could not be read", "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not sign you in just now. Try again in a moment.")
		return
	}
	u, err := b.st.User(r.Context(), userID)
	if err == nil {
		err = b.cfg.Auth.SignInAs(w, r, u)
	}
	if err != nil {
		b.log.Error("whatsapp: a sign-in link's session could not be made", "user", userID, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not sign you in just now. Try again in a moment.")
		return
	}
	b.log.Info("signed in with a WhatsApp link", "user", u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"next": next, "user": u})
}

// hiddenNumber is a number as the web shows its owner: its country's code
// and its last four digits, the rest hidden (+91 ••••• •3210).
func hiddenNumber(phone string) string {
	if len(phone) <= 10 {
		return "••••• •" + phone[max(0, len(phone)-4):]
	}
	return "+" + phone[:len(phone)-10] + " ••••• •" + phone[len(phone)-4:]
}
