package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// sse joins payloads into data-only SSE frames.
func sse(payloads ...string) string {
	var b strings.Builder
	for _, p := range payloads {
		b.WriteString("data: " + p + "\n\n")
	}
	return b.String()
}

// streamOnce runs one streaming completion against a server replying body.
func streamOnce(t *testing.T, mk func(Options) Provider, body string) (*Response, []string, error) {
	t.Helper()
	opts := fake(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Request-Id", "req-1")
		_, _ = io.WriteString(w, body)
	})
	var deltas []string
	resp, err := mk(opts).Complete(context.Background(), &Request{
		Model: "m", Stream: true, OnDelta: func(s string) { deltas = append(deltas, s) },
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	return resp, deltas, err
}

func openAI(o Options) Provider    { return NewOpenAI(o) }
func anthropic(o Options) Provider { return NewAnthropic(o) }

const (
	anStart = `{"type":"message_start","message":{"model":"claude-x","usage":{"input_tokens":7}}}`
	anText0 = `{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`
	anHel   = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`
	anLo    = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}`
	anEnd   = `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}`
	anStop  = `{"type":"message_stop"}`
)

func TestAnthropicStreamAssemblesTextAndParallelToolCalls(t *testing.T) {
	resp, deltas, err := streamOnce(t, anthropic, sse(anStart, anText0, `{"type":"ping"}`, anHel, anLo,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"t1","name":"lookup"}}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"t2","name":"noargs"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"id\":"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"1}"}}`,
		`{"type":"content_block_delta","index":9,"delta":{"type":"input_json_delta","partial_json":"orphan"}}`,
		`{"type":"content_block_delta","index":1}`,
		`{"type":"content_block_stop","index":1}`, anEnd, anStop))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "Hello" || strings.Join(deltas, "|") != "Hel|lo" {
		t.Errorf("content %q deltas %v", resp.Content, deltas)
	}
	want := []ToolCall{{ID: "t1", Name: "lookup", Arguments: `{"id":1}`}, {ID: "t2", Name: "noargs", Arguments: "{}"}}
	if !reflect.DeepEqual(resp.ToolCalls, want) {
		t.Errorf("tool calls %+v, want %+v", resp.ToolCalls, want)
	}
	if resp.Model != "claude-x" || resp.FinishReason != "tool_calls" || resp.Usage != (Usage{InputTokens: 7, OutputTokens: 9}) || !resp.Streamed {
		t.Errorf("metadata %+v", resp)
	}
	if resp.Headers["X-Request-Id"] != "req-1" {
		t.Errorf("headers %v", resp.Headers)
	}
}

func TestOpenAIStreamAssemblesInterleavedToolCallsAndUsage(t *testing.T) {
	resp, _, err := streamOnce(t, openAI, sse(
		`{"model":"gpt-x","choices":[{"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"second","arguments":"{\"y\""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"first","arguments":"{}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":":2}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4}}`, `[DONE]`))
	if err != nil {
		t.Fatal(err)
	}
	want := []ToolCall{{ID: "a", Name: "first", Arguments: "{}"}, {ID: "b", Name: "second", Arguments: `{"y":2}`}}
	if !reflect.DeepEqual(resp.ToolCalls, want) {
		t.Errorf("tool calls %+v, want %+v", resp.ToolCalls, want)
	}
	if resp.Model != "gpt-x" || resp.FinishReason != "tool_calls" || resp.Usage != (Usage{InputTokens: 3, OutputTokens: 4}) {
		t.Errorf("metadata %+v", resp)
	}
}

// Every way a stream can break must surface as a retryable StreamError that
// keeps the partial text, never as a truncated success.
func TestBrokenStreamsAreRetryableStreamErrors(t *testing.T) {
	oaHel := `{"choices":[{"delta":{"content":"Hel"}}]}`
	for name, tc := range map[string]struct {
		mk     func(Options) Provider
		body   string
		reason string
	}{
		"anthropic truncated":      {anthropic, sse(anStart, anText0, anHel), "without message_stop"},
		"anthropic malformed":      {anthropic, sse(anStart, anText0, anHel, `{"type":`), "malformed SSE frame"},
		"anthropic error event":    {anthropic, sse(anStart, anText0, anHel, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`, anStop), "overloaded_error: busy"},
		"anthropic error, no body": {anthropic, sse(anStart, anText0, anHel, `{"type":"error"}`), "stream error"},
		"openai malformed":         {openAI, sse(oaHel, `{"choices":[`), "malformed SSE frame"},
		"openai error then cut":    {openAI, sse(oaHel, `{"error":{"message":"server_error"}}`), "without a finish frame"},
	} {
		t.Run(name, func(t *testing.T) {
			resp, _, err := streamOnce(t, tc.mk, tc.body)
			var se *StreamError
			if !errors.As(err, &se) || resp != nil {
				t.Fatalf("resp=%+v err=%v, want a StreamError", resp, err)
			}
			if se.Partial != "Hel" || !strings.Contains(se.Reason, tc.reason) {
				t.Errorf("StreamError %+v, want reason %q and partial Hel", se, tc.reason)
			}
			if !strings.Contains(err.Error(), "received 3 chars") {
				t.Errorf("message %q should report how much arrived", err)
			}
			if r, reason, _ := Classify(err); !r || reason != "stream_integrity" {
				t.Errorf("classified %v %s", r, reason)
			}
		})
	}
}

// A connection dropped inside the response body is a transport failure for
// streaming and non-streaming calls alike.
func TestConnectionDroppedMidBodyIsTransportError(t *testing.T) {
	for name, mk := range map[string]func(Options) Provider{"openai": openAI, "anthropic": anthropic} {
		for _, stream := range []bool{true, false} {
			opts := fake(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "1000")
				_, _ = io.WriteString(w, "data: ")
			})
			_, err := mk(opts).Complete(context.Background(), &Request{Model: "m", Stream: stream})
			var te *TransportError
			if !errors.As(err, &te) || te.Provider != name || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("%s stream=%v: %v, want a TransportError wrapping ErrUnexpectedEOF", name, stream, err)
			}
			if r, reason, _ := Classify(err); !r || reason != "transport" {
				t.Errorf("%s stream=%v classified %v %s", name, stream, r, reason)
			}
		}
	}
}

// Headers arrive, then the body hangs: the attempt timer makes it retryable,
// while the caller's own cancellation or deadline stays permanent.
func TestStalledStreamClassification(t *testing.T) {
	started := make(chan struct{}, 1)
	opts := fake(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	call := func(ctx context.Context) error {
		_, err := NewAnthropic(opts).Complete(ctx, &Request{Model: "m", Stream: true})
		return err
	}

	ctx, cancel := WithAttemptTimeout(context.Background(), 100*time.Millisecond)
	err := call(ctx)
	cancel()
	if r, reason, _ := Classify(err); !r || reason != "attempt_timeout" || !errors.Is(err, ErrAttemptTimeout) {
		t.Errorf("attempt timeout: %v %s (%v)", r, reason, err)
	}

	select {
	case <-started:
	default:
	}
	ctx, cancel = WithAttemptTimeout(context.Background(), 0) // 0 = no per-attempt limit
	defer cancel()
	go func() { <-started; cancel() }()
	if r, reason, _ := Classify(call(ctx)); r || reason != "cancelled" {
		t.Errorf("caller cancellation: %v %s", r, reason)
	}

	ctx, cancel2 := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel2()
	if r, reason, _ := Classify(call(ctx)); r || reason != "deadline_exceeded" {
		t.Errorf("caller deadline: %v %s", r, reason)
	}
}

func TestGarbledOrEmptySuccessBodies(t *testing.T) {
	gemini := func(o Options) Provider { return NewGemini(o) }
	for name, tc := range map[string]struct {
		mk         func(Options) Provider
		body, want string
	}{
		"openai garbled":       {openAI, "<html>", "decode response"},
		"anthropic garbled":    {anthropic, "<html>", "decode response"},
		"gemini garbled":       {gemini, "<html>", "decode response"},
		"openai no choices":    {openAI, `{"choices":[]}`, "no choices"},
		"gemini no candidates": {gemini, `{"candidates":[]}`, "no candidates"},
	} {
		opts := fake(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.body) })
		_, err := tc.mk(opts).Complete(context.Background(), &Request{Model: "m"})
		var te *TransportError
		if !errors.As(err, &te) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want a TransportError mentioning %q", name, err, tc.want)
		}
	}
}

func TestGeminiRequestMappingAndStreamFallback(t *testing.T) {
	var body string
	opts := fake(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"a"},{"text":"b"}]},"finishReason":"MAX_TOKENS"}]}`)
	})
	temp := 0.5
	var deltas []string
	resp, err := NewGemini(opts).Complete(context.Background(), &Request{
		Model: "g", System: "sys", Temperature: &temp, MaxTokens: 9, Stream: true, OnDelta: func(s string) { deltas = append(deltas, s) },
		Messages: []Message{{Role: "user", Content: "q"}, {Role: "assistant", Content: "a"}, {Role: "user", Content: "q2"}},
	})
	if err != nil || resp.Content != "ab" || resp.FinishReason != "length" || resp.Model != "g" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	if !reflect.DeepEqual(deltas, []string{"ab"}) {
		t.Errorf("a streaming request gets the whole answer as one delta, got %v", deltas)
	}
	want := `{"contents":[{"role":"user","parts":[{"text":"q"}]},{"role":"model","parts":[{"text":"a"}]},{"role":"user","parts":[{"text":"q2"}]}],` +
		`"systemInstruction":{"parts":[{"text":"sys"}]},"generationConfig":{"temperature":0.5,"maxOutputTokens":9}}`
	if body != want {
		t.Errorf("wire body\n got %s\nwant %s", body, want)
	}
	if _, err := NewGemini(opts).Complete(context.Background(), &Request{Messages: []Message{{Role: "tool", Content: "x"}}}); !errors.Is(err, errNoTools) {
		t.Errorf("tool history must be refused, got %v", err)
	}
}

func TestAPIErrorMessageFallsBackToBodyThenStatusText(t *testing.T) {
	var body string
	opts := fake(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, body)
	})
	for _, tc := range []struct{ body, want string }{
		{`{"error":{"status":"UNAVAILABLE","message":"try later"}}`, "gemini: HTTP 502 UNAVAILABLE: try later"},
		{" upstream died \n", "gemini: HTTP 502: upstream died"},
		{"", "gemini: HTTP 502: Bad Gateway"},
	} {
		body = tc.body
		if _, err := NewGemini(opts).Complete(context.Background(), &Request{Model: "m"}); err == nil || err.Error() != tc.want {
			t.Errorf("body %q: error %v, want %q", tc.body, err, tc.want)
		}
	}
	if _, err := NewOpenAI(Options{BaseURL: "http://bad host"}).Complete(context.Background(), &Request{}); err == nil || !strings.Contains(err.Error(), "build request") {
		t.Errorf("an unusable base URL should fail while building the request: %v", err)
	}
}

func TestClassifyRemainingClasses(t *testing.T) {
	for _, tc := range []struct {
		err    error
		retry  bool
		reason string
	}{
		{nil, false, ""},
		{&APIError{Status: 408}, true, "http_408"},
		{&APIError{Status: 409}, true, "http_409"},
		{&APIError{Status: 425}, true, "http_425"},
		{&APIError{Status: 422}, false, "http_422"},
		{errors.New("odd"), false, "unknown"},
	} {
		if r, reason, _ := Classify(tc.err); r != tc.retry || reason != tc.reason {
			t.Errorf("Classify(%v) = %v %q, want %v %q", tc.err, r, reason, tc.retry, tc.reason)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"": 0, " 1.5 ": 1500 * time.Millisecond, "-3": 0, "soon": 0,
		time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat): 0,
	} {
		if got := parseRetryAfter(in); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", in, got, want)
		}
	}
	if got := parseRetryAfter(time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)); got < 59*time.Minute || got > time.Hour {
		t.Errorf("HTTP-date one hour ahead = %v", got)
	}
}

func TestNormalizeFinish(t *testing.T) {
	for in, want := range map[string]string{
		"end_turn": "stop", "STOP": "stop", "max_tokens": "length", "function_call": "tool_calls",
		"SAFETY": "content_filter", "refusal": "content_filter", "": "", "Weird": "weird",
	} {
		if got := normalizeFinish(in); got != want {
			t.Errorf("normalizeFinish(%q) = %q, want %q", in, got, want)
		}
	}
}
