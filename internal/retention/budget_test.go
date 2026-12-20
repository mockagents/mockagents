package retention

import (
	"errors"
	"testing"
)

func TestBudgetRejectsMutationAtomically(t *testing.T) {
	limits := DefaultLimits()
	limits.Bytes = 100
	limits.Files = 1
	budget := NewBudget(limits)

	first := Usage{Bytes: 80, Files: 1}
	if err := budget.Adjust("", first); err != nil {
		t.Fatal(err)
	}
	if err := budget.Adjust("", Usage{Bytes: 1, Files: 1}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("second file error = %v, want ErrBudgetExceeded", err)
	}
	if got := budget.Snapshot(); got != first {
		t.Fatalf("rejected mutation changed usage: got %+v want %+v", got, first)
	}

	budget.Release("", first)
	if err := budget.Adjust("", Usage{Bytes: 100, Files: 1}); err != nil {
		t.Fatalf("released capacity was not reusable: %v", err)
	}
}

func TestBudgetEnforcesIndependentObjectCaps(t *testing.T) {
	limits := DefaultLimits()
	limits.Conversations = 1
	limits.ConversationItems = 2
	limits.Collections = 1
	limits.VectorPoints = 1
	budget := NewBudget(limits)

	base := Usage{Conversations: 1, ConversationItems: 2, Collections: 1, VectorPoints: 1}
	if err := budget.Adjust("tenant-a", base); err != nil {
		t.Fatal(err)
	}
	for name, delta := range map[string]Usage{
		"conversation":      {Conversations: 1},
		"conversation item": {ConversationItems: 1},
		"collection":        {Collections: 1},
		"point":             {VectorPoints: 1},
	} {
		t.Run(name, func(t *testing.T) {
			if err := budget.Adjust("tenant-a", delta); !errors.Is(err, ErrBudgetExceeded) {
				t.Fatalf("error = %v, want ErrBudgetExceeded", err)
			}
		})
	}
	if got := budget.Snapshot(); got != base {
		t.Fatalf("rejected counters changed usage: got %+v want %+v", got, base)
	}
}

func TestBudgetSeparatesAnonymousAndTenantAllowances(t *testing.T) {
	limits := DefaultLimits()
	limits.Bytes = 100
	limits.Anonymous.Bytes = 10
	limits.PerTenant.Bytes = 20
	budget := NewBudget(limits)

	if err := budget.Adjust("", Usage{Bytes: 10}); err != nil {
		t.Fatal(err)
	}
	if err := budget.Adjust("", Usage{Bytes: 1}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("anonymous overflow error = %v, want ErrBudgetExceeded", err)
	}
	if err := budget.Adjust("tenant-a", Usage{Bytes: 20}); err != nil {
		t.Fatalf("anonymous usage consumed tenant capacity: %v", err)
	}
	if err := budget.Adjust("tenant-b", Usage{Bytes: 20}); err != nil {
		t.Fatalf("one tenant consumed another tenant's capacity: %v", err)
	}
	if got := budget.ScopedSnapshot("").Bytes; got != 10 {
		t.Fatalf("anonymous usage = %d, want 10", got)
	}
}

func TestReservationRejectsThenReleases(t *testing.T) {
	limits := DefaultLimits()
	limits.Bytes = 10
	budget := NewBudget(limits)

	reservation, err := budget.Reserve("tenant-a", 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := budget.Adjust("tenant-a", Usage{Bytes: 3}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("retained overlap error = %v, want ErrBudgetExceeded", err)
	}
	if got := budget.Snapshot(); got != (Usage{}) {
		t.Fatalf("failed overlap changed retained usage: %+v", got)
	}
	reservation.Release()
	if got := budget.InFlightSnapshot(); got != 0 {
		t.Fatalf("released in-flight bytes = %d, want 0", got)
	}
	if err := budget.Adjust("tenant-a", Usage{Bytes: 10}); err != nil {
		t.Fatalf("released reservation was not reusable: %v", err)
	}
}

func TestReservationCommitIsAtomic(t *testing.T) {
	limits := DefaultLimits()
	limits.Bytes = 12
	budget := NewBudget(limits)
	if err := budget.Adjust("tenant-a", Usage{Bytes: 4}); err != nil {
		t.Fatal(err)
	}
	reservation, err := budget.Reserve("tenant-a", 6)
	if err != nil {
		t.Fatal(err)
	}
	if err := reservation.Commit(Usage{Bytes: 9}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("oversized commit error = %v, want ErrBudgetExceeded", err)
	}
	if got := budget.Snapshot().Bytes; got != 4 {
		t.Fatalf("failed commit retained %d bytes, want 4", got)
	}
	if got := budget.InFlightSnapshot(); got != 6 {
		t.Fatalf("failed commit reservation = %d bytes, want 6", got)
	}
	reservation.Release()
	if got := budget.InFlightSnapshot(); got != 0 {
		t.Fatalf("released failed commit left %d in-flight bytes", got)
	}
}
