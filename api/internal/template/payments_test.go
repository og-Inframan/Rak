package template

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// An engine app given its owner's Razorpay keys: web's secrets name each,
// app.yaml says payments are on, and both come out again as they went in.
func TestPaymentsAreGivenAndTakenOut(t *testing.T) {
	files, _ := engineApp(t)
	ss, err := PaymentSecretsOf(slug)
	if err != nil {
		t.Fatal(err)
	}
	if ss[1].Var != "RAZORPAY_KEY_SECRET" || ss[1].Secret != slug+"-razorpay-key-secret" {
		t.Fatalf("secrets: %v", ss)
	}
	if _, err := PaymentSecretsOf("Not A Slug"); err == nil {
		t.Fatal("a slug that is not one")
	}

	file := files["inframan.yaml"]
	out, changed, err := ApplyPaymentSecrets(file, slug, ss)
	if err != nil || !changed {
		t.Fatalf("given: %v %v", changed, err)
	}
	var doc struct {
		Applications map[string]struct {
			Services map[string]struct {
				Secrets map[string]string `yaml:"secrets"`
			} `yaml:"services"`
		} `yaml:"applications"`
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	web := doc.Applications[slug].Services["web"].Secrets
	if len(web) != 3 || web["RAZORPAY_WEBHOOK_SECRET"] != slug+"-razorpay-webhook-secret" {
		t.Fatalf("web's secrets: %v", web)
	}
	if again, changed, err := ApplyPaymentSecrets(out, slug, ss); err != nil || changed || !bytes.Equal(again, out) {
		t.Fatalf("given twice: %v %v", changed, err)
	}
	// A secret named otherwise is named again; one of the app's own stays.
	edited := bytes.Replace(out, []byte(`"`+slug+`-razorpay-key-id"`), []byte(`"old-key"`), 1)
	edited = bytes.Replace(edited, []byte("        secrets:\n"), []byte("        secrets:\n          MAPS_KEY: \"maps\"\n"), 1)
	fixed, changed, err := ApplyPaymentSecrets(edited, slug, ss)
	if err != nil || !changed || !bytes.Contains(fixed, []byte(`RAZORPAY_KEY_ID: "`+slug+`-razorpay-key-id"`)) || !bytes.Contains(fixed, []byte("MAPS_KEY")) {
		t.Fatalf("named again: %v %v\n%s", changed, err, fixed)
	}
	kept, changed, err := RemovePaymentSecrets(fixed, slug, ss)
	if err != nil || !changed || bytes.Contains(kept, []byte("RAZORPAY")) || !bytes.Contains(kept, []byte("MAPS_KEY")) {
		t.Fatalf("taken out beside another: %v %v\n%s", changed, err, kept)
	}

	back, changed, err := RemovePaymentSecrets(out, slug, ss)
	if err != nil || !changed || !bytes.Equal(back, file) {
		t.Fatalf("taken out: %v %v\n%s", changed, err, back)
	}
	if _, changed, err := RemovePaymentSecrets(file, slug, ss); err != nil || changed {
		t.Fatalf("none to take out: %v %v", changed, err)
	}
	// The frontend alone has no server for the keys.
	if _, _, err := ApplyPaymentSecrets(rendered(t)["inframan.yaml"], slug, ss); !errors.Is(err, ErrNoServer) {
		t.Fatalf("the frontend alone: %v", err)
	}

	appYAML := files["backend/app.yaml"]
	on, changed, err := ApplyPaymentsSwitch(appYAML)
	if err != nil || !changed || !bytes.HasSuffix(on, []byte("payments:\n  provider: razorpay\n")) || !bytes.HasPrefix(on, appYAML) {
		t.Fatalf("on: %v %v\n%s", changed, err, on)
	}
	if again, changed, err := ApplyPaymentsSwitch(on); err != nil || changed || !bytes.Equal(again, on) {
		t.Fatalf("on twice: %v %v", changed, err)
	}
	off, changed, err := RemovePaymentsSwitch(on)
	if err != nil || !changed || !bytes.Equal(off, appYAML) {
		t.Fatalf("off: %v %v\n%q\n%q", changed, err, off, appYAML)
	}
	if _, changed, err := RemovePaymentsSwitch(appYAML); err != nil || changed {
		t.Fatalf("off twice: %v %v", changed, err)
	}
	// One the builder wrote otherwise is written over, and taken out too.
	other := append(append([]byte{}, appYAML...), []byte("payments: {provider: stripe}\n")...)
	if fixed, changed, err := ApplyPaymentsSwitch(other); err != nil || !changed || !bytes.Contains(fixed, []byte("provider: razorpay")) {
		t.Fatalf("over another: %v %v\n%s", changed, err, fixed)
	}
	if gone, changed, err := RemovePaymentsSwitch(other); err != nil || !changed || bytes.Contains(gone, []byte("payments")) {
		t.Fatalf("another taken out: %v %v\n%s", changed, err, gone)
	}
	if _, _, err := ApplyPaymentsSwitch([]byte("- a list\n")); err == nil {
		t.Fatal("an app.yaml that is not a mapping")
	}
}

// The engine takes the app.yaml with payments on: rak-engine check, where
// the engine's source is beside this one.
func TestTheEngineTakesTheSwitch(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on the PATH")
	}
	files, _ := engineApp(t)
	on, _, err := ApplyPaymentsSwitch(files["backend/app.yaml"])
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "app.yaml")
	if err := os.WriteFile(path, on, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(gobin, "run", "./cmd/rak-engine", "check", path)
	cmd.Dir = filepath.Join(repoRoot, "engine")
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "no problems") {
		t.Fatalf("rak-engine check: %v\n%s", err, out)
	}
}

func TestAConnectionMovesTheAppOntoTheEngineOfNow(t *testing.T) {
	old := "europe-docker.pkg.dev/p/rak/engine:v1@sha256:" + strings.Repeat("a", 64)
	now := "europe-docker.pkg.dev/p/rak/engine:v2@sha256:" + strings.Repeat("b", 64)
	for _, importing := range []bool{false, true} {
		var df []byte
		var err error
		if importing {
			df, err = EngineDockerfileImporting(old)
		} else {
			df, err = EngineDockerfile(old)
		}
		if err != nil {
			t.Fatal(err)
		}
		out, changed, err := RefreshEngineImage(df, now)
		if err != nil || !changed {
			t.Fatalf("moved: %v %v", changed, err)
		}
		want, _ := EngineDockerfile(now)
		if importing {
			want, _ = EngineDockerfileImporting(now)
		}
		if !bytes.Equal(out, want) {
			t.Fatalf("got:\n%s\nwant:\n%s", out, want)
		}
		// On the engine of now already: nothing to change.
		if again, changed, err := RefreshEngineImage(out, now); err != nil || changed || !bytes.Equal(again, out) {
			t.Fatalf("again: %v %v", changed, err)
		}
	}

	// Another image's FROM, an unpinned one and a flag are left as they are.
	other := "FROM --platform=linux/amd64 node:22-alpine AS ui\nFROM docker.io/library/alpine@sha256:" + strings.Repeat("c", 64) + "\nFROM " + old + "\n"
	out, changed, err := RefreshEngineImage([]byte(other), now)
	if err != nil || !changed || string(out) != strings.Replace(other, old, now, 1) {
		t.Fatalf("others: %v %v\n%s", changed, err, out)
	}
	if _, _, err := RefreshEngineImage([]byte(other), "europe-docker.pkg.dev/p/rak/engine:v2"); err == nil {
		t.Fatal("an unpinned engine image was taken")
	}
}
