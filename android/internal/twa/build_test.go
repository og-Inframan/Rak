package twa

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTailKeepsTheLastLinesWithoutThePassword(t *testing.T) {
	r := sample(t)
	var log strings.Builder
	for i := 0; log.Len() < 3*LogTailBytes; i++ {
		log.WriteString("line " + strconv.Itoa(i) + " of the build, with the password a-password in it\n")
	}
	got := tail([]byte(log.String()), &r)
	if len(got) > LogTailBytes {
		t.Errorf("tail is %d bytes, want at most %d", len(got), LogTailBytes)
	}
	if !strings.HasPrefix(got, "line ") || !strings.HasSuffix(got, "in it\n") {
		t.Errorf("tail does not start at a line: %.60q", got)
	}
	if strings.Contains(got, "a-password") || !strings.Contains(got, "[password]") {
		t.Error("the password is in the tail")
	}

	short := tail([]byte("BUILD FAILED\n"), &r)
	if short != "BUILD FAILED\n" {
		t.Errorf("a short log is %q", short)
	}
	// Cut inside a character, the tail starts at the next one.
	multi := strings.Repeat("दुकान", LogTailBytes)
	if got := tail([]byte(multi), &r); !strings.HasPrefix(got, "द") && !strings.HasPrefix(got, "ु") &&
		!strings.HasPrefix(got, "क") && !strings.HasPrefix(got, "ा") && !strings.HasPrefix(got, "न") {
		t.Errorf("tail starts mid-character: %q", got[:6])
	}
}

func TestWhatWentWrong(t *testing.T) {
	log := "> Task :app:minifyReleaseWithR8 FAILED\n\nFAILURE: Build failed with an exception.\n\n" +
		"* What went wrong:\nExecution failed for task ':app:minifyReleaseWithR8'.\n> Out of memory\n\n* Try:\n"
	if got, want := whatWentWrong(log), "Execution failed for task ':app:minifyReleaseWithR8'."; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got := whatWentWrong("no such section"); got != "" {
		t.Errorf("%q", got)
	}
}

func TestTailBufferKeepsItsLastBytes(t *testing.T) {
	b := &tailBuffer{max: 10}
	b.Write([]byte("0123456789"))
	b.Write([]byte("abc"))
	if got := string(b.Bytes()); got != "3456789abc" {
		t.Errorf("%q", got)
	}
}

// fakeGradle is a gradle that does what FAKE_GRADLE says: makes the release
// output, fails as Gradle fails, or runs on, with a child of its own, until killed.
const fakeGradle = `#!/bin/sh
dir=""; task=""
while [ $# -gt 0 ]; do
  case "$1" in
    --project-dir) dir="$2"; shift ;;
    :app:*) task="$1" ;;
  esac
  shift
done
echo "fake gradle $task in $dir, offline: $OFFLINE"
case "$FAKE_GRADLE" in
  ok)
    case "$task" in
      :app:assembleRelease) out="$dir/app/build/outputs/apk/release/app-release.apk" ;;
      :app:bundleRelease) out="$dir/app/build/outputs/bundle/release/app-release.aab" ;;
    esac
    mkdir -p "$(dirname "$out")" && echo "PK the file" > "$out" ;;
  fail)
    cat "$dir/signing.properties"
    printf 'FAILURE: Build failed with an exception.\n\n* What went wrong:\nExecution failed for task %s.\n> boom\n' "$task"
    exit 1 ;;
  hang)
    sleep 600 & echo $! > "$FAKE_GRADLE_CHILD"
    sleep 600 ;;
esac
`

func fakeBuilder(t *testing.T, mode string) (*Builder, string) {
	t.Helper()
	rd := renderer(t)
	bin := filepath.Join(t.TempDir(), "gradle")
	if err := os.WriteFile(bin, []byte(fakeGradle), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_GRADLE", mode)
	child := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("FAKE_GRADLE_CHILD", child)
	return &Builder{Gradle: bin, AndroidHome: "/sdk", Renderer: rd}, child
}

func TestBuildAnswersTheReleaseFile(t *testing.T) {
	b, _ := fakeBuilder(t, "ok")
	for _, kind := range []string{KindAPK, KindAAB} {
		r := sample(t)
		r.Kind = kind
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		path, err := b.Build(context.Background(), dir, &r)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(path, dir) || !strings.HasSuffix(path, "app-release."+kind) {
			t.Errorf("%s made %s", kind, path)
		}
		if _, err := os.Stat(filepath.Join(dir, ResDir, "mipmap-xxxhdpi", "ic_launcher.png")); err != nil {
			t.Errorf("no icon: %v", err)
		}
	}
}

func TestAFailedBuildSaysWhatWentWrongWithoutThePassword(t *testing.T) {
	b, _ := fakeBuilder(t, "fail")
	r := sample(t)
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	_, err := b.Build(context.Background(), t.TempDir(), &r)
	var failed *BuildError
	if !errors.As(err, &failed) {
		t.Fatalf("%v, want a *BuildError", err)
	}
	if failed.Message != "Gradle failed: Execution failed for task :app:assembleRelease." {
		t.Errorf("message %q", failed.Message)
	}
	if !strings.Contains(failed.Log, "> boom") || !strings.Contains(failed.Log, "password=[password]") {
		t.Errorf("log %q", failed.Log)
	}
	if strings.Contains(failed.Log, "a-password") {
		t.Error("the password is in the log")
	}
}

func TestABuildPastItsTimeIsKilledWithItsChildren(t *testing.T) {
	b, childFile := fakeBuilder(t, "hang")
	r := sample(t)
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, err := b.Build(ctx, t.TempDir(), &r)
	var failed *BuildError
	if !errors.As(err, &failed) || failed.Message != "the build did not finish in time" {
		t.Fatalf("%v, want the build out of time", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("the build took %s to stop", took)
	}
	data, err := os.ReadFile(childFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	deadline := time.Now().Add(5 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the build's child outlived it")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// alive is whether a process runs: one killed is gone, or a zombie its new
// parent has not reaped yet.
func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	return len(fields) == 0 || fields[0] != "Z"
}

func TestABuildWhoseCallerWentAwayIsTheContextsError(t *testing.T) {
	b, _ := fakeBuilder(t, "hang")
	r := sample(t)
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(time.Second, cancel)
	if _, err := b.Build(ctx, t.TempDir(), &r); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v, want context.Canceled", err)
	}
}

func TestDescribeHoldsNothingSecret(t *testing.T) {
	r := sample(t)
	got := Describe(&r)
	if got != "kind=apk package=live.inframan.apnidukaan version=1 icon=svg" {
		t.Errorf("%q", got)
	}
}
