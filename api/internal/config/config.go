// Package config reads RAK's settings from its environment
// (docs/plans/rak-platform.md, C4) and says plainly what is wrong with them.
//
// What the web API needs is required, and a value that cannot be read stops
// the process. What only the orchestrator needs (Inframan's address and
// identity, RAK's GitHub App) never stops it: a variable missing or malformed
// there is a reason the orchestrator does not run, which the api logs, its web
// API serving all the same.
package config

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/push"
)

// Getenv is os.Getenv, or a map's lookup in tests.
type Getenv func(string) string

// Config is every setting of RAK's two binaries.
type Config struct {
	// Port is where the binary listens (PORT, 8080).
	Port int

	// DatabaseURL is Postgres (DATABASE_URL).
	DatabaseURL string
	// PlannerURL is the planner agent's conversation API (PLANNER_URL).
	PlannerURL string
	// PlannerLiteURL is the light planner's (PLANNER_LITE_URL): the planner
	// of the plans with the light agents. Empty, every project is planned by
	// the full one.
	PlannerLiteURL string
	// DesignerURL is the designer's (DESIGNER_URL): the planner's
	// instructions on Opus, which answers a design turn (the customer's
	// palette choice) and makes the Pro previews, so Opus is used for UI
	// design alone. Empty, the full planner makes every design.
	DesignerURL string

	// PublicURL is RAK's own address, as a browser reaches it
	// (RAK_PUBLIC_URL), with no trailing slash: Google's sign-in comes back to
	// it, and a sign-in's next page must be on it.
	PublicURL string
	// GoogleClientID and GoogleClientSecret are the OAuth client of RAK's
	// sign-in with Google; neither set turns it off.
	GoogleClientID     string
	GoogleClientSecret string
	// SessionSecret signs the cookie that carries a Google sign-in from its
	// start to its callback (RAK_SESSION_SECRET).
	SessionSecret []byte
	// DevLogin lets /api/auth/dev-login sign anyone in (RAK_DEV_LOGIN=true):
	// development only.
	DevLogin bool

	// KitPublicURL is RAK Kit's address (KIT_PUBLIC_URL, an https origin;
	// DefaultKitPublicURL), which the orchestrator writes into each app's
	// inframan.yaml with the app's key (docs/plans/kit.md). The key is
	// kit.AppKey of SessionSecret, the secret the kit is given as
	// KIT_KEY_SECRET.
	KitPublicURL string

	// MCPToken is the bearer token the agent gateway adds to the planner's
	// calls of RAK's MCP server (RAK_MCP_TOKEN).
	MCPToken string
	// EngineToolsURL is RAK's engine service's address (ENGINE_TOOLS_URL,
	// its connection; docs/plans/engine-switch.md), whose tools an engine
	// app's builders call through the MCP server's rak_check_app_yaml and
	// rak_engine_client, and a move onto the engine checks an app's
	// app.yaml with (the api). Unset, those tools are listed to no one, and
	// a move fails at once.
	EngineToolsURL string
	// AndroidURL is RAK's Android service's address (ANDROID_URL, its
	// connection service/rak/android; docs/plans/android-app.md), which
	// packages a live app as an Android app. Unset, the site makes none: an
	// app's card says Android apps are not set up here.
	AndroidURL string
	// MaxApps is how many apps a customer may have across their projects
	// whatever their plan gives (RAK_MAX_APPS, 5; RAK_MAX_PROJECTS before),
	// but on an internal plan.
	MaxApps int
	// StepsInOneRun builds a new project's steps after the first in one run
	// of its steps agent (RAK_STEPS_IN_ONE_RUN, false;
	// docs/plans/builder-loop.md), once the platform lets a run publish
	// several pull requests, for a project not on the light builders.
	StepsInOneRun bool
	// AcceptanceFirst prepares tests before Pro and Showcase multi-step builds.
	AcceptanceFirst bool

	// Plans and credits (docs/plans/plans-and-credits.md).
	//
	// KnativeReady says Prod runs Knative (RAK_KNATIVE_READY, false): until
	// then a plan's scale-to-zero hosting is given as always on.
	KnativeReady bool
	// FullDesignsForLite sends a light plan's design turn (the customer's
	// palette choice) to the designer, or the full planner where RAK has no
	// designer (RAK_FULL_DESIGNS_FOR_LITE, false): Free and Go Live get Pro's
	// design, the rest of their chat staying on the light planner.
	FullDesignsForLite bool
	// FreeDBInstall is the Postgres install every app's server shares, on
	// every plan, each app with a database and a login of its own
	// (RAK_FREE_DB_INSTALL, its name on Prod; docs/plans/live-build.md).
	// Empty, an app is the frontend alone: no server and no database, so
	// nothing shares a database before that isolation is there.
	FreeDBInstall string
	// OwnAppDatabases gives each app a server with a database of its own,
	// declared in its inframan.yaml (template.AppDatabase), in place of one
	// on FreeDBInstall (RAK_OWN_APP_DATABASES, false). On Prod that is a
	// database and a login of its own in the infrastructure's shared
	// Postgres, at no cost of its own. The plan sync then moves no app to
	// FreeDBInstall, and an app given a server there before keeps it.
	OwnAppDatabases bool
	// AdminEmails may use /api/admin (RAK_ADMIN_EMAILS, a comma between
	// each).
	AdminEmails []string
	// FreeDayCapPaise and FreeMonthCapPaise are the most RAK spends on every
	// Free account together in a day and a calendar month, in IST
	// (RAK_FREE_DAY_CAP_RUPEES, ₹500, and RAK_FREE_MONTH_CAP_RUPEES,
	// ₹10,000, both in rupees; 0 is no cap).
	FreeDayCapPaise   int64
	FreeMonthCapPaise int64
	// Rates turn what RAK spends into credits (RAK_PAISE_PER_DOLLAR,
	// RAK_PAISE_PER_CREDIT, RAK_SMS_PAISE; plans.DefaultRates).
	Rates plans.Rates
	// PlanSyncEvery is how often the orchestrator looks for projects whose
	// repository is not in their owner's plan's shape (RAK_PLAN_SYNC_EVERY,
	// 5 minutes).
	PlanSyncEvery time.Duration
	// ProPreviewProjects is how many projects get Pro previews at most, every
	// customer's together: two designs by the Pro planner, made once a Free
	// project's first version is live and shown to its customer locked
	// (RAK_PRO_PREVIEW_PROJECTS, 100; 0 makes none; internal/previews).
	ProPreviewProjects int
	// Razorpay is the payment gateway's account; payments are taken only
	// where it is set (PaymentsReady).
	Razorpay Razorpay

	// Notifications (docs/plans/live-build/R4.md): pushes to a customer's
	// phone or browser, and emails, of their build's moments. Each is off
	// where its settings are not set, and where they are wrong, which
	// NotifyProblems says (logged at start; the web API serves all the
	// same).
	//
	// VAPIDPrivateKey is the push key (RAK_VAPID_PRIVATE_KEY, an
	// infrastructure secret; api/cmd/vapid-keygen makes one), and
	// VAPIDSubject who push services write to about RAK's pushes
	// (RAK_VAPID_SUBJECT, a mailto: or https: address; RAK_PUBLIC_URL where
	// unset).
	VAPIDPrivateKey string
	VAPIDSubject    string
	// SMTP is where emails are sent from.
	SMTP           SMTP
	NotifyProblems []string

	// WhatsApp is RAK on WhatsApp (docs/plans/whatsapp.md), through
	// Fast2SMS's WhatsApp API. It is off where its key or its webhook's
	// secret is not set, and where a setting is wrong, which WhatsAppProblems
	// says (logged at start; the web API serves all the same).
	WhatsApp         WhatsApp
	WhatsAppProblems []string

	// ReleaseWebhookSecret is the bearer token Inframan's pipeline webhook
	// carries when a release of RAK serves traffic, which tells customers
	// what is new (RAK_RELEASE_WEBHOOK_SECRET; internal/whatsnew). Empty,
	// what's new is off; one too short is said in NotifyProblems.
	ReleaseWebhookSecret string

	Inframan Inframan
	GitHub   GitHub
	// EngineProblems says why the orchestrator cannot run, a sentence a
	// variable; none means it can.
	EngineProblems []string
}

// WhatsApp is RAK's WhatsApp number on Fast2SMS.
type WhatsApp struct {
	// APIKey is the Fast2SMS account's key (FAST2SMS_API_KEY: the
	// infrastructure secret THELAWALA_FAST2SMS_API_KEY, RAK Kit's).
	APIKey string
	// WebhookSecret proves a webhook Fast2SMS's (RAK_WHATSAPP_WEBHOOK_SECRET,
	// an infrastructure secret: openssl rand -hex 32).
	WebhookSecret string
	// PhoneNumberID is the number RAK sends from, as Fast2SMS and Meta name
	// it (RAK_WHATSAPP_PHONE_NUMBER_ID); empty, the bot reads it from the
	// account as it starts.
	PhoneNumberID string
	// Number is that number's digits, its country's code first
	// (RAK_WHATSAPP_NUMBER), for the links that open a chat with RAK; read
	// from the account where empty.
	Number string
	// TemplateLanguage is the language RAK's templates were approved in
	// (RAK_WHATSAPP_TEMPLATE_LANGUAGE, "en").
	TemplateLanguage string
	// ShotsURL is RAK's picture taker (SHOTS_URL, its connection: the shots
	// service), which draws each design as a picture for WhatsApp. Empty, or
	// not an address, a design is sent in words.
	ShotsURL string
}

// WhatsAppReady says RAK can be on WhatsApp: its key and its webhook's
// secret are set and read.
func (c Config) WhatsAppReady() bool {
	return c.WhatsApp.APIKey != "" && c.WhatsApp.WebhookSecret != ""
}

// Inframan is where RAK asks Inframan for what it builds.
type Inframan struct {
	// URL is the instance's API, its console's address and /api (INFRAMAN_URL).
	URL string
	// InstanceID is the instance (INFRAMAN_INSTANCE_ID).
	InstanceID string
	// Token is a person's or a service account's token in place of Workload
	// Identity (INFRAMAN_TOKEN): development only.
	Token string
	// InfrastructureID is the infrastructure every project runs on
	// (RAK_INFRASTRUCTURE_ID).
	InfrastructureID string
	// PipelineID is the pipeline every project's application is made with
	// (RAK_INFRAMAN_PIPELINE_ID): it binds the application to the
	// infrastructure, and must run no steps. Empty, the adapter finds the
	// infrastructure's pipeline named rak.
	PipelineID string
	// GitHubAppID is the instance's GitHub App installed on RAK's
	// organization (RAK_INFRAMAN_GITHUB_APP_ID): its record's id, not
	// GitHub's. Empty, the adapter finds the one of that organization.
	GitHubAppID string
}

// GitHub is RAK's GitHub App, which makes and merges its customers'
// repositories.
type GitHub struct {
	Org            string // RAK_GITHUB_ORG
	AppID          int64  // RAK_GITHUB_APP_ID
	InstallationID int64  // RAK_GITHUB_INSTALLATION_ID
	PrivateKeyPEM  []byte // RAK_GITHUB_APP_PRIVATE_KEY
}

// Razorpay is RAK's account at Razorpay: its key id (RAZORPAY_KEY_ID, not a
// secret), its key secret (RAZORPAY_KEY_SECRET) and the secret its webhooks
// are signed with (RAZORPAY_WEBHOOK_SECRET), both infrastructure secrets a
// person makes.
type Razorpay struct {
	KeyID         string
	KeySecret     string
	WebhookSecret string
}

// SMTP is the server RAK's emails are sent through: Gmail's with an app
// password by default (RAK_SMTP_HOST smtp.gmail.com, RAK_SMTP_PORT 587,
// STARTTLS; 465 is TLS from the first byte), signed in to as
// RAK_SMTP_USERNAME with RAK_SMTP_PASSWORD (an infrastructure secret), sent
// from RAK_SMTP_FROM (the username where unset) as RAK_SMTP_FROM_NAME ("RAK").
type SMTP struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	FromName string
}

// PushReady says RAK can send pushes: its VAPID key and subject are set and
// read.
func (c Config) PushReady() bool { return c.VAPIDPrivateKey != "" && c.VAPIDSubject != "" }

// EmailReady says RAK can send emails: the SMTP username and password are
// set, and the rest read.
func (c Config) EmailReady() bool { return c.SMTP.Username != "" && c.SMTP.Password != "" }

// PaymentsReady says whether payments can be taken: Razorpay's key id and
// secret are both set (and so, LoadAPI makes sure, its webhook secret).
func (c Config) PaymentsReady() bool { return c.Razorpay.KeyID != "" && c.Razorpay.KeySecret != "" }

// The plans' defaults: ₹500 a day and ₹10,000 a month of Free work, a look
// for projects out of shape every five minutes, and Pro previews for 100
// projects.
const (
	DefaultFreeDayCapRupees   = 500
	DefaultFreeMonthCapRupees = 10_000
	DefaultPlanSyncEvery      = 5 * time.Minute
	// DefaultProPreviewProjects is how many projects get Pro previews.
	DefaultProPreviewProjects = 100
)

// GoogleEnabled says whether sign-in with Google is configured.
func (c Config) GoogleEnabled() bool { return c.GoogleClientID != "" }

// EngineReady says whether the orchestrator has what it needs.
func (c Config) EngineReady() bool { return len(c.EngineProblems) == 0 }

// DefaultPublicURL is RAK's own address on Prod (RAK_PUBLIC_URL there).
const DefaultPublicURL = "https://rak.inframan.live"

// DefaultKitPublicURL is RAK Kit's address on Prod: its service's automatic
// address there.
const DefaultKitPublicURL = "https://kit-rak.prod-f498af8b.alpha.inframan.live"

// MinSecretLen is the shortest RAK_SESSION_SECRET and RAK_MCP_TOKEN may be.
const MinSecretLen = 32

// Problems is every setting that is wrong, each its own sentence.
type Problems []string

func (p Problems) Error() string {
	if len(p) == 1 {
		return "config: " + p[0]
	}
	return "config: " + strconv.Itoa(len(p)) + " settings are wrong:\n  - " + strings.Join(p, "\n  - ")
}

// LoadAPI reads the api's settings.
func LoadAPI(getenv Getenv) (Config, error) {
	r := reader{get: getenv}
	c := Config{
		Port:        r.port(),
		DatabaseURL: r.required("DATABASE_URL", "the Postgres RAK keeps its customers in"),
		PlannerURL:  r.url("PLANNER_URL", true, false),
		PublicURL:   r.url("RAK_PUBLIC_URL", true, true),
		DevLogin:    r.boolean("RAK_DEV_LOGIN"),
		MaxApps:     r.positive("RAK_MAX_APPS", r.positive("RAK_MAX_PROJECTS", 5)),
		// What the orchestrator does, not whether it can: a value that cannot
		// be read stops the process, as RAK_DEV_LOGIN's does.
		StepsInOneRun:   r.boolean("RAK_STEPS_IN_ONE_RUN"),
		AcceptanceFirst: r.boolean("RAK_ACCEPTANCE_FIRST"),

		PlannerLiteURL:     r.url("PLANNER_LITE_URL", false, false),
		DesignerURL:        r.url("DESIGNER_URL", false, false),
		AndroidURL:         r.url("ANDROID_URL", false, false),
		KnativeReady:       r.boolean("RAK_KNATIVE_READY"),
		FullDesignsForLite: r.boolean("RAK_FULL_DESIGNS_FOR_LITE"),
		FreeDBInstall:      r.install("RAK_FREE_DB_INSTALL"),
		OwnAppDatabases:    r.boolean("RAK_OWN_APP_DATABASES"),
		AdminEmails:        r.list("RAK_ADMIN_EMAILS"),
		FreeDayCapPaise:    r.rupees("RAK_FREE_DAY_CAP_RUPEES", DefaultFreeDayCapRupees),
		FreeMonthCapPaise:  r.rupees("RAK_FREE_MONTH_CAP_RUPEES", DefaultFreeMonthCapRupees),
		Rates:              r.rates(),
		PlanSyncEvery:      r.duration("RAK_PLAN_SYNC_EVERY", DefaultPlanSyncEvery),
		ProPreviewProjects: int(r.nonNegative("RAK_PRO_PREVIEW_PROJECTS", DefaultProPreviewProjects)),
	}
	c.Razorpay = Razorpay{
		KeyID:         strings.TrimSpace(getenv("RAZORPAY_KEY_ID")),
		KeySecret:     strings.TrimSpace(getenv("RAZORPAY_KEY_SECRET")),
		WebhookSecret: strings.TrimSpace(getenv("RAZORPAY_WEBHOOK_SECRET")),
	}
	switch rp := c.Razorpay; {
	case rp.KeyID != "" && rp.KeySecret == "":
		r.fail("RAZORPAY_KEY_SECRET is not set, and RAZORPAY_KEY_ID is: payments need both")
	case rp.KeyID == "" && rp.KeySecret != "":
		r.fail("RAZORPAY_KEY_ID is not set, and RAZORPAY_KEY_SECRET is: payments need both")
	case rp.KeyID != "" && rp.WebhookSecret == "":
		// A webhook checked with no secret could be signed by anyone.
		r.fail("RAZORPAY_WEBHOOK_SECRET is not set, and RAZORPAY_KEY_ID is: Razorpay's webhooks are checked with it")
	}
	if c.KitPublicURL = r.url("KIT_PUBLIC_URL", false, true); c.KitPublicURL == "" {
		c.KitPublicURL = DefaultKitPublicURL
	}
	c.GoogleClientID = strings.TrimSpace(getenv("GOOGLE_CLIENT_ID"))
	c.GoogleClientSecret = strings.TrimSpace(getenv("GOOGLE_CLIENT_SECRET"))
	switch {
	case c.GoogleClientID != "" && c.GoogleClientSecret == "":
		r.fail("GOOGLE_CLIENT_SECRET is not set, and GOOGLE_CLIENT_ID is: sign-in with Google needs both")
	case c.GoogleClientID == "" && c.GoogleClientSecret != "":
		r.fail("GOOGLE_CLIENT_ID is not set, and GOOGLE_CLIENT_SECRET is: sign-in with Google needs both")
	}
	if secret := getenv("RAK_SESSION_SECRET"); secret != "" {
		if len(secret) < MinSecretLen {
			r.fail(fmt.Sprintf("RAK_SESSION_SECRET is %d characters; it must be %d at least (openssl rand -base64 48)", len(secret), MinSecretLen))
		}
		c.SessionSecret = []byte(secret)
	} else if c.GoogleClientID != "" {
		r.fail("RAK_SESSION_SECRET is not set: sign-in with Google signs its state cookie with it (openssl rand -base64 48)")
	}
	c.VAPIDPrivateKey, c.VAPIDSubject, c.SMTP, c.NotifyProblems = notifications(getenv, c.PublicURL, c.SessionSecret)
	c.WhatsApp, c.WhatsAppProblems = whatsapp(getenv)
	c.ReleaseWebhookSecret, c.NotifyProblems = releaseWebhook(getenv, c.NotifyProblems)
	c.Inframan, c.GitHub, c.EngineProblems = engine(getenv)
	// The engine's tools, which a move onto rak-engine checks the app's
	// app.yaml with and reads the format from; unset, a move fails at once.
	c.EngineToolsURL = r.engineTools()
	if len(c.SessionSecret) == 0 {
		// Each app's RAK Kit key is made from it: an app built without it
		// could use none of the kit.
		c.EngineProblems = append(c.EngineProblems, "RAK_SESSION_SECRET is not set: each app's RAK Kit key is made from it")
	}
	if len(r.problems) > 0 {
		return Config{}, r.problems
	}
	return c, nil
}

// LoadMCP reads the mcp server's settings.
func LoadMCP(getenv Getenv) (Config, error) {
	r := reader{get: getenv}
	c := Config{
		Port:        r.port(),
		DatabaseURL: r.required("DATABASE_URL", "the Postgres RAK keeps its customers in"),
	}
	c.MCPToken = getenv("RAK_MCP_TOKEN")
	switch {
	case c.MCPToken == "":
		r.fail("RAK_MCP_TOKEN is not set: it is the token the agent gateway adds to the planner's calls, and without it anyone could call the server")
	case len(c.MCPToken) < MinSecretLen:
		r.fail(fmt.Sprintf("RAK_MCP_TOKEN is %d characters; it must be %d at least", len(c.MCPToken), MinSecretLen))
	}
	c.EngineToolsURL = r.engineTools()
	if len(r.problems) > 0 {
		return Config{}, r.problems
	}
	return c, nil
}

// engineTools is ENGINE_TOOLS_URL, RAK's engine service's address (its
// connection), or "" where it is not set.
func (r *reader) engineTools() string {
	raw := strings.TrimSpace(r.get("ENGINE_TOOLS_URL"))
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		r.fail(fmt.Sprintf("ENGINE_TOOLS_URL is %q: it must be the engine service's address, http or https with a host", raw))
		return ""
	}
	return raw
}

// whatsappSecret is what a webhook's secret may be written in: it may be the
// last part of the webhook's address.
var (
	whatsappSecret   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	whatsappNumber   = regexp.MustCompile(`^[1-9][0-9]{7,14}$`)
	whatsappNumberID = regexp.MustCompile(`^[0-9]{5,30}$`)
	templateLanguage = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?$`)
)

// whatsapp reads RAK on WhatsApp's settings. What is wrong turns it off, and
// is said: WhatsApp never stops RAK.
func whatsapp(getenv Getenv) (WhatsApp, []string) {
	w := WhatsApp{
		APIKey:           strings.TrimSpace(getenv("FAST2SMS_API_KEY")),
		WebhookSecret:    strings.TrimSpace(getenv("RAK_WHATSAPP_WEBHOOK_SECRET")),
		PhoneNumberID:    strings.TrimSpace(getenv("RAK_WHATSAPP_PHONE_NUMBER_ID")),
		TemplateLanguage: strings.TrimSpace(getenv("RAK_WHATSAPP_TEMPLATE_LANGUAGE")),
	}
	var problems []string
	off := func(problem string) {
		problems = append(problems, problem+": RAK is not on WhatsApp")
		w.APIKey, w.WebhookSecret = "", ""
	}
	if raw := strings.TrimSpace(getenv("RAK_WHATSAPP_NUMBER")); raw != "" {
		digits := strings.Map(func(r rune) rune {
			if r == '+' || r == ' ' || r == '-' {
				return -1
			}
			return r
		}, raw)
		if !whatsappNumber.MatchString(digits) {
			off(fmt.Sprintf("RAK_WHATSAPP_NUMBER is %q: it must be the number's digits, its country's code first (919876543210)", raw))
		}
		w.Number = digits
	}
	if raw := strings.TrimSpace(getenv("SHOTS_URL")); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			// The pictures alone are off: a design is sent in words.
			problems = append(problems, fmt.Sprintf("SHOTS_URL is %q: it must be the shots service's address, http or https with a host: designs are sent on WhatsApp in words", raw))
		} else {
			w.ShotsURL = strings.TrimRight(raw, "/")
		}
	}
	if w.PhoneNumberID != "" && !whatsappNumberID.MatchString(w.PhoneNumberID) {
		off(fmt.Sprintf("RAK_WHATSAPP_PHONE_NUMBER_ID is %q: it is the number's ID, digits alone", w.PhoneNumberID))
	}
	if w.TemplateLanguage == "" {
		w.TemplateLanguage = "en"
	} else if !templateLanguage.MatchString(w.TemplateLanguage) {
		off(fmt.Sprintf("RAK_WHATSAPP_TEMPLATE_LANGUAGE is %q: it is a template's language code, such as en or en_US", w.TemplateLanguage))
	}
	switch secret := w.WebhookSecret; {
	case secret == "" && w.APIKey != "":
		problems = append(problems, "RAK_WHATSAPP_WEBHOOK_SECRET is not set: RAK is not on WhatsApp (openssl rand -hex 32, kept as an infrastructure secret)")
	case secret == "":
	case len(secret) < MinSecretLen:
		off(fmt.Sprintf("RAK_WHATSAPP_WEBHOOK_SECRET is %d characters; it must be %d at least (openssl rand -hex 32)", len(secret), MinSecretLen))
	case !whatsappSecret.MatchString(secret):
		off("RAK_WHATSAPP_WEBHOOK_SECRET has characters other than letters, digits, - and _ (openssl rand -hex 32)")
	case w.APIKey == "":
		problems = append(problems, "FAST2SMS_API_KEY is not set, and RAK_WHATSAPP_WEBHOOK_SECRET is: RAK is not on WhatsApp")
	}
	return w, problems
}

// notifications reads the push and email settings. What is wrong turns
// that one off, and is said: notifications never stop RAK.
func notifications(getenv Getenv, publicURL string, secret []byte) (key, subject string, smtp SMTP, problems []string) {
	key = strings.TrimSpace(getenv("RAK_VAPID_PRIVATE_KEY"))
	subject = strings.TrimSpace(getenv("RAK_VAPID_SUBJECT"))
	if key != "" {
		if _, err := push.ParsePrivateKey(key); err != nil {
			// The error never quotes the key.
			problems = append(problems, "RAK_VAPID_PRIVATE_KEY cannot be read ("+err.Error()+"): pushes are off; make one with api/cmd/vapid-keygen")
			key = ""
		}
		if subject == "" && strings.HasPrefix(publicURL, "https://") {
			subject = publicURL
		}
		if err := push.CheckSubject(subject); key != "" && err != nil {
			problems = append(problems, fmt.Sprintf("RAK_VAPID_SUBJECT is %q: it must be a mailto: or https: address; pushes are off", subject))
			key = ""
		}
	}
	if key == "" {
		subject = ""
	}

	smtp = SMTP{
		Host:     strings.TrimSpace(getenv("RAK_SMTP_HOST")),
		Username: strings.TrimSpace(getenv("RAK_SMTP_USERNAME")),
		Password: getenv("RAK_SMTP_PASSWORD"),
		From:     strings.TrimSpace(getenv("RAK_SMTP_FROM")),
		FromName: strings.TrimSpace(getenv("RAK_SMTP_FROM_NAME")),
		Port:     587,
	}
	if smtp.Host == "" {
		smtp.Host = "smtp.gmail.com"
	}
	if smtp.FromName == "" {
		smtp.FromName = "RAK"
	}
	off := func(problem string) {
		problems = append(problems, problem+": emails are off")
		smtp.Username, smtp.Password = "", ""
	}
	if v := strings.TrimSpace(getenv("RAK_SMTP_PORT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			off(fmt.Sprintf("RAK_SMTP_PORT is %q: it must be a port number (587, or 465)", v))
		}
		smtp.Port = n
	}
	if smtp.Username == "" || smtp.Password == "" {
		// Off, as it is meant to be until both are set; one alone is said.
		if smtp.Username != "" {
			problems = append(problems, "RAK_SMTP_PASSWORD is not set, and RAK_SMTP_USERNAME is: emails are off")
		} else if smtp.Password != "" {
			problems = append(problems, "RAK_SMTP_USERNAME is not set, and RAK_SMTP_PASSWORD is: emails are off")
		}
		smtp.Username, smtp.Password = "", ""
		return key, subject, smtp, problems
	}
	if smtp.From == "" {
		smtp.From = smtp.Username
	}
	if _, err := mail.ParseAddress(smtp.From); err != nil || strings.ContainsAny(smtp.From, "<>\r\n ") {
		off(fmt.Sprintf("RAK_SMTP_FROM is %q: it must be an email address alone", smtp.From))
	}
	if len(secret) == 0 {
		off("RAK_SESSION_SECRET is not set: an email's unsubscribe link is signed with it")
	}
	return key, subject, smtp, problems
}

// engine reads what the orchestrator needs; whatever is missing or wrong is a
// reason it does not run.
func engine(getenv Getenv) (Inframan, GitHub, []string) {
	r := reader{get: getenv}
	in := Inframan{
		URL:              r.url("INFRAMAN_URL", true, false),
		InstanceID:       r.required("INFRAMAN_INSTANCE_ID", "the Inframan instance RAK builds on"),
		Token:            strings.TrimSpace(getenv("INFRAMAN_TOKEN")),
		InfrastructureID: r.required("RAK_INFRASTRUCTURE_ID", "the infrastructure every project runs on"),
		PipelineID:       strings.TrimSpace(getenv("RAK_INFRAMAN_PIPELINE_ID")),
		GitHubAppID:      strings.TrimSpace(getenv("RAK_INFRAMAN_GITHUB_APP_ID")),
	}
	gh := GitHub{
		Org:            r.required("RAK_GITHUB_ORG", "the organization RAK's GitHub App makes repositories in"),
		AppID:          r.id("RAK_GITHUB_APP_ID"),
		InstallationID: r.id("RAK_GITHUB_INSTALLATION_ID"),
	}
	key := getenv("RAK_GITHUB_APP_PRIVATE_KEY")
	// A secret kept on one line holds its line breaks as the two characters \n.
	if strings.Contains(key, `\n`) && !strings.Contains(key, "\n") {
		key = strings.ReplaceAll(key, `\n`, "\n")
	}
	switch {
	case strings.TrimSpace(key) == "":
		r.fail("RAK_GITHUB_APP_PRIVATE_KEY is not set: the GitHub App's private key, in PEM")
	case !strings.Contains(key, "-----BEGIN"):
		r.fail("RAK_GITHUB_APP_PRIVATE_KEY is not a PEM private key (it has no -----BEGIN line)")
	default:
		gh.PrivateKeyPEM = []byte(key)
	}
	return in, gh, r.problems
}

type reader struct {
	get      Getenv
	problems Problems
}

func (r *reader) fail(problem string) { r.problems = append(r.problems, problem) }

func (r *reader) required(name, what string) string {
	v := strings.TrimSpace(r.get(name))
	if v == "" {
		r.fail(name + " is not set: " + what)
	}
	return v
}

// url reads an absolute http(s) URL, its trailing slash dropped. A public
// one's scheme is https, but for a development address on localhost.
func (r *reader) url(name string, required, public bool) string {
	v := strings.TrimSpace(r.get(name))
	if v == "" {
		if required {
			r.fail(name + " is not set")
		}
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		r.fail(fmt.Sprintf("%s is %q: it must be an http or https address, with no user, query or fragment", name, v))
		return ""
	}
	if public {
		if u.Path != "" && u.Path != "/" {
			r.fail(fmt.Sprintf("%s is %q: it must be an origin, with no path", name, v))
			return ""
		}
		if u.Scheme != "https" && !isLocal(u.Hostname()) {
			r.fail(fmt.Sprintf("%s is %q: it must be https (http only for localhost)", name, v))
			return ""
		}
	}
	return strings.TrimSuffix(v, "/")
}

func isLocal(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".localhost")
}

func (r *reader) boolean(name string) bool {
	v := strings.TrimSpace(r.get(name))
	if v == "" {
		return false
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.fail(fmt.Sprintf("%s is %q: it must be true or false", name, v))
	}
	return b
}

func (r *reader) positive(name string, def int) int {
	v := strings.TrimSpace(r.get(name))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		r.fail(fmt.Sprintf("%s is %q: it must be a whole number, 1 or more", name, v))
		return def
	}
	return n
}

// nonNegative reads a whole number, 0 or more.
func (r *reader) nonNegative(name string, def int64) int64 {
	v := strings.TrimSpace(r.get(name))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		r.fail(fmt.Sprintf("%s is %q: it must be a whole number, 0 or more", name, v))
		return def
	}
	return n
}

// rupees reads whole rupees, 0 or more, as paise.
func (r *reader) rupees(name string, def int64) int64 {
	return r.nonNegative(name, def) * 100
}

// rates reads the rates credits are counted at, each its default where unset.
func (r *reader) rates() plans.Rates {
	return plans.Rates{
		PaisePerDollar: int64(r.positive("RAK_PAISE_PER_DOLLAR", int(plans.DefaultRates.PaisePerDollar))),
		PaisePerCredit: int64(r.positive("RAK_PAISE_PER_CREDIT", int(plans.DefaultRates.PaisePerCredit))),
		SMSPaise:       r.nonNegative("RAK_SMS_PAISE", plans.DefaultRates.SMSPaise),
	}
}

// duration reads a Go duration ("5m"), above nothing.
func (r *reader) duration(name string, def time.Duration) time.Duration {
	v := strings.TrimSpace(r.get(name))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		r.fail(fmt.Sprintf("%s is %q: it must be a duration, as 5m or 90s", name, v))
		return def
	}
	return d
}

// list reads values with a comma between each, each trimmed, none empty.
// installName is an app store install's name: a DNS label.
var installName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// install is the name of an app store install on the infrastructure, ""
// where it is not set.
func (r *reader) install(name string) string {
	v := strings.TrimSpace(r.get(name))
	if v != "" && !installName.MatchString(v) {
		r.fail(fmt.Sprintf("%s is %q: it must be an install's name, lower-case letters, digits and hyphens", name, v))
		return ""
	}
	return v
}

func (r *reader) list(name string) []string {
	var out []string
	for _, v := range strings.Split(r.get(name), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (r *reader) id(name string) int64 {
	v := strings.TrimSpace(r.get(name))
	if v == "" {
		r.fail(name + " is not set")
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		r.fail(fmt.Sprintf("%s is %q: it must be GitHub's number for it", name, v))
		return 0
	}
	return n
}

func (r *reader) port() int {
	v := strings.TrimSpace(r.get("PORT"))
	if v == "" {
		return 8080
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		r.fail(fmt.Sprintf("PORT is %q: it must be a port number", v))
		return 8080
	}
	return n
}

// ErrNoSignIn is said at start where neither sign-in is on: nothing is wrong,
// but no one can sign in.
var ErrNoSignIn = errors.New("neither GOOGLE_CLIENT_ID nor RAK_DEV_LOGIN=true is set: no one can sign in")

// SignInWarning is ErrNoSignIn where it applies.
func (c Config) SignInWarning() error {
	if !c.GoogleEnabled() && !c.DevLogin {
		return ErrNoSignIn
	}
	return nil
}
