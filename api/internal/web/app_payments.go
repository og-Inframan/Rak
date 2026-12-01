package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/billing"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// Online payments of a customer's app, through their own Razorpay account
// (the engine's payments: FORMAT.md, Payments). The project page's Payments
// section connects it: the key id, the key secret and the webhook secret,
// checked with Razorpay, kept by Inframan as the infrastructure's secrets
// named for the app (template.PaymentSecretsOf), and committed to the app's
// repository as RAK's own edit: web's secrets: naming them in
// inframan.yaml, and `payments: { provider: razorpay }` in backend/app.yaml,
// which turns the engine's payments on. The push releases the app. RAK
// keeps only that it is connected, the keys' mode and when
// (store.AppPayments): never a key, in its database, its logs or a chat.
// Disconnecting commits both out, and asks Inframan to forget the secrets.
//
// It is the paid plans' (plans.Plan.Payments) and the project's main app,
// whose server is rak-engine's: the engine is what takes the payments.
//
// It is apart from RAK's own payments (billing.go, config.Razorpay), which
// sell RAK's plans and credits into RAK's account: nothing here reads RAK's
// keys, and nothing there reads an owner's.

// AppPaymentsConfig is how the web API connects an app's Razorpay account; its
// zero value connects none, and the card says online payments are not set
// up here.
type AppPaymentsConfig struct {
	// Secrets is where the keys are kept: Inframan's infrastructure secrets.
	Secrets inframan.Secrets
	// InfrastructureID is the infrastructure every project runs on.
	InfrastructureID string
	// GitHub commits the two edits (RAK's GitHub App).
	GitHub AndroidRepo
	// Branch is the repositories' default branch ("main" where "").
	Branch string
	// Keys checks a key pair with Razorpay before it is kept; nil checks
	// none.
	Keys KeyChecker
	// EngineImage is RAK's engine image of now (engine.Images.Image): a
	// connection moves the app's Dockerfile onto it, as an app keeps the
	// engine it was given its server with and one from before payments
	// refuses them. Nil moves nothing.
	EngineImage func(ctx context.Context) (string, error)
}

// KeyChecker checks a key pair with Razorpay (billing.KeyChecker).
type KeyChecker interface {
	CheckKeys(ctx context.Context, keyID, keySecret string) error
}

// Why an app's payments cannot be connected now: the card's reason.
const (
	appPaymentsNotSetUp = "not_set_up"
	appPaymentsPlan     = "plan"
	appPaymentsNoServer = "no_server"
)

// Commit messages of RAK's own edits.
const (
	appPaymentsOnCommit  = "RAK: online payments with the owner's Razorpay account"
	appPaymentsOffCommit = "RAK: online payments with Razorpay taken out"
)

// appWebhookPath is where the engine takes Razorpay's webhook.
const appWebhookPath = "/api/payments/razorpay/webhook"

// appWebhookEvents are the events the owner turns on for it in Razorpay's
// dashboard.
var appWebhookEvents = []string{"payment.captured", "payment.failed", "order.paid", "refund.processed", "refund.failed"}

var (
	keyIDRE  = regexp.MustCompile(`^rzp_(test|live)_[A-Za-z0-9]{6,40}$`)
	secretRE = regexp.MustCompile(`^[\x21-\x7e]{6,128}$`)
)

func (s *Server) appPaymentsRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("GET /api/projects/{id}/payments", user(s.ownProject(s.handleGetAppPayments)))
	m.Handle("PUT /api/projects/{id}/payments", user(s.ownProject(s.handlePutAppPayments)))
	m.Handle("DELETE /api/projects/{id}/payments", user(s.ownProject(s.handleDeleteAppPayments)))
}

// appPaymentsSetUp says the web API can connect an app's payments.
func (s *Server) appPaymentsSetUp() bool {
	c := s.cfg.AppPayments
	_, ok := s.store.(store.AppPayments)
	return ok && c.Secrets != nil && c.GitHub != nil && c.InfrastructureID != ""
}

func (s *Server) appPaymentsBranch() string {
	if b := s.cfg.AppPayments.Branch; b != "" {
		return b
	}
	return "main"
}

// appPaymentsView is the card.
type appPaymentsView struct {
	// Available says a connection can be made or changed now; Reason why
	// not (appPaymentsPlan, appPaymentsNotSetUp, appPaymentsNoServer), Plan the
	// cheapest plan with payments where it is the plan.
	Available bool     `json:"available"`
	Reason    string   `json:"reason,omitempty"`
	Plan      plans.ID `json:"plan,omitempty"`
	PlanName  string   `json:"plan_name,omitempty"`
	Connected bool     `json:"connected"`
	Provider  string   `json:"provider,omitempty"`
	// Mode is the keys': test (no money moves) or live.
	Mode        string     `json:"mode,omitempty"`
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	// WebhookURL is the address the owner gives Razorpay's dashboard, and
	// WebhookEvents the events to turn on; "" before the app is live.
	WebhookURL    string   `json:"webhook_url"`
	WebhookEvents []string `json:"webhook_events"`
}

// appPaymentsReason is why the project's payments cannot be connected now,
// "" where they can.
func (s *Server) appPaymentsReason(ctx context.Context, pr store.Project) (string, error) {
	if !s.appPaymentsSetUp() {
		return appPaymentsNotSetUp, nil
	}
	a, err := s.store.Account(ctx, pr.UserID, s.cfg.Now())
	if err != nil {
		return "", err
	}
	if !plans.Of(a.Plan).Payments {
		return appPaymentsPlan, nil
	}
	if pr.Backend != store.BackendEngine || pr.RepoFullName == "" {
		return appPaymentsNoServer, nil
	}
	return "", nil
}

func appPaymentsPlanOf() plans.Plan {
	p, _ := plans.CheapestWith(func(p plans.Plan) bool { return p.Payments })
	return p
}

// appPaymentsAnswer is the project's card.
func (s *Server) appPaymentsAnswer(ctx context.Context, pr store.Project) (appPaymentsView, error) {
	reason, err := s.appPaymentsReason(ctx, pr)
	if err != nil {
		return appPaymentsView{}, err
	}
	v := appPaymentsView{Available: reason == "", Reason: reason, WebhookEvents: appWebhookEvents}
	if reason == appPaymentsPlan {
		p := appPaymentsPlanOf()
		v.Plan, v.PlanName = p.ID, p.Name
	}
	if base, _ := liveBase(pr.LiveURL); base != nil {
		v.WebhookURL = base.String() + appWebhookPath
	}
	if st, ok := s.store.(store.AppPayments); ok {
		c, err := st.AppPayment(ctx, pr.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return appPaymentsView{}, err
		default:
			at := c.ConnectedAt
			v.Connected, v.Provider, v.Mode, v.ConnectedAt = true, c.Provider, c.Mode, &at
		}
	}
	return v, nil
}

func (s *Server) handleGetAppPayments(w http.ResponseWriter, r *http.Request) {
	v, err := s.appPaymentsAnswer(r.Context(), projectOf(r))
	if err != nil {
		s.failed(w, "a project's payments could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": v})
}

// refuseAppPayments answers why the project's payments cannot be connected
// now, and says whether it did.
func (s *Server) refuseAppPayments(w http.ResponseWriter, reason string) bool {
	switch reason {
	case "":
		return false
	case appPaymentsNotSetUp:
		writeError(w, http.StatusServiceUnavailable, appPaymentsNotSetUp, "Online payments are not set up here yet.")
	case appPaymentsPlan:
		p := appPaymentsPlanOf()
		writeJSON(w, http.StatusPaymentRequired, map[string]any{
			"error": fmt.Sprintf("Online payments come with %s: upgrade to take payments in your app.", p.Name),
			"code":  appPaymentsPlan, "plan": p.ID, "upgrade": true,
		})
	case appPaymentsNoServer:
		writeError(w, http.StatusConflict, appPaymentsNoServer,
			"Your app takes payments once it has its server: connect Razorpay after the step that saves orders is live.")
	}
	return true
}

// buildingNow says a build of the project is under way: RAK's commit then
// would race the builder's own pull request.
func buildingNow(pr store.Project) bool {
	return pr.Status == store.ProjectBuilding || pr.Status == store.ProjectChanging
}

type appPaymentsRequest struct {
	KeyID         string `json:"key_id"`
	KeySecret     string `json:"key_secret"`
	WebhookSecret string `json:"webhook_secret"`
}

func (s *Server) handlePutAppPayments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	var in appPaymentsRequest
	if !readJSON(w, r, &in) {
		return
	}
	in.KeyID, in.KeySecret, in.WebhookSecret = strings.TrimSpace(in.KeyID), strings.TrimSpace(in.KeySecret), strings.TrimSpace(in.WebhookSecret)
	m := keyIDRE.FindStringSubmatch(in.KeyID)
	switch {
	case m == nil:
		writeError(w, http.StatusBadRequest, "invalid_key_id",
			"That is not a Razorpay key id: it starts with rzp_test_ or rzp_live_ (Razorpay's dashboard, Account & Settings, API keys).")
		return
	case !secretRE.MatchString(in.KeySecret):
		writeError(w, http.StatusBadRequest, "invalid_key_secret", "Paste the key secret Razorpay showed when the key was made.")
		return
	case !secretRE.MatchString(in.WebhookSecret):
		writeError(w, http.StatusBadRequest, "invalid_webhook_secret",
			"Choose a webhook secret of 6 characters or more, and give the same one to Razorpay's webhook.")
		return
	}
	mode := m[1]
	reason, err := s.appPaymentsReason(ctx, pr)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	if s.refuseAppPayments(w, reason) {
		return
	}
	if buildingNow(pr) {
		writeError(w, http.StatusConflict, "building", "Connect Razorpay once the build under way has finished.")
		return
	}
	if k := s.cfg.AppPayments.Keys; k != nil {
		switch err := k.CheckKeys(ctx, in.KeyID, in.KeySecret); {
		case errors.Is(err, billing.ErrKeysRefused):
			writeError(w, http.StatusBadRequest, "keys_refused", "Razorpay did not take that key id and secret: copy both again from its dashboard.")
			return
		case err != nil:
			s.log.Warn("payments: Razorpay could not check a customer's keys", "project", pr.ID, "error", err.Error())
			writeError(w, http.StatusBadGateway, "razorpay_unreachable", "Razorpay did not answer. Try again in a minute.")
			return
		}
	}
	cfg := s.cfg.AppPayments
	var image string
	if cfg.EngineImage != nil {
		if image, err = cfg.EngineImage(ctx); err != nil {
			s.log.Warn("payments: RAK's engine image could not be read", "project", pr.ID, "error", err.Error())
			writeError(w, http.StatusBadGateway, "engine_unavailable", "RAK could not read its engine just now. Try again in a minute.")
			return
		}
	}
	ss, err := template.PaymentSecretsOf(pr.Slug)
	if err != nil {
		s.failed(w, "a project's payment secrets could not be named", err)
		return
	}
	values := map[string]string{
		template.VarRazorpayKeyID:         in.KeyID,
		template.VarRazorpayKeySecret:     in.KeySecret,
		template.VarRazorpayWebhookSecret: in.WebhookSecret,
	}
	for _, sec := range ss {
		if err := cfg.Secrets.SetSecret(ctx, cfg.InfrastructureID, sec.Secret, values[sec.Var]); err != nil {
			if errors.Is(err, inframan.ErrSecretsNotAllowed) {
				s.log.Error("payments: Inframan refused RAK's service account the infrastructure's secrets", "project", pr.ID, "error", err.Error())
				writeError(w, http.StatusServiceUnavailable, "secrets_not_allowed",
					"RAK can't keep payment keys on its platform yet, so Razorpay can't be connected here just now. Nothing was kept.")
				return
			}
			s.log.Error("payments: a key could not be kept on Inframan", "project", pr.ID, "secret", sec.Secret, "error", err.Error())
			writeError(w, http.StatusBadGateway, "secrets_failed", "RAK could not keep the keys just now. Try again in a minute.")
			return
		}
	}
	if err := s.commitAppPayments(ctx, pr, ss, true, image); err != nil {
		s.log.Error("payments: the app's files could not be given its payments", "project", pr.ID, "error", err.Error())
		writeError(w, http.StatusBadGateway, "commit_failed", "RAK could not switch payments on in your app just now. Try again in a minute.")
		return
	}
	if _, err := s.store.(store.AppPayments).SetAppPayment(ctx, store.AppPayment{ProjectID: pr.ID, Provider: "razorpay", Mode: mode}); err != nil {
		s.failed(w, "a project's payments could not be kept", err)
		return
	}
	s.log.Info("payments: Razorpay connected", "project", pr.ID, "mode", mode)
	v, err := s.appPaymentsAnswer(ctx, pr)
	if err != nil {
		s.failed(w, "a project's payments could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": v})
}

func (s *Server) handleDeleteAppPayments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	if !s.appPaymentsSetUp() {
		s.refuseAppPayments(w, appPaymentsNotSetUp)
		return
	}
	if buildingNow(pr) {
		writeError(w, http.StatusConflict, "building", "Disconnect Razorpay once the build under way has finished.")
		return
	}
	ss, err := template.PaymentSecretsOf(pr.Slug)
	if err != nil {
		s.failed(w, "a project's payment secrets could not be named", err)
		return
	}
	if pr.RepoFullName != "" {
		if err := s.commitAppPayments(ctx, pr, ss, false, ""); err != nil {
			s.log.Error("payments: the app's payments could not be taken out of its files", "project", pr.ID, "error", err.Error())
			writeError(w, http.StatusBadGateway, "commit_failed", "RAK could not switch payments off in your app just now. Try again in a minute.")
			return
		}
	}
	// The app no longer names them: the secrets are forgotten, as far as
	// Inframan lets RAK. One left is harmless, and named again by the next
	// connection.
	cfg := s.cfg.AppPayments
	for _, sec := range ss {
		if err := cfg.Secrets.DeleteSecret(ctx, cfg.InfrastructureID, sec.Secret); err != nil {
			s.log.Warn("payments: a key's secret could not be forgotten on Inframan", "project", pr.ID, "secret", sec.Secret, "error", err.Error())
		}
	}
	if err := s.store.(store.AppPayments).DeleteAppPayment(ctx, pr.ID); err != nil {
		s.failed(w, "a project's payments could not be forgotten", err)
		return
	}
	s.log.Info("payments: Razorpay disconnected", "project", pr.ID)
	v, err := s.appPaymentsAnswer(ctx, pr)
	if err != nil {
		s.failed(w, "a project's payments could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": v})
}

// commitAppPayments commits the project's inframan.yaml and backend/app.yaml
// with its payments on (web's secrets naming ss, app.yaml's switch) or off,
// in one commit; nothing where all are so already. A file not there is
// left: an app with no app.yaml has no engine to switch. Turned on with an
// engine image (AppPaymentsConfig.EngineImage), the root Dockerfile is moved
// onto it in the same commit.
func (s *Server) commitAppPayments(ctx context.Context, pr store.Project, ss []template.PaymentSecret, on bool, image string) error {
	gh, branch := s.cfg.AppPayments.GitHub, s.appPaymentsBranch()
	files := map[string][]byte{}
	shape, err := gh.File(ctx, pr.RepoFullName, branch, "inframan.yaml")
	if err != nil {
		return fmt.Errorf("reading inframan.yaml: %w", err)
	}
	var out []byte
	var changed bool
	if on {
		out, changed, err = template.ApplyPaymentSecrets(shape, pr.Slug, ss)
	} else {
		out, changed, err = template.RemovePaymentSecrets(shape, pr.Slug, ss)
	}
	if err != nil {
		return err
	}
	if changed {
		files["inframan.yaml"] = out
	}
	appYAML, err := gh.File(ctx, pr.RepoFullName, branch, template.AppYAMLPath)
	switch {
	case err != nil && (on || !fileNotFound(err)):
		return fmt.Errorf("reading %s: %w", template.AppYAMLPath, err)
	case err == nil:
		if on {
			out, changed, err = template.ApplyPaymentsSwitch(appYAML)
		} else {
			out, changed, err = template.RemovePaymentsSwitch(appYAML)
		}
		if err != nil {
			return err
		}
		if changed {
			files[template.AppYAMLPath] = out
		}
	}
	if on && image != "" {
		df, err := gh.File(ctx, pr.RepoFullName, branch, template.DockerfilePath)
		switch {
		case err != nil && !fileNotFound(err):
			return fmt.Errorf("reading %s: %w", template.DockerfilePath, err)
		case err == nil:
			out, changed, err := template.RefreshEngineImage(df, image)
			if err != nil {
				return err
			}
			if changed {
				files[template.DockerfilePath] = out
			}
		}
	}
	if len(files) == 0 {
		return nil
	}
	msg := appPaymentsOnCommit
	if !on {
		msg = appPaymentsOffCommit
	}
	_, err = gh.PutFiles(ctx, pr.RepoFullName, branch, files, msg)
	return err
}

// fileNotFound says GitHub answered that a file is not there.
func fileNotFound(err error) bool {
	var s interface{ HTTPStatus() int }
	return errors.As(err, &s) && s.HTTPStatus() == http.StatusNotFound
}
