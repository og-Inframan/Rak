package twa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// LogTailBytes is how much of a failed build's log a refusal carries.
const LogTailBytes = 4 << 10

// Outputs of the release build, by kind.
var outputs = map[string]struct{ task, path string }{
	KindAPK: {":app:assembleRelease", "app/build/outputs/apk/release/app-release.apk"},
	KindAAB: {":app:bundleRelease", "app/build/outputs/bundle/release/app-release.aab"},
}

// Builder fills the project for a request and runs Gradle on it.
type Builder struct {
	Gradle      string // the gradle command; "gradle" unless set
	AndroidHome string // the SDK, given to Gradle as ANDROID_HOME
	Renderer    Renderer
	// Online lets Gradle fetch what its cache lacks: only the image's own build,
	// which fills the cache, sets it. A request's build runs --offline.
	Online bool
	// MaxWorkers caps Gradle's workers, and so its downloads at once, where set:
	// Maven Central answers a burst of them 429.
	MaxWorkers int
	// Output, where set, also gets Gradle's whole log as it is written: the image's
	// warm-up shows it in the image's build log.
	Output io.Writer
}

// BuildError is a build that failed for a reason of the build's own: a 500
// build_failed.
type BuildError struct {
	Message string
	Log     string // the build log's last 4 KiB, the keystore's password taken out
}

func (e *BuildError) Error() string { return e.Message }

// Build fills the project in dir, which must be empty and the request's alone, and
// builds it. It answers the path of the APK or AAB, inside dir. Its errors are an
// *InvalidError for an icon rsvg-convert cannot draw, a *BuildError, or the
// context's error where the caller went away.
func (b *Builder) Build(ctx context.Context, dir string, r *Request) (string, error) {
	out, ok := outputs[r.Kind]
	if !ok {
		return "", Invalid("kind", `must be "apk" or "aab"`)
	}
	if err := b.Renderer.Check(ctx, r); err != nil {
		return "", b.failed(ctx, err, "checking the icon", nil, r)
	}
	if err := WriteProject(dir, r); err != nil {
		return "", &BuildError{Message: "writing the project: " + err.Error()}
	}
	if err := b.Renderer.WriteIcons(ctx, dir, r); err != nil {
		return "", b.failed(ctx, err, "drawing the icons", nil, r)
	}

	log := &tailBuffer{max: 64 << 10}
	args := []string{"--no-daemon", "--console=plain", "--project-dir", dir, out.task}
	if !b.Online {
		args = append([]string{"--offline"}, args...)
	}
	if b.MaxWorkers > 0 {
		args = append([]string{fmt.Sprintf("--max-workers=%d", b.MaxWorkers)}, args...)
	}
	gradle := b.Gradle
	if gradle == "" {
		gradle = "gradle"
	}
	cmd := exec.CommandContext(ctx, gradle, args...)
	cmd.Dir = dir
	cmd.Env = b.env()
	var w io.Writer = log
	if b.Output != nil {
		w = io.MultiWriter(log, b.Output)
	}
	cmd.Stdout, cmd.Stderr = w, w
	ownProcessGroup(cmd)
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	killProcessGroup(cmd) // a single-use daemon Gradle forked, should one be left
	if err != nil {
		return "", b.failed(ctx, err, "", log, r)
	}

	path := filepath.Join(dir, filepath.FromSlash(out.path))
	if fi, err := os.Stat(path); err != nil || fi.Size() == 0 {
		return "", &BuildError{Message: "Gradle succeeded but made no " + out.path, Log: tail(log.Bytes(), r)}
	}
	return path, nil
}

func (b *Builder) env() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		// AGP refuses two SDK locations that differ.
		if strings.HasPrefix(kv, "ANDROID_SDK_ROOT=") || strings.HasPrefix(kv, "ANDROID_HOME=") {
			continue
		}
		env = append(env, kv)
	}
	if b.AndroidHome != "" {
		env = append(env, "ANDROID_HOME="+b.AndroidHome)
	}
	return env
}

// failed is what an error of a build's step is to its caller.
func (b *Builder) failed(ctx context.Context, err error, step string, log *tailBuffer, r *Request) error {
	var invalid *InvalidError
	if errors.As(err, &invalid) {
		return err
	}
	var logTail string
	if log != nil {
		logTail = tail(log.Bytes(), r)
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &BuildError{Message: "the build did not finish in time", Log: logTail}
	case ctx.Err() != nil:
		return ctx.Err()
	}
	if step != "" {
		return &BuildError{Message: step + ": " + err.Error(), Log: logTail}
	}
	msg := "Gradle failed"
	if what := whatWentWrong(logTail); what != "" {
		msg += ": " + what
	} else {
		msg += ": " + err.Error()
	}
	return &BuildError{Message: msg, Log: logTail}
}

// whatWentWrong is the first line of Gradle's "* What went wrong:" section.
func whatWentWrong(log string) string {
	i := strings.Index(log, "* What went wrong:")
	if i < 0 {
		return ""
	}
	for _, line := range strings.Split(log[i:], "\n")[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > 300 {
			line = line[:300] + "…"
		}
		return line
	}
	return ""
}

// tail is a log's last 4 KiB from the start of a line, with the keystore's
// password taken out.
func tail(log []byte, r *Request) string {
	if p := r.Signing.Password; p != "" {
		log = bytes.ReplaceAll(log, []byte(p), []byte("[password]"))
	}
	if len(log) > LogTailBytes {
		log = log[len(log)-LogTailBytes:]
		if i := bytes.IndexByte(log, '\n'); i >= 0 && i < len(log)-1 {
			log = log[i+1:]
		}
		for len(log) > 0 && !utf8.RuneStart(log[0]) {
			log = log[1:]
		}
	}
	return string(log)
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}

// Describe is a request in one line for the service's log: no name, password or
// key, which the log must never hold.
func Describe(r *Request) string {
	icon := "letter"
	switch {
	case r.IconSVG != "":
		icon = "svg"
	case r.IconPNG != "":
		icon = "png"
	}
	return fmt.Sprintf("kind=%s package=%s version=%d icon=%s", r.Kind, r.PackageID, r.VersionCode, icon)
}
