package rakkit

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("RAK_KIT_URL", " https://kit-rak.prod.example/ ")
	t.Setenv("RAK_KIT_KEY", "rkp_shop_abc ")
	t.Setenv("APP_PUBLIC_URL", "https://Shop.Example/some/path")
	c := ConfigFromEnv()
	if c.KitURL != "https://kit-rak.prod.example" || c.Key != "rkp_shop_abc" || c.PublicURL != "https://shop.example" {
		t.Fatalf("%+v", c)
	}
	t.Setenv("APP_PUBLIC_URL", "not a url")
	if c := ConfigFromEnv(); c.PublicURL != "" {
		t.Fatalf("PublicURL %q", c.PublicURL)
	}
}

func TestTheKeyIsNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("config", "cfg", Config{KitURL: "https://kit.example", Key: "rkp_shop_secretish"})
	if strings.Contains(buf.String(), "rkp_shop_secretish") || !strings.Contains(buf.String(), "kit.example") {
		t.Fatalf("logged %s", buf.String())
	}
}

func TestTheKitIsCalledWithATimeout(t *testing.T) {
	k := newKit(nil, Config{Logger: quiet})
	if k.client.hc.Timeout != 10*time.Second {
		t.Fatalf("timeout %s", k.client.hc.Timeout)
	}
}
