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

// Fake holders in these unit tests never create an OS domain.
func (p *testLockProjector) FenceDomain(context.Context, string, string) (bool, error) {
	return true, nil
}

func (p *testLockProjector) Status(string, string) (string, int) { return "queued", 2 }

func TestHostedLockWrapsOnlyTheSpawn(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	root := t.TempDir()
	profile := filepath.Join(root, "profile.json")
	if err := os.WriteFile(profile, []byte(`{"lanes":{"build":{"max_concurrent":2,"max_cores":4}}}`), 0600); err != nil {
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
	req := HostedLaunch{Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root, Argv: []string{payload, "payload argument"}, Display: "payload payload argument", Environ: os.Environ(), Async: true, Lock: &LockSpec{Lane: "BUILD", ETA: "15m", CallReason: "verify the lock change"}}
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
	if v.LockLane != "build" || v.LockETA != "15m" || !strings.Contains(v.LockNotice, "reserved resource controls") {
		t.Fatalf("metadata = %+v", v)
	}
	if v.LockState != "queued" || v.QueuePosition != 2 {
		t.Fatalf("view = %+v", v)
	}
	spawn := fx.holders.spawnOf(v.HolderID)
	want := []string{"/native/ws-mcp", "lock", "--domain", v.LockDomain, "--lane", "build", "--eta", "15m", "--owner", "lead", "--lock-root", root, "--profile-file", profile, "--"}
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
	if meta.ExecID != v.ID || meta.Owner != "lead" || meta.Lane != "build" || meta.CallReason != "verify the lock change" {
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

func TestHostedLockOmitsEmptyOwner(t *testing.T) {
	h := &Hosted{opts: HostedOptions{LockBinary: "ws-mcp"}}
	row := HostedJobRow{LockDomain: uuid.NewString(), LockLane: "default"}
	got, err := h.lockedArgv(row, []string{"tool", "--owner", "payload"}, &LockSpec{}, "", "")
	want := []string{"ws-mcp", "lock", "--domain", row.LockDomain, "--lane", "default", "--", "tool", "--owner", "payload"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("argv=%q err=%v want=%q", got, err, want)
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
	r := HostedJobRow{ID: "exec_old-reader-contract", Owner: "lead", Gen: 3, Tool: "exec.locked", Root: root, Cwd: root, RealRoot: root, RealCwd: root, Argv: []string{"echo", "payload"}, HolderID: "h000000000001", State: HostedRunning, LockDomain: uuid.NewString(), LockLane: "build", LockProfile: "", LockETA: "1m", LockNotice: "notice", LockSync: []string{"src"}, LockFetch: []string{"logs"}, LockTimeoutSec: 1, LockOutcome: "timeout", LockFetchStatus: `{"state":"partial","fetched":["logs"],"missing":["coverage"]}`, LockExclusive: true, LockPriority: "user", LockJobBreakaway: true, CallReason: "build tests"}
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
	if got := newRows[0]; got.LockDomain != r.LockDomain || got.LockLane != r.LockLane || got.LockETA != r.LockETA || got.LockNotice != r.LockNotice || got.LockTimeoutSec != r.LockTimeoutSec || got.LockOutcome != r.LockOutcome || got.LockFetchStatus != r.LockFetchStatus || !got.LockExclusive || got.LockPriority != "user" || !got.LockJobBreakaway || got.CallReason != r.CallReason || !reflect.DeepEqual(got.LockSync, r.LockSync) || !reflect.DeepEqual(got.LockFetch, r.LockFetch) || got.State != HostedExited {
		t.Fatalf("T0 round trip=%+v", got)
	}
}

func TestHostedLockWave2aOptionsPropagation(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	root := t.TempDir()
	projection := &testLockProjector{}
	fx.h.opts.LockBinary, fx.h.opts.LockRoot, fx.h.opts.LockProfileFile, fx.h.opts.Locks = "/native/ws-mcp", root, filepath.Join(root, "absent"), projection
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.h.Launch(context.Background(), make(chan struct{}), HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root, Argv: []string{payload},
		Environ: os.Environ(), Async: true, Lock: &LockSpec{Lane: "build", Priority: "urgent"},
	}); err == nil || !strings.Contains(err.Error(), "invalid priority") {
		t.Fatalf("expected invalid priority rejection, got %v", err)
	}
	if len(fx.sessions.approvals) != 0 || len(fx.h.jobs) != 0 {
		t.Fatal("invalid priority reached admission")
	}
	req := HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root, Argv: []string{payload, "arg"},
		Display: "payload arg", Environ: os.Environ(), Async: true,
		Lock: &LockSpec{Lane: "build", Exclusive: true, Priority: "user", JobBreakaway: true},
	}
	req.ApproveModel = func(_ context.Context, _ HostedCall, _ bool) (bool, error) { return true, nil }
	req.BindJob = func(string) error { return nil }
	v, err := fx.h.Launch(context.Background(), make(chan struct{}), req)
	if err != nil {
		t.Fatal(err)
	}
	if !v.LockExclusive || v.LockPriority != "user" || !v.LockJobBreakaway {
		t.Fatalf("view=%+v", v)
	}
	spawn := fx.holders.spawnOf(v.HolderID)
	want := []string{"/native/ws-mcp", "lock", "--domain", v.LockDomain, "--lane", "build", "--exclusive", "--priority", "user", "--owner", "lead", "--job-breakaway", "--lock-root", root, "--profile-file", filepath.Join(root, "absent"), "--"}
	want = append(want, v.Argv...)
	if !reflect.DeepEqual(spawn.Argv, want) {
		t.Fatalf("spawn=%q want=%q", spawn.Argv, want)
	}
	var session hostedHolderSession
	fx.holders.mu.Lock()
	err = json.Unmarshal(fx.holders.launched[v.HolderID].Session, &session)
	fx.holders.mu.Unlock()
	if err != nil || !session.LockExclusive || session.LockPriority != "user" || !session.LockJobBreakaway {
		t.Fatalf("session=%+v err=%v", session, err)
	}
	projection.mu.Lock()
	meta := projection.tracked[v.LockDomain]
	projection.mu.Unlock()
	if !meta.Exclusive || meta.Priority != "user" || !meta.JobBreakaway {
		t.Fatalf("meta=%+v", meta)
	}
	sum := fx.h.Jobs("lead")[0]
	if !sum.LockExclusive || sum.LockPriority != "user" || !sum.LockJobBreakaway {
		t.Fatalf("summary=%+v", sum)
	}
	finish := lockFinish(v.HostedJobRow, v.LockSync, v.LockFetch)
	if !finish.Exclusive || finish.Priority != "user" || !finish.JobBreakaway {
		t.Fatalf("finish=%+v", finish)
	}
	fx.holders.exit(v.HolderID, 0)
}

func TestHostedLockCallReasonJSONAndSQLiteRestore(t *testing.T) {
	withReason := LockSpec{Lane: "build", CallReason: "verify lock call_reason"}
	raw, err := json.Marshal(withReason)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"call_reason":"verify lock call_reason"`) {
		t.Fatalf("marshal with CallReason = %s", raw)
	}
	var decoded LockSpec
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.CallReason != "verify lock call_reason" {
		t.Fatalf("unmarshal CallReason = %q", decoded.CallReason)
	}
	withoutReason, err := json.Marshal(LockSpec{Lane: "build"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withoutReason), "call_reason") {
		t.Fatalf("empty CallReason not omitted: %s", withoutReason)
	}

	root := t.TempDir()
	dbPath := filepath.Join(root, "exec.sqlite")
	store := hostedStoreTestOpen(t, dbPath)
	holders := newFakeExecHolders()
	sessions := newFakeExecSessions()
	projection := &testLockProjector{}
	exitDir := filepath.Join(root, "exits")

	h, err := NewHosted(HostedOptions{
		Holders:         holders,
		Store:           store,
		Sessions:        sessions,
		ExitDir:         exitDir,
		Window:          time.Hour,
		LockBinary:      "/native/ws-mcp",
		LockRoot:        root,
		LockProfileFile: filepath.Join(root, "absent"),
		Locks:           projection,
	})
	if err != nil {
		t.Fatal(err)
	}
	holders.mu.Lock()
	holders.sink = h
	holders.mu.Unlock()
	h.Start()

	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	req := HostedLaunch{
		Owner:   "lead",
		Tool:    "exec.locked",
		Root:    root,
		Cwd:     root,
		Argv:    []string{payload, "payload"},
		Display: "payload",
		Environ: os.Environ(),
		Async:   true,
		Lock:    &LockSpec{Lane: "build", CallReason: "persist lock reason"},
	}
	req.ApproveModel = func(_ context.Context, _ HostedCall, _ bool) (bool, error) { return true, nil }
	req.BindJob = func(string) error { return nil }
	v, err := h.Launch(context.Background(), make(chan struct{}), req)
	if err != nil {
		t.Fatal(err)
	}
	if v.CallReason != "persist lock reason" {
		t.Fatalf("launch view CallReason = %q", v.CallReason)
	}
	stored, err := store.Load()
	if err != nil || len(stored) != 1 || stored[0].CallReason != "persist lock reason" {
		t.Fatalf("stored rows = %+v, err = %v", stored, err)
	}
	projection.mu.Lock()
	meta := projection.tracked[v.LockDomain]
	projection.mu.Unlock()
	if meta.CallReason != "persist lock reason" {
		t.Fatalf("initial projection CallReason = %q", meta.CallReason)
	}

	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopenedStore := hostedStoreTestOpen(t, dbPath)
	reopenedProjection := &testLockProjector{}
	var finished LockFinish
	reopened, err := NewHosted(HostedOptions{
		Holders:         holders,
		Store:           reopenedStore,
		Sessions:        sessions,
		ExitDir:         exitDir,
		Window:          time.Hour,
		LockBinary:      "/native/ws-mcp",
		LockRoot:        root,
		LockProfileFile: filepath.Join(root, "absent"),
		Locks:           reopenedProjection,
		LockFinished:    func(f LockFinish) { finished = f },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	holders.mu.Lock()
	holders.sink = reopened
	holders.mu.Unlock()
	reopened.Start()

	reopenedProjection.mu.Lock()
	restoredMeta := reopenedProjection.tracked[v.LockDomain]
	reopenedProjection.mu.Unlock()
	if restoredMeta.ExecID != v.ID || restoredMeta.CallReason != "persist lock reason" {
		t.Fatalf("restored projection = %+v", restoredMeta)
	}
	holders.exit(v.HolderID, 0)
	if finished.ExecID != v.ID || finished.CallReason != "persist lock reason" {
		t.Fatalf("finished = %+v", finished)
	}
}
