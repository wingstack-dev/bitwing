package work

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const hammerDBEnv = "BITWING_TEST_HAMMER_DB"

// contendedBusyError returns a real SQLITE_BUSY: a second connection with no
// busy timeout cannot take the write lock the first one holds.
func contendedBusyError(t *testing.T) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "contended.db")
	dsn := "file:" + path + "?_txlock=immediate&_pragma=busy_timeout(0)&_pragma=journal_mode(WAL)"
	holder, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open holder: %v", err)
	}
	defer func() { _ = holder.Close() }()
	if _, err := holder.Exec(`CREATE TABLE t (v INTEGER)`); err != nil {
		t.Fatalf("seed schema: %v", err)
	}
	tx, err := holder.Begin()
	if err != nil {
		t.Fatalf("hold write lock: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO t (v) VALUES (1)`); err != nil {
		t.Fatalf("write under held lock: %v", err)
	}

	rival, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open rival: %v", err)
	}
	defer func() { _ = rival.Close() }()
	if _, err := rival.Exec(`INSERT INTO t (v) VALUES (2)`); err != nil {
		return err
	}
	t.Fatal("rival write succeeded while the write lock was held")
	return nil
}

func TestIsLockContentionMatchesOnlyBusyAndLockedResults(t *testing.T) {
	if !isLockContention(contendedBusyError(t)) {
		t.Fatal("a contended write must read as lock contention")
	}
	if isLockContention(errors.New("disk full")) {
		t.Fatal("a plain error must not read as lock contention")
	}
	if isLockContention(sql.ErrNoRows) {
		t.Fatal("a missing row must not read as lock contention")
	}
	if isLockContention(nil) {
		t.Fatal("success must not read as lock contention")
	}
}

func TestRetryLockContentionReturnsOtherErrorsWithoutRetrying(t *testing.T) {
	sentinel := errors.New("constraint failed")
	calls := 0
	err := retryLockContention(context.Background(), func() error {
		calls++
		return sentinel
	})
	if !errors.Is(err, sentinel) || calls != 1 {
		t.Fatalf("err = %v after %d calls, want %v after 1", err, calls, sentinel)
	}
}

func TestRetryLockContentionSucceedsOnceContentionClears(t *testing.T) {
	busy := contendedBusyError(t)
	calls := 0
	err := retryLockContention(context.Background(), func() error {
		calls++
		if calls < 3 {
			return busy
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err = %v after %d calls, want nil after 3", err, calls)
	}
}

func TestRetryLockContentionSurfacesContentionAfterItsBudget(t *testing.T) {
	busy := contendedBusyError(t)
	calls := 0
	err := retryLockContention(context.Background(), func() error {
		calls++
		return busy
	})
	if !isLockContention(err) || calls != lockRetryAttempts {
		t.Fatalf("err = %v after %d calls, want contention after %d", err, calls, lockRetryAttempts)
	}
}

func TestRetryLockContentionStopsOnCancelledContext(t *testing.T) {
	busy := contendedBusyError(t)
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := retryLockContention(ctx, func() error {
		calls++
		cancel()
		return busy
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("err = %v after %d calls, want cancellation after 1", err, calls)
	}
}

// hammerStore mirrors one agent: its own connection to a shared database,
// running the ticket, group and transition writes agents contend over.
func hammerStore(ctx context.Context, s *Store, rounds int) error {
	for range rounds {
		ticket, err := s.CreateTicket(ctx, Ticket{Title: "hammer", Priority: "P2"})
		if err != nil {
			return err
		}
		if _, err := s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Body: strp("edited")}, "hammer"); err != nil {
			return err
		}
		if _, err := s.AddComment(ctx, ticket.ID, "hammer", "note"); err != nil {
			return err
		}
		group, err := s.CreateGroup(ctx, Group{Title: "hammer"})
		if err != nil {
			return err
		}
		if err := s.UpdateGroupTickets(ctx, group.ID, []int64{ticket.ID}, nil, "hammer"); err != nil {
			return err
		}
	}
	return nil
}

func seedHammerDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hammer.db")
	template, err := migratedTestStoreTemplate()
	if err != nil {
		t.Fatalf("prepare store template: %v", err)
	}
	if err := os.WriteFile(path, template, 0o600); err != nil {
		t.Fatalf("copy store template: %v", err)
	}
	return path
}

func openHammerStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := openWritableStore(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := s.activateKeyPrefix(context.Background()); err != nil {
		_ = s.Close()
		t.Fatalf("activate key prefix: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestConcurrentConnectionWritesNeverSurfaceLockContention(t *testing.T) {
	const writers, rounds = 8, 25
	path := seedHammerDB(t)
	ctx := context.Background()
	errs := make(chan error, writers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range writers {
		s := openHammerStore(t, path)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := hammerStore(ctx, s, rounds); err != nil {
				errs <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent write failed: %v", err)
	}

	var tickets int
	if err := openHammerStore(t, path).db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tickets`).Scan(&tickets); err != nil {
		t.Fatalf("count tickets: %v", err)
	}
	if tickets != writers*rounds {
		t.Fatalf("%d tickets committed, want %d", tickets, writers*rounds)
	}
}

// TestProcessHammerWorker is the child half of the cross-process test: it runs
// only when the parent names a database, so an ordinary package run skips it.
func TestProcessHammerWorker(t *testing.T) {
	path := os.Getenv(hammerDBEnv)
	if path == "" {
		t.Skip("no hammer database: this test is driven by its parent")
	}
	if err := hammerStore(context.Background(), openHammerStore(t, path), 25); err != nil {
		t.Fatalf("concurrent write failed: %v", err)
	}
}

func TestConcurrentProcessWritesNeverSurfaceLockContention(t *testing.T) {
	if os.Getenv(hammerDBEnv) != "" {
		t.Skip("already a hammer child")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("locate test binary: %v", err)
	}
	const procs, rounds = 6, 25
	path := seedHammerDB(t)
	failures := make(chan string, procs)
	var wg sync.WaitGroup
	for range procs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(self, "-test.run", "^TestProcessHammerWorker$", "-test.timeout", "60s")
			cmd.Env = append(os.Environ(), hammerDBEnv+"="+path)
			if out, err := cmd.CombinedOutput(); err != nil {
				failures <- err.Error() + ": " + strings.TrimSpace(string(out))
			}
		}()
	}
	wg.Wait()
	close(failures)
	for f := range failures {
		t.Errorf("hammer process failed: %s", f)
	}

	var tickets int
	if err := openHammerStore(t, path).db.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM tickets`).Scan(&tickets); err != nil {
		t.Fatalf("count tickets: %v", err)
	}
	if tickets != procs*rounds {
		t.Fatalf("%d tickets committed, want %d", tickets, procs*rounds)
	}
}
