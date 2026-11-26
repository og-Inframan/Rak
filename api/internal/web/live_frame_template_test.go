package web

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/template"
)

// A new app's pages let RAK's live view frame them, and no one else, by the
// check the live view makes (frameAllowed): the frontend alone, as nginx
// serves it, and the app as one server, its policy as its own code makes it.
func TestANewAppLetsRAKFrameItsPages(t *testing.T) {
	const rak = "https://rak.example"
	files, err := template.Render("sunrise-bakery", template.Vars{
		template.VarKitURL:    "https://kit.example",
		template.VarKitKey:    "rkp_sunrise-bakery_key",
		template.VarRAKOrigin: rak,
	})
	if err != nil {
		t.Fatal(err)
	}
	holds := func(t *testing.T, h http.Header) {
		t.Helper()
		if !frameAllowed(h, rak) {
			t.Errorf("RAK may not frame the app's pages: %v", h)
		}
		for _, other := range []string{"https://other.example", "https://rak.example.evil.example", "http://rak.example"} {
			if frameAllowed(h, other) {
				t.Errorf("%s may frame the app's pages: %v", other, h)
			}
		}
	}

	t.Run("the frontend alone", func(t *testing.T) {
		conf := string(files["frontend/nginx.conf"])
		if strings.Contains(conf, "add_header X-Frame-Options") {
			t.Error("nginx sends X-Frame-Options")
		}
		m := regexp.MustCompile(`add_header Content-Security-Policy "([^"]*)"`).FindAllStringSubmatch(conf, -1)
		if len(m) == 0 {
			t.Fatalf("nginx sends no policy:\n%s", conf)
		}
		h := http.Header{}
		for _, one := range m {
			h.Add("Content-Security-Policy", one[1])
		}
		holds(t, h)
	})

	t.Run("one server", func(t *testing.T) {
		goBin, err := exec.LookPath("go")
		if err != nil {
			t.Skip("no go")
		}
		// The app's own web package, which imports nothing outside Go's
		// standard library, asked for the policy it sends.
		dir := t.TempDir()
		for name, body := range files {
			if !strings.HasPrefix(name, "backend/") {
				continue
			}
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, body, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		back := filepath.Join(dir, "backend")
		probe := filepath.Join(back, "cmd", "policy")
		if err := os.MkdirAll(probe, 0o755); err != nil {
			t.Fatal(err)
		}
		const main = "package main\n\nimport (\n\t\"fmt\"\n\n\t\"app/internal/web\"\n)\n\n" +
			"func main() { fmt.Print(web.Policy(\"https://kit.example\", web.RAKOrigin)) }\n"
		if err := os.WriteFile(filepath.Join(probe, "main.go"), []byte(main), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(goBin, "run", "./cmd/policy")
		cmd.Dir = back
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly", "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("the app's policy: %v\n%s", err, out)
		}
		holds(t, http.Header{"Content-Security-Policy": {string(out)}})
	})
}
