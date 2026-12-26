package adapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/retention"
	"github.com/mockagents/mockagents/internal/types"
)

// ProtocolOpenAIResponses is the wire-protocol label recorded on
// interaction logs for the OpenAI Responses API surface (POST /v1/responses).
// It is the default transport of the OpenAI Agents SDK, so giving it its own
// label keeps Responses traffic distinguishable from /v1/chat/completions in
// the logs/cost views.
const ProtocolOpenAIResponses = "openai-responses"

// --- Request types ---

// ResponsesRequest is an OpenAI Responses API request (POST /v1/responses).
// `input` is polymorphic (a bare string or an array of typed input items) so
// it is captured as RawMessage and decoded by parseResponsesInput. Tool
// definitions and the tool_choice / text / reasoning blocks are captured
// verbatim because the engine matches on the agent's own configured tools and
// scenarios — the request copies are only echoed back on the response so an
// SDK round-trips its own settings.
type ResponsesRequest struct {
	Model              string            `json:"model"`
	Input              json.RawMessage   `json:"input"`
	Instructions       *string           `json:"instructions,omitempty"`
	Tools              []json.RawMessage `json:"tools,omitempty"`
	ToolChoice         json.RawMessage   `json:"tool_choice,omitempty"`
	PreviousResponseID *string           `json:"previous_response_id,omitempty"`
	Stream             bool              `json:"stream,omitempty"`
	Temperature        *float64          `json:"temperature,omitempty"`
	TopP               *float64          `json:"top_p,omitempty"`
	MaxOutputTokens    *int              `json:"max_output_tokens,omitempty"`
	Metadata           map[string]any    `json:"metadata,omitempty"`
	Store              *bool             `json:"store,omitempty"`
	// Conversation references an OpenAI Conversation (NF-02): a string id or an
	// object {"id": "..."}. Its stored Items are replayed as prior turns, and
	// this turn's input + output are appended regardless of store. It is
	// mutually exclusive with previous_response_id.
	Conversation      json.RawMessage `json:"conversation,omitempty"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls,omitempty"`
	Text              json.RawMessage `json:"text,omitempty"`
	Reasoning         json.RawMessage `json:"reasoning,omitempty"`
	User              *string         `json:"user,omitempty"`
}

// responsesInputItem is one element of the `input` array. The Responses API
// overloads this single shape for several item kinds, discriminated by Type
// (and, for plain messages, Role): a "message" (or a role-only object), a
// "function_call_output" (a tool result fed back into the next turn), and an
// echoed "function_call". Content/Output are RawMessage because each can be a
// string or an array of content parts.
type responsesInputItem struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	CallID    string          `json:"call_id"`
	Output    json.RawMessage `json:"output"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"` // echoed function_call args (fingerprint material)
}

// --- Response types ---

// ResponsesResponse is the OpenAI Responses API response object. Fields that
// the real API always renders (even as null) are plain `any` without omitempty
// so the wire shape matches what an SDK expects to deserialize.
type ResponsesResponse struct {
	ID                 string `json:"id"`
	Object             string `json:"object"`
	CreatedAt          int64  `json:"created_at"`
	Status             string `json:"status"`
	Error              any    `json:"error"`
	IncompleteDetails  any    `json:"incomplete_details"`
	Instructions       any    `json:"instructions"`
	MaxOutputTokens    any    `json:"max_output_tokens"`
	Model              string `json:"model"`
	Output             []any  `json:"output"`
	ParallelToolCalls  bool   `json:"parallel_tool_calls"`
	PreviousResponseID any    `json:"previous_response_id"`
	Reasoning          any    `json:"reasoning"`
	Store              bool   `json:"store"`
	// Conversation echoes the referenced conversation as {"id": …} (NF-02), or
	// null. SDKs read response.conversation.id to continue a thread.
	Conversation any            `json:"conversation"`
	Temperature  float64        `json:"temperature"`
	Text         any            `json:"text"`
	ToolChoice   any            `json:"tool_choice"`
	Tools        []any          `json:"tools"`
	TopP         float64        `json:"top_p"`
	Truncation   string         `json:"truncation"`
	Usage        ResponsesUsage `json:"usage"`
	User         any            `json:"user"`
	Metadata     map[string]any `json:"metadata"`
}

// ResponsesUsage is the Responses-API token-usage shape (input_tokens /
// output_tokens with the nested *_details blocks), distinct from the Chat
// Completions prompt/completion naming.
type ResponsesUsage struct {
	InputTokens         int                        `json:"input_tokens"`
	InputTokensDetails  responsesInputTokenDetail  `json:"input_tokens_details"`
	OutputTokens        int                        `json:"output_tokens"`
	OutputTokensDetails responsesOutputTokenDetail `json:"output_tokens_details"`
	TotalTokens         int                        `json:"total_tokens"`
}

type responsesInputTokenDetail struct {
	CachedTokens int `json:"cached_tokens"`
}

type responsesOutputTokenDetail struct {
	ReasoningTokens int `json:"reasoning_tokens"`
}

// responseMessageItem is an output item of type "message" — the assistant's
// textual reply, holding one or more content parts.
type responseMessageItem struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Status  string `json:"status"`
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

// responseOutputText is a content part of type "output_text".
type responseOutputText struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Annotations []any  `json:"annotations"`
}

// responseRefusalPart is a content part of type "refusal".
type responseRefusalPart struct {
	Type    string `json:"type"`
	Refusal string `json:"refusal"`
}

// responseFunctionCallItem is an output item of type "function_call".
type responseFunctionCallItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Status    string `json:"status"`
}

// --- Stateful response store ---

// responseStore keeps the flattened conversation behind each emitted response
// id so a follow-up request carrying `previous_response_id` can replay the
// prior turns. The Agents SDK drives multi-step tool loops this way: each
// step sends only the new function_call_output and references the previous
// response, expecting the server to remember everything before it. It is a
// bounded FIFO (oldest evicted past maxStoredResponses) so a long-running
// mock cannot grow without limit.
type responseStore struct {
	mu         sync.Mutex
	m          map[responseKey]storedResponse
	order      []responseKey
	budget     *retention.Budget
	maxEntries int
}

// storedResponse is one response's replayable thread plus how many turns the
// chain behind it has taken, which seeds turn numbering on the next hop.
type storedResponse struct {
	msgs  []engine.RequestMessage
	turns int
}

// The empty tenant is the anonymous namespace, never a wildcard.
type responseKey struct{ tenant, id string }

const maxStoredResponses = 1024

func newResponseStore(budgets ...*retention.Budget) *responseStore {
	return &responseStore{
		m:          make(map[responseKey]storedResponse),
		budget:     selectRetentionBudget(budgets),
		maxEntries: maxStoredResponses,
	}
}

func (s *responseStore) get(tenant, id string) (storedResponse, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[responseKey{tenant, id}]
	return r, ok
}

// replaySnapshot selects and charges a response history while holding the same
// store lock, then copies the message slice only after the reservation succeeds.
// Nested values are immutable after insertion and remain shared by the snapshot.
func (s *responseStore) replaySnapshot(
	tenant, id string,
	reservation *retention.Reservation,
) (storedResponse, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[responseKey{tenant, id}]
	if !ok {
		return storedResponse{}, false, nil
	}
	if err := reservation.Grow(responseReplayBytes(r.msgs)); err != nil {
		return storedResponse{}, true, err
	}
	r.msgs = append([]engine.RequestMessage(nil), r.msgs...)
	return r, true, nil
}

func (s *responseStore) put(tenant, id string, r storedResponse) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan := s.planPutLocked(tenant, id, r)
	if err := s.budget.AdjustMany(plan.deltas); err != nil {
		return err
	}
	s.applyPlanLocked(plan)
	return nil
}

type responseStorePlan struct {
	key    responseKey
	value  storedResponse
	exists bool
	evict  *responseKey
	deltas map[string]retention.Usage
}

func (s *responseStore) planPutLocked(tenant, id string, r storedResponse) responseStorePlan {
	key := responseKey{tenant, id}
	deltas := map[string]retention.Usage{
		tenant: responseRetentionUsage(key, r),
	}
	old, exists := s.m[key]
	var evict *responseKey
	if exists {
		deltas[tenant] = deltas[tenant].Sub(responseRetentionUsage(key, old))
	} else if len(s.order) >= s.maxEntries {
		oldest := s.order[0]
		deltas[oldest.tenant] = deltas[oldest.tenant].Sub(responseRetentionUsage(oldest, s.m[oldest]))
		evict = &oldest
	}
	return responseStorePlan{key: key, value: r, exists: exists, evict: evict, deltas: deltas}
}

func (s *responseStore) applyPlanLocked(plan responseStorePlan) {
	if !plan.exists {
		if plan.evict != nil {
			s.order = s.order[1:]
			delete(s.m, *plan.evict)
		}
		s.order = append(s.order, plan.key)
	}
	s.m[plan.key] = plan.value
}

func (s *responseStore) delete(tenant, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := responseKey{tenant, id}
	response, ok := s.m[key]
	if !ok {
		return
	}
	delete(s.m, key)
	for i, candidate := range s.order {
		if candidate == key {
			s.order = append(s.order[:i:i], s.order[i+1:]...)
			break
		}
	}
	s.budget.Release(tenant, responseRetentionUsage(key, response))
}

var errConversationChanged = errors.New("conversation was deleted or replaced during response processing")

// commitTurn makes the standalone Responses history and conversation append a
// single budgeted mutation. FIFO evictions and turn increments happen only
// after the combined reservation succeeds.
func (h *ResponsesHandler) commitTurn(
	tenant, responseID string,
	response storedResponse,
	storeResponse bool,
	conv *conversationState,
	conversationItems []conversationItem,
	reservation *retention.Reservation,
) error {
	if !storeResponse && conv == nil {
		return nil
	}
	if conv != nil {
		h.convStore.mu.Lock()
		defer h.convStore.mu.Unlock()
	}
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if conv != nil {
		conv.mu.Lock()
		defer conv.mu.Unlock()
		if !conv.active || h.convStore.m[tenant][conv.id] != conv {
			return errConversationChanged
		}
	}

	deltas := make(map[string]retention.Usage)
	var responsePlan responseStorePlan
	if storeResponse {
		responsePlan = h.store.planPutLocked(tenant, responseID, response)
		for scope, delta := range responsePlan.deltas {
			deltas[scope] = deltas[scope].Add(delta)
		}
	}
	var conversationPlan conversationAppendPlan
	if conv != nil {
		conversationPlan = conv.planAppendLocked(conversationItems)
		deltas[tenant] = deltas[tenant].Add(conversationPlan.delta)
	}
	var err error
	if reservation != nil {
		err = reservation.CommitMany(deltas)
	} else {
		err = h.store.budget.AdjustMany(deltas)
	}
	if err != nil {
		return err
	}
	if storeResponse {
		h.store.applyPlanLocked(responsePlan)
	}
	if conv != nil {
		conv.items = conversationPlan.next
		conv.turns++
	}
	return nil
}

// --- Handler ---

// ResponsesHandler serves the OpenAI Responses API (POST /v1/responses). It is
// a second OpenAI-compatible surface alongside OpenAIHandler (Chat
// Completions); both translate into the same engine, but the Responses surface
// adds server-side conversation state (previous_response_id) and its own
// output-item / SSE-event wire shape.
type ResponsesHandler struct {
	Engine *engine.Engine
	store  *responseStore
	// convStore backs the Responses `conversation` param (NF-02). It is shared
	// with ConversationsHandler so a conversation created via /v1/conversations
	// can be read and extended here. May be nil (conversation param then 404s).
	convStore *conversationStore
}

// NewResponsesHandler builds a ResponsesHandler with an initialized response
// store. The store must outlive individual requests (it backs
// previous_response_id), so it is created once here rather than per request.
// conv is the shared conversation store (NF-02); pass nil to disable the
// conversation param.
func NewResponsesHandler(eng *engine.Engine, conv *conversationStore) *ResponsesHandler {
	var budget *retention.Budget
	if conv != nil {
		budget = conv.budget
	}
	return &ResponsesHandler{Engine: eng, store: newResponseStore(budget), convStore: conv}
}

// Name identifies this adapter in logs and diagnostics.
func (h *ResponsesHandler) Name() string { return "openai-responses" }

// Routes returns the Responses-API route mounted through the adapter Registry.
func (h *ResponsesHandler) Routes() []Route {
	return []Route{
		{Pattern: "POST /v1/responses", Handler: withInFlightBudget(
			h.store.budget, maxDecodeBodyBytes, writeRetentionError, h.HandleResponses,
		)},
	}
}

// HandleResponses handles POST /v1/responses.
func (h *ResponsesHandler) HandleResponses(w http.ResponseWriter, r *http.Request) {
	meta := engine.RequestMetaFromContext(r.Context())
	if meta != nil {
		meta.Protocol = ProtocolOpenAIResponses
	}

	var req ResponsesRequest
	if err := decodeJSONBody(r, &req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("invalid JSON: %s", err))
		return
	}
	defer r.Body.Close()

	if req.Model == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}

	// Parse the polymorphic `input` into flat engine messages.
	inputMsgs, err := parseResponsesInput(req.Input)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	tenant := engine.TenantIDFromContext(r.Context())
	reservation := requestReservation(r)
	if reservation == nil {
		// Internal batch dispatch invokes the handler directly rather than through
		// Routes. Give that path its own lease before it can materialize history.
		reservation, err = h.store.budget.Reserve(tenant, 0)
		if err != nil {
			writeRetentionError(w, err)
			return
		}
		defer reservation.Release()
	}

	// Resolve an optional conversation reference (NF-02). It is mutually
	// exclusive with previous_response_id, matching the real API.
	convID, err := resolveConversationID(req.Conversation)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	if convID != "" && req.PreviousResponseID != nil && *req.PreviousResponseID != "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error",
			"conversation and previous_response_id cannot both be set")
		return
	}
	var conv *conversationState
	if convID != "" {
		if h.convStore == nil {
			writeConversationNotFound(w, convID)
			return
		}
		c, ok := h.convStore.get(tenant, convID)
		if !ok {
			writeConversationNotFound(w, convID)
			return
		}
		conv = c
	}

	// Assemble the conversation: prior turns (a conversation's items, or a
	// previous_response_id), or a fresh `instructions` system message, then this
	// request's input.
	var messages []engine.RequestMessage
	// priorTurns is how many turns the thread behind this request has taken;
	// it seeds the engine's turn numbering (see InboundRequest.PriorTurns).
	priorTurns := 0
	//
	// `instructions` apply to this request only: they are never carried over
	// from an earlier response, and a new value replaces the old (the real
	// API documents exactly that). The replay used to keep the stored system
	// message and ignore the new instructions (review E-11).
	if req.Instructions != nil && *req.Instructions != "" {
		messages = append(messages, engine.RequestMessage{Role: "system", Content: *req.Instructions})
	}
	switch {
	case conv != nil:
		var replay []engine.RequestMessage
		replay, priorTurns, err = conv.replayMessages(reservation)
		if err != nil {
			writeRetentionError(w, err)
			return
		}
		messages = append(messages, replay...)
	case req.PreviousResponseID != nil && *req.PreviousResponseID != "":
		prior, ok, replayErr := h.store.replaySnapshot(tenant, *req.PreviousResponseID, reservation)
		if !ok {
			writeError(w, http.StatusNotFound, "invalid_request_error",
				fmt.Sprintf("Previous response with id '%s' not found.", *req.PreviousResponseID))
			return
		}
		if replayErr != nil {
			writeRetentionError(w, replayErr)
			return
		}
		for _, m := range prior.msgs {
			if m.Role != "system" {
				messages = append(messages, m)
			}
		}
		priorTurns = prior.turns
	}
	messages = append(messages, inputMsgs...)

	if len(messages) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "input is required and must not be empty")
		return
	}

	inbound := &engine.InboundRequest{
		WireProtocol:     ProtocolOpenAIResponses,
		Model:            req.Model,
		SessionID:        r.Header.Get("X-Session-Id"),
		PriorTurns:       priorTurns,
		Messages:         messages,
		Stream:           req.Stream,
		ToolChoice:       parseResponsesToolChoice(req.ToolChoice, req.ParallelToolCalls),
		RequestToolNames: responsesToolNames(req.Tools),
		StrictFunctions:  responsesStrictFunctions(req.Tools),
	}
	if meta != nil {
		meta.SessionID = inbound.SessionID
	}

	resp, err := h.Engine.ProcessRequestContext(r.Context(), inbound)
	if err != nil {
		if meta != nil {
			meta.Error = err.Error()
		}
		if ce := engine.AsChaosError(err); ce != nil {
			if ce.Connection != "" {
				if !connectionFault(w, ce.Connection) {
					writeError(w, http.StatusBadGateway, "server_error", "connection fault could not be delivered")
				}
				return
			}
			if ra, ok := chaosRetryAfter(ce); ok {
				w.Header().Set("Retry-After", ra)
			}
			errType, code := openAIChaosError(ce.StatusCode)
			writeErrorCode(w, ce.StatusCode, errType, code, ce.Message)
			return
		}
		if se := engine.AsStrictToolError(err); se != nil {
			writeResponsesStrictError(w, se)
			return
		}
		status := engineErrorStatus(err)
		writeError(w, status, openAIEngineErrorType(status), err.Error())
		return
	}

	if meta != nil {
		meta.AgentName = resp.AgentName
		meta.Model = req.Model
		meta.ScenarioName = resp.ScenarioName
		meta.ToolCallsCount = len(resp.ToolCalls)
	}

	// Persist this turn (conversation + assistant reply) for a later
	// previous_response_id, and stamp the new id onto the response object.
	respID := "resp_" + generateID()
	stored := make([]engine.RequestMessage, 0, len(messages)+2)
	stored = append(stored, messages...)
	if resp.Content != "" {
		stored = append(stored, engine.RequestMessage{Role: "assistant", Content: resp.Content})
	}
	// Persist the emitted function_call items too (round-9 R9-2): a
	// previous_response_id tool loop replays this thread, and the convergence
	// guard needs the fingerprint material — previously only text survived.
	if len(resp.ToolCalls) > 0 {
		echoed := make([]engine.EchoedToolCall, 0, len(resp.ToolCalls))
		for i, tc := range resp.ToolCalls {
			e := engine.EchoedToolCall{
				Name: tc.Name, Arguments: tc.Arguments, RawArguments: tc.RawArguments}
			// Persist the emitted call_id too (round-11): strict round-trip id
			// validation must see the id across a previous_response_id hop —
			// this store was the one place the material didn't survive.
			if i < len(resp.ToolResults) {
				e.ID = resp.ToolResults[i].ID
			}
			echoed = append(echoed, e)
		}
		stored = append(stored, engine.RequestMessage{Role: "assistant", ToolCalls: echoed})
	}
	// When this turn referenced a conversation, append the new input + the
	// assistant output to it so the next turn replays them (the thread-replacement
	// behavior). This is independent of `store`: a conversation's items have their
	// own lifecycle, so `store:false` still records them (store only governs
	// retention of the standalone Response object).
	var appended []conversationItem
	if conv != nil {
		appended = make([]conversationItem, 0, len(inputMsgs)+1)
		for _, m := range inputMsgs {
			appended = append(appended, userMessageItem(m.Role, m.Content))
		}
		appended = append(appended, assistantItemsFromResponse(resp)...)
	}
	if err := h.commitTurn(
		tenant,
		respID,
		storedResponse{msgs: stored, turns: priorTurns + 1},
		boolOr(req.Store, true),
		conv,
		appended,
		reservation,
	); err != nil {
		if errors.Is(err, errConversationChanged) {
			writeConversationNotFound(w, convID)
			return
		}
		writeRetentionError(w, err)
		return
	}

	inputTokens := sumMessageTokens(messages)
	out := buildResponsesResponse(respID, &req, resp, inputTokens)
	if convID != "" {
		out.Conversation = map[string]any{"id": convID}
	}

	setHallucinationHeader(w, resp)
	setToolErrorsHeader(w, resp)
	setStrictViolationHeader(w, resp)
	imageCount := 0
	for _, m := range inputMsgs {
		imageCount += m.ImageCount
	}
	setImageCountHeader(w, imageCount)

	if req.Stream {
		engine.RequestMetaFromContext(r.Context()).SetStreamUsage(out.Model, out.Usage.InputTokens, out.Usage.OutputTokens)
		streamCfg := h.streamConfigFor(r, req.Model)
		if err := streamResponses(r.Context(), w, out, resp, streamCfg); err != nil {
			return // already mid-stream; cannot rewrite headers
		}
		return
	}

	writeJSON(w, http.StatusOK, out)
}

// streamConfigFor resolves the matched agent's streaming physics (chunk size /
// delay / TTFT) the same way the Chat Completions path does, so Responses SSE
// inherits the identical pacing config.
func (h *ResponsesHandler) streamConfigFor(r *http.Request, model string) *types.StreamingConfig {
	tenantID := engine.TenantIDFromContext(r.Context())
	agent := h.Engine.Registry.GetByModelForTenant(model, tenantID)
	if agent == nil {
		if agents := h.Engine.Registry.ListForTenant(tenantID); len(agents) == 1 {
			agent = agents[0]
		}
	}
	if agent != nil {
		return agent.Spec.Behavior.Streaming
	}
	return nil
}

// --- translate-in ---

// parseResponsesInput decodes the polymorphic `input` field into flat engine
// messages. It accepts a bare string (a single user turn) or an array of typed
// input items (messages, function_call_output tool results, echoed
// function_calls).
func parseResponsesInput(raw json.RawMessage) ([]engine.RequestMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	// Bare string form: {"input": "hello"}.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return nil, nil
		}
		return []engine.RequestMessage{{Role: "user", Content: s}}, nil
	}

	var items []responsesInputItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("input must be a string or an array of input items")
	}

	msgs := make([]engine.RequestMessage, 0, len(items))
	for _, it := range items {
		if m, ok := responsesItemToMessage(it.Type, it.Role, it.Content, it.Output, it.Name, it.Arguments, it.CallID); ok {
			msgs = append(msgs, m)
		}
	}
	return msgs, nil
}

// responsesToolNames collects the request's declared function names from the
// raw tools echoes — flat Responses form ({"type":"function","name":…}) with
// the nested Chat form tolerated (round-11).
func responsesToolNames(tools []json.RawMessage) []string {
	var names []string
	for _, raw := range tools {
		var t struct {
			Name     string `json:"name"`
			Function *struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		if json.Unmarshal(raw, &t) != nil {
			continue
		}
		name := t.Name
		if name == "" && t.Function != nil {
			name = t.Function.Name
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// responsesStrictFunctions collects strict:true function tools from the raw
// tools echoes (flat Responses form; nested Chat form tolerated) for
// schema-subset validation (round-11 R9-16b).
func responsesStrictFunctions(tools []json.RawMessage) []engine.StrictFunction {
	var out []engine.StrictFunction
	for i, raw := range tools {
		var t struct {
			Name       string         `json:"name"`
			Strict     *bool          `json:"strict"`
			Parameters map[string]any `json:"parameters"`
			Function   *struct {
				Name       string         `json:"name"`
				Strict     *bool          `json:"strict"`
				Parameters map[string]any `json:"parameters"`
			} `json:"function"`
		}
		if json.Unmarshal(raw, &t) != nil {
			continue
		}
		name, strict, params := t.Name, t.Strict, t.Parameters
		if name == "" && t.Function != nil {
			name, strict, params = t.Function.Name, t.Function.Strict, t.Function.Parameters
		}
		if strict != nil && *strict {
			out = append(out, engine.StrictFunction{Index: i, Name: name, Parameters: params})
		}
	}
	return out
}

// parseResponsesToolChoice maps the Responses tool_choice (a string, the flat
// {"type":"function","name":…} object, or the nested Chat form) plus
// parallel_tool_calls into the engine's provider-neutral contract.
func parseResponsesToolChoice(raw json.RawMessage, parallel *bool) engine.ToolChoice {
	out := engine.ToolChoice{ParallelDisabled: parallel != nil && !*parallel}
	if len(raw) == 0 {
		return out
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch s {
		case "none":
			out.None = true
		case "required":
			out.Required = true
		}
		return out
	}
	var obj struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Function *struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Type == "function" {
		name := obj.Name
		if name == "" && obj.Function != nil {
			name = obj.Function.Name
		}
		if name != "" {
			out.Name = name
			out.Required = true
		}
	}
	return out
}

// responsesItemToMessage maps a single Responses/Conversations Item to a flat
// engine message. It is the ONE owner of this mapping, shared by
// parseResponsesInput (inline /v1/responses input) and conversations.go's
// conversationItemsToMessages (replayed conversation items) so the two can never
// drift — sending items inline and replaying them from a conversation must
// produce identical history (review finding X-001). The discriminator is the
// item type (plus role for plain messages); content/output are the raw JSON
// payloads each kind carries.
// ok is false for an item kind this mock does not model (reasoning,
// item_reference, mcp_*, custom_tool_call_output, …): it is skipped. Treating
// it as a role-less message made it an empty user turn that shadowed the real
// user message and failed the request with "empty user message" (review E-10).
func responsesItemToMessage(itemType, role string, content, output json.RawMessage, name, arguments, callID string) (msg engine.RequestMessage, ok bool) {
	switch itemType {
	case "function_call_output":
		// A tool result fed back in. Map to a "tool" role so it joins the
		// history; its text never becomes the matched user message. The
		// IsToolResult mark feeds the convergence guard (round-9); the call_id
		// is the strict-mode round-trip material (round-11).
		rm := engine.RequestMessage{Role: "tool", Content: rawToString(output), IsToolResult: true}
		if callID != "" {
			rm.ToolResultIDs = []string{callID}
		}
		return rm, true
	case "function_call":
		// An echoed prior tool call. Keep it in history as an assistant turn; it
		// carries no user-visible text to match on, but its name+arguments are
		// the convergence guard's fingerprint material (round-9).
		echoed := engine.EchoToolCall(name, arguments)
		echoed.ID = callID
		return engine.RequestMessage{Role: "assistant", Content: "",
			ToolCalls: []engine.EchoedToolCall{echoed}}, true
	case "", "message":
		// "message" or a role-only object.
		if role == "" {
			role = "user"
		}
		parts := decodeContent(content)
		// input_image parts are counted out-of-band, as Chat's image_url
		// parts are (A-05): an image-only turn keeps a non-zero ImageCount so
		// the engine does not reject it as empty, and has_image can match.
		return engine.RequestMessage{Role: role, Content: extractStringContent(parts),
			ImageCount: countResponsesImages(parts)}, true
	default:
		return engine.RequestMessage{}, false
	}
}

// countResponsesImages counts the input_image parts of a decoded message
// content array (a bare string carries none).
func countResponsesImages(content any) int {
	blocks, _ := content.([]any)
	n := 0
	for _, item := range blocks {
		if m, ok := item.(map[string]any); ok && m["type"] == "input_image" {
			n++
		}
	}
	return n
}

// decodeContent unmarshals an input item's `content` (a string or an array of
// content parts) into the `any` shape extractStringContent already flattens —
// reusing the Chat Completions content-flattening rather than duplicating it.
func decodeContent(raw json.RawMessage) any {
	if len(raw) == 0 {
		return ""
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	return v
}

// rawToString renders a function_call_output `output` (a string, or an array of
// output parts each carrying a "text"/"output"/"content" field) as plain text.
func rawToString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return extractStringContent(decodeContent(raw))
}

// --- translate-out ---

// buildResponsesResponse assembles the full (status=completed) Responses
// object from the engine result, echoing the request's own settings back.
func buildResponsesResponse(id string, req *ResponsesRequest, resp *engine.Response, inputTokens int) *ResponsesResponse {
	output, outputTokens := buildResponsesOutput(resp)

	status := "completed"
	var incomplete any // null
	if resp.FinishReason == "length" {
		status = "incomplete"
		incomplete = map[string]any{"reason": "max_output_tokens"}
	}

	out := &ResponsesResponse{
		ID:                id,
		Object:            "response",
		CreatedAt:         time.Now().Unix(),
		Status:            status,
		Error:             nil,
		IncompleteDetails: incomplete,
		Model:             resp.Model,
		Output:            output,
		ParallelToolCalls: boolOr(req.ParallelToolCalls, true),
		Store:             boolOr(req.Store, true),
		Temperature:       floatOr(req.Temperature, 1.0),
		TopP:              floatOr(req.TopP, 1.0),
		Truncation:        "disabled",
		Usage: ResponsesUsage{
			InputTokens:  inputTokens,
			OutputTokens: outputTokens,
			TotalTokens:  inputTokens + outputTokens,
		},
		Metadata: req.Metadata,
	}
	if out.Metadata == nil {
		out.Metadata = map[string]any{}
	}

	// Echo nullable request fields.
	if req.Instructions != nil {
		out.Instructions = *req.Instructions
	}
	if req.MaxOutputTokens != nil {
		out.MaxOutputTokens = *req.MaxOutputTokens
	}
	if req.PreviousResponseID != nil {
		out.PreviousResponseID = *req.PreviousResponseID
	}
	if req.User != nil {
		out.User = *req.User
	}

	// tool_choice / text / reasoning / tools: echo what the caller sent,
	// else the API defaults.
	out.ToolChoice = rawOr(req.ToolChoice, "auto")
	out.Text = rawOrJSON(req.Text, map[string]any{"format": map[string]any{"type": "text"}})
	out.Reasoning = rawOrJSON(req.Reasoning, map[string]any{"effort": nil, "summary": nil})
	out.Tools = make([]any, 0, len(req.Tools))
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, t)
	}
	return out
}

// buildResponsesOutput renders the engine result into Responses output items
// (a message item for text/refusal plus one function_call item per tool call)
// and returns the items together with the estimated output-token count.
func buildResponsesOutput(resp *engine.Response) ([]any, int) {
	output := make([]any, 0, 1+len(resp.ToolCalls))
	outputTokens := 0

	// A refusal renders as a message item with a single refusal part.
	if resp.Refusal != "" {
		output = append(output, responseMessageItem{
			Type:   "message",
			ID:     "msg_" + generateID(),
			Status: "completed",
			Role:   "assistant",
			Content: []any{responseRefusalPart{
				Type:    "refusal",
				Refusal: resp.Refusal,
			}},
		})
		outputTokens += EstimateTokens(resp.Refusal)
	} else if resp.Content != "" {
		output = append(output, responseMessageItem{
			Type:   "message",
			ID:     "msg_" + generateID(),
			Status: "completed",
			Role:   "assistant",
			Content: []any{responseOutputText{
				Type:        "output_text",
				Text:        resp.Content,
				Annotations: []any{},
			}},
		})
		outputTokens += EstimateTokens(resp.Content)
	}

	for i, tc := range resp.ToolCalls {
		callID := fmt.Sprintf("call_%s", generateID())
		if i < len(resp.ToolResults) && resp.ToolResults[i].ID != "" {
			callID = resp.ToolResults[i].ID
		}
		args := tc.ArgumentsJSON() // raw verbatim or structured, nil → "{}" (R9-6)
		output = append(output, responseFunctionCallItem{
			Type:      "function_call",
			ID:        "fc_" + generateID(),
			CallID:    callID,
			Name:      tc.Name,
			Arguments: args,
			Status:    "completed",
		})
		outputTokens += EstimateTokens(args)
	}

	return output, outputTokens
}

// --- small echo helpers ---

func boolOr(p *bool, def bool) bool {
	if p != nil {
		return *p
	}
	return def
}

func floatOr(p *float64, def float64) float64 {
	if p != nil {
		return *p
	}
	return def
}

// rawOr echoes a raw JSON value, or returns the string default when absent.
func rawOr(raw json.RawMessage, def string) any {
	if len(raw) > 0 {
		return raw
	}
	return def
}

// rawOrJSON echoes a raw JSON value, or returns the structured default.
func rawOrJSON(raw json.RawMessage, def any) any {
	if len(raw) > 0 {
		return raw
	}
	return def
}
