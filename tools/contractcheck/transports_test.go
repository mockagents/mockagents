package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/a2a"
	"github.com/mockagents/mockagents/internal/adapter"
	"github.com/mockagents/mockagents/internal/mcp"
	"github.com/mockagents/mockagents/internal/types"
)

// Exercise the HTTP handlers behind the standalone listeners and Realtime
// bootstrap. A syntactically valid schema can still reject the actual wire data.
func TestTransportContracts(t *testing.T) {
	t.Chdir("../..")
	compiler := jsonschema.NewCompiler()
	check := func(t *testing.T, name string, body string) {
		t.Helper()
		schema, err := compiler.Compile("docs/api-transports.json#/$defs/" + name)
		require.NoError(t, err)
		var decoded any
		require.NoError(t, json.Unmarshal([]byte(body), &decoded))
		require.NoError(t, schema.Validate(decoded), "%s: %s", name, body)
	}
	call := func(t *testing.T, h http.Handler, method, path, body, session string, status int, schema string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		if schema != "" {
			check(t, schema, w.Body.String())
		}
		return w
	}

	t.Run("MCP session lifecycle", func(t *testing.T) {
		h := mcp.NewStreamableHTTPHandler(mcp.NewServer(&types.MCPServerDefinition{}))
		init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"demo","version":"1"}}}`
		check(t, "McpInput", init)
		w := call(t, h, "POST", "/mcp", init, "", 200, "RpcResponse")
		session := w.Header().Get("Mcp-Session-Id")
		require.NotEmpty(t, session)
		call(t, h, "GET", "/mcp", "", session, 406, "")
		call(t, h, "POST", "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, session, 202, "")
		call(t, h, "DELETE", "/mcp", "", session, 200, "")
		call(t, h, "DELETE", "/mcp", "", session, 404, "")
	})

	t.Run("A2A discovery and task", func(t *testing.T) {
		s := a2a.NewServer(&types.A2AServerDefinition{Spec: types.A2AServerSpec{Card: types.A2AAgentCard{Name: "demo"}}})
		call(t, s.CardHandler(), "GET", "/.well-known/agent-card.json", "", "", 200, "AgentCard")
		send := `{"jsonrpc":"2.0","id":1,"method":"message/send","params":{"message":{"kind":"message","messageId":"m1","role":"user","parts":[{"kind":"text","text":"hello"}]}}}`
		check(t, "A2ARequest", send)
		w := call(t, s.RPCHandler(), "POST", "/", send, "", 200, "A2AResponse")
		require.Contains(t, w.Body.String(), `"result"`)
		call(t, s.RPCHandler(), "POST", "/", `{"jsonrpc":"2.0","id":2,"method":"tasks/get","params":{"id":"missing"}}`, "", 200, "A2AResponse")
	})

	t.Run("Realtime mint and validation", func(t *testing.T) {
		mux := http.NewServeMux()
		h := &adapter.RealtimeHandler{}
		for _, rt := range h.Routes() {
			mux.HandleFunc(rt.Pattern, rt.Handler)
		}
		call(t, mux, "POST", "/v1/realtime/sessions", "{}", "", 200, "LegacySession")
		for _, kind := range []string{"realtime", "transcription"} {
			body := `{"session":{"type":"` + kind + `"}}`
			check(t, "RealtimeMint", body)
			call(t, mux, "POST", "/v1/realtime/client_secrets", body, "", 200, "RealtimeSecret")
		}
		call(t, mux, "POST", "/v1/realtime/client_secrets", `{"session":{"audio":{"input":{"turn_detection":{"type":"unknown"}}}}}`, "", 400, "SessionError")
		call(t, mux, "GET", "/v1/realtime?model="+strings.Repeat("m", 4097), "", "", 400, "")
	})
}
