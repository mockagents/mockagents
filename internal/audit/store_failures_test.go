package audit

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// The audit trail must report trouble. An unreadable store that looked empty
// would read as "nothing happened".
func TestStoreOutageIsAnError(t *testing.T) {
	ctx := context.Background()
	if s, err := NewSQLiteStore(filepath.Join(t.TempDir(), "missing", "audit.db")); err == nil {
		s.Close()
		t.Error("opened a store in a directory that does not exist")
	}
	s := newTestStore(t)
	if err := s.Append(ctx, nil); err == nil {
		t.Error("nil event accepted")
	}
	seedEvents(t, s)
	if _, err := s.Get(ctx, 1<<40); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v, want ErrNotFound", err)
	}
	all, err := s.List(ctx, Query{Limit: 5000}) // over the page cap
	if err != nil || len(all) == 0 {
		t.Fatalf("List = %d events, %v", len(all), err)
	}
	if got, err := s.Get(ctx, all[0].ID); err != nil || got.Kind != all[0].Kind || !got.Timestamp.Equal(all[0].Timestamp) {
		t.Errorf("Get = %+v, %v", got, err)
	}

	s.Close()
	if _, err := s.List(ctx, Query{}); err == nil {
		t.Error("List on a dead store returned no error")
	}
	if _, err := s.Get(ctx, all[0].ID); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Get on a dead store = %v, must not read as not-found", err)
	}
	if err := s.Append(ctx, &Event{Kind: all[0].Kind}); err == nil {
		t.Error("Append on a dead store returned no error")
	}
	if _, err := s.PruneToMaxRows(ctx, 1); err == nil {
		t.Error("prune on a dead store returned no error")
	}
}
