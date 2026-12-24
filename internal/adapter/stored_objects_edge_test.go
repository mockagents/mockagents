package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/retention"
	"github.com/mockagents/mockagents/internal/types"
)

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m), rec.Body.String())
	return m
}

// --- OpenAI batches ---

func TestBatch_CreateValidation(t *testing.T) {
	rig := newBatchTestRig()
	in := rig.uploadInput(t, "", chatLine("a", "hi"))
	h := mountRoutes(rig.batches.Routes())
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"malformed":       {`{`, 400},
		"no input file":   {`{"endpoint":"/v1/chat/completions"}`, 400},
		"no endpoint":     {`{"input_file_id":"` + in + `"}`, 400},
		"bad endpoint":    {`{"input_file_id":"` + in + `","endpoint":"/v1/other"}`, 400},
		"unknown file":    {`{"input_file_id":"file-x","endpoint":"/v1/chat/completions"}`, 404},
		"oversized body":  {`{"input_file_id":"` + strings.Repeat("x", maxDecodeBodyBytes) + `"}`, 413},
		"defaults window": {`{"input_file_id":"` + in + `","endpoint":"/v1/chat/completions"}`, 200},
	} {
		rec := call(h, "", "POST", "/v1/batches", tc.body)
		assert.Equal(t, tc.want, rec.Code, "%s: %.200s", name, rec.Body.String())
		if tc.want == 200 {
			assert.Equal(t, "24h", decodeMap(t, rec)["completion_window"])
		}
	}
	assert.Len(t, rig.batches.store.list(""), 1, "rejected creates must leave nothing behind")
}

func TestBatch_PerLineRejectionReasons(t *testing.T) {
	rig := newBatchTestRig()
	in := rig.uploadInput(t, "",
		chatLine("ok", "hi"),
		`{"method":"POST","url":"/v1/chat/completions","body":{}}`,
		`{"custom_id":"get","method":"GET","url":"/v1/chat/completions","body":{}}`,
		`{"custom_id":"nobody","method":"POST","url":"/v1/chat/completions"}`,
		`{"custom_id":"`+strings.Repeat("c", maxBatchCustomIDBytes+1)+`","method":"POST","url":"/v1/chat/completions","body":{}}`,
		`not json`,
	)
	rec := rig.create(t, "", in, "/v1/chat/completions", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	b := decodeBatch(t, rec)
	assert.Equal(t, BatchRequestCounts{Total: 6, Completed: 1, Failed: 5}, b.RequestCounts)
	require.NotNil(t, b.ErrorFileID)
	got := map[string]string{}
	for _, l := range rig.downloadFileLines(t, "", *b.ErrorFileID) {
		got[l.Error.Message] = l.CustomID
	}
	assert.Equal(t, map[string]string{
		"missing custom_id":        "",
		"method must be POST":      "get",
		"request body is required": "nobody",
		fmt.Sprintf("custom_id exceeds the limit of %d bytes", maxBatchCustomIDBytes): "", // not echoed back
		"line is not valid JSON": "",
	}, got)
}

func TestBatch_TooManyRequestsFailsWholeBatch(t *testing.T) {
	h := NewBatchesHandler(newFileStore(), nil)
	_, _, _, err := h.process(context.Background(), "", "/v1/embeddings", bytes.Repeat([]byte("{}\n"), maxBatchRequests+1))
	assert.ErrorContains(t, err, "exceeds the limit")
}

func TestBatch_CancelUnknownAndTerminal(t *testing.T) {
	rig := newBatchTestRig()
	h := mountRoutes(rig.batches.Routes())
	assert.Equal(t, 404, call(h, "", "POST", "/v1/batches/nope/cancel", "").Code)

	in := rig.uploadInput(t, "tenant-a", chatLine("a", "hi"))
	done := decodeBatch(t, rig.create(t, "tenant-a", in, "/v1/chat/completions", nil))
	path := "/v1/batches/" + done.ID + "/cancel"
	assert.Equal(t, 409, call(h, "tenant-a", "POST", path, "").Code)
	assert.Equal(t, 404, call(h, "tenant-b", "POST", path, "").Code, "another tenant's batch is invisible")
}

func TestBatch_CanceledClientStopsProcessing(t *testing.T) {
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	stub := func(w http.ResponseWriter, _ *http.Request) {
		calls++
		cancel() // client disconnects while the first line is running
		w.WriteHeader(200)
	}
	files := newFileStore()
	input := newGeneratedFile("batch", "in.jsonl", []byte(chatLine("a", "1")+"\n"+chatLine("b", "2")))
	require.NoError(t, files.put("", input))
	batches := NewBatchesHandler(files, map[string]http.HandlerFunc{"/v1/chat/completions": stub})
	body := `{"input_file_id":"` + input.ID + `","endpoint":"/v1/chat/completions"}`
	rec := httptest.NewRecorder()
	batches.HandleCreate(rec, httptest.NewRequest("POST", "/v1/batches", strings.NewReader(body)).WithContext(ctx))
	assert.Equal(t, http.StatusRequestTimeout, rec.Code)
	assert.Equal(t, 1, calls)
	assert.Empty(t, batches.store.list(""))

	params := json.RawMessage(`{}`)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	calls = 0
	msg := NewAnthropicBatchesHandler(stub)
	b, _ := json.Marshal(createAnthropicBatchRequest{Requests: []anthropicBatchRequestItem{batchItem("a", params), batchItem("b", params)}})
	rec = httptest.NewRecorder()
	msg.HandleCreate(rec, httptest.NewRequest("POST", "/v1/messages/batches", bytes.NewReader(b)).WithContext(ctx))
	assert.Equal(t, http.StatusRequestTimeout, rec.Code)
	assert.Equal(t, 1, calls)
	assert.Empty(t, msg.store.list(""))
}

func TestBatch_EmptyAndOversizedEndpointResponses(t *testing.T) {
	line := []byte(chatLine("a", "1"))
	run := func(stub http.HandlerFunc) ([]byte, error) {
		h := NewBatchesHandler(newFileStore(), map[string]http.HandlerFunc{"/v1/chat/completions": stub})
		out, _, _, err := h.process(context.Background(), "", "/v1/chat/completions", line)
		return out, err
	}
	out, err := run(func(http.ResponseWriter, *http.Request) {})
	require.NoError(t, err)
	assert.Contains(t, string(out), `"status_code":200`)
	assert.Contains(t, string(out), `"body":null`)

	huge := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, maxBatchResultBytes+1)) }
	_, err = run(huge)
	assert.ErrorIs(t, err, retention.ErrBudgetExceeded)

	// Individually acceptable results still may not exceed the total.
	half := []byte(`"` + strings.Repeat("x", maxBatchResultBytes/2) + `"`)
	h := NewAnthropicBatchesHandler(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(half) })
	items := []anthropicBatchRequestItem{batchItem("a", json.RawMessage(`{}`)), batchItem("b", json.RawMessage(`{}`))}
	_, _, _, err = h.process(context.Background(), "", items)
	assert.ErrorIs(t, err, retention.ErrBudgetExceeded)

	body, _ := json.Marshal(createAnthropicBatchRequest{Requests: items})
	rec := call(mountRoutes(h.Routes()), "", "POST", "/v1/messages/batches", string(body))
	assert.Equal(t, http.StatusInsufficientStorage, rec.Code)
	assert.Equal(t, "error", decodeMap(t, rec)["type"], "Anthropic clients get the Anthropic envelope")
}

func TestBatchStores_EvictOldestAndListNewestFirst(t *testing.T) {
	h := NewBatchesHandler(newFileStore(), nil)
	a := newAnthropicBatchStore()
	base := time.Now()
	for i := range maxBatchesPerTenant + 2 {
		id := fmt.Sprintf("b%04d", i)
		require.NoError(t, h.commitCreate("t", &batchState{base: Batch{ID: id, CreatedAt: int64(i)}}, nil, nil))
		require.NoError(t, a.put("t", &anthropicBatchState{base: AnthropicBatch{ID: id}, createdAt: base.Add(time.Duration(i) * time.Second)}))
	}
	last := fmt.Sprintf("b%04d", maxBatchesPerTenant+1)
	list := h.store.list("t")
	require.Len(t, list, maxBatchesPerTenant)
	assert.Equal(t, last, list[0].base.ID)
	_, ok := h.store.get("t", "b0000")
	assert.False(t, ok)

	alist := a.list("t")
	require.Len(t, alist, maxAnthropicBatchesPerTenant)
	assert.Equal(t, last, alist[0].base.ID)
	_, ok = a.get("t", "b0001")
	assert.False(t, ok)

	// Replacing a stored id must not evict anyone.
	require.NoError(t, a.put("t", &anthropicBatchState{base: AnthropicBatch{ID: last}, createdAt: base}))
	_, ok = a.get("t", "b0002")
	assert.True(t, ok)
}

func TestBatchCreate_InFlightBudgetIs507(t *testing.T) {
	limits := retention.DefaultLimits()
	limits.Bytes = 1 << 20 // below one batch's processing allowance
	files := newFileStore(retention.NewBudget(limits))
	input := newGeneratedFile("batch", "in.jsonl", []byte(chatLine("a", "1")))
	require.NoError(t, files.put("", input))
	h := NewBatchesHandler(files, map[string]http.HandlerFunc{"/v1/chat/completions": func(http.ResponseWriter, *http.Request) {
		t.Error("work started without a reservation")
	}})
	rec := httptest.NewRecorder()
	h.HandleCreate(rec, httptest.NewRequest("POST", "/v1/batches",
		strings.NewReader(`{"input_file_id":"`+input.ID+`","endpoint":"/v1/chat/completions"}`)))
	assert.Equal(t, http.StatusInsufficientStorage, rec.Code, rec.Body.String())
}

// --- Anthropic message batches ---

func TestAnthropicBatch_UnknownIDs(t *testing.T) {
	rig := newAnthropicBatchTestRig()
	h := mountRoutes(rig.batches.Routes())
	b := decodeAnthropicBatch(t, rig.create(t, "tenant-a", nil, batchItem("a", msgParams("hi"))))
	for _, tc := range []struct{ method, suffix string }{
		{"GET", ""}, {"DELETE", ""}, {"POST", "/cancel"}, {"GET", "/results"},
	} {
		for _, id := range []string{"nope", b.ID} { // b belongs to tenant-a
			rec := call(h, "tenant-b", tc.method, "/v1/messages/batches/"+id+tc.suffix, "")
			assert.Equal(t, 404, rec.Code, "%s %s", tc.method, tc.suffix)
			assert.Contains(t, rec.Body.String(), "not_found_error")
		}
	}
	assert.Equal(t, 200, call(h, "tenant-a", "GET", "/v1/messages/batches/"+b.ID, "").Code)
	assert.False(t, rig.batches.store.delete("tenant-b", b.ID))
}

func TestAnthropicBatch_ResultsURLFollowsForwardedScheme(t *testing.T) {
	r := httptest.NewRequest("POST", "https://mock.test/v1/messages/batches", nil)
	assert.Equal(t, "https://mock.test/v1/messages/batches/b/results", batchResultsURL(r, "b"))
	r = httptest.NewRequest("POST", "http://mock.test/v1/messages/batches", nil)
	assert.Equal(t, "http://mock.test/v1/messages/batches/b/results", batchResultsURL(r, "b"))
	r.Header.Set("X-Forwarded-Proto", "https")
	assert.Equal(t, "https://mock.test/v1/messages/batches/b/results", batchResultsURL(r, "b"))
}

func TestAnthropicBatch_RequestCountLimit(t *testing.T) {
	reason, ok := validateAnthropicBatch(make([]anthropicBatchRequestItem, maxAnthropicBatchRequests+1))
	assert.False(t, ok)
	assert.Contains(t, reason, "exceeds the limit")
}

// --- conversations ---

func TestConversation_UnknownResourcesAre404(t *testing.T) {
	rig := newConvRig()
	h := mountRoutes(rig.conv.Routes())
	c := rig.create(t, "tenant-a", `{"items":[{"type":"message","role":"user","content":"secret"}]}`)
	for _, id := range []string{"conv_nope", c.ID} { // c belongs to tenant-a
		for _, tc := range []struct{ method, suffix, body string }{
			{"GET", "", ""}, {"POST", "", `{"metadata":{}}`}, {"DELETE", "", ""}, {"GET", "/items", ""},
			{"POST", "/items", `{"items":[{"content":"x"}]}`}, {"GET", "/items/i", ""}, {"DELETE", "/items/i", ""},
		} {
			rec := call(h, "tenant-b", tc.method, "/v1/conversations/"+id+tc.suffix, tc.body)
			assert.Equal(t, 404, rec.Code, "%s %s", tc.method, tc.suffix)
		}
	}
	path := "/v1/conversations/" + c.ID + "/items"
	assert.Equal(t, 404, call(h, "tenant-a", "GET", path+"/missing", "").Code)
	assert.Equal(t, 404, call(h, "tenant-a", "DELETE", path+"/missing", "").Code)
	assert.Equal(t, 400, call(h, "tenant-a", "POST", path, `{"items":[]}`).Code)
	assert.Len(t, rig.listItems(t, "tenant-a", c.ID), 1)
}

func TestConversation_ItemDefaultsAndPaging(t *testing.T) {
	rig := newConvRig()
	h := mountRoutes(rig.conv.Routes())
	c := rig.create(t, "", `{"items":[{"content":"a"},{"type":"function_call","name":"f","arguments":"{}"},{"type":"function_call_output","output":"1"}]}`)
	items := rig.listItems(t, "", c.ID)
	require.Len(t, items, 3)
	assert.Equal(t, "message", items[0]["type"])
	assert.Equal(t, "user", items[0]["role"])
	for i, prefix := range []string{"msg_", "fc_", "fco_"} {
		assert.True(t, strings.HasPrefix(items[i]["id"].(string), prefix), "%v", items[i]["id"])
		assert.Equal(t, "completed", items[i]["status"])
	}
	path := "/v1/conversations/" + c.ID + "/items"
	page := decodeMap(t, call(h, "", "GET", path+"?after=unknown&limit=2", ""))
	assert.Len(t, page["data"], 2)
	assert.Equal(t, true, page["has_more"])
	for s, want := range map[string]int{"": 20, "x": 20, "0": 20, "-1": 20, "7": 7, "101": 100} {
		assert.Equal(t, want, parseListLimit(s, 20), "limit=%q", s)
	}
}

func TestConversationStore_EvictsOldest(t *testing.T) {
	store := newConversationStore()
	h := mountRoutes(NewConversationsHandler(store).Routes())
	create := func() string {
		rec := call(h, "t", "POST", "/v1/conversations", `{"items":[{"content":"x"}]}`)
		require.Equal(t, 200, rec.Code)
		return decodeMap(t, rec)["id"].(string)
	}
	first := create()
	stale, ok := store.get("t", first)
	require.True(t, ok)
	for len(store.order["t"]) < maxConversationsPerTenant {
		create()
	}
	newest := create()
	assert.Equal(t, 404, call(h, "t", "GET", "/v1/conversations/"+first, "").Code)
	assert.Equal(t, 200, call(h, "t", "GET", "/v1/conversations/"+newest, "").Code)
	assert.Len(t, store.m["t"], maxConversationsPerTenant)
	assert.False(t, stale.active, "a handler still holding the evicted conversation must see it is gone")
}

func TestConversation_CreateAndUpdateBudgetIs507(t *testing.T) {
	limits := retention.DefaultLimits()
	limits.Bytes = 2_048
	store := newConversationStore(retention.NewBudget(limits))
	h := mountRoutes(NewConversationsHandler(store).Routes())
	big := strings.Repeat("x", 4_000)
	assert.Equal(t, 507, call(h, "", "POST", "/v1/conversations", `{"items":[{"content":"`+big+`"}]}`).Code)
	rec := call(h, "", "POST", "/v1/conversations", `{"metadata":{"k":"v"}}`)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	id := decodeMap(t, rec)["id"].(string)
	assert.Equal(t, 507, call(h, "", "POST", "/v1/conversations/"+id, `{"metadata":{"k":"`+big+`"}}`).Code)
	st, ok := store.get("", id)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"k": "v"}, st.wire().Metadata, "a refused update must leave the old value")
}

func TestAssistantItemsFromResponse_ToolCalls(t *testing.T) {
	items := assistantItemsFromResponse(&engine.Response{
		Content:     "checking",
		ToolCalls:   []types.ToolCallSpec{{Name: "f", Arguments: map[string]any{"a": 1}}, {Name: "g"}},
		ToolResults: []engine.ToolCallResult{{ID: "call_1"}},
	})
	require.Len(t, items, 3)
	assert.Equal(t, "assistant", items[0].Role)
	assert.Equal(t, "call_1", items[1].CallID)
	assert.JSONEq(t, `{"a":1}`, items[1].Arguments)
	assert.Empty(t, items[2].CallID)
	assert.JSONEq(t, `{}`, items[2].Arguments)
}

func TestResolveConversationID(t *testing.T) {
	for raw, want := range map[string]string{``: "", `"c1"`: "c1", `{"id":"c2"}`: "c2"} {
		got, err := resolveConversationID(json.RawMessage(raw))
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	for _, raw := range []string{`{}`, `7`, `[]`} {
		_, err := resolveConversationID(json.RawMessage(raw))
		assert.Error(t, err, raw)
	}
}

// --- files ---

func TestFiles_BadUploadsAndContent(t *testing.T) {
	fh := NewFilesHandler(newFileStore())
	h := mountRoutes(fh.Routes())
	assert.Equal(t, 400, call(h, "", "POST", "/v1/files", "not multipart").Code)
	assert.Equal(t, 404, call(h, "", "GET", "/v1/files/nope/content", "").Code)

	f := decodeFile(t, uploadFile(t, fh, "a.txt", "batch", []byte("data"), true))
	assert.Equal(t, "data", call(h, "", "GET", "/v1/files/"+f.ID+"/content", "").Body.String())
	assert.Equal(t, 404, call(h, "other", "GET", "/v1/files/"+f.ID+"/content", "").Code)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	require.NoError(t, mw.WriteField("purpose", "batch"))
	_, _ = mw.CreateFormFile("file", "cut.txt")
	req := httptest.NewRequest("POST", "/v1/files", &body) // closing boundary never sent
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, 400, rec.Code, "a truncated upload must not be stored")
	assert.Len(t, fh.store.list(""), 1)
}

// --- search ---

func TestTavily_InvalidRequestsAndFilters(t *testing.T) {
	h, err := NewTavilySearchHandler([]types.SearchScenario{{Name: "all", Match: types.SearchMatch{Default: true},
		Response: types.SearchResponse{Results: []types.SearchResult{
			{Title: "keep", URL: "https://docs.example.com/a", PublishedDate: "2026-01-10"},
			{Title: "excluded", URL: "https://spam.example.com/b", PublishedDate: "2026-01-10"},
			{Title: "undated", URL: "https://docs.example.com/c"},
			{Title: "no-host", URL: "not a url", PublishedDate: "2026-01-10"},
		}}}})
	require.NoError(t, err)
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.Search(rec, httptest.NewRequest("POST", "/search", strings.NewReader(body)))
		return rec
	}
	many, _ := json.Marshal(make([]string, 301))
	for _, body := range []string{
		`{"query":"  "}`, `{"query":"q","max_results":21}`, `{"query":"q","max_results":-1}`,
		`{"query":"q","search_depth":"deepest"}`, `{"query":"q","include_domains":` + string(many) + `}`,
		`{"query":"q","exclude_domains":` + string(many) + `}`, `{"query":"q","end_date":"01/02/2026"}`,
	} {
		rec := post(body)
		assert.Equal(t, 400, rec.Code, "%.80s", body)
		assert.Contains(t, rec.Body.String(), `"detail"`)
	}
	got := post(`{"query":"q","exclude_domains":["spam.example.com"],"start_date":"2026-01-01"}`)
	require.Equal(t, 200, got.Code)
	for title, want := range map[string]bool{"keep": true, "excluded": false, "undated": false, "no-host": false} {
		assert.Equal(t, want, strings.Contains(got.Body.String(), `"`+title+`"`), title)
	}
}

// --- strict-mode error rendering ---

func TestStrictErrors_ProviderWording(t *testing.T) {
	missing := &engine.StrictToolError{Kind: "unknown", Check: "ids"}
	noTool := &engine.StrictToolError{Kind: "unknown_tool", Check: "tool_choice", UnknownID: "f"}
	unanswered := &engine.StrictToolError{Kind: "unanswered", Check: "ids", UnansweredIDs: []string{"c1", "c2"}}
	other := &engine.StrictToolError{Kind: "other", Message: "engine text"}
	openai := writeOpenAIStrictError
	anthropic := func(w http.ResponseWriter, se *engine.StrictToolError) { writeAnthropicStrictError(w, se, 0) }
	for _, tc := range []struct {
		name  string
		write func(http.ResponseWriter, *engine.StrictToolError)
		in    *engine.StrictToolError
		want  string
	}{
		{"openai single id", openai, &engine.StrictToolError{Kind: "unknown", UnknownID: "c9"}, "response messages: c9"},
		{"openai fallback", openai, other, "engine text"},
		{"responses missing id", writeResponsesStrictError, missing, "call_id (missing)"},
		{"responses unanswered", writeResponsesStrictError, unanswered, "No tool output found for function call c1, c2."},
		{"responses tool choice", writeResponsesStrictError, noTool, "Tool choice 'f' not found"},
		{"responses fallback", writeResponsesStrictError, other, "engine text"},
		{"anthropic missing id", anthropic, missing, "blocks: (missing)"},
		{"anthropic unanswered", anthropic, unanswered, "immediately after: c1, c2"},
		{"anthropic tool choice", anthropic, noTool, "tool name `f` not found"},
		{"anthropic fallback", anthropic, other, "engine text"},
		{"gemini tool choice", writeGeminiStrictError, noTool, "function f not declared"},
		{"gemini fallback", writeGeminiStrictError, other, "engine text"},
	} {
		rec := httptest.NewRecorder()
		tc.write(rec, tc.in)
		assert.Equal(t, 400, rec.Code, tc.name)
		assert.Contains(t, rec.Body.String(), tc.want, tc.name)
	}
}

func TestBoundedHeaderValue_CutsOnRuneBoundary(t *testing.T) {
	assert.Equal(t, "short", boundedHeaderValue("short"))
	v := strings.Repeat("a", maxStrictViolationHeader-1) + "é" + "tail"
	got := boundedHeaderValue(v)
	assert.True(t, strings.HasPrefix(got, strings.Repeat("a", maxStrictViolationHeader-1)+"…"), "must not split é")
	assert.Contains(t, got, "(+6 bytes truncated)")
}
