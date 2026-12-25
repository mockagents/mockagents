package adapter

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/types"
)

// chatRoute drives one provider's generation endpoint so the behaviour every
// adapter must share can be asserted against all of them from one table.
type chatRoute struct {
	name    string
	body    string // valid request for model "m"
	empty   string // well-formed request with no messages
	handler func(*engine.Engine) http.Handler
	path    string
	// errorKind extracts the provider's own error discriminator.
	errorKind func(t *testing.T, rec *httptest.ResponseRecorder) string
	kinds     map[int]string // chaos status -> expected discriminator
	notFound  string
}

func routed(pattern string, h http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(pattern, h)
	return mux
}

func jsonPath(keys ...string) func(*testing.T, *httptest.ResponseRecorder) string {
	return func(t *testing.T, rec *httptest.ResponseRecorder) string {
		var v any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
		for _, k := range keys {
			m, ok := v.(map[string]any)
			require.True(t, ok, "no %q in %s", k, rec.Body.String())
			v = m[k]
		}
		s, _ := v.(string)
		return s
	}
}

func chatRoutes() []chatRoute {
	bedrockKind := func(_ *testing.T, rec *httptest.ResponseRecorder) string { return rec.Header().Get("x-amzn-errortype") }
	bedrockKinds := map[int]string{400: "ValidationException", 404: "ResourceNotFoundException",
		429: "ThrottlingException", 500: "InternalServerException", 503: "ServiceUnavailableException"}
	const converse = `{"messages":[{"role":"user","content":[{"text":"hi"}]}]}`
	routes := []chatRoute{
		{
			name: "bedrock", path: "/model/m/converse", body: converse, empty: `{"messages":[]}`,
			handler: func(e *engine.Engine) http.Handler {
				return routed("POST /model/{modelId}/converse", (&BedrockHandler{Engine: e}).HandleConverse)
			},
			errorKind: bedrockKind, kinds: bedrockKinds, notFound: "ResourceNotFoundException",
		},
		{
			// Errors raised before the stream opens must keep status, kind and headers.
			name: "bedrock stream", path: "/model/m/converse-stream", body: converse, empty: `{"messages":[]}`,
			handler: func(e *engine.Engine) http.Handler {
				return routed("POST /model/{modelId}/converse-stream", (&BedrockHandler{Engine: e}).HandleConverseStream)
			},
			errorKind: bedrockKind, kinds: bedrockKinds, notFound: "ResourceNotFoundException",
		},
		{
			name: "ollama", path: "/api/chat",
			body: `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, empty: `{"model":"m","messages":[]}`,
			handler: func(e *engine.Engine) http.Handler {
				return routed("POST /api/chat", (&OllamaHandler{Engine: e}).HandleChat)
			},
			errorKind: jsonPath("error"),
			kinds:     map[int]string{429: "injected", 503: "injected"},
		},
		{
			name: "gemini", path: "/v1beta/models/m:generateContent",
			body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, empty: `{"contents":[]}`,
			handler: func(e *engine.Engine) http.Handler {
				h := &GeminiHandler{Engine: e}
				mux := http.NewServeMux()
				for _, r := range h.Routes() {
					mux.HandleFunc(r.Pattern, r.Handler)
				}
				return mux
			},
			errorKind: jsonPath("error", "status"),
			kinds: map[int]string{400: "INVALID_ARGUMENT", 401: "UNAUTHENTICATED", 403: "PERMISSION_DENIED",
				404: "NOT_FOUND", 429: "RESOURCE_EXHAUSTED", 500: "INTERNAL", 503: "UNAVAILABLE", 504: "DEADLINE_EXCEEDED"},
			notFound: "NOT_FOUND",
		},
		{
			name: "responses", path: "/v1/responses", body: `{"model":"m","input":"hi"}`, empty: `{"model":"m","input":[]}`,
			handler: func(e *engine.Engine) http.Handler {
				return routed("POST /v1/responses", NewResponsesHandler(e, newConversationStore()).HandleResponses)
			},
			errorKind: jsonPath("error", "type"),
			kinds:     map[int]string{401: "invalid_request_error", 429: "requests", 500: "server_error"},
		},
	}
	// The Gemini surface is also mounted under /v1, the Gen AI SDKs' default.
	v1 := routes[3]
	v1.name, v1.path = "gemini v1", "/v1/models/m:generateContent"
	return append(routes, v1)
}

func post(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "k")
	req.Header.Set("anthropic-version", "2023-06-01")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestProviderErrors_InjectedStatus(t *testing.T) {
	for _, rt := range chatRoutes() {
		for status, kind := range rt.kinds {
			t.Run(rt.name+"/"+http.StatusText(status), func(t *testing.T) {
				h := rt.handler(testEngine(chaosAgent("a", "m", status)))
				rec := post(h, rt.path, rt.body)
				require.Equal(t, status, rec.Code, rec.Body.String())
				assert.Equal(t, kind, rt.errorKind(t, rec))
				if status == http.StatusTooManyRequests {
					assert.NotEmpty(t, rec.Header().Get("Retry-After"), "SDK backoff reads this header")
				}
				assert.Equal(t, http.StatusOK, post(h, rt.path, rt.body).Code, "fail_first: 1 must recover")
			})
		}
	}
}

func TestProviderErrors_BadRequests(t *testing.T) {
	oversized := `{"x":"` + strings.Repeat("a", maxDecodeBodyBytes) + `"}`
	for _, rt := range chatRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			agent := chaosAgent("a", "m", 500)
			agent.Spec.Behavior.Chaos = nil
			h := rt.handler(testEngine(agent))
			assert.Equal(t, http.StatusBadRequest, post(h, rt.path, `{"messages":`).Code, "malformed")
			assert.Equal(t, http.StatusBadRequest, post(h, rt.path, rt.empty).Code, "no messages")
			assert.Equal(t, http.StatusRequestEntityTooLarge, post(h, rt.path, oversized).Code, "oversized")
			assert.Equal(t, http.StatusOK, post(h, rt.path, rt.body).Code)
		})
	}
}

func TestProviderErrors_NoAgentConfigured(t *testing.T) {
	for _, rt := range chatRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			rec := post(rt.handler(testEngine()), rt.path, rt.body)
			assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
			if rt.notFound != "" {
				assert.Equal(t, rt.notFound, rt.errorKind(t, rec))
			}
		})
	}
}

// A connection fault that cannot hijack its writer (HTTP/2, a recorder) must
// fall back to a 502 in every adapter instead of an empty 200.
func TestProviderErrors_UndeliverableConnectionFaultIs502(t *testing.T) {
	agent := func() *types.AgentDefinition {
		a := chaosAgent("a", "m", 500)
		a.Spec.Behavior.Chaos = &types.ChaosConfig{Connection: &types.ChaosConnectionConfig{Mode: "reset", Rate: 1}}
		return a
	}
	routes := append(chatRoutes(),
		chatRoute{name: "openai", path: "/c", body: `{"model":"m","messages":[{"role":"user","content":"hi"}]}`,
			handler: func(e *engine.Engine) http.Handler {
				return routed("POST /c", (&OpenAIHandler{Engine: e}).HandleChatCompletions)
			}},
		chatRoute{name: "anthropic", path: "/m", body: `{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"}]}`,
			handler: func(e *engine.Engine) http.Handler {
				return routed("POST /m", (&AnthropicHandler{Engine: e}).HandleMessages)
			}})
	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			rec := post(rt.handler(testEngine(agent())), rt.path, rt.body)
			assert.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
		})
	}
}

// The request metadata is what the interaction log stores; a failed call must
// be attributed to its protocol and carry the error.
func TestProviderErrors_RecordedInRequestMeta(t *testing.T) {
	for _, rt := range chatRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, rt.path, strings.NewReader(rt.body))
			req, meta := engine.WithRequestMeta(req)
			rt.handler(testEngine(chaosAgent("a", "m", 503))).ServeHTTP(httptest.NewRecorder(), req)
			assert.NotEmpty(t, meta.Protocol)
			assert.Contains(t, meta.Error, "injected")
		})
	}
}

func TestBedrockStopReasonMapping(t *testing.T) {
	for reason, want := range map[string]string{
		"": "end_turn", "stop": "end_turn", "length": "max_tokens", "max_tokens": "max_tokens",
		"stop_sequence": "stop_sequence", "content_filter": "content_filtered",
	} {
		agent := chaosAgent("a", "m", 500)
		agent.Spec.Behavior.Chaos = nil
		agent.Spec.Behavior.Scenarios[0].Response.FinishReason = reason
		h := chatRoutes()[0].handler(testEngine(agent))
		rec := post(h, "/model/m/converse", chatRoutes()[0].body)
		assert.Equal(t, want, jsonPath("stopReason")(t, rec), "finish_reason %q", reason)
	}
	assert.Equal(t, "tool_use", bedrockStopReason("length", true), "tool calls always win")
}

// Echoed tool turns carry the ids that strict-mode validation and the
// tool-loop guard rely on, so losing one in translation breaks both.
func TestToolTurnTranslation(t *testing.T) {
	t.Run("bedrock", func(t *testing.T) {
		msgs, images := convertBedrockMessages(
			[]BedrockContentBlock{{Text: "be"}, {Text: "nice"}},
			[]BedrockMessage{
				{Role: "user", Content: []BedrockContentBlock{{Text: "weather?"}, {Image: &BedrockImageBlock{Format: "png"}}}},
				{Role: "assistant", Content: []BedrockContentBlock{{ToolUse: &BedrockToolUse{ToolUseID: "t1", Name: "get", Input: map[string]any{"city": "Oslo"}}}}},
				{Role: "user", Content: []BedrockContentBlock{{ToolResult: &BedrockToolResult{ToolUseID: "t1", Content: []BedrockContentBlock{{Text: "5C"}}}}}},
			})
		assert.Equal(t, 1, images)
		require.Len(t, msgs, 4)
		assert.Equal(t, "be\nnice", msgs[0].Content)
		assert.Equal(t, 1, msgs[1].ImageCount)
		require.Len(t, msgs[2].ToolCalls, 1)
		assert.Equal(t, "t1", msgs[2].ToolCalls[0].ID)
		assert.JSONEq(t, `{"city":"Oslo"}`, msgs[2].ToolCalls[0].RawArguments)
		assert.True(t, msgs[3].IsToolResult)
		assert.Equal(t, []string{"t1"}, msgs[3].ToolResultIDs)
		assert.Equal(t, "5C", msgs[3].Content)
	})
	t.Run("ollama", func(t *testing.T) {
		msgs, _ := convertOllamaMessages([]OllamaMessage{
			{Role: "assistant", ToolCalls: []OllamaToolCall{{Function: OllamaFunctionCall{Name: "get", Arguments: map[string]any{"n": 1}}}}},
			{Role: "tool", Content: "5C"},
		})
		require.Len(t, msgs[0].ToolCalls, 1)
		assert.Equal(t, "get", msgs[0].ToolCalls[0].Name)
		assert.JSONEq(t, `{"n":1}`, msgs[0].ToolCalls[0].RawArguments)
		assert.True(t, msgs[1].IsToolResult)
	})
	t.Run("responses", func(t *testing.T) {
		msgs, err := parseResponsesInput(json.RawMessage(`[
			{"type":"reasoning","summary":[]},
			{"role":"user","content":[{"type":"input_text","text":"weather?"}]},
			{"content":"no role"},
			{"type":"function_call","name":"get","arguments":"{\"n\":1}","call_id":"c1"},
			{"type":"function_call_output","call_id":"c1","output":[{"type":"output_text","text":"5C"}]}]`))
		require.NoError(t, err)
		require.Len(t, msgs, 4, "unmodelled item kinds are skipped, not turned into empty user turns")
		assert.Equal(t, "weather?", msgs[0].Content)
		assert.Equal(t, "user", msgs[1].Role)
		require.Len(t, msgs[2].ToolCalls, 1)
		assert.Equal(t, "c1", msgs[2].ToolCalls[0].ID)
		assert.Equal(t, []string{"c1"}, msgs[3].ToolResultIDs)
		assert.Equal(t, "5C", msgs[3].Content)

		_, err = parseResponsesInput(json.RawMessage(`42`))
		assert.Error(t, err)
	})
}

func TestResponses_StreamedRefusal(t *testing.T) {
	agent := responsesAgent()
	agent.Spec.Behavior.Scenarios = []types.Scenario{{Name: "no", Response: types.ScenarioResponse{Refusal: "I can't help with that."}}}
	rec := doResponses(t, NewResponsesHandler(testEngine(agent), newConversationStore()), `{"model":"gpt-4o","input":"hi","stream":true}`)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var refusal, done string
	for _, ev := range parseSSE(t, rec.Body.String()) {
		switch ev.event {
		case "response.refusal.delta":
			refusal += ev.data["delta"].(string)
		case "response.refusal.done":
			done = ev.data["refusal"].(string)
		case "response.output_text.delta":
			t.Error("a refusal must not also stream as ordinary text")
		}
	}
	assert.Equal(t, "I can't help with that.", refusal)
	assert.Equal(t, refusal, done)
}

func TestGeminiCountTokens(t *testing.T) {
	rt := chatRoutes()[3]
	h := rt.handler(testEngine())
	for _, version := range []string{"/v1", "/v1beta"} {
		path := version + "/models/m:countTokens"
		count := func(body string) float64 {
			rec := post(h, path, body)
			require.Equal(t, 200, rec.Code, rec.Body.String())
			var out map[string]float64
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
			return out["totalTokens"]
		}
		const contents = `"contents":[{"parts":[{"text":"one two three four"}]}]`
		bare := count(`{` + contents + `}`)
		assert.Positive(t, bare)
		assert.Equal(t, bare, count(`{"generateContentRequest":{`+contents+`}}`), "both request forms count the same")
		assert.Greater(t, count(`{"generateContentRequest":{`+contents+`,"systemInstruction":{"parts":[{"text":"be very terse"}]}}}`), bare)
		assert.Equal(t, 400, post(h, path, `{`).Code)
		assert.Equal(t, 413, post(h, path, `"`+strings.Repeat("a", maxDecodeBodyBytes)+`"`).Code)
	}
}
