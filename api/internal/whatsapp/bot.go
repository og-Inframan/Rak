// Package whatsapp is RAK on WhatsApp (docs/plans/whatsapp.md): a person
// makes an app by chatting with RAK's WhatsApp number, approves its plan with
// a tap of Build it, and hears there as it builds and goes live. It runs on
// Fast2SMS's WhatsApp API, through the Fast2SMS account RAK Kit already
// sends codes with, on the WhatsApp number connected to that account.
//
// A message comes in by Fast2SMS's webhook, is kept once by its ID, and is
// answered in the background: the webhook is answered at once. The bot does
// what the person would do on the web through the web API itself, as them
// (web.Server.ServeAs), so the planner's conversation, its checks, limits and
// credits are the web's own.
package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/store"
)

// Store is what the bot reads and keeps.
type Store interface {
	store.WhatsApp
	User(ctx context.Context, id string) (store.User, error)
	// DesignHTML is a design's page, which its picture is taken of.
	DesignHTML(ctx context.Context, projectID string, messageID int64) (string, error)
	// MessageByID is one of a project's messages: the palettes card its
	// palettes' pictures are drawn from.
	MessageByID(ctx context.Context, projectID string, id int64) (store.Message, error)
}

// Shooter takes a picture of a page (shots.Client): a JPEG of its first
// screen at a phone's width.
type Shooter interface {
	Shot(ctx context.Context, html string) ([]byte, error)
}

// Sender sends WhatsApp messages (Client).
type Sender interface {
	Send(ctx context.Context, phoneNumberID, to string, m Message) (string, error)
	MarkRead(ctx context.Context, phoneNumberID, messageID string, typing bool) error
	Numbers(ctx context.Context, templates bool) ([]Number, error)
}

// Config is the bot's settings.
type Config struct {
	// Sender is Fast2SMS's API (NewClient); nil turns the bot off.
	Sender Sender
	// PhoneNumberID is the WhatsApp number RAK sends from, as Fast2SMS and
	// Meta name it (RAK_WHATSAPP_PHONE_NUMBER_ID). Empty, it is read from the
	// account's numbers as the bot starts: the one connected, or the one
	// whose digits are Number.
	PhoneNumberID string
	// Number is that number's digits (RAK_WHATSAPP_NUMBER), for the links
	// that open a chat with RAK (wa.me); read from the account where empty.
	Number string
	// WebhookSecret is what proves a webhook Fast2SMS's
	// (RAK_WHATSAPP_WEBHOOK_SECRET); empty turns the bot off.
	WebhookSecret []byte
	// PublicURL is RAK's address, which the links name.
	PublicURL string
	// TemplateLanguage is the language of RAK's templates ("en").
	TemplateLanguage string
	// Auth starts a session for a sign-in link.
	Auth *auth.Auth
	// Shots takes each design's picture (the shots service, SHOTS_URL), and
	// ShotSecret signs the address WhatsApp fetches it from (RAK's session
	// secret). Without both a design is sent in words.
	Shots      Shooter
	ShotSecret []byte
	// ShotsFor is how long a picture's address works (7 days).
	ShotsFor time.Duration
	// ShotsCacheBytes is how much of the pictures taken is kept, for
	// WhatsApp's fetch of each (16 MiB).
	ShotsCacheBytes int

	// Workers is how many people's messages are answered at once (4).
	Workers int
	// Limits are how many messages a number may send (20 a minute, 120 an
	// hour); the web API's own limit of the planner's messages applies too.
	Limits store.WhatsAppLimits
	// Lease is how long a message's handler holds it (25 minutes: a
	// planner's answer may take 20).
	Lease time.Duration
	// Stale is how long a message may wait before it is dropped (6 hours).
	Stale time.Duration
	// Poll is how often the queue is looked at when nothing wakes it (2 s).
	Poll time.Duration
	// LinkFor and SignInFor are how long a link code and a sign-in link last
	// (10 and 30 minutes).
	LinkFor   time.Duration
	SignInFor time.Duration
	// ChattingWithin is how recent the person's last message must be for
	// them to be chatting on WhatsApp now (30 minutes).
	ChattingWithin time.Duration
	// MomentsPerHour is the most moments of their steps and changes told a
	// number in an hour (8); the app live, a build that failed and one that
	// waits for credits are always told.
	MomentsPerHour int

	Logger *slog.Logger
	Now    func() time.Time
}

// Window is WhatsApp's customer-service window: the 24 hours after the
// person's last message, in which RAK may send anything, and outside which
// only a template. A few minutes are kept back for a message's way there.
const Window = 24*time.Hour - 10*time.Minute

// Bot is RAK on WhatsApp.
type Bot struct {
	cfg  Config
	st   Store
	web  Web
	log  *slog.Logger
	wake chan struct{}
	// pics are the designs' pictures taken, for WhatsApp to fetch.
	pics *pictureCache

	mu sync.RWMutex
	// number is the WhatsApp number RAK sends from, once it is known.
	number Number
	ready  bool
}

// New is the bot. It is off (On is false) without a Sender and a webhook
// secret; New says why in its log.
func New(cfg Config, st Store) *Bot {
	if cfg.Workers <= 0 {
		cfg.Workers = 4
	}
	if cfg.Limits == (store.WhatsAppLimits{}) {
		cfg.Limits = store.WhatsAppLimits{PerMinute: 20, PerHour: 120}
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 25 * time.Minute
	}
	if cfg.Stale <= 0 {
		cfg.Stale = 6 * time.Hour
	}
	if cfg.Poll <= 0 {
		cfg.Poll = 2 * time.Second
	}
	if cfg.LinkFor <= 0 {
		cfg.LinkFor = 10 * time.Minute
	}
	if cfg.SignInFor <= 0 {
		cfg.SignInFor = 30 * time.Minute
	}
	if cfg.ChattingWithin <= 0 {
		cfg.ChattingWithin = 30 * time.Minute
	}
	if cfg.MomentsPerHour <= 0 {
		cfg.MomentsPerHour = 8
	}
	if cfg.TemplateLanguage == "" {
		cfg.TemplateLanguage = "en"
	}
	if cfg.ShotsFor <= 0 {
		cfg.ShotsFor = 7 * 24 * time.Hour
	}
	if cfg.ShotsCacheBytes <= 0 {
		cfg.ShotsCacheBytes = 16 << 20
	}
	cfg.PublicURL = strings.TrimSuffix(cfg.PublicURL, "/")
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	b := &Bot{cfg: cfg, st: st, log: cfg.Logger, wake: make(chan struct{}, 1), pics: newPictureCache(cfg.ShotsCacheBytes)}
	if cfg.PhoneNumberID != "" {
		b.number = Number{PhoneNumberID: cfg.PhoneNumberID, Number: cfg.Number}
	}
	if cfg.Sender != nil && len(cfg.WebhookSecret) == 0 {
		b.log.Warn("whatsapp: off: no webhook secret is set, so no webhook could be told Fast2SMS's")
	}
	return b
}

// On says the bot is set up: it takes webhooks and answers them, once it
// knows its number.
func (b *Bot) On() bool { return b != nil && b.cfg.Sender != nil && len(b.cfg.WebhookSecret) > 0 }

// SetWeb is the web API the bot asks as each person: set before Run.
func (b *Bot) SetWeb(w Web) { b.web = w }

// Ready says the bot knows the number it sends from.
func (b *Bot) Ready() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.ready
}

func (b *Bot) phoneNumberID() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.number.PhoneNumberID
}

// businessNumber is the digits of RAK's number, "" while it is not known.
func (b *Bot) businessNumber() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.number.Number
}

// Routes mounts the bot's routes: the webhook, the web's Connect WhatsApp,
// and the sign-in links it sends.
func (b *Bot) Routes(mux *http.ServeMux) {
	guard := func(h http.HandlerFunc) http.Handler { return recovered(b.log, h) }
	mux.Handle("POST "+WebhookPath, guard(b.handleWebhook))
	mux.Handle("POST "+WebhookPath+"/{secret}", guard(b.handleWebhook))
	mux.Handle("GET "+WebhookPath, guard(b.handleVerify))
	mux.Handle("GET "+WebhookPath+"/{secret}", guard(b.handleVerify))
	mux.Handle("GET /api/whatsapp/config", guard(b.handleConfig))
	mux.Handle("GET "+ShotPath+"{file}", guard(b.handleShot))
	mux.Handle("GET "+PalettePath+"{file}", guard(b.handlePaletteShot))
	mux.Handle("GET "+WalkthroughPath+"{file}", guard(b.handleWalkthroughPicture))
	if b.cfg.Auth == nil {
		return
	}
	user := b.cfg.Auth.RequireUser
	mux.Handle("GET /api/whatsapp", guard(user(http.HandlerFunc(b.handleStatus)).ServeHTTP))
	mux.Handle("POST /api/whatsapp/link", auth.CSRF(guard(user(http.HandlerFunc(b.handleNewLink)).ServeHTTP)))
	mux.Handle("DELETE /api/whatsapp/link", auth.CSRF(guard(user(http.HandlerFunc(b.handleUnlink)).ServeHTTP)))
	mux.Handle("POST /api/whatsapp/signin", auth.CSRF(guard(b.handleSignIn)))
}

// Run finds RAK's number, then answers the messages queued until ctx ends.
func (b *Bot) Run(ctx context.Context) error {
	if !b.On() {
		return nil
	}
	if b.web == nil {
		return errors.New("whatsapp: the bot has no web API to ask (SetWeb)")
	}
	if err := b.findNumber(ctx); err != nil {
		return err
	}
	var wg sync.WaitGroup
	for i := 0; i < b.cfg.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.work(ctx)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		b.prune(ctx)
	}()
	wg.Wait()
	return ctx.Err()
}

// findNumber is RAK's number as the account lists it, tried until it is
// found or ctx ends: a number named by its ID alone is used as it is where
// the list cannot be read.
func (b *Bot) findNumber(ctx context.Context) error {
	wait := 5 * time.Second
	for {
		n, err := b.lookUpNumber(ctx)
		if err == nil {
			b.mu.Lock()
			b.number, b.ready = n, true
			b.mu.Unlock()
			b.log.Info("whatsapp: on", "phone_number_id", n.PhoneNumberID, "number", maskNumber(n.Number))
			go b.checkTemplates(ctx)
			return nil
		}
		if b.cfg.PhoneNumberID != "" {
			b.mu.Lock()
			b.number, b.ready = Number{PhoneNumberID: b.cfg.PhoneNumberID, Number: b.cfg.Number}, true
			b.mu.Unlock()
			b.log.Warn("whatsapp: on, with RAK_WHATSAPP_PHONE_NUMBER_ID as it is: the account's numbers could not be read",
				"error", err.Error())
			if b.cfg.Number == "" {
				b.log.Warn("whatsapp: RAK_WHATSAPP_NUMBER is not set and the number could not be read: no link opens a chat with RAK")
			}
			return nil
		}
		var fatal *numberProblem
		if errors.As(err, &fatal) {
			b.log.Error("whatsapp: off: " + err.Error())
			<-ctx.Done()
			return ctx.Err()
		}
		b.log.Warn("whatsapp: the account's numbers could not be read; trying again", "error", err.Error(), "in", wait.String())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait = min(wait*2, 5*time.Minute)
	}
}

// numberProblem is a list of numbers RAK cannot choose from.
type numberProblem struct{ words string }

func (p *numberProblem) Error() string { return p.words }

func (b *Bot) lookUpNumber(ctx context.Context) (Number, error) {
	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	numbers, err := b.cfg.Sender.Numbers(actx, false)
	if err != nil {
		return Number{}, err
	}
	want := digitsOf(b.cfg.Number)
	var connected []Number
	for _, n := range numbers {
		switch {
		case b.cfg.PhoneNumberID != "" && n.PhoneNumberID == b.cfg.PhoneNumberID:
			return n, nil
		case b.cfg.PhoneNumberID == "" && want != "" && n.Number == want:
			return n, nil
		case n.Connected():
			connected = append(connected, n)
		}
	}
	switch {
	case b.cfg.PhoneNumberID != "":
		return Number{}, &numberProblem{fmt.Sprintf("the account has no number of RAK_WHATSAPP_PHONE_NUMBER_ID %s", b.cfg.PhoneNumberID)}
	case want != "":
		return Number{}, &numberProblem{"the account has no number " + maskNumber(want) + " (RAK_WHATSAPP_NUMBER)"}
	case len(connected) == 1:
		return connected[0], nil
	case len(connected) == 0:
		return Number{}, &numberProblem{"the Fast2SMS account has no WhatsApp number connected"}
	}
	ids := make([]string, 0, len(connected))
	for _, n := range connected {
		ids = append(ids, n.PhoneNumberID)
	}
	return Number{}, &numberProblem{"the Fast2SMS account has several WhatsApp numbers connected (" + strings.Join(ids, ", ") +
		"): set RAK_WHATSAPP_PHONE_NUMBER_ID to the one RAK sends from"}
}

// checkTemplates says which of RAK's templates Meta has not approved yet:
// updates outside the 24 hours are sent with them.
func (b *Bot) checkTemplates(ctx context.Context) {
	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	numbers, err := b.cfg.Sender.Numbers(actx, true)
	if err != nil {
		b.log.Warn("whatsapp: the account's templates could not be read", "error", err.Error())
		return
	}
	id := b.phoneNumberID()
	approved := map[string]bool{}
	for _, n := range numbers {
		if n.PhoneNumberID != id {
			continue
		}
		for _, t := range n.Templates {
			if t.Approved() && strings.EqualFold(t.Language, b.cfg.TemplateLanguage) {
				approved[t.Name] = true
			}
		}
	}
	var missing []string
	for _, t := range Templates {
		if !approved[t.Name] {
			missing = append(missing, t.Name)
		}
	}
	if len(missing) > 0 {
		b.log.Warn("whatsapp: templates not approved yet: updates outside the 24 hours are not sent with them",
			"templates", strings.Join(missing, ", "), "language", b.cfg.TemplateLanguage)
		return
	}
	b.log.Info("whatsapp: every template is approved")
}

// receive keeps what a webhook carried: each message once, the bot woken
// for it; each status on the message it is of.
func (b *Bot) receive(ctx context.Context, in Inbound) error {
	for _, m := range in.Messages {
		out, err := b.st.EnqueueWhatsApp(ctx, m, b.cfg.Limits)
		if err != nil {
			return err
		}
		switch out {
		case store.Enqueued:
			b.log.Info("whatsapp: a message received", "message", shortID(m.ID), "number", maskNumber(m.Phone), "kind", m.Kind)
		case store.Duplicate:
			b.log.Info("whatsapp: a message received again", "message", shortID(m.ID))
		case store.FirstLimited:
			b.log.Warn("whatsapp: a number over its limits", "number", maskNumber(m.Phone))
			go b.sayLimited(context.WithoutCancel(ctx), m.Phone)
		case store.Limited:
		}
	}
	for _, s := range in.Statuses {
		if s.Phone != "" && len(s.Phone) >= 4 {
			s.Error = strings.ReplaceAll(s.Error, s.Phone, "…"+s.Phone[len(s.Phone)-4:])
		}
		known, err := b.st.SetWhatsAppStatus(ctx, s.ID, s.Status, s.Error)
		if err != nil {
			b.log.Warn("whatsapp: a status could not be kept", "message", shortID(s.ID), "error", err.Error())
			continue
		}
		if s.Status == "failed" {
			b.log.Warn("whatsapp: a message RAK sent did not go", "message", shortID(s.ID), "number", maskNumber(s.Phone),
				"code", s.Code, "error", s.Error, "known", known)
		}
	}
	if len(in.Messages) > 0 {
		select {
		case b.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

// work answers the messages queued, one number's at a time, until ctx ends.
func (b *Bot) work(ctx context.Context) {
	t := time.NewTicker(b.cfg.Poll)
	defer t.Stop()
	for {
		for ctx.Err() == nil && b.workOne(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-b.wake:
		case <-t.C:
		}
	}
}

// workOne answers one message queued; false where none was due.
func (b *Bot) workOne(ctx context.Context) bool {
	m, ok, err := b.st.ClaimWhatsApp(ctx, b.cfg.Lease, b.cfg.Stale, b.cfg.Now())
	if err != nil {
		if ctx.Err() == nil {
			b.log.Error("whatsapp: the queue could not be read", "error", err.Error())
		}
		return false
	}
	if !ok {
		return false
	}
	state, note := store.InboxDone, ""
	func() {
		defer func() {
			if v := recover(); v != nil {
				b.log.Error("whatsapp: answering a message panicked", "message", shortID(m.ID), "panic", fmt.Sprint(v),
					"stack", string(debug.Stack()))
				state, note = store.InboxFailed, "panicked"
				b.sendText(context.WithoutCancel(ctx), m.Phone, "Something went wrong at RAK. Send your message again in a moment.", "error")
			}
		}()
		hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), b.cfg.Lease-time.Minute)
		defer cancel()
		note = b.handle(hctx, m)
	}()
	if err := b.st.FinishWhatsApp(context.WithoutCancel(ctx), m.ID, state, note, b.cfg.Now()); err != nil {
		b.log.Error("whatsapp: a message could not be marked done", "message", shortID(m.ID), "error", err.Error())
	}
	return true
}

// prune forgets, once an hour, what is a week done with.
func (b *Bot) prune(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := b.st.PruneWhatsApp(ctx, b.cfg.Now().Add(-7*24*time.Hour)); err != nil && ctx.Err() == nil {
			b.log.Warn("whatsapp: old messages could not be forgotten", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// sayLimited tells a number over its limits, once a minute at most, to wait.
func (b *Bot) sayLimited(ctx context.Context, phone string) {
	if !b.Ready() {
		return
	}
	b.sendText(ctx, phone, "That's a lot of messages at once. Wait a minute, then send your message again.", "limited")
}

// send sends m to phone, keeps it as sent for ref, and says whether it went.
func (b *Bot) send(ctx context.Context, phone string, m Message, ref string) (string, error) {
	if !b.Ready() {
		return "", errors.New("whatsapp: RAK's number is not known yet")
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	id, err := b.cfg.Sender.Send(sctx, b.phoneNumberID(), phone, m)
	if err != nil {
		b.log.Warn("whatsapp: a message did not go", "number", maskNumber(phone), "kind", m.Kind(), "ref", ref, "error", err.Error())
		return "", err
	}
	if err := b.st.KeepWhatsAppSent(ctx, store.WhatsAppSent{ID: id, Phone: phone, Kind: m.Kind(), Ref: ref, At: b.cfg.Now()}); err != nil {
		b.log.Warn("whatsapp: a message sent could not be kept", "message", shortID(id), "error", err.Error())
	}
	return id, nil
}

// sendText sends words, in as many messages as they need.
func (b *Bot) sendText(ctx context.Context, phone, text, ref string) bool {
	ok := true
	for _, part := range Split(text, MaxText-96) {
		if _, err := b.send(ctx, phone, TextMessage(part), ref); err != nil {
			ok = false
			break
		}
	}
	return ok
}

// projectPage is the project's page on RAK.
func (b *Bot) projectPage(projectID string) string {
	return b.cfg.PublicURL + "/projects/" + url.PathEscape(projectID)
}

// signInLink is a one-time link that signs the person in on the web and
// opens next; the plain page where one cannot be made.
func (b *Bot) signInLink(ctx context.Context, userID, next string) string {
	token, err := b.st.NewWhatsAppSignIn(ctx, userID, next, b.cfg.SignInFor, b.cfg.Now())
	if err != nil {
		b.log.Warn("whatsapp: a sign-in link could not be made", "user", userID, "error", err.Error())
		return b.cfg.PublicURL + next
	}
	return b.cfg.PublicURL + SignInPage + "?token=" + url.QueryEscape(token)
}

// SignInPage is the web's page a sign-in link opens.
const SignInPage = "/signin/whatsapp"

// chatLink is a link that opens a chat with RAK on WhatsApp with text typed
// in; "" while RAK's number is not known.
func (b *Bot) chatLink(text string) string {
	n := b.businessNumber()
	if n == "" {
		return ""
	}
	return "https://wa.me/" + n + "?text=" + url.QueryEscape(text)
}

// maskNumber is a number as the log may say it: its last four digits.
func maskNumber(phone string) string {
	if len(phone) <= 4 {
		return "…"
	}
	return "…" + phone[len(phone)-4:]
}

// shortID is a message's ID as the log says it: its end.
func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return "…" + id[len(id)-12:]
}

// recovered answers a panic with a 500 rather than a dropped connection.
func recovered(log *slog.Logger, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				// The webhook's path may carry its secret: never logged.
				path := r.URL.Path
				if strings.HasPrefix(path, WebhookPath) {
					path = WebhookPath
				}
				log.Error("whatsapp: a request panicked", "path", path, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal", "Something went wrong at RAK. Try again in a moment.")
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		h(w, r)
	})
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
