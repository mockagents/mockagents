package adapter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/stretchr/testify/require"
)

// realtimeServer mounts the Realtime adapter routes on an httptest server and
// returns the ws:// base URL.
func realtimeServer(t *testing.T) (string, func()) {
	t.Helper()
	return realtimeServerWith(t, &RealtimeHandler{Engine: testEngine(testOpenAIAgent())})
}

func realtimeServerWith(t *testing.T, h *RealtimeHandler) (string, func()) {
	t.Helper()
	mux := http.NewServeMux()
	for _, rt := range h.Routes() {
		mux.HandleFunc(rt.Pattern, rt.Handler)
	}
	srv := httptest.NewServer(mux)
	return srv.URL, srv.Close
}

func wsWrite(t *testing.T, ctx context.Context, c *websocket.Conn, ev map[string]any) {
	t.Helper()
	data, err := json.Marshal(ev)
	require.NoError(t, err)
	require.NoError(t, c.Write(ctx, websocket.MessageText, data))
}

func wsRead(t *testing.T, ctx context.Context, c *websocket.Conn) map[string]any {
	t.Helper()
	typ, data, err := c.Read(ctx)
	require.NoError(t, err)
	require.Equal(t, websocket.MessageText, typ)
	var ev map[string]any
	require.NoError(t, json.Unmarshal(data, &ev))
	return ev
}

// pcmB64 builds ms milliseconds of constant-amplitude PCM16LE @ 24 kHz base64
// (0 = silence; large amplitudes read as speech to the server VAD).
func pcmB64(ms int, amplitude int16) string {
	samples := ms * 24
	buf := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		buf[i*2] = byte(uint16(amplitude))
		buf[i*2+1] = byte(uint16(amplitude) >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

func TestRealtimeAdmissionLimits(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	var events realtimeRateBucket
	for i := 0; i < anonymousEventBurst; i++ {
		require.True(t, events.allow(start, anonymousEventRate, anonymousEventBurst))
	}
	require.False(t, events.allow(start, anonymousEventRate, anonymousEventBurst), "burst must be finite")
	require.True(t, events.allow(start.Add(time.Second), anonymousEventRate, anonymousEventBurst), "tokens must refill")
	req := httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	connections := &RealtimeHandler{}
	for i := 0; i < anonymousConnectBurst; i++ {
		require.True(t, connections.allowAnonymousConnection(req, start))
	}
	require.False(t, connections.allowAnonymousConnection(req, start), "one source must not reconnect without limit")
	require.True(t, connections.allowAnonymousConnection(req, start.Add(time.Second)), "source tokens must refill")

	h := &RealtimeHandler{}
	for i := 0; i < maxAnonymousRealtimeSessions; i++ {
		require.True(t, h.acquireConnection(false), "anonymous session %d", i)
	}
	require.False(t, h.acquireConnection(false), "anonymous sessions must not consume the authenticated reserve")
	for i := 0; i < authenticatedSessionReserve; i++ {
		require.True(t, h.acquireConnection(true), "authenticated reservation %d", i)
	}
	require.False(t, h.acquireConnection(true), "total retained-state reservation must be finite")
	for i := 0; i < authenticatedSessionReserve; i++ {
		h.releaseConnection(true)
	}
	for i := 0; i < maxAnonymousRealtimeSessions; i++ {
		h.releaseConnection(false)
	}
	require.Zero(t, h.active)
	require.Zero(t, h.activeAnonymous)
	require.True(t, h.acquireConnection(false), "released reservation must admit a legitimate reconnect")
	h.releaseConnection(false)

	failed := &RealtimeHandler{}
	failedReq := httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
	failedReq.RemoteAddr = "192.0.2.20:23456"
	failed.HandleConnect(httptest.NewRecorder(), failedReq)
	require.Zero(t, failed.active, "failed handshake must release the total reservation")
	require.Zero(t, failed.activeAnonymous, "failed handshake must release the anonymous reservation")
	require.LessOrEqual(t, maxRealtimeSessions*realtimeReadLimit+maxProcessRealtimeRetainedBytes,
		80<<20, "bounded frames and retained state must leave headroom under the chart memory limit")
}

// A server-VAD voice turn over the wire: enable turn detection, stream speech
// then silence, and receive speech_started → speech_stopped → auto-commit →
// auto-response without ever sending commit or response.create.
func TestRealtime_WebSocketServerVADTurn(t *testing.T) {
	base, closeFn := realtimeServer(t)
	defer closeFn()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/v1/realtime?model=gpt-4o"
	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{Subprotocols: []string{"realtime"}})
	require.NoError(t, err)
	defer c.CloseNow()

	require.Equal(t, "session.created", wsRead(t, ctx, c)["type"])
	require.Equal(t, "conversation.created", wsRead(t, ctx, c)["type"])
	wsWrite(t, ctx, c, map[string]any{"type": "session.update", "session": map[string]any{
		"audio": map[string]any{"input": map[string]any{"turn_detection": map[string]any{"type": "server_vad"}}}}})
	require.Equal(t, "session.updated", wsRead(t, ctx, c)["type"])

	// Speech, then enough silence to end the turn. No commit, no response.create.
	wsWrite(t, ctx, c, map[string]any{"type": "input_audio_buffer.append", "audio": pcmB64(400, 20000)})
	require.Equal(t, "input_audio_buffer.speech_started", wsRead(t, ctx, c)["type"])
	wsWrite(t, ctx, c, map[string]any{"type": "input_audio_buffer.append", "audio": pcmB64(600, 0)})

	var seen []string
	for {
		ev := wsRead(t, ctx, c)
		seen = append(seen, ev["type"].(string))
		if ev["type"] == "response.done" {
			break
		}
	}
	for _, want := range []string{"input_audio_buffer.speech_stopped", "input_audio_buffer.committed",
		"conversation.item.added", "response.created"} {
		require.Contains(t, seen, want)
	}
	require.NoError(t, c.Close(websocket.StatusNormalClosure, ""))
}

// Phase 2 over the wire: after a VAD turn's response completes, the server's
// idle timeout fires on its own — the client sends nothing and still receives
// timeout_triggered plus the follow-up response.
func TestRealtime_WebSocketIdleTimeout(t *testing.T) {
	base, closeFn := realtimeServer(t)
	defer closeFn()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/v1/realtime?model=gpt-4o"
	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{Subprotocols: []string{"realtime"}})
	require.NoError(t, err)
	defer c.CloseNow()

	require.Equal(t, "session.created", wsRead(t, ctx, c)["type"])
	require.Equal(t, "conversation.created", wsRead(t, ctx, c)["type"])
	wsWrite(t, ctx, c, map[string]any{"type": "session.update", "session": map[string]any{
		"audio": map[string]any{"input": map[string]any{"turn_detection": map[string]any{
			"type": "server_vad", "idle_timeout_ms": 150}}}}})
	require.Equal(t, "session.updated", wsRead(t, ctx, c)["type"])

	// One VAD turn, then go silent (no frames at all).
	wsWrite(t, ctx, c, map[string]any{"type": "input_audio_buffer.append", "audio": pcmB64(400, 20000)})
	wsWrite(t, ctx, c, map[string]any{"type": "input_audio_buffer.append", "audio": pcmB64(600, 0)})
	for wsRead(t, ctx, c)["type"] != "response.done" {
	}

	// The idle timeout fires server-side: timeout_triggered, the empty-segment
	// commit, and a follow-up response — all without another client frame.
	var seen []string
	for {
		ev := wsRead(t, ctx, c)
		seen = append(seen, ev["type"].(string))
		if ev["type"] == "response.done" {
			break
		}
	}
	require.Equal(t, "input_audio_buffer.timeout_triggered", seen[0])
	for _, want := range []string{"input_audio_buffer.committed", "conversation.item.added", "response.created"} {
		require.Contains(t, seen, want)
	}
	require.NoError(t, c.Close(websocket.StatusNormalClosure, ""))
}

func TestRealtime_WebSocketEndToEnd(t *testing.T) {
	base, closeFn := realtimeServer(t)
	defer closeFn()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/v1/realtime?model=gpt-4o"
	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{Subprotocols: []string{"realtime"}})
	require.NoError(t, err, "Realtime WebSocket dial")
	defer c.CloseNow()

	// 1. session.created on connect.
	require.Equal(t, "session.created", wsRead(t, ctx, c)["type"])
	require.Equal(t, "conversation.created", wsRead(t, ctx, c)["type"])

	// 2. session.update is acked.
	wsWrite(t, ctx, c, map[string]any{"type": "session.update", "session": map[string]any{"voice": "verse"}})
	updated := wsRead(t, ctx, c)
	require.Equal(t, "session.updated", updated["type"])

	// 3. a text item, then a response.
	wsWrite(t, ctx, c, map[string]any{
		"type": "conversation.item.create",
		"item": map[string]any{"type": "message", "role": "user",
			"content": []any{map[string]any{"type": "input_text", "text": "hello"}}},
	})
	// GA announces the new item with the added → done pair.
	require.Equal(t, "conversation.item.added", wsRead(t, ctx, c)["type"])
	require.Equal(t, "conversation.item.done", wsRead(t, ctx, c)["type"])

	wsWrite(t, ctx, c, map[string]any{"type": "response.create"})
	var seen []string
	var transcript string
	sawAudio := false
	for {
		ev := wsRead(t, ctx, c)
		seen = append(seen, ev["type"].(string))
		switch ev["type"] {
		case "response.output_audio.delta":
			if ev["delta"].(string) != "" {
				sawAudio = true
			}
		case "response.output_audio_transcript.done":
			transcript = ev["transcript"].(string)
		case "response.done":
			goto done
		}
	}
done:
	require.Equal(t, "response.created", seen[0])
	require.Contains(t, seen, "response.output_audio_transcript.delta")
	require.True(t, sawAudio, "expected non-empty audio deltas")
	// testOpenAIAgent answers "hello" with the greeting scenario "Hi there!".
	require.Equal(t, "Hi there!", transcript)

	require.NoError(t, c.Close(websocket.StatusNormalClosure, ""))
}

// F18: the GA client_secrets request shape — voice at session.audio.output,
// instructions echoed, expires_after honored.
func TestRealtime_ClientSecretGA(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	req := httptest.NewRequest("POST", "/v1/realtime/client_secrets",
		strings.NewReader(`{"expires_after":{"anchor":"created_at","seconds":600},
			"session":{"type":"realtime","model":"gpt-realtime","instructions":"be kind",
				"audio":{"output":{"voice":"marin"}}}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	before := time.Now().Unix()
	h.HandleClientSecret(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	// expires_after.seconds honored (default is 60s; we asked for 600).
	expiresAt := int64(body["expires_at"].(float64))
	require.Greater(t, expiresAt, before+500)
	require.LessOrEqual(t, expiresAt, before+610)

	sess := body["session"].(map[string]any)
	require.Equal(t, "be kind", sess["instructions"])
	require.Equal(t, "gpt-realtime", sess["model"])
	audioOut := sess["audio"].(map[string]any)["output"].(map[string]any)
	require.Equal(t, "marin", audioOut["voice"])
	require.NotNil(t, audioOut["format"])
	require.Equal(t, "auto", sess["tool_choice"])
	require.Equal(t, "inf", sess["max_output_tokens"])
	// The GA response session embeds the ephemeral key (a REQUIRED field of the
	// SDK's session type) and carries the audio.input block.
	cs := sess["client_secret"].(map[string]any)
	require.Equal(t, body["value"], cs["value"])
	require.Equal(t, body["expires_at"], cs["expires_at"])
	require.Contains(t, sess["audio"].(map[string]any), "input")
}

// The legacy POST /v1/realtime/sessions shape is the BETA session object
// itself — top-level modalities / voice / input_audio_format, key nested at
// client_secret — NOT the GA {value, expires_at, session} envelope, and the
// beta ephemeral key expires 60 s after issuance (GA client_secrets: 600 s).
func TestRealtime_LegacySessionsShape(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	req := httptest.NewRequest("POST", "/v1/realtime/sessions",
		strings.NewReader(`{"model":"gpt-4o-realtime-preview","voice":"verse","turn_detection":{"type":"server_vad"}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	before := time.Now().Unix()
	h.HandleLegacySession(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var sess map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sess))
	require.Nil(t, sess["value"], "legacy shape must not be the GA envelope")
	require.Equal(t, "realtime.session", sess["object"])
	require.Equal(t, "gpt-4o-realtime-preview", sess["model"])
	// Beta-flat fields at the top level (no GA audio.* nesting).
	require.Equal(t, "verse", sess["voice"])
	require.Equal(t, []any{"audio", "text"}, sess["modalities"])
	require.Equal(t, "pcm16", sess["input_audio_format"])
	require.Equal(t, "pcm16", sess["output_audio_format"])
	require.Equal(t, "auto", sess["tool_choice"])
	require.Equal(t, "inf", sess["max_response_output_tokens"])
	require.Equal(t, 0.8, sess["temperature"])
	require.Equal(t, map[string]any{"type": "server_vad"}, sess["turn_detection"])
	require.Nil(t, sess["audio"], "legacy shape must not carry the GA audio block")
	require.Nil(t, sess["output_modalities"], "legacy shape must not carry GA output_modalities")
	cs := sess["client_secret"].(map[string]any)
	require.Regexp(t, `^ek_`, cs["value"])
	// Beta default expiry: ~60 s after issuance.
	expiresAt := int64(cs["expires_at"].(float64))
	require.Greater(t, expiresAt, before+50)
	require.LessOrEqual(t, expiresAt, before+70)
}

// Round-7 R7-21: the per-response hooks meter in-socket generation — quota
// rejection surfaces as the failed-response ladder, and OnResponse fires once
// per generated response with word-count token estimates.
func TestRealtime_QuotaAndMeteringHooks(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	type metered struct {
		tenant, model string
		in, out       int
	}
	var seen []metered
	h.OnResponse = func(tenantID, model string, inputTokens, outputTokens int, resp *engine.Response) {
		require.NotNil(t, resp)
		seen = append(seen, metered{tenantID, model, inputTokens, outputTokens})
	}
	quotaErr := error(nil)
	h.CheckQuota = func(tenantID string) error { return quotaErr }

	mux := http.NewServeMux()
	for _, rt := range h.Routes() {
		mux.HandleFunc(rt.Pattern, rt.Handler)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/realtime?model=gpt-4o", nil)
	require.NoError(t, err)
	defer c.CloseNow()
	require.Equal(t, "session.created", wsRead(t, ctx, c)["type"])
	require.Equal(t, "conversation.created", wsRead(t, ctx, c)["type"])

	// A generated response meters once.
	wsWrite(t, ctx, c, map[string]any{"type": "conversation.item.create", "item": map[string]any{
		"type": "message", "role": "user",
		"content": []map[string]any{{"type": "input_text", "text": "hello there"}}}})
	wsWrite(t, ctx, c, map[string]any{"type": "response.create"})
	for {
		if wsRead(t, ctx, c)["type"] == "response.done" {
			break
		}
	}
	require.Len(t, seen, 1)
	require.Equal(t, "gpt-4o", seen[0].model)
	require.Equal(t, 2, seen[0].in, "input tokens = word count of the history")
	require.Positive(t, seen[0].out)

	// A quota rejection yields the failed-response ladder and no metering.
	quotaErr = errTenantOverQuota
	wsWrite(t, ctx, c, map[string]any{"type": "response.create"})
	var done map[string]any
	for {
		ev := wsRead(t, ctx, c)
		if ev["type"] == "response.done" {
			done = ev
			break
		}
	}
	resp := done["response"].(map[string]any)
	require.Equal(t, "failed", resp["status"])
	sdErr := resp["status_details"].(map[string]any)["error"].(map[string]any)
	require.Contains(t, sdErr["message"], "quota")
	require.Len(t, seen, 1, "a rejected response must not meter")
}

var errTenantOverQuota = errQuota{}

type errQuota struct{}

func (errQuota) Error() string { return "tenant request-rate quota exceeded" }

// Round-7 R7-5: the session config supplied at ephemeral-key mint time reaches
// the socket — a connect presenting the ek_ (bearer or the browser
// "openai-insecure-api-key.<key>" subprotocol) comes up configured, with no
// session.update.
func TestRealtime_EphemeralKeySeedsSession(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	mux := http.NewServeMux()
	for _, rt := range h.Routes() {
		mux.HandleFunc(rt.Pattern, rt.Handler)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Mint with a full config.
	req, _ := http.NewRequest("POST", srv.URL+"/v1/realtime/client_secrets", strings.NewReader(
		`{"session":{"model":"gpt-4o","instructions":"be brief","audio":{"output":{"voice":"verse"},"input":{"turn_detection":null}}}}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	var mint map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&mint))
	resp.Body.Close()
	key := mint["value"].(string)
	require.Regexp(t, `^ek_`, key)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Connect presenting the key via the browser subprotocol offer.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/realtime"
	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{"realtime", "openai-insecure-api-key." + key}})
	require.NoError(t, err)
	defer c.CloseNow()

	created := wsRead(t, ctx, c)
	require.Equal(t, "session.created", created["type"])
	sess := created["session"].(map[string]any)
	require.Equal(t, "gpt-4o", sess["model"], "minted model must reach the session")
	require.Equal(t, "be brief", sess["instructions"], "minted instructions must reach the session")
	audio := sess["audio"].(map[string]any)
	require.Equal(t, "verse", audio["output"].(map[string]any)["voice"], "minted voice must reach the session")
	require.Nil(t, audio["input"].(map[string]any)["turn_detection"], "minted turn_detection:null must opt VAD out")

	// A connect with an unknown key still works — it just seeds nothing.
	c2, _, err := websocket.Dial(ctx, wsURL+"?model=gpt-4o", &websocket.DialOptions{
		Subprotocols: []string{"realtime", "openai-insecure-api-key.ek_bogus"}})
	require.NoError(t, err)
	defer c2.CloseNow()
	created2 := wsRead(t, ctx, c2)
	require.Equal(t, "session.created", created2["type"])
	require.Equal(t, "alloy",
		created2["session"].(map[string]any)["audio"].(map[string]any)["output"].(map[string]any)["voice"])
}

// Round-6 R6-5: the client_secrets session is a GA discriminated union —
// type "transcription" mints an input-transcription-only session.
func TestRealtime_ClientSecretTranscriptionSession(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	req := httptest.NewRequest("POST", "/v1/realtime/client_secrets",
		strings.NewReader(`{"session":{"type":"transcription"}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.HandleClientSecret(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	sess := body["session"].(map[string]any)
	require.Equal(t, "transcription", sess["type"])
	require.Equal(t, "realtime.transcription_session", sess["object"])
	require.Nil(t, sess["output_modalities"], "transcription session has no output side")
	require.Nil(t, sess["tools"])
	audio := sess["audio"].(map[string]any)
	require.Contains(t, audio, "input")
	require.NotContains(t, audio, "output")
	require.Regexp(t, `^ek_`, sess["client_secret"].(map[string]any)["value"])
}

func TestRealtime_ClientSecret(t *testing.T) {
	h := &RealtimeHandler{Engine: testEngine(testOpenAIAgent())}
	req := httptest.NewRequest("POST", "/v1/realtime/client_secrets",
		strings.NewReader(`{"session":{"model":"gpt-4o-realtime","voice":"verse"}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.HandleClientSecret(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Regexp(t, `^ek_`, body["value"])
	require.NotNil(t, body["expires_at"])
	sess := body["session"].(map[string]any)
	require.Equal(t, "gpt-4o-realtime", sess["model"])
	require.Equal(t, "realtime", sess["type"])
	// GA shape: voice is nested under audio.output, not top-level.
	require.Nil(t, sess["voice"])
	audioOut := sess["audio"].(map[string]any)["output"].(map[string]any)
	require.Equal(t, "verse", audioOut["voice"])
}

// The advertised expires_at is enforced: the session ends with the GA
// session_expired error and a close (review P-07).
func TestRealtime_SessionExpires(t *testing.T) {
	base, closeFn := realtimeServerWith(t, &RealtimeHandler{
		Engine:     testEngine(testOpenAIAgent()),
		SessionTTL: 300 * time.Millisecond,
	})
	defer closeFn()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/realtime?model=gpt-4o",
		&websocket.DialOptions{Subprotocols: []string{"realtime"}})
	require.NoError(t, err)
	defer c.CloseNow()

	require.Equal(t, "session.created", wsRead(t, ctx, c)["type"])
	require.Equal(t, "conversation.created", wsRead(t, ctx, c)["type"])
	ev := wsRead(t, ctx, c)
	require.Equal(t, "error", ev["type"])
	require.Equal(t, "session_expired", ev["error"].(map[string]any)["code"])
	_, _, err = c.Read(ctx)
	require.Error(t, err, "the socket must be closed after expiry")
}
