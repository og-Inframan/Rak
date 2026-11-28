// Package pgtest gives a test a fresh Postgres database on a throwaway
// server. A test that calls URL is skipped unless ENGINE_TEST_PG=1.
//
// The server is, in order of preference:
//   - ENGINE_TEST_PG_URL: a server already running, as a role that may
//     create databases (postgres://postgres@127.0.0.1:5432/postgres);
//   - Postgres's binaries in PGBIN (/usr/lib/postgresql/16/bin by default,
//     else initdb on the PATH): a cluster made in a temporary directory, run
//     on 127.0.0.1 with fsync off. As root it runs as the postgres user (or
//     nobody), since initdb refuses root;
//   - Docker's postgres:16 image, where the daemon answers.
//
// One server is started for a test binary, on first use, and each URL is a
// database of its own on it, dropped when the test ends. Call Main from the
// package's TestMain to stop the server after the tests; without it the
// server stops when the test binary exits (its parent-death signal), and its
// directory is removed by the next run. Test binaries run in parallel
// (go test ./store/... ./conformance/) each have a server of their own.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Enabled says ENGINE_TEST_PG=1.
func Enabled() bool { return os.Getenv("ENGINE_TEST_PG") == "1" }

var (
	once   sync.Once
	admin  string // the server's URL, as its superuser, to the postgres database
	failed error
	stop   func()
)

// URL is a fresh, empty database for t, dropped when t ends. It skips t
// unless ENGINE_TEST_PG=1, and fails it where no server can be started.
func URL(t testing.TB) string {
	t.Helper()
	if !Enabled() {
		t.Skip("set ENGINE_TEST_PG=1 to run the Postgres tests")
	}
	once.Do(func() { admin, stop, failed = start() })
	if failed != nil {
		t.Fatalf("pgtest: %v", failed)
	}
	ctx := context.Background()
	name := "test_" + randomHex(8)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("pgtest: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("pgtest: %v", err)
	}
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, admin)
		if err != nil {
			return
		}
		defer conn.Close(ctx)
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	return withDatabase(admin, name)
}

// Main runs the package's tests and stops the server URL started. Call it
// from TestMain: func TestMain(m *testing.M) { pgtest.Main(m) }.
func Main(m *testing.M) {
	code := m.Run()
	if stop != nil {
		stop()
	}
	os.Exit(code)
}

func withDatabase(url, name string) string {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return url
	}
	host := cfg.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	auth := cfg.User
	if cfg.Password != "" {
		auth += ":" + cfg.Password
	}
	return fmt.Sprintf("postgres://%s@%s:%d/%s?sslmode=disable", auth, host, cfg.Port, name)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func start() (string, func(), error) {
	if url := os.Getenv("ENGINE_TEST_PG_URL"); url != "" {
		return url, func() {}, waitReady(url, 30*time.Second)
	}
	if bin := pgBin(); bin != "" {
		return startLocal(bin)
	}
	if exec.Command("docker", "info").Run() == nil {
		return startDocker()
	}
	return "", nil, errors.New("no Postgres to test against: set PGBIN to Postgres's bin directory, " +
		"ENGINE_TEST_PG_URL to a server's URL, or start Docker")
}

func pgBin() string {
	for _, dir := range []string{os.Getenv("PGBIN"), "/usr/lib/postgresql/16/bin"} {
		if dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "initdb")); err == nil {
			return dir
		}
	}
	if p, err := exec.LookPath("initdb"); err == nil {
		return filepath.Dir(p)
	}
	return ""
}

// runAs is who the server runs as: the postgres user (or nobody) as root,
// else whoever runs the tests (nil).
func runAs() (*syscall.Credential, int, int, error) {
	if os.Geteuid() != 0 {
		return nil, -1, -1, nil
	}
	for _, name := range []string{"postgres", "nobody"} {
		u, err := user.Lookup(name)
		if err != nil {
			continue
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}, uid, gid, nil
	}
	return nil, -1, -1, errors.New("running as root, and there is no postgres or nobody user to run Postgres as")
}

const dirPrefix = "rak-pgtest-"

// tempRoot is where the server's directory goes: the temporary directory,
// or /tmp where another user (the server's) could not reach into it.
func tempRoot(otherUser bool) string {
	root := os.TempDir()
	if !otherUser {
		return root
	}
	for dir := root; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm()&0o001 == 0 {
			return "/tmp"
		}
		if parent := filepath.Dir(dir); parent == dir {
			return root
		}
	}
}

// owner is the lock this test binary holds on its server's directory for
// as long as it runs: the kernel lets go of it when the binary exits, which
// is how another run knows the directory is no longer anyone's.
var owner *os.File

func own(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, ".owner"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return err
	}
	owner = f
	return nil
}

// sweep removes the directories of test binaries that have exited.
func sweep() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), dirPrefix+"*"))
	if os.TempDir() != "/tmp" {
		more, _ := filepath.Glob(filepath.Join("/tmp", dirPrefix+"*"))
		dirs = append(dirs, more...)
	}
	for _, dir := range dirs {
		f, err := os.Open(filepath.Join(dir, ".owner"))
		if err != nil {
			continue // not made by this harness, or not yet owned
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		f.Close()
		if err == nil {
			_ = os.RemoveAll(dir) // its owner has exited
		}
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func startLocal(bin string) (string, func(), error) {
	sweep()
	cred, uid, gid, err := runAs()
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(tempRoot(cred != nil), dirPrefix)
	if err != nil {
		return "", nil, err
	}
	if err := own(dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	if cred != nil {
		if err := os.Chown(dir, uid, gid); err != nil {
			return "", nil, err
		}
	}
	data := filepath.Join(dir, "data")
	initdb := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-U", "postgres", "-A", "trust",
		"-E", "UTF8", "--locale=C", "--no-sync")
	initdb.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	initdb.Dir = dir
	if out, err := initdb.CombinedOutput(); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, fmt.Errorf("initdb: %v: %s", err, out)
	}
	port, err := freePort()
	if err != nil {
		return "", nil, err
	}
	logFile, err := os.Create(filepath.Join(dir, "server.log"))
	if err != nil {
		return "", nil, err
	}
	if cred != nil {
		_ = logFile.Chown(uid, gid)
	}
	cmd := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-p", strconv.Itoa(port),
		"-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=",
		"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off",
		"-c", "max_connections=300", "-c", "shared_buffers=64MB", "-c", "max_pred_locks_per_transaction=256")
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// The server stops when the test binary exits: its parent-death signal
	// is tied to the thread that started it, which this goroutine keeps.
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred, Pdeathsig: syscall.SIGINT}
	started := make(chan error, 1)
	exited := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		if err := cmd.Start(); err != nil {
			started <- err
			return
		}
		started <- nil
		_ = cmd.Wait()
		close(exited)
	}()
	if err := <-started; err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, fmt.Errorf("postgres: %w", err)
	}
	url := fmt.Sprintf("postgres://postgres@127.0.0.1:%d/postgres?sslmode=disable", port)
	stopIt := func() {
		_ = cmd.Process.Signal(syscall.SIGINT)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		_ = logFile.Close()
		_ = os.RemoveAll(dir)
	}
	if err := waitReady(url, 30*time.Second); err != nil {
		log, _ := os.ReadFile(filepath.Join(dir, "server.log"))
		stopIt()
		return "", nil, fmt.Errorf("%v\n%s", err, log)
	}
	return url, stopIt, nil
}

func startDocker() (string, func(), error) {
	out, err := exec.Command("docker", "run", "-d", "--rm", "-p", "127.0.0.1::5432",
		"-e", "POSTGRES_HOST_AUTH_METHOD=trust", "postgres:16",
		"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "max_connections=300").Output()
	if err != nil {
		return "", nil, fmt.Errorf("docker run postgres:16: %w", err)
	}
	id := strings.TrimSpace(string(out))
	stopIt := func() { _ = exec.Command("docker", "stop", id).Run() }
	out, err = exec.Command("docker", "port", id, "5432/tcp").Output()
	if err != nil {
		stopIt()
		return "", nil, fmt.Errorf("docker port: %w", err)
	}
	addr := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	url := "postgres://postgres@" + addr + "/postgres?sslmode=disable"
	if err := waitReady(url, 60*time.Second); err != nil {
		stopIt()
		return "", nil, err
	}
	return url, stopIt, nil
}

func waitReady(url string, within time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	var last error
	for {
		conn, err := pgx.Connect(ctx, url)
		if err == nil {
			err = conn.Ping(ctx)
			conn.Close(ctx)
			if err == nil {
				return nil
			}
		}
		last = err
		select {
		case <-ctx.Done():
			return fmt.Errorf("the server did not answer within %s: %v", within, last)
		case <-time.After(100 * time.Millisecond):
		}
	}
}
