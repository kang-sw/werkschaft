package execjob

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestHostedCallReasonMigrationAndLegacyWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(hostedStoreSchema); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	// A baseline writer knows no additive columns.
	const insert = "INSERT INTO exec_jobs (id,legacy,owner,gen,tool,root,cwd,argv,command,shell,holder_id,pid,state,error,started_at,ended_at,notify,notice,stdin_bytes,written_combined,written_stdout,written_stderr) VALUES ('old',0,'lead',1,'exec.locked','','','[]','','','',0,'running','',1,0,0,'',0,0,0,0)"
	if _, err = db.Exec(insert); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	store := hostedStoreTestOpen(t, path)
	rows, err := store.Load()
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if rows[0].CallReason != "" {
		t.Fatal(rows[0])
	}
	row := rows[0]
	row.CallReason = "verify hosted storage"
	row.LockDomain = "domain"
	row.LockLane = "default"
	if err = store.Put(row); err != nil {
		t.Fatal(err)
	}
	// Legacy settlement names only known columns and preserves caller intent.
	if _, err = store.db.Exec("UPDATE exec_jobs SET state='exited',ended_at=2 WHERE id='old'"); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := hostedStoreTestOpen(t, path)
	rows, err = reopened.Load()
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	finish := lockFinish(rows[0], nil, nil)
	if finish.CallReason != row.CallReason || !rows[0].Terminal() {
		t.Fatalf("terminal metadata=%+v", finish)
	}
	var version int
	if err = reopened.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 1 {
		t.Fatalf("version=%d", version)
	}
}

type callReasonProjector struct {
	testLockProjector
	state string
}

func (p *callReasonProjector) Status(string, string) (string, int) {
	return p.state, 0
}

func TestHostedCallReasonActiveProjection(t *testing.T) {
	for _, state := range []string{"queued", "running"} {
		t.Run(state, func(t *testing.T) {
			p := &callReasonProjector{state: state}
			row := HostedJobRow{ID: "job", Owner: "lead", State: HostedRunning, LockDomain: "domain", LockLane: "default", CallReason: "verify projection"}
			h := &Hosted{opts: HostedOptions{Locks: p}, jobs: map[string]*hostedJob{"job": {row: row}}}
			h.syncLockJobs()
			if got := p.tracked["domain"].CallReason; got != row.CallReason {
				t.Fatalf("tracked reason=%q", got)
			}
			v := h.lockView(HostedView{HostedJobRow: row})
			if v.CallReason != row.CallReason || v.LockState != state {
				t.Fatalf("view=%+v", v)
			}
		})
	}
}
