// Package whatsnew tells RAK's customers what is new, once, when the release
// that brings it is served.
//
// What is new is the entries built into the binary (entries/, one line
// each, each customer-facing pull request adding its own). Inframan's
// pipeline calls RAK's webhook once a release serves traffic (release_success,
// its secret in Authorization), and the entries no release told before become
// one batch, kept with their lines as they read then. Every account made
// before the batch is then sent it, in one message: by email where it has an
// address and has not turned RAK's emails off, and on WhatsApp where its
// number wrote to RAK within WhatsApp's 24 hours (in which a message of RAK's
// own words may be sent) and has not sent "stop". A number outside the 24
// hours is passed over, not kept for later.
//
// Each account and channel of a batch is claimed in the database before its
// message goes, so a webhook delivered twice, a restart, another replica or
// the next release sends nothing twice. Sending is in the background, paced,
// a few hundred emails a day at most; what is left (emails over the day's
// count, a send that failed) goes on within KeepFor of the release, an hour
// at a time. The log says what each batch came to, in counts alone.
package whatsnew

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/whatsapp"
)

// WebhookPath is where Inframan's pipeline calls RAK once a release serves
// traffic: https://rak.inframan.live/api/whatsnew/release through the web's
// nginx, which passes /api/ on to the api.
const WebhookPath = "/api/whatsnew/release"

// ReleaseEvent is the one event of Inframan's pipeline webhooks a batch is
// made for: a release whose traffic is served.
const ReleaseEvent = "release_success"

// Mailer sends an email (mail.Mailer).
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// WhatsApp sends words on WhatsApp inside the number's 24 hours (whatsapp.Bot).
type WhatsApp interface {
	// Ready says the bot knows the number it sends from.
	Ready() bool
	// Announce sends text to phone, kept as sent for ref.
	Announce(ctx context.Context, phone, text, ref string) error
}

// Config is what's new's settings. Mail and WhatsApp are each off where nil.
type Config struct {
	// Entries are the entries built in (Entries()).
	Entries []store.WhatsNewEntry
	// PublicURL is RAK's address, which the messages link.
	PublicURL string
	// Secret signs the emails' unsubscribe links (RAK's session secret);
	// without it no email is sent.
	Secret []byte
	// WebhookSecret is what the release webhook carries as its bearer token
	// (RAK_RELEASE_WEBHOOK_SECRET); without it the webhook is refused, and no
	// batch is made.
	WebhookSecret string

	Mail     Mailer
	WhatsApp WhatsApp

	// EmailGap and WhatsAppGap are the waits between two sends (2 s and 1 s).
	EmailGap    time.Duration
	WhatsAppGap time.Duration
	// EmailsPerDay is the most emails of what's new sent in 24 hours (300):
	// RAK's Gmail account sends 500 a day at most, the build's own emails
	// among them. The rest go once the day's count allows.
	EmailsPerDay int
	// Attempts is how many times a send is tried (3), RetryAfter apart at
	// least (30 minutes).
	Attempts   int
	RetryAfter time.Duration
	// KeepFor is how long after its release a batch is still sent (14 days):
	// news older than that is not news.
	KeepFor time.Duration
	// Poll is how often what is left is looked at (an hour), and StartDelay
	// how long after start the first look is (a minute).
	Poll       time.Duration
	StartDelay time.Duration
	// ReadyWait is how long a pass waits for the WhatsApp bot to know its
	// number (2 minutes); a pass that waits in vain leaves WhatsApp to the
	// next.
	ReadyWait time.Duration
	// Window is WhatsApp's 24 hours, as the bot counts them (whatsapp.Window).
	Window time.Duration

	Logger *slog.Logger
	Now    func() time.Time
}

// Announcer tells what's new.
type Announcer struct {
	cfg  Config
	st   store.WhatsNew
	log  *slog.Logger
	wake chan struct{}
}

// New is what's new's announcer.
func New(cfg Config, st store.WhatsNew) *Announcer {
	if cfg.EmailGap <= 0 {
		cfg.EmailGap = 2 * time.Second
	}
	if cfg.WhatsAppGap <= 0 {
		cfg.WhatsAppGap = time.Second
	}
	if cfg.EmailsPerDay <= 0 {
		cfg.EmailsPerDay = 300
	}
	if cfg.Attempts <= 0 {
		cfg.Attempts = 3
	}
	if cfg.RetryAfter <= 0 {
		cfg.RetryAfter = 30 * time.Minute
	}
	if cfg.KeepFor <= 0 {
		cfg.KeepFor = 14 * 24 * time.Hour
	}
	if cfg.Poll <= 0 {
		cfg.Poll = time.Hour
	}
	if cfg.StartDelay <= 0 {
		cfg.StartDelay = time.Minute
	}
	if cfg.ReadyWait <= 0 {
		cfg.ReadyWait = 2 * time.Minute
	}
	if cfg.Window <= 0 {
		cfg.Window = whatsapp.Window
	}
	cfg.PublicURL = strings.TrimSuffix(cfg.PublicURL, "/")
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Announcer{cfg: cfg, st: st, log: cfg.Logger, wake: make(chan struct{}, 1)}
}

// Routes mounts the release webhook.
func (a *Announcer) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+WebhookPath, a.handleRelease)
}

// maxWebhookBody is the most of a webhook's body that is read: Inframan's
// release_success is a few hundred bytes.
const maxWebhookBody = 64 << 10

// releaseBody is what is read of the webhook's body: Inframan's
// release_success (event, revision), or a release stage's webhook whose body
// is {"release": {"revision": …}}. Anything else in it is passed over, and a
// body that is not JSON is a release of no revision known.
type releaseBody struct {
	Event      string          `json:"event"`
	DeliveryID string          `json:"delivery_id"`
	Revision   json.RawMessage `json:"revision"`
	Release    struct {
		Revision json.RawMessage `json:"revision"`
	} `json:"release"`
}

// revision reads a revision written as a number or a string of one; 0 for
// none.
func revision(raw json.RawMessage) int {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}

// authorized says the request carries the webhook's secret as its bearer
// token.
func (a *Announcer) authorized(r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && a.cfg.WebhookSecret != "" &&
		subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(a.cfg.WebhookSecret)) == 1
}

// handleRelease is Inframan's word that a release serves traffic: the entries
// no release told before are made a batch, in the database before the answer
// (so a restart after it loses nothing), and sent in the background. Answered
// 202 at once; 503 where the batch could not be kept, for Inframan to try
// again.
func (a *Announcer) handleRelease(w http.ResponseWriter, r *http.Request) {
	if a.cfg.WebhookSecret == "" {
		writeError(w, http.StatusServiceUnavailable, "not_set_up", "RAK_RELEASE_WEBHOOK_SECRET is not set: what's new is off.")
		return
	}
	if !a.authorized(r) {
		a.log.Warn("whatsnew: a release webhook without its secret")
		writeError(w, http.StatusUnauthorized, "unauthorized", "This webhook needs its secret as a bearer token.")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The webhook's body could not be read.")
		return
	}
	if len(raw) > maxWebhookBody {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The webhook's body is larger than RAK reads.")
		return
	}
	var body releaseBody
	_ = json.Unmarshal(raw, &body) // a body RAK cannot read is a release all the same
	event := strings.TrimSpace(r.Header.Get("X-Inframan-Event"))
	if event == "" {
		event = strings.TrimSpace(body.Event)
	}
	if event != "" && event != ReleaseEvent {
		a.log.Info("whatsnew: a webhook of another event passed over", "event", oneLine(event, 40))
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "ignored", "event": event})
		return
	}
	rev := revision(body.Revision)
	if rev == 0 {
		rev = revision(body.Release.Revision)
	}
	delivery := oneLine(r.Header.Get("X-Inframan-Delivery"), 80)
	if delivery == "" {
		delivery = oneLine(body.DeliveryID, 80)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	b, made, err := a.Release(ctx, rev)
	if err != nil {
		a.log.Error("whatsnew: a release's news could not be kept", "revision", rev, "delivery", delivery, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "What's new could not be kept just now. Try again.")
		return
	}
	a.Wake()
	if !made {
		a.log.Info("whatsnew: a release with nothing new", "revision", rev, "delivery", delivery, "entries", len(a.cfg.Entries))
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "nothing_new"})
		return
	}
	a.log.Info("whatsnew: a release's news to tell", "batch", b.ID, "revision", rev, "delivery", delivery,
		"entries", strings.Join(b.Entries, ","))
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "batch": b.ID, "entries": b.Entries})
}

// Release keeps the entries no release told before as a batch of revision (0
// for none known): false where there are none.
func (a *Announcer) Release(ctx context.Context, revision int) (store.WhatsNewBatch, bool, error) {
	if len(a.cfg.Entries) == 0 {
		return store.WhatsNewBatch{}, false, nil
	}
	return a.st.TellWhatsNew(ctx, a.cfg.Entries, revision, a.cfg.Now())
}

// Wake has Run look at what is left now.
func (a *Announcer) Wake() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Run sends what is left of the batches, when woken and every Poll, until ctx
// ends.
func (a *Announcer) Run(ctx context.Context) error {
	first := time.NewTimer(a.cfg.StartDelay)
	defer first.Stop()
	t := time.NewTicker(a.cfg.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.wake:
		case <-first.C:
		case <-t.C:
		}
		if err := a.Pass(ctx); err != nil && ctx.Err() == nil {
			a.log.Error("whatsnew: what is left could not be sent", "error", err.Error())
		}
	}
}

// Pass sends what is left of every batch of the last KeepFor.
func (a *Announcer) Pass(ctx context.Context) error {
	batches, err := a.st.WhatsNewBatchesSince(ctx, a.cfg.Now().Add(-a.cfg.KeepFor))
	if err != nil {
		return err
	}
	var errs []error
	for _, b := range batches {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := a.sendBatch(ctx, b); err != nil {
			errs = append(errs, fmt.Errorf("batch %d: %w", b.ID, err))
		}
	}
	return errors.Join(errs...)
}

// counts are what one pass of a batch came to on a channel.
type counts struct{ sent, skipped, failed int }

func (c counts) any() bool { return c.sent+c.skipped+c.failed > 0 }

func (a *Announcer) sendBatch(ctx context.Context, b store.WhatsNewBatch) error {
	var email, wa counts
	var errs []error
	if a.cfg.Mail != nil && len(a.cfg.Secret) > 0 {
		c, err := a.emails(ctx, b)
		email = c
		if err != nil {
			errs = append(errs, fmt.Errorf("emails: %w", err))
		}
	}
	if a.cfg.WhatsApp != nil {
		if a.waitReady(ctx) {
			c, err := a.whatsapps(ctx, b)
			wa = c
			if err != nil {
				errs = append(errs, fmt.Errorf("whatsapp: %w", err))
			}
		} else if ctx.Err() == nil {
			a.log.Warn("whatsnew: the WhatsApp bot does not know its number yet; its messages wait for the next look", "batch", b.ID)
		}
	}
	if email.any() || wa.any() {
		args := []any{"batch", b.ID, "revision", b.Revision,
			"email_sent", email.sent, "email_skipped", email.skipped, "email_failed", email.failed,
			"whatsapp_sent", wa.sent, "whatsapp_skipped", wa.skipped, "whatsapp_failed", wa.failed}
		if tally, err := a.st.WhatsNewTally(context.WithoutCancel(ctx), b.ID); err == nil {
			for _, ch := range []store.WhatsNewChannel{store.WhatsNewEmail, store.WhatsNewWhatsApp} {
				for _, s := range []store.WhatsNewState{store.WhatsNewSent, store.WhatsNewSkipped, store.WhatsNewFailed, store.WhatsNewSending} {
					args = append(args, "total_"+string(ch)+"_"+string(s), tally[ch][s])
				}
			}
		}
		a.log.Info("whatsnew: a batch sent", args...)
	}
	return errors.Join(errs...)
}

// waitReady waits up to ReadyWait for the WhatsApp bot to know its number.
func (a *Announcer) waitReady(ctx context.Context) bool {
	start := time.Now()
	for !a.cfg.WhatsApp.Ready() {
		if time.Since(start) >= a.cfg.ReadyWait || !sleep(ctx, min(2*time.Second, a.cfg.ReadyWait)) {
			return false
		}
	}
	return true
}

// sleep waits d, false where ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// candidatesAtOnce is how many accounts are read at a time.
const candidatesAtOnce = 100

// emails sends the batch's emails: those to try again first, then accounts
// not tried yet, the day's count of emails at most.
func (a *Announcer) emails(ctx context.Context, b store.WhatsNewBatch) (counts, error) {
	var c counts
	now := a.cfg.Now()
	used, err := a.st.WhatsNewEmailsSince(ctx, now.Add(-24*time.Hour))
	if err != nil {
		return c, err
	}
	left := a.cfg.EmailsPerDay - used
	if left <= 0 {
		a.sayDayIsUsed(ctx, b)
		return c, nil
	}
	retries, err := a.st.RetryWhatsNew(ctx, b.ID, store.WhatsNewEmail, a.cfg.Attempts, now.Add(-a.cfg.RetryAfter), now, left)
	if err != nil {
		return c, err
	}
	sent := 0
	for i, r := range retries {
		if why := emailSkip(r); why != "" {
			c.skipped++
			if err := a.finish(ctx, b, r, store.WhatsNewEmail, store.WhatsNewSkipped, why); err != nil {
				return c, err
			}
			continue
		}
		if sent > 0 && !sleep(ctx, a.cfg.EmailGap) {
			return c, a.unclaim(ctx, b, retries[i:], store.WhatsNewEmail)
		}
		if err := a.sendEmail(ctx, b, r, &c); err != nil {
			return c, err
		}
		sent++
		left--
	}
	for left > 0 && ctx.Err() == nil {
		cands, err := a.st.WhatsNewCandidates(ctx, b.ID, store.WhatsNewEmail, candidatesAtOnce)
		if err != nil {
			return c, err
		}
		if len(cands) == 0 {
			break
		}
		for _, r := range cands {
			if left <= 0 || ctx.Err() != nil {
				break
			}
			if why := emailSkip(r); why != "" {
				if _, err := a.st.KeepWhatsNew(ctx, b.ID, r.UserID, store.WhatsNewEmail, store.WhatsNewSkipped, why, a.cfg.Now()); err != nil {
					return c, err
				}
				c.skipped++
				continue
			}
			if sent > 0 && !sleep(ctx, a.cfg.EmailGap) {
				break
			}
			claimed, err := a.st.KeepWhatsNew(ctx, b.ID, r.UserID, store.WhatsNewEmail, store.WhatsNewSending, "", a.cfg.Now())
			if err != nil {
				return c, err
			}
			if !claimed {
				continue // another replica has it
			}
			r.Attempts = 1
			if err := a.sendEmail(ctx, b, r, &c); err != nil {
				return c, err
			}
			sent++
			left--
		}
	}
	if left <= 0 {
		a.sayDayIsUsed(ctx, b)
	}
	return c, nil
}

// sayDayIsUsed says the day's emails are sent, where the batch has accounts
// left to email.
func (a *Announcer) sayDayIsUsed(ctx context.Context, b store.WhatsNewBatch) {
	if more, err := a.st.WhatsNewCandidates(ctx, b.ID, store.WhatsNewEmail, 1); err == nil && len(more) > 0 {
		a.log.Info("whatsnew: the day's emails are sent; the rest go later", "batch", b.ID, "per_day", a.cfg.EmailsPerDay)
	}
}

// unclaim gives back rows claimed and not sent, RAK stopping: failed, for
// the next look to try again (their attempt counted).
func (a *Announcer) unclaim(ctx context.Context, b store.WhatsNewBatch, rs []store.WhatsNewRecipient, ch store.WhatsNewChannel) error {
	var errs []error
	for _, r := range rs {
		if err := a.finish(ctx, b, r, ch, store.WhatsNewFailed, "not sent: RAK stopped first"); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// emailSkip is why the account is sent no email, "" where it is sent one.
func emailSkip(r store.WhatsNewRecipient) string {
	switch {
	case !mail.ValidAddress(r.Email):
		return "no address"
	case !r.EmailNotices:
		return "emails turned off"
	}
	return ""
}

// sendEmail sends a claimed account its email, and keeps what came of it:
// sent, or failed (tried again later, Attempts times at most). The send is
// made whatever ctx does: a claimed row is never left unsent.
func (a *Announcer) sendEmail(ctx context.Context, b store.WhatsNewBatch, r store.WhatsNewRecipient, c *counts) error {
	msg, err := Email(b, r.Email, a.cfg.PublicURL, notify.UnsubscribeURL(a.cfg.PublicURL, a.cfg.Secret, r.UserID),
		emailID(b.ID, r.UserID))
	if err != nil {
		c.failed++
		return a.finish(ctx, b, r, store.WhatsNewEmail, store.WhatsNewFailed, "not made: "+err.Error())
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	err = a.cfg.Mail.Send(sctx, msg)
	cancel()
	if err != nil {
		// What the server said, never the password (mail.Mailer.Send), and
		// never the address.
		note := strings.ReplaceAll(err.Error(), r.Email, "the address")
		c.failed++
		a.log.Warn("whatsnew: an email did not go", "batch", b.ID, "user", r.UserID, "attempt", r.Attempts, "error", oneLine(note, 200))
		return a.finish(ctx, b, r, store.WhatsNewEmail, store.WhatsNewFailed, note)
	}
	c.sent++
	return a.finish(ctx, b, r, store.WhatsNewEmail, store.WhatsNewSent, "")
}

// finish ends a claimed row, whatever ctx does.
func (a *Announcer) finish(ctx context.Context, b store.WhatsNewBatch, r store.WhatsNewRecipient, ch store.WhatsNewChannel, state store.WhatsNewState, note string) error {
	return a.st.FinishWhatsNew(context.WithoutCancel(ctx), b.ID, r.UserID, ch, state, oneLine(note, 300), a.cfg.Now())
}

// whatsapps sends the batch on WhatsApp: those to try again first, then the
// numbers not tried yet.
func (a *Announcer) whatsapps(ctx context.Context, b store.WhatsNewBatch) (counts, error) {
	var c counts
	now := a.cfg.Now()
	text := WhatsAppText(b, a.cfg.PublicURL)
	retries, err := a.st.RetryWhatsNew(ctx, b.ID, store.WhatsNewWhatsApp, a.cfg.Attempts, now.Add(-a.cfg.RetryAfter), now, 1000)
	if err != nil {
		return c, err
	}
	sent := 0
	for i, r := range retries {
		if why := a.whatsAppSkip(r); why != "" {
			c.skipped++
			if err := a.finish(ctx, b, r, store.WhatsNewWhatsApp, store.WhatsNewSkipped, why); err != nil {
				return c, err
			}
			continue
		}
		if sent > 0 && !sleep(ctx, a.cfg.WhatsAppGap) {
			return c, a.unclaim(ctx, b, retries[i:], store.WhatsNewWhatsApp)
		}
		if err := a.sendWhatsApp(ctx, b, r, text, &c); err != nil {
			return c, err
		}
		sent++
	}
	for ctx.Err() == nil {
		cands, err := a.st.WhatsNewCandidates(ctx, b.ID, store.WhatsNewWhatsApp, candidatesAtOnce)
		if err != nil {
			return c, err
		}
		if len(cands) == 0 {
			break
		}
		for _, r := range cands {
			if ctx.Err() != nil {
				break
			}
			if why := a.whatsAppSkip(r); why != "" {
				if _, err := a.st.KeepWhatsNew(ctx, b.ID, r.UserID, store.WhatsNewWhatsApp, store.WhatsNewSkipped, why, a.cfg.Now()); err != nil {
					return c, err
				}
				c.skipped++
				continue
			}
			if sent > 0 && !sleep(ctx, a.cfg.WhatsAppGap) {
				break
			}
			claimed, err := a.st.KeepWhatsNew(ctx, b.ID, r.UserID, store.WhatsNewWhatsApp, store.WhatsNewSending, "", a.cfg.Now())
			if err != nil {
				return c, err
			}
			if !claimed {
				continue
			}
			r.Attempts = 1
			if err := a.sendWhatsApp(ctx, b, r, text, &c); err != nil {
				return c, err
			}
			sent++
		}
	}
	return c, nil
}

// whatsAppSkip is why the number is sent nothing, "" where it is sent the
// batch: it sent "stop", or its 24 hours are over (it is not kept for later).
func (a *Announcer) whatsAppSkip(r store.WhatsNewRecipient) string {
	switch {
	case r.Phone == "":
		return "no number"
	case r.OptedOut:
		return "stopped"
	case r.LastInboundAt == nil || a.cfg.Now().Sub(*r.LastInboundAt) >= a.cfg.Window:
		return "outside the 24 hours"
	}
	return ""
}

// WhatsAppRef is what a batch's WhatsApp message is kept as sent for.
func WhatsAppRef(batchID int64) string { return fmt.Sprintf("whatsnew:%d", batchID) }

// sendWhatsApp sends a claimed number the batch, and keeps what came of it.
func (a *Announcer) sendWhatsApp(ctx context.Context, b store.WhatsNewBatch, r store.WhatsNewRecipient, text string, c *counts) error {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	err := a.cfg.WhatsApp.Announce(sctx, r.Phone, text, WhatsAppRef(b.ID))
	cancel()
	switch {
	case err == nil:
		c.sent++
		return a.finish(ctx, b, r, store.WhatsNewWhatsApp, store.WhatsNewSent, "")
	case whatsapp.OutsideWindow(err):
		// The 24 hours closed sooner than RAK counted.
		c.skipped++
		return a.finish(ctx, b, r, store.WhatsNewWhatsApp, store.WhatsNewSkipped, "outside the 24 hours")
	}
	note := "not sent: " + strings.ReplaceAll(err.Error(), r.Phone, "the number")
	c.failed++
	a.log.Warn("whatsnew: a WhatsApp message did not go", "batch", b.ID, "user", r.UserID, "attempt", r.Attempts)
	return a.finish(ctx, b, r, store.WhatsNewWhatsApp, store.WhatsNewFailed, note)
}

// oneLine is s on one line, at most max characters.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}
