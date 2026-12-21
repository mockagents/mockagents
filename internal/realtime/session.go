// Package realtime implements the deterministic core of a mock OpenAI Realtime
// API session (NF-01). The Realtime API is a bidirectional, event-driven
// protocol normally carried over a WebSocket: the client streams audio/text in
// and the server streams an audio + transcript response back. This package is
// transport-agnostic — a Session turns one inbound ClientEvent into the ordered
// outbound Events a real server would emit — so the WebSocket plumbing
// (internal/adapter/realtime.go) stays thin and the protocol logic is unit
// testable without a socket. Audio is synthesized deterministically (a mock has
// no TTS); the transcript is whatever the agent's scenario engine produces.
package realtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/types"
)

// DefaultModel is the model id reported when a client connects without one.
const DefaultModel = "gpt-realtime"

// audioInputPlaceholder is the transcript used for a committed audio buffer: a
// mock has no speech-to-text, so committed audio becomes a fixed user turn (the
// agent's scenarios then drive the response). Real text input via
// conversation.item.create is the precise path.
const audioInputPlaceholder = "[audio input]"

// Generator produces an engine response for the accumulated conversation. The
// adapter supplies one wrapping engine.ProcessRequestContext; tests supply a
// fake. Keeping the dependency a function (not the whole *engine.Engine) makes
// the Session trivially testable.
type Generator func(ctx context.Context, model, sessionID string, history []engine.RequestMessage) (*engine.Response, error)

// ClientEvent is an inbound Realtime event — the subset the mock handles.
type ClientEvent struct {
	Type     string          `json:"type"`
	EventID  string          `json:"event_id,omitempty"`
	Session  json.RawMessage `json:"session,omitempty"`  // session.update
	Item     json.RawMessage `json:"item,omitempty"`     // conversation.item.create
	Audio    string          `json:"audio,omitempty"`    // input_audio_buffer.append (base64)
	Response json.RawMessage `json:"response,omitempty"` // response.create inline overrides
	// conversation.item.retrieve / delete / truncate
	ItemID       string `json:"item_id,omitempty"`
	ContentIndex int    `json:"content_index,omitempty"` // truncate
	AudioEndMs   int    `json:"audio_end_ms,omitempty"`  // truncate
	// conversation.item.create: insert after this item ("" = append at the
	// end; "root" = insert at the beginning).
	PreviousItemID string `json:"previous_item_id,omitempty"`
	// response.cancel: target a specific response ("" = the in-progress
	// default-conversation response).
	ResponseID string `json:"response_id,omitempty"`
}

// Event is an outbound server event. The Realtime protocol has dozens of event
// shapes; a map keeps the emitter readable without a struct per shape.
type Event map[string]any

// sessionConfig is the effective, mutable session state echoed back in the GA
// session object. applyConfig merges incoming session.update payloads (GA-nested
// or beta-flat) into it; raw json.RawMessage fields are stored verbatim so they
// round-trip exactly. A zero value yields the GA defaults (see sessionObject).
type sessionConfig struct {
	// sessionType discriminates the GA session union: "" / "realtime" is a
	// full conversational session; "transcription" is input-transcription-only
	// (no responses are ever generated — see vadEndOfTurn / armIdleTimer).
	sessionType      string
	model            string
	voice            string
	instructions     string
	outputModalities []string
	tools            json.RawMessage // session.tools (default [])
	toolChoice       json.RawMessage // session.tool_choice (default "auto")
	maxOutputTokens  json.RawMessage // session.max_output_tokens (default "inf")
	transcription    json.RawMessage // audio.input.transcription (nil = off)
	turnDetection    json.RawMessage // audio.input.turn_detection (nil = off)
	inputFormat      json.RawMessage // audio.input.format
	outputFormat     json.RawMessage // audio.output.format
	speed            float64         // audio.output.speed (default 1.0)
	// Round-tripped verbatim (the mock stores + echoes them; only tools/
	// turn_detection/transcription change behavior):
	tracing        json.RawMessage // session.tracing (default null)
	truncation     json.RawMessage // session.truncation (default "auto")
	prompt         json.RawMessage // session.prompt (default null)
	include        json.RawMessage // session.include (default null)
	noiseReduction json.RawMessage // audio.input.noise_reduction (default null)
}

// sessionUpdate is the inbound session.update payload. It accepts the GA shape
// (audio.input/output, output_modalities) AND the beta aliases (top-level voice,
// modalities, input_audio_transcription) so either SDK generation round-trips.
type sessionUpdate struct {
	Type                    string          `json:"type"` // "realtime" | "transcription"
	Model                   string          `json:"model"`
	Voice                   string          `json:"voice"` // beta top-level alias
	Instructions            string          `json:"instructions"`
	Modalities              []string        `json:"modalities"`        // beta alias
	OutputModalities        []string        `json:"output_modalities"` // GA
	InputAudioTranscription json.RawMessage `json:"input_audio_transcription"`
	Tools                   json.RawMessage `json:"tools"`
	ToolChoice              json.RawMessage `json:"tool_choice"`
	MaxOutputTokens         json.RawMessage `json:"max_output_tokens"`
	Tracing                 json.RawMessage `json:"tracing"`
	Truncation              json.RawMessage `json:"truncation"`
	Prompt                  json.RawMessage `json:"prompt"`
	Include                 json.RawMessage `json:"include"`
	TurnDetection           json.RawMessage `json:"turn_detection"`      // beta top-level alias
	InputAudioFormat        string          `json:"input_audio_format"`  // beta alias ("pcm16", "g711_ulaw", "g711_alaw")
	OutputAudioFormat       string          `json:"output_audio_format"` // beta alias
	Audio                   *struct {
		Input *struct {
			Transcription  json.RawMessage `json:"transcription"`
			TurnDetection  json.RawMessage `json:"turn_detection"`
			Format         json.RawMessage `json:"format"`
			NoiseReduction json.RawMessage `json:"noise_reduction"`
		} `json:"input"`
		Output *struct {
			Voice  string          `json:"voice"`
			Format json.RawMessage `json:"format"`
			Speed  *float64        `json:"speed"`
		} `json:"output"`
	} `json:"audio"`
}

// betaAudioFormat translates a beta-flat format string into the GA format
// object, so a beta-generation client's setting round-trips in GA shape.
func betaAudioFormat(name string) json.RawMessage {
	switch name {
	case "pcm16":
		return json.RawMessage(defaultAudioFormat)
	case "g711_ulaw":
		return json.RawMessage(`{"type":"audio/pcmu"}`)
	case "g711_alaw":
		return json.RawMessage(`{"type":"audio/pcma"}`)
	default:
		return nil // unknown names are dropped, matching the mock's leniency
	}
}

// Session is one Realtime connection's state machine. It is NOT safe for
// concurrent use — drive it from a single read loop.
type Session struct {
	id           string
	initialModel string
	cfg          sessionConfig
	generate     Generator
	history      []engine.RequestMessage
	// historyBytes and itemBytes account for every retained representation of
	// client-controlled conversation state. retainedBytes also includes the
	// uncommitted decoded audio buffer. Keeping the accounting beside the state
	// it bounds avoids count-only limits that permit a few very large items to
	// exhaust the process.
	historyBytes  []int
	itemBytes     map[string]int
	retainedBytes int
	audioBuffer   bool
	counter       int
	expiresAt     int64  // unix seconds; emitted in the session object when > 0
	lastItemID    string // id of the conversation's current tail item ("" → previous_item_id is null)
	// itemOrder is the conversation's item ids in conversation order (inserts
	// honored), so deleting the tail item can repair lastItemID instead of
	// leaving it dangling at an id the server itself rejects.
	itemOrder []string
	// lastClientEventID is the event_id of the client event currently being
	// handled; error events echo it as error.event_id (the GA correlation handle).
	lastClientEventID string
	// items indexes every completed conversation item by id so
	// conversation.item.retrieve / delete / truncate can address them.
	items map[string]map[string]any
	// vad is the server turn-detection state machine (vad.go); nil when the
	// client has not enabled turn_detection.
	vad *vadState
	// Phase-2 deadline state (pace.go): the injected clock (nil = time.Now),
	// the transport's paced-emission interval (0 = burst), the paced response
	// currently mid-emission, and the armed idle-timeout deadline (zero = none).
	now          func() time.Time
	paceInterval time.Duration
	inflight     *inflightResponse
	idleAt       time.Time
	// idleFired guards the idle timeout to once per stretch of user inactivity
	// (a deliberate mock safety: a silent connection must not self-prompt
	// forever); cleared by user activity.
	idleFired bool
	// bufferedMs is the decoded duration of un-committed appended audio — the
	// transcription usage ("duration" variant) reported on commit.
	bufferedMs float64
	// respondedWithAudio locks the session voice: once a response has emitted
	// assistant audio, the real API rejects a voice change
	// (code cannot_update_voice) — see validateVoiceChange.
	respondedWithAudio bool
	// strict enables GA-strict session.update validation: unknown (including
	// beta-generation) fields are rejected with unknown_parameter + a param
	// path, the way the real GA endpoint does — the #1 real-world beta→GA
	// migration failure. Off by default: dual-generation leniency is the
	// mock's documented design.
	strict bool
	// pendingResponse queues the VAD auto-response for a turn that ended while
	// a response was still in flight (a mid-speech response.create, or
	// interrupt_response:false); Tick runs it when the inflight completes.
	// Deliberate simplification: it is a bool, not a queue — several turns
	// committed during one inflight coalesce into ONE auto-response (which
	// sees all of them in history). GA's exact queueing semantics here are
	// unverified.
	pendingResponse bool
	// audioBuf accumulates the decoded PCM of un-committed appends (bounded by
	// maxBufferedAudioBytes) so conversation.item.retrieve can return the user
	// audio — the event's documented purpose. Item .added/.done events always
	// EXCLUDE audio; only the stored item carries it.
	audioBuf []byte
	// vadCommitting marks a commit initiated by the server's own turn
	// detection (vadEndOfTurn) — client-commit validation (the 100 ms floor)
	// does not apply to the server's own segmentation.
	vadCommitting bool
	// lastToolCalls fingerprints the tool calls of the most recent
	// in-conversation response. The scenario engine re-matches on the
	// unchanged user turn, so a follow-up right after a function_call_output
	// would re-issue the IDENTICAL call — an SDK tool loop (answer every
	// function_call) would never converge. Identical re-issues immediately
	// after a tool result are consumed; a different call (a deliberate
	// multi-step chain) still goes out.
	lastToolCalls []string
	// audioWindowStartMs is where the detected turn's audio window begins
	// within the buffered audio (speech onset − prefix padding). VAD commits
	// slice the stored audio + billed duration there; manual commits use the
	// whole client buffer.
	audioWindowStartMs float64
}

// maxBufferedAudioBytes bounds the per-turn audio kept for retrieve (~40 s of
// PCM16 @ 24 kHz); appends past the cap still count toward VAD/duration but
// their bytes are dropped.
const maxBufferedAudioBytes = 2 << 20

// MaxSessionRetainedBytes is the hard byte budget for conversation items,
// engine history, and uncommitted audio retained by one Realtime session.
// The adapter reserves at most eight concurrent sessions, so this 6 MiB
// limit also gives the transport a conservative process-wide retained-state
// ceiling below the chart's 256 MiB default memory limit.
const MaxSessionRetainedBytes = 6 << 20

// MaxSessionConfigBytes bounds the cumulative effective session configuration
// retained across repeated session.update events and ephemeral-key seeding.
const MaxSessionConfigBytes = 512 << 10

// maxClientEventIDBytes prevents the correlation handle itself from becoming
// an untracked retained copy of an otherwise bounded client frame.
const maxClientEventIDBytes = 4 << 10

// markAudioWindow records where the detected turn's audio window begins
// (speech onset minus prefix padding, expressed as an offset into the
// buffered audio). A VAD-initiated commit slices the buffer there — GA
// commits roughly [speech_start − prefix_padding_ms, end] — while the
// CLIENT's buffer stays intact: manual commits, the 100 ms floor, and their
// billed duration always see everything the client actually appended
// (round-8 R8-4 — the old in-place trim made a 530 ms manual commit read as
// "30.00ms").
func (s *Session) markAudioWindow(keepMs float64) {
	if start := s.bufferedMs - keepMs; start > 0 {
		s.audioWindowStartMs = start
	}
}

// rememberItem indexes a completed conversation item for later retrieve /
// delete / truncate, and returns it for inline use.
func (s *Session) rememberItem(item map[string]any) map[string]any {
	id, _ := item["id"].(string)
	if id == "" {
		return item
	}
	sz := retainedValueBytes(item)
	old, replacing := s.itemBytes[id]
	growth := sz - old
	if growth < 0 {
		growth = 0
	}
	itemEvictions := 0
	if !replacing && len(s.items) >= maxSessionItems {
		itemEvictions = len(s.items) - maxSessionItems + 1
	}
	if !s.makeRetainedRoomWithLimits(growth, id, itemEvictions, 0) {
		// Server-generated output can be larger than the client-input limit.
		// It may still be emitted, but it must never become durable session
		// state outside the byte budget. Failed admission leaves all previously
		// retained conversation state unchanged.
		return item
	}
	s.retainItem(item, id, sz)
	s.enforceBounds()
	return item
}

// Per-session memory bounds (audit M-32, review P-07). One socket could
// otherwise grow items, itemOrder and history without limit — 20,000
// item.create events retained ~166 MiB — and a 16 MiB frame was stored twice.
// Past a bound the OLDEST entries are dropped, the way a long real session's
// context is truncated; recent turns, which is what scenarios match on, stay.
const (
	maxSessionItems   = 4096
	maxSessionHistory = 4096
)

// retainedValueBytes conservatively accounts for payload bytes plus container
// and string headers. Repeated references are intentionally counted each time:
// tool outputs retained in both items and history consume both budgets even if
// Go happens to share their current backing string.
func retainedValueBytes(v any) int {
	const (
		scalarOverhead = 16
		containerBase  = 48
	)
	switch x := v.(type) {
	case nil:
		return scalarOverhead
	case string:
		return scalarOverhead + len(x)
	case json.RawMessage:
		return scalarOverhead + len(x)
	case []byte:
		return scalarOverhead + len(x)
	case []any:
		n := containerBase + len(x)*scalarOverhead
		for _, value := range x {
			n += retainedValueBytes(value)
		}
		return n
	case map[string]any:
		n := containerBase
		for key, value := range x {
			n += scalarOverhead + len(key) + retainedValueBytes(value)
		}
		return n
	default:
		return scalarOverhead
	}
}

func historyMessageBytes(m engine.RequestMessage) int {
	return 64 + len(m.Role) + len(m.Content)
}

func sessionConfigBytes(cfg sessionConfig) int {
	n := len(cfg.sessionType) + len(cfg.model) + len(cfg.voice) + len(cfg.instructions)
	for _, modality := range cfg.outputModalities {
		n += 16 + len(modality)
	}
	for _, raw := range []json.RawMessage{
		cfg.tools, cfg.toolChoice, cfg.maxOutputTokens, cfg.transcription,
		cfg.turnDetection, cfg.inputFormat, cfg.outputFormat, cfg.tracing,
		cfg.truncation, cfg.prompt, cfg.include, cfg.noiseReduction,
	} {
		n += 16 + len(raw)
	}
	return n
}

// RetainedBytes reports the tracked conversation-state footprint. It is
// primarily useful to keep byte-bound regression tests at the same boundary as
// production enforcement.
func (s *Session) RetainedBytes() int { return s.retainedBytes }

func (s *Session) retainHistory(message engine.RequestMessage, sz int) {
	s.history = append(s.history, message)
	s.historyBytes = append(s.historyBytes, sz)
	s.retainedBytes += sz
}

func (s *Session) appendHistory(message engine.RequestMessage) bool {
	sz := historyMessageBytes(message)
	historyEvictions := 0
	if len(s.history) >= maxSessionHistory {
		historyEvictions = len(s.history) - maxSessionHistory + 1
	}
	if !s.makeRetainedRoomWithLimits(sz, "", 0, historyEvictions) {
		return false
	}
	s.retainHistory(message, sz)
	return true
}

func (s *Session) dropOldestHistory() bool {
	if len(s.history) == 0 {
		return false
	}
	s.retainedBytes -= s.historyBytes[0]
	last := len(s.history) - 1
	copy(s.history, s.history[1:])
	s.history[last] = engine.RequestMessage{}
	s.history = s.history[:last]
	copy(s.historyBytes, s.historyBytes[1:])
	s.historyBytes[last] = 0
	s.historyBytes = s.historyBytes[:last]
	return true
}

func (s *Session) retainItem(item map[string]any, id string, sz int) {
	old := s.itemBytes[id]
	s.items[id] = item
	s.itemBytes[id] = sz
	s.retainedBytes += sz - old
}

func (s *Session) forgetItem(id string) {
	if sz := s.itemBytes[id]; sz > 0 {
		s.retainedBytes -= sz
	}
	delete(s.itemBytes, id)
	delete(s.items, id)
	s.removeItem(id)
}

func (s *Session) evictOldestItem(protectedID string) bool {
	for _, id := range s.itemOrder {
		if id == protectedID {
			continue
		}
		if _, stored := s.itemBytes[id]; !stored {
			continue // e.g. a VAD item announced before its commit
		}
		s.forgetItem(id)
		return true
	}
	return false
}

type retainedRoomPlan struct {
	itemIDs      []string
	historyCount int
}

// planRetainedRoom proves that enough eligible state can be reclaimed before
// anything is evicted. minItemEvictions and minHistoryEvictions fold the count
// caps into the same transaction as the byte budget.
func (s *Session) planRetainedRoom(extra int, protectedID string, minItemEvictions, minHistoryEvictions int) (retainedRoomPlan, bool) {
	var plan retainedRoomPlan
	if extra < 0 || extra > MaxSessionRetainedBytes || minItemEvictions < 0 || minHistoryEvictions < 0 {
		return plan, false
	}
	target := MaxSessionRetainedBytes - extra
	reclaimed := 0
	for _, id := range s.itemOrder {
		if id == protectedID {
			continue
		}
		sz, stored := s.itemBytes[id]
		if !stored {
			continue // e.g. a VAD item announced before its commit
		}
		if sz < 0 {
			return retainedRoomPlan{}, false
		}
		if len(plan.itemIDs) >= minItemEvictions && s.retainedBytes-reclaimed <= target {
			break
		}
		plan.itemIDs = append(plan.itemIDs, id)
		reclaimed += sz
	}
	if len(plan.itemIDs) < minItemEvictions {
		return retainedRoomPlan{}, false
	}
	if len(s.historyBytes) != len(s.history) {
		return retainedRoomPlan{}, false
	}
	for plan.historyCount < len(s.history) &&
		(plan.historyCount < minHistoryEvictions || s.retainedBytes-reclaimed > target) {
		sz := s.historyBytes[plan.historyCount]
		if sz < 0 {
			return retainedRoomPlan{}, false
		}
		reclaimed += sz
		plan.historyCount++
	}
	if plan.historyCount < minHistoryEvictions || s.retainedBytes-reclaimed > target {
		return retainedRoomPlan{}, false
	}
	return plan, true
}

func (s *Session) applyRetainedRoomPlan(plan retainedRoomPlan) {
	for _, id := range plan.itemIDs {
		s.forgetItem(id)
	}
	for range plan.historyCount {
		s.dropOldestHistory()
	}
}

// makeRetainedRoomWithLimits admits a write transactionally: rejection does
// not alter conversation order, item/history references, accounting, or
// deadlines; successful admission applies the complete eviction plan.
func (s *Session) makeRetainedRoomWithLimits(extra int, protectedID string, minItemEvictions, minHistoryEvictions int) bool {
	plan, ok := s.planRetainedRoom(extra, protectedID, minItemEvictions, minHistoryEvictions)
	if !ok {
		return false
	}
	s.applyRetainedRoomPlan(plan)
	return true
}

// makeRetainedRoom evicts oldest state before a new representation is stored.
// A single representation larger than the session budget is rejected without
// disturbing existing state.
func (s *Session) makeRetainedRoom(extra int, protectedID string) bool {
	return s.makeRetainedRoomWithLimits(extra, protectedID, 0, 0)
}

func (s *Session) makeConversationItemRoom(extra int, protectedID string, withHistory bool) bool {
	itemEvictions := 0
	if len(s.items) >= maxSessionItems {
		itemEvictions = len(s.items) - maxSessionItems + 1
	}
	historyEvictions := 0
	if withHistory && len(s.history) >= maxSessionHistory {
		historyEvictions = len(s.history) - maxSessionHistory + 1
	}
	return s.makeRetainedRoomWithLimits(extra, protectedID, itemEvictions, historyEvictions)
}

func (s *Session) releaseAudioBuffer() {
	s.retainedBytes -= len(s.audioBuf)
	s.audioBuf = nil
}

// enforceBounds drops the oldest items and history entries past the count or
// byte caps. The byte cap is the security boundary; count caps remain as a
// defense against tiny-entry map/slice overhead.
func (s *Session) enforceBounds() {
	for len(s.items) > maxSessionItems {
		if !s.evictOldestItem("") {
			break
		}
	}
	for len(s.history) > maxSessionHistory {
		s.dropOldestHistory()
	}
	for s.retainedBytes > MaxSessionRetainedBytes {
		if s.evictOldestItem("") || s.dropOldestHistory() {
			continue
		}
		break
	}
}

// joinTail appends a new item id at the conversation tail (the common case:
// commits, idle turns, and response output items all join at the end).
func (s *Session) joinTail(id string) {
	s.itemOrder = append(s.itemOrder, id)
	s.lastItemID = id
}

// insertItem places an item into the conversation order: after="" appends,
// "root" inserts first, any other value inserts after that id (the caller has
// already validated it exists). lastItemID is re-derived from the tail, so an
// insert in the middle leaves the chain tail untouched.
func (s *Session) insertItem(after, id string) {
	switch after {
	case "":
		s.itemOrder = append(s.itemOrder, id)
	case "root":
		s.itemOrder = append([]string{id}, s.itemOrder...)
	default:
		if i := slices.Index(s.itemOrder, after); i >= 0 {
			s.itemOrder = slices.Insert(s.itemOrder, i+1, id)
		} else {
			s.itemOrder = append(s.itemOrder, id)
		}
	}
	s.lastItemID = s.itemOrder[len(s.itemOrder)-1]
}

// removeItem drops an item from the conversation order and repairs the chain
// tail — deleting the tail item must not leave lastItemID dangling at an id
// later events reference but retrieve rejects.
func (s *Session) removeItem(id string) {
	if i := slices.Index(s.itemOrder, id); i >= 0 {
		last := len(s.itemOrder) - 1
		copy(s.itemOrder[i:], s.itemOrder[i+1:])
		s.itemOrder[last] = ""
		s.itemOrder = s.itemOrder[:last]
	}
	if n := len(s.itemOrder); n > 0 {
		s.lastItemID = s.itemOrder[n-1]
	} else {
		s.lastItemID = ""
	}
}

// joinEmittedItem applies the conversation-join side effects when an item's
// conversation.item.added actually reaches the client (paced emission / cancel
// drain): the item becomes retrievable and the chain tail. Deferring the join
// to emission is what keeps a cancelled paced response from leaving phantom
// items — retrievable, chain-anchoring, but never announced.
func (s *Session) joinEmittedItem(ev Event) {
	item, ok := ev["item"].(map[string]any)
	if !ok {
		return
	}
	s.rememberItem(item)
	if id, _ := item["id"].(string); id != "" {
		if _, retained := s.itemBytes[id]; retained {
			s.joinTail(id)
		}
	}
}

// previousItemID returns the value for a server event's previous_item_id field:
// the id of the item created just before the current one, or nil (JSON null)
// when this is the first item in the conversation.
func (s *Session) previousItemID() any {
	if s.lastItemID == "" {
		return nil
	}
	return s.lastItemID
}

// newConversationItem does the bookkeeping every conversation-item emitter must
// do: capture the previous_item_id value, mint the item id, and record it as the
// most recent conversation item so the next item chains off it.
func (s *Session) newConversationItem() (prev any, id string) {
	prev = s.previousItemID()
	id = s.nextID("item")
	s.joinTail(id)
	return prev, id
}

// conversationItemEvents returns the GA server-event pair announcing a new,
// already-complete conversation item: conversation.item.added then
// conversation.item.done (GA retired the beta conversation.item.created). Both
// carry previous_item_id and the full item.
func conversationItemEvents(prev any, item map[string]any) []Event {
	return []Event{
		{"type": "conversation.item.added", "previous_item_id": prev, "item": item},
		{"type": "conversation.item.done", "previous_item_id": prev, "item": item},
	}
}

// defaultTurnDetection is the GA server-VAD default: turn detection is ON out
// of the box ("threshold 0.5, prefix_padding_ms 300, silence_duration_ms 500")
// and `turn_detection: null` is the explicit opt-out — not the other way
// around. Raw-WS voice clients that rely on server defaults stream audio and
// expect detected turns without a prior session.update.
const defaultTurnDetection = `{"type":"server_vad","threshold":0.5,"prefix_padding_ms":300,"silence_duration_ms":500,"create_response":true,"interrupt_response":true}`

// NewSession builds a session with the given id (minted by the caller) and the
// model from the connection (may be empty → DefaultModel).
func NewSession(id, model string, gen Generator) *Session {
	s := &Session{
		id: id, initialModel: model, generate: gen,
		items: make(map[string]map[string]any), itemBytes: make(map[string]int),
	}
	s.cfg.turnDetection = json.RawMessage(defaultTurnDetection)
	s.refreshVAD()
	return s
}

// ExpiresAt returns the session's expiry (unix seconds), 0 when unset.
func (s *Session) ExpiresAt() int64 { return s.expiresAt }

// SetExpiry sets the session's expiry (unix seconds), reported as expires_at in
// the GA session object so a client can schedule a reconnect. The transport sets
// it from the wall clock; left unset (0) it is omitted, keeping Session
// deterministic for tests.
func (s *Session) SetExpiry(unix int64) { s.expiresAt = unix }

// SeedConfig applies a session configuration captured OUTSIDE the socket —
// the payload a client supplied when minting its ephemeral key
// (POST /v1/realtime/client_secrets) — before the greeting, so the session
// comes up with the configuration the client paid for. Accepts the same
// payload shape as session.update; the transport calls it pre-Greeting, so no
// validation events are emitted. Belt-and-braces: an invalid turn_detection
// in the seeded payload keeps the working default instead of silently
// disabling VAD and echoing a bogus config in session.created (the mint
// endpoint rejects these too — round-8 R8-8).
func (s *Session) SeedConfig(raw json.RawMessage) {
	oldCfg := s.cfg
	oldTD := s.cfg.turnDetection
	s.applyConfig(raw)
	if sessionConfigBytes(s.cfg) > MaxSessionConfigBytes {
		s.cfg = oldCfg
		return
	}
	if evs := s.validateTurnDetection(raw); evs != nil {
		s.cfg.turnDetection = oldTD
		return
	}
	if string(s.cfg.turnDetection) != string(oldTD) {
		s.refreshVAD()
	}
}

// ValidateSessionPayload checks a session-shaped payload (the ephemeral-key
// mint body) against the same rules a session.update must pass, for callers
// outside a live session. It returns the offending param path and message, or
// ok=true.
func ValidateSessionPayload(raw json.RawMessage) (param, msg string, ok bool) {
	if len(raw) > MaxSessionConfigBytes {
		return "session", fmt.Sprintf("session configuration exceeds the %d-byte retained-state limit", MaxSessionConfigBytes), false
	}
	s := &Session{items: map[string]map[string]any{}, itemBytes: map[string]int{}}
	for _, validate := range []func(json.RawMessage) []Event{
		s.validateTurnDetection, s.validateSessionMaxOutputTokens,
	} {
		if evs := validate(raw); evs != nil {
			body := evs[0]["error"].(map[string]any)
			param, _ := body["param"].(string)
			msg, _ := body["message"].(string)
			return param, msg, false
		}
	}
	s.applyConfig(raw)
	if sessionConfigBytes(s.cfg) > MaxSessionConfigBytes {
		return "session", fmt.Sprintf("session configuration exceeds the %d-byte retained-state limit", MaxSessionConfigBytes), false
	}
	return "", "", true
}

// sessionDefaultInstructions mirrors the real server injecting default
// instructions when the client sets none — "visible in the session.created
// event". Display-only: the engine receives only instructions a client set.
const sessionDefaultInstructions = "You are a helpful, witty, and friendly AI. " +
	"Act like a human. Your voice and personality should be warm and engaging."

// Greeting returns the events to emit immediately on connect: session.created
// followed by conversation.created (the default conversation's announcement).
func (s *Session) Greeting() []Event {
	return s.stamp([]Event{
		{"type": "session.created", "session": s.sessionObject()},
		{"type": "conversation.created", "conversation": map[string]any{
			"id": "conv_" + s.id, "object": "realtime.conversation"}},
	})
}

// Handle processes one inbound client event and returns the ordered server
// events to write back. An unknown event yields a single error event. Every
// emitted event is stamped with a unique event_id (a required field on all
// Realtime server events).
func (s *Session) Handle(ctx context.Context, ce *ClientEvent) []Event {
	if len(ce.EventID) > maxClientEventIDBytes {
		s.lastClientEventID = ""
		return s.stamp([]Event{s.errorEventParam("invalid_value",
			fmt.Sprintf("event_id exceeds the %d-byte limit", maxClientEventIDBytes), "event_id")})
	}
	s.lastClientEventID = ce.EventID
	return s.stamp(s.handle(ctx, ce))
}

// stamp assigns a unique event_id to every event that lacks one. The Realtime
// protocol requires event_id on all server events; a single choke point keeps
// every emit path covered.
func (s *Session) stamp(evs []Event) []Event {
	for _, e := range evs {
		if _, ok := e["event_id"]; !ok {
			e["event_id"] = s.nextID("event")
		}
	}
	return evs
}

func (s *Session) handle(ctx context.Context, ce *ClientEvent) []Event {
	switch ce.Type {
	case "session.update":
		// Strict mode first: an unknown (or beta-generation) field rejects the
		// whole update the way the GA endpoint does.
		if errEvs := s.validateStrictUpdate(ce.Session); errEvs != nil {
			return errEvs
		}
		// An invalid turn_detection config rejects the WHOLE update with a GA
		// error (code invalid_value, param naming the field) — accept-and-warp
		// would silently corrupt the VAD state machine.
		if errEvs := s.validateTurnDetection(ce.Session); errEvs != nil {
			return errEvs
		}
		// Once assistant audio exists, the voice is locked: a differing voice
		// rejects the whole update (verbatim GA behavior), no session.updated.
		if errEvs := s.validateVoiceChange(ce.Session); errEvs != nil {
			return errEvs
		}
		if errEvs := s.validateSessionMaxOutputTokens(ce.Session); errEvs != nil {
			return errEvs
		}
		if errEvs := s.validateSessionType(ce.Session); errEvs != nil {
			return errEvs
		}
		oldCfg := s.cfg
		oldTD := string(s.cfg.turnDetection)
		s.applyConfig(ce.Session)
		if sessionConfigBytes(s.cfg) > MaxSessionConfigBytes {
			s.cfg = oldCfg
			return []Event{s.errorEventParam("invalid_value",
				fmt.Sprintf("session configuration exceeds the %d-byte retained-state limit", MaxSessionConfigBytes), "session")}
		}
		// Rebuild the VAD state machine only when turn_detection actually
		// changed. Routine mid-call updates (voice, instructions, tools — e.g.
		// Agents-SDK handoffs) must not wipe an in-progress speech cycle: doing
		// so orphaned the speech_started item and silently dropped the turn.
		if string(s.cfg.turnDetection) != oldTD {
			s.refreshVAD()
		}
		return []Event{{"type": "session.updated", "session": s.sessionObject()}}

	case "input_audio_buffer.append":
		raw, decodeErr := base64.StdEncoding.DecodeString(ce.Audio)
		ms, energy := audioEnergy(raw, decodeErr, len(ce.Audio), codecFor(s.cfg.inputFormat))
		// Keep the (bounded) audio bytes so retrieve can return them later.
		n := 0
		if decodeErr == nil && len(s.audioBuf) < maxBufferedAudioBytes {
			n = min(len(raw), maxBufferedAudioBytes-len(s.audioBuf))
			if n > 0 && !s.makeRetainedRoom(n, "") {
				return []Event{s.errorEventParam("rate_limit_exceeded",
					"input audio exceeds the Realtime session retained-state limit", "audio")}
			}
		}
		s.audioBuffer = true
		s.bufferedMs += ms
		if n > 0 {
			s.audioBuf = append(s.audioBuf, raw[:n]...)
			s.retainedBytes += n
		}
		// With turn detection enabled the appended audio drives the VAD state
		// machine (which may auto-commit and auto-respond); otherwise a mock
		// just notes the buffer is non-empty.
		if s.vad != nil {
			return s.vadAppend(ctx, ms, energy)
		}
		return nil

	case "input_audio_buffer.clear":
		s.audioBuffer = false
		s.bufferedMs = 0
		s.releaseAudioBuffer()
		s.audioWindowStartMs = 0
		s.vadReset()
		return []Event{{"type": "input_audio_buffer.cleared"}}

	case "input_audio_buffer.commit":
		// GA rejects both empty AND sub-100 ms CLIENT commits with this code —
		// one of the most-hit realtime errors in real integrations; message
		// texts match the GA captures. The server's own VAD end-of-turn commit
		// bypasses the floor: a real server never rejects its own
		// segmentation (round-8 R8-1 — the rejection mid-VAD-flow produced a
		// client-shaped error, a context-free response, and a re-fired turn).
		if !s.audioBuffer {
			return []Event{s.errorEvent("input_audio_buffer_commit_empty",
				"Error committing input audio buffer: the buffer is empty.")}
		}
		if s.bufferedMs < 100 && !s.vadCommitting {
			return []Event{s.errorEvent("input_audio_buffer_commit_empty", fmt.Sprintf(
				"Error committing input audio buffer: buffer too small. Expected at least 100ms of audio, but buffer only has %.2fms of audio.", s.bufferedMs))}
		}
		s.audioBuffer = false
		s.idleAt, s.idleFired = time.Time{}, false // user activity resets the idle timeout
		// A VAD-initiated commit covers the detected turn's window
		// [speech_start − prefix_padding_ms, end]; a manual commit covers the
		// whole buffer the client appended.
		committedMs, committedAudio := s.bufferedMs, s.audioBuf
		if s.vadCommitting && s.audioWindowStartMs > 0 && s.audioWindowStartMs < committedMs {
			committedMs -= s.audioWindowStartMs
			// The start is a float ms sum: round it to bytes (truncating
			// 9.999… gave 9) and align down to a sample boundary — an odd
			// PCM16 offset shifts every stored sample by a byte (noise).
			codec := codecFor(s.cfg.inputFormat)
			off := int(math.Round(s.audioWindowStartMs * codec.bytesPerMs))
			off -= off % codec.sampleBytes
			if off < len(committedAudio) {
				committedAudio = committedAudio[off:]
			} else {
				committedAudio = nil
			}
		}
		committedSeconds := committedMs / 1000
		s.bufferedMs, s.audioWindowStartMs = 0, 0
		// A VAD-detected turn pre-announced its item id on speech_started; the
		// committed item must carry that exact id. Manual turns mint one here.
		var prevItem any
		var itemID string
		if id, ok := s.vadCommitItemID(); ok {
			prevItem, itemID = s.previousItemID(), id
			s.joinTail(id)
		} else {
			prevItem, itemID = s.newConversationItem()
		}
		s.appendHistory(engine.RequestMessage{Role: "user", Content: audioInputPlaceholder})
		// The committed item only carries a transcript when the client enabled
		// input_audio_transcription; otherwise it is null (a mock has no STT, so
		// the transcript is a deterministic placeholder when it is requested).
		var transcript any
		if s.transcriptionEnabled() {
			transcript = audioInputPlaceholder
		}
		emitted := map[string]any{
			"id": itemID, "object": "realtime.item", "type": "message", "status": "completed",
			"role": "user", "content": []any{map[string]any{"type": "input_audio", "transcript": transcript}},
		}
		out := append([]Event{
			{"type": "input_audio_buffer.committed", "previous_item_id": prevItem, "item_id": itemID},
		}, conversationItemEvents(prevItem, emitted)...)
		// GA item events exclude audio data; retrieve returns it — so the
		// STORED item is a copy carrying the committed audio, while the emitted
		// events use the audio-free map above.
		if len(committedAudio) > 0 {
			s.rememberItem(map[string]any{
				"id": itemID, "object": "realtime.item", "type": "message", "status": "completed",
				"role": "user", "content": []any{map[string]any{"type": "input_audio", "transcript": transcript,
					"audio": base64.StdEncoding.EncodeToString(committedAudio)}},
			})
		} else {
			s.rememberItem(emitted)
		}
		s.releaseAudioBuffer()
		if s.transcriptionEnabled() {
			// GA streams the transcription: delta chunks, then completed with the
			// full transcript and a REQUIRED usage field. Only the
			// gpt-4o-transcribe* models stream word deltas AND report token
			// usage; whisper-1 emits ONE delta carrying the full transcript and
			// reports the "duration" variant. (Divergence, documented: GA
			// transcription is asynchronous and typically lands after the
			// response starts; the mock emits it synchronously on commit.)
			chunks := chunkText(audioInputPlaceholder)
			model := s.transcriptionModel()
			if model == "whisper-1" {
				chunks = []string{audioInputPlaceholder}
			}
			logprobs := s.includesTranscriptionLogprobs()
			var allLogprobs []any
			for _, chunk := range chunks {
				delta := Event{"type": "conversation.item.input_audio_transcription.delta",
					"item_id": itemID, "content_index": 0, "delta": chunk}
				if logprobs {
					lp := logprobEntry(chunk)
					delta["logprobs"] = []any{lp}
					allLogprobs = append(allLogprobs, lp)
				}
				out = append(out, delta)
			}
			var usage map[string]any
			if model == "" || model == "whisper-1" {
				usage = map[string]any{"type": "duration", "seconds": committedSeconds}
			} else {
				// Deterministic audio-token derivation: 10 tokens per second.
				inTokens := int(committedSeconds * 10)
				outTokens := wordCount(audioInputPlaceholder)
				usage = map[string]any{"type": "tokens",
					"input_tokens": inTokens, "output_tokens": outTokens, "total_tokens": inTokens + outTokens,
					"input_token_details": map[string]any{"text_tokens": 0, "audio_tokens": inTokens},
				}
			}
			completed := Event{
				"type":    "conversation.item.input_audio_transcription.completed",
				"item_id": itemID, "content_index": 0, "transcript": audioInputPlaceholder,
				"usage": usage,
			}
			if logprobs {
				completed["logprobs"] = allLogprobs
			}
			out = append(out, completed)
		}
		return out

	case "conversation.item.create":
		it := parseItem(ce.Item)
		if errEvs := s.validateMessageItem(it); errEvs != nil {
			return errEvs
		}
		// Honor a client-supplied item id (clients pre-generate ids so they can
		// truncate/delete/retrieve their own items later); duplicates rejected.
		itemID := it.ID
		if itemID == "" {
			itemID = s.nextID("item")
		} else if _, exists := s.items[itemID]; exists {
			return []Event{s.errorEventParam("invalid_value",
				fmt.Sprintf("item with id %q already exists", itemID), "item.id")}
		}
		// previous_item_id places the item: "" appends, "root" inserts first, a
		// known id inserts after it. The new item becomes the chain tail only
		// when placed at the end. (Mock simplification, documented: engine
		// history stays append-order — insertion positions the event-log view,
		// not scenario-matching order.)
		var prevItem any
		switch ce.PreviousItemID {
		case "":
			prevItem = s.previousItemID()
		case "root":
			prevItem = nil
		default:
			if _, known := s.items[ce.PreviousItemID]; !known {
				return []Event{s.errorEventParam("item_not_found",
					fmt.Sprintf("previous_item_id %q not found", ce.PreviousItemID), "previous_item_id")}
			}
			prevItem = ce.PreviousItemID
		}
		var stored map[string]any
		var history *engine.RequestMessage
		switch it.Type {
		case "function_call_output":
			// The tool-loop reply. Same history mapping as the Responses
			// adapters (responsesItemToMessage): role "tool" joins the history
			// without becoming the matched user message, so a follow-up
			// response.create can scenario-match on the tool result.
			message := engine.RequestMessage{Role: "tool", Content: it.Output}
			history = &message
			stored = map[string]any{
				"id": itemID, "object": "realtime.item", "type": "function_call_output", "status": "completed",
				"call_id": it.CallID, "output": it.Output,
			}
		case "function_call":
			// An echoed prior tool call (context replay): an assistant turn with
			// no matchable text, acked with the real function_call item shape.
			message := engine.RequestMessage{Role: "assistant", Content: ""}
			history = &message
			stored = map[string]any{
				"id": itemID, "object": "realtime.item", "type": "function_call", "status": "completed",
				"call_id": it.CallID, "name": it.Name, "arguments": it.Arguments,
			}
		case "message":
			if text := it.text(); text != "" {
				message := engine.RequestMessage{Role: it.Role, Content: text}
				history = &message
			}
			stored = map[string]any{
				"id": itemID, "object": "realtime.item", "type": "message", "status": "completed",
				"role": it.Role, "content": it.echoContent(),
			}
		default:
			// An unrecognized item type (e.g. the GA MCP item family) is acked
			// with its TRUE type echoed — warping it into {type:"message",
			// role:"user"} misleads clients that read the ack. It carries no
			// text the scenario engine can match, so history is untouched.
			stored = map[string]any{
				"id": itemID, "object": "realtime.item", "type": it.Type, "status": "completed",
			}
		}

		// Reserve room for both retained copies before mutating the conversation.
		// Oversized input is rejected explicitly; older state may be evicted for
		// ordinary input so the latest turn and its retrieval item stay intact.
		storedBytes := retainedValueBytes(stored)
		extra := storedBytes
		historyBytes := 0
		if history != nil {
			historyBytes = historyMessageBytes(*history)
			extra += historyBytes
		}
		protectedID, _ := prevItem.(string)
		if !s.makeConversationItemRoom(extra, protectedID, history != nil) {
			return []Event{s.errorEventParam("rate_limit_exceeded",
				fmt.Sprintf("conversation item exceeds the %d-byte Realtime session retained-state limit", MaxSessionRetainedBytes), "item")}
		}
		s.idleAt, s.idleFired = time.Time{}, false // admitted user activity resets the idle timeout
		s.insertItem(ce.PreviousItemID, itemID)
		if history != nil {
			s.retainHistory(*history, historyBytes)
		}
		s.retainItem(stored, itemID, storedBytes)
		return conversationItemEvents(prevItem, stored)

	case "response.create":
		// A transcription session has no response generation — that is the
		// defining property of the union arm (the VAD auto-response and idle
		// paths are gated the same way). Code null: the exact GA rejection
		// shape is uncaptured; the null-code invalid_request_error matches the
		// API's other unsupported-operation rejections.
		if s.isTranscription() {
			body := s.errorBody("invalid_request_error", "", "Cannot create a response on a transcription session")
			body["code"] = nil
			return []Event{{"type": "error", "error": body}}
		}
		var override struct {
			MaxOutputTokens json.RawMessage `json:"max_output_tokens"`
		}
		if len(ce.Response) > 0 && json.Unmarshal(ce.Response, &override) == nil &&
			!validMaxOutputTokens(override.MaxOutputTokens) {
			return []Event{s.errorEventParam("invalid_value",
				`max_output_tokens must be an integer between 1 and 4096, or "inf"`, "response.max_output_tokens")}
		}
		// A client-driven response is user activity (an idle-triggered one is
		// not — idleTimeout calls createResponse directly, not through here).
		s.idleFired = false
		return s.createResponse(ctx, ce)

	case "conversation.item.retrieve":
		if item, ok := s.items[ce.ItemID]; ok {
			return []Event{{"type": "conversation.item.retrieved", "item": item}}
		}
		return []Event{s.errorEventParam("item_not_found", fmt.Sprintf("item %q not found", ce.ItemID), "item_id")}

	case "conversation.item.delete":
		if _, ok := s.items[ce.ItemID]; !ok {
			return []Event{s.errorEventParam("item_not_found", fmt.Sprintf("item %q not found", ce.ItemID), "item_id")}
		}
		s.forgetItem(ce.ItemID)
		// An announced item of the in-flight response can be deleted mid-pace;
		// tombstone it so its still-queued conversation.item.done does not
		// re-index it (retrievable-but-not-in-chain resurrection).
		if s.inflight != nil {
			s.inflight.deleted[ce.ItemID] = true
		}
		// Mock simplification: the engine history is not rewritten — deletion
		// affects retrieval, not scenario matching on prior turns.
		return []Event{{"type": "conversation.item.deleted", "item_id": ce.ItemID}}

	case "conversation.item.truncate":
		// The barge-in primitive: a client truncates an assistant audio item at
		// the point playback stopped. A mock has no audio timeline, so the whole
		// synthesized transcript past the cut is dropped (real servers remove
		// the transcript for the truncated span) and the ack echoes the request.
		item, ok := s.items[ce.ItemID]
		if !ok {
			return []Event{s.errorEventParam("item_not_found", fmt.Sprintf("item %q not found", ce.ItemID), "item_id")}
		}
		// GA: "Only assistant message items can be truncated" — and only ones
		// with audio content. (The real API additionally rejects audio_end_ms
		// beyond the actual audio duration; a mock has no audio timeline, so
		// that check is skipped — documented.)
		hasAudio := false
		if content, ok := item["content"].([]any); ok {
			for _, c := range content {
				if part, ok := c.(map[string]any); ok && part["type"] == "output_audio" {
					hasAudio = true
				}
			}
		}
		// A still-streaming assistant item of an audio-mode response has no
		// content yet — it IS a model-output-audio message, so it must not
		// trip the rejection below just because its part hasn't opened.
		inProgressAudio := item["type"] == "message" && item["role"] == "assistant" &&
			item["status"] == "in_progress" && s.inflight != nil && !s.inflight.rc.textOnly()
		if (item["type"] != "message" || item["role"] != "assistant" || !hasAudio) && !inProgressAudio {
			// Real capture: code null, param null, this exact message — not an
			// invalid_value/param-bearing rejection.
			body := s.errorBody("invalid_request_error", "", "Only model output audio messages can be truncated")
			body["code"] = nil
			return []Event{{"type": "error", "error": body}}
		}
		if inProgressAudio {
			// Truncating the item the response is still streaming CUTS the
			// stream: remaining deltas are dropped and the queued close-outs
			// rewritten to the emitted prefix (an acked truncation must not be
			// a no-op — round-7 R7-8).
			s.truncateInflightItem(ce.ItemID)
		} else if content, ok := item["content"].([]any); ok {
			for _, c := range content {
				if part, ok := c.(map[string]any); ok && part["type"] == "output_audio" {
					part["transcript"] = ""
				}
			}
		}
		return []Event{{"type": "conversation.item.truncated",
			"item_id": ce.ItemID, "content_index": ce.ContentIndex, "audio_end_ms": ce.AudioEndMs}}

	case "response.cancel":
		// A paced response can actually be in flight now — cancel it, honoring
		// an explicit response_id target (GA: "a specific response ID to cancel;
		// if not provided, will cancel an in-progress response in the default
		// conversation"). Otherwise the real API also errors, with this
		// cancel-specific code that SDKs recognize and suppress (unknown_event
		// they surface as a protocol failure).
		if s.inflight != nil && (ce.ResponseID == "" || ce.ResponseID == s.inflight.respID) {
			out := s.cancelInflight("client_cancelled")
			// A turn that committed while the cancelled response was in flight
			// still deserves its auto-response — the cancel targeted only the
			// in-flight response, not the pending turn.
			if s.pendingResponse {
				s.pendingResponse = false
				out = append(out, s.createResponse(ctx, &ClientEvent{})...)
			}
			return out
		}
		return []Event{s.errorEvent("response_cancel_not_active", "Cancellation failed: no active response found")}

	default:
		// GA distinguishes a MISSING type (invalid_event) from a present-but-
		// unrecognized one (unknown_event).
		if ce.Type == "" {
			return []Event{s.errorEvent("invalid_event", "Missing required parameter: 'type'")}
		}
		return []Event{s.errorEvent("unknown_event", fmt.Sprintf("unknown or unsupported event type %q", ce.Type))}
	}
}

// responseConfig is the inline `response` payload of response.create — the GA
// per-response overrides the mock honors: instructions, output_modalities (or
// the beta modalities alias), metadata (echoed on the response envelope),
// conversation ("none" → out-of-band: the response joins no conversation), and
// `input` (a custom context replacing the default conversation for this
// response — full items or {type:"item_reference",id} pointers; an explicit []
// clears the context). Per-response tools/tool_choice/prompt are not supported
// (the engine's tools come from the agent definition) — documented gap.
type responseConfig struct {
	Instructions     string          `json:"instructions"`
	OutputModalities []string        `json:"output_modalities"`
	Modalities       []string        `json:"modalities"` // beta alias
	Metadata         json.RawMessage `json:"metadata"`
	Conversation     string          `json:"conversation"` // "auto" (default) | "none"
	MaxOutputTokens  json.RawMessage `json:"max_output_tokens"`
	Input            json.RawMessage `json:"input"` // custom context (nil = use the conversation)
	Audio            *struct {
		Output *struct {
			Voice  string          `json:"voice"`
			Format json.RawMessage `json:"format"`
		} `json:"output"`
	} `json:"audio"`
}

// responseCtx carries one response's effective settings through the ladder:
// session defaults overlaid with the response.create inline overrides.
type responseCtx struct {
	mods            []string
	outOfBand       bool            // conversation:"none" — no history, no conversation-item mirror, conversation_id null
	metadata        json.RawMessage // echoed verbatim on the response envelope (nil → null)
	instructions    string
	voice           string          // effective audio.output.voice for this response
	format          json.RawMessage // effective audio.output.format (nil → default)
	maxOutputTokens json.RawMessage // echoed on the envelope (nil → "inf")
	maxTokens       int             // decoded integer cap (0 = "inf"/unlimited)
	incomplete      bool            // the cap trimmed the transcript → status "incomplete"
	// GA custom context: response.create `input` replaces the default
	// conversation as the model's context for THIS response. hasInput
	// distinguishes an explicit empty array (clear the context) from absent.
	// inputErr carries a rejection (dangling item_reference) the caller must
	// emit instead of creating the response.
	hasInput bool
	input    []engine.RequestMessage
	inputErr []Event
	// toolCallCount is the number of function_call items this response
	// emitted — the truncate path rebuilds the history append and must keep
	// one assistant entry per call (round-8 R8-3).
	toolCallCount int
}

func (s *Session) newResponseCtx(raw json.RawMessage) *responseCtx {
	rc := &responseCtx{
		mods: s.outputModalities(), instructions: s.cfg.instructions,
		voice: s.effectiveVoice(), format: s.cfg.outputFormat,
		maxOutputTokens: s.cfg.maxOutputTokens,
	}
	var cfg responseConfig
	if len(raw) > 0 && json.Unmarshal(raw, &cfg) == nil {
		if len(cfg.OutputModalities) > 0 {
			rc.mods = cfg.OutputModalities
		} else if len(cfg.Modalities) > 0 {
			rc.mods = cfg.Modalities
		}
		if cfg.Instructions != "" {
			rc.instructions = cfg.Instructions
		}
		if len(cfg.MaxOutputTokens) > 0 {
			rc.maxOutputTokens = cfg.MaxOutputTokens
		}
		if cfg.Audio != nil && cfg.Audio.Output != nil {
			if cfg.Audio.Output.Voice != "" {
				rc.voice = cfg.Audio.Output.Voice
			}
			if len(cfg.Audio.Output.Format) > 0 {
				rc.format = cfg.Audio.Output.Format
			}
		}
		rc.metadata = cfg.Metadata
		rc.outOfBand = cfg.Conversation == "none"
		// `input: null` (an SDK's unset Optional) means ABSENT — only an
		// explicit array replaces the context ([] clears it). A malformed
		// non-array is likewise treated as absent rather than clearing.
		if trimmed := strings.TrimSpace(string(cfg.Input)); trimmed != "" && trimmed != "null" {
			items, errEvs, ok := s.inputContext(cfg.Input)
			switch {
			case len(errEvs) > 0:
				rc.inputErr = errEvs
			case ok:
				rc.hasInput = true
				rc.input = items
			}
		}
	}
	// An integer cap is enforced (transcript trimming → status "incomplete");
	// "inf" or absent means unlimited.
	_ = json.Unmarshal(rc.maxOutputTokens, &rc.maxTokens)
	return rc
}

// textOnly reports whether this response streams text (mods set and omitting
// "audio") — mods is never empty (session default is ["audio"]).
func (rc *responseCtx) textOnly() bool {
	for _, m := range rc.mods {
		if m == "audio" {
			return false
		}
	}
	return true
}

// createResponse runs the engine on the accumulated history and emits the full
// response event ladder. A response can carry several output items: an assistant
// message (audio or, in text-only mode, text) and one function_call item per
// tool call the scenario emitted — so a voice agent that calls tools produces
// the response.function_call_arguments.* events a real client drives its tool
// loop from. The ladder opens with response.created and ends with response.done
// (whose output lists every item).
func (s *Session) createResponse(ctx context.Context, ce *ClientEvent) []Event {
	rc := s.newResponseCtx(ce.Response)
	// A rejected `input` (dangling item_reference) fails the whole create —
	// no response is opened.
	if rc.inputErr != nil {
		return rc.inputErr
	}
	// The voice lock covers per-response overrides too: once the conversation
	// holds assistant audio, an in-conversation response in a DIFFERENT voice
	// is rejected the same way a session.update would be (out-of-band
	// responses join no conversation and may override freely).
	if s.respondedWithAudio && !rc.outOfBand && rc.voice != s.effectiveVoice() {
		return []Event{{"type": "error", "error": s.errorBody("invalid_request_error",
			"cannot_update_voice", "Cannot update a conversation's voice if assistant audio is present.")}}
	}
	// Only one response may WRITE TO THE DEFAULT CONVERSATION at a time — but
	// GA explicitly allows out-of-band responses (conversation:"none") to run
	// in parallel; those are burst-emitted below and never occupy the inflight
	// slot, so the guard applies to default-conversation responses only.
	if s.inflight != nil && !rc.outOfBand {
		return []Event{s.errorEvent("conversation_already_has_active_response",
			"Conversation already has an active response in progress")}
	}
	// User activity resets the idle timeout — but an out-of-band side-response
	// is not the user's turn: it must neither arm NOR disarm the idle timer.
	if !rc.outOfBand {
		s.idleAt = time.Time{}
	}
	respID := s.nextID("resp")

	// GA custom context: `input` replaces the default conversation as the
	// model's context for this response (an explicit [] clears it). The
	// conversation itself is untouched — `conversation` alone controls where
	// the response is written.
	base := s.history
	if rc.hasInput {
		base = rc.input
	}
	resp, err := s.generate(ctx, s.model(), s.id, engineHistory(rc.instructions, base))
	if err != nil {
		return s.failedResponse(respID, err.Error(), rc)
	}
	if resp == nil {
		return s.failedResponse(respID, "engine returned no response", rc)
	}

	inputTokens := countTokens(base)

	// Tool-loop convergence (round-8 R8-2, proven with the live openai-python
	// SDK): the scenario re-matches on the unchanged user turn, so the
	// follow-up right after a function_call_output re-issued the identical
	// call forever. An identical re-issue directly after a tool result is
	// consumed (the model "used" the output); a different call — a deliberate
	// multi-step chain — still goes out.
	if len(resp.ToolCalls) > 0 && !rc.outOfBand {
		if len(base) > 0 && base[len(base)-1].Role == "tool" &&
			slices.Equal(toolCallFingerprints(resp.ToolCalls), s.lastToolCalls) {
			resp.ToolCalls = nil
		} else {
			s.lastToolCalls = toolCallFingerprints(resp.ToolCalls)
		}
	}

	transcript := resp.Content
	hasTools := len(resp.ToolCalls) > 0
	rc.toolCallCount = len(resp.ToolCalls)
	// Emit a message item when there is content, or when there are no tool calls
	// at all (so the ladder is never empty — a bare tool-call turn skips it).
	emitMessage := transcript != "" || !hasTools
	if emitMessage && transcript == "" {
		transcript = "(no content)"
	}
	// An out-of-band response never joins the default conversation, so its
	// transcript must not become context for later turns. For a paced response
	// the append is deferred to completion — a cancelled response leaves no
	// transcript behind.
	appendHistory := func() {
		if rc.outOfBand {
			return
		}
		if emitMessage {
			s.appendHistory(engine.RequestMessage{Role: "assistant", Content: transcript})
		}
		// GA context includes the model's function calls; mirror the
		// conversation.item.create {type:"function_call"} mapping — an
		// assistant turn with no matchable text.
		for range resp.ToolCalls {
			s.appendHistory(engine.RequestMessage{Role: "assistant", Content: ""})
		}
	}
	outputTokens := wordCount(transcript)
	// An integer max_output_tokens cap is enforced the way GA does it: the
	// output is cut, the response ends status "incomplete" with reason
	// max_output_tokens, and the message item is likewise incomplete.
	if rc.maxTokens > 0 && outputTokens > rc.maxTokens {
		transcript = strings.Join(strings.Fields(transcript)[:rc.maxTokens], " ")
		outputTokens = rc.maxTokens
		rc.incomplete = true
	}

	out := []Event{
		{"type": "response.created", "response": s.responseObject(respID, "in_progress", []any{}, rc)},
		// rate_limits.updated is emitted at the start of a response (tokens are
		// reserved on creation); synthesized deterministically.
		{"type": "rate_limits.updated", "rate_limits": []any{
			map[string]any{"name": "requests", "limit": 10000, "remaining": 9999, "reset_seconds": 0.06},
			map[string]any{"name": "tokens", "limit": 1000000, "remaining": 1000000 - inputTokens - outputTokens, "reset_seconds": 0.0},
		}},
	}

	// The ladder is built with a LOCAL chain cursor — session state (lastItemID,
	// the retrievable-items index) is only mutated when an item's announcement
	// actually reaches the client: immediately after build for a burst response,
	// per emitted conversation.item.added for a paced one (Tick / cancel drain).
	// Mutating at build time left cancelled-before-emission items retrievable
	// and chain-anchoring despite never being announced (phantom items).
	var items []any
	var convItems []map[string]any // in-conversation items, in emission order
	chainPrev := s.previousItemID()
	outputIndex := 0
	if emitMessage {
		final := s.appendMessageLadder(&out, respID, transcript, outputIndex, rc, chainPrev)
		items = append(items, final)
		if !rc.outOfBand {
			chainPrev = final["id"]
			convItems = append(convItems, final)
		}
		outputIndex++
	}
	for _, tc := range resp.ToolCalls {
		final := s.appendFunctionCallLadder(&out, respID, tc, outputIndex, rc, chainPrev)
		items = append(items, final)
		if !rc.outOfBand {
			chainPrev = final["id"]
			convItems = append(convItems, final)
		}
		outputIndex++
	}

	finalStatus := "completed"
	if rc.incomplete {
		finalStatus = "incomplete"
	}
	done := s.responseObject(respID, finalStatus, items, rc)
	if rc.incomplete {
		done["status_details"] = map[string]any{"type": "incomplete", "reason": "max_output_tokens"}
	}
	done["usage"] = usageBlock(inputTokens, outputTokens, emitMessage && !rc.textOnly())
	out = append(out, Event{"type": "response.done", "response": done})

	// Paced sessions emit response.created + rate_limits now and the rest of
	// the ladder against deadlines (Tick) — the interruption window barge-in
	// and response.cancel need. Out-of-band responses are ALWAYS burst: GA
	// scopes interruption to default-conversation responses, and never pacing
	// them is what lets them run concurrently with an in-flight paced one.
	if s.paceInterval > 0 && s.vad != nil && !rc.outOfBand {
		return s.beginPacedResponse(respID, rc, out, appendHistory)
	}
	appendHistory()
	// Out-of-band audio joins no conversation, so it does not lock the
	// CONVERSATION's voice (the GA error is explicit: "a conversation's
	// voice").
	if emitMessage && !rc.textOnly() && !rc.outOfBand {
		s.respondedWithAudio = true // this burst emitted output_audio — voice is now locked
	}
	// A burst response's whole ladder reaches the client now — join its items
	// to the conversation (out-of-band items join nothing and are NOT
	// retrievable: they belong to no conversation, so convItems excludes them).
	for _, it := range convItems {
		s.rememberItem(it)
		if id, _ := it["id"].(string); id != "" {
			if _, retained := s.itemBytes[id]; retained {
				s.joinTail(id)
			}
		}
	}
	// An out-of-band completion is a side-channel, not the end of the user's
	// turn — it must not arm the idle timeout (a burst OOB response can finish
	// while a default-conversation response is still in flight).
	if !rc.outOfBand {
		s.armIdleTimer()
	}
	return out
}

// failedResponse emits the GA failure ladder for a response that could not be
// generated: response.created → response.done (status "failed" +
// status_details.error). GA emits NO standalone error event for a failed
// response (per capture, SDK on-error handlers do not fire); the real failure
// code rides in status_details.error — a mock engine failure has no GA
// billing/quota code, so code is null, and the human-readable detail travels
// as an extra `message` field GA parsers ignore.
func (s *Session) failedResponse(respID, msg string, rc *responseCtx) []Event {
	failed := s.responseObject(respID, "failed", []any{}, rc)
	failed["status_details"] = map[string]any{
		"type":  "failed",
		"error": map[string]any{"type": "server_error", "code": nil, "message": msg},
	}
	// Real terminal response.done events always carry usage; a failed response
	// produced nothing, so it is all zeros.
	failed["usage"] = zeroUsage()
	// A failed turn still ends the exchange — the idle timeout re-arms the
	// same way it does after a successful response (round-8 R8-5: a pending
	// or auto response that failed previously stranded silence detection).
	if !rc.outOfBand {
		s.armIdleTimer()
	}
	return []Event{
		{"type": "response.created", "response": s.responseObject(respID, "in_progress", []any{}, rc)},
		{"type": "response.done", "response": failed},
	}
}

// usageBlock builds the GA usage object for a terminal response.done. Input
// is attributed to text (the mock's context is textual); output goes to the
// modality that actually streamed — GA reports an audio response's output as
// audio tokens (round-8 R8-9), a text-only one as text tokens.
func usageBlock(inputTokens, outputTokens int, audioOutput bool) map[string]any {
	textOut, audioOut := outputTokens, 0
	if audioOutput {
		textOut, audioOut = 0, outputTokens
	}
	return map[string]any{
		"input_tokens":  inputTokens,
		"output_tokens": outputTokens,
		"total_tokens":  inputTokens + outputTokens,
		"input_token_details": map[string]any{
			"text_tokens": inputTokens, "audio_tokens": 0, "image_tokens": 0, "cached_tokens": 0,
			"cached_tokens_details": map[string]any{"text_tokens": 0, "audio_tokens": 0, "image_tokens": 0},
		},
		"output_token_details": map[string]any{"text_tokens": textOut, "audio_tokens": audioOut},
	}
}

// zeroUsage is the usage block for a response that produced no billable output.
func zeroUsage() map[string]any { return usageBlock(0, 0, false) }

// responseObject builds the GA `response` envelope shared by response.created and
// response.done: id/object/status plus the GA fields a client reads off the
// final event (output_modalities, conversation_id, status_details, metadata).
// An out-of-band response (conversation:"none") carries conversation_id null —
// the discriminator clients use to route side-responses, along with metadata.
func (s *Session) responseObject(respID, status string, output []any, rc *responseCtx) map[string]any {
	var convID any
	if !rc.outOfBand {
		convID = "conv_" + s.id
	}
	var metadata any
	if len(rc.metadata) > 0 {
		metadata = rc.metadata
	}
	return map[string]any{
		"id": respID, "object": "realtime.response", "status": status,
		"status_details":    nil,
		"output":            output,
		"output_modalities": rc.mods,
		"conversation_id":   convID,
		"metadata":          metadata,
		// GA fields a strict reader expects on every envelope: usage is null
		// until response.done overwrites it; audio + max_output_tokens echo the
		// RESPONSE-effective config (session defaults overlaid with any
		// response.create overrides).
		"usage": nil,
		"audio": map[string]any{"output": map[string]any{
			"voice": rc.voice, "format": rawOr(rc.format, defaultAudioFormat)}},
		"max_output_tokens": rawOr(rc.maxOutputTokens, `"inf"`),
	}
}

// appendMessageLadder emits the assistant-message item events (item.added →
// content_part.added → deltas → *.done) and returns the completed item. In
// text-only mode (output_modalities without "audio") it streams
// response.output_text.delta and an output_text content part; otherwise it
// streams the GA audio ladder (output_audio + output_audio_transcript).
func (s *Session) appendMessageLadder(out *[]Event, respID, transcript string, outputIndex int, rc *responseCtx, prevItem any) map[string]any {
	itemID := s.nextID("msg")
	// prevItem is the caller's build-time chain cursor; the session-state join
	// (rememberItem + chain tail) happens when the item's announcement is
	// actually emitted — see createResponse. Out-of-band responses
	// (conversation:"none") join nothing — no conversation-item mirror below.
	// GA mirrors a response output item into the conversation: it announces
	// conversation.item.added when generation of the item starts (in_progress)
	// and conversation.item.done when it is finalized, alongside the
	// response.output_item.* events — emitted here directly after each
	// response.output_item counterpart.
	inProgress := map[string]any{
		"id": itemID, "object": "realtime.item", "type": "message", "status": "in_progress",
		"role": "assistant", "content": []any{}}

	itemStatus := "completed"
	if rc.incomplete {
		itemStatus = "incomplete" // the max_output_tokens cap trimmed this item
	}
	if rc.textOnly() {
		final := map[string]any{
			"id": itemID, "object": "realtime.item", "type": "message", "status": itemStatus,
			"role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": transcript}},
		}
		// NB: the content_part events' part uses the SHORT type names ("text"/
		// "audio", per the GA Part type on ResponseContentPartAdded/DoneEvent) —
		// only ITEM content uses "output_text"/"output_audio". The GA API is
		// asymmetric here; don't "fix" one to match the other.
		*out = append(*out, Event{"type": "response.output_item.added", "response_id": respID, "output_index": outputIndex, "item": inProgress})
		if !rc.outOfBand {
			*out = append(*out, Event{"type": "conversation.item.added", "previous_item_id": prevItem, "item": inProgress})
		}
		*out = append(*out,
			Event{"type": "response.content_part.added", "response_id": respID, "item_id": itemID,
				"output_index": outputIndex, "content_index": 0, "part": map[string]any{"type": "text", "text": ""}},
		)
		for _, chunk := range chunkText(transcript) {
			*out = append(*out, Event{"type": "response.output_text.delta", "response_id": respID, "item_id": itemID,
				"output_index": outputIndex, "content_index": 0, "delta": chunk})
		}
		*out = append(*out,
			Event{"type": "response.output_text.done", "response_id": respID, "item_id": itemID,
				"output_index": outputIndex, "content_index": 0, "text": transcript},
			Event{"type": "response.content_part.done", "response_id": respID, "item_id": itemID,
				"output_index": outputIndex, "content_index": 0, "part": map[string]any{"type": "text", "text": transcript}},
			Event{"type": "response.output_item.done", "response_id": respID, "output_index": outputIndex, "item": final},
		)
		if !rc.outOfBand {
			*out = append(*out, Event{"type": "conversation.item.done", "previous_item_id": prevItem, "item": final})
		}
		return final
	}

	// GA audio ladder: assistant audio is the "output_audio" content part, and the
	// streamed events are response.output_audio*.delta/.done (not the beta
	// response.audio*.delta names).
	final := map[string]any{
		"id": itemID, "object": "realtime.item", "type": "message", "status": itemStatus,
		"role": "assistant", "content": []any{map[string]any{"type": "output_audio", "transcript": transcript}},
	}
	*out = append(*out, Event{"type": "response.output_item.added", "response_id": respID, "output_index": outputIndex, "item": inProgress})
	if !rc.outOfBand {
		*out = append(*out, Event{"type": "conversation.item.added", "previous_item_id": prevItem, "item": inProgress})
	}
	*out = append(*out,
		// Short part type on content_part events ("audio"), output_audio only on
		// item content — see the note in the text branch.
		Event{"type": "response.content_part.added", "response_id": respID, "item_id": itemID,
			"output_index": outputIndex, "content_index": 0, "part": map[string]any{"type": "audio", "transcript": ""}},
	)
	for _, chunk := range chunkText(transcript) {
		*out = append(*out,
			Event{"type": "response.output_audio_transcript.delta", "response_id": respID, "item_id": itemID,
				"output_index": outputIndex, "content_index": 0, "delta": chunk},
			Event{"type": "response.output_audio.delta", "response_id": respID, "item_id": itemID,
				"output_index": outputIndex, "content_index": 0, "delta": synthAudioChunk(chunk)},
		)
	}
	*out = append(*out,
		Event{"type": "response.output_audio.done", "response_id": respID, "item_id": itemID, "output_index": outputIndex, "content_index": 0},
		Event{"type": "response.output_audio_transcript.done", "response_id": respID, "item_id": itemID,
			"output_index": outputIndex, "content_index": 0, "transcript": transcript},
		Event{"type": "response.content_part.done", "response_id": respID, "item_id": itemID,
			"output_index": outputIndex, "content_index": 0, "part": map[string]any{"type": "audio", "transcript": transcript}},
		Event{"type": "response.output_item.done", "response_id": respID, "output_index": outputIndex, "item": final},
	)
	if !rc.outOfBand {
		*out = append(*out, Event{"type": "conversation.item.done", "previous_item_id": prevItem, "item": final})
	}
	return final
}

// appendFunctionCallLadder emits a function_call output item and its streamed
// argument events (response.function_call_arguments.delta/.done), returning the
// completed item. This is what a Realtime client's tool loop consumes: it reads
// call_id + name + assembled arguments, runs the tool, and sends the result back
// as a conversation.item.create of type function_call_output.
func (s *Session) appendFunctionCallLadder(out *[]Event, respID string, tc types.ToolCallSpec, outputIndex int, rc *responseCtx, prevItem any) map[string]any {
	itemID := s.nextID("fc")
	callID := s.nextID("call")
	// prevItem is the caller's build-time chain cursor; the session-state join
	// happens at emission — see createResponse and appendMessageLadder.
	// raw_arguments lets a scenario plant malformed/invalid JSON args verbatim
	// (FB-03) to exercise a client's tool-arg parser; otherwise marshal the
	// structured Arguments. Mirrors adapter/openai.go and the streaming paths.
	args := tc.RawArguments
	if args == "" {
		args = marshalArgs(tc.Arguments)
	}

	inProgress := map[string]any{
		"id": itemID, "object": "realtime.item", "type": "function_call", "status": "in_progress",
		"name": tc.Name, "call_id": callID, "arguments": ""}
	final := map[string]any{
		"id": itemID, "object": "realtime.item", "type": "function_call", "status": "completed",
		"name": tc.Name, "call_id": callID, "arguments": args,
	}
	// GA mirrors the item into the conversation (added at generation start, done
	// when finalized) alongside the response.output_item.* events.
	*out = append(*out, Event{"type": "response.output_item.added", "response_id": respID, "output_index": outputIndex, "item": inProgress})
	if !rc.outOfBand {
		*out = append(*out, Event{"type": "conversation.item.added", "previous_item_id": prevItem, "item": inProgress})
	}
	// NB: no content_index on the function_call_arguments events — a function_call
	// item has no content parts, and the GA SDK types
	// (ResponseFunctionCallArgumentsDelta/DoneEvent) carry only call_id/delta/
	// arguments/item_id/output_index/response_id.
	for _, chunk := range chunkArgs(args) {
		*out = append(*out, Event{"type": "response.function_call_arguments.delta", "response_id": respID, "item_id": itemID,
			"output_index": outputIndex, "call_id": callID, "delta": chunk})
	}
	*out = append(*out,
		Event{"type": "response.function_call_arguments.done", "response_id": respID, "item_id": itemID,
			"output_index": outputIndex, "call_id": callID, "arguments": args},
		Event{"type": "response.output_item.done", "response_id": respID, "output_index": outputIndex, "item": final},
	)
	if !rc.outOfBand {
		*out = append(*out, Event{"type": "conversation.item.done", "previous_item_id": prevItem, "item": final})
	}
	return final
}

// engineHistory is the context handed to the engine — the given base (the
// session conversation, or a response.create `input` custom context) prepended
// with the instructions (the response override, or the session default the
// caller resolved) as a system message when non-empty.
func engineHistory(instructions string, base []engine.RequestMessage) []engine.RequestMessage {
	if instructions == "" {
		return base
	}
	out := make([]engine.RequestMessage, 0, len(base)+1)
	out = append(out, engine.RequestMessage{Role: "system", Content: instructions})
	return append(out, base...)
}

// inputContext converts a response.create `input` array into engine messages:
// full items map exactly like conversation.item.create (message text,
// function_call_output → tool, function_call → assistant); item_reference
// entries resolve against the session's stored items — a DANGLING reference
// is rejected (errEvs), matching the adjacent Responses API. Unknown item
// types are skipped (a mock stays lenient about context it cannot represent);
// ok is false when the payload is not an array (the caller treats that as an
// absent input, not a cleared context).
func (s *Session) inputContext(raw json.RawMessage) ([]engine.RequestMessage, []Event, bool) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, nil, false
	}
	out := []engine.RequestMessage{}
	for _, ri := range items {
		it := parseItem(ri)
		switch it.Type {
		case "item_reference":
			stored, ok := s.items[it.ID]
			if !ok {
				return nil, []Event{s.errorEventParam("item_not_found",
					fmt.Sprintf("input item_reference %q not found", it.ID), "response.input")}, false
			}
			if msg, ok2 := storedItemToMessage(stored); ok2 {
				out = append(out, msg)
			}
		case "function_call_output":
			out = append(out, engine.RequestMessage{Role: "tool", Content: it.Output})
		case "function_call":
			out = append(out, engine.RequestMessage{Role: "assistant", Content: ""})
		case "message":
			if text := it.text(); text != "" {
				out = append(out, engine.RequestMessage{Role: it.Role, Content: text})
			}
		}
	}
	return out, nil, true
}

// storedItemToMessage maps a stored conversation item (an item_reference
// target) to its engine-history message, mirroring the conversation.item.create
// mapping.
func storedItemToMessage(item map[string]any) (engine.RequestMessage, bool) {
	switch item["type"] {
	case "function_call_output":
		output, _ := item["output"].(string)
		return engine.RequestMessage{Role: "tool", Content: output}, true
	case "function_call":
		return engine.RequestMessage{Role: "assistant", Content: ""}, true
	case "message":
		role, _ := item["role"].(string)
		if role == "" {
			role = "user"
		}
		if txt := storedItemText(item); txt != "" {
			return engine.RequestMessage{Role: role, Content: txt}, true
		}
	}
	return engine.RequestMessage{}, false
}

func (s *Session) model() string {
	if s.cfg.model != "" {
		return s.cfg.model
	}
	if s.initialModel != "" {
		return s.initialModel
	}
	return DefaultModel
}

// sessionObject builds the GA Realtime session object: top-level
// output_modalities / instructions / tools / tool_choice / max_output_tokens,
// and a nested `audio` object whose input/output carry the format,
// transcription, turn_detection, voice and speed. Voice lives at
// audio.output.voice (GA), NOT at the top level.
func (s *Session) sessionObject() map[string]any {
	// A transcription session is the OTHER arm of the GA session union:
	// type:"transcription", input-side audio config + include only — no
	// output modalities, tools, voice, or instructions.
	if s.isTranscription() {
		obj := map[string]any{
			"id": s.id, "object": "realtime.transcription_session", "type": "transcription",
			"include": rawOr(s.cfg.include, "null"),
			"audio": map[string]any{
				"input": map[string]any{
					"format":          rawOr(s.cfg.inputFormat, defaultAudioFormat),
					"transcription":   rawOr(s.cfg.transcription, "null"),
					"turn_detection":  rawOr(s.cfg.turnDetection, "null"),
					"noise_reduction": rawOr(s.cfg.noiseReduction, "null"),
				},
			},
		}
		if s.expiresAt > 0 {
			obj["expires_at"] = s.expiresAt
		}
		return obj
	}
	speed := s.cfg.speed
	if speed == 0 {
		speed = 1.0
	}
	instructions := s.cfg.instructions
	if instructions == "" {
		instructions = sessionDefaultInstructions
	}
	obj := map[string]any{
		"id": s.id, "object": "realtime.session", "type": "realtime", "model": s.model(),
		"output_modalities": s.outputModalities(),
		"instructions":      instructions,
		"tools":             rawOr(s.cfg.tools, "[]"),
		"tool_choice":       rawOr(s.cfg.toolChoice, `"auto"`),
		"max_output_tokens": rawOr(s.cfg.maxOutputTokens, `"inf"`),
		"tracing":           rawOr(s.cfg.tracing, "null"),
		"truncation":        rawOr(s.cfg.truncation, `"auto"`),
		"prompt":            rawOr(s.cfg.prompt, "null"),
		"include":           rawOr(s.cfg.include, "null"),
		"audio": map[string]any{
			"input": map[string]any{
				"format":          rawOr(s.cfg.inputFormat, defaultAudioFormat),
				"transcription":   rawOr(s.cfg.transcription, "null"),
				"turn_detection":  rawOr(s.cfg.turnDetection, "null"),
				"noise_reduction": rawOr(s.cfg.noiseReduction, "null"),
			},
			"output": map[string]any{
				"format": rawOr(s.cfg.outputFormat, defaultAudioFormat),
				"voice":  s.effectiveVoice(),
				"speed":  speed,
			},
		},
	}
	if s.expiresAt > 0 {
		obj["expires_at"] = s.expiresAt
	}
	return obj
}

// SetStrict toggles GA-strict session.update validation (the transport wires
// it from MOCKAGENTS_REALTIME_STRICT).
func (s *Session) SetStrict(v bool) { s.strict = v }

// GA field sets for strict-mode validation. Beta-generation spellings
// (top-level voice/modalities/input_audio_transcription/turn_detection/
// input_audio_format/...) are deliberately NOT here — rejecting them is the
// point: that is what the real GA endpoint does.
var (
	gaSessionKeys = map[string]bool{
		"type": true, "model": true, "instructions": true, "output_modalities": true,
		"tools": true, "tool_choice": true, "max_output_tokens": true, "tracing": true,
		"truncation": true, "prompt": true, "include": true,
		"audio": true,
	}
	gaAudioInputKeys  = map[string]bool{"format": true, "transcription": true, "turn_detection": true, "noise_reduction": true}
	gaAudioOutputKeys = map[string]bool{"format": true, "voice": true, "speed": true}
)

// validateStrictUpdate rejects a session.update carrying fields outside the
// GA schema with the GA unknown_parameter error (code + param path) — active
// only in strict mode. Keys are checked in sorted order so the reported
// parameter is deterministic.
func (s *Session) validateStrictUpdate(raw json.RawMessage) []Event {
	if !s.strict || len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	unknown := func(path string) []Event {
		return []Event{s.errorEventParam("unknown_parameter", fmt.Sprintf("Unknown parameter: '%s'.", path), path)}
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !gaSessionKeys[k] {
			return unknown("session." + k)
		}
	}
	var audio map[string]map[string]json.RawMessage
	if raw, ok := m["audio"]; ok && json.Unmarshal(raw, &audio) == nil {
		for _, section := range slices.Sorted(maps.Keys(audio)) {
			var allowed map[string]bool
			switch section {
			case "input":
				allowed = gaAudioInputKeys
			case "output":
				allowed = gaAudioOutputKeys
			default:
				return unknown("session.audio." + section)
			}
			for _, k := range slices.Sorted(maps.Keys(audio[section])) {
				if !allowed[k] {
					return unknown(fmt.Sprintf("session.audio.%s.%s", section, k))
				}
			}
		}
	}
	return nil
}

// validateSessionType rejects a session.update that changes the session's
// union arm after it has been set — GA fixes the type at creation. The first
// explicit set (on a fresh session) is how the mock enters transcription mode.
func (s *Session) validateSessionType(raw json.RawMessage) []Event {
	if s.cfg.sessionType == "" || len(raw) == 0 {
		return nil
	}
	var u struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &u) != nil || u.Type == "" || u.Type == s.cfg.sessionType {
		return nil
	}
	return []Event{s.errorEventParam("invalid_value",
		fmt.Sprintf("cannot change session type from %q to %q after creation", s.cfg.sessionType, u.Type), "session.type")}
}

// validateMessageItem rejects a conversation.item.create message whose role or
// role/part-type combination is invalid — GA validates both instead of
// warping them into a user message. The allowed part-type sets are a lenient
// superset (GA's short spellings included); only clearly cross-role types are
// rejected.
func (s *Session) validateMessageItem(it parsedItem) []Event {
	if it.Type != "message" {
		return nil
	}
	allowed, knownRole := map[string]map[string]bool{
		"user":      {"input_text": true, "input_audio": true, "input_image": true, "text": true},
		"assistant": {"output_text": true, "output_audio": true, "text": true, "audio": true},
		"system":    {"input_text": true, "text": true},
	}[it.Role]
	if !knownRole {
		return []Event{s.errorEventParam("invalid_value",
			fmt.Sprintf("invalid role %q for a message item", it.Role), "item.role")}
	}
	var parts []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(it.Content, &parts) != nil {
		return nil // absent/opaque content stays lenient
	}
	for i, p := range parts {
		if p.Type != "" && !allowed[p.Type] {
			return []Event{s.errorEventParam("invalid_value",
				fmt.Sprintf("invalid content part type %q for role %q", p.Type, it.Role),
				fmt.Sprintf("item.content[%d].type", i))}
		}
	}
	return nil
}

// validMaxOutputTokens checks a max_output_tokens value against the GA
// constraint: an integer between 1 and 4096, or the string "inf" (absent is
// fine — the field is optional).
func validMaxOutputTokens(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == `"inf"` {
		return true
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return false
	}
	return n == math.Trunc(n) && n >= 1 && n <= 4096
}

// validateSessionMaxOutputTokens rejects a session.update whose
// max_output_tokens is out of range — the mock previously echoed even
// negative values back as the effective session config.
func (s *Session) validateSessionMaxOutputTokens(raw json.RawMessage) []Event {
	var upd struct {
		MaxOutputTokens json.RawMessage `json:"max_output_tokens"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &upd) != nil {
		return nil
	}
	if validMaxOutputTokens(upd.MaxOutputTokens) {
		return nil
	}
	return []Event{s.errorEventParam("invalid_value",
		`max_output_tokens must be an integer between 1 and 4096, or "inf"`, "session.max_output_tokens")}
}

// validateVoiceChange rejects a session.update that changes the effective
// voice after a response has produced assistant audio, echoing the real API
// verbatim: type invalid_request_error, code cannot_update_voice, param null.
// The whole update is rejected (no session.updated). Re-sending the current
// voice is not a change and stays accepted.
func (s *Session) validateVoiceChange(raw json.RawMessage) []Event {
	if !s.respondedWithAudio || len(raw) == 0 {
		return nil
	}
	var u sessionUpdate
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	voice := u.Voice // beta top-level alias
	if u.Audio != nil && u.Audio.Output != nil && u.Audio.Output.Voice != "" {
		voice = u.Audio.Output.Voice
	}
	if voice == "" || voice == s.effectiveVoice() {
		return nil
	}
	return []Event{{"type": "error", "error": s.errorBody("invalid_request_error",
		"cannot_update_voice", "Cannot update a conversation's voice if assistant audio is present.")}}
}

// isTranscription reports whether this is a transcription-only session
// (session.type "transcription"): the server transcribes committed input and
// NEVER generates responses.
func (s *Session) isTranscription() bool { return s.cfg.sessionType == "transcription" }

// SetSessionType pins the session's type at connect time (the transport maps
// an ?intent=transcription connect or a transcription ephemeral key here).
// Only the two GA union arms are accepted.
func (s *Session) SetSessionType(t string) {
	if t == "realtime" || t == "transcription" {
		s.cfg.sessionType = t
	}
}

// effectiveVoice is the session voice with the GA default applied; shared by
// the session object and the response envelope's audio block.
func (s *Session) effectiveVoice() string {
	if s.cfg.voice != "" {
		return s.cfg.voice
	}
	return "alloy"
}

// outputModalities resolves the effective response modalities. The GA default
// is ["audio"] — per the GA types, output_modalities is only ever ["audio"] OR
// ["text"], never both (audio output always includes a text transcript).
// (applyConfig already folds the beta `modalities` alias into this field.)
func (s *Session) outputModalities() []string {
	if len(s.cfg.outputModalities) > 0 {
		return s.cfg.outputModalities
	}
	return []string{"audio"}
}

// transcriptionEnabled reports whether the client configured input audio
// transcription (a non-null value, from GA audio.input.transcription or the beta
// top-level input_audio_transcription).
func (s *Session) transcriptionEnabled() bool {
	raw := strings.TrimSpace(string(s.cfg.transcription))
	return raw != "" && raw != "null"
}

// transcriptionModel returns the configured input transcription model ("" when
// unset) — whisper-1 does not stream deltas, so the commit ladder needs it.
func (s *Session) transcriptionModel() string {
	var cfg struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(s.cfg.transcription, &cfg) != nil {
		return ""
	}
	return cfg.Model
}

// includesTranscriptionLogprobs reports whether the client opted into
// transcription logprobs via session.include.
func (s *Session) includesTranscriptionLogprobs() bool {
	var include []string
	if json.Unmarshal(s.cfg.include, &include) != nil {
		return false
	}
	return slices.Contains(include, "item.input_audio_transcription.logprobs")
}

// logprobEntry builds one deterministic GA LogProbProperties object for a
// transcription delta chunk (a mock has no acoustic model — a fixed logprob
// exercises the client's parsing, which is what matters).
func logprobEntry(token string) map[string]any {
	bs := make([]any, 0, len(token))
	for _, b := range []byte(token) {
		bs = append(bs, int(b))
	}
	return map[string]any{"token": token, "logprob": -0.1, "bytes": bs}
}

// applyConfig merges an inbound session.update payload into the effective
// session config, accepting both the GA nested (audio.*) and beta flat shapes.
func (s *Session) applyConfig(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var u sessionUpdate
	if err := json.Unmarshal(raw, &u); err != nil {
		return
	}
	// First-set-wins: the session's union arm is fixed once set — the same
	// rule validateSessionType enforces for session.update also covers
	// SeedConfig, so a minted "realtime" payload cannot flip a session pinned
	// to transcription by ?intent (round-8 R8-6).
	if (u.Type == "realtime" || u.Type == "transcription") && s.cfg.sessionType == "" {
		s.cfg.sessionType = u.Type
	}
	if u.Model != "" {
		s.cfg.model = u.Model
	}
	if u.Instructions != "" {
		s.cfg.instructions = u.Instructions
	}
	if u.Voice != "" { // beta top-level
		s.cfg.voice = u.Voice
	}
	if len(u.OutputModalities) > 0 {
		s.cfg.outputModalities = u.OutputModalities
	} else if len(u.Modalities) > 0 { // beta alias
		s.cfg.outputModalities = u.Modalities
	}
	if len(u.InputAudioTranscription) > 0 { // beta top-level
		s.cfg.transcription = u.InputAudioTranscription
	}
	if len(u.Tools) > 0 {
		s.cfg.tools = u.Tools
	}
	if len(u.ToolChoice) > 0 {
		s.cfg.toolChoice = u.ToolChoice
	}
	if len(u.MaxOutputTokens) > 0 {
		s.cfg.maxOutputTokens = u.MaxOutputTokens
	}
	if len(u.Tracing) > 0 {
		s.cfg.tracing = u.Tracing
	}
	if len(u.Truncation) > 0 {
		s.cfg.truncation = u.Truncation
	}
	if len(u.Prompt) > 0 {
		s.cfg.prompt = u.Prompt
	}
	if len(u.Include) > 0 {
		s.cfg.include = u.Include
	}
	// Beta-flat aliases (GA nested wins when both are present).
	if len(u.TurnDetection) > 0 && (u.Audio == nil || u.Audio.Input == nil || len(u.Audio.Input.TurnDetection) == 0) {
		s.cfg.turnDetection = u.TurnDetection
	}
	if f := betaAudioFormat(u.InputAudioFormat); f != nil && (u.Audio == nil || u.Audio.Input == nil || len(u.Audio.Input.Format) == 0) {
		s.cfg.inputFormat = f
	}
	if f := betaAudioFormat(u.OutputAudioFormat); f != nil && (u.Audio == nil || u.Audio.Output == nil || len(u.Audio.Output.Format) == 0) {
		s.cfg.outputFormat = f
	}
	if u.Audio != nil {
		if in := u.Audio.Input; in != nil {
			if len(in.Transcription) > 0 {
				s.cfg.transcription = in.Transcription
			}
			if len(in.TurnDetection) > 0 {
				s.cfg.turnDetection = in.TurnDetection
			}
			if len(in.Format) > 0 {
				s.cfg.inputFormat = in.Format
			}
			if len(in.NoiseReduction) > 0 {
				s.cfg.noiseReduction = in.NoiseReduction
			}
		}
		if o := u.Audio.Output; o != nil {
			if o.Voice != "" {
				s.cfg.voice = o.Voice
			}
			if len(o.Format) > 0 {
				s.cfg.outputFormat = o.Format
			}
			if o.Speed != nil {
				s.cfg.speed = *o.Speed
			}
		}
	}
}

// errorEvent builds a client-error event. The GA error object carries five
// fields: type, code, message, param (null unless a specific field is at
// fault), and event_id — the id of the CLIENT event that caused the error,
// which SDKs use to correlate errors to their requests.
func (s *Session) errorEvent(code, msg string) Event {
	return Event{"type": "error", "error": s.errorBody("invalid_request_error", code, msg)}
}

// errorEventParam is errorEvent with the GA `param` field naming the offending
// request field (config-validation rejections point at the exact path).
func (s *Session) errorEventParam(code, msg, param string) Event {
	body := s.errorBody("invalid_request_error", code, msg)
	body["param"] = param
	return Event{"type": "error", "error": body}
}

// errorBody builds the GA error object shared by errorEvent and the failed-
// response ladder (which uses type "server_error").
func (s *Session) errorBody(typ, code, msg string) map[string]any {
	var evID any
	if s.lastClientEventID != "" {
		evID = s.lastClientEventID
	}
	return map[string]any{"type": typ, "code": code, "message": msg, "param": nil, "event_id": evID}
}

func (s *Session) nextID(prefix string) string {
	// Mint-skip: a client-supplied item id can collide with the predictable
	// minted sequence (item_<sess>_N) — never hand out an id that is already a
	// conversation item (rememberItem would silently overwrite it).
	for {
		s.counter++
		id := fmt.Sprintf("%s_%s_%d", prefix, s.id, s.counter)
		if _, taken := s.items[id]; !taken {
			return id
		}
	}
}

// --- helpers ---

// parseItem extracts the role and text from a conversation.item.create item. It
// accepts the Realtime content array ([{type:input_text|text, text:"..."}]).
// parsedItem is the decoded subset of a conversation.item.create payload the
// mock acts on, discriminated by Type the same way the Responses adapter's
// responsesItemToMessage is: "message" (role + content text), "function_call"
// (an echoed prior tool call), or "function_call_output" (the tool-loop reply).
type parsedItem struct {
	ID        string          `json:"id"` // client-supplied item id ("" → the server mints one)
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	CallID    string          `json:"call_id"`
	Output    string          `json:"output"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Content   json.RawMessage `json:"content"` // kept raw so the ack can echo it verbatim
}

// text joins the item's text-bearing content parts (the mock's matchable
// payload). input_audio parts carry their matchable text in `transcript`
// rather than `text` — conversation-restore flows re-create prior audio turns
// that way, and those turns must stay visible to scenario matching.
func (it *parsedItem) text() string {
	var parts []struct {
		Text       string `json:"text"`
		Transcript string `json:"transcript"`
	}
	if json.Unmarshal(it.Content, &parts) != nil {
		return ""
	}
	var out []string
	for _, p := range parts {
		t := p.Text
		if t == "" {
			t = p.Transcript
		}
		if t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, " ")
}

// echoContent decodes the client's content parts for the ack. GA echoes the
// item AS SENT — input_audio/input_image parts, multiple parts, and assistant
// output_* parts included — it does not rebuild the content.
func (it *parsedItem) echoContent() []any {
	var parts []any
	if json.Unmarshal(it.Content, &parts) != nil || parts == nil {
		return []any{}
	}
	return parts
}

func parseItem(raw json.RawMessage) parsedItem {
	item := parsedItem{Type: "message", Role: "user"}
	if len(raw) == 0 {
		return item
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		return parsedItem{Type: "message", Role: "user"}
	}
	if item.Type == "" {
		item.Type = "message"
	}
	if item.Role == "" {
		item.Role = "user"
	}
	return item
}

// toolCallFingerprints identifies a response's tool calls (name + arguments)
// so an identical re-issue right after a tool result can be recognized.
func toolCallFingerprints(calls []types.ToolCallSpec) []string {
	out := make([]string, len(calls))
	for i, tc := range calls {
		args := tc.RawArguments
		if args == "" {
			args = marshalArgs(tc.Arguments)
		}
		out[i] = tc.Name + "\x00" + args
	}
	return out
}

// storedItemText joins the text-bearing payloads (text or transcript) of a
// stored conversation item's content parts — the matchable text of an item
// addressed after the fact (cancel close-out history, response.create input
// references).
func storedItemText(item map[string]any) string {
	content, ok := item["content"].([]any)
	if !ok {
		return ""
	}
	var out []string
	for _, c := range content {
		p, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := p["text"].(string); t != "" {
			out = append(out, t)
			continue
		}
		if t, _ := p["transcript"].(string); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, " ")
}

// chunkText splits a transcript into word chunks (each keeping its trailing
// space), so the audio_transcript.delta stream looks like incremental tokens.
func chunkText(s string) []string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return []string{s}
	}
	out := make([]string, len(fields))
	for i, f := range fields {
		if i < len(fields)-1 {
			out[i] = f + " "
		} else {
			out[i] = f
		}
	}
	return out
}

// defaultAudioFormat is the GA PCM audio format object used when the client
// hasn't set one (audio.input/output.format).
const defaultAudioFormat = `{"type":"audio/pcm","rate":24000}`

// rawOr returns v if it holds JSON, else the default JSON literal. The result is
// a json.RawMessage so it serializes as raw JSON inside the session object.
func rawOr(v json.RawMessage, def string) json.RawMessage {
	if len(v) > 0 {
		return v
	}
	return json.RawMessage(def)
}

// marshalArgs renders a tool call's arguments as the JSON string the Realtime
// protocol carries in function_call items, defaulting to "{}" for none.
func marshalArgs(args map[string]any) string {
	if len(args) == 0 {
		return "{}"
	}
	b, err := json.Marshal(args)
	if err != nil {
		// A map[string]any of scenario-authored args is effectively always
		// marshalable; fall back to an empty object rather than emitting invalid
		// JSON into the arguments stream. (Use raw_arguments to plant bad JSON.)
		return "{}"
	}
	return string(b)
}

// chunkArgs splits a function-call arguments JSON string into fixed-size,
// rune-safe pieces so the function_call_arguments.delta stream looks incremental
// (a client concatenates the deltas back into the full string).
func chunkArgs(s string) []string {
	if s == "" {
		return []string{""}
	}
	const size = 20
	var out []string
	runes := []rune(s)
	for i := 0; i < len(runes); i += size {
		end := i + size
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[i:end]))
	}
	return out
}

// synthAudioChunk returns a deterministic base64 PCM16 chunk for a transcript
// fragment. A mock has no TTS; a sha256-derived sample block is stable across
// runs and non-empty, which is all a client needs to exercise audio handling.
func synthAudioChunk(s string) string {
	h := sha256.Sum256([]byte(s))
	return base64.StdEncoding.EncodeToString(h[:]) // 32 bytes = 16 PCM16 samples
}

func wordCount(s string) int { return len(strings.Fields(s)) }

func countTokens(msgs []engine.RequestMessage) int {
	n := 0
	for _, m := range msgs {
		n += wordCount(m.Content)
	}
	return n
}
