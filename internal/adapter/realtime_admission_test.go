package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dialRealtime opens a socket and consumes the two greeting events, returning
// the session object announced by session.created.
func dialRealtime(t *testing.T, ctx context.Context, base, query string, hdr http.Header) (*websocket.Conn, map[string]any) {
	t.Helper()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/realtime?"+query,
		&websocket.DialOptions{Subprotocols: []string{"realtime"}, HTTPHeader: hdr})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.CloseNow() })
	created := wsRead(t, ctx, c)
	require.Equal(t, "session.created", created["type"])
	return c, created["session"].(map[string]any)
}

func realtimeCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestRealtimeConnect_RejectedBeforeUpgrade(t *testing.T) {
	get := func(h *RealtimeHandler, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.HandleConnect(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	rec := get(&RealtimeHandler{}, "/v1/realtime?model="+strings.Repeat("m", maxRealtimeModelBytes+1))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// The connect limiter answers with a retryable 429 once a source has spent
	// its burst, and does not hold a session slot for the refused attempt.
	h := &RealtimeHandler{}
	for range anonymousConnectBurst {
		require.NotEqual(t, http.StatusTooManyRequests, get(h, "/v1/realtime").Code)
	}
	rec = get(h, "/v1/realtime")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))
	assert.Zero(t, h.active)

	// A named tenant is not subject to the anonymous rate limit, but is still
	// refused when every slot is taken.
	h.TenantForConnection = func(*http.Request) string { return "tenant-a" }
	h.AuthenticatedForConnection = func(*http.Request) bool { return true }
	for h.acquireConnection(true) {
	}
	rec = get(h, "/v1/realtime")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))
	h.releaseConnection(true)
	assert.NotEqual(t, http.StatusServiceUnavailable, get(h, "/v1/realtime").Code)
}

func TestRealtimeAnonymousSourceTableIsBounded(t *testing.T) {
	h := &RealtimeHandler{}
	now := time.Unix(1_700_000_000, 0)
	from := func(addr string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
		r.RemoteAddr = addr
		return r
	}
	for i := range maxAnonymousSources {
		require.True(t, h.allowAnonymousConnection(from(fmt.Sprintf("10.0.%d.%d:1", i/256, i%256)), now))
	}
	assert.False(t, h.allowAnonymousConnection(from("192.0.2.1:1"), now), "a full table refuses unseen sources")
	assert.Len(t, h.anonymousSources, maxAnonymousSources)
	assert.True(t, h.allowAnonymousConnection(from("10.0.0.0:2"), now), "known sources keep their own allowance")

	later := now.Add((anonymousConnectBurst + 1) * time.Second)
	assert.True(t, h.allowAnonymousConnection(from("192.0.2.1:1"), later), "refilled entries make room")
	assert.Len(t, h.anonymousSources, 1)

	// Peers whose address has no port are still told apart.
	assert.Equal(t, "pipe", realtimeSource(from("pipe")))
	assert.Equal(t, "unknown", realtimeSource(from("")))
}

func TestRealtimeAnonymousEventRateClosesSocket(t *testing.T) {
	base, closeFn := realtimeServer(t)
	defer closeFn()
	ctx := realtimeCtx(t)
	c, _ := dialRealtime(t, ctx, base, "model=gpt-4o", nil)

	go func() {
		for range anonymousEventBurst * 5 {
			if c.Write(ctx, websocket.MessageText, []byte(`{"type":"input_audio_buffer.clear"}`)) != nil {
				return
			}
		}
	}()
	limited := false
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			assert.Equal(t, websocket.StatusPolicyViolation, websocket.CloseStatus(err))
			break
		}
		limited = limited || strings.Contains(string(data), "rate_limit_exceeded")
	}
	assert.True(t, limited, "the client is told why before the close")
}

func TestRealtimeMalformedFramesKeepSessionUsable(t *testing.T) {
	base, closeFn := realtimeServer(t)
	defer closeFn()
	ctx := realtimeCtx(t)
	c, _ := dialRealtime(t, ctx, base, "model=gpt-4o", nil)
	require.Equal(t, "conversation.created", wsRead(t, ctx, c)["type"])

	require.NoError(t, c.Write(ctx, websocket.MessageBinary, []byte(`{"type":"nope"}`))) // ignored
	require.NoError(t, c.Write(ctx, websocket.MessageText, []byte(`{"type":`)))
	ev := wsRead(t, ctx, c)
	require.Equal(t, "error", ev["type"])
	assert.Equal(t, "invalid_json", ev["error"].(map[string]any)["code"])

	wsWrite(t, ctx, c, map[string]any{"type": "input_audio_buffer.clear"})
	assert.Equal(t, "input_audio_buffer.cleared", wsRead(t, ctx, c)["type"])
}

func TestRealtimeCloseAllReleasesEverySession(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	base, closeFn := realtimeServerWith(t, h)
	defer closeFn()
	ctx := realtimeCtx(t)
	assert.Zero(t, h.CloseAll())

	a, _ := dialRealtime(t, ctx, base, "model=gpt-4o", nil)
	b, _ := dialRealtime(t, ctx, base, "model=gpt-4o", nil)
	require.Equal(t, 2, h.OpenConnections())

	closed := make(chan int, 1)
	go func() { closed <- h.CloseAll() }()
	for _, c := range []*websocket.Conn{a, b} {
		for {
			if _, _, err := c.Read(ctx); err != nil {
				assert.Equal(t, websocket.StatusGoingAway, websocket.CloseStatus(err))
				break
			}
		}
	}
	assert.Equal(t, 2, <-closed)
	assert.Eventually(t, func() bool {
		h.connsMu.Lock()
		defer h.connsMu.Unlock()
		return len(h.conns) == 0 && h.active == 0 && h.activeAnonymous == 0
	}, 5*time.Second, 5*time.Millisecond, "handlers must return and free their slots")
}

func TestRealtimeTranscriptionIntent(t *testing.T) {
	base, closeFn := realtimeServer(t)
	defer closeFn()
	_, session := dialRealtime(t, realtimeCtx(t), base, "intent=transcription", nil)
	assert.Equal(t, "transcription", session["type"])
}

func TestRealtimeStrictEnvRejectsUnknownSessionFields(t *testing.T) {
	update := map[string]any{"type": "session.update", "session": map[string]any{"type": "realtime", "modalities": []string{"text"}}}
	for _, tc := range []struct{ env, want string }{{"", "session.updated"}, {"0", "session.updated"}, {"1", "error"}, {"TRUE", "error"}} {
		t.Run("env="+tc.env, func(t *testing.T) {
			t.Setenv("MOCKAGENTS_REALTIME_STRICT", tc.env)
			base, closeFn := realtimeServer(t)
			defer closeFn()
			ctx := realtimeCtx(t)
			c, _ := dialRealtime(t, ctx, base, "model=gpt-4o", nil)
			require.Equal(t, "conversation.created", wsRead(t, ctx, c)["type"])
			wsWrite(t, ctx, c, update)
			ev := wsRead(t, ctx, c)
			require.Equal(t, tc.want, ev["type"])
			if tc.want == "error" {
				assert.Equal(t, "unknown_parameter", ev["error"].(map[string]any)["code"])
			}
		})
	}
}

func TestRealtimeMintedKeySeedsConnection(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	base, closeFn := realtimeServerWith(t, h)
	defer closeFn()
	mint := func(body string) (int, map[string]any) {
		resp, err := http.Post(base+"/v1/realtime/client_secrets", "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		var out map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
		return resp.StatusCode, out
	}

	code, out := mint(`{"session":{"type":"realtime","audio":{"input":{"turn_detection":{"type":"typo_vad"}}}}}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "invalid_value", out["error"].(map[string]any)["code"])
	assert.Empty(t, h.minted, "a rejected config must not be retained")

	code, out = mint(`{"session":{"type":"realtime","instructions":"be brief","tools":[{"type":"function","name":"f"}],"tool_choice":"required"}}`)
	require.Equal(t, http.StatusOK, code)
	session := out["session"].(map[string]any)
	assert.Equal(t, "required", session["tool_choice"])
	assert.Len(t, session["tools"], 1)
	key := out["value"].(string)

	ctx := realtimeCtx(t)
	bearer := http.Header{"Authorization": {"Bearer " + key}}
	_, seeded := dialRealtime(t, ctx, base, "model=gpt-4o", bearer)
	assert.Equal(t, "be brief", seeded["instructions"])

	// Past its expiry the key no longer resolves and its config is dropped.
	h.mintedMu.Lock()
	m := h.minted[key]
	m.expiresAt = time.Now().Unix() - 1
	h.minted[key] = m
	h.mintedMu.Unlock()
	_, plain := dialRealtime(t, ctx, base, "model=gpt-4o", bearer)
	assert.NotEqual(t, "be brief", plain["instructions"])
	h.mintedMu.Lock()
	defer h.mintedMu.Unlock()
	assert.Empty(t, h.minted)
	assert.Zero(t, h.mintedBytes)
}

func TestRealtimeMintedRetentionIsBounded(t *testing.T) {
	h := &RealtimeHandler{}
	now := time.Now().Unix()
	cfg := json.RawMessage(`{"a":1}`)
	h.rememberMinted("stale", cfg, now-10)
	h.rememberMinted("live", cfg, now+100)
	assert.NotContains(t, h.minted, "stale", "expired entries are swept on the next mint")
	for i := range maxMintedSessions + 5 {
		h.rememberMinted(fmt.Sprint("k", i), cfg, now+100)
	}
	assert.Len(t, h.minted, maxMintedSessions)
	assert.Equal(t, maxMintedSessions*len(cfg), h.mintedBytes)
	assert.Contains(t, h.minted, "live", "an over-cap mint must not displace a live key")
}

func TestRealtimeLegacySessionEchoesOverrides(t *testing.T) {
	rec := call(mountRoutes((&RealtimeHandler{}).Routes()), "", "POST", "/v1/realtime/sessions",
		`{"model":"gpt-4o","temperature":0.6,"modalities":["text"],"max_response_output_tokens":42}`)
	require.Equal(t, http.StatusOK, rec.Code)
	var out map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.EqualValues(t, 0.6, out["temperature"])
	assert.EqualValues(t, 42, out["max_response_output_tokens"])
	assert.Equal(t, []any{"text"}, out["modalities"])
}
