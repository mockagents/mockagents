package workflow

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mockagents/mockagents/demo/agent-playground/internal/agents"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/config"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/llm"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/retry"
)

// provider answers every model call with a closure.
type provider func(r *llm.Request) (*llm.Response, error)

func (provider) Name() string { return "fake" }
func (p provider) Complete(_ context.Context, r *llm.Request) (*llm.Response, error) {
	return p(r)
}

func useProvider(e *Engine, p provider) {
	e.Runtime.Providers = map[string]llm.Provider{"openai": p, "anthropic": p, "gemini": p}
}

// runBody runs one closure as a workflow and returns the finished run.
func runBody(t *testing.T, e *Engine, opts RunOptions, body func(ctx context.Context, x *Exec) (any, error)) *Run {
	t.Helper()
	e.Register(fn{"body", body})
	r, err := e.Start("body", nil, opts, StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return wait(t, e, r.ID)
}

func update(t *testing.T, e *Engine, fn func(c *config.Config)) {
	t.Helper()
	if _, _, err := e.Config.Update(func(c *config.Config) error { fn(c); return nil }); err != nil {
		t.Fatal(err)
	}
}

// Run-level overrides (tier, retry, stream) reach the model call.
func TestInvokeAppliesRunOverrides(t *testing.T) {
	e := newEngine(t)
	var models []string
	var streamed []bool
	useProvider(e, func(r *llm.Request) (*llm.Response, error) {
		models, streamed = append(models, r.Model), append(streamed, r.Stream)
		if len(models) == 1 {
			return nil, &llm.APIError{Status: 503}
		}
		if r.OnDelta != nil {
			r.OnDelta("hi")
		}
		return &llm.Response{Content: "hi", FinishReason: "stop"}, nil
	})
	var live []string
	e.Register(fn{"body", func(ctx context.Context, x *Exec) (any, error) {
		res, err := x.Invoke(ctx, nil, "summarizer", "in", InvokeOptions{Options: agents.Options{OnEvent: func(ev agents.Event) { live = append(live, "caller:"+ev.Type) }}})
		if err != nil {
			return nil, err
		}
		return res.SessionID, nil
	}})
	r, err := e.Start("body", nil, RunOptions{Tiers: map[string]string{"summarizer": "llm"}, Stream: true, Retry: &retry.Policy{MaxRetries: 1, InitialBackoffMS: 1, MaxBackoffMS: 1}},
		StartOptions{OnEvent: func(ev agents.Event) { live = append(live, ev.Type) }})
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, e, r.ID)
	if r.Status != StatusCompleted {
		t.Fatalf("run failed: %+v", r.Error)
	}
	if !reflect.DeepEqual(models, []string{"llm-summarizer", "llm-summarizer"}) || !streamed[1] {
		t.Errorf("models %v streamed %v", models, streamed)
	}
	if want := []string{"route", "caller:route", "retry", "caller:retry", "delta", "caller:delta"}; !reflect.DeepEqual(live, want) {
		t.Errorf("live events %v, want %v", live, want)
	}
	for _, ev := range r.Events {
		if ev.Type == "delta" {
			t.Error("deltas must not fill the persisted event log")
		}
	}
	if s, _ := r.Output.(string); !strings.HasPrefix(s, r.ID+".summarizer.") {
		t.Errorf("session id %q should be prefixed with the run id", s)
	}
	if r.Stats.LLMCalls != 1 || r.Stats.Retries != 1 || r.Stats.LLMTierCall != 1 || r.Stats.SLMCalls != 0 {
		t.Errorf("stats %+v", r.Stats)
	}
	if n := len(e.Reviews.List(Filter{RunID: r.ID, Kind: ReviewAudit})); n != 1 {
		t.Errorf("%d audit items, want 1", n)
	}
}

func TestInvokeFailureIsAgentFailed(t *testing.T) {
	e := newEngine(t)
	useProvider(e, func(*llm.Request) (*llm.Response, error) { return nil, &llm.APIError{Status: 400, Message: "nope"} })
	r := runBody(t, e, RunOptions{}, func(ctx context.Context, x *Exec) (any, error) {
		return x.Step(ctx, "ask", "agent", func(ctx context.Context, h *StepHandle) (any, error) {
			_, err := x.Invoke(ctx, h, "planner", "in", InvokeOptions{})
			return nil, err
		})
	})
	if r.Status != StatusFailed || r.Error.Code != CodeAgentFailed || r.Error.Step != "ask" || !strings.Contains(r.Error.Message, "nope") {
		t.Fatalf("error %+v", r.Error)
	}
	if r.Steps[0].Status != StepFailed || r.Steps[0].Agent != "planner" || r.Steps[0].Attempts != 1 {
		t.Errorf("step %+v", r.Steps[0])
	}
	if len(r.ReviewIDs) != 0 {
		t.Error("a failed call has no output to audit")
	}
}

func TestEscalateErrors(t *testing.T) {
	e := newEngine(t)
	r := runBody(t, e, RunOptions{}, func(ctx context.Context, x *Exec) (any, error) {
		if _, err := x.Escalate(ctx, nil, "ghost", "in", "why", InvokeOptions{}); !errors.Is(err, config.ErrUnknownAgent) {
			t.Errorf("unknown agent: %v", err)
		}
		_, err := x.Escalate(ctx, nil, "reply-writer", "in", "why", InvokeOptions{})
		return nil, err
	})
	if r.Error == nil || r.Error.Code != CodeStepFailed || !strings.Contains(r.Error.Message, "no LLM tier") {
		t.Fatalf("error %+v", r.Error)
	}
	if r.Stats.Escalations != 0 {
		t.Error("an impossible escalation must not be counted")
	}
}

// on_timeout=approve lets an unanswered gate through, recorded as automatic.
func TestGateTimeoutPolicyApprove(t *testing.T) {
	e := newEngine(t)
	update(t, e, func(c *config.Config) { c.Defaults.Review.OnTimeout = "approve" })
	r := runBody(t, e, RunOptions{ReviewMode: "manual", ReviewTimeoutMS: 1000}, func(ctx context.Context, x *Exec) (any, error) {
		d, _, err := x.Gate(ctx, "t", "a", "c", nil, true)
		return d.Reviewer, err
	})
	if r.Status != StatusCompleted || r.Output != "timeout-policy" {
		t.Fatalf("run %s output %v error %+v", r.Status, r.Output, r.Error)
	}
	if it := e.Reviews.List(Filter{RunID: r.ID})[0]; it.Status != ReviewAutoApproved || !it.Decision.Auto {
		t.Errorf("review %+v", it)
	}
}

// An unanswered tool approval declines the tool but lets the agent answer;
// any other approval error aborts it.
func TestApproveToolTimeoutDeclines(t *testing.T) {
	e := newEngine(t)
	r := runBody(t, e, RunOptions{ReviewMode: "manual", ReviewTimeoutMS: 1000}, func(ctx context.Context, x *Exec) (any, error) {
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := x.approveTool(cctx, agents.ApprovalRequest{Agent: "a", Tool: "t"}); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled approval: %v", err)
		}
		a, err := x.approveTool(ctx, agents.ApprovalRequest{Agent: "a", Tool: "refund", Arguments: map[string]any{"n": 1}})
		if a.Approved || a.Reviewer != "timeout-policy" {
			t.Errorf("approval %+v", a)
		}
		return nil, err
	})
	if r.Status != StatusCompleted {
		t.Fatalf("error %+v", r.Error)
	}
	it := e.Reviews.List(Filter{RunID: r.ID, Kind: ReviewToolApproval})[0]
	if it.Status != ReviewExpired || it.Title != "Approve refund requested by a" {
		t.Errorf("review %+v", it)
	}
}

// The gate never waits past the run deadline, whatever the review timeout.
func TestGateIsBoundedByRunDeadline(t *testing.T) {
	e := newEngine(t)
	r := runBody(t, e, RunOptions{ReviewMode: "manual", RunTimeoutMS: 1200}, func(ctx context.Context, x *Exec) (any, error) {
		_, _, err := x.Gate(ctx, "t", "a", "c", nil, false)
		return nil, err
	})
	if r.Error == nil || r.Error.Code != CodeReviewTimeout {
		t.Fatalf("error %+v, want review_timeout before the run deadline", r.Error)
	}
}

// decide answers each gate of a run in turn.
func decide(t *testing.T, e *Engine, id string, ds ...Decision) *Run {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, d := range ds {
		var gate ReviewItem
		pending := true
		if _, err := e.Wait(ctx, id, func(*Run) bool {
			p := e.Reviews.List(Filter{RunID: id, Status: ReviewPending, Kind: ReviewGate, Blocking: &pending})
			if len(p) == 1 {
				gate = p[0]
			}
			return len(p) == 1
		}); err != nil || gate.ID == "" {
			t.Fatalf("no pending gate: %v", err)
		}
		if _, err := e.Reviews.Decide(gate.ID, d); err != nil {
			t.Fatalf("%s: %v (allowed %v)", d.Action, err, gate.AllowedActions)
		}
	}
	return wait(t, e, id)
}

func reviewLoop(ctx context.Context, x *Exec) (any, error) {
	draft, history, err := x.ReviewLoop(ctx, "T", "a", "draft", nil)
	return map[string]any{"draft": draft, "decisions": len(history)}, err
}

func TestReviewLoopStopsOfferingReviseAtTheLimit(t *testing.T) {
	e := newEngine(t)
	update(t, e, func(c *config.Config) { c.Defaults.Review.MaxRevisions = 1 })
	var prompt string
	useProvider(e, func(r *llm.Request) (*llm.Response, error) {
		prompt = r.Messages[0].Content
		return &llm.Response{Content: "better", FinishReason: "stop"}, nil
	})
	e.Register(fn{"loop", reviewLoop})
	r, _ := e.Start("loop", nil, RunOptions{ReviewMode: "manual"}, StartOptions{})
	r = decide(t, e, r.ID, Decision{Action: ActionRevise}, Decision{Action: ActionApprove})
	if r.Status != StatusCompleted || !reflect.DeepEqual(r.Output, map[string]any{"draft": "better", "decisions": 2.0}) {
		t.Fatalf("output %v error %+v", r.Output, r.Error)
	}
	if !strings.Contains(prompt, "Reviewer feedback: improve clarity\nDraft:\ndraft") {
		t.Errorf("a revise without a comment uses the default feedback: %q", prompt)
	}
	gates := e.Reviews.List(Filter{RunID: r.ID, Kind: ReviewGate}) // newest first
	if !reflect.DeepEqual(gates[1].AllowedActions, []string{ActionApprove, ActionReject, ActionRevise}) || !reflect.DeepEqual(gates[0].AllowedActions, []string{ActionApprove, ActionReject}) {
		t.Errorf("allowed actions %v then %v", gates[1].AllowedActions, gates[0].AllowedActions)
	}
}

func TestReviewLoopEditorFailureKeepsDraft(t *testing.T) {
	e := newEngine(t)
	useProvider(e, func(*llm.Request) (*llm.Response, error) { return nil, &llm.APIError{Status: 400} })
	e.Register(fn{"loop", reviewLoop})
	r, _ := e.Start("loop", nil, RunOptions{ReviewMode: "manual"}, StartOptions{})
	r = decide(t, e, r.ID, Decision{Action: ActionRevise, Comment: "shorter"})
	if r.Status != StatusFailed || r.Error.Code != CodeAgentFailed || r.Error.Step != "revise #1" {
		t.Fatalf("error %+v", r.Error)
	}
	if r.Output.(map[string]any)["draft"] != "draft" {
		t.Errorf("the last good draft should be kept: %v", r.Output)
	}
}

func TestStepIsRefusedOnceCancelled(t *testing.T) {
	e := newEngine(t)
	r := runBody(t, e, RunOptions{}, func(ctx context.Context, x *Exec) (any, error) {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return x.Step(ctx, "late", "logic", func(context.Context, *StepHandle) (any, error) { t.Error("step body ran"); return nil, nil })
	})
	if len(r.Steps) != 0 {
		t.Errorf("steps %+v", r.Steps)
	}
}

func TestEventLogIsBounded(t *testing.T) {
	e := newEngine(t)
	r := runBody(t, e, RunOptions{}, func(_ context.Context, x *Exec) (any, error) {
		for i := range maxEvents + 10 {
			x.Event("e", map[string]any{"i": i})
		}
		return nil, nil
	})
	if len(r.Events) != maxEvents || r.Events[0].Data["i"] != 10.0 {
		t.Errorf("%d events, first %v: the oldest are dropped", len(r.Events), r.Events[0].Data)
	}
}

func TestParallelReturnsTheRootCause(t *testing.T) {
	boom := errors.New("boom")
	sibling := make(chan error, 1)
	err := Parallel(context.Background(),
		func(ctx context.Context) error { <-ctx.Done(); sibling <- ctx.Err(); return ctx.Err() },
		func(context.Context) error { return boom })
	if !errors.Is(err, boom) || errors.Is(err, context.Canceled) {
		t.Errorf("err %v, want only the root cause", err)
	}
	if !errors.Is(<-sibling, context.Canceled) {
		t.Error("the first failure must cancel its siblings")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Parallel(ctx, func(ctx context.Context) error { return ctx.Err() }); !errors.Is(err, context.Canceled) {
		t.Errorf("caller cancellation: %v", err)
	}
	if err := Parallel(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Errorf("err %v", err)
	}
}

func TestClassifyWorkflowErrors(t *testing.T) {
	for _, tc := range []struct {
		err        error
		code, step string
	}{
		{&RunError{Code: "custom", Message: "m", Step: "own"}, "custom", "own"},
		{fmt.Errorf("wrapped: %w", Fail(CodeGuardFailed, "g%d", 1)), CodeGuardFailed, "s"},
		{fmt.Errorf("db: %w", context.DeadlineExceeded), CodeDeadlineExceeded, "s"},
		{errors.New("plain"), CodeStepFailed, "s"},
	} {
		e := newEngine(t)
		r := runBody(t, e, RunOptions{}, func(ctx context.Context, x *Exec) (any, error) {
			_, _ = x.Step(ctx, "s", "logic", func(context.Context, *StepHandle) (any, error) { return nil, nil })
			return nil, tc.err
		})
		if r.Error.Code != tc.code || r.Error.Step != tc.step {
			t.Errorf("%v -> %+v, want %s at %s", tc.err, r.Error, tc.code, tc.step)
		}
	}
	if got := Fail("c", "n=%d", 2).Error(); got != "c: n=2" {
		t.Errorf("RunError.Error() = %q", got)
	}
}

func TestStartRejectsBadOptions(t *testing.T) {
	e := newEngine(t)
	e.Register(fn{"ok", func(context.Context, *Exec) (any, error) { return nil, nil }})
	for name, o := range map[string]RunOptions{
		"unknown agent \"ghost\"": {Tiers: map[string]string{"ghost": "llm"}},
		"watchdog_stall_ms":       {Retry: &retry.Policy{MaxBackoffMS: 119_000}},
		"review_timeout_ms":       {ReviewTimeoutMS: 5},
		"max_retries":             {Retry: &retry.Policy{MaxRetries: 6}},
	} {
		_, err := e.Start("ok", nil, o, StartOptions{})
		var ie *InputError
		if !errors.As(err, &ie) || !strings.Contains(err.Error(), name) || ie.Unwrap() == nil {
			t.Errorf("err %v, want an InputError mentioning %s", err, name)
		}
	}
	if n := len(e.Store.List(RunFilter{})); n != 0 {
		t.Errorf("%d runs created by rejected requests", n)
	}
}

func TestWaitReturnsSnapshotWhenCallerGivesUp(t *testing.T) {
	e := newEngine(t)
	e.Register(fn{"hang", func(ctx context.Context, _ *Exec) (any, error) { <-ctx.Done(); return nil, ctx.Err() }})
	r, _ := e.Start("hang", nil, RunOptions{}, StartOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := e.Wait(ctx, r.ID, nil)
	if err != nil || got.ID != r.ID || got.Terminal() {
		t.Errorf("got %+v err %v", got, err)
	}
	done := make(chan struct{})
	wctx, stop := context.WithCancel(context.Background())
	go func() { e.RunWatchdog(wctx, time.Hour); close(done) }()
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("RunWatchdog ignored its context")
	}
}

func TestReviewWaitAndDecisionEdges(t *testing.T) {
	var changed []string
	b := NewReviewBook(func(id string) { changed = append(changed, id) })
	ctx := context.Background()
	if _, err := b.Wait(ctx, "nope", time.Second); !errors.Is(err, ErrReviewNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := b.Decide("nope", Decision{}); !errors.Is(err, ErrReviewNotFound) {
		t.Errorf("unknown: %v", err)
	}
	audit := b.Create(ReviewItem{RunID: "r", AllowedActions: []string{ActionFlag}})
	if _, err := b.Wait(ctx, audit.ID, time.Second); !errors.Is(err, ErrReviewNotPending) {
		t.Errorf("nothing ever wakes a wait on a non-blocking item: %v", err)
	}
	if it, err := b.Decide(audit.ID, Decision{Action: ActionFlag}); err != nil || it.Status != ReviewFlagged || it.Decision.Reviewer != "anonymous" || it.Decision.DecidedAt.IsZero() {
		t.Errorf("flagged %+v %v", it, err)
	}
	b.Expire(audit.ID, "too late")
	if it, _ := b.Get(audit.ID); it.Status != ReviewFlagged {
		t.Error("expiring a decided item must not overwrite the decision")
	}
	gate := b.Create(ReviewItem{RunID: "r", Blocking: true, AllowedActions: []string{ActionReject}})
	if it, err := b.Decide(gate.ID, Decision{Action: ActionReject, Reviewer: "me"}); err != nil || it.Status != ReviewRejected {
		t.Errorf("rejected %+v %v", it, err)
	}
	if d, err := b.Wait(ctx, gate.ID, time.Second); err != nil || d.Reviewer != "me" {
		t.Errorf("waiting after the decision returns it: %+v %v", d, err)
	}
	if len(changed) != 4 {
		t.Errorf("onChange calls %v, want one per create and decision", changed)
	}
}
