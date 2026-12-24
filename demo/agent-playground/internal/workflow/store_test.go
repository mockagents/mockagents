package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mockagents/mockagents/demo/agent-playground/internal/trace"
)

func addRun(s *Store, id, wf string) {
	now := time.Now()
	s.add(&Run{ID: id, Workflow: wf, Status: StatusInProgress, Phase: PhaseRunning, CreatedAt: now, HeartbeatAt: now, Input: map[string]any{}}, trace.New(nil))
}

func ids(runs []*Run) []string {
	out := []string{}
	for _, r := range runs {
		out = append(out, r.ID)
	}
	return out
}

// Eviction drops the oldest finished runs only: running runs and runs with a
// live subscriber survive even when the store is over its limit.
func TestStoreEvictsOldestFinishedRuns(t *testing.T) {
	s := NewStore(2)
	addRun(s, "running", "w")
	addRun(s, "watched", "w")
	_, unsub, err := s.Subscribe("watched")
	if err != nil {
		t.Fatal(err)
	}
	s.finish("watched", StatusCompleted, nil, nil)
	addRun(s, "done1", "w")
	s.finish("done1", StatusCompleted, nil, nil)
	if got := ids(s.List(RunFilter{})); !reflect.DeepEqual(got, []string{"done1", "watched", "running"}) {
		t.Fatalf("nothing evictable at insert time, so the store may exceed its limit: %v", got)
	}
	addRun(s, "new", "w")
	if got := ids(s.List(RunFilter{})); !reflect.DeepEqual(got, []string{"new", "watched", "running"}) {
		t.Fatalf("after eviction: %v", got)
	}
	if _, err := s.Get("done1"); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("evicted run still readable: %v", err)
	}
	unsub()
	addRun(s, "newer", "w")
	if got := ids(s.List(RunFilter{})); !reflect.DeepEqual(got, []string{"newer", "new", "running"}) {
		t.Fatalf("an unsubscribed finished run becomes evictable: %v", got)
	}
}

func TestStoreListFiltersNewestFirst(t *testing.T) {
	s := NewStore(0)
	for i := range 4 {
		addRun(s, fmt.Sprint(i), []string{"x", "y"}[i%2])
	}
	s.finish("0", StatusFailed, nil, &RunError{Code: "c"})
	s.update("2", func(r *Run) bool { r.Events = []RunEvent{{Type: "e"}}; return true })
	for _, tc := range []struct {
		f    RunFilter
		want []string
	}{
		{RunFilter{}, []string{"3", "2", "1", "0"}},
		{RunFilter{Workflow: "x"}, []string{"2", "0"}},
		{RunFilter{Status: StatusFailed}, []string{"0"}},
		{RunFilter{Status: StatusInProgress, Limit: 2}, []string{"3", "2"}},
	} {
		if got := ids(s.List(tc.f)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("List(%+v) = %v, want %v", tc.f, got, tc.want)
		}
	}
	if s.List(RunFilter{Workflow: "x"})[0].Events != nil {
		t.Error("list summaries omit the event log")
	}
	if r, _ := s.Get("2"); len(r.Events) != 1 {
		t.Error("Get keeps the event log")
	}
}

func TestStoreUnknownRuns(t *testing.T) {
	s := NewStore(1)
	s.touch("nope")
	if _, err := s.Trace("nope"); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("Trace: %v", err)
	}
	if _, _, err := s.Subscribe("nope"); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("Subscribe: %v", err)
	}
	if s.finish("nope", StatusFailed, nil, nil) || s.update("nope", func(*Run) bool { return true }) {
		t.Error("mutating an unknown run must report false")
	}
	e := newEngine(t)
	if _, err := e.Cancel("nope", ""); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("Cancel: %v", err)
	}
	if _, err := e.Wait(context.Background(), "nope", nil); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("Wait: %v", err)
	}
}

func TestLoadStateErrors(t *testing.T) {
	e := newEngine(t)
	if n, err := e.LoadState(); n != 0 || err != nil {
		t.Errorf("no state path: %d %v", n, err)
	}
	dir := t.TempDir()
	e.StatePath = filepath.Join(dir, "missing.json")
	if n, err := e.LoadState(); n != 0 || err != nil {
		t.Errorf("a missing file is a first start, not an error: %d %v", n, err)
	}
	e.StatePath = dir
	if _, err := e.LoadState(); err == nil {
		t.Error("an unreadable state path must be an error")
	}
	e.StatePath = filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(e.StatePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.LoadState(); err == nil || !strings.Contains(err.Error(), "corrupt.json") {
		t.Errorf("a corrupt state file must be reported, not overwritten: %v", err)
	}
	if raw, _ := os.ReadFile(e.StatePath); string(raw) != "{" {
		t.Errorf("corrupt file was modified: %q", raw)
	}
	e.StatePath = ""
}

// A run and a step caught mid-flight, plus a run with a status this version
// does not know, all come back failed; new ids do not collide.
func TestLoadStateClosesOpenStepsAndReviews(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	now := time.Now()
	err := writeState(path, &stateFile{
		Runs: []*Run{
			{ID: "new", Status: "paused", CreatedAt: now},
			{ID: "old", Status: StatusInProgress, CreatedAt: now.Add(-time.Hour), Steps: []*Step{{ID: "1", Status: StepCompleted}, {ID: "2", Status: StepRunning}}},
		},
		Traces: map[string][]trace.Span{"old": {{ID: "s001", Name: "open", Status: trace.StatusRunning}}},
		Reviews: []ReviewItem{
			{ID: "rev_0007", RunID: "old", Blocking: true, Status: ReviewPending, CreatedAt: now, AllowedActions: []string{ActionApprove}},
			{ID: "rev_0003", RunID: "old", Status: ReviewPending, CreatedAt: now.Add(-time.Minute), AllowedActions: []string{ActionFlag}},
			{ID: "rev_0005", RunID: "old", Blocking: true, Status: ReviewApproved, CreatedAt: now.Add(-time.Second)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	e := newEngine(t)
	e.StatePath = path
	if n, err := e.LoadState(); n != 2 || err != nil {
		t.Fatalf("recovered %d %v", n, err)
	}
	if got := ids(e.Store.List(RunFilter{Status: StatusFailed})); !reflect.DeepEqual(got, []string{"new", "old"}) {
		t.Errorf("failed runs, newest first: %v", got)
	}
	r, _ := e.Store.Get("old")
	if r.Error.Code != CodeInterrupted || r.Steps[0].Status != StepCompleted || r.Steps[1].Status != StepFailed || r.Steps[1].Error != "interrupted by restart" {
		t.Errorf("run %+v steps %+v %+v", r.Error, r.Steps[0], r.Steps[1])
	}
	if spans, _ := e.Store.Trace("old"); spans[0].Status != trace.StatusError || spans[0].End == nil {
		t.Errorf("open span %+v", spans[0])
	}

	// Pending blocking reviews expire; the rest keep their state and order.
	var got []string
	for _, it := range e.Reviews.All() {
		got = append(got, it.ID+"="+it.Status)
	}
	if want := []string{"rev_0003=pending", "rev_0005=approved", "rev_0007=expired"}; !reflect.DeepEqual(got, want) {
		t.Errorf("restored reviews %v, want %v", got, want)
	}
	if it, _ := e.Reviews.Get("rev_0007"); it.Decision == nil || it.Decision.Comment != "server restarted" {
		t.Errorf("expired review %+v", it.Decision)
	}
	if _, err := e.Reviews.Decide("rev_0003", Decision{Action: ActionFlag}); err != nil {
		t.Errorf("a restored audit item can still be reviewed: %v", err)
	}
	if it := e.Reviews.Create(ReviewItem{RunID: "x"}); it.ID != "rev_0008" {
		t.Errorf("next review id %s must continue after the highest restored id", it.ID)
	}
}

// A state path that cannot be written must not fail the run, and the state
// stays dirty so a later flush succeeds.
func TestPersistFailureIsRetried(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e := newEngine(t)
	e.StatePath = filepath.Join(blocker, "state.json") // parent is a file
	e.Register(fn{"ok", func(context.Context, *Exec) (any, error) { return 1, nil }})
	r, err := e.Start("ok", nil, RunOptions{}, StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := wait(t, e, r.ID); got.Status != StatusCompleted {
		t.Fatalf("run %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.Shutdown(ctx) // no goroutine may use StatePath while it changes
	e.StatePath = filepath.Join(dir, "good.json")

	done := make(chan struct{})
	go func() { e.RunPersister(ctx, 5*time.Millisecond); close(done) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(e.StatePath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the persister never flushed the dirty state")
		}
	}
	cancel()
	<-done
	e2 := newEngine(t)
	if st, _, err := e2.Store.loadState(e.StatePath); err != nil || len(st.Runs) != 1 || st.Runs[0].ID != r.ID {
		t.Fatalf("persisted state %+v %v", st, err)
	}
	(&Engine{}).RunPersister(context.Background(), time.Hour) // returns at once without a state path
}
