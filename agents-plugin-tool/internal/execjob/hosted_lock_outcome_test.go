package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func launchOutcomeJob(t *testing.T, fx *hostedFixture, spec *LockSpec) HostedView {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fx.h.opts.LockBinary = "/native/ws-mcp"
	fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")
	v, err := fx.launch(context.Background(), nil, HostedLaunch{
		Tool: "exec.locked", Argv: []string{binary, "payload"}, Environ: os.Environ(), Async: true, Lock: spec,
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestHostedLockOutcomeTrailers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trailer func(string) string
		exit    int
		want    string
		fetch   bool
	}{
		{"timeout124", func(d string) string {
			return wslock.FormatResult(d, wslock.OutcomeTimeout, 124, &wslock.FetchStatus{State: wslock.FetchPartial, Fetched: []string{"logs"}, Missing: []string{"coverage"}})
		}, 124, wslock.OutcomeTimeout, true},
		{"payload124", func(d string) string { return wslock.FormatResult(d, wslock.OutcomeFail, 124, nil) }, 124, wslock.OutcomeFail, false},
		{"wrong_uuid", func(string) string { return wslock.FormatResult(uuid.NewString(), wslock.OutcomeTimeout, 124, nil) }, 124, wslock.OutcomeFail, false},
		{"exit_mismatch", func(d string) string { return wslock.FormatResult(d, wslock.OutcomeTimeout, 124, nil) }, 7, wslock.OutcomeFail, false},
		{"last_mismatch", func(d string) string {
			return wslock.FormatResult(d, wslock.OutcomeTimeout, 124, nil) + wslock.FormatResult(d, wslock.OutcomePass, 0, nil)
		}, 124, wslock.OutcomeFail, false},
		{"late_output", func(d string) string {
			return "partial payload" + wslock.FormatResult(d, wslock.OutcomeTimeout, 124, nil) + "late payload flush\n"
		}, 124, wslock.OutcomeTimeout, false},
		{"missing", func(string) string { return "ordinary stderr\n" }, 0, wslock.OutcomePass, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build", TimeoutSec: 1})
			fx.holders.out(v.HolderID, "stderr", tc.trailer(v.LockDomain))
			fx.holders.exit(v.HolderID, tc.exit)
			got, err := fx.h.Get("lead", v.ID)
			if err != nil || got.LockOutcome != tc.want || got.LockTimeoutSec != 1 {
				t.Fatalf("view=%+v err=%v", got, err)
			}
			row, ok := fx.store.row(v.ID)
			if !ok || row.LockOutcome != tc.want || row.LockTimeoutSec != 1 {
				t.Fatalf("stored=%+v", row)
			}
			if tc.fetch {
				if got.FetchStatus == nil || got.FetchStatus.State != wslock.FetchPartial || !reflect.DeepEqual(got.FetchStatus.Fetched, []string{"logs"}) {
					t.Fatalf("fetch=%+v", got.FetchStatus)
				}
				if !json.Valid([]byte(row.LockFetchStatus)) {
					t.Fatalf("fetch JSON=%q", row.LockFetchStatus)
				}
			} else if got.FetchStatus != nil {
				t.Fatalf("unexpected fetch=%+v", got.FetchStatus)
			}
		})
	}
}

func TestHostedLockTimeoutArgumentAndValidation(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build", TimeoutSec: 1})
	spawn := fx.holders.spawnOf(v.HolderID)
	found := false
	for i, arg := range spawn.Argv {
		if arg == "--timeout" && i+1 < len(spawn.Argv) && spawn.Argv[i+1] == "1s" {
			found = true
		}
	}
	if !found {
		t.Fatalf("timeout argv=%q", spawn.Argv)
	}
	fx.holders.exit(v.HolderID, 0)
	for _, sec := range []int{-1, wslock.MaxTimeoutSec + 1} {
		before := len(fx.h.jobs)
		_, err := fx.launch(context.Background(), nil, HostedLaunch{Lock: &LockSpec{TimeoutSec: sec}, Async: true})
		if err == nil || len(fx.h.jobs) != before {
			t.Fatalf("timeout %d err=%v jobs=%d", sec, err, len(fx.h.jobs))
		}
	}
}

type outcomeProjector struct {
	testLockProjector
	outcomeMu      sync.Mutex
	state, outcome string
	clearOnUntrack bool
}

func (p *outcomeProjector) Status(string, string) (string, int) { return p.state, 0 }
func (p *outcomeProjector) LockOutcome(string) string {
	p.outcomeMu.Lock()
	defer p.outcomeMu.Unlock()
	return p.outcome
}
func (p *outcomeProjector) Untrack(d string) {
	p.testLockProjector.Untrack(d)
	p.outcomeMu.Lock()
	defer p.outcomeMu.Unlock()
	if p.clearOnUntrack {
		p.outcome = ""
	}
}

func TestHostedLockOutcomeStopClassificationAndFence(t *testing.T) {
	for _, tc := range []struct{ state, trailer, source, want string }{
		{"queued", "", "", wslock.OutcomeCancelled},
		{"running", "", "", wslock.OutcomeStopped},
		{"syncing", "", "", wslock.OutcomeStopped},
		{"fetching", "", "", wslock.OutcomeStopped},
		{"running", wslock.OutcomeTimeout, "", wslock.OutcomeTimeout},
		{"running", wslock.OutcomeFail, wslock.OutcomeFenced, wslock.OutcomeFenced},
	} {
		t.Run(tc.state+tc.trailer+tc.source, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			p := &outcomeProjector{state: tc.state, outcome: tc.source, clearOnUntrack: true}
			fx.h.opts.Locks = p
			v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build"})
			// Stop observes the projection before holder shutdown changes it. A trailer
			// emitted by shutdown must outrank the fallback sampled at stop admission.
			fx.holders.beforeStop = func(id string) {
				if tc.trailer != "" {
					fx.holders.out(id, "stderr", wslock.FormatResult(v.LockDomain, tc.trailer, 124, nil))
					fx.holders.exit(id, 124)
				}
			}
			got, err := fx.h.Stop("lead", v.ID)
			if err != nil || got.LockOutcome != tc.want {
				t.Fatalf("view=%+v err=%v", got, err)
			}
			row, _ := fx.store.row(v.ID)
			if row.LockOutcome != tc.want {
				t.Fatalf("stored=%+v", row)
			}
		})
	}
}

func TestHostedLockFinishedAfterPersistenceOnce(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	var calls atomic.Int32
	var received LockFinish
	fx.h.opts.LockFinished = func(f LockFinish) {
		if n := calls.Add(1); n != 1 {
			t.Errorf("callback count=%d", n)
		}
		row, ok := fx.store.row(f.ExecID)
		if !ok || !row.Terminal() || row.LockOutcome != f.Outcome {
			t.Errorf("callback preceded persistence: %+v", row)
		}
		// Reenter both Hosted and the save boundary: neither mutex may be held.
		fx.h.mu.Lock()
		j := fx.h.jobs[f.ExecID]
		fx.h.mu.Unlock()
		if !j.saveMu.TryLock() {
			t.Error("save mutex held in callback")
		} else {
			j.saveMu.Unlock()
		}
		_, err := fx.h.Get(f.Owner, f.ExecID)
		if err != nil {
			t.Error(err)
		}
		received = f
	}
	v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build", Profile: "builder", TimeoutSec: 1, Sync: []string{"src"}, Fetch: []string{"logs"}, CallReason: "finish callback reason"})
	fx.holders.out(v.HolderID, "stderr", wslock.FormatResult(v.LockDomain, wslock.OutcomeTimeout, 124, &wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"logs"}}))
	// A failed terminal write must not fire; the durable ack retries it.
	fx.store.failPut = func(r HostedJobRow) bool { return r.Terminal() }
	fx.holders.exit(v.HolderID, 124)
	if calls.Load() != 0 {
		t.Fatal("callback fired for failed persistence")
	}
	fx.store.mu.Lock()
	fx.store.failPut = nil
	fx.store.mu.Unlock()
	session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: v.ID})
	desc := wsholder.Descriptor{ID: v.HolderID, Session: session}
	for i := 0; i < 2; i++ {
		if err := fx.h.HolderGoneDurable(desc, wsholder.Exit{}); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 || received.ExecID != v.ID || received.Owner != "lead" || received.Domain != v.LockDomain || received.Lane != "build" || received.Profile != "builder" || received.Outcome != wslock.OutcomeTimeout || received.CallReason != "finish callback reason" || received.TimeoutSec != 1 || received.ExitCode == nil || *received.ExitCode != 124 || received.StartedAt.IsZero() || received.FinishedAt.IsZero() || received.Command == "" || received.Cwd == "" || !reflect.DeepEqual(received.Sync, []string{"src"}) || !reflect.DeepEqual(received.Fetch, []string{"logs"}) || received.FetchStatus == nil {
		t.Fatalf("calls=%d finish=%+v", calls.Load(), received)
	}
	// Previously persisted terminal rows do not emit another finish on restart.
	fx.h.Close()
	fx.open(time.Hour)
	fx.h.opts.LockFinished = func(f LockFinish) { assertLockFinishUnlocked(t, fx, f); calls.Add(1) }
	fx.h.Start()
	if calls.Load() != 1 {
		t.Fatal("restored terminal emitted again")
	}
}

func TestHostedLockOutcomeSettlementPaths(t *testing.T) {
	for _, path := range []string{"holder_gone", "exit_copy", "lost", "stop_fallback", "failed_start"} {
		t.Run(path, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			var calls atomic.Int32
			fx.h.opts.LockFinished = func(f LockFinish) { assertLockFinishUnlocked(t, fx, f); calls.Add(1) }
			if path == "failed_start" {
				fx.h.opts.LockBinary = "/native/ws-mcp"
				fx.holders.spawnErr = errors.New("spawn refused")
				binary, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				v, err := fx.launch(context.Background(), nil, HostedLaunch{Argv: []string{binary}, Environ: os.Environ(), Lock: &LockSpec{}, Async: true})
				if err == nil || v.LockOutcome != wslock.OutcomeFail || calls.Load() != 1 {
					t.Fatalf("failed start=%+v %v calls=%d", v, err, calls.Load())
				}
				return
			}
			fx.h.opts.Locks = &outcomeProjector{state: "queued"}
			v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build", TimeoutSec: 1})
			fx.h.mu.Lock()
			j := fx.h.jobs[v.ID]
			fx.h.mu.Unlock()
			code := 124
			want := wslock.OutcomeTimeout
			if path != "lost" && path != "stop_fallback" {
				fx.holders.out(v.HolderID, "stderr", wslock.FormatResult(v.LockDomain, want, code, nil))
			}
			switch path {
			case "holder_gone":
				session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: v.ID})
				fx.h.HolderGone(wsholder.Descriptor{ID: v.HolderID, Session: session}, wsholder.Exit{ExitCode: &code})
			case "exit_copy":
				raw, _ := json.Marshal(wsholder.Exit{ExitCode: &code})
				if err := os.WriteFile(fx.h.exitCopyPath(v.ID), raw, 0600); err != nil {
					t.Fatal(err)
				}
				if !fx.h.endFromExitCopy(j, true) {
					t.Fatal("copy not settled")
				}
			case "lost":
				want = wslock.OutcomeFail
				fx.h.endFromExitCopy(j, true)
			case "stop_fallback":
				want = wslock.OutcomeCancelled
				fx.holders.mu.Lock()
				delete(fx.holders.live, v.HolderID)
				fx.holders.mu.Unlock()
				if _, err := fx.h.Stop("lead", v.ID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := fx.h.Get("lead", v.ID)
			if err != nil || got.LockOutcome != want || calls.Load() != 1 {
				t.Fatalf("settled=%+v %v calls=%d", got, err, calls.Load())
			}
		})
	}
}

func TestHostedLockOutcomeReattach(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer func() { fx.h.Close() }()
	v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build", Profile: "builder", TimeoutSec: 1, Sync: []string{"src"}, Fetch: []string{"logs"}, CallReason: "reattach lock reason"})
	if err := fx.h.Close(); err != nil {
		t.Fatal(err)
	}
	fx.open(time.Hour)
	var calls atomic.Int32
	fx.h.opts.LockFinished = func(f LockFinish) {
		calls.Add(1)
		assertLockFinishUnlocked(t, fx, f)
		if f.TimeoutSec != 1 || f.Outcome != wslock.OutcomeTimeout || f.CallReason != "reattach lock reason" || !reflect.DeepEqual(f.Sync, []string{"src"}) || !reflect.DeepEqual(f.Fetch, []string{"logs"}) {
			t.Errorf("reattached finish=%+v", f)
		}
	}
	fx.holders.out(v.HolderID, "stderr", wslock.FormatResult(v.LockDomain, wslock.OutcomeTimeout, 124, nil)+"late replay output\n")
	fx.holders.exit(v.HolderID, 124)
	got, err := fx.h.Get("lead", v.ID)
	if err != nil || got.LockTimeoutSec != 1 || got.LockOutcome != wslock.OutcomeTimeout || calls.Load() != 1 {
		t.Fatalf("reattached=%+v %v calls=%d", got, err, calls.Load())
	}
}

func TestHostedLockOutcomeStopBeforeSpawn(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	var calls atomic.Int32
	fx.h.opts.LockBinary = "/native/ws-mcp"
	fx.h.opts.LockFinished = func(f LockFinish) {
		assertLockFinishUnlocked(t, fx, f)
		calls.Add(1)
		if f.Outcome != wslock.OutcomeCancelled {
			t.Errorf("finish=%+v", f)
		}
	}
	fx.holders.beforeLaunch = func() {
		fx.h.mu.Lock()
		var id string
		for key := range fx.h.jobs {
			id = key
		}
		fx.h.mu.Unlock()
		got, err := fx.h.Stop("lead", id)
		if err != nil || got.LockOutcome != wslock.OutcomeCancelled {
			t.Errorf("early stop=%+v %v", got, err)
		}
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	got, err := fx.launch(context.Background(), nil, HostedLaunch{Tool: "exec.locked", Argv: []string{binary}, Environ: os.Environ(), Async: true, Lock: &LockSpec{}})
	if !errors.Is(err, errClosedBeforeStart) || got.LockOutcome != wslock.OutcomeCancelled || calls.Load() != 1 {
		t.Fatalf("launch early stop=%+v %v calls=%d", got, err, calls.Load())
	}
}

func assertLockFinishUnlocked(t *testing.T, fx *hostedFixture, f LockFinish) {
	t.Helper()
	if !fx.h.mu.TryLock() {
		t.Error("Hosted mutex held in callback")
		return
	}
	j := fx.h.jobs[f.ExecID]
	fx.h.mu.Unlock()
	if j == nil {
		t.Error("callback job missing")
		return
	}
	if !j.saveMu.TryLock() {
		t.Error("save mutex held in callback")
		return
	}
	j.saveMu.Unlock()
	if _, err := fx.h.Get(f.Owner, f.ExecID); err != nil {
		t.Errorf("callback Get: %v", err)
	}
}

func TestHostedLockFenceReconcilesSettledRow(t *testing.T) {
	for _, success := range []bool{false, true} {
		t.Run(map[bool]string{false: "denied", true: "success"}[success], func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			p := &outcomeProjector{}
			fx.h.opts.Locks = p
			v := launchOutcomeJob(t, fx, &LockSpec{Lane: "build"})
			// Pending projection attribution is empty while completion settles exit 0.
			fx.holders.exit(v.HolderID, 0)
			got, err := fx.h.Get("lead", v.ID)
			if err != nil || got.LockOutcome != "pass" {
				t.Fatal(got, err)
			}
			want := "pass"
			if success {
				want = "fenced"
				finish, err := fx.h.CommitLockFence(v.LockDomain)
				if err != nil || finish == nil || finish.Outcome != want {
					t.Fatal(finish, err)
				}
			}
			got, err = fx.h.Get("lead", v.ID)
			row, ok := fx.store.row(v.ID)
			if err != nil || got.LockOutcome != want || !ok || row.LockOutcome != want {
				t.Fatal(got, row, err)
			}
			// The persisted row alone must retain attribution after projection loss.
			p.outcomeMu.Lock()
			p.outcome = ""
			p.outcomeMu.Unlock()
			fx.h.mu.Lock()
			fx.h.jobs[v.ID].row = row
			fx.h.mu.Unlock()
			got, err = fx.h.Get("lead", v.ID)
			if err != nil || got.LockOutcome != want {
				t.Fatal(got, err)
			}
		})
	}
}

func TestHostedLockViewPreservesTerminalWake(t *testing.T) {
	for _, state := range []string{"done", "stopped"} {
		h := &Hosted{opts: HostedOptions{Locks: &outcomeProjector{state: state}}}
		v := h.lockView(HostedView{HostedJobRow: HostedJobRow{State: HostedRunning, LockDomain: "domain", LockLane: "heavy", LockProfile: "build"}})
		if v.LockState != state || v.QueuePosition != 0 {
			t.Fatalf("view=%+v", v)
		}
	}
}

func remoteFenceStoredRow(t *testing.T, store *sqliteGateStore, domain string) HostedJobRow {
	t.Helper()
	rows, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.LockDomain == domain {
			return row
		}
	}
	t.Fatalf("stored row for domain %s missing in %+v", domain, rows)
	return HostedJobRow{}
}

func waitRemoteTerminal(t *testing.T, store *sqliteGateStore, domain string) {
	t.Helper()
	wstestutil.Wait(t, "remote gate job terminal", func() (bool, string) {
		rows, err := store.Load()
		if err != nil {
			return false, err.Error()
		}
		for _, row := range rows {
			if row.LockDomain == domain && row.Terminal() {
				return true, ""
			}
		}
		return false, "not terminal"
	})
}

func TestHostedRemoteLockFenceDurableCommit(t *testing.T) {
	setup := func(t *testing.T) (*Hosted, *sqliteGateStore, *fakeExecHolders, *cleanupGateProjector, HostedView) {
		t.Helper()
		dir := t.TempDir()
		sink := &cleanupGateProjector{}
		h, store, holders, _ := newSQLiteGateHosted(t, filepath.Join(dir, "jobs.db"), filepath.Join(dir, "exits"), sink)
		v, err := h.Launch(context.Background(), nil, newRemoteLaunchReq(t))
		if err != nil {
			t.Fatal(err)
		}
		return h, store, holders, sink, v
	}

	t.Run("late_terminal_exact_binding", func(t *testing.T) {
		h, store, holders, sink, v := setup(t)
		domain := v.LockDomain
		holders.exit(v.HolderID, 0)
		waitRemoteTerminal(t, store, domain)
		// A fence for the retained domain under a different profile/lane
		// (or an empty one) conflicts with the retained row: it must fail
		// generically, never answering nil,nil (which a running commit also
		// returns for a nil finish) and never marking the row.
		for _, tc := range [][3]string{
			{"other", "build", domain},
			{"builder", "other", domain},
			{"", "build", domain},
			{"builder", "", domain},
		} {
			finish, err := h.CommitRemoteLockFence(tc[0], tc[1], tc[2])
			if err == nil || finish != nil {
				t.Fatalf("conflicting mismatch %v accepted: finish=%+v err=%v", tc, finish, err)
			}
			row := remoteFenceStoredRow(t, store, domain)
			if row.LockOutcome != wslock.OutcomePass || row.RemoteCleanupState != "" {
				t.Fatalf("mismatch %v marked row: %+v", tc, row)
			}
		}
		// An absent domain (no retained row) keeps nil,nil.
		for _, tc := range [][3]string{
			{"builder", "build", uuid.NewString()},
			{"other", "other", uuid.NewString()},
		} {
			finish, err := h.CommitRemoteLockFence(tc[0], tc[1], tc[2])
			if err != nil || finish != nil {
				t.Fatalf("absent domain %v committed: finish=%+v err=%v", tc, finish, err)
			}
		}
		finish, err := h.CommitRemoteLockFence("builder", "build", domain)
		if err != nil || finish == nil || finish.Outcome != wslock.OutcomeFenced || finish.Domain != domain || finish.Profile != "builder" {
			t.Fatalf("remote fence finish=%+v err=%v", finish, err)
		}
		row := remoteFenceStoredRow(t, store, domain)
		if row.LockOutcome != wslock.OutcomeFenced || !row.RemoteCleanupProven() || row.RemoteCleanupState != RemoteCleanupAcked {
			t.Fatalf("stored row=%+v", row)
		}
		assertPublishedProven(t, sink, domain, RemoteCleanupAcked, "late remote fence")
		if got := h.LockSurvivors(); len(got) != 0 {
			t.Fatalf("proven row still survivor: %+v", got)
		}
		// An identical retry after a durable commit is a no-op success.
		finish, err = h.CommitRemoteLockFence("builder", "build", domain)
		if err != nil || finish == nil || finish.Outcome != wslock.OutcomeFenced {
			t.Fatalf("idempotent remote fence finish=%+v err=%v", finish, err)
		}
	})

	t.Run("running_persists_proof_before_terminal_write", func(t *testing.T) {
		h, store, holders, sink, v := setup(t)
		domain := v.LockDomain
		putsBefore := store.putCount()
		finish, err := h.CommitRemoteLockFence("builder", "build", domain)
		if err != nil || finish != nil {
			t.Fatalf("running remote fence finish=%+v err=%v", finish, err)
		}
		// The running proof transition is Put before the caller may answer
		// 204, so it is already in the store while the row is still running.
		if got := store.putCount(); got != putsBefore+1 {
			t.Fatalf("running remote fence puts=%d, want %d", got, putsBefore+1)
		}
		row := remoteFenceStoredRow(t, store, domain)
		if row.LockOutcome != wslock.OutcomeFenced || row.RemoteCleanupState != RemoteCleanupAcked {
			t.Fatalf("running remote fence did not persist proof: %+v", row)
		}
		if row.RemoteCleanupProven() {
			t.Fatalf("running row cannot be proven: %+v", row)
		}
		assertPublishedUnproven(t, sink, domain, "running remote fence")
		if got := h.LockSurvivors(); len(got) != 1 {
			t.Fatalf("pending running proof leaked census pass: %+v", got)
		}
		// A durable wake retry after the fence must dedup against proof that
		// is already persisted, not against uncommitted in-memory state.
		if err := h.RecordRemoteCleanupDurable("builder", "build", domain, json.RawMessage(`{"cleanup_acknowledged":true}`)); err != nil {
			t.Fatal(err)
		}
		if got := store.putCount(); got != putsBefore+1 {
			t.Fatalf("durable wake after fence wrote again: puts=%d, want %d", got, putsBefore+1)
		}
		holders.exit(v.HolderID, 0)
		waitRemoteTerminal(t, store, domain)
		row = remoteFenceStoredRow(t, store, domain)
		if row.LockOutcome != wslock.OutcomeFenced || !row.RemoteCleanupProven() {
			t.Fatalf("terminal row after running fence=%+v", row)
		}
		assertPublishedProven(t, sink, domain, RemoteCleanupAcked, "running remote fence settled")
	})

	t.Run("running_failed_put_reverts_and_retries", func(t *testing.T) {
		h, store, holders, sink, v := setup(t)
		domain := v.LockDomain
		store.setHooks(nil, func(row HostedJobRow) bool {
			return row.LockDomain == domain
		})
		finish, err := h.CommitRemoteLockFence("builder", "build", domain)
		if err == nil || finish != nil {
			t.Fatalf("failed running Put accepted: finish=%+v err=%v", finish, err)
		}
		if row := remoteFenceStoredRow(t, store, domain); row.LockOutcome == wslock.OutcomeFenced || row.RemoteCleanupState != "" {
			t.Fatalf("failed running Put persisted proof on disk: %+v", row)
		}
		assertPublishedUnproven(t, sink, domain, "failed running remote fence Put")
		if got := h.LockSurvivors(); len(got) != 1 {
			t.Fatalf("failed running Put cleared survivor: %+v", got)
		}
		// The reverted transition must not dedup a durable wake retry.
		if err := h.RecordRemoteCleanupDurable("builder", "build", domain, json.RawMessage(`{"cleanup_acknowledged":true}`)); err == nil {
			t.Fatal("durable wake deduped against reverted fence Put")
		}
		store.setHooks(nil, nil)
		finish, err = h.CommitRemoteLockFence("builder", "build", domain)
		if err != nil || finish != nil {
			t.Fatalf("retried running remote fence finish=%+v err=%v", finish, err)
		}
		if row := remoteFenceStoredRow(t, store, domain); row.LockOutcome != wslock.OutcomeFenced || row.RemoteCleanupState != RemoteCleanupAcked || row.RemoteCleanupProven() {
			t.Fatalf("retried running remote fence not persisted: %+v", row)
		}
		holders.exit(v.HolderID, 0)
		waitRemoteTerminal(t, store, domain)
		if row := remoteFenceStoredRow(t, store, domain); !row.RemoteCleanupProven() {
			t.Fatalf("terminal row after retried running fence=%+v", row)
		}
	})

	t.Run("already_fenced_gains_ack", func(t *testing.T) {
		h, store, holders, sink, v := setup(t)
		domain := v.LockDomain
		holders.exit(v.HolderID, 0)
		waitRemoteTerminal(t, store, domain)
		if _, err := h.CommitLockFence(domain); err != nil {
			t.Fatal(err)
		}
		if row := remoteFenceStoredRow(t, store, domain); row.LockOutcome != wslock.OutcomeFenced || row.RemoteCleanupState != "" {
			t.Fatalf("legacy fenced row=%+v", row)
		}
		finish, err := h.CommitRemoteLockFence("builder", "build", domain)
		if err != nil || finish == nil || finish.Outcome != wslock.OutcomeFenced {
			t.Fatalf("remote fence after legacy finish=%+v err=%v", finish, err)
		}
		assertPublishedProven(t, sink, domain, RemoteCleanupAcked, "already fenced remote fence")
	})

	t.Run("durable_retry_after_failed_put", func(t *testing.T) {
		h, store, holders, sink, v := setup(t)
		domain := v.LockDomain
		holders.exit(v.HolderID, 0)
		waitRemoteTerminal(t, store, domain)
		store.setHooks(nil, func(row HostedJobRow) bool {
			return row.Terminal() && row.LockDomain == domain
		})
		finish, err := h.CommitRemoteLockFence("builder", "build", domain)
		if err == nil || finish != nil {
			t.Fatalf("failed Put published terminal evidence: finish=%+v err=%v", finish, err)
		}
		assertPublishedUnproven(t, sink, domain, "failed remote fence Put")
		if row := remoteFenceStoredRow(t, store, domain); row.RemoteCleanupProven() || row.RemoteCleanupState != "" {
			t.Fatalf("failed Put persisted proof on disk: %+v", row)
		}
		if got := h.LockSurvivors(); len(got) != 1 {
			t.Fatalf("failed Put cleared survivor: %+v", got)
		}
		store.setHooks(nil, nil)
		finish, err = h.CommitRemoteLockFence("builder", "build", domain)
		if err != nil || finish == nil || finish.Outcome != wslock.OutcomeFenced {
			t.Fatalf("retried remote fence finish=%+v err=%v", finish, err)
		}
		assertPublishedProven(t, sink, domain, RemoteCleanupAcked, "retried remote fence")
		if row := remoteFenceStoredRow(t, store, domain); !row.RemoteCleanupProven() {
			t.Fatalf("retried remote fence not durable: %+v", row)
		}
	})
}
