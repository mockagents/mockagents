package mockagents

// Request-shape and failure-path tests for the HTTP, streaming and MCP clients.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func userMessage(content string) []ChatMessage {
	return []ChatMessage{{Role: "user", Content: content}}
}

// statusServer answers every request with status and body.
func statusServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// closedServerURL is a loopback URL nothing listens on.
func closedServerURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.URL
}

// everyCall runs f against each public Client request method.
func everyCall(c *Client) map[string]func(context.Context) error {
	msgs := userMessage("hi")
	return map[string]func(context.Context) error{
		"Chat":          func(ctx context.Context) error { _, err := c.Chat(ctx, msgs, ChatOptions{}); return err },
		"Message":       func(ctx context.Context) error { _, err := c.Message(ctx, msgs, MessageOptions{}); return err },
		"ChatStream":    func(ctx context.Context) error { _, err := c.ChatStream(ctx, msgs, ChatOptions{}); return err },
		"MessageStream": func(ctx context.Context) error { _, err := c.MessageStream(ctx, msgs, MessageOptions{}); return err },
		"IterStream":    func(ctx context.Context) error { _, err := c.IterStream(ctx, msgs, IterStreamOptions{}); return err },
		"IterStream anthropic": func(ctx context.Context) error {
			_, err := c.IterStream(ctx, msgs, IterStreamOptions{Protocol: "anthropic"})
			return err
		},
		"Health":         func(ctx context.Context) error { _, err := c.Health(ctx); return err },
		"ListAgents":     func(ctx context.Context) error { _, err := c.ListAgents(ctx); return err },
		"GetAgent":       func(ctx context.Context) error { _, err := c.GetAgent(ctx, "a"); return err },
		"ReloadAgent":    func(ctx context.Context) error { _, err := c.ReloadAgent(ctx, "a"); return err },
		"RotateMyAPIKey": func(ctx context.Context) error { _, err := c.RotateMyAPIKey(ctx); return err },
	}
}

func TestEveryCallSurfacesFailures(t *testing.T) {
	rejecting := statusServer(t, http.StatusTooManyRequests, `{"error":"slow down"}`)
	for name, call := range everyCall(NewClient(ClientOptions{BaseURL: rejecting.URL})) {
		t.Run(name+"/http error", func(t *testing.T) {
			var herr *HTTPError
			if err := call(context.Background()); !errors.As(err, &herr) {
				t.Fatalf("err = %v, want *HTTPError", err)
			}
			if herr.Status != 429 || !strings.Contains(herr.Error(), `HTTP 429: {"error":"slow down"}`) {
				t.Fatalf("err = %v", herr)
			}
		})
	}
	for name, call := range everyCall(NewClient(ClientOptions{BaseURL: closedServerURL(t)})) {
		t.Run(name+"/connection refused", func(t *testing.T) {
			t.Parallel() // a refused loopback dial takes ~2s on Windows
			var herr *HTTPError
			if err := call(context.Background()); err == nil || errors.As(err, &herr) {
				t.Fatalf("err = %v, want a transport error", err)
			}
		})
	}
	garbage := statusServer(t, http.StatusOK, "<html>not json</html>")
	for name, call := range everyCall(NewClient(ClientOptions{BaseURL: garbage.URL})) {
		if strings.Contains(name, "Stream") {
			continue // a stream body is parsed lazily, by Next
		}
		t.Run(name+"/invalid json", func(t *testing.T) {
			var syntax *json.SyntaxError
			if err := call(context.Background()); !errors.As(err, &syntax) {
				t.Fatalf("err = %v, want a JSON syntax error", err)
			}
		})
	}
}

func TestClientReportsBodyCutShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}))
	t.Cleanup(srv.Close)
	if _, err := NewClient(ClientOptions{BaseURL: srv.URL}).Health(context.Background()); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v, want unexpected EOF", err)
	}
}

func TestClientTimeoutAppliesToCallsButNotStreams(t *testing.T) {
	const timeout = 300 * time.Millisecond
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(2 * timeout) // a slow stream outlives the call timeout
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"late\"}}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	c := NewClient(ClientOptions{BaseURL: srv.URL, Timeout: timeout})
	var timeoutErr interface{ Timeout() bool }
	if _, err := c.Chat(context.Background(), userMessage("x"), ChatOptions{}); !errors.As(err, &timeoutErr) || !timeoutErr.Timeout() {
		t.Fatalf("Chat err = %v, want a timeout", err)
	}
	s, err := c.IterStream(context.Background(), userMessage("x"), IterStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.Next() || s.Value().Text != "late" {
		t.Fatalf("stream was cut by the client timeout: %v", s.Err())
	}
}

func TestUnencodablePayloadFailsBeforeTheNetwork(t *testing.T) {
	c := NewClient(ClientOptions{BaseURL: closedServerURL(t)})
	bad := map[string]any{"x": make(chan int)}
	if _, err := c.Chat(context.Background(), nil, ChatOptions{Extra: bad}); err == nil || !strings.Contains(err.Error(), "marshal payload") {
		t.Errorf("Chat err = %v", err)
	}
	if _, err := c.ChatStream(context.Background(), nil, ChatOptions{Extra: bad}); err == nil || !strings.Contains(err.Error(), "marshal payload") {
		t.Errorf("ChatStream err = %v", err)
	}
}

func TestRequestOptionsReachTheWire(t *testing.T) {
	var got map[string]any
	var session string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		_ = json.NewDecoder(r.Body).Decode(&got)
		session = r.Header.Get("X-Session-Id")
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(ClientOptions{BaseURL: srv.URL + "/"})
	ctx := context.Background()
	temp, maxTokens := 0.0, 7
	tools := []any{map[string]any{"name": "lookup"}}
	extra := map[string]any{"seed": 42}
	openai := map[string]any{
		"model": "m", "tools": tools, "tool_choice": "auto",
		"temperature": 0.0, "max_tokens": 7.0, "seed": 42.0,
		"messages": []any{map[string]any{"role": "user", "content": "q"}},
	}
	anthropic := map[string]any{
		"model": "m", "tools": tools, "system": "be brief", "max_tokens": 7.0, "seed": 42.0,
		"messages": openai["messages"],
	}
	chat := ChatOptions{Model: "m", SessionID: "s1", Tools: tools, ToolChoice: "auto", Temperature: &temp, MaxTokens: &maxTokens, Extra: extra}
	message := MessageOptions{Model: "m", SessionID: "s1", System: "be brief", MaxTokens: maxTokens, Tools: tools, Extra: extra}
	iter := IterStreamOptions{Model: "m", SessionID: "s1", Tools: tools, ToolChoice: "auto", Temperature: &temp, MaxTokens: &maxTokens, System: "be brief", Extra: extra}
	iterAnthropic := iter
	iterAnthropic.Protocol = "anthropic"
	msgs := userMessage("q")

	cases := []struct {
		name   string
		want   map[string]any
		stream bool
		call   func() error
	}{
		{"Chat", openai, false, func() error { _, err := c.Chat(ctx, msgs, chat); return err }},
		{"Message", anthropic, false, func() error { _, err := c.Message(ctx, msgs, message); return err }},
		{"ChatStream", openai, true, func() error {
			s, err := c.ChatStream(ctx, msgs, chat)
			drainRaw(t, s, err)
			return nil
		}},
		{"MessageStream", anthropic, true, func() error {
			s, err := c.MessageStream(ctx, msgs, message)
			drainRaw(t, s, err)
			return nil
		}},
		{"IterStream openai", openai, true, func() error {
			s, err := c.IterStream(ctx, msgs, iter)
			drainChunks(t, s, err)
			return nil
		}},
		{"IterStream anthropic", anthropic, true, func() error {
			s, err := c.IterStream(ctx, msgs, iterAnthropic)
			drainChunks(t, s, err)
			return nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"stream": tc.stream}
			for k, v := range tc.want {
				want[k] = v
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("payload = %v\nwant      %v", got, want)
			}
			if session != "s1" {
				t.Errorf("X-Session-Id = %q", session)
			}
		})
	}
}

func TestStreamReadErrorIsNotTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // drop the connection mid-stream
	}))
	t.Cleanup(srv.Close)
	s, err := NewClient(ClientOptions{BaseURL: srv.URL}).IterStream(context.Background(), userMessage("x"), IterStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.Next() || s.Value().Text != "a" {
		t.Fatalf("first chunk = %+v", s.Value())
	}
	if s.Next() {
		t.Fatalf("unexpected chunk %+v", s.Value())
	}
	if s.Err() == nil || s.Truncated() || s.Completed() {
		t.Fatalf("err=%v truncated=%v completed=%v, want only an error", s.Err(), s.Truncated(), s.Completed())
	}
	if s.Next() {
		t.Fatal("Next returned true after the end")
	}
}

func TestStreamCloseIsIdempotentAndCancelsTheRequest(t *testing.T) {
	gone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server only watches for a disconnect once the body is consumed.
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(gone)
	}))
	t.Cleanup(srv.Close)
	s, err := NewClient(ClientOptions{BaseURL: srv.URL}).IterStream(context.Background(), userMessage("x"), IterStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.Close(); err != nil {
			t.Fatalf("Close #%d: %v", i+1, err)
		}
	}
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not abort the in-flight request")
	}
}

func TestNilStreamsAreInert(t *testing.T) {
	var raw *RawEventStream
	if raw.Next() || raw.Value() != nil || raw.Err() != nil || raw.Close() != nil || raw.MalformedFrames() != 0 || raw.Truncated() || raw.Completed() {
		t.Error("nil RawEventStream is not inert")
	}
	var chunks *ChunkStream
	if chunks.Next() || !reflect.DeepEqual(chunks.Value(), StreamChunk{}) || chunks.Err() != nil || chunks.Close() != nil || chunks.MalformedFrames() != 0 || chunks.Truncated() || chunks.Completed() {
		t.Error("nil ChunkStream is not inert")
	}
	var mcp *McpEventStream
	if mcp.Next() || mcp.Value() != nil || mcp.Err() != nil || mcp.Close() != nil {
		t.Error("nil McpEventStream is not inert")
	}
}

func TestNormalizersIgnoreUnusableEvents(t *testing.T) {
	parse := func(s string) map[string]any {
		var ev map[string]any
		if err := json.Unmarshal([]byte(s), &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	for _, s := range []string{
		`{}`, `{"choices":[]}`, `{"choices":["x"]}`, `{"choices":[{}]}`, `{"choices":[{"delta":{"tool_calls":["x"]}}]}`,
	} {
		if got := normalizeOpenAIStream(parse(s), nil); got != nil {
			t.Errorf("openai %s = %+v, want nothing", s, got)
		}
	}
	for _, s := range []string{
		`{}`, `{"type":"ping"}`, `{"type":"content_block_start"}`,
		`{"type":"content_block_start","content_block":{"type":"text"}}`,
		`{"type":"content_block_delta"}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":""}}`,
		`{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":""}}`,
		`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hm"}}`,
		`{"type":"message_delta"}`,
	} {
		st := normalizeState{}
		if got := normalizeAnthropicStream(parse(s), &st); got != nil || st != (normalizeState{}) {
			t.Errorf("anthropic %s = %+v (state %+v), want nothing", s, got, st)
		}
	}
}

func TestRunScenarioAnthropicKeepsHistoryAndNamesTheFailingStep(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		if r.URL.Path != "/v1/messages" || len(bodies) == 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"reply"}],"stop_reason":"end_turn"}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(ClientOptions{BaseURL: srv.URL})
	sc := NewScenario("s", []ScenarioStep{{Role: "user", Content: "one"}, {Role: "user", Content: "two"}})
	sc.Protocol = ProtocolAnthropic
	res, err := RunScenario(context.Background(), c, sc)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Responses) != 2 || res.LastContent() != "reply" {
		t.Fatalf("result = %+v", res)
	}
	want := []any{
		map[string]any{"role": "user", "content": "one"},
		map[string]any{"role": "assistant", "content": "reply"},
		map[string]any{"role": "user", "content": "two"},
	}
	if !reflect.DeepEqual(bodies[1]["messages"], want) {
		t.Fatalf("second turn sent %v", bodies[1]["messages"])
	}

	_, err = RunScenario(context.Background(), c, sc)
	var herr *HTTPError
	if !errors.As(err, &herr) || !strings.Contains(err.Error(), `step 1 ("one")`) {
		t.Fatalf("err = %v, want the failing step named and *HTTPError wrapped", err)
	}
	if _, err := RunScenario(context.Background(), c, nil); err == nil {
		t.Fatal("nil scenario accepted")
	}
}

func TestMessageToolCallFallsBackToDecodedArguments(t *testing.T) {
	got := ToolCall{ID: "1", Name: "f", Arguments: map[string]any{"a": 1}}.MessageToolCall()
	if got.Function.Arguments != `{"a":1}` || got.Type != "function" {
		t.Fatalf("MessageToolCall = %+v", got)
	}
	if msg := AssistantMessage(nil); msg.Role != "assistant" || msg.Content != "" || msg.ToolCalls != nil {
		t.Fatalf("AssistantMessage(nil) = %+v", msg)
	}
}

func TestParseAnthropicResponseJoinsOnlyNonEmptyText(t *testing.T) {
	resp, err := parseAnthropicResponse(json.RawMessage(
		`{"content":[{"type":"text","text":""},{"type":"text","text":"a"},{"type":"text","text":""},{"type":"text","text":"b"}]}`), 200, 0)
	if err != nil || resp.Content != "a b" {
		t.Fatalf("content = %q, err = %v", resp.Content, err)
	}
}

func TestOutcomeMatchersReportMismatches(t *testing.T) {
	resp := &ChatResponse{FinishReason: "stop", StatusCode: 200, ToolCalls: []ToolCall{{Name: "a"}}}
	ft := &formattingT{}
	e := Expect(ft, resp).ToHaveFinishReason("stop").ToHaveStatusCode(200).ToHaveToolCallSequence([]string{"a"})
	if len(ft.errors) != 0 {
		t.Fatalf("matching expectations failed: %v", ft.errors)
	}
	e.ToHaveFinishReason("length").ToHaveStatusCode(500).ToHaveToolCallSequence([]string{"a", "b"})
	want := []string{
		`expected finish_reason="length", got "stop"`,
		`expected status_code=500, got 200`,
		`expected tool call sequence [a b], got [a]`,
	}
	if !reflect.DeepEqual(ft.errors, want) {
		t.Fatalf("errors = %q, want %q", ft.errors, want)
	}
}

// --- MCP ---

func TestMcpConnectFailures(t *testing.T) {
	srv := statusServer(t, http.StatusNotFound, "mcp disabled")
	stream, err := NewMcpClient(McpClientOptions{BaseURL: srv.URL}).Connect(context.Background())
	var herr *HTTPError
	if stream != nil || !errors.As(err, &herr) || herr.Status != 404 || herr.Body != "mcp disabled" {
		t.Fatalf("Connect = %v, %v", stream, err)
	}
	if _, err := NewMcpClient(McpClientOptions{BaseURL: closedServerURL(t)}).Connect(context.Background()); err == nil {
		t.Fatal("Connect to a closed port succeeded")
	}
	if _, err := NewMcpClient(McpClientOptions{BaseURL: "http://bad host"}).Connect(context.Background()); err == nil {
		t.Fatal("Connect with an invalid URL succeeded")
	}
}

func TestMcpConnectDropsClientTimeoutAndCancelSurfacesAsError(t *testing.T) {
	const timeout = 200 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(2 * timeout)
		_, _ = io.WriteString(w, "data: {\"method\":\"late\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	hc := &http.Client{Timeout: timeout}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := NewMcpClient(McpClientOptions{BaseURL: srv.URL + "/", HTTPClient: hc}).Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Next() {
		t.Fatalf("the client timeout cut the subscription: %v", stream.Err())
	}
	// A frame without an event: line gets the SSE default kind.
	if ev := stream.Value(); ev.Kind != "message" || ev.Payload.Method != "late" || !ev.IsNotification() {
		t.Fatalf("event = %+v", ev)
	}
	if hc.Timeout != timeout {
		t.Fatalf("the caller's http.Client was mutated: %s", hc.Timeout)
	}
	cancel()
	if stream.Next() {
		t.Fatal("Next returned true after cancellation")
	}
	if !errors.Is(stream.Err(), context.Canceled) {
		t.Fatalf("Err = %v, want context.Canceled", stream.Err())
	}
}

func TestMcpSendResponseFailures(t *testing.T) {
	ctx := context.Background()
	srv := statusServer(t, http.StatusNotFound, "unknown id")
	c := NewMcpClient(McpClientOptions{BaseURL: srv.URL})
	var herr *HTTPError
	if err := c.SendResponse(ctx, json.RawMessage("9"), map[string]any{}, nil); !errors.As(err, &herr) || herr.Status != 404 {
		t.Errorf("unknown id: %v", err)
	}
	if err := c.SendResponse(ctx, nil, map[string]any{}, nil); err == nil || !strings.Contains(err.Error(), "non-empty id") {
		t.Errorf("empty id: %v", err)
	}
	if err := c.SendResponse(ctx, json.RawMessage("1"), map[string]any{"x": make(chan int)}, nil); err == nil || !strings.Contains(err.Error(), "marshal response") {
		t.Errorf("unencodable result: %v", err)
	}
	down := NewMcpClient(McpClientOptions{BaseURL: closedServerURL(t)})
	if err := down.SendResponse(ctx, json.RawMessage("1"), map[string]any{}, nil); err == nil {
		t.Errorf("connection refused: %v", err)
	}

	// A handled request whose reply cannot be delivered is a failure too.
	ev := &McpEvent{Kind: "request", Payload: JSONRPCEnvelope{ID: json.RawMessage("1"), Method: "m"}}
	_, err := c.DispatchRequest(ctx, ev, map[string]McpRequestHandler{
		"m": func(context.Context, map[string]any) (map[string]any, error) { return map[string]any{}, nil },
	})
	if !errors.As(err, &herr) || herr.Status != 404 {
		t.Errorf("DispatchRequest = %v, want the 404", err)
	}
}

func TestMcpDispatchNilResultPostsEmptyObject(t *testing.T) {
	srv, recorded := newMcpTestServer(t, nil)
	ev := &McpEvent{Kind: "request", Payload: JSONRPCEnvelope{ID: json.RawMessage(`"abc"`), Method: "m"}}
	got, err := NewMcpClient(McpClientOptions{BaseURL: srv.URL}).DispatchRequest(context.Background(), ev,
		map[string]McpRequestHandler{"m": func(context.Context, map[string]any) (map[string]any, error) { return nil, nil }})
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("result = %v, err = %v", got, err)
	}
	if len(*recorded) != 1 || (*recorded)[0] != `{"id":"abc","jsonrpc":"2.0","result":{}}` {
		t.Fatalf("posted %q", *recorded)
	}
}
