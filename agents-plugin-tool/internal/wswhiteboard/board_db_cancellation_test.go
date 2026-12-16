package wswhiteboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// database/sql consults Done if the unshielded initialization context reaches
// it. An uncontended open has no retry backoff that would also consult Done.
type boardSQLProbe struct {
	context.Context
	doneCalls atomic.Int32
}

func (c *boardSQLProbe) Done() <-chan struct{} {
	c.doneCalls.Add(1)
	return c.Context.Done()
}

func closeAndRemoveBoardDB(t *testing.T, board *BoardDB) {
	t.Helper()
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	// Exercise Windows handle release for the database and its sidecars.
	if err := os.Remove(filepath.Join(board.Dir(), boardDBName)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(board.Dir()); err != nil {
		t.Fatal(err)
	}
}

func TestBoardDBStartupShieldAfterBusyDeadline(t *testing.T) {
	var probe boardSQLProbe
	board := openTestBoardDB(t, t.TempDir(), boardDBFixture(), BoardDBOptions{
		beforeSQLiteOpen: func(ctx context.Context, busyUntil time.Time) (context.Context, time.Time) {
			deadline, ok := ctx.Deadline()
			if !ok || ctx.Done() == nil || ctx.Err() != nil || busyUntil.IsZero() || !deadline.After(busyUntil) {
				t.Errorf("init deadline = %v, err = %v, busy deadline = %v", deadline, ctx.Err(), busyUntil)
			}
			probe.Context = ctx
			return &probe, time.Unix(1, 0)
		},
	})
	if probe.Context == nil {
		t.Fatal("startup hook was not called")
	}
	if n := probe.doneCalls.Load(); n != 0 {
		t.Fatalf("startup consulted caller Done %d times", n)
	}
	if err := board.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	closeAndRemoveBoardDB(t, board)
}

type expiredBoardInit struct {
	context.Context
	done <-chan struct{}
}

func (expiredBoardInit) Deadline() (time.Time, bool) { return time.Unix(1, 0), true }
func (c expiredBoardInit) Done() <-chan struct{}     { return c.done }
func (expiredBoardInit) Err() error                  { return context.DeadlineExceeded }

func TestBoardDBInitializationDeadline(t *testing.T) {
	for _, mode := range []string{"ordinary", "staged"} {
		t.Run(mode, func(t *testing.T) {
			source := t.TempDir()
			seed, err := CreateBoardDB(source, boardDBFixture(), BoardDBOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if err := seed.Close(); err != nil {
				t.Fatal(err)
			}
			before := migrationTreeSnapshot(t, source)
			opts := BoardDBOptions{
				beforeSQLiteOpen: func(ctx context.Context, busyUntil time.Time) (context.Context, time.Time) {
					done := make(chan struct{})
					close(done)
					return expiredBoardInit{ctx, done}, busyUntil
				},
			}
			if mode == "staged" {
				parent := t.TempDir()
				var migrated bool
				migrated, err = MigrateLegacyBoardDir(source, filepath.Join(parent, "cache"), opts)
				if migrated {
					t.Fatal("published migration after initialization expired")
				}
				if entries, readErr := os.ReadDir(parent); readErr != nil || len(entries) != 0 {
					t.Fatalf("migration left cache or staging files: %v, err = %v", entries, readErr)
				}
			} else {
				var board *BoardDB
				board, err = OpenBoardDB(source, nil, opts)
				if board != nil {
					_ = board.Close()
					t.Fatal("opened board after initialization expired")
				}
			}
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "startup timeout") ||
				strings.Contains(err.Error(), "owning daemon") || strings.Contains(err.Error(), "manual rollback") {
				t.Fatalf("initialization deadline diagnostic = %v", err)
			}
			assertMigrationUnchanged(t, source, before)
			closeAndRemoveBoardDB(t, openTestBoardDB(t, source, nil, BoardDBOptions{}))
		})
	}
}

func TestBoardDBBusyExhaustionRetainsSQLiteCause(t *testing.T) {
	dir := t.TempDir()
	owner := openTestBoardDB(t, dir, boardDBFixture(), BoardDBOptions{})
	var probe boardSQLProbe
	second, err := OpenBoardDB(dir, nil, BoardDBOptions{
		beforeSQLiteOpen: func(ctx context.Context, _ time.Time) (context.Context, time.Time) {
			probe.Context = ctx
			return &probe, time.Unix(1, 0)
		},
	})
	if second != nil {
		_ = second.Close()
		t.Fatal("opened board with an active exclusive owner")
	}
	if probe.Context == nil || probe.doneCalls.Load() != 0 {
		t.Fatal("expected expired busy budget and no backoff")
	}
	var cause *sqlite.Error
	if !errors.As(err, &cause) {
		t.Fatalf("busy open lost SQLite cause: %v", err)
	}
	if code := cause.Code() & 0xff; code != sqlite3.SQLITE_BUSY && code != sqlite3.SQLITE_LOCKED {
		t.Fatalf("unexpected SQLite code %d: %v", code, err)
	}
	if !strings.Contains(err.Error(), "owning daemon") || strings.Contains(err.Error(), "manual rollback") ||
		errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("busy open diagnostic = %v", err)
	}
	closeAndRemoveBoardDB(t, owner)
}
