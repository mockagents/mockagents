//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package recording

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCassetteCreationUsesOwnerOnlyPermissions(t *testing.T) {
	oldUmask := syscall.Umask(0o022)
	defer syscall.Umask(oldUmask)

	tests := []struct {
		name  string
		write func(*Cassette) error
	}{
		{
			name: "single append",
			write: func(c *Cassette) error {
				return c.Append(testInteraction(1))
			},
		},
		{
			name: "bulk import",
			write: func(c *Cassette) error {
				return c.AppendAll([]*Interaction{testInteraction(1)})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cassette.jsonl")
			if err := tc.write(New(path)); err != nil {
				t.Fatalf("write cassette: %v", err)
			}

			assertOwnerOnlyCassette(t, path, 1)
		})
	}
}

func TestCassetteRewritePreservesOwnerOnlyPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cassette.jsonl")
	complete := `{"recorded_at":"2026-01-01T00:00:00Z","hash":"abc","method":"POST","path":"/v1/chat/completions","request_body":{"i":0},"response_status":200,"response_body":{"a":0}}` + "\n"
	if err := os.WriteFile(path, []byte(complete+`{"method":"POST","path":"/v1/ch`), 0o600); err != nil {
		t.Fatal(err)
	}

	cassette, err := Load(path)
	if err != nil {
		t.Fatalf("load cassette: %v", err)
	}
	if err := cassette.Append(testInteraction(1)); err != nil {
		t.Fatalf("rewrite cassette: %v", err)
	}

	assertOwnerOnlyCassette(t, path, 2)
}

func assertOwnerOnlyCassette(t *testing.T, path string, interactions int) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat cassette: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("cassette mode = %04o, want 0600", got)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload cassette: %v", err)
	}
	if reloaded.Len() != interactions {
		t.Fatalf("reloaded %d interactions, want %d", reloaded.Len(), interactions)
	}
}
