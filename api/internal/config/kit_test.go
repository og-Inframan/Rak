package config

import (
	"errors"
	"strings"
	"testing"
)

func kitEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":         "postgres://rak@db/rak",
		"KIT_PUBLIC_URL":       "https://kit-rak.prod-f498af8b.alpha.inframan.live/",
		"KIT_KEY_SECRET":       " " + strings.Repeat("k", 40),
		"GOOGLE_CLIENT_ID":     "client.apps.googleusercontent.com",
		"GOOGLE_CLIENT_SECRET": "shh",
		"FAST2SMS_API_KEY":     "f2s",
	}
}

func TestTheKitsSettings(t *testing.T) {
	k, err := LoadKit(env(kitEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if k.Port != 8080 || k.PublicURL != "https://kit-rak.prod-f498af8b.alpha.inframan.live" ||
		k.GoogleClientID != "client.apps.googleusercontent.com" || k.GoogleClientSecret != "shh" ||
		k.Fast2SMSKey != "f2s" || k.DatabaseURL != "postgres://rak@db/rak" {
		t.Fatalf("read %+v", k)
	}
	if string(k.KeySecret) != " "+strings.Repeat("k", 40) {
		t.Fatal("the key secret is taken as it is, as the orchestrator takes it")
	}
	e := kitEnv()
	e["PORT"] = "9090"
	if k, err := LoadKit(env(e)); err != nil || k.Port != 9090 {
		t.Fatalf("PORT: %v %v", k.Port, err)
	}
}

func TestWhatStopsTheKit(t *testing.T) {
	for name, tc := range map[string]struct {
		set  map[string]string
		says string
	}{
		"no database":            {map[string]string{"DATABASE_URL": ""}, "DATABASE_URL is not set"},
		"no address":             {map[string]string{"KIT_PUBLIC_URL": ""}, "KIT_PUBLIC_URL is not set"},
		"an address over http":   {map[string]string{"KIT_PUBLIC_URL": "http://kit.example"}, "must be https"},
		"an address with a path": {map[string]string{"KIT_PUBLIC_URL": "https://kit.example/v1"}, "no path"},
		"no key secret":          {map[string]string{"KIT_KEY_SECRET": ""}, "KIT_KEY_SECRET is not set"},
		"a short key secret":     {map[string]string{"KIT_KEY_SECRET": "short"}, "KIT_KEY_SECRET is 5 characters"},
		"no Google client":       {map[string]string{"GOOGLE_CLIENT_ID": ""}, "GOOGLE_CLIENT_ID is not set"},
		"no Google secret":       {map[string]string{"GOOGLE_CLIENT_SECRET": " "}, "GOOGLE_CLIENT_SECRET is not set"},
		"no Fast2SMS key":        {map[string]string{"FAST2SMS_API_KEY": ""}, "FAST2SMS_API_KEY is not set"},
		"a port of nothing":      {map[string]string{"PORT": "http"}, "PORT is"},
	} {
		t.Run(name, func(t *testing.T) {
			e := kitEnv()
			for k, v := range tc.set {
				e[k] = v
			}
			_, err := LoadKit(env(e))
			var p Problems
			if !errors.As(err, &p) || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("%v, want %q", err, tc.says)
			}
		})
	}
	// Nothing set says every one.
	_, err := LoadKit(env(nil))
	for _, name := range []string{"DATABASE_URL", "KIT_PUBLIC_URL", "KIT_KEY_SECRET", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "FAST2SMS_API_KEY"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("nothing set does not say %s: %v", name, err)
		}
	}
}

// Uploads are kept in one place: a bucket, a folder, or nowhere yet.
func TestTheKitsUploadsAreKeptInOnePlace(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL":         "postgres://rak@db/rak",
		"KIT_PUBLIC_URL":       "https://kit.example.com",
		"GOOGLE_CLIENT_ID":     "id",
		"GOOGLE_CLIENT_SECRET": "secret",
		"FAST2SMS_API_KEY":     "f2s",
		"KIT_KEY_SECRET":       strings.Repeat("k", MinSecretLen),
	}
	get := func(k string) string { return env[k] }
	k, err := LoadKit(get)
	if err != nil || k.MediaBucket != "" || k.MediaDir != "" {
		t.Fatalf("no media settings: %+v %v", k, err)
	}
	env["KIT_MEDIA_BUCKET"] = "inframan-st-f498af8b-rak-media"
	if k, err = LoadKit(get); err != nil || k.MediaBucket != "inframan-st-f498af8b-rak-media" {
		t.Fatalf("a bucket: %+v %v", k, err)
	}
	env["KIT_MEDIA_DIR"] = "/tmp/media"
	if _, err = LoadKit(get); err == nil || !strings.Contains(err.Error(), "set one") {
		t.Fatalf("both set: %v", err)
	}
}

func TestAppsMadeOutsideRAK(t *testing.T) {
	read := func(v string) (Kit, error) {
		e := kitEnv()
		e["KIT_APPS"] = v
		return LoadKit(env(e))
	}
	if k, err := read(""); err != nil || len(k.OutsideApps) != 0 {
		t.Fatalf("none: %v %v", k.OutsideApps, err)
	}
	k, err := read("imposterwords=https://web-imposterwords.prod-f498af8b.alpha.inframan.live, tea-2=https://tea.example")
	if err != nil || len(k.OutsideApps) != 2 || k.OutsideApps["tea-2"] != "https://tea.example" ||
		k.OutsideApps["imposterwords"] != "https://web-imposterwords.prod-f498af8b.alpha.inframan.live" {
		t.Fatalf("two: %v %v", k.OutsideApps, err)
	}
	for _, bad := range []string{"tea", "Tea=https://tea.example", "tea_x=https://tea.example", "tea=http://tea.example",
		"tea=https://tea.example/", "tea=https://tea.example/x", "tea=https://u@tea.example", "tea=https://", "=https://tea.example",
		"tea=https://a.example,tea=https://b.example"} {
		if _, err := read(bad); err == nil || !strings.Contains(err.Error(), "KIT_APPS") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
