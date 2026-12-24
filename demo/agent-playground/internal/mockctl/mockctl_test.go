package mockctl

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestDoSendsAuthQueryAndNegotiatedHeaders(t *testing.T) {
	var got *http.Request
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/yaml")
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "kind: Agent")
	}))
	defer srv.Close()
	c := New(srv.URL+"/", "key-1")
	if c.BaseURL() != srv.URL {
		t.Errorf("base url %q should have no trailing slash", c.BaseURL())
	}
	resp, err := c.Do(context.Background(), http.MethodPut, "/api/v1/x", url.Values{"a": {"b c"}}, []byte("{}"), "", "application/yaml")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != http.StatusTeapot || resp.ContentType != "application/yaml" || string(resp.Body) != "kind: Agent" {
		t.Errorf("Do must return non-2xx responses verbatim: %+v", resp)
	}
	if got.Method != http.MethodPut || got.URL.Path != "/api/v1/x" || got.URL.Query().Get("a") != "b c" || body != "{}" {
		t.Errorf("request %s %s body %q", got.Method, got.URL, body)
	}
	if got.Header.Get("Authorization") != "Bearer key-1" || got.Header.Get("Content-Type") != "application/json" || got.Header.Get("Accept") != "application/yaml" {
		t.Errorf("headers %v", got.Header)
	}
}

func TestJSONDecodesOrReportsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("no key configured, so no Authorization header may be sent")
		}
		if r.URL.Path == "/ok" {
			_, _ = io.WriteString(w, `{"n":3}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, " missing\n")
	}))
	c := New(srv.URL, "")
	ctx := context.Background()
	var out struct{ N int }
	if err := c.JSON(ctx, "GET", "/ok", nil, nil, "", &out); err != nil || out.N != 3 {
		t.Errorf("out %+v err %v", out, err)
	}
	if err := c.JSON(ctx, "GET", "/ok", nil, nil, "", nil); err != nil {
		t.Errorf("a nil out discards the body: %v", err)
	}
	var e *Error
	if err := c.JSON(ctx, "GET", "/gone", nil, nil, "", &out); !errors.As(err, &e) || e.Status != 404 || err.Error() != "mockagents: HTTP 404: missing" {
		t.Errorf("err %v", err)
	}
	if _, err := c.Do(ctx, "BAD METHOD", "/", nil, nil, "", ""); err == nil {
		t.Error("an invalid method must fail before sending")
	}
	srv.Close()
	if err := c.JSON(ctx, "GET", "/ok", nil, nil, "", nil); err == nil {
		t.Error("an unreachable server must be an error")
	}
}

// Arm reloads in order and stops at the first failure, naming the agent.
func TestArmStopsAtFirstFailure(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if strings.Contains(r.URL.Path, "bad") {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "")
	if err := c.Arm(context.Background(), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Arm(context.Background(), []string{"b", "bad", "never"}); err == nil || !strings.Contains(err.Error(), "reload bad:") {
		t.Errorf("err %v", err)
	}
	want := []string{"POST /api/v1/agents/a/reload", "POST /api/v1/agents/b/reload", "POST /api/v1/agents/bad/reload"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("reloads %v, want %v", paths, want)
	}
}
