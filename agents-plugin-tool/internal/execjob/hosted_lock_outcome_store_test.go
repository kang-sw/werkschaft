package execjob

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

func TestHostedLockOutcomeStoreReadsOldRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	// Create a version-1 database using the pre-addition schema. The new reader
	// must add defaulted columns, then read the old row without fabricated data.
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(hostedStoreSchema); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(fmt.Sprintf("PRAGMA user_version=%d", hostedStoreSchemaVersion)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO exec_jobs VALUES (
 'old',0,'lead',3,'exec.run','','','["echo"]','','','holder',1,'exited',0,NULL,'',1,2,0,'',0,0,0,0,NULL,NULL,NULL)`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenHostedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err := store.Load()
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	r := rows[0]
	if r.ID != "old" || r.LockTimeoutSec != 0 || r.LockOutcome != "" || r.LockFetchStatus != "" {
		t.Fatalf("old row=%+v", r)
	}
	// A pre-timeout INSERT ignores the new columns and gets the same defaults.
	if _, err = store.db.Exec(`INSERT INTO exec_jobs (` + preLockColumns + `) SELECT
 'old-insert',legacy,owner,gen,tool,root,cwd,argv,command,shell,
 holder_id,pid,state,exit_code,signal,error,started_at,ended_at,notify,notice,
 stdin_bytes,written_combined,written_stdout,written_stderr,tail_combined,tail_stdout,tail_stderr,real_root,real_cwd
 FROM exec_jobs WHERE id='old'`); err != nil {
		t.Fatal(err)
	}
	rows, err = store.Load()
	if err != nil || len(rows) != 2 {
		t.Fatalf("old insert rows=%+v err=%v", rows, err)
	}
	for _, r = range rows {
		if r.LockTimeoutSec != 0 || r.LockOutcome != "" || r.LockFetchStatus != "" {
			t.Fatalf("old insert=%+v", r)
		}
	}
}
