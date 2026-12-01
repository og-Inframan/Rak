package template

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// .rak/icons.sh makes each app's icons from its logo (frontend/logos/), run
// in a repository of the starter with Node from the machine where the
// toolchain's would be. Drawing needs resvg, which the script downloads from
// npm's registry, as the starter's own tests download their packages: go test
// -short, or RAK_TEST_SKIP_STARTER, leaves those tests out, unless
// RAK_ICONS_RESVG names resvg's package already on the machine.

// iconsRepo is a repository of the starter for the icons, Node where
// .rak/tc.sh keeps it, the app named appName ("" leaves the starter's name)
// and the apps besides the main one in apps.json.
func iconsRepo(t *testing.T, appName string, apps ...string) string {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	out := rendered(t)
	list := []map[string]string{}
	for _, a := range apps {
		list = append(list, map[string]string{"name": a, "title": strings.ToUpper(a[:1]) + a[1:] + " app", "for": "x", "url": ""})
	}
	raw, _ := json.Marshal(map[string]any{"apps": list})
	out[AppsJSONFile] = raw
	if appName != "" {
		out["frontend/src/app.js"] = []byte("export const APP_NAME = '" + appName + "';\n")
	}
	dir := writeOut(t, out)
	bin := filepath.Join(dir, ".toolchain", "node", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, filepath.Join(bin, "node")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// drawing is the environment the script draws in: resvg where the machine
// has it, else downloaded by the script itself; skipped where neither may be.
func drawing(t *testing.T) []string {
	t.Helper()
	if dir := os.Getenv("RAK_ICONS_RESVG"); dir != "" {
		return []string{"RAK_ICONS_RESVG=" + dir}
	}
	if testing.Short() || os.Getenv("RAK_TEST_SKIP_STARTER") != "" {
		t.Skip("-short or RAK_TEST_SKIP_STARTER, and no RAK_ICONS_RESVG: resvg is not downloaded")
	}
	for _, tool := range []string{"curl", "sha512sum", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	return nil
}

func icons(t *testing.T, dir string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{".rak/icons.sh"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func logo(t *testing.T, dir, app, svg string) {
	t.Helper()
	write(t, dir, "frontend/logos/"+app+".svg", svg)
}

// A logo of colour bg with its mark: a white circle of radius r.
func circleLogo(bg string, r int) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="` + bg +
		`"/><circle cx="256" cy="256" r="` + itoa(r) + `" fill="#ffffff"/></svg>`
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func decodePNG(t *testing.T, path string) image.Image {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("%s is no PNG: %v", path, err)
	}
	return img
}

// A broken logo is refused before anything is drawn or written, saying
// which file and why: no renderer is needed to read it.
func TestIconsShRefusesABrokenLogo(t *testing.T) {
	dir := iconsRepo(t, "Apni Dukaan", "partner")
	fake := t.TempDir()
	write(t, fake, "index_bg.wasm", "not resvg: never loaded")
	env := []string{"RAK_ICONS_RESVG=" + fake}
	for _, c := range []struct{ svg, says string }{
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="#1f2a44"><circle r="9"/></svg>`,
			"is not well-formed XML: </svg> closes <rect>"},
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512"/><text>P</text></svg>`, "has <text>"},
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 400"><rect width="512" height="400"/></svg>`, "is not square"},
		{`<svg viewBox="0 0 512 512"><rect width="512" height="512"/></svg>`, `its <svg> has no xmlns="http://www.w3.org/2000/svg"`},
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><image href="https://example.com/a.png"/></svg>`, "has <image>: a picture"},
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="url(https://x/y)"/></svg>`,
			`loads "url(https://x/y)": a logo loads nothing`},
		{`<!doctype html><html><body>Not found</body></html>`, "has a DOCTYPE"},
		{``, "is empty"},
	} {
		logo(t, dir, "partner", c.svg)
		said, err := icons(t, dir, env)
		if err == nil || !strings.Contains(said, "FAIL  frontend/logos/partner.svg "+c.says) {
			t.Errorf("a logo %.60q: %v\n%s", c.svg, err, said)
		}
		if !strings.Contains(said, "no icon was written") {
			t.Errorf("a refusal does not say nothing was written: %s", said)
		}
		if _, err := os.Stat(filepath.Join(dir, "frontend/public/icons/partner")); err == nil {
			t.Fatal("a refused logo's icons were written")
		}
	}
	// An app with no logo is named.
	if err := os.Remove(filepath.Join(dir, "frontend/logos/partner.svg")); err != nil {
		t.Fatal(err)
	}
	said, err := icons(t, dir, env)
	if err == nil || !strings.Contains(said, "frontend/logos/partner.svg is missing: Partner app needs a logo of its own") {
		t.Errorf("an app with no logo: %v\n%s", err, said)
	}
}

// The template's own icons are those its logo makes: the starter's first
// release shows them, and `check` says so.
func TestTheStartersIconsAreItsLogos(t *testing.T) {
	env := drawing(t)
	dir := iconsRepo(t, "")
	if said, err := icons(t, dir, env, "check"); err != nil || !strings.Contains(said, "are those their logos make") {
		t.Fatalf("the starter's icons are not its logo's: %v\n%s", err, said)
	}
}

// Each app gets its own icons from its own logo: PNGs of the sizes phones
// ask for (the maskable ones not the plain ones, the iPhone's opaque), its
// own manifest naming them and its colour, the main app's at the site's own
// paths, and icons.json for the splash. A blank logo, one not filled to its
// edges, a mark at the edge and two apps of one colour are refused.
func TestIconsShMakesEachAppsOwnIcons(t *testing.T) {
	env := drawing(t)
	dir := iconsRepo(t, "Apni Dukaan", "partner")
	logo(t, dir, "main", circleLogo("#136c3a", 90))
	for _, c := range []struct{ svg, says string }{
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="#1f2a44"/></svg>`,
			"draws nothing on its colour (#1f2a44)"},
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="#1f2a44"/>` +
			`<circle cx="256" cy="256" r="90" fill="#1f2a44"/></svg>`, "draws nothing on its colour"},
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" rx="120" fill="#1f2a44"/>` +
			`<circle cx="256" cy="256" r="90" fill="#fff"/></svg>`, "is not filled with one colour to its edges"},
		{circleLogo("#1f2a44", 250), "has a mark that reaches the edge"},
	} {
		logo(t, dir, "partner", c.svg)
		if said, err := icons(t, dir, env); err == nil || !strings.Contains(said, "FAIL  frontend/logos/partner.svg "+c.says) {
			t.Errorf("a logo that %s: %v\n%s", c.says, err, said)
		}
	}
	// The main app's logo lent to the partner app: one icon for two apps.
	logo(t, dir, "partner", circleLogo("#136c3a", 90))
	if said, err := icons(t, dir, env); err == nil || !strings.Contains(said, "FAIL  main and partner look the same (#136c3a and #136c3a)") {
		t.Errorf("one logo for two apps: %v\n%s", err, said)
	}
	logo(t, dir, "partner", strings.Replace(circleLogo("#136c3a", 90), `<circle cx="256" cy="256" r="90"`, `<rect x="120" y="230" width="272" height="52"`, 1))
	if said, err := icons(t, dir, env); err == nil || !strings.Contains(said, "FAIL  main and partner have one colour") {
		t.Errorf("two marks of one colour: %v\n%s", err, said)
	}
	if _, err := os.Stat(filepath.Join(dir, "frontend/public/icons/partner")); err == nil {
		t.Fatal("a refused logo's icons were written")
	}

	logo(t, dir, "partner", circleLogo("#1f2a44", 80))
	said, err := icons(t, dir, env)
	if err != nil || !strings.Contains(said, `ok    partner: "Apni Dukaan Partner app", its colour #1f2a44`) {
		t.Fatalf("sh .rak/icons.sh: %v\n%s", err, said)
	}
	for app, colour := range map[string]string{"main": "#136c3a", "partner": "#1f2a44"} {
		at := filepath.Join(dir, "frontend/public/icons", app)
		for file, size := range map[string]int{"icon-192.png": 192, "icon-512.png": 512, "maskable-192.png": 192,
			"maskable-512.png": 512, "apple-touch-icon.png": 180} {
			img := decodePNG(t, filepath.Join(at, file))
			if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
				t.Errorf("%s/%s is %v", app, file, b)
			}
			_, _, _, a := img.At(0, 0).RGBA()
			switch {
			case strings.HasPrefix(file, "icon-") && a != 0:
				t.Errorf("%s/%s's corner is not rounded off", app, file)
			case !strings.HasPrefix(file, "icon-") && a != 0xffff:
				t.Errorf("%s/%s is not opaque at its corner", app, file)
			}
		}
		plain, _ := os.ReadFile(filepath.Join(at, "icon-512.png"))
		mask, _ := os.ReadFile(filepath.Join(at, "maskable-512.png"))
		if bytes.Equal(plain, mask) {
			t.Errorf("%s's maskable icon is its plain one", app)
		}
		// The maskable icon's mark is smaller: inside the safe zone.
		if marked(decodePNG(t, filepath.Join(at, "maskable-512.png"))) >= marked(decodePNG(t, filepath.Join(at, "icon-512.png"))) {
			t.Errorf("%s's maskable mark is no smaller than its plain one's", app)
		}
		var m struct {
			Name, ShortName, Background, Theme string
			Icons                              []struct{ Src, Sizes, Type, Purpose string }
		}
		raw, _ := os.ReadFile(filepath.Join(at, "manifest.webmanifest"))
		var plainJSON map[string]any
		if err := json.Unmarshal(raw, &plainJSON); err != nil {
			t.Fatalf("%s's manifest: %v", app, err)
		}
		_ = json.Unmarshal(raw, &m)
		if plainJSON["background_color"] != colour || plainJSON["theme_color"] != colour || len(m.Icons) != 5 ||
			m.Icons[2].Purpose != "maskable" || m.Icons[2].Src != "/icons/"+app+"/maskable-192.png" {
			t.Errorf("%s's manifest: %s", app, raw)
		}
		svg, _ := os.ReadFile(filepath.Join(at, "logo.svg"))
		src, _ := os.ReadFile(filepath.Join(dir, "frontend/logos", app+".svg"))
		if !bytes.Equal(svg, src) {
			t.Errorf("%s's logo.svg is not its logo", app)
		}
	}
	for site, own := range map[string]string{"favicon.svg": "logo.svg", "apple-touch-icon.png": "apple-touch-icon.png",
		"manifest.webmanifest": "manifest.webmanifest"} {
		a, _ := os.ReadFile(filepath.Join(dir, "frontend/public", site))
		b, _ := os.ReadFile(filepath.Join(dir, "frontend/public/icons/main", own))
		if len(a) == 0 || !bytes.Equal(a, b) {
			t.Errorf("the site's %s is not the main app's", site)
		}
	}
	var splash struct {
		Apps map[string]struct{ Name, Background, Logo string } `json:"apps"`
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "frontend/src/rak/icons.json"))
	if err := json.Unmarshal(raw, &splash); err != nil || splash.Apps["partner"].Background != "#1f2a44" ||
		splash.Apps["main"].Logo != "/icons/main/logo.svg" || splash.Apps["partner"].Name != "Apni Dukaan Partner app" {
		t.Errorf("icons.json: %v %s", err, raw)
	}
	if said, err := icons(t, dir, env, "check"); err != nil {
		t.Errorf("check after a run: %v\n%s", err, said)
	}
	logo(t, dir, "partner", circleLogo("#1f2a44", 60))
	if said, err := icons(t, dir, env, "check"); err == nil || !strings.Contains(said, "are not those the logos make") {
		t.Errorf("check after a logo changed: %v\n%s", err, said)
	}
	if said, err := icons(t, dir, env); err != nil || !strings.Contains(said, "Wrote ") {
		t.Errorf("a run after a logo changed: %v\n%s", err, said)
	}
}

// marked is how many of an icon's pixels are white: its mark's.
func marked(img image.Image) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r > 0xf000 && g > 0xf000 && bl > 0xf000 {
				n++
			}
		}
	}
	return n
}
