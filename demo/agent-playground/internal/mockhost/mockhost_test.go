package mockhost

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const validAgent = `apiVersion: mockagents/v1
kind: Agent
metadata:
  name: ok-agent
spec:
  protocol: openai-chat-completions
  model: m
  behavior:
    scenarios:
      - name: default
        response:
          content: "hello"
`

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// privateTemp points os.TempDir at an empty directory for this test.
func privateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, dir)
	}
	return dir
}

// syncBuffer is a log sink that can be read while the server still logs.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestStartSkipsBadDocumentsServesAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"ok.yaml":       validAgent,
		"broken.yaml":   "kind: [",
		"invalid.yaml":  strings.Replace(strings.Replace(validAgent, "ok-agent", "bad-agent", 1), "openai-chat-completions", "carrier-pigeon", 1),
		"pipeline.yaml": "apiVersion: mockagents/v1\nkind: Pipeline\nmetadata:\n  name: bad-pipeline\nspec: {}\n",
	})
	tmp := privateTemp(t)
	var logs syncBuffer
	h, err := Start(Options{AgentsDir: dir, PricingFile: filepath.Join(dir, "no-prices.yaml"), Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if h.Agents() != 1 {
		t.Errorf("agents = %d, want only the valid one", h.Agents())
	}
	started := logs.String()
	for _, want := range []string{"broken.yaml", "invalid.yaml", "pipeline.yaml", "pricing file not loaded"} {
		if !strings.Contains(started, want) {
			t.Errorf("no warning about %s in:\n%s", want, started)
		}
	}

	resp, err := http.Post(h.URL()+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "hello") {
		t.Errorf("completion: %d %s", resp.StatusCode, raw)
	}
	resp, err = http.Get(h.URL() + "/api/v1/agents")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !json.Valid(raw) || !strings.Contains(string(raw), "ok-agent") || strings.Contains(string(raw), "bad-agent") {
		t.Errorf("catalog: %s", raw)
	}

	if err := h.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("Close left temp data behind: %v", left)
	}
	if resp, err := http.Get(h.URL() + "/api/v1/health"); err == nil {
		resp.Body.Close()
		t.Error("the server still answers after Close")
	}
}

func TestStartWithoutUsableAgents(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"broken.yaml": "kind: ["})
	for _, d := range []string{dir, filepath.Join(dir, "missing")} {
		if _, err := Start(Options{AgentsDir: d}); err == nil || !strings.Contains(err.Error(), "no valid agents in") {
			t.Errorf("%s: err %v", d, err)
		}
	}
}

// Interaction logging is optional: an unusable data dir only disables it.
// These cases rely on that too, so no log database is left open.
func TestStartAddressErrors(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"ok.yaml": validAgent, "file": ""})
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	noLog := filepath.Join(dir, "file") // a file, not a directory

	h, err := Start(Options{AgentsDir: dir, DataDir: noLog, Logger: quiet})
	if err != nil {
		t.Fatalf("logging failure must not stop the mock: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Errorf("close without a log store: %v", err)
	}

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	for addr, want := range map[string]string{
		"localhost":          "bad addr",
		"127.0.0.1:http-ish": "bad port",
		busy.Addr().String(): "embedded mock: ",
	} {
		h, err := Start(Options{AgentsDir: dir, DataDir: noLog, Addr: addr, Logger: quiet})
		if err == nil {
			_ = h.Close()
			t.Errorf("%s: started, want an error", addr)
		} else if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v, want %q", addr, err, want)
		}
	}
}
