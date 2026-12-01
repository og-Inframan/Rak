package template

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/engine"
)

// Online payments through the app owner's own Razorpay account
// (web/app_payments.go; the engine's FORMAT.md, Payments). As the owner
// connects Razorpay on the project page, RAK keeps the three keys as
// Inframan infrastructure secrets named for the app, and commits two edits
// the builders keep as they are: web's `secrets:` naming each secret under
// the variable the engine reads (inframan.yaml), and `payments: { provider:
// razorpay }` (backend/app.yaml), which turns the engine's payments on.
// Disconnecting takes both out. Every other line is kept byte for byte,
// and each file is read back as itself with exactly those keys changed.

// The engine's variables of the keys.
const (
	VarRazorpayKeyID         = "RAZORPAY_KEY_ID"
	VarRazorpayKeySecret     = "RAZORPAY_KEY_SECRET"
	VarRazorpayWebhookSecret = "RAZORPAY_WEBHOOK_SECRET"
)

// PaymentSecret is one key: the variable web reads it as, and the name of
// the infrastructure secret Inframan keeps it under.
type PaymentSecret struct {
	Var, Secret string
}

// PaymentSecretsOf are the app's three keys' secrets, named for its slug:
// <slug>-razorpay-key-id, -key-secret and -webhook-secret.
func PaymentSecretsOf(slug string) ([]PaymentSecret, error) {
	if !slugRe.MatchString(slug) {
		return nil, fmt.Errorf("template: %q is not an app's slug", slug)
	}
	return []PaymentSecret{
		{Var: VarRazorpayKeyID, Secret: slug + "-razorpay-key-id"},
		{Var: VarRazorpayKeySecret, Secret: slug + "-razorpay-key-secret"},
		{Var: VarRazorpayWebhookSecret, Secret: slug + "-razorpay-webhook-secret"},
	}, nil
}

func secretFields(ss []PaymentSecret) []field {
	var kv []string
	for _, s := range ss {
		kv = append(kv, s.Var, strconv.Quote(s.Secret))
	}
	return fields(kv...)
}

// ErrNoServer is an app whose web is not its one server: its keys would
// reach no engine.
var ErrNoServer = errors.New("template: the app's web is not its server")

// ApplyPaymentSecrets is the app's inframan.yaml with web's secrets naming
// ss: each added where web lacks it, and written over where it names
// another secret. changed is false where web names them already.
func ApplyPaymentSecrets(file []byte, app string, ss []PaymentSecret) (out []byte, changed bool, err error) {
	a, err := readApp(file, app)
	if err != nil {
		return nil, false, err
	}
	if a.legacy || a.api != nil || !a.server() {
		return nil, false, ErrNoServer
	}
	want := secretFields(ss)
	secrets := valueOf(a.web, "secrets")
	e := newEditor(file)
	switch {
	case secrets != nil && secrets.Kind == yaml.MappingNode && secrets.Style&yaml.FlowStyle == 0 && len(secrets.Content) > 0:
		var add []field
		for _, f := range want {
			got := valueOf(secrets, f.key)
			switch {
			case got == nil:
				add = append(add, f)
			case got.Kind != yaml.ScalarNode || got.Value != f.value:
				if err := e.setScalar(secrets, f.key, f.value, "the service web's secrets", nil); err != nil {
					return nil, false, err
				}
			}
		}
		if len(add) > 0 {
			e.appendTo(secrets, blockText(add, 0, e.nl))
		}
	default:
		if err := e.addEntries(a.web, "secrets", want, "the service web"); err != nil {
			return nil, false, err
		}
	}
	if len(e.edits) == 0 {
		return file, false, nil
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	if err := checkSecrets(file, out, app, ss, true); err != nil {
		return nil, false, fmt.Errorf("template: inframan.yaml could not be given the payment keys' secrets in place: %v", err)
	}
	return out, true, nil
}

// RemovePaymentSecrets is the app's inframan.yaml with web's secrets of ss
// taken out (secrets: with them, where it holds nothing else). changed is
// false where web names none of them.
func RemovePaymentSecrets(file []byte, app string, ss []PaymentSecret) (out []byte, changed bool, err error) {
	a, err := readApp(file, app)
	if err != nil {
		return nil, false, err
	}
	if a.legacy || a.web == nil {
		return file, false, nil
	}
	k, secrets := pairOf(a.web, "secrets")
	if k == nil || secrets.Kind != yaml.MappingNode || len(secrets.Content) == 0 {
		return file, false, nil
	}
	ours := map[string]bool{}
	for _, s := range ss {
		ours[s.Var] = true
	}
	var mine, others int
	for i := 0; i+1 < len(secrets.Content); i += 2 {
		if ours[secrets.Content[i].Value] {
			mine++
		} else {
			others++
		}
	}
	if mine == 0 {
		return file, false, nil
	}
	e := newEditor(file)
	if others == 0 {
		if err := e.removeBlock(k, secrets, "the service web's secrets"); err != nil {
			return nil, false, err
		}
	} else {
		for _, s := range ss {
			if err := e.removeScalar(secrets, s.Var, "the service web's secrets"); err != nil {
				return nil, false, err
			}
		}
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	if err := checkSecrets(file, out, app, ss, false); err != nil {
		return nil, false, fmt.Errorf("template: the payment keys' secrets could not be taken out of inframan.yaml in place: %v", err)
	}
	return out, true, nil
}

// checkSecrets reads out back: file with web's secrets given ss (or with
// them taken out), and nothing else of it changed.
func checkSecrets(file, out []byte, app string, ss []PaymentSecret, given bool) error {
	var want, got map[string]any
	if err := yaml.Unmarshal(file, &want); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &got); err != nil {
		return fmt.Errorf("it no longer reads as YAML: %v", err)
	}
	web, _ := dig(want, "applications", app, "services", webService).(map[string]any)
	if web == nil {
		return errors.New("its web service is gone")
	}
	if given {
		secrets := ensureMap(web, "secrets")
		for _, s := range ss {
			secrets[s.Var] = s.Secret
		}
	} else if secrets, ok := web["secrets"].(map[string]any); ok {
		for _, s := range ss {
			delete(secrets, s.Var)
		}
		if len(secrets) == 0 {
			delete(web, "secrets")
		}
	}
	if !reflect.DeepEqual(want, got) {
		return errors.New("more of it changed than web's secrets")
	}
	return nil
}

// removeBlock takes the key k and its block mapping v out: k's line, v's
// lines and the blank lines between them.
func (e *editor) removeBlock(k, v *yaml.Node, name string) error {
	if v.Style&yaml.FlowStyle != 0 {
		if k.Line != lastLine(v) {
			return fmt.Errorf("template: cannot rewrite the file: %s is written in braces across lines", name)
		}
		e.edits = append(e.edits, edit{start: e.lines[k.Line-1], end: e.lines[k.Line]})
		return nil
	}
	childIndent := v.Content[0].Column - 1
	last := lastLine(v) - 1
	for i := last + 1; i < e.lineCount(); i++ {
		t := e.text(i)
		if strings.TrimSpace(t) == "" {
			continue
		}
		if indentOf(t) < childIndent {
			break
		}
		last = i
	}
	if strings.TrimSpace(e.text(k.Line - 1)[:k.Column-1]) != "" {
		return fmt.Errorf("template: cannot rewrite the file: %s is not on a line of its own", name)
	}
	e.edits = append(e.edits, edit{start: e.lines[k.Line-1], end: e.lines[last+1]})
	return nil
}

// paymentsComment is what RAK writes above app.yaml's payments.
const paymentsComment = "# Online payments through the owner's own Razorpay account: RAK writes this\n" +
	"# as the owner connects Razorpay on RAK's project page, and takes it out as\n" +
	"# they disconnect. Keep it as it is (.rak/engine.md, Payments).\n"

var paymentsFields = fields("provider", "razorpay")

// ApplyPaymentsSwitch is an engine app's backend/app.yaml with `payments:
// { provider: razorpay }`: added at its end with RAK's comment, or written
// over a payments of another provider. changed is false where it has it.
func ApplyPaymentsSwitch(appYAML []byte) (out []byte, changed bool, err error) {
	root, err := appRoot(appYAML)
	if err != nil {
		return nil, false, err
	}
	e := newEditor(appYAML)
	k, v := pairOf(root, "payments")
	switch {
	case k == nil:
		at := len(appYAML)
		lead := e.breakBefore(at)
		if at > 0 && !strings.HasSuffix(string(appYAML), "\n\n") {
			lead += e.nl
		}
		text := strings.ReplaceAll(paymentsComment, "\n", e.nl) + "payments:" + e.nl + blockText(paymentsFields, 2, e.nl)
		e.edits = append(e.edits, edit{start: at, end: at, text: lead + text})
	case equal(v, paymentsFields):
		return appYAML, false, nil
	default:
		if err := e.setMapping(root, "payments", paymentsFields, true, "app.yaml", nil); err != nil {
			return nil, false, err
		}
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	if err := checkSwitch(appYAML, out, true); err != nil {
		return nil, false, fmt.Errorf("template: app.yaml could not be given its payments in place: %v", err)
	}
	return out, true, nil
}

// RemovePaymentsSwitch is app.yaml with its payments taken out, with RAK's
// comment above it. changed is false where it has none.
func RemovePaymentsSwitch(appYAML []byte) (out []byte, changed bool, err error) {
	root, err := appRoot(appYAML)
	if err != nil {
		return nil, false, err
	}
	k, v := pairOf(root, "payments")
	if k == nil {
		return appYAML, false, nil
	}
	e := newEditor(appYAML)
	switch {
	case v.Kind == yaml.MappingNode && len(v.Content) > 0:
		if err := e.removeBlock(k, v, "app.yaml's payments"); err != nil {
			return nil, false, err
		}
	default:
		if err := e.removeScalar(root, "payments", "app.yaml"); err != nil {
			return nil, false, err
		}
	}
	// RAK's comment above it goes with it, and the blank line before that.
	comment := strings.Split(strings.TrimSuffix(paymentsComment, "\n"), "\n")
	if first := k.Line - 1 - len(comment); first >= 0 {
		ok := true
		for i, c := range comment {
			if e.text(first+i) != c {
				ok = false
			}
		}
		if ok {
			start := first
			if start > 0 && strings.TrimSpace(e.text(start-1)) == "" {
				start--
			}
			e.edits[0].start = e.lines[start]
		}
	}
	if out, err = e.apply(); err != nil {
		return nil, false, err
	}
	if err := checkSwitch(appYAML, out, false); err != nil {
		return nil, false, fmt.Errorf("template: app.yaml's payments could not be taken out in place: %v", err)
	}
	return out, true, nil
}

// appRoot is app.yaml's top mapping.
func appRoot(appYAML []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(appYAML, &doc); err != nil {
		return nil, fmt.Errorf("template: app.yaml does not read as YAML: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode ||
		doc.Content[0].Style&yaml.FlowStyle != 0 || len(doc.Content[0].Content) == 0 {
		return nil, errors.New("template: app.yaml is not a mapping written as a block")
	}
	return doc.Content[0], nil
}

// checkSwitch reads out back: app.yaml with payments given (or taken out),
// and nothing else of it changed.
func checkSwitch(file, out []byte, given bool) error {
	var want, got map[string]any
	if err := yaml.Unmarshal(file, &want); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &got); err != nil {
		return fmt.Errorf("it no longer reads as YAML: %v", err)
	}
	if given {
		want["payments"] = map[string]any{"provider": "razorpay"}
	} else {
		delete(want, "payments")
	}
	if !reflect.DeepEqual(want, got) {
		return errors.New("more of it changed than its payments")
	}
	return nil
}

// RefreshEngineImage moves an engine app's root Dockerfile (DockerfilePath)
// onto image, RAK's engine image of now: each FROM of an image pinned by its
// digest, of image's repository, is made FROM image. An app keeps the engine
// image it was given its server with, and an engine from before payments
// refuses app.yaml's payments: at the image's rak-engine check, so connecting
// Razorpay moves the app onto an engine that takes them. A Dockerfile with
// no such FROM is left as it is.
func RefreshEngineImage(dockerfile []byte, image string) (out []byte, changed bool, err error) {
	if !engine.Pinned(image) {
		return nil, false, fmt.Errorf("template: %q is not an image pinned by its digest, which an app's image is made FROM", image)
	}
	repo := imageRepository(image)
	lines := strings.SplitAfter(string(dockerfile), "\n")
	for i, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		from := ""
		for _, f := range fields[1:] {
			if !strings.HasPrefix(f, "--") {
				from = f
				break
			}
		}
		if from == "" || from == image || !engine.Pinned(from) || imageRepository(from) != repo {
			continue
		}
		lines[i] = strings.Replace(line, from, image, 1)
	}
	moved := strings.Join(lines, "")
	return []byte(moved), moved != string(dockerfile), nil
}

// imageRepository is an image's repository: its name without its digest or
// tag ("europe-docker.pkg.dev/p/r/engine" of ".../engine:v3@sha256:…").
func imageRepository(image string) string {
	if at := strings.IndexByte(image, '@'); at >= 0 {
		image = image[:at]
	}
	slash := strings.LastIndexByte(image, '/')
	if colon := strings.LastIndexByte(image, ':'); colon > slash {
		image = image[:colon]
	}
	return image
}
