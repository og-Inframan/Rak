package kit

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RAK's data import into an app on rak-engine (internal/dataimport):
// RAK's api sends the app a customer's records, each request with a ticket
// it made for that app alone, and the app asks the kit, with its own key,
// whether the ticket is RAK's and is the app's. A ticket is
// "rki_<unix seconds it expires>_<nonce>_<mac>", the mac HMAC-SHA256 of the
// app's slug, the expiry and the nonce under the kit's key secret: the app
// keeps no secret of RAK's, a person using the app has no ticket, and one
// app's ticket opens no other.

// ImportTicketPrefix begins every import ticket.
const ImportTicketPrefix = "rki_"

// ImportTicketLife is how long a ticket RAK makes is good for.
const ImportTicketLife = 15 * time.Minute

// maxImportTicketLife is the longest a ticket may say it is good for.
const maxImportTicketLife = time.Hour

// ImportTicket is a ticket for an import into the app of slug, good until
// expires.
func ImportTicket(secret []byte, slug string, expires time.Time) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	nonce := hex.EncodeToString(b[:])
	unix := strconv.FormatInt(expires.Unix(), 10)
	return ImportTicketPrefix + unix + "_" + nonce + "_" + importMAC(secret, slug, unix, nonce)
}

func importMAC(secret []byte, slug, unix, nonce string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak-import-ticket:" + slug + ":" + unix + ":" + nonce))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:24])
}

// ImportTicketValid says whether ticket is RAK's for the app of slug and
// has not expired at now.
func ImportTicketValid(secret []byte, slug, ticket string, now time.Time) bool {
	if len(ticket) > 256 || len(secret) == 0 {
		return false
	}
	rest, ok := strings.CutPrefix(ticket, ImportTicketPrefix)
	if !ok {
		return false
	}
	parts := strings.Split(rest, "_")
	if len(parts) < 3 {
		return false
	}
	// The mac may hold "_" itself: the expiry and the nonce never do.
	unix, nonce, mac := parts[0], parts[1], strings.Join(parts[2:], "_")
	n, err := strconv.ParseInt(unix, 10, 64)
	if err != nil {
		return false
	}
	exp := time.Unix(n, 0)
	if !exp.After(now) || exp.After(now.Add(maxImportTicketLife)) {
		return false
	}
	return hmac.Equal([]byte(importMAC(secret, slug, unix, nonce)), []byte(mac))
}

// mountImports is POST /v1/imports/verify: an app asking, with its key,
// whether a ticket is RAK's import for it ({"ticket"} → {"ok": true}, 403
// where not).
func (s *Server) mountImports(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/imports/verify", func(w http.ResponseWriter, r *http.Request) {
		app, ok := s.appOfRequest(w, r)
		if !ok {
			return
		}
		var in struct {
			Ticket string `json:"ticket"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "Send the ticket as JSON.")
			return
		}
		if !ImportTicketValid(s.cfg.KeySecret, app.Slug, strings.TrimSpace(in.Ticket), s.cfg.Now()) {
			writeError(w, http.StatusForbidden, "refused", "That import is not RAK's for this app, or it has expired.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
}
