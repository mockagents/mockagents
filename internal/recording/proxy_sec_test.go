package recording

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNewProxy_RejectsNonHTTPUpstream is part of the SEC-06 guard: a recording
// upstream must be an http(s) URL with a host — file://, schemeless, and other
// schemes are rejected so a recording can't target a non-network resource.
func TestNewProxy_RejectsNonHTTPUpstream(t *testing.T) {
	cas := New("")
	bad := []string{
		"file:///etc/passwd",
		"gopher://x/",
		"/no/scheme",
		"ftp://h/",
		"",
		"https://", // no host
	}
	for _, u := range bad {
		if _, err := NewProxy(u, cas); err == nil {
			t.Errorf("NewProxy(%q) err = nil, want error", u)
		}
	}
	for _, u := range []string{"http://up.example/v1", "https://api.example"} {
		if _, err := NewProxy(u, cas); err != nil {
			t.Errorf("NewProxy(%q) err = %v, want nil", u, err)
		}
	}
}

// TestProxy_CleansTraversalInForwardedPath is the other half of SEC-06: a
// request path with ../ traversal segments must be cleaned before it is appended
// to the operator's upstream base, so it can't smuggle traversal upstream.
func TestProxy_CleansTraversalInForwardedPath(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	p, err := NewProxy(upstream.URL+"/base", New(""))
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/../../../etc/passwd", strings.NewReader("{}"))
	rec := httptest.NewRecorder()

	p.ServeHTTP(rec, req)

	if gotPath == "" {
		t.Fatal("upstream never received the request")
	}
	if strings.Contains(gotPath, "..") {
		t.Errorf("forwarded path %q still contains traversal segments", gotPath)
	}
}

// TestProxy_NeverRecordsCredentials checks every place a client can put a key,
// with no Redactor configured: the cassette on disk must hold none of them,
// from the request or echoed back in a response header. A MockAgents tenant key
// (mak_...) can now arrive in Google's header, and the redactor's key patterns
// do not know that shape, so the capture allow-list is what keeps it out.
func TestProxy_NeverRecordsCredentials(t *testing.T) {
	const secret = "mak_1c3a9e0f_do-not-record-me"
	for _, stream := range []bool{false, true} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Goog-Api-Key", secret)
			if stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {}\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{}")
		}))
		defer upstream.Close()

		path := filepath.Join(t.TempDir(), "cassette.jsonl")
		cas := New(path)
		p, err := NewProxy(upstream.URL, cas)
		if err != nil {
			t.Fatalf("NewProxy: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost,
			"/v1beta/models/m:generateContent?key="+secret, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+secret)
		for _, h := range []string{"X-Api-Key", "api-key", "x-goog-api-key"} {
			req.Header.Set(h, secret)
		}
		p.ServeHTTP(httptest.NewRecorder(), req)

		if cas.Len() != 1 {
			t.Fatalf("stream=%v: recorded %d interactions, want 1", stream, cas.Len())
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Errorf("stream=%v: credential written to the cassette: %s", stream, raw)
		}
	}
}
