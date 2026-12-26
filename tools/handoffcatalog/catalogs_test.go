package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInventoryTarget(t *testing.T) {
	require.Equal(t, "../../../docs/README.md", inventoryTarget("docs/README.md"))
	require.Equal(t, "<../../../docs/Workbench Handoff.html>", inventoryTarget("docs/Workbench Handoff.html"))
}

// -check used to look only at route coverage, so the committed catalogs drifted
// while `make docs-check` stayed green.
func TestCheckRejectsStaleCatalogs(t *testing.T) {
	t.Chdir("../..")
	dir := t.TempDir()
	require.NoError(t, run(dir, false))
	require.NoError(t, run(dir, true), "freshly generated catalogs must pass")

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 4)
	const fix = "go run ./tools/handoffcatalog"
	for _, entry := range entries {
		t.Run(entry.Name(), func(t *testing.T) {
			path := filepath.Join(dir, entry.Name())
			body, err := os.ReadFile(path)
			require.NoError(t, err)
			defer func() { require.NoError(t, os.WriteFile(path, body, 0o644)) }()

			stale := string(body) + "| a row the source does not have |\n"
			require.NoError(t, os.WriteFile(path, []byte(stale), 0o644))
			err = run(dir, true)
			require.ErrorContains(t, err, path)
			require.ErrorContains(t, err, fix)
			for _, other := range entries {
				if other.Name() != entry.Name() {
					require.NotContains(t, err.Error(), other.Name(), "a current catalog must not be reported")
				}
			}
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, stale, string(got), "-check must not write")

			require.NoError(t, os.Remove(path))
			require.ErrorContains(t, run(dir, true), path, "a missing catalog is stale")

			crlf := strings.ReplaceAll(string(body), "\n", "\r\n")
			require.NoError(t, os.WriteFile(path, []byte(crlf), 0o644))
			require.NoError(t, run(dir, true), "a Windows checkout may use CRLF")
		})
	}
}

// Mid-merge, `git ls-files` lists a conflicted path once per index stage. Each
// repeat used to add another copy of the file's rows to every catalog.
func TestTrackedFilesDropsMergeStages(t *testing.T) {
	require.Equal(t, []string{"a.go", "b.go", "c.md"}, trackedFiles("c.md\x00b.go\x00b.go\x00b.go\x00a.go\x00"))
}
