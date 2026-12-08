package wsalerthistory

import (
	"database/sql"
	"errors"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"path/filepath"
	"sync"
	"testing"
)

func TestAlertCommandMigrationCASRecoveryAndLegacyWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), StoreName)
	// Construct the exact old schema, not a new-store approximation.
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s := openTest(t, path)
	c := &Command{Label: "Check", Line: "echo hello", Cwd: "/repo", Status: "pending"}
	recordTest(t, s, Entry{AlertID: "a", Kind: KindCallUser, ReplyID: "lead", Command: c, OpenGen: 42, WorktreeRoot: "/repo"})
	old := s.Snapshot()
	ops := s.Ops()
	var wg sync.WaitGroup
	wins := make(chan Entry, 16)
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, err := s.ClaimCommand("a")
			if err == nil {
				wins <- e
			} else {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(wins)
	close(errs)
	if len(wins) != 1 {
		t.Fatalf("claims=%d", len(wins))
	}
	for err := range errs {
		if !errors.Is(err, ErrCommandConflict) {
			t.Fatal(err)
		}
	}
	if s.Ops() != ops+1 || old.Entries[0].Command.Status != "pending" {
		t.Fatal("claim wrote more than once or mutated prior snapshot")
	}
	// A caller changing its snapshot must not modify a later store read.
	v := s.Snapshot()
	v.Entries[0].Command.Status = "corrupted"
	if s.Snapshot().Entries[0].Command.Status != "running" {
		t.Fatal("snapshot aliases command")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatal(version, err)
	}
	// Old binaries update only their explicit read/dismiss columns.
	if _, err = db.Exec("UPDATE alert_history SET read_at='read',dismissed_at='dismissed' WHERE alert_id='a'"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s2 := openTest(t, path)
	e := s2.Snapshot().Entries[0]
	if e.Command.Status != "lost" || e.Command.Line != "echo hello" || e.OpenGen != 42 || e.WorktreeRoot != "/repo" || e.ReadAt != "read" {
		t.Fatalf("recovered %+v command %+v", e, e.Command)
	}
	if _, err = s2.ClaimCommand("a"); !errors.Is(err, ErrCommandConflict) {
		t.Fatal(err)
	}
}

func TestAlertCommandCompletionAndNoopReads(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), StoreName))
	for _, status := range []string{"succeeded", "failed", "lost", "expired", "pending"} {
		recordTest(t, s, Entry{AlertID: status, Kind: KindCallUser, ReplyID: "r", Command: &Command{Status: "pending", Label: "Run", Line: "true"}})
		if _, err := s.ClaimCommand(status); err != nil {
			t.Fatal(err)
		}
		before := s.Ops()
		zero := 0
		e, err := s.CompleteCommand(status, Command{Status: status, ExecID: "job", ExitCode: &zero})
		if err != nil || e.Command.Status != status || s.Ops() != before+1 {
			t.Fatal(e, err)
		}
		for i := 0; i < 10; i++ {
			s.Snapshot()
		}
		if s.Ops() != before+1 {
			t.Fatal("snapshot writes")
		}
		_, err = s.ClaimCommand(status)
		if status == "pending" && err != nil {
			t.Fatal(err)
		}
		if status != "pending" && !errors.Is(err, ErrCommandConflict) {
			t.Fatal(status, err)
		}
	}
}
