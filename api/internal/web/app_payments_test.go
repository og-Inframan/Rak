package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/og-inframan/rak/api/internal/billing"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// An app's online payments through its owner's own Razorpay account: the
// card, the connection (the keys checked, kept as Inframan's secrets, the
// switch committed) and its undoing, against fakes of Inframan, Razorpay and
// RAK's GitHub App, on Postgres.

// fakeSecrets is Inframan's infrastructure secrets.
type fakeSecrets struct {
	mu      sync.Mutex
	kept    map[string]string // infra/name -> value
	refuse  bool
	deleted []string
}

func (f *fakeSecrets) SetSecret(_ context.Context, infra, name, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse {
		return inframan.ErrSecretsNotAllowed
	}
	f.kept[infra+"/"+name] = value
	return nil
}

func (f *fakeSecrets) DeleteSecret(_ context.Context, infra, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, name)
	delete(f.kept, infra+"/"+name)
	return nil
}

// fakeKeys is Razorpay checking a key pair: it knows one secret.
type fakeKeys struct{ asked int }

func (f *fakeKeys) CheckKeys(_ context.Context, keyID, keySecret string) error {
	f.asked++
	if keySecret != "the-real-key-secret" {
		return billing.ErrKeysRefused
	}
	return nil
}

type paymentsRig struct {
	*rig
	secrets *fakeSecrets
	keys    *fakeKeys
	gh      *fakeAppRepo
	logs    *syncBuffer
	// engine is RAK's engine image of now, or the error reading it.
	engine    string
	engineErr error
}

// The engine image an app was given its server with, and RAK's of now.
var (
	oldEngine = "europe-docker.pkg.dev/p/rak/engine:v1@sha256:" + strings.Repeat("a", 64)
	nowEngine = "europe-docker.pkg.dev/p/rak/engine:v2@sha256:" + strings.Repeat("b", 64)
)

func newPaymentsRig(t *testing.T, plan plans.ID) *paymentsRig {
	t.Helper()
	sec := &fakeSecrets{kept: map[string]string{}}
	keys := &fakeKeys{}
	gh := newFakeAppRepo()
	logs := &syncBuffer{}
	pr := &paymentsRig{secrets: sec, keys: keys, gh: gh, logs: logs, engine: nowEngine}
	pr.rig = newRig(t, options{plan: plan, logger: slog.New(slog.NewTextHandler(logs, nil)),
		payments: AppPaymentsConfig{Secrets: sec, InfrastructureID: "infra-1", GitHub: gh, Keys: keys,
			EngineImage: func(context.Context) (string, error) { return pr.engine, pr.engineErr }}})
	return pr
}

// engineApp is a project of c's, live, whose server is rak-engine: its
// repository's inframan.yaml, app.yaml and Dockerfile as RAK wrote them,
// FROM the engine of before.
func (r *paymentsRig) engineApp(c *customer, name string) (store.Project, string, string) {
	r.t.Helper()
	pr := c.project(name)
	pr.Status, pr.LiveURL, pr.RepoFullName = store.ProjectLive, "https://"+pr.Slug+".example.live", "rak-apps/"+pr.Slug
	ctx := context.Background()
	if err := r.store.UpdateProject(ctx, pr); err != nil {
		r.t.Fatal(err)
	}
	if err := r.store.SetProjectBackend(ctx, pr.ID, store.BackendEngine); err != nil {
		r.t.Fatal(err)
	}
	pr.Backend = store.BackendEngine
	shape := "version: v1\napplications:\n  " + pr.Slug + ":\n    application: " + pr.Slug + "\n    namespace: " + pr.Slug +
		"\n\n    services:\n      web:\n        type: web\n        path: .\n        port: 8080\n        env:\n          RAK_KIT_URL: \"https://kit.example\"\n"
	appYAML := "app: " + pr.Slug + "\ntimezone: Asia/Kolkata\n\nroles:\n  owner:\n    from: staff\n"
	df, err := template.EngineDockerfile(oldEngine)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.gh.PutFiles(ctx, pr.RepoFullName, "main", map[string][]byte{
		"inframan.yaml": []byte(shape), "backend/app.yaml": []byte(appYAML), "Dockerfile": df}, "init"); err != nil {
		r.t.Fatal(err)
	}
	return pr, shape, appYAML
}

func (r *paymentsRig) file(pr store.Project, path string) string {
	r.t.Helper()
	f, err := r.gh.File(context.Background(), pr.RepoFullName, "main", path)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(f)
}

type paymentsAnswerJSON struct {
	Payments appPaymentsView `json:"payments"`
	Error    string          `json:"error"`
	Code     string          `json:"code"`
}

func (c *customer) payments(method, projectID string, body any) (int, paymentsAnswerJSON) {
	c.rig.t.Helper()
	var out paymentsAnswerJSON
	status := c.do(method, "/api/projects/"+projectID+"/payments", body, &out)
	return status, out
}

var goodKeys = map[string]string{"key_id": "rzp_test_AbCdEf123456", "key_secret": "the-real-key-secret", "webhook_secret": "hook-secret-1"}

func TestRazorpayIsConnectedAndDisconnected(t *testing.T) {
	r := newPaymentsRig(t, plans.Pro)
	c := r.customer("rosa@example.com")
	pr, shape, appYAML := r.engineApp(c, "Rosa's Bakery")

	status, got := c.payments("GET", pr.ID, nil)
	if status != 200 || !got.Payments.Available || got.Payments.Connected ||
		got.Payments.WebhookURL != pr.LiveURL+"/api/payments/razorpay/webhook" || len(got.Payments.WebhookEvents) == 0 {
		t.Fatalf("the card: %d %+v", status, got)
	}

	for body, code := range map[*map[string]string]string{
		{"key_id": "rzp_prod_123", "key_secret": "the-real-key-secret", "webhook_secret": "hook-secret-1"}:   "invalid_key_id",
		{"key_id": "rzp_test_AbCdEf123456", "key_secret": "", "webhook_secret": "hook-secret-1"}:             "invalid_key_secret",
		{"key_id": "rzp_test_AbCdEf123456", "key_secret": "the-real-key-secret", "webhook_secret": "ab"}:     "invalid_webhook_secret",
		{"key_id": "rzp_test_AbCdEf123456", "key_secret": "a-wrong-secret", "webhook_secret": "hook-secret"}: "keys_refused",
	} {
		if status, out := c.payments("PUT", pr.ID, *body); status != 400 || out.Code != code {
			t.Fatalf("%v: %d %+v", *body, status, out)
		}
	}
	if len(r.secrets.kept) != 0 || r.gh.committed() != 1 {
		t.Fatalf("a refused connection kept something: %v, %d commits", r.secrets.kept, r.gh.committed())
	}

	status, got = c.payments("PUT", pr.ID, goodKeys)
	if status != 200 || !got.Payments.Connected || got.Payments.Mode != "test" || got.Payments.ConnectedAt == nil {
		t.Fatalf("connected: %d %+v", status, got)
	}
	want := map[string]string{
		"infra-1/" + pr.Slug + "-razorpay-key-id":         "rzp_test_AbCdEf123456",
		"infra-1/" + pr.Slug + "-razorpay-key-secret":     "the-real-key-secret",
		"infra-1/" + pr.Slug + "-razorpay-webhook-secret": "hook-secret-1",
	}
	for k, v := range want {
		if r.secrets.kept[k] != v {
			t.Fatalf("kept %v, want %v", r.secrets.kept, want)
		}
	}
	f := r.file(pr, "inframan.yaml")
	if !strings.HasPrefix(f, shape) || !strings.Contains(f, "        secrets:\n          RAZORPAY_KEY_ID: \""+pr.Slug+"-razorpay-key-id\"\n") {
		t.Fatalf("inframan.yaml:\n%s", f)
	}
	if a := r.file(pr, "backend/app.yaml"); !strings.HasPrefix(a, appYAML) || !strings.HasSuffix(a, "payments:\n  provider: razorpay\n") {
		t.Fatalf("app.yaml:\n%s", a)
	}
	// In the same commit the app is moved onto the engine of now, which
	// takes payments: it keeps the one it was given its server with.
	if df, _ := template.EngineDockerfile(nowEngine); r.file(pr, "Dockerfile") != string(df) {
		t.Fatalf("the Dockerfile is not FROM the engine of now:\n%s", r.file(pr, "Dockerfile"))
	}
	if r.gh.committed() != 2 {
		t.Fatalf("%d commits, want one more", r.gh.committed())
	}
	// No key is kept by RAK, logged, or answered.
	for _, secret := range []string{"the-real-key-secret", "hook-secret-1"} {
		if strings.Contains(r.logs.String(), secret) {
			t.Fatalf("a key is logged: %s", r.logs.String())
		}
	}
	resp := c.request("GET", "/api/projects/"+pr.ID+"/payments", nil, true)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "rzp_test_") || strings.Contains(string(body), "the-real-key-secret") {
		t.Fatalf("a key is answered: %s", body)
	}

	// Connected again with live keys: the files have it, nothing is committed.
	live := map[string]string{"key_id": "rzp_live_AbCdEf123456", "key_secret": "the-real-key-secret", "webhook_secret": "hook-secret-2"}
	if status, got = c.payments("PUT", pr.ID, live); status != 200 || got.Payments.Mode != "live" || r.gh.committed() != 2 {
		t.Fatalf("live: %d %+v, %d commits", status, got, r.gh.committed())
	}

	// Another customer sees none of it.
	other := r.customer("eve@example.com")
	if status, _ := other.payments("GET", pr.ID, nil); status != 404 {
		t.Fatalf("another's project: %d", status)
	}

	// While a build runs, nothing is committed.
	pr.Status = store.ProjectChanging
	if err := r.store.UpdateProject(context.Background(), pr); err != nil {
		t.Fatal(err)
	}
	if status, out := c.payments("DELETE", pr.ID, nil); status != 409 || out.Code != "building" {
		t.Fatalf("while building: %d %+v", status, out)
	}
	pr.Status = store.ProjectLive
	if err := r.store.UpdateProject(context.Background(), pr); err != nil {
		t.Fatal(err)
	}

	status, got = c.payments("DELETE", pr.ID, nil)
	if status != 200 || got.Payments.Connected {
		t.Fatalf("disconnected: %d %+v", status, got)
	}
	if r.file(pr, "inframan.yaml") != shape || r.file(pr, "backend/app.yaml") != appYAML {
		t.Fatalf("the files are not as they were:\n%s\n%s", r.file(pr, "inframan.yaml"), r.file(pr, "backend/app.yaml"))
	}
	if len(r.secrets.kept) != 0 || len(r.secrets.deleted) != 3 {
		t.Fatalf("the secrets: kept %v, deleted %v", r.secrets.kept, r.secrets.deleted)
	}

	// RAK's engine cannot be read: nothing is kept or committed.
	r.engineErr = errors.New("the engine service serves nothing yet")
	commits := r.gh.committed()
	if status, out := c.payments("PUT", pr.ID, goodKeys); status != 502 || out.Code != "engine_unavailable" ||
		len(r.secrets.kept) != 0 || r.gh.committed() != commits {
		t.Fatalf("no engine: %d %+v, kept %v, %d commits", status, out, r.secrets.kept, r.gh.committed())
	}
}

func TestPaymentsAreThePaidPlansAndTheEngines(t *testing.T) {
	r := newPaymentsRig(t, plans.Free)
	c := r.customer("rosa@example.com")
	pr, _, _ := r.engineApp(c, "Rosa's Bakery")
	if status, got := c.payments("GET", pr.ID, nil); status != 200 || got.Payments.Available || got.Payments.Reason != "plan" || got.Payments.Plan != plans.GoLive {
		t.Fatalf("Free's card: %d %+v", status, got)
	}
	if status, out := c.payments("PUT", pr.ID, goodKeys); status != 402 || out.Code != "plan" {
		t.Fatalf("Free connects: %d %+v", status, out)
	}

	c.onPlan(plans.GoLive)
	d := r.customer("dev@example.com")
	d.onPlan(plans.GoLive)
	plain := d.project("No Server Yet")
	if status, got := d.payments("GET", plain.ID, nil); status != 200 || got.Payments.Reason != "no_server" {
		t.Fatalf("an app with no server: %d %+v", status, got)
	}
	if status, out := d.payments("PUT", plain.ID, goodKeys); status != 409 || out.Code != "no_server" {
		t.Fatalf("an app with no server connects: %d %+v", status, out)
	}
	if r.keys.asked != 0 || len(r.secrets.kept) != 0 {
		t.Fatal("a refused connection asked Razorpay or kept a key")
	}

	// Inframan refusing RAK the secrets keeps nothing and commits nothing.
	r.secrets.refuse = true
	status, out := c.payments("PUT", pr.ID, goodKeys)
	if status != 503 || out.Code != "secrets_not_allowed" || r.gh.committed() != 1 {
		t.Fatalf("secrets refused: %d %+v, %d commits", status, out, r.gh.committed())
	}
	if _, got := c.payments("GET", pr.ID, nil); got.Payments.Connected {
		t.Fatal("connected with no secrets kept")
	}
}

func TestPaymentsAreNotSetUpWithoutTheirParts(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	c := r.customer("rosa@example.com")
	pr := c.project("Rosa's Bakery")
	var out paymentsAnswerJSON
	if status := c.do("GET", "/api/projects/"+pr.ID+"/payments", nil, &out); status != 200 || out.Payments.Reason != "not_set_up" {
		t.Fatalf("not set up: %d %+v", status, out)
	}
	if status := c.do("PUT", "/api/projects/"+pr.ID+"/payments", goodKeys, &out); status != 503 || out.Code != "not_set_up" {
		t.Fatalf("connect: %d %+v", status, out)
	}
}
