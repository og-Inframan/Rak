package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/whatsapp"
	"github.com/og-inframan/rak/api/internal/whatsnew"
)

// newWhatsNew tells customers what a release brought (internal/whatsnew):
// by email where RAK has its SMTP server, and on WhatsApp where the bot is
// on. Its webhook is refused while RAK_RELEASE_WEBHOOK_SECRET is not set.
func newWhatsNew(cfg config.Config, st store.WhatsNew, bot *whatsapp.Bot, log *slog.Logger) *whatsnew.Announcer {
	entries, problems := whatsnew.Entries()
	for _, p := range problems {
		log.Warn(p + ": passed over")
	}
	wcfg := whatsnew.Config{
		Entries:       entries,
		PublicURL:     cfg.PublicURL,
		Secret:        cfg.SessionSecret,
		WebhookSecret: cfg.ReleaseWebhookSecret,
		Logger:        log,
	}
	if cfg.ReleaseWebhookSecret == "" {
		log.Warn("RAK_RELEASE_WEBHOOK_SECRET is not set: customers are not told what a release brings")
	}
	if cfg.EmailReady() {
		hello := "localhost"
		if u, err := url.Parse(cfg.PublicURL); err == nil && u.Hostname() != "" {
			hello = u.Hostname()
		}
		m, err := mail.New(mail.Config{
			Host: cfg.SMTP.Host, Port: cfg.SMTP.Port, Username: cfg.SMTP.Username, Password: cfg.SMTP.Password,
			From: cfg.SMTP.From, FromName: cfg.SMTP.FromName, HelloName: hello,
		})
		if err != nil {
			// The error never quotes the password.
			log.Warn("what's new is sent by no email: " + err.Error())
		} else {
			wcfg.Mail = m
		}
	}
	if bot.On() {
		// Set only where it is on: an interface holding a nil bot is not nil.
		wcfg.WhatsApp = bot
	}
	return whatsnew.New(wcfg, st)
}

// runWhatsNew sends what's new until ctx ends, started again a minute after a
// panic: it is never the end of the web API.
func runWhatsNew(ctx context.Context, a *whatsnew.Announcer, log *slog.Logger) {
	for {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("what's new stopped; starting it again", "error", fmt.Sprint(v))
				}
			}()
			_ = a.Run(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}
