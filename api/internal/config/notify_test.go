package config

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/push"
)

func TestNotificationsAreOffUntilSet(t *testing.T) {
	c, err := LoadAPI(env(apiEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.PushReady() || c.EmailReady() || len(c.NotifyProblems) != 0 {
		t.Fatalf("push %v, email %v, %v", c.PushReady(), c.EmailReady(), c.NotifyProblems)
	}
	if c.SMTP.Host != "smtp.gmail.com" || c.SMTP.Port != 587 || c.SMTP.FromName != "RAK" {
		t.Fatalf("the defaults %+v", c.SMTP)
	}
}

func TestNotificationsOnWithTheirSettings(t *testing.T) {
	keys, _ := push.GenerateKeys()
	e := apiEnv()
	e["RAK_VAPID_PRIVATE_KEY"] = keys.PrivateKey()
	e["RAK_SMTP_USERNAME"] = "hello@rak.example"
	e["RAK_SMTP_PASSWORD"] = "abcd efgh ijkl mnop"
	e["RAK_SMTP_PORT"] = "465"
	c, err := LoadAPI(env(e))
	if err != nil {
		t.Fatal(err)
	}
	if !c.PushReady() || c.VAPIDSubject != "https://rak.example" {
		t.Fatalf("push %v, subject %q", c.PushReady(), c.VAPIDSubject)
	}
	if !c.EmailReady() || c.SMTP.From != "hello@rak.example" || c.SMTP.Port != 465 || len(c.NotifyProblems) != 0 {
		t.Fatalf("%+v %v", c.SMTP.From, c.NotifyProblems)
	}
}

func TestWrongNotificationSettingsTurnThemOffAndNeverStopRAK(t *testing.T) {
	e := apiEnv()
	e["RAK_VAPID_PRIVATE_KEY"] = "not-a-key-at-all"
	e["RAK_SMTP_USERNAME"] = "hello@rak.example"
	e["RAK_SMTP_PASSWORD"] = "the-password-itself"
	e["RAK_SMTP_FROM"] = "RAK <hello@rak.example>"
	c, err := LoadAPI(env(e))
	if err != nil {
		t.Fatalf("stopped RAK: %v", err)
	}
	if c.PushReady() || c.EmailReady() || len(c.NotifyProblems) != 2 {
		t.Fatalf("push %v, email %v, %q", c.PushReady(), c.EmailReady(), c.NotifyProblems)
	}
	for _, p := range c.NotifyProblems {
		if strings.Contains(p, "not-a-key-at-all") || strings.Contains(p, "the-password-itself") {
			t.Fatalf("a problem quotes a secret: %s", p)
		}
	}
	e = apiEnv()
	e["RAK_SMTP_USERNAME"] = "hello@rak.example"
	if c, _ := LoadAPI(env(e)); c.EmailReady() || len(c.NotifyProblems) != 1 {
		t.Fatalf("a username alone: %v", c.NotifyProblems)
	}
}

func TestTheReleaseWebhookSecretTurnsWhatsNewOnAndNeverStopsRAK(t *testing.T) {
	load := func(secret string) Config {
		t.Helper()
		e := apiEnv()
		e["RAK_RELEASE_WEBHOOK_SECRET"] = secret
		c, err := LoadAPI(env(e))
		if err != nil {
			t.Fatalf("a release webhook secret of %d characters stopped RAK: %v", len(secret), err)
		}
		return c
	}
	if c := load(""); c.ReleaseWebhookSecret != "" || len(c.NotifyProblems) != 0 {
		t.Errorf("unset: %q, %q", c.ReleaseWebhookSecret, c.NotifyProblems)
	}
	if c := load("short"); c.ReleaseWebhookSecret != "" || len(c.NotifyProblems) != 1 {
		t.Errorf("too short: on (%q) or not said (%q)", c.ReleaseWebhookSecret, c.NotifyProblems)
	}
	good := strings.Repeat("a1", 32)
	if c := load("  " + good + "\n"); c.ReleaseWebhookSecret != good || len(c.NotifyProblems) != 0 {
		t.Errorf("good: %q, %q", c.ReleaseWebhookSecret, c.NotifyProblems)
	}
}
