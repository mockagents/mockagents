package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mockagents/mockagents/internal/types"
)

func richServer() *Server {
	many := make([]string, 120)
	for i := range many {
		many[i] = fmt.Sprintf("v%03d", i)
	}
	return NewServer(&types.MCPServerDefinition{Spec: types.MCPServerSpec{
		Tools:     []types.MCPTool{{Name: "declared"}},
		Resources: []types.MCPResource{{URI: "file:///a", Text: "x"}},
		Prompts:   []types.MCPPrompt{{Name: "greet", Description: "says hi", Arguments: []types.MCPPromptArg{{Name: "who", Required: true}}}},
		Completions: []types.MCPCompletion{
			{RefType: "ref/prompt", RefName: "other", ArgName: "who", Values: []string{"wrong prompt"}},
			{RefType: "ref/prompt", ArgName: "who", Values: many},
		},
	}})
}

func rpc(t *testing.T, s *Server, method, params string) *Response {
	t.Helper()
	req := &Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method}
	if params != "" {
		req.Params = json.RawMessage(params)
	}
	resp := s.Handle(req)
	if resp == nil {
		t.Fatalf("%s: no response", method)
	}
	return resp
}

func TestInvalidParamsAreMinus32602(t *testing.T) {
	s := richServer()
	for _, tc := range []struct{ method, params string }{
		{"tools/call", `[]`},
		{"tools/call", `{}`},
		{"resources/read", `[]`},
		{"resources/subscribe", `[]`},
		{"resources/unsubscribe", `[]`},
		{"resources/unsubscribe", `{}`},
		{"prompts/get", `[]`},
		{"prompts/get", `{"name":"nope"}`},
		{"completion/complete", `[]`},
		{"completion/complete", `{"ref":{"type":"ref/prompt"},"argument":{}}`},
		{"completion/complete", `{"ref":{"type":"ref/tool"},"argument":{"name":"who"}}`},
		{"logging/setLevel", `[]`},
		{"logging/setLevel", `{}`},
		{"logging/setLevel", `{"level":"loud"}`},
	} {
		if resp := rpc(t, s, tc.method, tc.params); resp.Error == nil || resp.Error.Code != ErrInvalidParams {
			t.Errorf("%s %s: %+v", tc.method, tc.params, resp.Error)
		}
	}
	if resp := s.Handle(&Request{JSONRPC: "1.0", ID: json.RawMessage("1"), Method: "ping"}); resp.Error == nil || resp.Error.Code != ErrInvalidRequest {
		t.Errorf("wrong jsonrpc version: %+v", resp)
	}
	if resp := s.Handle(&Request{JSONRPC: "2.0"}); resp != nil {
		t.Errorf("a notification without a method must stay unanswered: %+v", resp)
	}
}

func TestPromptsListAndCompletionPaging(t *testing.T) {
	s := richServer()
	out, _ := json.Marshal(rpc(t, s, "prompts/list", "").Result)
	if !strings.Contains(string(out), `"name":"greet"`) || !strings.Contains(string(out), `"required":true`) {
		t.Errorf("prompts/list = %s", out)
	}
	out, _ = json.Marshal(rpc(t, s, "completion/complete", `{"ref":{"type":"ref/prompt","name":"greet"},"argument":{"name":"who"}}`).Result)
	var got struct {
		Completion struct {
			Values  []string
			Total   int
			HasMore bool
		}
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	c := got.Completion
	if len(c.Values) != 100 || c.Total != 120 || !c.HasMore || c.Values[0] != "v000" {
		t.Errorf("completion: %d values, total %d, hasMore %v", len(c.Values), c.Total, c.HasMore)
	}
}

func TestUnknownToolErrorListsRegisteredTools(t *testing.T) {
	s := richServer()
	s.RegisterTool(types.MCPTool{Name: "registered"}, func(context.Context, map[string]any) (ToolResult, error) { return ToolResult{}, nil })
	out, _ := json.Marshal(rpc(t, s, "tools/call", `{"name":"nope"}`))
	for _, name := range []string{"declared", "registered"} {
		if !strings.Contains(string(out), name) {
			t.Errorf("error does not list %q: %s", name, out)
		}
	}
}

// failingRW fails every read and every write from the nth (0-based) on.
type failingRW struct{ writesLeft int }

var errPipe = errors.New("broken pipe")

func (f *failingRW) Read([]byte) (int, error) { return 0, errPipe }
func (f *failingRW) Write(b []byte) (int, error) {
	if f.writesLeft == 0 {
		return 0, errPipe
	}
	f.writesLeft--
	return len(b), nil
}

func TestServeStdioReportsBrokenPipes(t *testing.T) {
	const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"
	const note = `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
	fault := types.MCPFaults{Error: true}
	for name, tc := range map[string]struct {
		in     string
		faults types.MCPFaults
		writes int
		queued bool
	}{
		"response":          {in: ping},
		"newline":           {in: ping, writes: 1},
		"overlong frame":    {in: strings.Repeat("x", maxStdioFrameBytes+1) + "\n"},
		"injected error":    {in: ping, faults: fault},
		"pushed notication": {in: note, queued: true},
	} {
		s := richServer()
		if tc.queued {
			s.EmitNotification("notifications/tools/list_changed", nil)
		}
		if err := ServeStdioWithFaults(s, strings.NewReader(tc.in), &failingRW{writesLeft: tc.writes}, tc.faults); !errors.Is(err, errPipe) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := ServeStdio(richServer(), &failingRW{}, io.Discard); !errors.Is(err, errPipe) {
		t.Errorf("read failure: %v", err)
	}
	if err := ServeStdioWithFaults(richServer(), io.MultiReader(strings.NewReader(ping[:len(ping)-1]), &failingRW{}), io.Discard, fault); !errors.Is(err, errPipe) {
		t.Errorf("read failure after a faulted frame: %v", err)
	}
}

func TestStdioFaultsAtEndOfInputAndForNotifications(t *testing.T) {
	const ping = `{"jsonrpc":"2.0","id":7,"method":"ping"}` // no trailing newline
	const note = `{"jsonrpc":"2.0","method":"notifications/x"}`
	for name, f := range map[string]types.MCPFaults{
		"error": {Error: true}, "malformed": {Malformed: true}, "timeout": {TimeoutMs: 1}, "latency": {LatencyMs: 1, Error: true},
	} {
		var out bytes.Buffer
		if err := ServeStdioWithFaults(richServer(), strings.NewReader(ping), &out, f); err != nil || out.Len() == 0 {
			t.Errorf("%s: err %v, output %q", name, err, out.String())
		}
		out.Reset()
		if err := ServeStdioWithFaults(richServer(), strings.NewReader(note), &out, f); err != nil || out.Len() != 0 {
			t.Errorf("%s: a notification must never be answered: %v %q", name, err, out.String())
		}
	}
	// Frames the fault layer cannot attribute go to the server unchanged.
	var out bytes.Buffer
	if err := ServeStdioWithFaults(richServer(), strings.NewReader("{broken\n"), &out, types.MCPFaults{Error: true}); err != nil || !strings.Contains(out.String(), "-32700") {
		t.Errorf("unparsable frame: %v %s", err, out.String())
	}
}

type unreadable struct{}

func (unreadable) Read([]byte) (int, error) { return 0, errPipe }
func (unreadable) Close() error             { return nil }

type noFlush struct{ http.ResponseWriter }

func do(h http.Handler, method, body string, set func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	if set != nil {
		set(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHTTPEntryPointsRejectBadRequests(t *testing.T) {
	s := richServer()
	stream := NewStreamableHTTPHandler(s)
	badBody := func(r *http.Request) { r.Body = unreadable{} }
	evil := func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }
	for name, tc := range map[string]struct {
		h            http.Handler
		method, body string
		set          func(*http.Request)
		want         int
	}{
		"legacy unreadable body":     {NewHTTPHandler(s), "POST", "", badBody, 400},
		"streamable unreadable body": {stream, "POST", "", badBody, 400},
		"notify wrong method":        {NewNotifyHandler(s), "GET", "", nil, 405},
		"admin notify foreign page":  {NewStreamableNotifyHandler(stream), "POST", `{"method":"x"}`, evil, 403},
		"admin notify wrong method":  {NewStreamableNotifyHandler(stream), "GET", "", nil, 405},
		"admin notify bad json":      {NewStreamableNotifyHandler(stream), "POST", "{", nil, 400},
		"admin notify no method":     {NewStreamableNotifyHandler(stream), "POST", "{}", nil, 400},
		"admin notify ok":            {NewStreamableNotifyHandler(stream), "POST", `{"method":"x"}`, nil, 202},
		"GET without session":        {stream, "GET", "", nil, 404},
		"DELETE without session":     {stream, "DELETE", "", nil, 404},
		"response without id":        {NewResponseHandler(s), "POST", `{"result":{}}`, nil, 404},
	} {
		if rec := do(tc.h, tc.method, tc.body, tc.set); rec.Code != tc.want {
			t.Errorf("%s: %d, want %d (%s)", name, rec.Code, tc.want, rec.Body)
		}
	}
	if s.DeliverResponse(nil) == nil {
		t.Error("nil response accepted")
	}
}

func TestStreamableSessionLimitAnswers503(t *testing.T) {
	h := NewStreamableHTTPHandler(richServer())
	h.sessions = newSessionManager(1)
	const init = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	first := do(h, "POST", init, nil)
	if first.Code != 200 || first.Header().Get(headerSessionID) == "" {
		t.Fatalf("first initialize: %d", first.Code)
	}
	second := do(h, "POST", init, nil)
	if second.Code != 503 || second.Header().Get("Retry-After") == "" || second.Header().Get(headerSessionID) != "" {
		t.Errorf("over the limit: %d %v", second.Code, second.Header())
	}
	if rec := do(h, "POST", `{"jsonrpc":"2.0","id":2,"method":"ping"}`, func(r *http.Request) {
		r.Header.Set(headerSessionID, first.Header().Get(headerSessionID))
	}); rec.Code != 200 {
		t.Errorf("the live session was disturbed: %d", rec.Code)
	}
}

func TestTransportsWithoutFlushing(t *testing.T) {
	s := richServer()
	h := NewStreamableHTTPHandler(s)
	sess := h.sessions.create()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set(headerSessionID, sess.id)
	req.Header.Set("Accept", "text/event-stream")
	h.ServeHTTP(noFlush{rec}, req)
	if rec.Header().Get("Content-Type") != "application/json" || !strings.Contains(rec.Body.String(), `"id":1`) {
		t.Errorf("POST must degrade to JSON: %v %s", rec.Header(), rec.Body)
	}
	for name, handler := range map[string]http.Handler{"streamable": h, "legacy": NewEventStreamHandler(s)} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/mcp", nil)
		req.Header.Set(headerSessionID, sess.id)
		req.Header.Set("Accept", "text/event-stream")
		handler.ServeHTTP(noFlush{rec}, req)
		if rec.Code != 500 {
			t.Errorf("%s GET: %d, want 500", name, rec.Code)
		}
	}
}

func TestTerminatedSessionIsInert(t *testing.T) {
	s := newStreamSession("x")
	_, live, _, _ := s.subscribe(0)
	s.close()
	s.close()
	if _, open := <-live; open {
		t.Error("closing the session must end its stream")
	}
	s.broadcastNotification(&Notification{Method: "late"})
	replay, ch, cancel, atCap := s.subscribe(0)
	cancel()
	if _, open := <-ch; open || len(replay) != 0 || atCap {
		t.Errorf("a closed session handed out a live stream (replay %d, atCap %v)", len(replay), atCap)
	}
	if m := newSessionManagerTTL(0, 0); m.max != defaultMaxSessions || m.idleTTL != defaultSessionIdleTTL {
		t.Errorf("defaults: %d, %v", m.max, m.idleTTL)
	}
}

func TestServerInitiatedHelpersAndLegacyNotificationFrame(t *testing.T) {
	s := richServer()
	ch, cancel := s.bi.Subscribe(4)
	defer cancel()
	for method, call := range map[string]func(context.Context, map[string]any) (*Response, error){
		"sampling/createMessage": s.Sample, "roots/list": s.ListRoots,
	} {
		done := make(chan error, 1)
		go func() {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			resp, err := call(ctx, map[string]any{"a": 1})
			if err == nil && resp.Result != "ok" {
				err = fmt.Errorf("result = %v", resp.Result)
			}
			done <- err
		}()
		msg := <-ch
		if msg.Request == nil || msg.Request.Method != method {
			t.Fatalf("sent %+v, want %s", msg.Request, method)
		}
		if err := s.DeliverResponse(&Response{ID: msg.Request.ID, Result: "ok"}); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("%s: %v", method, err)
		}
	}
	if _, err := s.Sample(context.Background(), map[string]any{"bad": make(chan int)}); err == nil {
		t.Error("unencodable params accepted")
	}

	var buf bytes.Buffer
	if err := writeSSEMessage(&buf, &OutboundMessage{Kind: OutboundNotification, Notification: &Notification{Method: "n"}}); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); !strings.HasPrefix(got, "event: notification\n") || strings.Contains(got, `"id"`) || !strings.Contains(got, `"jsonrpc":"2.0"`) {
		t.Errorf("notification frame = %q", got)
	}
	if writeSSEMessage(&buf, &OutboundMessage{Kind: "mystery"}) == nil {
		t.Error("unknown message kind written")
	}
}

func TestChaosDelaysEndWhenClientLeaves(t *testing.T) {
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the request reached the server") })
	for name, f := range map[string]types.MCPFaults{"latency": {LatencyMs: 60_000}, "timeout": {TimeoutMs: 60_000}} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		start := time.Now()
		do(NewChaosHTTPHandler(next, f), "POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, func(r *http.Request) { *r = *r.WithContext(ctx) })
		if time.Since(start) > 10*time.Second {
			t.Errorf("%s: waited for a client that had left", name)
		}
	}
	served := false
	rec := do(NewChaosHTTPHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }), types.MCPFaults{LatencyMs: 1}), "POST", `{}`, nil)
	if !served || rec.Code != 200 {
		t.Errorf("latency alone must still serve the request (served %v)", served)
	}
}
