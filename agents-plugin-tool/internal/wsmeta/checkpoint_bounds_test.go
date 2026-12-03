package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBoundedBackgroundCheckpoint(t *testing.T) {
	for _, ceiling := range []string{"writes", "age"} {
		t.Run(ceiling, func(t *testing.T) {
			now := time.Now()
			opts := Options{Now: func() time.Time { return now }, CheckpointIdle: time.Hour, CheckpointMaxWrites: -1, CheckpointMaxDirtyAge: -1}
			if ceiling == "writes" {
				opts.CheckpointMaxWrites = 3
			} else {
				opts.CheckpointMaxDirtyAge = time.Minute
			}
			s, err := Open(t.TempDir(), opts)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var limit int
			if err := s.db.QueryRowContext(context.Background(), "PRAGMA journal_size_limit").Scan(&limit); err != nil || limit != JournalSizeLimit {
				t.Fatalf("limit=%d err=%v", limit, err)
			}
			for cycle := 0; cycle < 3; cycle++ {
				for i := 0; i < 3; i++ {
					if err := s.write(context.Background(), relaxed, func(tx *sql.Tx) error {
						_, err := tx.ExecContext(context.Background(), "INSERT INTO meta(key,value) VALUES('checkpoint-test',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", i)
						return err
					}); err != nil {
						t.Fatal(err)
					}
					s.mu.Lock()
					if i == 1 && ceiling == "age" {
						s.firstDirtyAt = now.Add(-time.Minute)
					}
					s.mu.Unlock()
				}
				wstestutil.Wait(t, "background passive clears dirty writes", func() (bool, string) {
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.dirtyWrites == 0, "waiting for checkpoint"
				})
				info, err := os.Stat(s.Path() + "-wal")
				if err != nil {
					t.Fatal(err)
				}
				if info.Size() > JournalSizeLimit {
					t.Fatalf("WAL grew to %d", info.Size())
				}
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(s.Path() + "-wal"); !errors.Is(err, os.ErrNotExist) && (err != nil || info.Size() != 0) {
				t.Fatalf("WAL after close: %v %v", info, err)
			}
		})
	}
}

func TestCheckpointDueCannotBePostponed(t *testing.T) {
	now := time.Now()
	s := &Store{opts: Options{Now: func() time.Time { return now }, CheckpointIdle: time.Hour, CheckpointMaxDirtyAge: time.Minute, CheckpointMaxWrites: 3}}
	s.mu.Lock()
	s.armCheckpointLocked()
	first := s.firstDirtyAt
	due := s.checkpointDue
	now = now.Add(time.Second)
	s.armCheckpointLocked()
	if s.firstDirtyAt != first || s.checkpointDue != due {
		t.Error("dirty-age deadline moved")
	}
	s.armCheckpointLocked()
	urgent := s.checkpointDue
	now = now.Add(time.Second)
	s.armCheckpointLocked()
	if s.checkpointDue != urgent {
		t.Error("urgent callback was postponed")
	}
	s.closed = true
	s.checkpointTimer.Stop()
	s.mu.Unlock()
}

func TestCancelledReadDoesNotPinCheckpoint(t *testing.T) {
	s, err := Open(t.TempDir(), Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.read(ctx, func(q querier) error { t.Error("pre-cancelled read entered"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	var readErr error
	go func() {
		defer close(done)
		readErr = s.read(ctx, func(q querier) error {
			rows, err := q.QueryContext(ctx, "SELECT key FROM meta")
			if err != nil {
				return err
			}
			defer rows.Close()
			close(entered)
			<-release
			for rows.Next() {
			}
			return rows.Err()
		})
	}()
	wstestutil.WaitSignal(t, "read has active rows", entered)
	cancel()
	close(release)
	wstestutil.WaitSignal(t, "read finished", done)
	if readErr != nil {
		t.Fatal(readErr)
	}
	s.mu.Lock()
	err = s.checkpointModeLocked(context.Background(), "PASSIVE")
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Checkpoint(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// A separate reader holds a WAL snapshot so PASSIVE returns incomplete frame
// counts. Production uses EXCLUSIVE; NORMAL here exposes SQLite's busy result.
func TestCheckpointLogsIncompleteFrames(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "checkpoint.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	for _, query := range []string{"PRAGMA journal_mode=WAL", "CREATE TABLE sample(n)", "INSERT INTO sample VALUES(1)"} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback()
	var n int
	if err := reader.QueryRow("SELECT n FROM sample").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO sample VALUES(2)"); err != nil {
		t.Fatal(err)
	}
	var logs string
	s := &Store{db: db, dirtyWrites: 1, opts: Options{Logf: func(format string, args ...any) { logs += fmt.Sprintf(format, args...) }}}
	if err := s.checkpointModeLocked(context.Background(), "PASSIVE"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"passive", "busy=0", "log=", "checkpointed="} {
		if !strings.Contains(logs, want) {
			t.Fatalf("logs %q missing %q", logs, want)
		}
	}
	if s.dirtyWrites != 1 {
		t.Fatal("incomplete checkpoint cleared dirty state")
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := s.checkpointLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.dirtyWrites != 0 {
		t.Fatal("completed truncate retained dirty state")
	}
}
