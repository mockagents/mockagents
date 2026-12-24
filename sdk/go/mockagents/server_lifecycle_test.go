package mockagents

// Subprocess lifecycle tests for Server. The test binary re-executes itself as
// the child (see TestMain), so Start/Stop run against a real process without
// needing a mockagents binary.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeServerEnv selects how the re-executed test binary behaves:
//
//	healthy        serve /api/v1/health, exit 0 on interrupt
//	stubborn       serve /api/v1/health, ignore interrupts
//	unhealthy      answer /api/v1/health with 503 forever
//	crash-late     serve /api/v1/health, exit 4 when /crash is requested
const fakeServerEnv = "MOCKAGENTS_SDK_TEST_FAKE_SERVER"

func runFakeServer(mode string) {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	port := fs.Int("port", 0, "")
	agentsDir := fs.String("agents-dir", "", "")
	logLevel := fs.String("log-level", "", "")
	if len(os.Args) < 2 || os.Args[1] != "start" {
		fmt.Fprintf(os.Stderr, "fake server: unexpected arguments %q\n", os.Args[1:])
		os.Exit(2)
	}
	_ = fs.Parse(os.Args[2:])

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() {
		for range sig {
			fmt.Println("fake server: interrupt received")
			if mode != "stubborn" {
				os.Exit(0)
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		if mode == "unhealthy" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/crash", func(http.ResponseWriter, *http.Request) { os.Exit(4) })
	fmt.Printf("fake server: agents-dir=%s log-level=%s\n", *agentsDir, *logLevel)
	fmt.Fprintln(os.Stderr, http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", *port), mux))
	os.Exit(1)
}

func newFakeProcessServer(t *testing.T, mode string, opts ServerOptions) *Server {
	t.Helper()
	t.Setenv(fakeServerEnv, mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	opts.BinaryPath = exe
	srv, err := NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Stop(10 * time.Second) })
	return srv
}

func TestServerStartServeStopRestart(t *testing.T) {
	agents := t.TempDir()
	srv := newFakeProcessServer(t, "healthy", ServerOptions{AgentsDir: agents})
	ctx := context.Background()

	if srv.IsRunning() {
		t.Fatal("running before Start")
	}
	if err := srv.Start(ctx, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if !srv.IsRunning() || srv.Port == 0 {
		t.Fatalf("running=%v port=%d after Start", srv.IsRunning(), srv.Port)
	}
	health, err := srv.Client().Health(ctx)
	if err != nil || health["status"] != "ok" {
		t.Fatalf("health = %v, %v", health, err)
	}
	if want := "agents-dir=" + agents + " log-level=warn"; !strings.Contains(srv.Logs(), want) {
		t.Errorf("logs = %q, want %q", srv.Logs(), want)
	}
	if err := srv.Start(ctx, time.Second); err == nil || !strings.Contains(err.Error(), "already started") {
		t.Fatalf("second Start = %v, want already started", err)
	}

	if err := srv.Stop(20 * time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if srv.IsRunning() {
		t.Fatal("running after Stop")
	}
	if _, err := srv.Client().Health(ctx); err == nil {
		t.Fatal("the child still answers after Stop")
	}
	if runtime.GOOS != "windows" && !strings.Contains(srv.Logs(), "interrupt received") {
		t.Errorf("Stop did not interrupt gracefully; logs = %q", srv.Logs())
	}
	if err := srv.Stop(time.Second); err != nil {
		t.Fatalf("second Stop: %v", err)
	}

	if err := srv.Start(ctx, 20*time.Second); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if strings.Contains(srv.Logs(), "interrupt received") {
		t.Errorf("logs of the previous run survived a restart: %q", srv.Logs())
	}
}

func TestServerStopWithoutStart(t *testing.T) {
	if err := (&Server{}).Stop(time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestServerStopKillsChildThatIgnoresInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Stop always kills on Windows")
	}
	srv := newFakeProcessServer(t, "stubborn", ServerOptions{})
	if err := srv.Start(context.Background(), 20*time.Second); err != nil {
		t.Fatal(err)
	}
	err := srv.Stop(200 * time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not exit within 200ms, killed") {
		t.Fatalf("Stop = %v, want a killed error", err)
	}
	if srv.IsRunning() {
		t.Fatal("running after kill")
	}
	if _, err := srv.Client().Health(context.Background()); err == nil {
		t.Fatal("the child survived the kill")
	}
	if err := srv.Stop(time.Second); err != nil {
		t.Fatalf("Stop after kill: %v", err)
	}
}

func TestServerNoticesACrashAndCanRestart(t *testing.T) {
	srv := newFakeProcessServer(t, "crash-late", ServerOptions{})
	ctx := context.Background()
	if err := srv.Start(ctx, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if resp, err := http.Get(srv.URL() + "/crash"); err == nil {
		resp.Body.Close()
		t.Fatal("/crash answered; the child should have died")
	}
	deadline := time.Now().Add(10 * time.Second)
	for srv.IsRunning() {
		if time.Now().After(deadline) {
			t.Fatal("IsRunning never noticed that the child died")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Start after a crash replaces the dead process without a Stop in between.
	if err := srv.Start(ctx, 20*time.Second); err != nil {
		t.Fatalf("restart after crash: %v", err)
	}
	if !srv.IsRunning() {
		t.Fatal("not running after restart")
	}
}

func TestServerStartHealthTimeoutTearsDownChild(t *testing.T) {
	srv := newFakeProcessServer(t, "unhealthy", ServerOptions{LogLevel: "debug"})
	err := srv.Start(context.Background(), 1500*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not become ready within 1.5s") {
		t.Fatalf("Start = %v, want a readiness timeout", err)
	}
	if !strings.Contains(err.Error(), "log-level=debug") {
		t.Errorf("the error should carry the child's logs: %v", err)
	}
	if srv.IsRunning() {
		t.Fatal("the child leaked after a failed Start")
	}
	if resp, err := http.Get(srv.URL() + "/api/v1/health"); err == nil {
		resp.Body.Close()
		t.Fatal("the child still answers after a failed Start")
	}
}

func TestServerStartCancelledContextTearsDownChild(t *testing.T) {
	srv := newFakeProcessServer(t, "unhealthy", ServerOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(200*time.Millisecond, cancel)
	defer timer.Stop()
	start := time.Now()
	err := srv.Start(ctx, time.Minute)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Fatalf("Start took %s after cancellation", elapsed)
	}
	if srv.IsRunning() {
		t.Fatal("the child leaked after a cancelled Start")
	}
}

func TestServerStartMissingBinary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-binary")
	srv, err := NewServer(ServerOptions{BinaryPath: missing})
	if err != nil {
		t.Fatal(err)
	}
	err = srv.Start(context.Background(), time.Second)
	// Windows resolves the path itself and reports exec.ErrNotFound.
	missingErr := errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound)
	if !missingErr || !strings.Contains(err.Error(), "no-such-binary") {
		t.Fatalf("Start = %v, want a not-exist error naming the binary", err)
	}
	if srv.IsRunning() {
		t.Fatal("running after a failed spawn")
	}
	if err := srv.Stop(time.Second); err != nil {
		t.Fatalf("Stop after a failed spawn: %v", err)
	}
}

func TestNewServerDefaultsAndDiscovery(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOCKAGENTS_BINARY", bin)
	srv, err := NewServer(ServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if srv.BinaryPath != bin || srv.AgentsDir != "./agents" || srv.LogLevel != "warn" {
		t.Fatalf("defaults = binary %q agents %q level %q", srv.BinaryPath, srv.AgentsDir, srv.LogLevel)
	}
}

func TestTrustedInstallLocationsAreAbsolute(t *testing.T) {
	locations := trustedInstallLocations()
	if len(locations) == 0 {
		t.Fatal("no trusted install locations")
	}
	for _, l := range locations {
		if !filepath.IsAbs(l.root) || l.directory != filepath.Join(l.root, "bin") {
			t.Errorf("location = %+v, want an absolute root and its bin directory", l)
		}
	}
}

func TestFindBinarySkipsNonExecutableAndSymlinkEscapes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits and symlinks")
	}
	t.Setenv("MOCKAGENTS_BINARY", "")
	t.Setenv("MOCKAGENTS_BIN", "")
	t.Chdir(t.TempDir())
	write := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
	}
	plain, escape, good := t.TempDir(), t.TempDir(), t.TempDir()
	outside := filepath.Join(t.TempDir(), "evil")
	write(filepath.Join(plain, "mockagents"), 0o644)
	write(outside, 0o755)
	if err := os.Symlink(outside, filepath.Join(escape, "mockagents")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(good, "mockagents"), 0o755)
	want, err := filepath.EvalSymlinks(filepath.Join(good, "mockagents"))
	if err != nil {
		t.Fatal(err)
	}
	loc := func(d string) trustedInstallLocation { return trustedInstallLocation{root: d, directory: d} }
	missing := loc(filepath.Join(good, "missing"))
	if got := findBinary([]trustedInstallLocation{missing, loc(plain), loc(escape)}); got != "" {
		t.Fatalf("findBinary = %q, want nothing trusted", got)
	}
	if got := findBinary([]trustedInstallLocation{missing, loc(plain), loc(escape), loc(good)}); got != want {
		t.Fatalf("findBinary = %q, want %q", got, want)
	}
}

func TestWaitForHealthRetriesUntilReady(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/api/v1/health" || hits < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	err := waitForHealth(context.Background(), srv.URL, 20*time.Second, make(chan error))
	srv.Close() // also the happens-before edge for reading hits
	if err != nil || hits != 3 {
		t.Fatalf("waitForHealth = %v after %d probes, want ready on the third", err, hits)
	}
}

func TestProcessExitedErrorReportsCleanExit(t *testing.T) {
	exited := make(chan error, 1)
	exited <- nil
	err := waitForHealth(context.Background(), "http://127.0.0.1:0", time.Second, exited)
	if err == nil || !strings.Contains(err.Error(), "exited before becoming ready (exit status 0)") {
		t.Fatalf("err = %v", err)
	}
}
