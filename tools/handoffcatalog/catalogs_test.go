package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Mid-merge, `git ls-files` lists a conflicted path once per index stage. Each
// repeat used to add another copy of the file's rows to every catalog.
func TestTrackedFilesDropsMergeStages(t *testing.T) {
	require.Equal(t, []string{"a.go", "b.go", "c.md"}, trackedFiles("c.md\x00b.go\x00b.go\x00b.go\x00a.go\x00"))
}
