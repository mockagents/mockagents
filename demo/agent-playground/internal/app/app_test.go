package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	playground "github.com/mockagents/mockagents/demo/agent-playground"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/workflow"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// offline is an external mock URL that nothing needs to answer: New only
// records it.
const offline = "http://127.0.0.1:1/"

func privateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, dir)
	}
	return dir
}

func TestNewErrors(t *testing.T) {
	dir := t.TempDir()
	corrupt := filepath.Join(dir, "state.json")
	if err := os.WriteFile(corrupt, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for want, opts := range map[string]Options{
		"read config":          {ConfigPath: filepath.Join(dir, "missing.json")},
		"parse config":         {ConfigPath: corrupt},
		"defaults.review.mode": {ReviewMode: "maybe", MockURL: offline},
		"no valid agents":      {FixturesDir: dir},
		"load state":           {StatePath: corrupt, MockURL: offline},
	} {
		opts.Logger = quiet
		a, err := New(opts)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err %v, want %q", err, want)
		}
		if a != nil {
			t.Errorf("%s: New returned an app along with its error", want)
		}
	}
}

// The embedded mock extracts its fixtures to disk; a later wiring failure
// and Close must both remove them and stop the mock.
func TestEmbeddedMockLifecycle(t *testing.T) {
	tmp := privateTemp(t)
	corrupt := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(corrupt, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{StatePath: corrupt, Logger: quiet}); err == nil {
		t.Fatal("expected a state error after the mock started")
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("a failed New left temp data behind: %v", left)
	}

	a, err := New(Options{Logger: quiet, ReviewMode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if a.MockMode != "embedded" || a.Config.Current().Defaults.Review.Mode != "auto" {
		t.Errorf("mode %q review %q", a.MockMode, a.Config.Current().Defaults.Review.Mode)
	}
	embedded, err := playground.FS.ReadDir("mockagents")
	if err != nil {
		t.Fatal(err)
	}
	extracted, _ := filepath.Glob(filepath.Join(tmp, "playground-fixtures-*", "mockagents", "*.yaml"))
	if len(extracted) != len(embedded) {
		t.Errorf("%d fixtures extracted, want %d", len(extracted), len(embedded))
	}
	if err := a.Engine.Arm(context.Background(), []string{"pg-drill-flaky"}); err != nil {
		t.Errorf("the engine must be able to re-arm the embedded mock: %v", err)
	}
	a.Close()
	a.Close() // idempotent
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("Close left temp data behind: %v", left)
	}
	if resp, err := http.Get(a.MockURL + "/api/v1/health"); err == nil {
		resp.Body.Close()
		t.Error("the embedded mock still answers after Close")
	}
}

func TestExternalMockGetsTheKeyAndTrimmedURL(t *testing.T) {
	auth := make(chan string, 1)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth <- r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}))
	defer mock.Close()
	a, err := New(Options{MockURL: mock.URL + "/", MockAPIKey: "k", Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.MockMode != "external" || a.MockURL != mock.URL {
		t.Errorf("mock %s %q", a.MockMode, a.MockURL)
	}
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz %d %s", rec.Code, rec.Body)
	}
	if got := <-auth; got != "Bearer k" {
		t.Errorf("Authorization %q", got)
	}
}

// waiting is a workflow that blocks on a human gate.
type waiting struct{}

func (waiting) Info() workflow.Info           { return workflow.Info{Name: "waiting"} }
func (waiting) Validate(map[string]any) error { return nil }
func (waiting) Run(ctx context.Context, x *workflow.Exec) (any, error) {
	_, _, err := x.Gate(ctx, "t", "a", "c", nil, false)
	return nil, err
}

// Run serves until ctx ends; the shutdown fails the run in flight and flushes
// it, so a restart on the same state file sees it finished.
func TestRunShutsDownGracefullyAndPersists(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	a, err := New(Options{MockURL: offline, StatePath: state, Logger: quiet, WatchdogInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.Engine.Register(waiting{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, ln) }()

	resp, err := http.Post("http://"+ln.Addr().String()+"/api/workflows/waiting/runs?wait=10", "application/json", strings.NewReader(`{"options":{"review_mode":"manual"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var run struct{ ID, Phase string }
	err = json.NewDecoder(resp.Body).Decode(&run)
	resp.Body.Close()
	if err != nil || run.Phase != workflow.PhaseAwaitingReview {
		t.Fatalf("run %+v %v", run, err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	if _, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second); err == nil {
		t.Error("the listener is still open")
	}

	b, err := New(Options{MockURL: offline, StatePath: state, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	got, err := b.Engine.Store.Get(run.ID)
	if err != nil || got.Status != workflow.StatusFailed || got.Error.Code != workflow.CodeShutdown {
		t.Fatalf("persisted run %+v %v", got, err)
	}
}

// A state file written by a crashed process is recovered during New.
func TestNewRecoversInterruptedRuns(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(state, []byte(`{"version":1,"runs":[{"id":"run_x","status":"in_progress","created_at":"2026-01-01T00:00:00Z"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := New(Options{MockURL: offline, StatePath: state, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if r, err := a.Engine.Store.Get("run_x"); err != nil || r.Error == nil || r.Error.Code != workflow.CodeInterrupted {
		t.Errorf("run %+v %v", r, err)
	}
	if raw, _ := os.ReadFile(state); !strings.Contains(string(raw), workflow.CodeInterrupted) {
		t.Error("the recovery must be written back at once")
	}
}

func TestRunReportsServeFailure(t *testing.T) {
	a, err := New(Options{MockURL: offline, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	if err := a.Run(context.Background(), ln); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Run on a closed listener = %v", err)
	}
}
