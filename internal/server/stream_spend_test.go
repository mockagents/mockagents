package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/pricing"
	"github.com/mockagents/mockagents/internal/quota"
	"github.com/mockagents/mockagents/internal/storage"
	"github.com/stretchr/testify/require"
)

const spendChatBody = `{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`

func TestStreamSpendMatchesJSONWithoutLogStore(t *testing.T) {
	e := newMeteredServer(t, quota.NewEnforcer(quota.Config{MonthlySpendUSD: 1000}))
	const chat = "/v1/chat/completions"
	const azure = "/openai/deployments/gpt-4o/chat/completions?api-version=2024-10-21"
	const unified = "/openai/v1/chat/completions"
	const gemini = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
	const model = "/v1/models/gpt-4o:"
	const beta = "/v1beta/models/gpt-4o:"
	stream := func(body string) string { return strings.TrimSuffix(body, "}") + `,"stream":true}` }
	for _, tc := range []struct{ name, path, streamPath, body, streamed string }{
		{"chat", chat, chat, spendChatBody, stream(spendChatBody)},
		{"chat-with-usage", chat, chat, spendChatBody, strings.TrimSuffix(stream(spendChatBody), "}") + `,"stream_options":{"include_usage":true}}`},
		{"azure", azure, azure, spendChatBody, stream(spendChatBody)},
		{"azure-unified", unified, unified, spendChatBody, stream(spendChatBody)},
		{"responses", "/v1/responses", "/v1/responses", `{"model":"gpt-4o","input":"hello"}`, ""},
		{"anthropic", "/v1/messages", "/v1/messages", strings.TrimSuffix(spendChatBody, "}") + `,"max_tokens":16}`, ""},
		{"gemini", model + "generateContent", model + "streamGenerateContent?alt=sse", gemini, gemini},
		{"gemini-beta", beta + "generateContent", beta + "streamGenerateContent?alt=sse", gemini, gemini},
		{"gemini-array", model + "generateContent", model + "streamGenerateContent", gemini, gemini},
		{"ollama-default", "/api/chat", "/api/chat", strings.TrimSuffix(spendChatBody, "}") + `,"stream":false}`, spendChatBody},
		{"bedrock", "/model/gpt-4o/converse", "/model/gpt-4o/converse-stream", `{"messages":[{"role":"user","content":[{"text":"hello"}]}]}`, `{"messages":[{"role":"user","content":[{"text":"hello"}]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := e.enf.Usage(e.tid).SpendUSD
			code, body := e.post(t, tc.path, tc.body)
			require.Equal(t, 200, code, body)
			after := e.enf.Usage(e.tid).SpendUSD
			require.Greater(t, after, before)
			if tc.streamed == "" {
				tc.streamed = stream(tc.body)
			}
			code, body = e.post(t, tc.streamPath, tc.streamed)
			require.Equal(t, 200, code, body)
			require.InDelta(t, after-before, e.enf.Usage(e.tid).SpendUSD-after, 1e-12)
			if tc.name == "chat" {
				require.NotContains(t, body, `"prompt_tokens"`)
			}
			if tc.name == "chat-with-usage" {
				require.Contains(t, body, `"prompt_tokens"`)
			}
		})
	}
}

func TestStreamSpendOnDisconnectAndFailure(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusBadRequest, http.StatusInternalServerError} {
		calls := 0
		req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		req.Header.Set("X-Mockagents-Tenant", "untrusted")
		ctx, cancel := context.WithCancel(engine.WithTenantID(req.Context(), "trusted"))
		handler := InteractionCapture(nil, LogBodyNone, func(tenant string, u pricing.Usage) {
			calls++
			require.Equal(t, "trusted", tenant)
			require.Equal(t, pricing.Usage{Model: "gpt-4o", PromptTokens: 4, CompletionTokens: 12}, u)
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			engine.RequestMetaFromContext(r.Context()).SetStreamUsage("gpt-4o", 4, 12)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(status)
			_, _ = w.Write([]byte("data: partial\n\n"))
			cancel()
		}))
		req = req.WithContext(ctx)
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if status == 200 {
			require.Equal(t, 1, calls)
		} else {
			require.Zero(t, calls)
		}
	}
}

func TestStreamSpendCapAndPrivateLogs(t *testing.T) {
	db, err := storage.NewSQLiteStore(filepath.Join(t.TempDir(), "logs.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	e := newMeteredServer(t, quota.NewEnforcer(quota.Config{MonthlySpendUSD: 1e-8}), func(cfg *Config) {
		cfg.LogStore = db
		cfg.LogBodyMode = LogBodyNone
	})
	const path = "/v1/chat/completions"
	code, _ := e.post(t, path, "{")
	require.Equal(t, 400, code)
	require.Zero(t, e.enf.Usage(e.tid).SpendUSD)
	code, body := e.post(t, path, strings.TrimSuffix(spendChatBody, "}")+`,"stream":true}`)
	require.Equal(t, 200, code, body)
	spent := e.enf.Usage(e.tid).SpendUSD
	require.Positive(t, spent)
	code, _ = e.post(t, path, spendChatBody)
	require.Equal(t, 402, code)
	require.Equal(t, spent, e.enf.Usage(e.tid).SpendUSD)

	require.Eventually(t, func() bool {
		rows, err := db.Query(t.Context(), storage.InteractionFilter{Limit: 10})
		if err != nil {
			return false
		}
		for _, row := range rows {
			if row.Streaming {
				return true
			}
		}
		return false
	}, 5*time.Second, 20*time.Millisecond)
	var rows []LogWithCost
	require.NoError(t, json.Unmarshal([]byte(e.get(t, "/api/v1/logs")), &rows))
	var costs CostsResponse
	require.NoError(t, json.Unmarshal([]byte(e.get(t, "/api/v1/costs")), &costs))
	require.InDelta(t, spent, costs.CostUSD, 1e-12)
	seen := 0
	for _, r := range rows {
		if !r.Streaming {
			continue
		}
		seen++
		require.Empty(t, r.RequestBody)
		require.Empty(t, r.ResponseBody)
		require.Equal(t, "gpt-4o", r.Model)
		require.InDelta(t, spent, r.CostUSD, 1e-12)
		require.Positive(t, r.PromptTokens)
		require.Positive(t, r.CompletionTokens)
		require.Equal(t, r.PromptTokens, costs.PromptTokens)
		require.Equal(t, r.CompletionTokens, costs.CompletionTokens)
		saved, err := db.GetByID(t.Context(), r.ID)
		require.NoError(t, err)
		require.Equal(t, r.Model, saved.StreamUsage.Model)
		require.Equal(t, r.CompletionTokens, saved.StreamUsage.CompletionTokens)
		require.Empty(t, saved.ResponseBody)
	}
	require.Equal(t, 1, seen)
}
