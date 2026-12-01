package kit

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

// An import RAK runs into the app (RAK's data import: a customer's records
// from the app this one replaces). RAK sends each of its requests with a
// ticket it made for this app alone, and the engine asks RAK Kit, with the
// app's key, whether the ticket is RAK's and is the app's: a person using
// the app has no ticket, and the app keeps no secret of RAK's to check one
// against. A ticket is "rki_<unix seconds it expires>_<nonce>_<mac>", good
// for minutes; one the kit vouched for is taken until it expires without
// asking again.

// ImportTicketHeader is the request header that carries an import's ticket.
const ImportTicketHeader = "X-RAK-Import-Ticket"

// ImportTicketPrefix begins every import ticket.
const ImportTicketPrefix = "rki_"

// maxTicketLife is the longest a ticket is taken for, whatever it says.
const maxTicketLife = 30 * time.Minute

// ErrNoImports is a kit with no address or no key: no import can be
// checked, so none is taken.
var ErrNoImports = errors.New("kit: RAK Kit is not set up, so no import can be taken")

// ErrImportRefused is a ticket that is not RAK's for this app, or has
// expired.
var ErrImportRefused = errors.New("kit: the import's ticket was refused")

// ticketCache is the tickets the kit vouched for, by the ticket, until they
// expire.
type ticketCache struct {
	mu sync.Mutex
	ok map[string]time.Time
}

var verified ticketCache

// ticketExpiry is the moment a ticket says it expires, false for a ticket
// not of that form.
func ticketExpiry(ticket string) (time.Time, bool) {
	rest, ok := strings.CutPrefix(ticket, ImportTicketPrefix)
	if !ok || len(ticket) > 256 {
		return time.Time{}, false
	}
	unix, _, ok := strings.Cut(rest, "_")
	if !ok {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(unix, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}

// VerifyImport says whether ticket is an import's RAK made for this app:
// ErrNoImports where the kit is not set up, ErrImportRefused where the kit
// refused it or it has expired, and an error wrapping errKitUnavailable
// where the kit could not be asked.
func (k *Kit) VerifyImport(ctx context.Context, ticket string) error {
	if !k.configured() {
		return ErrNoImports
	}
	ticket = strings.TrimSpace(ticket)
	exp, ok := ticketExpiry(ticket)
	now := k.now()
	if !ok || !exp.After(now) {
		return ErrImportRefused
	}
	cacheKey := k.cfg.Key + "\x00" + ticket
	verified.mu.Lock()
	until, seen := verified.ok[cacheKey]
	verified.mu.Unlock()
	if seen && until.After(now) {
		return nil
	}
	var answer struct {
		OK bool `json:"ok"`
	}
	err := k.client.post(ctx, "/v1/imports/verify", map[string]string{"ticket": ticket}, &answer)
	var ke *kitError
	switch {
	case errors.As(err, &ke) && ke.Status >= 400 && ke.Status < 500:
		return ErrImportRefused
	case err != nil:
		return err
	case !answer.OK:
		return ErrImportRefused
	}
	if exp.After(now.Add(maxTicketLife)) {
		exp = now.Add(maxTicketLife)
	}
	verified.mu.Lock()
	if verified.ok == nil {
		verified.ok = map[string]time.Time{}
	}
	for t, u := range verified.ok {
		if !u.After(now) {
			delete(verified.ok, t)
		}
	}
	verified.ok[cacheKey] = exp
	verified.mu.Unlock()
	return nil
}
