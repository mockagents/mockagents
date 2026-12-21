package adapter

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/realtime"
)

// ProtocolOpenAIRealtime is the wire-protocol label for the OpenAI Realtime API
// surface (NF-01): a WebSocket at GET /v1/realtime plus the ephemeral-token mint
// at POST /v1/realtime/client_secrets (and the legacy /v1/realtime/sessions). It
// is the only WebSocket transport in the mock; the per-event protocol logic and
// deterministic audio synthesis live in internal/realtime, so this file is just
// the socket plumbing (accept → read loop → write the session's events).
const ProtocolOpenAIRealtime = "openai-realtime"

// realtimeReadLimit bounds each allocation before JSON decoding. Four MiB is
// enough for the session's complete 2 MiB decoded-audio buffer in one base64
// append while preventing the former near-16 MiB frame amplification.
const realtimeReadLimit = 4 << 20

const (
	// Every admitted socket reserves one full per-session retention allowance.
	// The ratio is therefore an enforceable process-wide retained-state budget,
	// independent of whether traffic is authenticated or quotas are configured.
	maxProcessRealtimeRetainedBytes = 48 << 20
	maxRealtimeSessions             = maxProcessRealtimeRetainedBytes / realtime.MaxSessionRetainedBytes
	authenticatedSessionReserve     = 2
	maxAnonymousRealtimeSessions    = maxRealtimeSessions - authenticatedSessionReserve

	anonymousConnectRate  = 1.0
	anonymousConnectBurst = 4
	anonymousEventRate    = 50.0
	anonymousEventBurst   = 100
	maxAnonymousSources   = 1024
	maxMintedConfigBytes  = 8 << 20
	maxRealtimeModelBytes = 4 << 10
)

type realtimeRateBucket struct {
	tokens float64
	last   time.Time
}

func (b *realtimeRateBucket) allow(now time.Time, rate float64, burst int) bool {
	if b.last.IsZero() {
		b.last = now
		b.tokens = float64(burst)
	} else if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * rate
		if b.tokens > float64(burst) {
			b.tokens = float64(burst)
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// realtimePaceInterval is the inter-event delay for paced response emission on
// VAD-enabled sessions (Phase 2): small enough to keep tests fast, non-zero so
// barge-in / response.cancel have a real window to land in.
const realtimePaceInterval = 5 * time.Millisecond

// RealtimeHandler serves the OpenAI Realtime API.
type RealtimeHandler struct {
	Engine *engine.Engine
	// CheckQuota, when set, is consulted with the connection's tenant before
	// each response generation; a non-nil error rejects generation and the
	// client sees the failed-response ladder (an established WebSocket cannot
	// return HTTP 429/402 the way the request/response protocols do). nil
	// disables quota enforcement (the single-tenant default).
	CheckQuota func(tenantID string) error
	// OnResponse, when set, is invoked once per generated realtime response
	// with the tenant, model, word-count token estimates, and the engine
	// response. Realtime generation is engine-in-process — it bypasses the
	// HTTP middleware that meters the request/response protocols — so the
	// server wires per-tenant spend accrual and interaction logging through
	// this seam (round-7 R7-21).
	OnResponse func(tenantID, model string, inputTokens, outputTokens int, resp *engine.Response)
	// AllowedOrigins, when non-empty, restricts the WebSocket handshake to
	// browsers whose Origin matches one of the listed origins (scheme://host
	// [:port], compared case-insensitively; a "*" entry means any). Empty
	// keeps the mock's permissive default. Non-browser clients send no
	// Origin and are never affected.
	AllowedOrigins []string
	// SessionTTL is the maximum session duration, advertised as
	// session.expires_at and enforced. Zero means the GA default of 60
	// minutes (defaultRealtimeSessionTTL).
	SessionTTL time.Duration
	// TenantForConnection, when set, decides which tenant a new socket is
	// scoped to instead of reading the request context directly. The server
	// uses it to refuse to honour a cookie-derived principal on a
	// cross-origin handshake: browsers attach cookies to cross-site WebSocket
	// upgrades, so a page on any origin could otherwise open the socket as an
	// SSO-logged-in operator's tenant and spend its quota (audit H-04).
	TenantForConnection func(r *http.Request) string
	// AuthenticatedForConnection classifies reservation eligibility from
	// server-verified request context. The adapter deliberately does not infer
	// authentication from raw credential headers or client-selected values.
	AuthenticatedForConnection func(r *http.Request) bool
	// conns tracks open sockets so the server can close them on shutdown:
	// hijacked connections are invisible to http.Server.Shutdown, so without
	// this a single connected client held every rollout for the full grace
	// period (audit M-34).
	connsMu         sync.Mutex
	conns           map[*websocket.Conn]struct{}
	active          int // includes handshakes that reserved a slot before Accept
	activeAnonymous int
	// Anonymous admission is keyed by the immediate network peer, never an
	// attacker-selected forwarding header. The map is bounded so source churn
	// cannot turn the limiter itself into an allocation sink.
	anonymousMu      sync.Mutex
	anonymousSources map[string]*realtimeRateBucket
	// minted retains the session config supplied at ephemeral-key mint time
	// (POST /v1/realtime/client_secrets), keyed by the ek_ value, so a connect
	// presenting that key comes up with the configuration the client paid for
	// — the GA browser flow sets everything at mint and sends no
	// session.update.
	mintedMu    sync.Mutex
	minted      map[string]mintedSession
	mintedBytes int
}

type mintedSession struct {
	config    json.RawMessage // the request's session payload (session.update shape)
	expiresAt int64           // unix seconds — resolution fails after expiry
}

// maxMintedSessions complements maxMintedConfigBytes: past either cap new
// mints are not retained (the key still connects, but seeds no configuration).
const maxMintedSessions = 1024

func (h *RealtimeHandler) rememberMinted(key string, cfg json.RawMessage, expiresAt int64) {
	if len(cfg) == 0 {
		return
	}
	h.mintedMu.Lock()
	defer h.mintedMu.Unlock()
	if h.minted == nil {
		h.minted = make(map[string]mintedSession)
	}
	now := time.Now().Unix()
	for k, v := range h.minted {
		if v.expiresAt < now {
			h.mintedBytes -= len(v.config)
			delete(h.minted, k)
		}
	}
	if len(cfg) > realtime.MaxSessionConfigBytes || len(h.minted) >= maxMintedSessions ||
		h.mintedBytes+len(cfg) > maxMintedConfigBytes {
		return
	}
	h.minted[key] = mintedSession{config: cfg, expiresAt: expiresAt}
	h.mintedBytes += len(cfg)
}

func (h *RealtimeHandler) mintedConfig(key string) (json.RawMessage, bool) {
	if key == "" {
		return nil, false
	}
	h.mintedMu.Lock()
	defer h.mintedMu.Unlock()
	m, ok := h.minted[key]
	if !ok || m.expiresAt < time.Now().Unix() {
		if ok {
			h.mintedBytes -= len(m.config)
			delete(h.minted, key)
		}
		return nil, false
	}
	return m.config, true
}

// Name identifies this adapter in logs and diagnostics.
func (h *RealtimeHandler) Name() string { return "openai-realtime" }

// Routes returns the Realtime routes mounted through the adapter Registry.
func (h *RealtimeHandler) Routes() []Route {
	return []Route{
		{Pattern: "POST /v1/realtime/client_secrets", Handler: h.HandleClientSecret},
		{Pattern: "POST /v1/realtime/sessions", Handler: h.HandleLegacySession},
		{Pattern: "GET /v1/realtime", Handler: h.HandleConnect},
	}
}

// buildEphemeralSession decodes a client_secrets/sessions request and builds
// the ephemeral key plus the effective GA session object (which embeds the key
// at session.client_secret — a required field of the GA response session). The
// mock ignores the key on connect (it accepts any client), so this is a
// well-formed stub the SDK can round-trip.
func (h *RealtimeHandler) buildEphemeralSession(r *http.Request) (value string, expiresAt int64, session map[string]any, errBody map[string]any) {
	var outer struct {
		Model        string `json:"model"` // legacy flat
		Voice        string `json:"voice"` // legacy flat
		ExpiresAfter *struct {
			Anchor  string `json:"anchor"` // only "created_at" is defined
			Seconds int    `json:"seconds"`
		} `json:"expires_after"`
		// Kept raw: the verbatim session payload is retained per minted key so
		// a connect presenting the key can be seeded with it (SeedConfig
		// accepts the session.update shape, which this is).
		Session json.RawMessage `json:"session"`
	}
	_ = decodeJSONBody(r, &outer) // an empty/invalid body is tolerated (all fields optional)
	defer r.Body.Close()
	var body struct {
		Model string `json:"model"`
		Voice string `json:"voice"`
		// Legacy aliases live on the outer struct.
		Session struct {
			Type             string          `json:"type"`
			Model            string          `json:"model"`
			Voice            string          `json:"voice"` // beta nested-flat
			Instructions     string          `json:"instructions"`
			OutputModalities []string        `json:"output_modalities"`
			Tools            json.RawMessage `json:"tools"`
			ToolChoice       json.RawMessage `json:"tool_choice"`
			Audio            *struct {
				Input *struct {
					TurnDetection json.RawMessage `json:"turn_detection"`
				} `json:"input"`
				Output *struct {
					Voice string `json:"voice"`
				} `json:"output"`
			} `json:"audio"`
		} `json:"session"`
	}
	body.Model, body.Voice = outer.Model, outer.Voice
	if len(outer.Session) > 0 {
		_ = json.Unmarshal(outer.Session, &body.Session)
	}

	// An invalid session config is rejected at mint time (prod 400s here) —
	// otherwise the broken payload would be retained and silently seed the
	// connect, e.g. a typo'd turn_detection disabling the VAD default while
	// session.created echoes the bogus object.
	if param, msg, ok := realtime.ValidateSessionPayload(outer.Session); !ok {
		return "", 0, nil, map[string]any{"error": map[string]any{
			"type": "invalid_request_error", "code": "invalid_value",
			"message": msg, "param": param,
		}}
	}

	model := firstNonEmpty(body.Model, body.Session.Model, realtime.DefaultModel)
	// GA nests the voice at session.audio.output.voice; the beta nested-flat and
	// legacy flat spellings stay accepted.
	gaVoice := ""
	var turnDetection any
	if a := body.Session.Audio; a != nil {
		if a.Output != nil {
			gaVoice = a.Output.Voice
		}
		if a.Input != nil && len(a.Input.TurnDetection) > 0 {
			turnDetection = a.Input.TurnDetection
		}
	}
	voice := firstNonEmpty(gaVoice, body.Session.Voice, body.Voice, "alloy")

	// GA expires_after: {anchor:"created_at", seconds: 10..7200}, default 600 s.
	expiresIn := 600 * time.Second
	if outer.ExpiresAfter != nil && outer.ExpiresAfter.Seconds > 0 {
		expiresIn = time.Duration(min(max(outer.ExpiresAfter.Seconds, 10), 7200)) * time.Second
	}
	value = "ek_" + generateID()
	expiresAt = time.Now().Add(expiresIn).Unix()
	h.rememberMinted(value, outer.Session, expiresAt)

	// session is a GA discriminated union: type "transcription" mints an
	// input-transcription-only session (no output side, no tools).
	if body.Session.Type == "transcription" {
		session = map[string]any{
			"id":            "sess_" + generateID(),
			"object":        "realtime.transcription_session",
			"type":          "transcription",
			"include":       nil,
			"client_secret": map[string]any{"value": value, "expires_at": expiresAt},
			"audio": map[string]any{
				"input": map[string]any{
					"format": map[string]any{"type": "audio/pcm", "rate": 24000}, "transcription": nil,
					"turn_detection": turnDetection, "noise_reduction": nil,
				},
			},
		}
		return value, expiresAt, session, nil
	}

	mods := body.Session.OutputModalities
	if len(mods) == 0 {
		mods = []string{"audio"} // GA default: ["audio"] or ["text"], never both
	}
	var tools any = []any{}
	if len(body.Session.Tools) > 0 {
		tools = body.Session.Tools
	}
	var toolChoice any = "auto"
	if len(body.Session.ToolChoice) > 0 {
		toolChoice = body.Session.ToolChoice
	}
	pcm := func() map[string]any { return map[string]any{"type": "audio/pcm", "rate": 24000} }

	session = map[string]any{
		// GA session shape: type:"realtime", voice nested under audio.output,
		// and the ephemeral key mirrored at client_secret (required by the GA
		// response session type).
		"id":                "sess_" + generateID(),
		"object":            "realtime.session",
		"type":              "realtime",
		"model":             model,
		"output_modalities": mods,
		"instructions":      body.Session.Instructions,
		"tools":             tools,
		"tool_choice":       toolChoice,
		"max_output_tokens": "inf",
		"client_secret":     map[string]any{"value": value, "expires_at": expiresAt},
		"audio": map[string]any{
			"input": map[string]any{
				"format": pcm(), "transcription": nil,
				"turn_detection": turnDetection, "noise_reduction": nil,
			},
			"output": map[string]any{"voice": voice, "format": pcm(), "speed": 1.0},
		},
	}
	return value, expiresAt, session, nil
}

// HandleClientSecret serves the GA POST /v1/realtime/client_secrets envelope:
// {value, expires_at, session}. An invalid session payload (bad
// turn_detection / max_output_tokens) is rejected with 400 the way prod
// would — otherwise a broken config would be retained and silently seed the
// connect (round-8 R8-8).
func (h *RealtimeHandler) HandleClientSecret(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIRealtime)
	value, expiresAt, session, errBody := h.buildEphemeralSession(r)
	if errBody != nil {
		writeJSON(w, http.StatusBadRequest, errBody)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"value": value, "expires_at": expiresAt, "session": session,
	})
}

// HandleLegacySession serves the pre-GA POST /v1/realtime/sessions shape: the
// BETA session object itself — top-level modalities / voice /
// input_audio_format etc., with the ephemeral key nested at
// session.client_secret (not the GA {value, expires_at, session} envelope).
// Beta ephemeral keys "expire one minute after issuance", so the default
// expiry here is 60 s (the GA client_secrets default is 600 s).
func (h *RealtimeHandler) HandleLegacySession(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIRealtime)
	var body struct {
		Model                   string          `json:"model"`
		Voice                   string          `json:"voice"`
		Instructions            string          `json:"instructions"`
		Modalities              []string        `json:"modalities"`
		InputAudioFormat        string          `json:"input_audio_format"`
		OutputAudioFormat       string          `json:"output_audio_format"`
		InputAudioTranscription json.RawMessage `json:"input_audio_transcription"`
		TurnDetection           json.RawMessage `json:"turn_detection"`
		Tools                   json.RawMessage `json:"tools"`
		ToolChoice              json.RawMessage `json:"tool_choice"`
		Temperature             *float64        `json:"temperature"`
		MaxResponseOutputTokens json.RawMessage `json:"max_response_output_tokens"`
		Session                 struct {
			Model string `json:"model"` // tolerated GA-style nesting
			Voice string `json:"voice"`
		} `json:"session"`
	}
	_ = decodeJSONBody(r, &body) // an empty/invalid body is tolerated (all fields optional)
	defer r.Body.Close()

	orRaw := func(raw json.RawMessage, def any) any {
		if len(raw) > 0 {
			return raw
		}
		return def
	}
	mods := body.Modalities
	if len(mods) == 0 {
		mods = []string{"audio", "text"} // beta default: both
	}
	temperature := 0.8
	if body.Temperature != nil {
		temperature = *body.Temperature
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":                         "sess_" + generateID(),
		"object":                     "realtime.session",
		"model":                      firstNonEmpty(body.Model, body.Session.Model, realtime.DefaultModel),
		"modalities":                 mods,
		"instructions":               body.Instructions,
		"voice":                      firstNonEmpty(body.Voice, body.Session.Voice, "alloy"),
		"input_audio_format":         firstNonEmpty(body.InputAudioFormat, "pcm16"),
		"output_audio_format":        firstNonEmpty(body.OutputAudioFormat, "pcm16"),
		"input_audio_transcription":  orRaw(body.InputAudioTranscription, nil),
		"turn_detection":             orRaw(body.TurnDetection, nil),
		"tools":                      orRaw(body.Tools, []any{}),
		"tool_choice":                orRaw(body.ToolChoice, "auto"),
		"temperature":                temperature,
		"max_response_output_tokens": orRaw(body.MaxResponseOutputTokens, "inf"),
		"client_secret": map[string]any{
			"value": "ek_" + generateID(), "expires_at": time.Now().Add(60 * time.Second).Unix(),
		},
	})
}

// HandleConnect upgrades GET /v1/realtime to a WebSocket and runs the session:
// emit session.created, then loop reading client events and writing back the
// server events the session produces.
func (h *RealtimeHandler) HandleConnect(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIRealtime)
	if len(r.URL.Query().Get("model")) > maxRealtimeModelBytes {
		http.Error(w, "Realtime model identifier is too large", http.StatusBadRequest)
		return
	}
	tenant := engine.TenantIDFromContext(r.Context())
	if h.TenantForConnection != nil {
		tenant = h.TenantForConnection(r)
	}
	authenticated := false
	if h.AuthenticatedForConnection != nil {
		authenticated = h.AuthenticatedForConnection(r)
	}
	if tenant == "" {
		authenticated = false
		if !h.allowAnonymousConnection(r, time.Now()) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "anonymous Realtime connection rate exceeded", http.StatusTooManyRequests)
			return
		}
	}
	if !h.acquireConnection(authenticated) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Realtime session capacity exceeded", http.StatusServiceUnavailable)
		return
	}
	defer h.releaseConnection(authenticated)

	// A GA browser client presents its ephemeral key either as a bearer token
	// or embedded in a subprotocol offer ("openai-insecure-api-key.<key>").
	// Extract it before Accept so (a) the offered subprotocol can be accepted
	// and (b) the minted session config can seed the session below.
	ephemeralKey := ""
	if bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); strings.HasPrefix(bearer, "ek_") {
		ephemeralKey = bearer
	}
	subprotocols := []string{"realtime"}
	for _, header := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(header, ",") {
			p = strings.TrimSpace(p)
			if token, ok := strings.CutPrefix(p, "openai-insecure-api-key."); ok {
				if ephemeralKey == "" {
					ephemeralKey = token
				}
				subprotocols = append(subprotocols, p)
			}
		}
	}

	// The real Realtime API negotiates the "realtime" subprotocol (plus the
	// browser key-bearing offers accepted above). Origin policy: with no
	// allowlist the mock accepts any origin, as before; with one, the library
	// enforces it during the handshake (a mismatch is a 403 before upgrade).
	accept := &websocket.AcceptOptions{Subprotocols: subprotocols}
	if patterns := originPatterns(h.AllowedOrigins); patterns == nil {
		accept.InsecureSkipVerify = true
	} else {
		accept.OriginPatterns = patterns
	}
	c, err := websocket.Accept(w, r, accept)
	if err != nil {
		return // Accept already wrote the HTTP error
	}
	defer c.CloseNow()
	h.track(c)
	defer h.untrack(c)
	c.SetReadLimit(realtimeReadLimit)

	ctx := r.Context()
	sess := realtime.NewSession("sess_"+generateID(), r.URL.Query().Get("model"), h.generator(tenant))
	sess.SetExpiry(time.Now().Add(h.sessionTTL()).Unix()) // reported as session.expires_at
	// ?intent=transcription connects an input-transcription-only session (a
	// session.update {type:"transcription"} reaches the same state).
	if r.URL.Query().Get("intent") == "transcription" {
		sess.SetSessionType("transcription")
	}
	// A connect presenting a minted ephemeral key comes up with the session
	// config supplied at mint time — the GA browser flow configures everything
	// at POST /v1/realtime/client_secrets and sends no session.update.
	if cfg, ok := h.mintedConfig(ephemeralKey); ok {
		sess.SeedConfig(cfg)
	}
	// Opt-in GA-strict session.update validation: unknown/beta fields are
	// rejected with unknown_parameter, the way prod does — catches the #1
	// beta→GA migration failure. Off by default (dual-generation leniency).
	if v := os.Getenv("MOCKAGENTS_REALTIME_STRICT"); v == "1" || strings.EqualFold(v, "true") {
		sess.SetStrict(true)
	}
	// Paced emission (Phase 2): responses on VAD-enabled sessions stream their
	// ladder incrementally, creating the interruption window barge-in and
	// response.cancel act in. Burst behavior is unchanged for non-VAD sessions.
	sess.SetPacing(realtimePaceInterval)

	for _, ev := range sess.Greeting() {
		if writeEvent(ctx, c, ev) != nil {
			return
		}
	}

	// The Session is single-goroutine: only this loop touches it. A reader
	// goroutine feeds frames through a channel so the loop can select between
	// the client's next event and the session's next deadline (paced response
	// emission, idle timeout).
	done := make(chan struct{})
	defer close(done)
	frames := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				readErr <- err // client closed, read limit exceeded, or context cancelled
				return
			}
			if typ != websocket.MessageText {
				continue // the Realtime protocol is JSON text frames
			}
			select {
			case frames <- data:
			case <-done:
				return
			}
		}
	}()

	// The session's advertised expires_at is enforced: the session ends with
	// the GA session_expired error and a normal close. It used to be
	// reported but never applied, so one socket could live forever (review
	// P-07).
	expiry := time.NewTimer(h.sessionTTL())
	defer expiry.Stop()
	anonymousEvents := realtimeRateBucket{}

	for {
		var timerC <-chan time.Time
		var timer *time.Timer
		if deadline, ok := sess.NextDeadline(); ok {
			timer = time.NewTimer(time.Until(deadline))
			timerC = timer.C
		}

		var events []realtime.Event
		select {
		case data := <-frames:
			if tenant == "" && !anonymousEvents.allow(time.Now(), anonymousEventRate, anonymousEventBurst) {
				if timer != nil {
					timer.Stop()
				}
				_ = writeEvent(ctx, c, realtime.Event{"type": "error", "event_id": "event_" + generateID(), "error": map[string]any{
					"type": "server_error", "code": "rate_limit_exceeded",
					"message": "anonymous Realtime event rate exceeded", "param": nil, "event_id": nil}})
				_ = c.Close(websocket.StatusPolicyViolation, "anonymous event rate exceeded")
				return
			}
			var ce realtime.ClientEvent
			if err := json.Unmarshal(data, &ce); err != nil {
				// GA error shape for an unparseable frame: code invalid_json;
				// param is null and event_id (the offending client event's id)
				// is unknowable for a body that didn't parse.
				events = []realtime.Event{{"type": "error", "event_id": "event_" + generateID(), "error": map[string]any{
					"type": "invalid_request_error", "code": "invalid_json",
					"message": "Invalid event: failed to parse JSON value", "param": nil, "event_id": nil}}}
			} else {
				events = sess.Handle(ctx, &ce)
			}
		case now := <-timerC:
			events = sess.Tick(ctx, now)
		case <-expiry.C:
			if timer != nil {
				timer.Stop()
			}
			_ = writeEvent(ctx, c, realtime.Event{"type": "error", "event_id": "event_" + generateID(), "error": map[string]any{
				"type": "invalid_request_error", "code": "session_expired",
				"message": "Your session hit the maximum duration of 60 minutes.", "param": nil, "event_id": nil}})
			_ = c.Close(websocket.StatusNormalClosure, "session expired")
			return
		case <-readErr:
			if timer != nil {
				timer.Stop()
			}
			return
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		}
		if timer != nil {
			timer.Stop()
		}
		for _, ev := range events {
			if writeEvent(ctx, c, ev) != nil {
				return
			}
		}
	}
}

// defaultRealtimeSessionTTL is the GA maximum session duration.
const defaultRealtimeSessionTTL = time.Hour

// sessionTTL is the configured SessionTTL, or the GA default. A per-handler
// field rather than a package variable, so a test can shorten it without
// racing other handlers' connections.
func (h *RealtimeHandler) sessionTTL() time.Duration {
	if h.SessionTTL > 0 {
		return h.SessionTTL
	}
	return defaultRealtimeSessionTTL
}

// generator adapts the engine to the realtime.Generator signature, pinning the
// connection's tenant onto each sub-request's context and running the server's
// per-response quota/metering hooks (this is the metering seam for realtime —
// the HTTP middleware never sees in-socket generation).
func (h *RealtimeHandler) generator(tenant string) realtime.Generator {
	return func(ctx context.Context, model, sessionID string, history []engine.RequestMessage) (*engine.Response, error) {
		if h.CheckQuota != nil {
			if err := h.CheckQuota(tenant); err != nil {
				return nil, err
			}
		}
		ctx = engine.WithTenantID(ctx, tenant)
		resp, err := h.Engine.ProcessRequestContext(ctx, &engine.InboundRequest{
			Model:     model,
			SessionID: sessionID,
			Messages:  history,
		})
		if err == nil && resp != nil && h.OnResponse != nil {
			// Word counts mirror the Session's own usage math.
			inputTokens := 0
			for _, m := range history {
				inputTokens += len(strings.Fields(m.Content))
			}
			h.OnResponse(tenant, model, inputTokens, len(strings.Fields(resp.Content)), resp)
		}
		return resp, err
	}
}

func writeEvent(ctx context.Context, c *websocket.Conn, ev realtime.Event) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return c.Write(ctx, websocket.MessageText, data)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// originPatterns converts an origin allowlist into the host patterns
// coder/websocket matches an Origin header's host against. It returns nil
// (meaning "no restriction") for an empty list or one containing "*". The
// library compares host[:port] only, so "https://app.example:8443" becomes
// "app.example:8443".
func originPatterns(allowed []string) []string {
	if len(allowed) == 0 {
		return nil
	}
	patterns := make([]string, 0, len(allowed))
	for _, o := range allowed {
		o = strings.TrimSpace(o)
		if o == "*" {
			return nil
		}
		if o == "" {
			continue
		}
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			patterns = append(patterns, u.Host)
			continue
		}
		patterns = append(patterns, o)
	}
	if len(patterns) == 0 {
		return nil
	}
	return patterns
}

func (h *RealtimeHandler) acquireConnection(authenticated bool) bool {
	h.connsMu.Lock()
	defer h.connsMu.Unlock()
	if h.active >= maxRealtimeSessions {
		return false
	}
	if !authenticated && h.activeAnonymous >= maxAnonymousRealtimeSessions {
		return false
	}
	h.active++
	if !authenticated {
		h.activeAnonymous++
	}
	return true
}

func (h *RealtimeHandler) releaseConnection(authenticated bool) {
	h.connsMu.Lock()
	defer h.connsMu.Unlock()
	if h.active == 0 {
		return
	}
	h.active--
	if !authenticated && h.activeAnonymous > 0 {
		h.activeAnonymous--
	}
}

func realtimeSource(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

func (h *RealtimeHandler) allowAnonymousConnection(r *http.Request, now time.Time) bool {
	source := realtimeSource(r)
	h.anonymousMu.Lock()
	defer h.anonymousMu.Unlock()
	if h.anonymousSources == nil {
		h.anonymousSources = make(map[string]*realtimeRateBucket)
	}
	bucket := h.anonymousSources[source]
	if bucket == nil {
		if len(h.anonymousSources) >= maxAnonymousSources {
			// Fully-refilled buckets carry no active rate state and are safe to
			// discard. If source churn still fills the bounded table, deny the
			// unseen source instead of allocating beyond the cap.
			for key, candidate := range h.anonymousSources {
				if now.Sub(candidate.last) >= time.Duration(anonymousConnectBurst)*time.Second {
					delete(h.anonymousSources, key)
				}
			}
			if len(h.anonymousSources) >= maxAnonymousSources {
				return false
			}
		}
		bucket = &realtimeRateBucket{}
		h.anonymousSources[source] = bucket
	}
	return bucket.allow(now, anonymousConnectRate, anonymousConnectBurst)
}

func (h *RealtimeHandler) track(c *websocket.Conn) {
	h.connsMu.Lock()
	defer h.connsMu.Unlock()
	if h.conns == nil {
		h.conns = make(map[*websocket.Conn]struct{})
	}
	h.conns[c] = struct{}{}
}

func (h *RealtimeHandler) untrack(c *websocket.Conn) {
	h.connsMu.Lock()
	defer h.connsMu.Unlock()
	delete(h.conns, c)
}

// OpenConnections reports how many sockets are currently connected.
func (h *RealtimeHandler) OpenConnections() int {
	h.connsMu.Lock()
	defer h.connsMu.Unlock()
	return len(h.conns)
}

// CloseAll sends a going-away close frame to every open socket and returns
// how many were closed. Handlers observe the closed socket as a read error
// and return, which is what lets http.Server.Shutdown complete.
func (h *RealtimeHandler) CloseAll() int {
	h.connsMu.Lock()
	conns := make([]*websocket.Conn, 0, len(h.conns))
	for c := range h.conns {
		conns = append(conns, c)
	}
	h.connsMu.Unlock()
	for _, c := range conns {
		_ = c.Close(websocket.StatusGoingAway, "server shutting down")
	}
	return len(conns)
}
