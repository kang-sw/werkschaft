package execjob

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestHostedStoreOriginMigratesV1AndSurvivesOldWriter: the origin column is
// added to a version-1 table without a version bump; an older daemon's row
// reads back empty (an agent's job), a stored OriginUser survives an older
// writer's named-column update and a reopen.
func TestHostedStoreOriginMigratesV1AndSurvivesOldWriter(t *testing.T) {
	if hostedStoreSchemaVersion != 1 {
		t.Fatalf("hostedStoreSchemaVersion = %d, want 1: origin is an additive column", hostedStoreSchemaVersion)
	}
	path := filepath.Join(t.TempDir(), "exec.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		hostedStoreSchema,
		"PRAGMA user_version=1",
		`INSERT INTO exec_jobs (
			id, legacy, owner, gen, tool, root, cwd, argv, command, shell,
			holder_id, pid, state, exit_code, signal, error, started_at, ended_at,
			notify, notice, stdin_bytes, written_combined, written_stdout,
			written_stderr, tail_combined, tail_stdout, tail_stderr
		) VALUES (
			'exec_old', 0, 'lead', 1, 'exec.run', '/repo', '/repo', '["true"]', '', '',
			'', 0, 'exited', 0, NULL, '', 1000, 1001,
			0, '', 0, 0, 0, 0, NULL, NULL, NULL
		)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := hostedStoreTestOpen(t, path)
	rows, err := s.Load()
	if err != nil || len(rows) != 1 || rows[0].Origin != "" {
		t.Fatalf("older daemon's row: %+v, %v", rows, err)
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("schema version %d, %v", version, err)
	}
	user := hostedStoreRunningRow("exec_user", 2000)
	user.Origin = OriginUser
	if err := s.Put(user); err != nil {
		t.Fatal(err)
	}
	// An older daemon settles the row through its own named columns only.
	if _, err := s.db.Exec("UPDATE exec_jobs SET state=?, ended_at=? WHERE id=?", HostedExited, 3000, user.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rows, err = hostedStoreTestOpen(t, path).Load()
	if err != nil || len(rows) != 2 {
		t.Fatalf("reopen: %+v, %v", rows, err)
	}
	if rows[0].ID != "exec_old" || rows[0].Origin != "" || rows[1].ID != user.ID || rows[1].Origin != OriginUser || rows[1].State != HostedExited {
		t.Fatalf("reopen origins: %+v", rows)
	}
}

// TestHostedOriginSurvivesARestart: a `!` job stays OriginUser across a
// daemon restart; an agent's job, an older daemon's empty origin and an
// unknown stored value all read back as OriginAgent.
func TestHostedOriginSurvivesARestart(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	user := fx.asyncJob(HostedLaunch{Origin: OriginUser})
	agent := fx.asyncJob(HostedLaunch{})
	for _, v := range []HostedView{user, agent} {
		fx.holders.exit(v.HolderID, 0)
	}
	for _, v := range []HostedView{user, agent} {
		eventuallyExec(t, "the stored end of "+v.ID, func() bool { row, ok := fx.store.row(v.ID); return ok && row.Terminal() })
	}
	if row, _ := fx.store.row(user.ID); row.Origin != OriginUser {
		t.Fatalf("stored user row origin = %q", row.Origin)
	}
	if row, _ := fx.store.row(agent.ID); row.Origin != "" {
		t.Fatalf("stored agent row origin = %q", row.Origin)
	}
	// Keep synthetic restored legacy rows within HistoryTTL.
	now := time.Now().UnixMilli()
	code := 0
	for _, legacy := range []struct{ id, origin string }{{"exec_legacy_empty", ""}, {"exec_legacy_unknown", "robot"}} {
		row := hostedStoreRunningRow(legacy.id, now-2)
		row.Owner, row.HolderID, row.State, row.ExitCode, row.EndedAt, row.Origin = "lead", "", HostedExited, &code, now-1, legacy.origin
		if err := fx.store.Put(row); err != nil {
			t.Fatal(err)
		}
	}
	_ = fx.h.Close()
	fx.open(time.Second)
	ids := func(origin string) []string {
		var out []string
		for _, s := range fx.h.JobsForOwners(map[string]bool{"lead": true}, origin) {
			out = append(out, s.ID)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(OriginUser); !slices.Equal(got, []string{user.ID}) {
		t.Fatalf("user jobs after restart = %v, want [%s]", got, user.ID)
	}
	wantAgent := []string{agent.ID, "exec_legacy_empty", "exec_legacy_unknown"}
	slices.Sort(wantAgent)
	if got := ids(OriginAgent); !slices.Equal(got, wantAgent) {
		t.Fatalf("agent jobs after restart = %v, want %v", got, wantAgent)
	}
	for _, s := range fx.h.JobsForOwners(map[string]bool{"lead": true}, "") {
		want := OriginAgent
		if s.ID == user.ID {
			want = OriginUser
		}
		if s.Origin != want {
			t.Fatalf("summary %s origin = %q, want %q", s.ID, s.Origin, want)
		}
	}
	// A rewrite after the restart keeps the restored origin.
	fx.h.mu.Lock()
	row := fx.h.rowLocked(fx.h.jobs[user.ID])
	fx.h.mu.Unlock()
	if row.Origin != OriginUser {
		t.Fatalf("restored job's row origin = %q", row.Origin)
	}
}
