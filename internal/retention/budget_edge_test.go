package retention

import (
	"errors"
	"testing"
)

func smallBudget() *Budget {
	all := Usage{Bytes: 100, Files: 10, Conversations: 10, ConversationItems: 10, Collections: 10, VectorPoints: 10}
	return NewBudget(Limits{Usage: all, PerTenant: Usage{Bytes: 60, Files: 10}, Anonymous: Usage{Bytes: 30, Files: 10}})
}

func TestBudgetNeverGoesNegative(t *testing.T) {
	b := smallBudget()
	b.Adopt("a", Usage{Bytes: 10})
	b.Adopt("b", Usage{Bytes: 10})
	// The process total stays positive, so only the per-scope check can catch it.
	if err := b.Adjust("a", Usage{Bytes: -15}); err == nil {
		t.Error("scope a released bytes it does not hold")
	}
	if err := b.Adjust("a", Usage{Bytes: -50}); err == nil {
		t.Error("process total went negative")
	}
	r, err := b.Reserve("a", 5)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	for _, d := range []Usage{{Bytes: -15}, {Bytes: -50}} {
		if err := r.Commit(d); err == nil {
			t.Errorf("commit of %+v accepted", d)
		}
	}
	if got := b.ScopedSnapshot("a").Bytes; got != 10 || b.Snapshot().Bytes != 20 {
		t.Errorf("a rejected mutation changed usage: scope %d, process %d", got, b.Snapshot().Bytes)
	}
	// Releasing more than is held is clamped to the scope's own share.
	b.Release("a", Usage{Bytes: 1000})
	if b.ScopedSnapshot("a").Bytes != 0 || b.Snapshot().Bytes != 10 {
		t.Errorf("over-release took another scope's usage: %+v", b.Snapshot())
	}
}

func TestReservationLifecycle(t *testing.T) {
	b := smallBudget()
	if _, err := b.Reserve("a", -1); err == nil {
		t.Error("negative reservation accepted")
	}
	r, err := b.Reserve("a", 40)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Grow(-1); err == nil {
		t.Error("negative growth accepted")
	}
	if err := r.Grow(100); !errors.Is(err, ErrBudgetExceeded) {
		t.Errorf("oversized growth: %v", err)
	}
	if err := r.Grow(10); err != nil || b.InFlightSnapshot() != 50 {
		t.Fatalf("grow: %v, in flight %d", err, b.InFlightSnapshot())
	}
	// The transient charge counts against the process limit at commit time.
	if err := r.Commit(Usage{Bytes: 55}); !errors.Is(err, ErrBudgetExceeded) {
		t.Errorf("commit past the process limit: %v", err)
	}
	// Scope limits differ: 40 bytes fit a tenant but not the anonymous scope.
	if err := r.CommitMany(map[string]Usage{"": {Bytes: 40}}); !errors.Is(err, ErrBudgetExceeded) {
		t.Errorf("anonymous commit past its allowance: %v", err)
	}
	if err := r.Commit(Usage{Bytes: 40}); err != nil {
		t.Fatalf("a failed commit must leave the reservation usable: %v", err)
	}
	if err := r.Commit(Usage{Bytes: 1}); err == nil {
		t.Error("committed twice")
	}
	if err := r.Grow(1); err == nil {
		t.Error("grew after commit")
	}
	r.Release()
	r.Release()
	if b.InFlightSnapshot() != 0 || b.ScopedSnapshot("a").Bytes != 40 {
		t.Errorf("after release: in flight %d, retained %+v", b.InFlightSnapshot(), b.ScopedSnapshot("a"))
	}
	if r.Grow(1) == nil || r.Commit(Usage{}) == nil {
		t.Error("a released reservation is still usable")
	}
}

func TestNilBudgetIsInert(t *testing.T) {
	var b *Budget
	var r *Reservation
	if b.Adjust("a", Usage{}) == nil || r.Grow(1) == nil || r.Commit(Usage{}) == nil || r.CommitMany(nil) == nil {
		t.Error("nil receivers must report an error, not accept state")
	}
	if _, err := b.Reserve("a", 1); err == nil {
		t.Error("nil budget reserved memory")
	}
	r.Release()
	b.Release("a", Usage{Bytes: 1})
	b.Adopt("a", Usage{Bytes: 1})
	if b.Snapshot() != (Usage{}) || b.ScopedSnapshot("a") != (Usage{}) || b.InFlightSnapshot() != 0 {
		t.Error("nil budget reported usage")
	}
}

func TestEstimateValue(t *testing.T) {
	type pair struct {
		Name string
		Next *pair
	}
	loop := &pair{Name: "abc"}
	loop.Next = loop
	cyclicMap := map[string]any{}
	cyclicMap["self"] = cyclicMap
	cyclicSlice := make([]any, 1)
	cyclicSlice[0] = cyclicSlice

	for name, tc := range map[string]struct {
		in   any
		want int64
	}{
		"nil":          {nil, 0},
		"string":       {"abcd", 20},
		"number":       {float64(1), 8},
		"bool":         {true, 1},
		"nil pointer":  {(*pair)(nil), 8},
		"nil map":      {map[string]any(nil), 8},
		"nil slice":    {[]string(nil), 24},
		"array":        {[2]int64{1, 2}, 16},
		"slice":        {[]any{nil, "ab"}, 24 + 16 + 16 + 18},
		"map":          {map[string]int64{"k": 1}, 64 + 16 + 17 + 8},
		"channel":      {make(chan int), 8},
		"cyclic ptr":   {loop, 8 + 19 + 8},
		"cyclic map":   {cyclicMap, 64 + 16 + 20 + 16 + 8},
		"cyclic slice": {cyclicSlice, 24 + 16 + 24},
	} {
		if got := EstimateValue(tc.in); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}
