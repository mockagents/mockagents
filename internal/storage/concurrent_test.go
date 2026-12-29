package storage

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSQLiteStore_ConcurrentWritersAndReaders exercises the WAL +
// multi-connection configuration that replaced v0.1's
// MaxOpenConns=1. It runs writer goroutines alongside reader
// goroutines against the same store and asserts that:
//
//  1. No individual call deadlocks or times out.
//  2. Every write that reports success is eventually readable.
//  3. Each reader observes a monotonically increasing row count.
//
// Read/write overlap is checked deterministically by
// TestSQLiteStore_ReadersDuringWriteTransaction below; observing an
// intermediate count alone does not prove that connections can run in parallel.
//
// This is the regression guard against the class of bugs we saw in
// the tenancy store (Rows iterator held across a second query under
// MaxOpenConns=1). The interaction log store does not have that
// pattern, but if a future refactor introduces it, this test will
// time out or deadlock.
func TestSQLiteStore_ConcurrentWritersAndReaders(t *testing.T) {
	store := testStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Bound each database call, not the throughput of the entire workload.
	// A slow Windows runner can make steady progress on all 200 writes while
	// taking more than ten seconds overall.
	operationContext := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, 10*time.Second)
	}

	const (
		writers           = 4
		readers           = 4
		writesPerWriter   = 50
		totalExpectedRows = writers * writesPerWriter
	)

	var writersWG, readersWG sync.WaitGroup
	var writesOK atomic.Int64
	var readsOK atomic.Int64
	writersDone := make(chan struct{})

	// Writers still append the full workload concurrently with the readers.
	// A failed writer cancels its peers, rather than leaving readers waiting
	// for a row count that can no longer be reached.
	for w := 0; w < writers; w++ {
		writersWG.Add(1)
		go func(id int) {
			defer writersWG.Done()
			for i := 0; i < writesPerWriter; i++ {
				opCtx, opCancel := operationContext()
				err := store.Log(opCtx, sampleLog("concurrent-agent", "sess-"))
				opCancel()
				if err != nil {
					t.Errorf("writer %d: Log #%d failed: %v", id, i, err)
					cancel()
					return
				}
				writesOK.Add(1)
			}
		}(w)
	}
	go func() {
		writersWG.Wait()
		close(writersDone)
	}()

	// Readers poll Count and Query until the writers finish. Each must make
	// at least one successful read, even if all writers finish immediately.
	for r := 0; r < readers; r++ {
		readersWG.Add(1)
		go func(id int) {
			defer readersWG.Done()
			var previous int64
			for {
				opCtx, opCancel := operationContext()
				n, err := store.Count(opCtx)
				opCancel()
				if err != nil {
					t.Errorf("reader %d: Count failed: %v", id, err)
					cancel()
					return
				}
				if n < previous || n > int64(totalExpectedRows) {
					t.Errorf("reader %d: count = %d, previous = %d, maximum = %d", id, n, previous, totalExpectedRows)
					cancel()
					return
				}
				previous = n
				opCtx, opCancel = operationContext()
				_, err = store.Query(opCtx, InteractionFilter{Limit: 10})
				opCancel()
				if err != nil {
					t.Errorf("reader %d: Query failed: %v", id, err)
					cancel()
					return
				}
				readsOK.Add(1)
				select {
				case <-writersDone:
					return
				case <-ctx.Done():
					return
				case <-time.After(time.Millisecond):
					// Yield between polls so readers don't hot-loop the CPU.
				}
			}
		}(r)
	}

	writersWG.Wait()
	readersWG.Wait()

	if writesOK.Load() != int64(totalExpectedRows) {
		t.Errorf("writesOK = %d, want %d", writesOK.Load(), totalExpectedRows)
	}
	if readsOK.Load() < readers {
		t.Errorf("successful reads = %d, want at least %d", readsOK.Load(), readers)
	}

	// Use a fresh deadline for the final assertion, including when a failed
	// worker cancelled the workload, so diagnostics can still read the store.
	finalCtx, finalCancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer finalCancel()
	n, err := store.Count(finalCtx)
	if err != nil {
		t.Fatalf("final Count: %v", err)
	}
	if n != int64(totalExpectedRows) {
		t.Errorf("final count = %d, want %d", n, totalExpectedRows)
	}
}

// Readers must complete before the open write transaction is committed. This
// verifies actual connection overlap without relying on goroutine scheduling
// or requiring a large write workload to finish within a throughput deadline.
func TestSQLiteStore_ReadersDuringWriteTransaction(t *testing.T) {
	store := testStore(t)
	seed := sampleLog("committed", "seed")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	err := store.Log(ctx, seed)
	cancel()
	if err != nil {
		t.Fatal(err)
	}

	// Keep the transaction alive until after the reads. An expiring transaction
	// context could roll it back and accidentally unblock a single-connection
	// pool, concealing the regression this test is meant to detect.
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
	_, err = tx.ExecContext(ctx, "INSERT INTO interaction_logs (agent_name) VALUES (?)", "uncommitted")
	cancel()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
	n, err := store.Count(ctx)
	cancel()
	if err != nil || n != 1 {
		t.Fatalf("Count while write transaction is open = %d, %v; want one committed row", n, err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
	logs, err := store.Query(ctx, InteractionFilter{Limit: 10})
	cancel()
	if err != nil {
		t.Fatalf("Query while write transaction is open: %v", err)
	}
	if len(logs) != 1 || logs[0].ID != seed.ID || logs[0].AgentName != "committed" {
		t.Fatalf("reader saw uncommitted or missing data: %+v", logs)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if n, err := store.Count(ctx); err != nil || n != 2 {
		t.Fatalf("Count after commit = %d, %v; want two rows", n, err)
	}
}

// TestSQLiteStore_PragmasApplied verifies the actual SQLite pragmas
// that NewSQLiteStore configures via DSN. A typo in the DSN would
// silently fall back to default journal_mode=delete, which is the
// whole reason we bumped MaxOpenConns in the first place. Catching
// that via a direct PRAGMA query is the cheapest regression guard.
func TestSQLiteStore_PragmasApplied(t *testing.T) {
	store := testStore(t)

	var journalMode string
	if err := store.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var synchronous int
	if err := store.db.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil {
		t.Fatalf("PRAGMA synchronous: %v", err)
	}
	// SQLite returns synchronous as an integer: 0=OFF, 1=NORMAL, 2=FULL, 3=EXTRA.
	if synchronous != 1 {
		t.Errorf("synchronous = %d, want 1 (NORMAL)", synchronous)
	}

	if got := store.db.Stats().MaxOpenConnections; got != maxOpenConns {
		t.Errorf("MaxOpenConnections = %d, want %d", got, maxOpenConns)
	}
}
