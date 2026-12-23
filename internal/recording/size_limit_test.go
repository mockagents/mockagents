package recording

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type chunkReadCloser struct {
	chunks [][]byte
}

func (r *chunkReadCloser) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	chunk := r.chunks[0]
	n := copy(p, chunk)
	if n == len(chunk) {
		r.chunks = r.chunks[1:]
	} else {
		r.chunks[0] = chunk[n:]
	}
	return n, nil
}

func (*chunkReadCloser) Close() error { return nil }

func TestAppendRejectsOversizedLineBeforeMutation(t *testing.T) {
	cass := New("")
	oversized := &Interaction{
		Method:         http.MethodPost,
		Path:           "/v1/chat/completions",
		ResponseStatus: http.StatusOK,
		ResponseBody:   []byte(`"` + strings.Repeat("x", MaxCassetteLine) + `"`),
	}
	var tooLarge *cassetteLineTooLargeError
	if err := cass.Append(oversized); !errors.As(err, &tooLarge) {
		t.Fatalf("Append error = %v, want serialized-line limit error", err)
	}
	if cass.Len() != 0 {
		t.Fatalf("oversized interaction mutated cassette; len = %d", cass.Len())
	}

	if err := cass.Append(testInteraction(1)); err != nil {
		t.Fatalf("ordinary interaction rejected: %v", err)
	}
	if cass.Len() != 1 {
		t.Fatalf("ordinary interaction was not retained; len = %d", cass.Len())
	}
}

func TestAppendRejectsAggregateBudgetsBeforeMutation(t *testing.T) {
	t.Run("bytes", func(t *testing.T) {
		cass := New("")
		cass.sizeBytes = MaxCassetteBytes
		if err := cass.Append(testInteraction(1)); err == nil {
			t.Fatal("Append succeeded past aggregate byte limit")
		}
		if cass.Len() != 0 {
			t.Fatalf("rejected interaction mutated cassette; len = %d", cass.Len())
		}
	})

	t.Run("count", func(t *testing.T) {
		cass := New("")
		cass.interactions = make([]*Interaction, MaxCassetteInteractions)
		if err := cass.Append(testInteraction(1)); err == nil {
			t.Fatal("Append succeeded past interaction-count limit")
		}
		if cass.Len() != MaxCassetteInteractions {
			t.Fatalf("rejected interaction changed cassette count; len = %d", cass.Len())
		}
	})
}

func TestLoadRejectsOversizedCassetteBeforeScanning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversized.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxCassetteBytes + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("Load error = %v, want aggregate-size rejection", err)
	}
}

func TestBoundedImportReaderRejectsExtraByte(t *testing.T) {
	r := &boundedImportReader{r: strings.NewReader("abcd"), remaining: 3}
	got, err := io.ReadAll(r)
	if string(got) != "abc" {
		t.Fatalf("bounded read = %q, want %q", got, "abc")
	}
	if !errors.Is(err, errImportInputTooLarge) {
		t.Fatalf("bounded read error = %v, want input-size rejection", err)
	}
}

func TestVCRDecodeBudgetSpansAllInteractionBodies(t *testing.T) {
	const decodeBudget = int64(1024)
	firstResponse := []byte(`{"first":true}`)
	largeResponse := []byte(`"` + strings.Repeat("x", 998) + `"`)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(largeResponse); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	yaml := `
interactions:
- request: {method: POST, uri: https://api.openai.com/v1/chat/completions, body: '{"first":1}'}
  response: {status: {code: 200}, body: {base64_string: '` + base64.StdEncoding.EncodeToString(firstResponse) + `'}}
- request: {method: POST, uri: https://api.openai.com/v1/chat/completions, body: {second: 2}}
  response: {status: {code: 200}, body: {base64_string: '` + base64.StdEncoding.EncodeToString(compressed.Bytes()) + `'}}
`
	interactions, res, err := importVCRWithDecodeBudget(strings.NewReader(yaml), ImportVCROpts{}, decodeBudget)
	if err != nil {
		t.Fatalf("shared-budget import hard-failed: %v", err)
	}
	if len(interactions) != 1 || res.Imported != 1 || res.Skipped != 1 {
		t.Fatalf("shared budget result: interactions=%d result=%+v", len(interactions), res)
	}
	if len(res.SkipReasons) != 1 || !strings.Contains(res.SkipReasons[0], "decode budget") {
		t.Fatalf("skip reason = %v, want cumulative decode-budget rejection", res.SkipReasons)
	}
	if !bytes.Equal(interactions[0].ResponseBodyBytes(), firstResponse) {
		t.Fatalf("ordinary base64 response changed: %s", interactions[0].ResponseBodyBytes())
	}
}

func TestSSEMetadataLimitStopsCaptureButKeepsForwarding(t *testing.T) {
	cass := New("")
	proxy := &Proxy{Cassette: cass}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	upstreamResp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: &chunkReadCloser{chunks: [][]byte{
			[]byte("a"), []byte("b"), []byte("c"),
		}},
	}
	// Three payload bytes fit, but a second retained event and its metadata do
	// not. The third chunk proves forwarding continues after capture is dropped.
	limit := streamEventCaptureSize(1) + 2
	proxy.serveStreamingWithLimit(rec, req, nil, upstreamResp, limit)

	result := rec.Result()
	defer result.Body.Close()
	forwarded, err := io.ReadAll(result.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(forwarded) != "abc" {
		t.Fatalf("forwarded stream = %q, want %q", forwarded, "abc")
	}
	if cass.Len() != 0 {
		t.Fatalf("over-budget stream was recorded; len = %d", cass.Len())
	}
	if !strings.Contains(result.Trailer.Get(recordErrorTrailer), "capture limit") {
		t.Fatalf("record error trailer = %q", result.Trailer.Get(recordErrorTrailer))
	}
}

func TestOpenAIImportRejectsExpandedOversizedInteraction(t *testing.T) {
	// The source line stays below MaxCassetteLine, but reconstruction copies
	// messages into the request while retaining them in the full response.
	content := strings.Repeat("x", MaxCassetteLine/2)
	line := `{"model":"gpt-4o","messages":[{"role":"user","content":"` + content + `"}],"choices":[{"message":{"content":"ok"}}]}`
	interactions, res, err := ImportOpenAIStored(strings.NewReader(line))
	if err != nil {
		t.Fatalf("ImportOpenAIStored: %v", err)
	}
	if len(interactions) != 0 || res.Imported != 0 || res.Skipped != 1 {
		t.Fatalf("expanded interaction imported: interactions=%d result=%+v", len(interactions), res)
	}
	if len(res.SkipReasons) != 1 || !strings.Contains(res.SkipReasons[0], "serialized cassette interaction") {
		t.Fatalf("skip reason = %v, want serialized-line rejection", res.SkipReasons)
	}
}

func TestProxyRejectsDeclaredOversizedResponse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(MaxRecordedResponseBytes+1))
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	cass := New("")
	proxy, err := NewProxy(upstream.URL, cass)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o"}`)))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if cass.Len() != 0 {
		t.Fatalf("oversized response was recorded; len = %d", cass.Len())
	}
}
