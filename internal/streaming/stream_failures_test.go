package streaming

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/types"
)

type streamFunc func(context.Context, http.ResponseWriter, *engine.Response, *types.StreamingConfig) error

var protocols = map[string]streamFunc{
	"openai": func(ctx context.Context, w http.ResponseWriter, r *engine.Response, c *types.StreamingConfig) error {
		return StreamOpenAI(ctx, w, r, c, 3, 4)
	},
	"anthropic": func(ctx context.Context, w http.ResponseWriter, r *engine.Response, c *types.StreamingConfig) error {
		return StreamAnthropic(ctx, w, r, c)
	},
	"gemini": func(ctx context.Context, w http.ResponseWriter, r *engine.Response, c *types.StreamingConfig) error {
		return StreamGemini(ctx, w, r, c, 3, 4)
	},
}

func noDelay() *types.StreamingConfig {
	zero := 0
	return &types.StreamingConfig{ChunkSize: 1, ChunkDelayMs: &zero}
}

func fullResponse() *engine.Response {
	return &engine.Response{
		Model: "m", Content: "one two three", Refusal: "no",
		ToolCalls: []types.ToolCallSpec{{Name: "lookup", Arguments: map[string]any{"query": strings.Repeat("x", 45)}}},
	}
}

// cutWriter is a client connection that stops at frame `at` (0-based): onCut
// runs instead of the write, and its error is what the write returns.
type cutWriter struct {
	*httptest.ResponseRecorder
	at, writes int
	onCut      func() error
}

func (w *cutWriter) Write(b []byte) (int, error) {
	n := w.writes
	w.writes++
	if n == w.at {
		if err := w.onCut(); err != nil {
			return 0, err
		}
	}
	return w.ResponseRecorder.Write(b)
}

var errGone = errors.New("client went away")

// TestStream_StopsWhenClientDisconnects cuts the connection at every frame in
// turn: the renderer must report it and never write another frame.
func TestStream_StopsWhenClientDisconnects(t *testing.T) {
	for name, stream := range protocols {
		t.Run(name, func(t *testing.T) {
			whole := &cutWriter{ResponseRecorder: httptest.NewRecorder(), at: -1}
			if err := stream(context.Background(), whole, fullResponse(), noDelay()); err != nil {
				t.Fatal(err)
			}
			if whole.writes < 5 {
				t.Fatalf("only %d frames; the fixture no longer exercises the stream", whole.writes)
			}
			for at := range whole.writes {
				w := &cutWriter{ResponseRecorder: httptest.NewRecorder(), at: at, onCut: func() error { return errGone }}
				if err := stream(context.Background(), w, fullResponse(), noDelay()); !errors.Is(err, errGone) {
					t.Errorf("cut at frame %d: error = %v", at, err)
				}
				if w.writes != at+1 {
					t.Errorf("cut at frame %d: wrote %d more frames", at, w.writes-at-1)
				}
			}
		})
	}
}

// TestStream_StopsPacingOnCancel: a cancelled request must not be paced to the
// end. Cancelling during the first frame leaves the stream unterminated.
func TestStream_StopsPacingOnCancel(t *testing.T) {
	for name, stream := range protocols {
		for kind, resp := range map[string]*engine.Response{
			"content":   {Model: "m", Content: "one two three"},
			"tool call": {Model: "m", ToolCalls: []types.ToolCallSpec{{Name: "lookup"}}},
		} {
			if name == "gemini" && kind == "tool call" {
				continue // a single frame: nothing left to pace
			}
			ctx, cancel := context.WithCancel(context.Background())
			w := &cutWriter{ResponseRecorder: httptest.NewRecorder(), onCut: func() error { cancel(); return nil }}
			if err := stream(ctx, w, resp, noDelay()); !errors.Is(err, context.Canceled) {
				t.Errorf("%s %s: error = %v, want context.Canceled", name, kind, err)
			}
			for _, terminal := range []string{"[DONE]", "message_stop", "finishReason"} {
				if strings.Contains(w.Body.String(), terminal) {
					t.Errorf("%s %s: cancelled stream carries %q", name, kind, terminal)
				}
			}
			cancel()
		}
	}
}

func TestStream_FaultsSuppressTerminalFrames(t *testing.T) {
	for name, stream := range protocols {
		for fault, cfg := range map[string]*types.StreamingConfig{
			"truncated": {ChunkSize: 1, TruncateAfterChunks: 1},
			"malformed": {ChunkSize: 1, Malformed: true},
		} {
			cfg.ChunkDelayMs = noDelay().ChunkDelayMs
			rec := httptest.NewRecorder()
			if err := stream(context.Background(), rec, fullResponse(), cfg); err != nil {
				t.Errorf("%s %s: an injected fault is not an error: %v", name, fault, err)
			}
			body := rec.Body.String()
			for _, terminal := range []string{"[DONE]", "message_stop", "finishReason", "lookup"} {
				if strings.Contains(body, terminal) {
					t.Errorf("%s %s: stream carries %q", name, fault, terminal)
				}
			}
			if got := strings.Contains(body, "mockagents_fault"); got != (fault == "malformed") {
				t.Errorf("%s %s: bad frame present = %v", name, fault, got)
			}
		}
	}
}

func TestFinishReasonMapping(t *testing.T) {
	for in, want := range map[string][2]string{
		"":               {"end_turn", "STOP"},
		"stop":           {"end_turn", "STOP"},
		"length":         {"max_tokens", "MAX_TOKENS"},
		"tool_calls":     {"tool_use", "STOP"},
		"content_filter": {"refusal", "SAFETY"},
		"recitation":     {"recitation", "RECITATION"},
	} {
		if got := [2]string{AnthropicStopReason(in), GeminiFinishReason(in)}; got != want {
			t.Errorf("%q → %v, want %v", in, got, want)
		}
	}
}

// plainWriter hides the recorder's Flush method.
type plainWriter struct{ http.ResponseWriter }

func TestSSEWriterFailures(t *testing.T) {
	for name, stream := range protocols {
		rec := httptest.NewRecorder()
		if err := stream(context.Background(), plainWriter{rec}, fullResponse(), nil); err == nil {
			t.Errorf("%s: streamed without a flusher", name)
		}
		if rec.Header().Get("Content-Type") != "" || rec.Body.Len() != 0 {
			t.Errorf("%s: committed a response the caller can no longer replace with an error", name)
		}
	}
	rec := httptest.NewRecorder()
	sse, err := NewSSEWriter(rec)
	if err != nil {
		t.Fatal(err)
	}
	if sse.WriteData(make(chan int)) == nil || sse.WriteEvent("x", make(chan int)) == nil {
		t.Error("unencodable payload accepted")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("a failed encode left a partial frame: %q", rec.Body)
	}
}
