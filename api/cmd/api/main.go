// Command api is RAK's backend for its web app: customers, their projects,
// the planner's conversations, and the orchestrator's loop.
//
// The web API is what it must serve. The orchestrator beside it runs where
// Inframan and RAK's GitHub App can be reached as configured; where they
// cannot, the api says why and serves the web API all the same.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	sdk "github.com/inframan-tech/inframan-go"

	"github.com/og-inframan/rak/api/cmd/internal/serve"
	"github.com/og-inframan/rak/api/internal/android"
	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/billing"
	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/dataimport"
	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/mail"
	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/orchestrator"
	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/previews"
	"github.com/og-inframan/rak/api/internal/push"
	"github.com/og-inframan/rak/api/internal/reference"
	"github.com/og-inframan/rak/api/internal/shots"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/web"
	"github.com/og-inframan/rak/api/internal/whatsapp"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	switch role := os.Getenv(serve.RoleEnv); role {
	case "mcp":
		log := serve.Logger("rak-mcp")
		serve.Exit(log, serve.MCP(ctx, os.Getenv, log))
	case "", "api":
		log := serve.Logger("rak-api")
		serve.Exit(log, run(ctx, os.Getenv, log))
	default:
		log := serve.Logger("rak-api")
		serve.Exit(log, &serve.SettingsError{Err: fmt.Errorf("%s is %q: it must be api or mcp", serve.RoleEnv, role)})
	}
}

func run(ctx context.Context, getenv config.Getenv, log *slog.Logger) error {
	cfg, err := config.LoadAPI(getenv)
	if err != nil {
		return &serve.SettingsError{Err: err}
	}
	if w := cfg.SignInWarning(); w != nil {
		log.Warn(w.Error())
	}
	if cfg.DevLogin {
		log.Warn("RAK_DEV_LOGIN is on: anyone can sign in as anyone; this is for development alone")
	}
	// Listening from the first moment, behind its readiness check, so a pod
	// that waits for a database connection is never killed for it.
	srv := serve.Start(ctx, fmt.Sprintf(":%d", cfg.Port), log, 25*time.Second)
	st, err := serve.OpenStore(srv.Context(), serve.Pool(cfg.DatabaseURL, serve.APIConns), log)
	if err != nil {
		return srv.Fail(fmt.Errorf("the database could not be opened: %w", err))
	}
	defer st.Close()

	au := auth.New(auth.Config{
		PublicURL:          cfg.PublicURL,
		GoogleClientID:     cfg.GoogleClientID,
		GoogleClientSecret: cfg.GoogleClientSecret,
		StateSecret:        cfg.SessionSecret,
		DevLogin:           cfg.DevLogin,
		Logger:             log,
	}, st)
	wc := webConfig(cfg, log)
	bot := newWhatsApp(cfg, st, au, log.With("part", "whatsapp"))
	notifier := newNotifier(cfg, st, log.With("part", "notify"), &wc, bot)
	full := planner.NewClient(cfg.PlannerURL)
	// A Free project's Pro preview is made when its customer asks for it in
	// "What Go Pro builds next" (internal/previews): two designs, so by the
	// designer where RAK has one, else by the full planner.
	pro := previews.New(previews.Config{Projects: cfg.ProPreviewProjects, Log: log.With("part", "previews")}, st,
		previewPlanner(wc, full))
	if cfg.ProPreviewProjects == 0 {
		log.Warn("RAK_PRO_PREVIEW_PROJECTS is 0: no project is made Pro previews")
	}
	wc.ProPreviews = pro
	gh := projectGitHub(cfg, log)
	references(&wc, cfg, gh, log)
	androidApps(&wc, cfg, gh, log)
	appPayments(&wc, cfg, gh, log)
	if gh != nil {
		// Set only where there is one: an interface holding a nil App is not
		// nil.
		wc.BuilderGitHub = gh
	}
	keeper := domainKeeper(cfg, st, gh, log.With("part", "domains"))
	if keeper != nil {
		wc.Domains = keeper
	}
	if bot != nil {
		// A retry's answer to a message sent on WhatsApp is told there too.
		wc.Answers = bot
	}
	// Bring your data: a customer's records sent to their live app, each
	// import's rows in the background (internal/dataimport).
	imports := dataimport.NewRunner(dataimport.RunnerConfig{Imports: st, Projects: st, KitSecret: cfg.SessionSecret,
		Log: log.With("part", "imports")})
	wc.DataImports = imports
	h := web.New(wc, st, full, au)
	// RAK on WhatsApp asks the web API as each person who writes; its own
	// routes (the webhook, Connect WhatsApp, its sign-in links) beside the
	// web API's.
	bot.SetWeb(h)
	// What a release brought, told by Inframan's release webhook
	// (internal/whatsnew).
	news := newWhatsNew(cfg, st, bot, log.With("part", "whatsnew"))
	root := http.NewServeMux()
	bot.Routes(root)
	news.Routes(root)
	root.Handle("/", h)

	engineCtx, stopEngine := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		runWhatsNew(engineCtx, news, log.With("part", "whatsnew"))
	}()
	go func() {
		defer wg.Done()
		runEngine(engineCtx, cfg, st, log.With("part", "orchestrator"))
	}()
	go func() {
		defer wg.Done()
		pro.Run(engineCtx)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		imports.Run(engineCtx)
	}()
	if notifier != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runNotifier(engineCtx, notifier, log.With("part", "notify"))
		}()
	}
	if bot.On() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runWhatsApp(engineCtx, bot, log.With("part", "whatsapp"))
		}()
	}
	if keeper != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runDomains(engineCtx, keeper, log.With("part", "domains"))
		}()
	}

	srv.Ready(root)
	err = srv.Wait()
	stopEngine()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		log.Warn("the orchestrator did not stop in time; its builds' leases let another replica take them")
	}
	return err
}

// webConfig is the web API's settings: its limits, and the plans and credits
// it holds work to (docs/plans/plans-and-credits.md).
func webConfig(cfg config.Config, log *slog.Logger) web.Config {
	wc := web.Config{
		MaxApps:            cfg.MaxApps,
		Rates:              cfg.Rates,
		KnativeReady:       cfg.KnativeReady,
		FullDesignsForLite: cfg.FullDesignsForLite,
		AdminEmails:        cfg.AdminEmails,
		// The admin console links a build's run in Inframan's console, which
		// INFRAMAN_URL is with /api after it.
		InframanConsoleURL: strings.TrimSuffix(strings.TrimRight(cfg.Inframan.URL, "/"), "/api"),
		FreeDayCapPaise:    cfg.FreeDayCapPaise,
		FreeMonthCapPaise:  cfg.FreeMonthCapPaise,
		// The kit hashes test numbers' codes with the secret it makes app
		// keys from, which is RAK's session secret.
		KitKeySecret: cfg.SessionSecret,
		Logger:       log,
	}
	if cfg.PlannerLiteURL != "" {
		// Set only where there is one: an interface holding a nil client
		// is not nil, and every light plan would be sent to it.
		wc.LitePlanner = planner.NewClient(cfg.PlannerLiteURL)
	} else {
		log.Warn("PLANNER_LITE_URL is not set: every project is planned by the full planner")
	}
	if cfg.DesignerURL != "" {
		// Likewise: set only where there is one, or every design turn would
		// be sent to a client of nowhere.
		wc.Designer = planner.NewClient(cfg.DesignerURL)
	} else {
		log.Warn("DESIGNER_URL is not set: the full planner makes every design")
	}
	if cfg.PaymentsReady() {
		// Set only where Razorpay is configured: an interface holding a nil
		// client is not nil, and the site would offer payments it cannot take.
		wc.Payments = billing.NewRazorpay(cfg.Razorpay.KeyID, cfg.Razorpay.KeySecret, cfg.Razorpay.WebhookSecret)
	} else {
		log.Warn("Razorpay is not configured: the site offers no payments, only a way to write to RAK")
	}
	return wc
}

// projectGitHub is RAK's GitHub App, through which the web API reads a
// project's own repository and writes an Android app's assetlinks.json to
// it; nil where it is not configured, or cannot be made.
func projectGitHub(cfg config.Config, log *slog.Logger) githubapp.GitHub {
	if cfg.GitHub.AppID == 0 || cfg.GitHub.InstallationID == 0 || len(cfg.GitHub.PrivateKeyPEM) == 0 || cfg.GitHub.Org == "" {
		log.Warn("RAK's GitHub App is not configured: attached repositories are read anonymously, a project's own app is not read, " +
			"and no Android app's assetlinks.json is written")
		return nil
	}
	gh, err := githubapp.NewApp(githubapp.Config{
		AppID:          cfg.GitHub.AppID,
		InstallationID: cfg.GitHub.InstallationID,
		PrivateKeyPEM:  cfg.GitHub.PrivateKeyPEM,
		Org:            cfg.GitHub.Org,
	})
	if err != nil {
		log.Warn("attached repositories are read anonymously, and no Android app's assetlinks.json is written: "+
			"RAK's GitHub App could not be made", "error", err.Error())
		return nil
	}
	return gh
}

// references is what the web API reads repositories with, as a customer
// attaches an existing app to adapt (docs/plans/adapt-existing-app.md):
// public repositories, asked of GitHub's API with RAK's GitHub App's
// installation token where the App is configured (its rate limit), else
// anonymously; private ones with the customer's own token alone; and,
// through the App (gh, nil for none), a project's own repository.
func references(wc *web.Config, cfg config.Config, gh githubapp.GitHub, log *slog.Logger) {
	reader := &reference.Reader{}
	wc.References, wc.OwnGitHubOrg = reader, cfg.GitHub.Org
	if gh == nil {
		return
	}
	wc.ProjectFiles = gh
	if app, ok := gh.(*githubapp.App); ok {
		reader.Token = app.Token
	}
}

// androidApps is how the web API makes an Android app of a live app
// (docs/plans/android-app.md): RAK's Android service (ANDROID_URL), the
// upload keys sealed with a key made from the session secret, and each
// app's assetlinks.json written through RAK's GitHub App (gh) to the
// repository's default branch. Without the service or the secret it makes
// none.
func androidApps(wc *web.Config, cfg config.Config, gh githubapp.GitHub, log *slog.Logger) {
	if cfg.AndroidURL == "" {
		log.Warn("ANDROID_URL is not set: the site makes no Android apps")
		return
	}
	if len(cfg.SessionSecret) == 0 {
		log.Warn("RAK_SESSION_SECRET is not set: the site makes no Android apps, whose upload keys are sealed with it")
		return
	}
	client, err := android.NewClient(cfg.AndroidURL, nil)
	if err != nil {
		log.Warn("the site makes no Android apps: " + err.Error())
		return
	}
	wc.Android = web.AndroidConfig{Service: client, Secret: cfg.SessionSecret, Branch: "main"}
	if gh != nil {
		// Set only where there is one: an interface holding a nil App is not
		// nil.
		wc.Android.GitHub = gh
	}
}

// previewPlanner is the planner that makes the Pro previews, which are
// designs: the designer where RAK has one (web.Config.Designer), else the
// full planner.
func previewPlanner(wc web.Config, full planner.Client) planner.Client {
	if wc.Designer != nil {
		return wc.Designer
	}
	return full
}

// newWhatsApp is RAK on WhatsApp (docs/plans/whatsapp.md), through
// Fast2SMS's WhatsApp API on the account RAK Kit sends codes with: off
// (bot.On false, its routes saying so) where its settings are not set.
func newWhatsApp(cfg config.Config, st *store.Postgres, au *auth.Auth, log *slog.Logger) *whatsapp.Bot {
	for _, p := range cfg.WhatsAppProblems {
		log.Warn("whatsapp: " + p)
	}
	w := cfg.WhatsApp
	wcfg := whatsapp.Config{
		PhoneNumberID:    w.PhoneNumberID,
		Number:           w.Number,
		WebhookSecret:    []byte(w.WebhookSecret),
		PublicURL:        cfg.PublicURL,
		TemplateLanguage: w.TemplateLanguage,
		Auth:             au,
		Logger:           log,
	}
	if cfg.WhatsAppReady() {
		wcfg.Sender = whatsapp.NewClient(w.APIKey)
	} else if len(cfg.WhatsAppProblems) == 0 {
		log.Info("whatsapp: off: FAST2SMS_API_KEY and RAK_WHATSAPP_WEBHOOK_SECRET are not set")
	}
	// Designs as pictures: the shots service takes them, and their addresses
	// are signed with the session secret, as the bot's sign-in links' are
	// made from it.
	switch {
	case !cfg.WhatsAppReady():
	case w.ShotsURL == "":
		log.Warn("whatsapp: SHOTS_URL is not set: designs are sent in words, not as pictures")
	case len(cfg.SessionSecret) == 0:
		log.Warn("whatsapp: RAK_SESSION_SECRET is not set: designs are sent in words, not as pictures")
	default:
		wcfg.Shots, wcfg.ShotSecret = shots.New(w.ShotsURL), cfg.SessionSecret
	}
	return whatsapp.New(wcfg, st)
}

// runWhatsApp runs the bot until ctx ends, started again a minute after it
// stops: it is never the end of the web API.
func runWhatsApp(ctx context.Context, bot *whatsapp.Bot, log *slog.Logger) {
	for {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("whatsapp: the bot stopped; starting it again", "error", fmt.Sprint(v))
				}
			}()
			if err := bot.Run(ctx); err != nil && ctx.Err() == nil {
				log.Error("whatsapp: the bot stopped; starting it again", "error", err.Error())
			}
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// newNotifier is the notifier of a customer's moments
// (docs/plans/live-build/R4.md), with pushes where RAK has its VAPID key,
// emails where it has its SMTP server and WhatsApp where the bot is on, and
// what the web API offers of them; nil where it has none.
func newNotifier(cfg config.Config, st store.Store, log *slog.Logger, wc *web.Config, bot *whatsapp.Bot) *notify.Notifier {
	for _, p := range cfg.NotifyProblems {
		log.Warn(p)
	}
	ns, ok := st.(notify.Store)
	if !ok {
		log.Warn("the store keeps no notifications: pushes and emails are off")
		return nil
	}
	nc := notify.Config{PublicURL: cfg.PublicURL, Secret: cfg.SessionSecret, Logger: log}
	wc.Notify = web.NotifyConfig{Secret: cfg.SessionSecret, PublicURL: cfg.PublicURL}
	if cfg.PushReady() {
		keys, err := push.ParsePrivateKey(cfg.VAPIDPrivateKey)
		if err != nil {
			log.Warn("pushes are off: " + err.Error())
		} else {
			sender := &push.Sender{Keys: keys, Subject: cfg.VAPIDSubject}
			nc.Push, wc.Notify.Push = sender, sender
		}
	} else {
		log.Warn("RAK_VAPID_PRIVATE_KEY is not set: the site offers no pings to phones")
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
			log.Warn("emails are off: " + err.Error())
		} else {
			nc.Mail, wc.Notify.Email = m, true
		}
	} else {
		log.Warn("RAK_SMTP_USERNAME and RAK_SMTP_PASSWORD are not both set: RAK sends no emails")
	}
	if bot.On() {
		nc.WhatsApp = bot
	}
	n := notify.New(nc, ns)
	if !n.On() {
		return nil
	}
	return n
}

// runNotifier runs the notifier until ctx ends, started again a minute after
// a panic: it is never the end of the web API.
func runNotifier(ctx context.Context, n *notify.Notifier, log *slog.Logger) {
	for {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("the notifier stopped; starting it again", "error", fmt.Sprint(v))
				}
			}()
			_ = n.Run(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// appPayments is how the web API connects a customer's own Razorpay
// account to their app (web/app_payments.go): the keys kept as Inframan's
// infrastructure secrets, over the SDK as the orchestrator calls Inframan,
// checked with Razorpay first, and the switch committed by RAK's GitHub
// App. Without Inframan's settings or the GitHub App, none is connected.
func appPayments(wc *web.Config, cfg config.Config, gh githubapp.GitHub, log *slog.Logger) {
	if !cfg.EngineReady() || gh == nil {
		log.Warn("customers' apps cannot connect Razorpay here: Inframan's settings or RAK's GitHub App are not set")
		return
	}
	tokens := sdk.GoogleWorkloadIdentity(cfg.Inframan.URL, cfg.Inframan.InstanceID)
	if cfg.Inframan.Token != "" {
		tokens = sdk.StaticToken(cfg.Inframan.Token)
	}
	client, err := sdk.New(cfg.Inframan.URL,
		sdk.WithInstance(cfg.Inframan.InstanceID),
		sdk.WithTokenSource(tokens),
		sdk.WithUserAgent("rak-api"))
	if err != nil {
		log.Error("customers' apps cannot connect Razorpay here: Inframan's client could not be made", "error", err.Error())
		return
	}
	secrets, _ := inframan.NewSDK(client).(inframan.Secrets)
	if secrets == nil {
		return
	}
	// A connection moves the app onto the engine image of now, as the
	// orchestrator gives a new app its server (runEngine's engineImages).
	images := engine.NewImages(client, engine.ImageOptions{
		InfrastructureID: cfg.Inframan.InfrastructureID,
		Application:      os.Getenv("INFRAMAN_APP_NAME"),
	})
	wc.AppPayments = web.AppPaymentsConfig{
		Secrets:          secrets,
		InfrastructureID: cfg.Inframan.InfrastructureID,
		GitHub:           gh,
		Branch:           "main",
		Keys:             billing.KeyChecker{},
		EngineImage:      images.Image,
	}
}

// runEngine runs the orchestrator until ctx ends: made where its settings
// allow, started again when it stops, never the web API's to wait on.
func runEngine(ctx context.Context, cfg config.Config, st store.Store, log *slog.Logger) {
	if !cfg.EngineReady() {
		log.Warn("the orchestrator is not running: its settings are incomplete; the web API serves without it",
			"problems", strings.Join(cfg.EngineProblems, "; "))
		return
	}
	tokens := sdk.GoogleWorkloadIdentity(cfg.Inframan.URL, cfg.Inframan.InstanceID)
	if cfg.Inframan.Token != "" {
		log.Warn("INFRAMAN_TOKEN is set: RAK signs in to Inframan with it, not its cloud identity; this is for development alone")
		tokens = sdk.StaticToken(cfg.Inframan.Token)
	}
	client, err := sdk.New(cfg.Inframan.URL,
		sdk.WithInstance(cfg.Inframan.InstanceID),
		sdk.WithTokenSource(tokens),
		sdk.WithUserAgent("rak-api"))
	if err != nil {
		log.Error("the orchestrator is not running: Inframan's client could not be made", "error", err.Error())
		return
	}
	gh, err := githubapp.NewApp(githubapp.Config{
		AppID:          cfg.GitHub.AppID,
		InstallationID: cfg.GitHub.InstallationID,
		PrivateKeyPEM:  cfg.GitHub.PrivateKeyPEM,
		Org:            cfg.GitHub.Org,
	})
	if err != nil {
		log.Error("the orchestrator is not running: RAK's GitHub App could not be made", "error", err.Error())
		return
	}
	// A new app's server is rak-engine, its image FROM RAK's own engine
	// service's, read from what that service serves (docs/plans/engine-switch.md).
	engineImages := engine.NewImages(client, engine.ImageOptions{
		InfrastructureID: cfg.Inframan.InfrastructureID,
		Application:      os.Getenv("INFRAMAN_APP_NAME"),
	})
	// A move onto rak-engine checks the app's app.yaml with the engine's
	// tools (ENGINE_TOOLS_URL); without them a move fails at once.
	var moves orchestrator.MoveEngine
	if cfg.EngineToolsURL != "" {
		tools, err := engine.NewTools(cfg.EngineToolsURL, nil)
		if err != nil {
			log.Error("moves onto rak-engine fail at once: the engine's tools' address is not one", "error", err.Error())
		} else {
			moves = moveEngine{images: engineImages, tools: tools}
		}
	} else {
		log.Warn("moves onto rak-engine fail at once: ENGINE_TOOLS_URL is not set")
	}
	orch := orchestrator.New(orchestrator.Config{
		InfrastructureID: cfg.Inframan.InfrastructureID,
		PipelineID:       cfg.Inframan.PipelineID,
		GitHubAppID:      cfg.Inframan.GitHubAppID,
		KitURL:           cfg.KitPublicURL,
		KitKeySecret:     cfg.SessionSecret,
		RAKOrigin:        cfg.PublicURL,
		Branch:           "main",
		Worker:           workerName(),
		Poll:             10 * time.Second,
		StepsInOneRun:    cfg.StepsInOneRun,
		AcceptanceFirst:  cfg.AcceptanceFirst,
		Rates:            cfg.Rates,
		KnativeReady:     cfg.KnativeReady,
		PlanSyncEvery:    cfg.PlanSyncEvery,
		FreeDBInstall:    cfg.FreeDBInstall,
		OwnAppDatabases:  cfg.OwnAppDatabases,
		EngineImage:      engineImages.Image,
		// A move onto rak-engine is made with the engine's image and its
		// tools (the check and the format), RAK's engine service's; with no
		// tools a move an admin asks for fails at once and changes nothing.
		MoveEngine: moves,
	}, st, inframan.NewSDK(client), gh)

	// The plan sync keeps every project's repository in its owner's plan's
	// shape, beside the builds; the moves onto rak-engine an admin asked
	// for are started one at a time.
	go runPlanSync(ctx, orch, log)
	go runEngineMigrations(ctx, orch, log)
	// The investigations of reported bugs (docs/plans/haiku-checker.md):
	// a customer's a change fixes, which its build waits for, and an
	// operator's from the admin console or its API.
	go runInvestigations(ctx, orch, log)

	wait := time.Minute
	for {
		started := time.Now()
		err := runOnce(ctx, orch)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 30*time.Minute {
			wait = time.Minute // it ran a good while: start again soon
		}
		log.Error("the orchestrator stopped; starting it again", "error", errText(err), "in", wait.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 10*time.Minute)
	}
}

// runPlanSync runs the plan sync until ctx ends, started again a minute
// after it stops: a panic of it is not the end of the web API.
func runPlanSync(ctx context.Context, engine *orchestrator.Engine, log *slog.Logger) {
	for {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("the plan sync stopped; starting it again", "error", fmt.Sprint(v))
				}
			}()
			_ = engine.RunPlanSync(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// runInvestigations runs the investigations queued until ctx ends, started
// again a minute after it stops.
func runInvestigations(ctx context.Context, engine *orchestrator.Engine, log *slog.Logger) {
	for {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("the investigations stopped; starting them again", "error", fmt.Sprint(v))
				}
			}()
			_ = engine.RunInvestigations(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// runEngineMigrations starts the moves onto rak-engine an admin asked for,
// one at a time, until ctx ends, started again a minute after it stops.
func runEngineMigrations(ctx context.Context, engine *orchestrator.Engine, log *slog.Logger) {
	for {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("the moves onto the engine stopped; starting them again", "error", fmt.Sprint(v))
				}
			}()
			_ = engine.RunEngineMigrations(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// runOnce is the orchestrator's Run, a panic of its an error rather than the
// end of the web API.
func runOnce(ctx context.Context, engine *orchestrator.Engine) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v", v)
		}
	}()
	err = engine.Run(ctx)
	if err == nil {
		err = errors.New("Run returned while it should have run")
	}
	return err
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// workerName is this process in the builds it claims: its pod's name.
func workerName() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "rak-api-" + hex.EncodeToString(b[:])
}
