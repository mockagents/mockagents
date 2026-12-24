package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestStore_UpgradesOldestSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Log(context.Background(), sampleLog("bot", "s1")); err != nil {
		t.Fatal(err)
	}
	added := []string{"truncated", "chaos_action", "chaos_source", "chaos_seed", "chaos_rate", "source"}
	for _, column := range added {
		if _, err := s.db.Exec(`ALTER TABLE interaction_logs DROP COLUMN ` + column); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	s, err = NewSQLiteStore(path)
	if err != nil {
		t.Fatalf("open old database: %v", err)
	}
	defer s.Close()
	for _, column := range added {
		if ok, err := columnExists(s.db, "interaction_logs", column); err != nil || !ok {
			t.Errorf("column %s not restored: %v", column, err)
		}
	}
	logs, err := s.Query(context.Background(), InteractionFilter{})
	if err != nil || len(logs) != 1 || logs[0].AgentName != "bot" || logs[0].Source != "http" || logs[0].Truncated {
		t.Errorf("old row after the upgrade: %+v, %v", logs, err)
	}
	if err := s.Log(context.Background(), sampleLog("bot", "s2")); err != nil {
		t.Errorf("write after the upgrade: %v", err)
	}
}

func TestStore_ReportsAnUnavailableDatabase(t *testing.T) {
	if s, err := NewSQLiteStore(filepath.Join(t.TempDir(), "missing", "x.db")); err == nil {
		s.Close()
		t.Error("opened a database in a missing directory")
	}
	ctx := context.Background()
	s := testStore(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"Log":             func() error { return s.Log(ctx, sampleLog("a", "s")) },
		"Query":           func() error { _, err := s.Query(ctx, InteractionFilter{}); return err },
		"GetByID":         func() error { _, err := s.GetByID(ctx, 1); return err },
		"DeleteAll":       func() error { _, err := s.DeleteAll(ctx); return err },
		"DeleteForTenant": func() error { _, err := s.DeleteForTenant(ctx, "t"); return err },
		"Count":           func() error { _, err := s.Count(ctx); return err },
		"Ping":            func() error { return s.Ping(ctx) },
		"DatabaseSize":    func() error { _, err := s.DatabaseSize(ctx); return err },
		"PruneToMaxRows":  func() error { _, err := s.PruneToMaxRows(ctx, 1); return err },
		"migrate":         func() error { return migrate(s.db) },
	} {
		if err := call(); err == nil || errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s on a closed database: %v", name, err)
		}
	}
}
