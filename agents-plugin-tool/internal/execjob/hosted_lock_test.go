package execjob

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsholder"
)

type testLockProjector struct {
	mu        sync.Mutex
	tracked   map[string]LockMeta
	untracked []string
}

func (p *testLockProjector) Track(domain string, meta LockMeta) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tracked == nil {
		p.tracked = map[string]LockMeta{}
	}
	p.tracked[domain] = meta
}
func (p *testLockProjector) Untrack(domain string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.tracked, domain)
	p.untracked = append(p.untracked, domain)
}
func (p *testLockProjector) Status(string, string) (string, int) { return "queued", 2 }

func TestHostedLockWrapsOnlyTheSpawn(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	root := t.TempDir()
	profile := filepath.Join(root, "profile.json")
	if err := os.WriteFile(profile, []byte(`{"lanes":{"build":{"max_concurrent":2}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	projection := &testLockProjector{}
	fx.h.opts.LockBinary, fx.h.opts.LockRoot, fx.h.opts.LockProfileFile, fx.h.opts.Locks = "/native/ws-mcp", root, profile, projection
	// The payload must resolve on every OS's PATH rules (Windows has no
	// echo executable), so use this test binary's absolute path.
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	req := HostedLaunch{Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root, Argv: []string{payload, "payload argument"}, Display: "payload payload argument", Environ: os.Environ(), Async: true, Lock: &LockSpec{Lane: "BUILD", ETA: "15m"}}
	var approved HostedCall
	req.ApproveModel = func(_ context.Context, call HostedCall, _ bool) (bool, error) { approved = call; return true, nil }
	req.BindJob = func(string) error { return nil }
	v, err := fx.h.Launch(context.Background(), make(chan struct{}), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = uuid.Parse(v.LockDomain); err != nil {
		t.Fatal(err)
	}
	if v.LockLane != "build" || v.LockETA != "15m" || !strings.Contains(v.LockNotice, "max_concurrent=1") {
		t.Fatalf("metadata = %+v", v)
	}
	if v.LockState != "queued" || v.QueuePosition != 2 {
		t.Fatalf("view = %+v", v)
	}
	spawn := fx.holders.spawnOf(v.HolderID)
	want := []string{"/native/ws-mcp", "lock", "--domain", v.LockDomain, "--lane", "build", "--eta", "15m", "--lock-root", root, "--profile-file", profile, "--"}
	want = append(want, v.Argv...)
	if !reflect.DeepEqual(spawn.Argv, want) {
		t.Fatalf("spawn=%q want=%q", spawn.Argv, want)
	}
	if len(v.Argv) != 2 || v.Argv[1] != "payload argument" || strings.Contains(approved.Command, "--domain") || approved.Program != v.Argv[0] {
		t.Fatalf("payload approval=%+v row=%+v", approved, v)
	}
	if approved.Tool != "exec.locked" || approved.Command != req.Display {
		t.Fatalf("approval = %+v", approved)
	}
	if req.Lock.Lane != "BUILD" || req.Lock.Notice != "" {
		t.Fatal("request spec mutated")
	}
	stored, ok := fx.store.row(v.ID)
	if !ok || stored.LockDomain != v.LockDomain || stored.LockNotice != v.LockNotice {
		t.Fatalf("stored=%+v", stored)
	}
	projection.mu.Lock()
	meta := projection.tracked[v.LockDomain]
	projection.mu.Unlock()
	if meta.ExecID != v.ID || meta.Owner != "lead" || meta.Lane != "build" {
		t.Fatal(meta)
	}
	fx.holders.exit(v.HolderID, 0)
	ended, err := fx.h.Get("lead", v.ID)
	if err != nil || ended.LockState != "done" || ended.QueuePosition != 0 {
		t.Fatalf("ended=%+v %v", ended, err)
	}
	projection.mu.Lock()
	defer projection.mu.Unlock()
	if len(projection.untracked) != 1 || projection.untracked[0] != v.LockDomain {
		t.Fatal(projection.untracked)
	}
}

func TestHostedLockNeedsControllerBeforeApproval(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	_, err := fx.h.Launch(context.Background(), make(chan struct{}), HostedLaunch{Owner: "lead", Argv: []string{"echo"}, Lock: &LockSpec{}})
	if err == nil || !strings.Contains(err.Error(), "no lock controller binary configured") {
		t.Fatal(err)
	}
	if len(fx.sessions.approvals) != 0 || len(fx.h.jobs) != 0 {
		t.Fatal("missing controller reached admission")
	}
}

// This is the pre-lock SELECT/decoder contract, frozen independently of the
// current scanHostedRow: an older daemon names only its known columns.
const preLockColumns = `id, legacy, owner, gen, tool, root, cwd, argv, command, shell,
	holder_id, pid, state, exit_code, signal, error, started_at, ended_at,
	notify, notice, stdin_bytes, written_combined, written_stdout,
	written_stderr, tail_combined, tail_stdout, tail_stderr, real_root, real_cwd`

func TestHostedLockStoreT0OldReaderSettles(t *testing.T) {
	store, err := OpenHostedStore(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	root := t.TempDir()
	r := HostedJobRow{ID: "exec_old-reader-contract", Owner: "lead", Gen: 3, Tool: "exec.locked", Root: root, Cwd: root, RealRoot: root, RealCwd: root, Argv: []string{"echo", "payload"}, HolderID: "h000000000001", State: HostedRunning, LockDomain: uuid.NewString(), LockLane: "build", LockProfile: "", LockETA: "1m", LockNotice: "notice", LockSync: []string{"src"}, LockFetch: []string{"logs"}, LockTimeoutSec: 1, LockOutcome: "timeout", LockFetchStatus: `{"state":"partial","fetched":["logs"],"missing":["coverage"]}`}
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
	if got := newRows[0]; got.LockDomain != r.LockDomain || got.LockLane != r.LockLane || got.LockETA != r.LockETA || got.LockNotice != r.LockNotice || got.LockTimeoutSec != r.LockTimeoutSec || got.LockOutcome != r.LockOutcome || got.LockFetchStatus != r.LockFetchStatus || !reflect.DeepEqual(got.LockSync, r.LockSync) || !reflect.DeepEqual(got.LockFetch, r.LockFetch) || got.State != HostedExited {
		t.Fatalf("T0 round trip=%+v", got)
	}
}
