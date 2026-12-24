package server

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestWatcherStart_MissingDirectory(t *testing.T) {
	w := NewAgentDirWatcher(filepath.Join(t.TempDir(), "gone"), newTestEngineFromReg(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := w.Start(); err == nil {
		w.Stop()
		t.Fatal("watching a missing directory must be an error, not silent inaction")
	}
}

// A file that parses but fails validation is as unusable as broken YAML: the
// last good definition stays live, and a later good save still lands.
func TestWatcherReload_KeepsDefinitionThatFailsValidation(t *testing.T) {
	dir := t.TempDir()
	eng := newTestEngineFromReg()
	w := NewAgentDirWatcher(dir, eng, slog.New(slog.NewTextHandler(io.Discard, nil)))
	path := writeAgentYAML(t, dir, "guarded", "first")
	w.reloadFile(path)
	content := func() string { return eng.Registry.Get("guarded").Spec.Behavior.Scenarios[0].Response.Content }
	if content() != "first" {
		t.Fatal("setup: agent not loaded")
	}
	if err := os.WriteFile(path, []byte("apiVersion: mockagents/v1\nkind: Agent\nmetadata:\n  name: guarded\nspec:\n  protocol: carrier-pigeon\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reloadFile(path)
	if eng.Registry.Get("guarded") == nil || content() != "first" {
		t.Fatal("an invalid definition replaced the live one")
	}
	writeAgentYAML(t, dir, "guarded", "second")
	w.reloadFile(path)
	if content() != "second" {
		t.Errorf("content = %q after the file was fixed", content())
	}
}
