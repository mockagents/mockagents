package recording

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func proxyTo(t *testing.T, upstream string, c *Cassette) *Proxy {
	t.Helper()
	p, err := NewProxy(upstream, c)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProxy_UnreachableUpstreamIs502AndUnrecorded(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	c := New("")
	rec := httptest.NewRecorder()
	proxyTo(t, dead.URL, c).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader("{}")))
	if rec.Code != 502 || c.Len() != 0 {
		t.Errorf("status %d, %d recorded", rec.Code, c.Len())
	}
}

func TestProxy_OversizedChunkedResponseIs502(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush() // no Content-Length: only reading reveals the size
		chunk := bytes.Repeat([]byte("x"), 1<<20)
		for range MaxRecordedResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer up.Close()
	c := New("")
	rec := httptest.NewRecorder()
	proxyTo(t, up.URL, c).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader("{}")))
	if rec.Code != 502 || c.Len() != 0 {
		t.Errorf("status %d, %d recorded", rec.Code, c.Len())
	}
}

// The client must get its answer even when it could not be saved, and must be
// able to tell.
func TestProxy_ReportsCassetteWriteFailure(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Connection", "X-Hop")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer up.Close()
	c := New(filepath.Join(t.TempDir(), "missing", "c.jsonl"))
	rec := httptest.NewRecorder()
	proxyTo(t, up.URL, c).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader("{}")))
	if rec.Code != 200 || rec.Body.String() != `{"ok":true}` {
		t.Errorf("client got %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("X-Mockagents-Record-Error") == "" {
		t.Error("write failure not reported")
	}
	if rec.Header().Get("Connection") != "" {
		t.Error("hop-by-hop header forwarded")
	}
}

func TestHandlers_UnreadableRequestBodyIs400(t *testing.T) {
	for name, h := range map[string]http.Handler{"proxy": proxyTo(t, "http://127.0.0.1:1", New("")), "replay": NewReplay(New(""))} {
		req := httptest.NewRequest("POST", "/v1/messages", iotest.ErrReader(errors.New("reset")))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Errorf("%s: %d, want 400", name, rec.Code)
		}
	}
	if b, err := DrainBody(&http.Request{}); b != nil || err != nil {
		t.Errorf("no body: %q %v", b, err)
	}
}

func replayOne(t *testing.T, it *Interaction, preserve bool, ctx context.Context) (*httptest.ResponseRecorder, time.Duration) {
	t.Helper()
	it.Method, it.Path = "POST", "/v1/messages"
	c := New("")
	if err := c.Append(it); err != nil {
		t.Fatal(err)
	}
	rp := &Replay{Cassette: c, PreserveStreamDelays: preserve}
	rec := httptest.NewRecorder()
	start := time.Now()
	rp.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", nil).WithContext(ctx))
	return rec, time.Since(start)
}

func TestReplay_StreamPacing(t *testing.T) {
	stream := func(delay int64) *Interaction {
		return &Interaction{Streaming: true, StreamEvents: []StreamEvent{{Data: "data: a\n\n"}, {DelayMs: delay, Data: "data: b\n\n"}}}
	}
	rec, took := replayOne(t, stream(80), true, context.Background())
	if took < 80*time.Millisecond || !strings.HasSuffix(rec.Body.String(), "data: b\n\n") {
		t.Errorf("preserved pacing took %v: %q", took, rec.Body)
	}
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Errorf("defaults: %d %v", rec.Code, rec.Header())
	}
	if rec, took := replayOne(t, stream(60_000), false, context.Background()); took > 10*time.Second || !strings.Contains(rec.Body.String(), "data: b") {
		t.Errorf("without preservation the stream must not wait (%v)", took)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if rec, took := replayOne(t, stream(60_000), true, ctx); took > 10*time.Second || strings.Contains(rec.Body.String(), "data: b") {
		t.Errorf("cancelled replay ran on for %v: %q", took, rec.Body)
	}
	if rec, _ := replayOne(t, &Interaction{ResponseBody: json.RawMessage(`{}`)}, false, context.Background()); rec.Code != 200 {
		t.Errorf("a recording without a status replays as %d", rec.Code)
	}
}

func TestDecodeBody_FallsBackToStoredBytes(t *testing.T) {
	for _, tc := range []struct{ raw, enc string }{
		{`{"not":"a string"}`, BodyEncodingText}, {`"***"`, BodyEncodingBase64}, {`{"a":1}`, "rot13"},
	} {
		if got := DecodeBody(json.RawMessage(tc.raw), tc.enc); string(got) != tc.raw {
			t.Errorf("%s as %q → %s", tc.raw, tc.enc, got)
		}
	}
}

func TestLoad_Failures(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	huge := write("huge", "")
	if err := os.Truncate(huge, MaxCassetteBytes+1); err != nil { // sparse
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"directory":            dir,
		"unopenable path":      filepath.Join(dir, "a\x00b"), // refused on every platform, and not as "does not exist"
		"corrupt middle line":  write("mid", `{"hash":"a"}`+"\n{torn\n"+`{"hash":"b"}`+"\n"),
		"over the byte limit":  huge,
		"line over the buffer": write("line", strings.Repeat("x", MaxCassetteLine+1)),
	} {
		if _, err := Load(path); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	c, err := Load(write("empty", ""))
	if err != nil || c.Len() != 0 {
		t.Fatalf("empty file: %v", err)
	}
	if err := c.Append(testInteraction(1)); err != nil || countLines(t, c.Path) != 1 {
		t.Errorf("append to an empty file: %v", err)
	}
}

func TestLoad_InteractionLimit(t *testing.T) {
	line := `{"hash":"h"}` + "\n"
	path := filepath.Join(t.TempDir(), "c.jsonl")
	put := func(tail string) {
		if err := os.WriteFile(path, []byte(strings.Repeat(line, MaxCassetteInteractions)+tail), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(line)
	if _, err := Load(path); err == nil {
		t.Error("one interaction over the limit was loaded")
	}
	put("{torn")
	c, err := Load(path)
	if err != nil || c.Len() != MaxCassetteInteractions {
		t.Fatalf("a torn tail on a full cassette must not cost the recording: %v", err)
	}
	if c.Append(testInteraction(1)) == nil || c.AppendAll([]*Interaction{testInteraction(1)}) == nil {
		t.Error("append past the interaction limit accepted")
	}
	if New("").AppendAll(make([]*Interaction, MaxCassetteInteractions+1)) == nil {
		t.Error("oversized batch accepted")
	}
}

func TestAppend_ByteLimitAndUnencodable(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "c.jsonl"))
	c.sizeBytes = MaxCassetteBytes
	if c.Append(testInteraction(1)) == nil || c.AppendAll([]*Interaction{testInteraction(1)}) == nil {
		t.Error("append past the byte limit accepted")
	}
	if c.Len() != 0 {
		t.Errorf("%d rejected interactions kept", c.Len())
	}
	c = New(filepath.Join(t.TempDir(), "c.jsonl"))
	bad := testInteraction(1)
	bad.ResponseBody = json.RawMessage(`{broken`)
	if err := c.AppendAll([]*Interaction{bad, testInteraction(2)}); err != nil {
		t.Fatal(err)
	}
	if c.Len() != 1 || countLines(t, c.Path) != 1 {
		t.Errorf("kept %d in memory, %d on disk; want the one good interaction", c.Len(), countLines(t, c.Path))
	}
	big := testInteraction(3)
	big.ResponseBody = json.RawMessage(`"` + strings.Repeat("x", MaxCassetteLine) + `"`)
	if err := c.AppendAll([]*Interaction{testInteraction(4), big}); err == nil || c.Len() != 1 {
		t.Errorf("a batch with an oversized record must be refused whole: %v, %d kept", err, c.Len())
	}
	if c.Lookup("nope") != nil {
		t.Error("lookup miss returned an interaction")
	}
}

func TestHashPath(t *testing.T) {
	for in, want := range map[string]string{
		"/v1/x":                       "/v1/x",
		"/v1/x?key=secret":            "/v1/x",
		"/v1/x?b=2&a=1&Token=secret":  "/v1/x?a=1&b=2",
		"/v1/x?tag=b&tag=a&api_key=s": "/v1/x?tag=a&tag=b",
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := HashPath(u); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
	if HashPath(nil) != "" {
		t.Error("nil URL")
	}
}

func TestSingleJoin(t *testing.T) {
	for _, tc := range [][3]string{{"", "/a", "/a"}, {"/base", "", "/base"}, {"/base/", "/a", "/base/a"}, {"/base", "a", "/base/a"}} {
		if got := singleJoin(tc[0], tc[1]); got != tc[2] {
			t.Errorf("join(%q, %q) = %q", tc[0], tc[1], got)
		}
	}
}

func vcrDoc(uri, reqBody, respBody string) string {
	return "interactions:\n- request:\n    method: post\n    uri: " + uri + "\n    body: " + reqBody +
		"\n  response:\n    body: " + respBody + "\n"
}

func TestVCRImport_DocumentShape(t *testing.T) {
	for name, tc := range map[string]struct {
		in      string
		wantErr string
	}{
		"list root":              {"- 1\n", "root must be a mapping"},
		"interactions not a seq": {"interactions: 5\n", "must be a sequence"},
		"interaction not a map":  {"interactions: [5]\n", "parsing vcr cassette"},
		"null root":              {"null\n", ""},
		"null interactions":      {"version: 1\ninteractions:\n", ""},
	} {
		its, res, err := ImportVCR(strings.NewReader(tc.in), ImportVCROpts{})
		if tc.wantErr == "" {
			if err != nil || len(its) != 0 || res.Imported != 0 {
				t.Errorf("%s: %d, %v", name, len(its), err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := ImportVCR(strings.NewReader("interactions: ["+strings.Repeat("~,", MaxCassetteInteractions)+"~]"), ImportVCROpts{}); err == nil {
		t.Error("too many interactions accepted")
	}
	if _, _, err := ImportVCR(iotest.ErrReader(errors.New("disk")), ImportVCROpts{}); err == nil {
		t.Error("read error swallowed")
	}
}

func TestVCRImport_AnchorsAreFollowed(t *testing.T) {
	in := `
all: &all
- request: {method: POST, uri: https://h/v1/messages, body: &b '{"a":1}'}
  response: {body: {string: &s '{"ok":true}'}}
- request: {method: POST, uri: https://h/v1/messages, body: *b}
  response: {body: {string: *s}}
interactions: *all
`
	its, _, err := ImportVCR(strings.NewReader(in), ImportVCROpts{})
	if err != nil || len(its) != 2 {
		t.Fatalf("%d imported, %v", len(its), err)
	}
	if string(its[1].RequestBody) != `{"a":1}` || string(its[1].ResponseBody) != `{"ok":true}` || its[1].ResponseStatus != 200 {
		t.Errorf("aliased interaction = %+v", its[1])
	}
}

func TestVCRImport_BadInteractionsAreSkippedWithAReason(t *testing.T) {
	b64 := func(b []byte) string { return "{base64_string: '" + base64.StdEncoding.EncodeToString(b) + "'}" }
	const ok, good = "https://h/v1/messages", `'{"a":1}'`
	for name, tc := range map[string]struct{ uri, req, resp, reason string }{
		"relative uri":     {"v1/messages", good, good, "bad uri"},
		"unparsable uri":   {`"http://[::1"`, good, good, "bad uri"},
		"bad base64":       {ok, good, "{base64_string: '!!!'}", "base64"},
		"base64 is a list": {ok, "{base64_string: [1]}", good, "not a scalar"},
		"string is a num":  {ok, "{string: 5}", good, "not a scalar"},
		"broken gzip head": {ok, good, b64([]byte{0x1f, 0x8b, 0}), "gzip"},
		"torn gzip body":   {ok, good, b64([]byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 255, 1}), "gunzip"},
		"non-string keys":  {ok, "{[1, 2]: x}", good, "body"},
		"not json at all":  {ok, "{a: .nan}", good, "re-encoding"},
	} {
		// A good neighbour proves one bad entry does not cost the others.
		doc := vcrDoc(tc.uri, tc.req, tc.resp) + strings.TrimPrefix(vcrDoc(ok, good, good), "interactions:\n")
		its, res, err := ImportVCR(strings.NewReader(doc), ImportVCROpts{})
		if err != nil || len(its) != 1 || res.Skipped != 1 {
			t.Errorf("%s: %d imported, %+v, %v", name, len(its), res, err)
			continue
		}
		if !strings.Contains(res.SkipReasons[0], tc.reason) {
			t.Errorf("%s: reason %q", name, res.SkipReasons[0])
		}
	}
}

func TestVCRImport_DecodeBudgetIsShared(t *testing.T) {
	big := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("1"), 64))
	doc := vcrDoc("https://h/v1/messages", `'{"a":1}'`, "{base64_string: '"+big+"'}")
	for name, tc := range map[string]struct {
		doc    string
		budget int64
	}{
		"no budget":      {doc, -1},
		"request only":   {doc, 10},
		"inline mapping": {vcrDoc("https://h/v1/messages", "{model: m}", "{string: ok}"), 20},
		"plain string":   {vcrDoc("https://h/v1/messages", `'{"a":1}'`, "{string: '0123456789'}"), 10},
	} {
		its, res, err := importVCRWithDecodeBudget(strings.NewReader(tc.doc), ImportVCROpts{}, tc.budget)
		if err != nil || len(its) != 0 || res.Skipped != 1 || !strings.Contains(res.SkipReasons[0], "budget") {
			t.Errorf("%s: %d imported, %+v, %v", name, len(its), res, err)
		}
	}
}

func TestOpenAIImport_ReadErrorAndEnvelopePaths(t *testing.T) {
	if _, _, err := ImportOpenAIStored(io.MultiReader(strings.NewReader("{}\n"), iotest.ErrReader(errors.New("disk")))); err == nil {
		t.Error("read error swallowed: a partial import would look complete")
	}
	for req, want := range map[string]string{
		`{"messages":[]}`: "/v1/chat/completions",
		`{"input":"hi"}`:  "/v1/responses",
	} {
		its, _, err := ImportOpenAIStored(strings.NewReader(`{"request":` + req + `,"response":{"id":"r"}}`))
		if err != nil || len(its) != 1 || its[0].Path != want {
			t.Errorf("%s: %+v, %v; want %s", req, its, err, want)
		}
	}
	if _, _, err := ImportOpenAIStored(strings.NewReader(strings.Repeat("\n", MaxCassetteInteractions+1))); err == nil {
		t.Error("line limit not enforced")
	}
}

func TestBoundedImportReader(t *testing.T) {
	r := &boundedImportReader{r: strings.NewReader("abc"), remaining: 3}
	if n, err := r.Read(nil); n != 0 || err != nil {
		t.Errorf("empty read: %d %v", n, err)
	}
	if b, err := io.ReadAll(r); err != nil || string(b) != "abc" {
		t.Errorf("exactly at the limit: %q %v", b, err)
	}
	if _, err := io.ReadAll(&boundedImportReader{r: strings.NewReader("abcd"), remaining: 3}); !errors.Is(err, errImportInputTooLarge) {
		t.Errorf("one byte over: %v", err)
	}
}
