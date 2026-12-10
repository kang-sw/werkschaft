package wsalerthistory

import (
	"database/sql"
	"errors"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"path/filepath"
	"sync"
	"testing"
	"time"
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
		if err != nil || e.Command.Status != status || e.Command.Revision < 4 || s.Ops() != before+1 {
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

func TestAlertCommandRevisionRollbackConversionAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), StoreName)
	s := openTest(t, path)
	recordTest(t, s, Entry{AlertID: "revision", Kind: KindCallUser, ReplyID: "lead", Command: &Command{Label: "Run", Line: "true", Status: "pending"}})
	claim, err := s.ClaimCommand("revision")
	if err != nil {
		t.Fatal(err)
	}
	rollback, err := s.CompleteCommand("revision", Command{Status: "pending"})
	if err != nil || rollback.Command.Revision <= claim.Command.Revision {
		t.Fatal(rollback, err)
	}
	retry, err := s.ClaimCommand("revision")
	if err != nil || retry.Command.Revision <= rollback.Command.Revision {
		t.Fatal(retry, err)
	}
	before := s.Ops()
	conversion, err := s.UpdateCommandExec("revision", "job")
	if err != nil || conversion.Command.Revision <= retry.Command.Revision || s.Ops() != before {
		t.Fatal(conversion, err)
	}
	duplicate, err := s.UpdateCommandExec("revision", "job")
	if err != nil || duplicate.Command.Revision != conversion.Command.Revision {
		t.Fatal(duplicate, err)
	}
	if _, err = s.UpdateCommandExec("revision", "different-job"); !errors.Is(err, ErrCommandConflict) {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	recovered := openTest(t, path)
	lost := recovered.Snapshot().Entries[0].Command
	if lost.Status != "lost" || lost.Revision <= conversion.Command.Revision {
		t.Fatalf("recovery regressed revision: %+v after %+v", lost, conversion.Command)
	}
	if err = recovered.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, path)
	if got := reopened.Snapshot().Entries[0].Command; got.Revision != lost.Revision {
		t.Fatalf("recovery revision was not durable: %+v", got)
	}
}

func TestAlertCommandWindowLegacyMigrations(t *testing.T) {
	for _, extended := range []bool{false, true} {
		t.Run(map[bool]string{false: "original-schema", true: "command-schema"}[extended], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), StoreName)
			db, err := sql.Open("sqlite", wssqlite.FileURI(path))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(schema); err != nil {
				t.Fatal(err)
			}
			if extended {
				// Exact pre-window extensions; using ensureExtensions here would hide
				// failures to migrate an already extended schema-v1 database.
				for _, col := range []string{"cmd_json TEXT NOT NULL DEFAULT ''", "cmd_status TEXT NOT NULL DEFAULT ''", "cmd_exec_id TEXT NOT NULL DEFAULT ''", "cmd_exit_code INTEGER", "cmd_error TEXT NOT NULL DEFAULT ''", "cmd_executed_at TEXT NOT NULL DEFAULT ''", "open_gen INTEGER NOT NULL DEFAULT 0", "worktree_root TEXT NOT NULL DEFAULT ''"} {
					if _, err = db.Exec("ALTER TABLE alert_history ADD COLUMN " + col); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err = db.Exec("INSERT INTO alert_history (alert_id,kind,urgency,reply_id,title,created_at) VALUES ('legacy','call_user','normal','lead','Request',?)", epoch.Format(time.RFC3339Nano)); err != nil {
				t.Fatal(err)
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				s := openTest(t, path, WithClock(func() time.Time { return epoch }))
				e, ok := s.Lookup("legacy")
				if !ok || e.DispatchedDaemonEpoch != "" || e.DispatchedCompactionCount != -1 {
					t.Fatalf("reopen %d: %+v found=%v", i, e, ok)
				}
				var version int
				if err = s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
					t.Fatal(version, err)
				}
				if err = s.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestAlertCommandWindowPersistenceAndRAMLookups(t *testing.T) {
	path := filepath.Join(t.TempDir(), StoreName)
	now := epoch
	s := openTest(t, path, WithClock(func() time.Time { return now }))
	for _, tc := range []struct {
		id, epoch   string
		count, want int
	}{
		{"window", "daemon", 7, 7}, {"zero", "daemon", 0, 0}, {"unavailable", "daemon", -1, -1}, {"normalize", "", 91, -1},
	} {
		e := recordTest(t, s, Entry{AlertID: tc.id, Kind: KindCallUser, ReplyID: "lead", DispatchedDaemonEpoch: tc.epoch, DispatchedCompactionCount: tc.count, Command: &Command{Label: "Run", Line: "true", Status: "pending"}})
		if e.DispatchedCompactionCount != tc.want {
			t.Fatal(e)
		}
	}
	if _, err := s.ClaimCommand("window"); err != nil {
		t.Fatal(err)
	}
	before := s.Ops()
	if _, err := s.UpdateCommandExec("window", "exec-window"); err != nil {
		t.Fatal(err)
	}
	if s.Ops() != before {
		t.Fatal("conversion wrote SQLite")
	}
	// Holding the writer lock proves these readers use the published snapshot.
	s.mu.Lock()
	found, ok := s.CommandByExec("exec-window")
	lookup, hit := s.Lookup("window")
	_, empty := s.CommandByExec("")
	_, unknown := s.CommandByExec("unknown")
	_, missing := s.Lookup("unknown")
	s.mu.Unlock()
	if !ok || !hit || empty || unknown || missing || found.Command.ExecID != "exec-window" || lookup.DispatchedCompactionCount != 7 || s.Ops() != before {
		t.Fatal(found, lookup, ok, hit, empty, unknown, missing)
	}
	found.Command.Label = "changed"
	reread, _ := s.CommandByExec("exec-window")
	if reread.Command.Label != "Run" {
		t.Fatal("lookup aliases published command")
	}
	zero := 0
	if _, err := s.CompleteCommand("window", Command{Status: "succeeded", ExecID: "exec-window", ExitCode: &zero}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, path, WithClock(func() time.Time { return now }))
	for _, tc := range []struct {
		id, epoch string
		count     int
	}{{"window", "daemon", 7}, {"zero", "daemon", 0}, {"unavailable", "daemon", -1}, {"normalize", "", -1}} {
		e, ok := s.Lookup(tc.id)
		if !ok || e.DispatchedDaemonEpoch != tc.epoch || e.DispatchedCompactionCount != tc.count {
			t.Fatal(e, ok)
		}
	}
	before = s.Ops()
	if e, ok := s.CommandByExec("exec-window"); !ok || e.Command.Status != "succeeded" {
		t.Fatal(e, ok)
	}
	now = now.Add(Retention + time.Second)
	if _, ok := s.Lookup("window"); ok {
		t.Fatal("expired alert found")
	}
	if _, ok := s.CommandByExec("exec-window"); ok {
		t.Fatal("expired command found")
	}
	if s.Ops() != before {
		t.Fatal("reads changed Ops")
	}
}
