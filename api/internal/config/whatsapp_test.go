package config

import (
	"strings"
	"testing"
)

func TestWhatsAppIsOffUntilSet(t *testing.T) {
	c, err := LoadAPI(env(apiEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.WhatsAppReady() || len(c.WhatsAppProblems) != 0 || c.WhatsApp.TemplateLanguage != "en" {
		t.Fatalf("%+v %v", c.WhatsApp, c.WhatsAppProblems)
	}
	// The key alone, as Prod gives it before the webhook's secret is made:
	// off, and said.
	e := apiEnv()
	e["FAST2SMS_API_KEY"] = "the-key-itself"
	c, err = LoadAPI(env(e))
	if err != nil {
		t.Fatal(err)
	}
	if c.WhatsAppReady() || len(c.WhatsAppProblems) != 1 || !strings.Contains(c.WhatsAppProblems[0], "RAK_WHATSAPP_WEBHOOK_SECRET is not set") {
		t.Fatalf("%v", c.WhatsAppProblems)
	}
	if strings.Contains(strings.Join(c.WhatsAppProblems, " "), "the-key-itself") {
		t.Fatal("a problem says the key")
	}
}

func TestWhatsAppWithItsSettings(t *testing.T) {
	e := apiEnv()
	e["FAST2SMS_API_KEY"] = "the-key-itself"
	e["RAK_WHATSAPP_WEBHOOK_SECRET"] = strings.Repeat("ab12", 16)
	e["RAK_WHATSAPP_PHONE_NUMBER_ID"] = "579519398574288"
	e["RAK_WHATSAPP_NUMBER"] = "+91 98765-43210"
	e["RAK_WHATSAPP_TEMPLATE_LANGUAGE"] = "en_US"
	c, err := LoadAPI(env(e))
	if err != nil {
		t.Fatal(err)
	}
	w := c.WhatsApp
	if !c.WhatsAppReady() || len(c.WhatsAppProblems) != 0 || w.Number != "919876543210" || w.PhoneNumberID != "579519398574288" ||
		w.TemplateLanguage != "en_US" {
		t.Fatalf("%+v %v", w, c.WhatsAppProblems)
	}
}

func TestWrongWhatsAppSettingsTurnItOffAndNeverStopRAK(t *testing.T) {
	for name, set := range map[string]map[string]string{
		"a short secret":      {"RAK_WHATSAPP_WEBHOOK_SECRET": "short"},
		"a secret with a /":   {"RAK_WHATSAPP_WEBHOOK_SECRET": strings.Repeat("a", 40) + "/x"},
		"a number of letters": {"RAK_WHATSAPP_NUMBER": "RAK"},
		"a number ID":         {"RAK_WHATSAPP_PHONE_NUMBER_ID": "abc"},
		"a language":          {"RAK_WHATSAPP_TEMPLATE_LANGUAGE": "English"},
	} {
		e := apiEnv()
		e["FAST2SMS_API_KEY"] = "the-key-itself"
		e["RAK_WHATSAPP_WEBHOOK_SECRET"] = strings.Repeat("ab12", 16)
		for k, v := range set {
			e[k] = v
		}
		c, err := LoadAPI(env(e))
		if err != nil {
			t.Fatalf("%s stopped RAK: %v", name, err)
		}
		if c.WhatsAppReady() || len(c.WhatsAppProblems) == 0 {
			t.Fatalf("%s: on, %v", name, c.WhatsAppProblems)
		}
	}
}

// The picture taker is the shots service's connection: where it is not an
// address, the bot stays on and sends designs in words.
func TestShotsURLIsTheBotsPictures(t *testing.T) {
	e := apiEnv()
	e["FAST2SMS_API_KEY"] = "the-key-itself"
	e["RAK_WHATSAPP_WEBHOOK_SECRET"] = strings.Repeat("ab12", 16)
	c, err := LoadAPI(env(e))
	if err != nil || c.WhatsApp.ShotsURL != "" {
		t.Fatalf("unset: %q %v", c.WhatsApp.ShotsURL, err)
	}
	e["SHOTS_URL"] = "http://shots-v1-00001.rak.svc.cluster.local/"
	c, err = LoadAPI(env(e))
	if err != nil || c.WhatsApp.ShotsURL != "http://shots-v1-00001.rak.svc.cluster.local" || len(c.WhatsAppProblems) != 0 {
		t.Fatalf("set: %q %v %v", c.WhatsApp.ShotsURL, c.WhatsAppProblems, err)
	}
	e["SHOTS_URL"] = "shots:8080"
	c, err = LoadAPI(env(e))
	if err != nil || c.WhatsApp.ShotsURL != "" || !c.WhatsAppReady() || len(c.WhatsAppProblems) != 1 ||
		!strings.Contains(c.WhatsAppProblems[0], "in words") {
		t.Fatalf("not an address: %q %v %v", c.WhatsApp.ShotsURL, c.WhatsAppProblems, err)
	}
}
