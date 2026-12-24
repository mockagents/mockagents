package vector

import (
	"container/heap"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/internal/retention"
)

// Reads that would clone more than MaxResultBytes are refused, while the same
// data stays readable in smaller pages.
func TestReadsRefuseOversizedResults(t *testing.T) {
	s := &Store{}
	mustCreate(t, s, "c", 1, Dot)
	const n = 9
	var all []string
	for i := range n {
		id := strconv.Itoa(i)
		all = append(all, id)
		if err := s.Upsert("c", []Point{{ID: id, Vector: []float64{1}, Metadata: map[string]any{"t": strings.Repeat("x", 1<<20)}}}); err != nil {
			t.Fatal(err)
		}
	}
	for name, read := range map[string]func(count int) (int, error){
		"Fetch": func(c int) (int, error) { p, err := s.Fetch("c", all[:c]); return len(p), err },
		"List":  func(c int) (int, error) { p, err := s.List("c", nil, c, 0); return len(p), err },
		"Query": func(c int) (int, error) {
			r, err := s.QueryWithInfo("c", Query{Vector: []float64{1}, TopK: c})
			return len(r.Matches), err
		},
	} {
		if _, err := read(n); !errors.Is(err, ErrResultTooLarge) || !errors.Is(err, retention.ErrBudgetExceeded) {
			t.Errorf("%s of everything: %v", name, err)
		}
		if got, err := read(2); err != nil || got != 2 {
			t.Errorf("%s of two: %d, %v", name, got, err)
		}
	}
}

func TestHasAny(t *testing.T) {
	s := &Store{}
	s.SetRetentionBudget(nil) // falls back to the default limits
	if _, err := s.HasAny("nope", nil); !errors.Is(err, ErrCollectionNotFound) {
		t.Errorf("missing collection: %v", err)
	}
	mustCreate(t, s, "c", 1, Dot)
	if err := s.Upsert("c", []Point{{ID: "a", Vector: []float64{1}}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ids  []string
		want bool
	}{{[]string{"x", "a"}, true}, {[]string{"x"}, false}, {nil, false}} {
		if got, err := s.HasAny("c", tc.ids); err != nil || got != tc.want {
			t.Errorf("HasAny(%v) = %v, %v", tc.ids, got, err)
		}
	}
	if got, err := s.List("c", nil, 0, -5); err != nil || len(got) != 1 {
		t.Errorf("negative offset: %v, %v", got, err)
	}
}

func TestCandidateHeapPopsWorstFirst(t *testing.T) {
	h := &queryCandidateHeap{}
	for _, m := range []Match{{ID: "b", Score: 2}, {ID: "z", Score: 1}, {ID: "a", Score: 1}} {
		heap.Push(h, queryCandidate{match: m})
	}
	var got []string
	for h.Len() > 0 {
		got = append(got, heap.Pop(h).(queryCandidate).match.ID)
	}
	if strings.Join(got, "") != "zab" {
		t.Errorf("pop order %v, want lowest score first and the later id first on a tie", got)
	}
}
