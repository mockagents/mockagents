package mcpadmin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/mcp"
)

func TestBadArgumentsAreToolErrors(t *testing.T) {
	r := newRig(t)
	huge := strings.Repeat("#", maxAgentBytes+1)
	pipeline := "apiVersion: mockagents/v1\nkind: Pipeline\nmetadata:\n  name: p\n"
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"get blank":             {"get_agent", map[string]any{"name": " "}, "name is required"},
		"delete blank":          {"delete_agent", map[string]any{"name": ""}, "name is required"},
		"delete traversal":      {"delete_agent", map[string]any{"name": "../../etc/passwd"}, "invalid agent name"},
		"delete unknown":        {"delete_agent", map[string]any{"name": "ghost"}, "not found"},
		"validate blank":        {"validate_agent", map[string]any{"definition": "  "}, "definition is required"},
		"validate huge":         {"validate_agent", map[string]any{"definition": huge}, "too large"},
		"validate other kind":   {"validate_agent", map[string]any{"definition": pipeline}, "expected an Agent"},
		"create huge":           {"create_agent", map[string]any{"definition": huge}, "too large"},
		"create not yaml":       {"create_agent", map[string]any{"definition": "metadata: [1"}, ""},
		"create without a name": {"create_agent", map[string]any{"definition": "apiVersion: mockagents/v1\nkind: Agent\n"}, "metadata.name is required"},
		"create traversal":      {"create_agent", map[string]any{"definition": agentYAML("../escape", "m")}, "kebab-case"},
		"create other kind":     {"create_agent", map[string]any{"definition": pipeline}, "expected an Agent"},
	} {
		text, isErr := r.call(t, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s: isError=%v %s", name, isErr, text)
		}
	}
	if left, _ := os.ReadDir(r.dir); len(left) != 0 {
		t.Errorf("rejected calls wrote %v", left)
	}
}

func TestTenantManagerPersistsUnderItsOwnScope(t *testing.T) {
	r := newRig(t)
	const tenant = "../ten/1"
	r.srv = mcp.NewServer(minimalDef())
	NewManager(r.registry, r.dir, tenant).Register(r.srv)
	if text, isErr := r.call(t, "create_agent", map[string]any{"definition": agentYAML("bot", "m")}); isErr {
		t.Fatal(text)
	}
	files, _ := os.ReadDir(r.dir)
	if len(files) != 1 || files[0].Name() != "___ten_1.bot.yaml" {
		t.Fatalf("persisted as %v, want one sanitized file inside the agents directory", files)
	}
	if r.registry.GetOwnedForTenant("bot", tenant) == nil || r.registry.GetForTenant("bot", "other") != nil {
		t.Error("the agent must belong to the manager's tenant only")
	}
	if got := sanitizeFilenamePart(""); got != "tenant" {
		t.Errorf("empty id → %q", got)
	}
}

// A definition that cannot be saved must not be served either: it would vanish
// on restart after the caller was told it exists.
func TestPersistFailureLeavesAgentUnregistered(t *testing.T) {
	reg := engine.NewAgentRegistry()
	m := NewManager(reg, filepath.Join(t.TempDir(), "missing"), "")
	if _, err := m.apply(map[string]any{"definition": agentYAML("bot", "m")}, true); err == nil {
		t.Error("write into a missing directory reported success")
	}
	if reg.GetForTenant("bot", "") != nil {
		t.Error("the unsaved agent is being served")
	}
}

func TestDeleteFailureKeepsAgentServing(t *testing.T) {
	r := newRig(t)
	if text, isErr := r.call(t, "create_agent", map[string]any{"definition": agentYAML("bot", "m")}); isErr {
		t.Fatal(text)
	}
	// Replace the backing file with a non-empty directory so removal fails.
	file := filepath.Join(r.dir, "bot.yaml")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(file, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager(r.registry, r.dir, "")
	if _, err := m.handleDelete(t.Context(), map[string]any{"name": "bot"}); err == nil {
		t.Error("failed removal reported as deleted")
	}
	if r.registry.GetForTenant("bot", "") == nil {
		t.Error("agent dropped although its file is still there")
	}
	// A file someone already removed is not a failure.
	if err := os.RemoveAll(file); err != nil {
		t.Fatal(err)
	}
	if text, isErr := r.call(t, "delete_agent", map[string]any{"name": "bot"}); isErr || !strings.Contains(text, "deleted") {
		t.Errorf("delete after the file vanished: %s", text)
	}
}
