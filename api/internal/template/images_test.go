package template

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The app's two images, built with Docker from a new repository as Inframan
// builds them, and asked as the platform and a browser ask them: the
// frontend alone (frontend/Dockerfile), which serves with no setting at all,
// and the app as one server (the Dockerfile at the root), the frontend's
// build in the backend, serving its pages, its API and its check on one
// port. It builds images and downloads packages, so it runs only where
// RAK_TEST_DOCKER is set. On a machine whose proxy re-signs TLS,
// RAK_TEST_DOCKER_CA names that proxy's CA bundle: each step that downloads
// is given it, and nothing else of a Dockerfile changes.
func TestTheImagesServeTheApp(t *testing.T) {
	if os.Getenv("RAK_TEST_DOCKER") == "" {
		t.Skip("RAK_TEST_DOCKER is not set: the app's images are not built")
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("no docker")
	}
	dir := writeOut(t, rendered(t))
	ca := os.Getenv("RAK_TEST_DOCKER_CA")

	t.Run("the frontend alone", func(t *testing.T) {
		tag := buildImage(t, docker, dir, "frontend", "frontend/Dockerfile", ca)
		base := serveImage(t, docker, tag)
		ask(t, base, "/", http.StatusOK, `<div id="root">`)
		ask(t, base, "/orders/12", http.StatusOK, `<div id="root">`)
		ask(t, base, "/healthz", http.StatusOK, "ok")
		ask(t, base, "/api/health", http.StatusNotFound, "This app has no server yet.")
		framedByRAK(t, base)
	})
	t.Run("one server", func(t *testing.T) {
		tag := buildImage(t, docker, dir, ".", "Dockerfile", ca)
		// The database is not there: the server serves all the same, and
		// says so.
		base := serveImage(t, docker, tag, "DATABASE_URL=postgres://app@127.0.0.1:1/app?connect_timeout=1", "RAK_KIT_URL="+kitURL)
		ask(t, base, "/", http.StatusOK, `<div id="root">`)
		ask(t, base, "/orders/12", http.StatusOK, `<div id="root">`)
		ask(t, base, "/healthz", http.StatusOK, "ok")
		ask(t, base, "/api/health", http.StatusOK, `"status":"ok"`)
		ask(t, base, "/api/nothing-here", http.StatusNotFound, `"error"`)
		framedByRAK(t, base)
	})
}

// framedByRAK holds the app's page to letting RAK's live view frame it, and
// no one else: frame-ancestors names RAK's origin alone, and no
// X-Frame-Options says otherwise.
func framedByRAK(t *testing.T, base string) {
	t.Helper()
	resp, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "connect-src 'self' "+kitURL+";") || !strings.Contains(csp, "frame-ancestors "+rakOrigin+";") ||
		resp.Header.Get("X-Frame-Options") != "" {
		t.Errorf("the page's policy is %q, and X-Frame-Options %q", csp, resp.Header.Get("X-Frame-Options"))
	}
}

// buildImage builds the image of dockerfile (a path from the repository's
// root) with context, both in dir, and removes it once the test is done.
func buildImage(t *testing.T, docker, dir, context, dockerfile, ca string) string {
	t.Helper()
	tag := fmt.Sprintf("rak-template-test-%s:%d", strings.ReplaceAll(strings.Trim(filepath.Dir(dockerfile)+"-"+filepath.Base(dockerfile), "./-"), "/", "-"), time.Now().UnixNano())
	tag = strings.ToLower(tag)
	file := filepath.Join(dir, filepath.FromSlash(dockerfile))
	if ca != "" {
		file = withCA(t, dir, context, file, ca)
	}
	cmd := exec.Command(docker, "build", "--network", "host", "-t", tag, "-f", file, filepath.Join(dir, context))
	if out, err := cmd.CombinedOutput(); err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) > 40 {
			lines = lines[len(lines)-40:]
		}
		t.Fatalf("docker build %s: %v\n%s", dockerfile, err, strings.Join(lines, "\n"))
	}
	t.Cleanup(func() { _ = exec.Command(docker, "rmi", "-f", tag).Run() })
	return tag
}

// withCA is a copy of the Dockerfile at file whose steps that download (npm
// ci, go mod download, apk) are given the CA bundle at ca as the system's,
// the bundle copied into the context.
func withCA(t *testing.T, dir, context, file, ca string) string {
	t.Helper()
	bundle, err := os.ReadFile(ca)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, context, ".test-ca.crt"), bundle, 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const mount = "--mount=type=bind,source=.test-ca.crt,target=/etc/ssl/certs/ca-certificates.crt "
	lines := strings.Split(string(raw), "\n")
	for i, l := range lines {
		rest, ok := strings.CutPrefix(l, "RUN ")
		if !ok || !(strings.Contains(rest, "npm ci") || strings.Contains(rest, "go mod download") || strings.Contains(rest, "apk ")) {
			continue
		}
		rest = strings.Replace(rest, "npm ci", "NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt npm ci", 1)
		lines[i] = "RUN " + mount + rest
	}
	out := file + ".test"
	if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

// serveImage runs tag with env, and is the address of its port 8080 once its
// check answers.
func serveImage(t *testing.T, docker, tag string, env ...string) string {
	t.Helper()
	args := []string{"run", "-d", "-p", "127.0.0.1::8080"}
	for _, e := range env {
		args = append(args, "-e", e)
	}
	out, err := exec.Command(docker, append(args, tag)...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker run %s: %v\n%s", tag, err, out)
	}
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() { _ = exec.Command(docker, "rm", "-f", id).Run() })
	port, err := exec.Command(docker, "port", id, "8080/tcp").Output()
	if err != nil {
		t.Fatalf("docker port: %v", err)
	}
	base := "http://" + strings.TrimSpace(strings.Split(string(port), "\n")[0])
	for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(200 * time.Millisecond) {
		if resp, err := http.Get(base + "/healthz"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return base
			}
		}
	}
	logs, _ := exec.Command(docker, "logs", id).CombinedOutput()
	t.Fatalf("%s did not answer /healthz:\n%s", tag, logs)
	return ""
}

// ask asks base path and holds it to the status and a part of the body.
func ask(t *testing.T, base, path string, status int, says string) {
	t.Helper()
	resp, err := http.Get(base + path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != status || !strings.Contains(string(body), says) {
		t.Errorf("%s answered %d %q, want %d with %q", path, resp.StatusCode, body, status, says)
	}
}
