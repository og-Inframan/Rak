package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/og-inframan/rak/api/internal/plans"
)

// Kit is RAK Kit's settings (cmd/kit, docs/plans/kit.md). Every one is
// required but where uploads are kept: the kit is one service every app RAK
// builds relies on, and one that started without a setting would fail an
// app's users, not its start. Uploads are kept once the media bucket is
// granted (docs/plans/kit.md, "What a person does once"); until then they
// answer 503.
type Kit struct {
	// Port is where the kit listens (PORT, 8080).
	Port int
	// DatabaseURL is RAK's Postgres (DATABASE_URL), where the kit keeps its
	// tables beside RAK's own and reads where each app is served.
	DatabaseURL string
	// PublicURL is the kit's own address (KIT_PUBLIC_URL), an https origin
	// with no trailing slash: Google returns to it, and an upload's address
	// begins with it.
	PublicURL string
	// KeySecret is what app keys are made from (KIT_KEY_SECRET: the secret
	// rak-session-secret, as RAK's orchestrator makes the keys it writes into
	// each app's inframan.yaml).
	KeySecret []byte
	// GoogleClientID and GoogleClientSecret are RAK's Google OAuth client.
	GoogleClientID     string
	GoogleClientSecret string
	// Fast2SMSKey is Fast2SMS's API key (FAST2SMS_API_KEY).
	Fast2SMSKey string
	// MediaBucket is the Cloud Storage bucket uploads are kept in
	// (KIT_MEDIA_BUCKET: the connection storage/rak-media gives its name).
	MediaBucket string
	// MediaDir is a folder uploads are kept in instead (KIT_MEDIA_DIR), for
	// a kit run on a machine of its own.
	MediaDir string
	// Rates are what a code sent by SMS is charged to its app's owner at
	// (RAK_PAISE_PER_DOLLAR, RAK_PAISE_PER_CREDIT and RAK_SMS_PAISE, as the
	// api reads them; plans.DefaultRates).
	Rates plans.Rates
	// OutsideApps are the apps RAK did not build that sign in through the kit
	// too, each one's https origin by its slug (KIT_APPS:
	// "slug=https://host", separated by commas; none where it is not set).
	OutsideApps map[string]string
}

var outsideSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// outsideApps reads KIT_APPS.
func (r *reader) outsideApps() map[string]string {
	apps := map[string]string{}
	for _, entry := range strings.Split(r.get("KIT_APPS"), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		slug, address, _ := strings.Cut(entry, "=")
		u, err := url.Parse(address)
		switch {
		case !outsideSlug.MatchString(slug):
			r.fail(fmt.Sprintf("KIT_APPS has %q: an app is written slug=https://host, its slug in lower-case letters, digits and hyphens", entry))
		case err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || address != "https://"+strings.ToLower(u.Host):
			r.fail(fmt.Sprintf("KIT_APPS has %q: an app's address must be https://host, in lower case, with nothing after the host", entry))
		case apps[slug] != "":
			r.fail(fmt.Sprintf("KIT_APPS names %s twice", slug))
		default:
			apps[slug] = address
		}
	}
	return apps
}

// LoadKit reads the kit's settings, saying each one that is missing or
// wrong.
func LoadKit(getenv Getenv) (Kit, error) {
	r := reader{get: getenv}
	k := Kit{
		Port:               r.port(),
		DatabaseURL:        r.required("DATABASE_URL", "RAK's Postgres, where the kit keeps its tables and reads where each app is served"),
		PublicURL:          r.url("KIT_PUBLIC_URL", true, true),
		GoogleClientID:     r.required("GOOGLE_CLIENT_ID", "RAK's Google OAuth client, which every app's users sign in with Google through"),
		GoogleClientSecret: r.required("GOOGLE_CLIENT_SECRET", "the secret of RAK's Google OAuth client"),
		Fast2SMSKey:        r.required("FAST2SMS_API_KEY", "Fast2SMS's API key, which one-time codes are sent with"),
		MediaBucket:        getenv("KIT_MEDIA_BUCKET"),
		MediaDir:           getenv("KIT_MEDIA_DIR"),
		Rates:              r.rates(),
		OutsideApps:        r.outsideApps(),
	}
	if k.MediaBucket != "" && k.MediaDir != "" {
		r.fail("KIT_MEDIA_BUCKET and KIT_MEDIA_DIR are both set: uploads are kept in one place, so set one")
	}
	// The secret is taken as it is, spaces and all: the orchestrator makes
	// the same keys from the same value.
	switch secret := getenv("KIT_KEY_SECRET"); {
	case secret == "":
		r.fail("KIT_KEY_SECRET is not set: app keys are made from it (the secret rak-session-secret)")
	case len(secret) < MinSecretLen:
		r.fail(fmt.Sprintf("KIT_KEY_SECRET is %d characters; it must be %d at least", len(secret), MinSecretLen))
	default:
		k.KeySecret = []byte(secret)
	}
	if len(r.problems) > 0 {
		return Kit{}, r.problems
	}
	return k, nil
}
