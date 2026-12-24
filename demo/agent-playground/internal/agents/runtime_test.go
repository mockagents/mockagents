package agents

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mockagents/mockagents/demo/agent-playground/internal/config"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/llm"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/metrics"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/retry"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/router"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/tools"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/trace"
)

// script is a provider that replays one reply per call and records requests.
type script struct {
	mu      sync.Mutex
	replies []func(ctx context.Context, r *llm.Request) (*llm.Response, error)
	reqs    []llm.Request
}

func (*script) Name() string { return "script" }

func (s *script) Complete(ctx context.Context, r *llm.Request) (*llm.Response, error) {
	s.mu.Lock()
	n := len(s.reqs)
	s.reqs = append(s.reqs, *r)
	s.mu.Unlock()
	if n >= len(s.replies) {
		n = len(s.replies) - 1 // the last reply repeats
	}
	return s.replies[n](ctx, r)
}

type reply = func(context.Context, *llm.Request) (*llm.Response, error)

func say(text string) reply {
	return func(context.Context, *llm.Request) (*llm.Response, error) {
		return &llm.Response{Content: text, FinishReason: "stop", Usage: llm.Usage{InputTokens: 1000, OutputTokens: 1000}}, nil
	}
}

func fail(err error) reply {
	return func(context.Context, *llm.Request) (*llm.Response, error) { return nil, err }
}

func call(calls ...llm.ToolCall) reply {
	return func(context.Context, *llm.Request) (*llm.Response, error) {
		return &llm.Response{ToolCalls: calls, FinishReason: "tool_calls"}, nil
	}
}

var (
	primary = config.ModelRef{Provider: "openai", Model: "primary"}
	second  = config.ModelRef{Provider: "openai", Model: "second"}
)

// newRuntime wires one agent "a" (all tools, primary -> second fallback)
// to the scripted provider. Backoff sleeps are recorded, not slept.
func newRuntime(t *testing.T, replies ...reply) (*Runtime, *script, *[]time.Duration) {
	t.Helper()
	reg := tools.NewRegistry()
	cfg, err := config.Load("../../config/playground.json", reg.Names())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agents = []config.Agent{{
		Name: "a", Role: "reason", Tier: "llm", Models: map[string]config.ModelRef{"llm": primary},
		Fallback: []config.ModelRef{second}, Tools: reg.Names(), SystemPrompt: "sys",
		Retry: &retry.Policy{MaxRetries: 2, InitialBackoffMS: 100, MaxBackoffMS: 1000, Multiplier: 2},
	}}
	cfg.Pricing = map[string]config.Price{"primary": {InputPer1K: 1, OutputPer1K: 2}}
	p := &script{replies: replies}
	var slept []time.Duration
	return &Runtime{
		Config: config.NewStore(cfg, reg.Names()), Providers: map[string]llm.Provider{"openai": p}, Tools: reg,
		Metrics: metrics.New(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Sleep: func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil },
	}, p, &slept
}

func TestInvokeRetriesHonoursRetryAfterThenFallsBack(t *testing.T) {
	busy := &llm.APIError{Status: 429, RetryAfter: 700 * time.Millisecond, Headers: map[string]string{"X-Mockagents-Chaos": "429"}}
	rt, p, slept := newRuntime(t, fail(busy), fail(&llm.APIError{Status: 503}), fail(busy), say("from second"))
	var events []string
	tr := trace.New(nil)
	res, err := rt.Invoke(trace.WithTrace(context.Background(), tr), "a", "hi", Options{OnEvent: func(e Event) { events = append(events, e.Type) }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "from second" || res.Model != second || !res.FallbackUsed || res.Attempts != 4 || res.Retries != 2 {
		t.Errorf("result %+v", res)
	}
	if want := []time.Duration{700 * time.Millisecond, 200 * time.Millisecond}; !reflect.DeepEqual(*slept, want) {
		t.Errorf("backoffs %v, want %v", *slept, want)
	}
	if want := []string{EventRoute, EventRetry, EventRetry, EventFallback}; !reflect.DeepEqual(events, want) {
		t.Errorf("events %v, want %v", events, want)
	}
	if len(res.ModelCalls) != 2 || res.ModelCalls[0].Outcome != "failed" || res.ModelCalls[0].Attempts != 3 || res.ModelCalls[1].Outcome != "ok" || !res.ModelCalls[1].Fallback {
		t.Errorf("model calls %+v", res.ModelCalls)
	}
	if res.CostUSD != 0 {
		t.Errorf("an unpriced model costs 0, got %v", res.CostUSD)
	}
	if rt.Metrics.Value("playground_fallbacks_total", "agent", "a", "model", "second") != 1 {
		t.Error("fallback not counted")
	}
	var statuses []any
	for _, s := range tr.Snapshot() {
		if s.Kind == trace.KindAttempt && s.Error != "" {
			statuses = append(statuses, s.Attrs["http_status"], s.Attrs["retry_after_ms"])
		}
	}
	if want := []any{429, int64(700), 503, nil, 429, int64(700)}; !reflect.DeepEqual(statuses, want) {
		t.Errorf("attempt spans recorded %v, want %v", statuses, want)
	}
	if p.reqs[0].Model != "primary" || p.reqs[3].Model != "second" || p.reqs[0].System != "sys" {
		t.Errorf("requests %+v", p.reqs)
	}
}

func TestInvokeFailureNamesEveryModel(t *testing.T) {
	rt, _, _ := newRuntime(t, fail(&llm.APIError{Provider: "openai", Status: 400, Message: "bad"}))
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{})
	var ce *CallError
	if !errors.As(err, &ce) || !reflect.DeepEqual(ce.Models, []string{"openai/primary", "openai/second"}) {
		t.Fatalf("err %v", err)
	}
	var api *llm.APIError
	if !errors.As(err, &api) || !strings.Contains(err.Error(), "agent a failed on openai/primary -> openai/second") {
		t.Errorf("error %q must keep its cause", err)
	}
	if res == nil || res.Attempts != 2 || res.Retries != 0 {
		t.Errorf("HTTP 400 is permanent, one attempt per model: %+v", res)
	}
	if rt.Metrics.Value("playground_llm_calls_total", "agent", "a", "tier", "llm", "outcome", "error") != 1 {
		t.Error("failed call not counted")
	}
}

func TestInvokeSkipsModelsWithoutAProvider(t *testing.T) {
	rt, _, _ := newRuntime(t, say("ok"))
	missing := router.Decision{Tier: "llm", Model: config.ModelRef{Provider: "acme", Model: "x"}}
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{Decision: &missing})
	if err != nil || res.Model != second || !res.FallbackUsed {
		t.Fatalf("res %+v err %v", res, err)
	}
	delete(rt.Providers, "openai")
	if _, err = rt.Invoke(context.Background(), "a", "hi", Options{}); err == nil || !strings.Contains(err.Error(), `no provider "openai" configured`) {
		t.Errorf("err %v", err)
	}
	if _, err = rt.Invoke(context.Background(), "ghost", "hi", Options{}); !errors.Is(err, config.ErrUnknownAgent) {
		t.Errorf("err %v", err)
	}
}

func TestInvokeCancellationStopsTheChain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rt, p, _ := newRuntime(t, func(context.Context, *llm.Request) (*llm.Response, error) {
		cancel()
		return nil, &llm.APIError{Status: 503}
	})
	if _, err := rt.Invoke(ctx, "a", "hi", Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if len(p.reqs) != 1 {
		t.Errorf("%d attempts after cancellation, want no retry and no fallback", len(p.reqs))
	}
}

func TestInvokeContinuesTruncatedAnswersWithinBound(t *testing.T) {
	cut := func(s string) reply {
		return func(context.Context, *llm.Request) (*llm.Response, error) {
			return &llm.Response{Content: s, FinishReason: "length", Usage: llm.Usage{InputTokens: 1000, OutputTokens: 500}}, nil
		}
	}
	rt, p, _ := newRuntime(t, cut("one"), cut("two"), cut("three"))
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{MaxContinuations: 1, History: []llm.Message{{Role: "user", Content: "earlier"}}})
	if err != nil || res.Output != "one two" || res.Continuations != 1 || res.FinishReason != "length" {
		t.Fatalf("res %+v err %v", res, err)
	}
	if res.CostUSD != 4 { // 2 turns x (1K in x $1 + 0.5K out x $2)
		t.Errorf("cost %v, want 4", res.CostUSD)
	}
	msgs := p.reqs[1].Messages
	if len(msgs) != 4 || msgs[0].Content != "earlier" || msgs[1].Content != "hi" || msgs[2].Content != "one" || msgs[3].Role != "user" {
		t.Errorf("continuation messages %+v", msgs)
	}
	if p.reqs[0].SessionID == "" || p.reqs[0].SessionID != p.reqs[1].SessionID {
		t.Error("every turn must share one session id")
	}
}

func TestInvokeRefusalEndsTheCall(t *testing.T) {
	rt, _, _ := newRuntime(t, func(context.Context, *llm.Request) (*llm.Response, error) {
		return &llm.Response{Refusal: "I can't help with that."}, nil
	})
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{})
	if err != nil || !res.Refused || res.Output != "I can't help with that." || res.FinishReason != "content_filter" {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestToolLoopIsBounded(t *testing.T) {
	rt, p, _ := newRuntime(t, call(llm.ToolCall{Name: "calculator", Arguments: `{"expression":"1+1"}`}))
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{MaxToolTurns: 2})
	if !errors.Is(err, ErrToolLoop) || len(res.ToolExecutions) != 2 || len(p.reqs) != 3 {
		t.Fatalf("err %v executions %d requests %d, want the third tool turn refused", err, len(res.ToolExecutions), len(p.reqs))
	}
	if res.ToolExecutions[0].CallID == "" || p.reqs[1].Messages[2].ToolCallID != res.ToolExecutions[0].CallID {
		t.Error("a call without an id gets one, and the tool result must reference it")
	}
}

// Each bad tool call becomes an error result for the model; nothing executes
// and the run carries on.
func TestToolFailuresAreReportedToTheModel(t *testing.T) {
	rt, p, _ := newRuntime(t, call(
		llm.ToolCall{ID: "1", Name: "rm_rf", Arguments: "{}"},
		llm.ToolCall{ID: "2", Name: "calculator", Arguments: `{"expression":`},
		llm.ToolCall{ID: "3", Name: "calculator", Arguments: `{"expression":"1/0"}`},
		llm.ToolCall{ID: "4", Name: "issue_refund", Arguments: `{"order_id":"ORD-1001","amount":1,"reason":"x"}`},
		llm.ToolCall{ID: "5", Name: "calculator", Arguments: `{"expression":"6*7"}`},
	), say("done"))
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{}) // no approver
	if err != nil || res.Output != "done" {
		t.Fatalf("res %+v err %v", res, err)
	}
	var outcomes []string
	for _, ex := range res.ToolExecutions {
		outcomes = append(outcomes, ex.Outcome)
	}
	if want := []string{"unknown_tool", "invalid_arguments", "error", "declined", "ok"}; !reflect.DeepEqual(outcomes, want) {
		t.Fatalf("outcomes %v, want %v", outcomes, want)
	}
	if a := res.ToolExecutions[3].Approval; a == nil || a.Approved || a.Reviewer != "policy" {
		t.Errorf("a side-effecting tool without an approver must be declined: %+v", a)
	}
	msgs := p.reqs[1].Messages // user, assistant, 5 results, decline note
	if len(msgs) != 8 {
		t.Fatalf("messages %+v", msgs)
	}
	for i, m := range msgs[2:7] {
		if m.Role != "tool" || m.IsError != (i != 4) {
			t.Errorf("tool message %d: %+v", i, m)
		}
	}
	if !strings.Contains(msgs[4].Content, "division by zero") || !strings.Contains(msgs[6].Content, "42") || !strings.Contains(msgs[7].Content, "issue_refund action was declined") {
		t.Errorf("model must see each outcome: %+v", msgs)
	}
}

func TestApproverErrorAbortsTheCall(t *testing.T) {
	rt, _, _ := newRuntime(t, call(llm.ToolCall{ID: "1", Name: "issue_refund", Arguments: `{"order_id":"ORD-1001","amount":1,"reason":"x"}`}))
	boom := errors.New("review store down")
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{Approver: func(_ context.Context, r ApprovalRequest) (Approval, error) {
		if r.Tool != "issue_refund" || r.Arguments["order_id"] != "ORD-1001" {
			t.Errorf("approval request %+v", r)
		}
		return Approval{Approved: true}, boom
	}})
	if !errors.Is(err, boom) || len(res.ToolExecutions) != 1 || res.ToolExecutions[0].Outcome != "error" {
		t.Fatalf("res %+v err %v", res, err)
	}
	refund, _ := rt.Tools.Get("issue_refund")
	out, _ := refund.Execute(context.Background(), map[string]any{"order_id": "ORD-1001", "amount": 1.0})
	if out.(map[string]any)["status"] != "refunded" {
		t.Error("the refund must not have been issued when approval errored")
	}
}

func TestBrokenStreamDowngradesToNonStreaming(t *testing.T) {
	rt, p, _ := newRuntime(t, func(_ context.Context, r *llm.Request) (*llm.Response, error) {
		r.OnDelta("par")
		return nil, &llm.StreamError{Reason: "cut", Partial: "par"}
	}, say("whole"))
	stream := true
	var got []Event
	res, err := rt.Invoke(context.Background(), "a", "hi", Options{Stream: &stream, AttemptTimeout: time.Minute, OnEvent: func(e Event) { got = append(got, e) }})
	if err != nil || res.Output != "whole" || !res.StreamFallback || res.Retries != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
	if !p.reqs[0].Stream || p.reqs[1].Stream || p.reqs[1].OnDelta != nil {
		t.Error("the retry must not stream")
	}
	if len(got) != 4 || got[1].Type != EventDelta || got[1].Data["text"] != "par" || got[2].Type != EventReset || got[3].Type != EventRetry {
		t.Errorf("clients must be told to discard the partial text: %+v", got)
	}
}

// Without a key the providers send a placeholder, because real APIs (and the
// mock) reject requests with no credential.
func TestNewProvidersPlaceholderKey(t *testing.T) {
	ps := NewProviders("http://127.0.0.1:1", "")
	for _, name := range config.Providers {
		if p, ok := ps[name]; !ok || p.Name() != name {
			t.Errorf("provider %q missing or misnamed", name)
		}
	}
}
