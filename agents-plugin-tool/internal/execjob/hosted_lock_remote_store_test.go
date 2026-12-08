package execjob

import (
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsholder"
	"path/filepath"
	"reflect"
	"testing"
)

func TestHostedRemoteLockStoreT0OldReaderSettles(t *testing.T) {
	store, err := OpenHostedStore(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	root := t.TempDir()
	r := HostedJobRow{ID: "exec_old-reader-contract", Owner: "lead", Gen: 3, Tool: "exec.locked", Root: root, Cwd: root, RealRoot: root, RealCwd: root, Argv: []string{"echo", "payload"}, HolderID: "h000000000001", State: HostedRunning, LockDomain: uuid.NewString(), LockLane: "build", LockProfile: "builder", LockMode: "hold", LockETA: "1m", LockNotice: "notice", LockSync: []string{"src"}, LockFetch: []string{"logs"}, LockTimeoutSec: 1, RemoteCleanupState: RemoteCleanupAcked, LockOutcome: "timeout", LockFetchStatus: `{"state":"partial","fetched":["logs"],"missing":["coverage"]}`, LockExclusive: true, LockPriority: "user", LockJobBreakaway: true}
	if err = store.Put(r); err != nil {
		t.Fatal(err)
	}
	var old HostedJobRow
	var argv string
	var exit, signal any
	var tails [3][]byte
	rows, err := store.db.Query("SELECT " + preLockColumns + " FROM exec_jobs")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("old reader found no row")
	}
	err = rows.Scan(&old.ID, &old.Legacy, &old.Owner, &old.Gen, &old.Tool, &old.Root, &old.Cwd, &argv, &old.Command, &old.Shell,
		&old.HolderID, &old.PID, &old.State, &exit, &signal, &old.Error, &old.StartedAt, &old.EndedAt, &old.Notify, &old.Notice, &old.StdinBytes,
		&old.Written[StreamCombined], &old.Written[StreamStdout], &old.Written[StreamStderr], &tails[0], &tails[1], &tails[2], &old.RealRoot, &old.RealCwd)
	if err != nil {
		t.Fatal(err)
	}
	if err = rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(argv), &old.Argv); err != nil {
		t.Fatal(err)
	}
	if old.LockDomain != "" || old.ID != r.ID || !reflect.DeepEqual(old.Argv, r.Argv) {
		t.Fatalf("legacy decode = %+v", old)
	}
	mem := newMemHostedStore()
	mem.rows[old.ID] = old
	holders := newFakeExecHolders()
	session := json.RawMessage(fmt.Sprintf(`{"kind":"exec","exec_id":%q,"owner":"lead"}`, old.ID))
	holders.live[old.HolderID] = session
	holders.spawned[old.HolderID] = wsholder.SpawnSpec{Argv: old.Argv}
	h, err := NewHosted(HostedOptions{Holders: holders, Store: mem, Sessions: newFakeExecSessions(), ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	holders.sink = h
	h.Start()
	holders.exit(old.HolderID, 0)
	v, err := h.Get("lead", old.ID)
	if err != nil || v.State != HostedExited || v.LockState != "" {
		t.Fatalf("old reattach did not settle: %+v %v", v, err)
	}
	// Old UPDATE/UPSERT SET lists only known columns, preserving additive data.
	if _, err = store.db.Exec("UPDATE exec_jobs SET state=?, ended_at=? WHERE id=?", v.State, v.EndedAt, v.ID); err != nil {
		t.Fatal(err)
	}
	newRows, err := store.Load()
	if err != nil || len(newRows) != 1 {
		t.Fatalf("new reopen=%+v %v", newRows, err)
	}
	if got := newRows[0]; got.RemoteCleanupState != r.RemoteCleanupState || got.LockDomain != r.LockDomain || got.LockProfile != r.LockProfile || got.LockMode != r.LockMode || got.LockLane != r.LockLane || got.LockETA != r.LockETA || got.LockNotice != r.LockNotice || got.LockTimeoutSec != r.LockTimeoutSec || got.LockOutcome != r.LockOutcome || got.LockFetchStatus != r.LockFetchStatus || !got.LockExclusive || got.LockPriority != "user" || !got.LockJobBreakaway || !reflect.DeepEqual(got.LockSync, r.LockSync) || !reflect.DeepEqual(got.LockFetch, r.LockFetch) || got.State != HostedExited {
		t.Fatalf("T0 round trip=%+v", got)
	}
}
