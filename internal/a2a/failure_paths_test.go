package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/types"
)

func postRPC(s *Server, w http.ResponseWriter, body string, ctx context.Context) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx)
	s.RPCHandler().ServeHTTP(w, req)
}

func TestInvalidParams(t *testing.T) {
	s := NewServer(testDef())
	for _, method := range []string{"message/send", "tasks/get", "tasks/cancel"} {
		r := call(t, s, method, []int{1})
		require.NotNil(t, r.Error, method)
		assert.Equal(t, errInvalidParams, r.Error.Code, method)
	}
	task := sendMessage(t, s, "slow")
	r := call(t, s, "message/send", map[string]any{"message": map[string]any{
		"role": "user", "messageId": "m2", "taskId": task.ID, "contextId": "someone-elses",
		"parts": []any{map[string]any{"kind": "text", "text": "weather"}},
	}})
	require.NotNil(t, r.Error)
	assert.Equal(t, errInvalidParams, r.Error.Code)
	var after Task
	require.NoError(t, json.Unmarshal(call(t, s, "tasks/get", map[string]any{"id": task.ID}).Result, &after))
	assert.Len(t, after.History, len(task.History), "a rejected follow-up must not touch the task")
}

func TestTaskHistoryKeepsTheNewestMessages(t *testing.T) {
	s := NewServerWithOptions(testDef(), ServerOptions{MaxHistory: 3})
	task := sendMessage(t, s, "slow start")
	r := call(t, s, "message/send", map[string]any{"message": map[string]any{
		"role": "user", "messageId": "m2", "taskId": task.ID,
		"parts": []any{map[string]any{"kind": "text", "text": "slow again"}},
	}})
	require.Nil(t, r.Error)
	var got Task
	require.NoError(t, json.Unmarshal(r.Result, &got))
	require.Len(t, got.History, 3)
	assert.Equal(t, "agent", got.History[0].Role, "the oldest message is the one dropped")
	assert.Equal(t, "slow again", got.History[1].Parts[0].Text)
}

func TestRPCHandler_BadBodies(t *testing.T) {
	s := NewServer(testDef())
	req := httptest.NewRequest(http.MethodPost, "/", iotest.ErrReader(errors.New("reset")))
	rec := httptest.NewRecorder()
	s.RPCHandler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), fmt.Sprint(errParse))

	rec = httptest.NewRecorder()
	postRPC(s, rec, `{"jsonrpc":"2.0","method":"nobody/listens"}`, context.Background())
	assert.Equal(t, http.StatusNoContent, rec.Code, "notifications get no reply")
	assert.Zero(t, rec.Body.Len())

	rec = httptest.NewRecorder()
	postRPC(s, rec, `{"jsonrpc":"2.0","id":1,"method":"message/stream","params":[]}`, context.Background())
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"), "a refused stream is a plain JSON-RPC error")
	assert.Contains(t, rec.Body.String(), fmt.Sprint(errInvalidParams))
}

const streamBody = `{"jsonrpc":"2.0","id":1,"method":"message/stream","params":{"message":{"role":"user","messageId":"m","parts":[{"kind":"text","text":"weather"}]}}}`

type goneWriter struct {
	*httptest.ResponseRecorder
	writes int
	cancel func()
}

func (w *goneWriter) Write(b []byte) (int, error) {
	w.writes++
	if w.cancel != nil {
		w.cancel()
		return w.ResponseRecorder.Write(b)
	}
	return 0, errors.New("broken pipe")
}

func TestStreamStopsWhenClientLeaves(t *testing.T) {
	s := NewServer(testDef())
	w := &goneWriter{ResponseRecorder: httptest.NewRecorder()}
	postRPC(s, w, streamBody, context.Background())
	assert.Equal(t, 1, w.writes, "no frame may follow a failed write")

	ctx, cancel := context.WithCancel(context.Background())
	w = &goneWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	postRPC(s, w, streamBody, ctx)
	assert.Equal(t, 1, w.writes, "no frame may follow a cancelled request")
	assert.NotContains(t, w.Body.String(), `"final":true`)
}

func TestChaosDelays(t *testing.T) {
	const ping = `{"jsonrpc":"2.0","id":1,"method":"tasks/get","params":{"id":"x"}}`
	def := testDef()
	def.Spec.Faults = types.A2AFaults{LatencyMs: 30}
	rec := httptest.NewRecorder()
	start := time.Now()
	postRPC(NewServer(def), rec, ping, context.Background())
	assert.GreaterOrEqual(t, time.Since(start), 30*time.Millisecond)
	assert.Equal(t, "latency", rec.Header().Get("X-Mockagents-Chaos-Action"))
	assert.Contains(t, rec.Body.String(), fmt.Sprint(errTaskNotFound), "latency alone still serves the request")

	for name, faults := range map[string]types.A2AFaults{"latency": {LatencyMs: 60_000}, "timeout": {TimeoutMs: 60_000}} {
		def.Spec.Faults = faults
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		rec := httptest.NewRecorder()
		start := time.Now()
		postRPC(NewServer(def), rec, ping, ctx)
		assert.Less(t, time.Since(start), 10*time.Second, name)
		assert.Zero(t, rec.Body.Len(), "%s: answered a client that had left", name)
	}
}

func TestChaosFixtureNamesTheMatchedResponse(t *testing.T) {
	def := testDef()
	msg := func(text string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"message": map[string]any{"parts": []any{map[string]any{"kind": "text", "text": text}}}})
		return b
	}
	s := NewServer(def)
	assert.Equal(t, "weather", s.chaosFixture(&rpcRequest{Method: "message/send", Params: msg("the weather")}))
	assert.Equal(t, "default", s.chaosFixture(&rpcRequest{Method: "message/stream", Params: msg("other")}))
	assert.Empty(t, s.chaosFixture(&rpcRequest{Method: "tasks/get"}))
	assert.Empty(t, s.chaosFixture(&rpcRequest{Method: "message/send", Params: json.RawMessage("[]")}))
	def.Spec.Responses = nil
	assert.Empty(t, NewServer(def).chaosFixture(&rpcRequest{Method: "message/send", Params: msg("x")}))
}
