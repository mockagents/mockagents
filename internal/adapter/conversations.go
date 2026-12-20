package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/retention"
)

// ProtocolOpenAIConversations is the wire-protocol label recorded for the OpenAI
// Conversations API surface (NF-02). Conversations are the stateful companion to
// the Responses API and the replacement for Assistants Threads (the Assistants
// API sunsets 2026-08-26): a client creates a conversation, then drives a
// multi-turn loop by passing its id on each /v1/responses call instead of
// chaining previous_response_id. The mock stores the conversation's Items and
// replays them as prior turns, and appends each turn's new input + the assistant
// output back onto the conversation (independent of the Responses `store` flag,
// which only governs retention of the standalone Response object).
const ProtocolOpenAIConversations = "openai-conversations"

const (
	// maxConversationsPerTenant bounds stored conversations per tenant (FIFO),
	// mirroring the files/batches stores so a long-lived mock can't grow without
	// bound.
	maxConversationsPerTenant = 256
	// maxConversationItems caps the items in one conversation; appends past the
	// cap drop the oldest (a mock conversation is for testing, not archival).
	maxConversationItems = 4096
)

// --- wire types ---

// Conversation is the OpenAI Conversation object returned by the create/retrieve
// routes. Items are not embedded here (the real API serves them via the
// /items sub-resource).
type Conversation struct {
	ID        string         `json:"id"`
	Object    string         `json:"object"` // always "conversation"
	CreatedAt int64          `json:"created_at"`
	Metadata  map[string]any `json:"metadata"`
}

// conversationItem is one stored item. The Responses Items type is a wide union;
// the mock models the three kinds that actually drive a multi-turn loop —
// "message", "function_call", and "function_call_output" — storing them
// faithfully so the items endpoints round-trip, and flattening them to engine
// messages for the Responses replay. Fields are omitempty so each kind only
// serializes the fields it uses.
type conversationItem struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Object    string          `json:"object,omitempty"` // "conversation.item" on read
	CreatedAt int64           `json:"created_at,omitempty"`
	Role      string          `json:"role,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	Status    string          `json:"status,omitempty"`
	CallID    string          `json:"call_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments string          `json:"arguments,omitempty"`
	Output    json.RawMessage `json:"output,omitempty"`
}

// createConversationRequest is the POST /v1/conversations body. Both fields are
// optional: a bare {} creates an empty conversation.
type createConversationRequest struct {
	Metadata map[string]any     `json:"metadata,omitempty"`
	Items    []conversationItem `json:"items,omitempty"`
}

// updateConversationRequest is the POST /v1/conversations/{id} body. Metadata is
// a pointer so an absent field (or an empty body) is distinguishable from an
// explicit value: only a present object replaces the stored metadata, so an
// empty-body update is a no-op rather than wiping it (review finding F-103).
type updateConversationRequest struct {
	Metadata *map[string]any `json:"metadata,omitempty"`
}

// createItemsRequest is the POST /v1/conversations/{id}/items body.
type createItemsRequest struct {
	Items []conversationItem `json:"items"`
}

// --- conversation state + store ---

// conversationState is one conversation's mutable contents (its metadata + the
// ordered item list). Guarded by its own mutex so concurrent Responses turns and
// items-API calls on the same conversation are serialized.
type conversationState struct {
	mu        sync.Mutex
	id        string
	createdAt int64
	metadata  map[string]any
	items     []conversationItem
	budget    *retention.Budget
	scope     string
	active    bool
	// turns counts Responses hops that referenced this conversation, so
	// turn_number scenarios advance across them (review E-01).
	turns int
}

// turnCount returns how many Responses turns this conversation has taken.
func (st *conversationState) turnCount() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.turns
}

func (st *conversationState) wire() Conversation {
	st.mu.Lock()
	defer st.mu.Unlock()
	md := st.metadata
	if md == nil {
		md = map[string]any{}
	}
	return Conversation{ID: st.id, Object: "conversation", CreatedAt: st.createdAt, Metadata: md}
}

// appendItems adds items (assigning ids/objects), evicting the oldest past the
// cap. It is used both by the items API and by the Responses turn-append.
func (st *conversationState) appendItems(items []conversationItem) ([]conversationItem, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	plan := st.planAppendLocked(items)
	if st.active {
		if err := st.budget.Adjust(st.scope, plan.delta); err != nil {
			return nil, err
		}
	}
	st.items = plan.next
	return plan.added, nil
}

type conversationAppendPlan struct {
	added []conversationItem
	next  []conversationItem
	delta retention.Usage
}

func (st *conversationState) planAppendLocked(items []conversationItem) conversationAppendPlan {
	added := make([]conversationItem, 0, len(items))
	for _, it := range items {
		it = normalizeItem(it)
		added = append(added, it)
	}
	evictCount := max(0, len(st.items)+len(added)-maxConversationItems)
	evictedOld := min(evictCount, len(st.items))
	droppedAdded := max(0, evictCount-len(st.items))
	var delta retention.Usage
	for _, item := range st.items[:evictedOld] {
		delta = delta.Sub(conversationItemRetentionUsage(item))
	}
	for _, item := range added[droppedAdded:] {
		delta = delta.Add(conversationItemRetentionUsage(item))
	}
	next := make([]conversationItem, 0, len(st.items)-evictedOld+len(added)-droppedAdded)
	next = append(next, st.items[evictedOld:]...)
	next = append(next, added[droppedAdded:]...)
	return conversationAppendPlan{added: added, next: next, delta: delta}
}

func (st *conversationState) listItems() []conversationItem {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]conversationItem, len(st.items))
	copy(out, st.items)
	return out
}

func (st *conversationState) getItem(itemID string) (conversationItem, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, it := range st.items {
		if it.ID == itemID {
			return it, true
		}
	}
	return conversationItem{}, false
}

func (st *conversationState) deleteItem(itemID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i, it := range st.items {
		if it.ID == itemID {
			st.items = append(st.items[:i:i], st.items[i+1:]...)
			if st.active {
				st.budget.Release(st.scope, conversationItemRetentionUsage(it))
			}
			return true
		}
	}
	return false
}

func (st *conversationState) setMetadata(md map[string]any) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.active {
		delta := retention.Usage{Bytes: retention.EstimateValue(md) - retention.EstimateValue(st.metadata)}
		if err := st.budget.Adjust(st.scope, delta); err != nil {
			return err
		}
	}
	st.metadata = md
	return nil
}

func (st *conversationState) retentionUsageLocked() retention.Usage {
	usage := retention.Usage{
		Bytes:         conversationRetentionOverhead + int64(len(st.id)) + retention.EstimateValue(st.metadata),
		Conversations: 1,
	}
	for _, item := range st.items {
		usage = usage.Add(conversationItemRetentionUsage(item))
	}
	return usage
}

// replayMessages charges the selected item snapshot before flattening its raw
// JSON into engine messages. Selection, sizing, conversion, and turn count all
// share the state lock, so a concurrent append cannot create an uncharged or
// internally inconsistent replay.
func (st *conversationState) replayMessages(reservation *retention.Reservation) ([]engine.RequestMessage, int, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := reservation.Grow(conversationReplayBytes(st.items)); err != nil {
		return nil, 0, err
	}
	return conversationItemsToMessages(st.items), st.turns, nil
}

// conversationStore is the in-memory, per-tenant conversation store (bounded
// FIFO), mirroring fileStore/batchStore isolation so one tenant never sees
// another's conversations. Shared between ConversationsHandler and
// ResponsesHandler (the Responses `conversation` param reads + appends here).
type conversationStore struct {
	mu     sync.Mutex
	m      map[string]map[string]*conversationState
	order  map[string][]string
	budget *retention.Budget
}

func newConversationStore(budgets ...*retention.Budget) *conversationStore {
	return &conversationStore{
		m:      make(map[string]map[string]*conversationState),
		order:  make(map[string][]string),
		budget: selectRetentionBudget(budgets),
	}
}

func (s *conversationStore) put(tenant string, st *conversationState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	byID := s.m[tenant]
	if byID == nil {
		byID = make(map[string]*conversationState)
	}
	var evicted *conversationState
	if len(s.order[tenant]) >= maxConversationsPerTenant {
		evicted = byID[s.order[tenant][0]]
	}
	if evicted != nil {
		evicted.mu.Lock()
		defer evicted.mu.Unlock()
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.budget = s.budget
	st.scope = tenant
	delta := st.retentionUsageLocked()
	if evicted != nil {
		delta = delta.Sub(evicted.retentionUsageLocked())
	}
	if err := s.budget.Adjust(tenant, delta); err != nil {
		return err
	}
	if evicted != nil {
		evicted.active = false
		oldest := s.order[tenant][0]
		s.order[tenant] = s.order[tenant][1:]
		delete(byID, oldest)
	}
	st.active = true
	s.m[tenant] = byID
	byID[st.id] = st
	s.order[tenant] = append(s.order[tenant], st.id)
	return nil
}

func (s *conversationStore) get(tenant, id string) (*conversationState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.m[tenant][id]
	return st, ok
}

func (s *conversationStore) delete(tenant, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	byID := s.m[tenant]
	if _, ok := byID[id]; !ok {
		return false
	}
	st := byID[id]
	st.mu.Lock()
	if st.active {
		s.budget.Release(tenant, st.retentionUsageLocked())
		st.active = false
	}
	st.mu.Unlock()
	delete(byID, id)
	if order := s.order[tenant]; len(order) > 0 {
		for i, oid := range order {
			if oid == id {
				s.order[tenant] = append(order[:i:i], order[i+1:]...)
				break
			}
		}
	}
	return true
}

// --- handler ---

// ConversationsHandler serves the OpenAI Conversations API. It shares its store
// with ResponsesHandler so a Responses request carrying a `conversation` id can
// replay and extend the same conversation.
type ConversationsHandler struct {
	store *conversationStore
}

// NewConversationsHandler builds a handler over store (injected so ResponsesHandler
// can share it).
func NewConversationsHandler(store *conversationStore) *ConversationsHandler {
	return &ConversationsHandler{store: store}
}

// Name identifies this adapter in logs and diagnostics.
func (h *ConversationsHandler) Name() string { return "openai-conversations" }

// Routes returns the Conversations routes mounted through the adapter Registry.
func (h *ConversationsHandler) Routes() []Route {
	reserved := func(next http.HandlerFunc) http.HandlerFunc {
		return withInFlightBudget(h.store.budget, maxDecodeBodyBytes, writeRetentionError, next)
	}
	reservedResult := func(next http.HandlerFunc) http.HandlerFunc {
		return withInFlightBudgetFloor(
			h.store.budget, 0, retention.DefaultTenantMaxBytes, writeRetentionError, next,
		)
	}
	return []Route{
		{Pattern: "POST /v1/conversations", Handler: reserved(h.HandleCreate)},
		{Pattern: "GET /v1/conversations/{id}", Handler: reservedResult(h.HandleRetrieve)},
		{Pattern: "POST /v1/conversations/{id}", Handler: reserved(h.HandleUpdate)},
		{Pattern: "DELETE /v1/conversations/{id}", Handler: h.HandleDelete},
		{Pattern: "GET /v1/conversations/{id}/items", Handler: reservedResult(h.HandleListItems)},
		{Pattern: "POST /v1/conversations/{id}/items", Handler: reserved(h.HandleCreateItems)},
		{Pattern: "GET /v1/conversations/{id}/items/{item_id}", Handler: reservedResult(h.HandleGetItem)},
		{Pattern: "DELETE /v1/conversations/{id}/items/{item_id}", Handler: h.HandleDeleteItem},
	}
}

// HandleCreate handles POST /v1/conversations.
func (h *ConversationsHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	tenant := engine.TenantIDFromContext(r.Context())

	var req createConversationRequest
	// An empty body is valid (create an empty conversation), so tolerate it.
	if err := decodeOptionalJSONBody(r, &req); err != nil {
		writeConversationDecodeError(w, err)
		return
	}
	defer r.Body.Close()

	st := &conversationState{
		id:        "conv_" + generateID(),
		createdAt: time.Now().Unix(),
		metadata:  req.Metadata,
	}
	if len(req.Items) > 0 {
		if _, err := st.appendItems(req.Items); err != nil {
			writeRetentionError(w, err)
			return
		}
	}
	if err := h.store.put(tenant, st); err != nil {
		writeRetentionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st.wire())
}

// HandleRetrieve handles GET /v1/conversations/{id}.
func (h *ConversationsHandler) HandleRetrieve(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	st, ok := h.store.get(engine.TenantIDFromContext(r.Context()), r.PathValue("id"))
	if !ok {
		writeConversationNotFound(w, r.PathValue("id"))
		return
	}
	writeJSON(w, http.StatusOK, st.wire())
}

// HandleUpdate handles POST /v1/conversations/{id} (metadata replace).
func (h *ConversationsHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	st, ok := h.store.get(engine.TenantIDFromContext(r.Context()), r.PathValue("id"))
	if !ok {
		writeConversationNotFound(w, r.PathValue("id"))
		return
	}
	var req updateConversationRequest
	if err := decodeOptionalJSONBody(r, &req); err != nil {
		writeConversationDecodeError(w, err)
		return
	}
	defer r.Body.Close()
	if req.Metadata != nil {
		if err := st.setMetadata(*req.Metadata); err != nil {
			writeRetentionError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, st.wire())
}

// HandleDelete handles DELETE /v1/conversations/{id}.
func (h *ConversationsHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	id := r.PathValue("id")
	if !h.store.delete(engine.TenantIDFromContext(r.Context()), id) {
		writeConversationNotFound(w, id)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      id,
		"object":  "conversation.deleted",
		"deleted": true,
	})
}

// HandleListItems handles GET /v1/conversations/{id}/items.
func (h *ConversationsHandler) HandleListItems(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	st, ok := h.store.get(engine.TenantIDFromContext(r.Context()), r.PathValue("id"))
	if !ok {
		writeConversationNotFound(w, r.PathValue("id"))
		return
	}

	// List query params (matching the real API): order (default "desc"), an
	// `after` item-id cursor, and limit (default 20, 1..100). The store keeps
	// items in insertion (chronological) order.
	items := st.listItems()
	if q := r.URL.Query().Get("order"); q != "asc" {
		reverseItems(items) // default + "desc" → newest first
	}
	if after := r.URL.Query().Get("after"); after != "" {
		items = itemsAfter(items, after)
	}
	limit := parseListLimit(r.URL.Query().Get("limit"), 20)
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	writeJSON(w, http.StatusOK, itemListEnvelope(items, hasMore))
}

// HandleCreateItems handles POST /v1/conversations/{id}/items.
func (h *ConversationsHandler) HandleCreateItems(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	st, ok := h.store.get(engine.TenantIDFromContext(r.Context()), r.PathValue("id"))
	if !ok {
		writeConversationNotFound(w, r.PathValue("id"))
		return
	}
	var req createItemsRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeConversationDecodeError(w, err)
		return
	}
	defer r.Body.Close()
	if len(req.Items) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "items is required and must not be empty")
		return
	}
	added, err := st.appendItems(req.Items)
	if err != nil {
		writeRetentionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, itemListEnvelope(added, false))
}

// HandleGetItem handles GET /v1/conversations/{id}/items/{item_id}.
func (h *ConversationsHandler) HandleGetItem(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	st, ok := h.store.get(engine.TenantIDFromContext(r.Context()), r.PathValue("id"))
	if !ok {
		writeConversationNotFound(w, r.PathValue("id"))
		return
	}
	it, ok := st.getItem(r.PathValue("item_id"))
	if !ok {
		writeError(w, http.StatusNotFound, "invalid_request_error",
			fmt.Sprintf("No such item: '%s'", r.PathValue("item_id")))
		return
	}
	writeJSON(w, http.StatusOK, it)
}

// HandleDeleteItem handles DELETE /v1/conversations/{id}/items/{item_id}. The
// real API returns the updated conversation object.
func (h *ConversationsHandler) HandleDeleteItem(w http.ResponseWriter, r *http.Request) {
	stampProtocol(r, ProtocolOpenAIConversations)
	st, ok := h.store.get(engine.TenantIDFromContext(r.Context()), r.PathValue("id"))
	if !ok {
		writeConversationNotFound(w, r.PathValue("id"))
		return
	}
	if !st.deleteItem(r.PathValue("item_id")) {
		writeError(w, http.StatusNotFound, "invalid_request_error",
			fmt.Sprintf("No such item: '%s'", r.PathValue("item_id")))
		return
	}
	writeJSON(w, http.StatusOK, st.wire())
}

// --- helpers ---

// itemListEnvelope wraps items in the standard OpenAI list shape.
func itemListEnvelope(items []conversationItem, hasMore bool) map[string]any {
	resp := map[string]any{
		"object":   "list",
		"data":     items,
		"has_more": hasMore,
	}
	if len(items) > 0 {
		resp["first_id"] = items[0].ID
		resp["last_id"] = items[len(items)-1].ID
	}
	return resp
}

// reverseItems reverses a slice in place (the store hands back a copy, so this
// never mutates stored state).
func reverseItems(items []conversationItem) {
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
}

// itemsAfter returns the items following the one whose id == afterID, in the
// given order. An unknown cursor is a lenient no-op (returns all).
func itemsAfter(items []conversationItem, afterID string) []conversationItem {
	for i, it := range items {
		if it.ID == afterID {
			return items[i+1:]
		}
	}
	return items
}

// parseListLimit parses the `limit` query param, defaulting and clamping to the
// real API's 1..100 range.
func parseListLimit(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return def
	}
	if n > 100 {
		return 100
	}
	return n
}

// normalizeItem fills the id/object/type/status defaults the read shape needs.
func normalizeItem(it conversationItem) conversationItem {
	if it.Type == "" {
		it.Type = "message"
	}
	if it.ID == "" {
		it.ID = itemIDPrefix(it.Type) + generateID()
	}
	it.Object = "conversation.item"
	if it.CreatedAt == 0 {
		it.CreatedAt = time.Now().Unix()
	}
	if it.Type == "message" && it.Role == "" {
		it.Role = "user"
	}
	if it.Status == "" {
		it.Status = "completed"
	}
	return it
}

func itemIDPrefix(itemType string) string {
	switch itemType {
	case "function_call":
		return "fc_"
	case "function_call_output":
		return "fco_"
	default:
		return "msg_"
	}
}

// conversationItemsToMessages flattens stored items into engine messages via the
// shared responsesItemToMessage mapping (responses.go), so a replayed
// conversation produces the exact same history as the same items sent inline to
// /v1/responses (review finding X-001 — single source of truth for the mapping).
func conversationItemsToMessages(items []conversationItem) []engine.RequestMessage {
	msgs := make([]engine.RequestMessage, 0, len(items))
	for _, it := range items {
		if m, ok := responsesItemToMessage(it.Type, it.Role, it.Content, it.Output, it.Name, it.Arguments, it.CallID); ok {
			msgs = append(msgs, m)
		}
	}
	return msgs
}

// messageItem / outputItems build conversationItems from a Responses turn so it
// can be appended to the conversation when store != false.
func userMessageItem(role, content string) conversationItem {
	c, _ := json.Marshal(content)
	return normalizeItem(conversationItem{Type: "message", Role: role, Content: c})
}

func assistantItemsFromResponse(resp *engine.Response) []conversationItem {
	out := make([]conversationItem, 0, 1+len(resp.ToolCalls))
	if resp.Content != "" {
		out = append(out, userMessageItem("assistant", resp.Content))
	}
	for i, tc := range resp.ToolCalls {
		args := tc.ArgumentsJSON() // raw verbatim or structured, nil → "{}" (R9-6)
		item := conversationItem{
			Type:      "function_call",
			Name:      tc.Name,
			Arguments: args,
		}
		// Persist the emitted call_id (round-11) so replayed conversation
		// items carry the round-trip id material.
		if i < len(resp.ToolResults) {
			item.CallID = resp.ToolResults[i].ID
		}
		out = append(out, normalizeItem(item))
	}
	return out
}

func writeConversationNotFound(w http.ResponseWriter, id string) {
	writeError(w, http.StatusNotFound, "invalid_request_error", fmt.Sprintf("Conversation with id '%s' not found.", id))
}

// resolveConversationID extracts the conversation id from the Responses
// `conversation` param, which may be a bare id string or an object {"id": ...}.
// An empty/absent value returns "" (no conversation referenced).
func resolveConversationID(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var obj struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.ID != "" {
		return obj.ID, nil
	}
	return "", fmt.Errorf("conversation must be a conversation id string or an object with an 'id'")
}

// decodeOptionalJSONBody is decodeJSONBody for the create/update routes, where
// an empty (or all-whitespace) body means "no fields supplied": it leaves v
// untouched and returns nil. Matching json's "unexpected end of JSON input"
// error instead also swallowed TRUNCATED bodies such as `{"items":[`, which
// fail with the same message, so they 200'd instead of 400.
func decodeOptionalJSONBody(r *http.Request, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxDecodeBodyBytes))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	return json.Unmarshal(body, v)
}

// writeConversationDecodeError reports a body decode failure: 413 for an
// oversized body, as every other route does, else 400. The update and
// create-items routes used to answer an oversized body with 400 (review E-21).
func writeConversationDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("invalid JSON: %s", err))
}
