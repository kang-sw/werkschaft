package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLiveAdmissionIndependentKeysAndConcurrentFirstBatches(t *testing.T) {
	f := newLiveFixture(t, true)
	revokeFixtureRegistrationAdmission(f)
	fastLive(t, time.Hour)
	entryA, _ := f.server.intakeSession(f.keyA)
	entryB, _ := f.server.intakeSession(f.keyB)
	dirA, dirB := f.sessionDir(f.replyA), f.sessionDir(f.replyB)
	b, _, err := f.server.attachLiveSession(f.keyB, dirB, entryB)
	if err != nil || b == nil {
		t.Fatalf("attach B: %v", err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var workers sync.WaitGroup
	var admissions, created atomic.Int32
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			if admissions.Add(1) == 1 {
				close(entered)
			}
			<-release
			return nil
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	defer func() { once.Do(func() { close(release) }); workers.Wait() }()
	attachA := func() {
		defer workers.Done()
		ls, made, err := f.server.attachLiveSession(f.keyA, dirA, entryA)
		if err != nil || ls == nil {
			t.Errorf("attach A: %v", err)
		}
		if made {
			created.Add(1)
		}
	}
	workers.Add(1)
	go attachA()
	wstestutil.WaitSignal(t, "A admission entered", entered)
	workers.Add(1)
	go attachA()
	wstestutil.Wait(t, "same-key waiter registered", func() (bool, string) {
		f.server.live.attachMu.Lock()
		defer f.server.live.attachMu.Unlock()
		lock := f.server.live.attaching[f.keyA]
		return lock != nil && lock.users == 2, "waiting for two A attachment users"
	})
	bDone := make(chan struct{})
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer close(bDone)
		got, made, err := f.server.attachLiveSession(f.keyB, dirB, entryB)
		if err != nil || got != b || made {
			t.Errorf("B attachment changed: %v", err)
		}
	}()
	wstestutil.WaitSignal(t, "attached B completes while A admission blocked", bDone)
	once.Do(func() { close(release) })
	workers.Wait()
	if admissions.Load() != 1 || created.Load() != 1 {
		t.Fatalf("admissions=%d created=%d", admissions.Load(), created.Load())
	}
	f.server.live.attachMu.Lock()
	defer f.server.live.attachMu.Unlock()
	if len(f.server.live.attaching) != 0 {
		t.Fatal("idle attachment lock entries retained")
	}
}

func TestLiveAdmissionBatchesAndReopen(t *testing.T) {
	f := newLiveFixture(t, true)
	revokeFixtureRegistrationAdmission(f)
	fastLive(t, time.Hour)
	var admissions atomic.Int32
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			admissions.Add(1)
			return nil
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	for i := 0; i < 20; i++ {
		if out := admissionIntake(t, f.server, f.keyA); !strings.Contains(out, "ok:") {
			t.Fatal(out)
		}
	}
	if got := admissions.Load(); got != 1 {
		t.Fatalf("20 batches performed %d admissions, want 1", got)
	}
	ls := f.server.live.existing(f.keyA)
	if !ls.hasAdmission() {
		t.Fatal("attached session lacks admission")
	}
	ls.stop()
	if ls.hasAdmission() {
		t.Fatal("stop retained admission")
	}
	admissionIntake(t, f.server, f.keyA)
	if got := admissions.Load(); got != 2 {
		t.Fatalf("reopen admissions = %d, want 2", got)
	}
	reopened := f.server.live.existing(f.keyA)
	if reopened == ls || !reopened.hasAdmission() {
		t.Fatal("reopen did not establish a new attachment")
	}
	reopened.finish()
	if reopened.hasAdmission() {
		t.Fatal("finish retained admission")
	}
}

func TestLiveAdmissionFailureDoesNotAttach(t *testing.T) {
	f := newLiveFixture(t, true)
	revokeFixtureRegistrationAdmission(f)
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			return errors.New("admission refused")
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	out := admissionIntake(t, f.server, f.keyA)
	if !strings.Contains(out, "admission refused") {
		t.Fatal(out)
	}
	if ls := f.server.live.existing(f.keyA); ls != nil {
		t.Fatal("failed admission created live state/slot")
	}
}

func TestLiveAdmissionSummaryCallbacksReuseProof(t *testing.T) {
	f, _ := newSummaryIntakeFixture(t)
	revokeFixtureRegistrationAdmission(f)
	fastLive(t, time.Hour)
	var admissions atomic.Int32
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			admissions.Add(1)
			return nil
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	for i := 0; i < 20; i++ {
		r := summaryIntake(t, f.server, f.keyA, map[string]any{"kind": "turn_start"})
		if responseIsError(r) {
			t.Fatal(summaryIntakeText(t, r))
		}
		ls := f.server.live.existing(f.keyA)
		release, err := f.server.lockSummaryOwner(ls)
		if err != nil {
			t.Fatal(err)
		}
		release()
		ls.mu.Lock()
		snap := ls.state.Snapshot(1000)
		ls.mu.Unlock()
		f.server.publishSummaryOwned(ls, snap)
	}
	if got := admissions.Load(); got != 1 {
		t.Fatalf("summary batch/callback admissions = %d, want 1", got)
	}
	ls := f.server.live.existing(f.keyA)
	ls.stop()
	if release, err := f.server.lockSummaryOwner(ls); err == nil {
		release()
		t.Fatal("stopped summary owner reused proof")
	}
}

func TestLiveAdmissionStandaloneRingAndAttachedReuse(t *testing.T) {
	f := newLiveFixture(t, true)
	revokeFixtureRegistrationAdmission(f)
	fastLive(t, time.Hour)
	var admissions, writes atomic.Int32
	refused := true
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			admissions.Add(1)
			if refused {
				return errors.New("ring admission refused")
			}
			return nil
		}
		s.appendRing = func(_ string, entries []wslive.RingEntry) (int, error) { writes.Add(1); return len(entries), nil }
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	dir := f.sessionDir(f.replyA)
	if _, ok := f.server.appendLiveRing(f.keyA, dir, nil, nil); ok {
		t.Fatal("refused standalone ring reported success")
	}
	if writes.Load() != 0 {
		t.Fatal("refused standalone ring wrote")
	}
	refused = false
	if _, ok := f.server.appendLiveRing(f.keyA, dir, nil, nil); !ok {
		t.Fatal("admitted standalone ring failed")
	}
	if admissions.Load() != 2 || writes.Load() != 1 {
		t.Fatal("standalone ring did not admit before writing")
	}
	admissionIntake(t, f.server, f.keyA)
	before := admissions.Load()
	for i := 0; i < 20; i++ {
		if _, ok := f.server.appendLiveRing(f.keyA, dir, nil, nil); !ok {
			t.Fatal("attached ring failed")
		}
	}
	if admissions.Load() != before {
		t.Fatal("attached ring repeated admission")
	}
	f.server.live.existing(f.keyA).stop()
	if _, ok := f.server.appendLiveRing(f.keyA, dir, nil, nil); !ok {
		t.Fatal("standalone ring after stop failed")
	}
	if admissions.Load() != before+1 {
		t.Fatal("stopped attachment retained ring proof")
	}
}

func TestLiveAdmissionFullyHangingDaemonWaitsOncePerAttachment(t *testing.T) {
	runFullyHangingAdmission(t, nil)
}

func runFullyHangingAdmission(t *testing.T, measure func(func())) {
	f := newLiveFixture(t, true)
	revokeFixtureRegistrationAdmission(f)
	fastLive(t, time.Hour)
	// Stop and join nudge traffic before installing the fully hanging endpoint;
	// this counter measures only admission's health verification requests.
	f.server.dashboard.mu.Lock()
	d := &f.server.dashboard
	if !d.nudgesClosed {
		d.nudgesClosed = true
		if d.nudges != nil {
			close(d.nudges)
		}
	}
	done := d.nudgesDone
	f.server.dashboard.mu.Unlock()
	if done != nil {
		<-done
	}
	var calls atomic.Int32
	release := make(chan struct{})
	daemon := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			calls.Add(1)
		}
		<-release
	}))
	defer daemon.Close()
	defer close(release)
	ep := wsdashboard.Endpoint{PID: os.Getpid(), Token: "test"}
	if _, err := fmt.Sscanf(daemon.URL, "http://127.0.0.1:%d", &ep.Port); err != nil {
		t.Fatal(err)
	}
	f.server.endpoint = func() (wsdashboard.Endpoint, bool) { return ep, true }
	entry, ok := f.server.intakeSession(f.keyA)
	if !ok {
		t.Fatal("missing fixture session")
	}
	dir := f.sessionDir(f.replyA)
	for generation := 0; generation < 2; generation++ {
		before := calls.Load()

		var ls *liveSession
		var err error
		attach := func() {
			f.server.dashboardTouch(f.keyA, f.root, false)
			ls, _, err = f.server.attachLiveSession(f.keyA, dir, entry)
		}
		if measure == nil {
			attach()
		} else {
			measure(attach)
		}
		if err != nil || ls == nil {
			t.Fatalf("attachment failed: %v", err)
		}

		after := calls.Load()
		if after-before != 1 {
			t.Fatalf("attachment used %d HTTP requests, want one hanging request", after-before)
		}
		for i := 0; i < 20; i++ {
			got, created, err := f.server.attachLiveSession(f.keyA, dir, entry)
			if err != nil || got != ls || created {
				t.Fatalf("batch attachment changed: %v", err)
			}
		}
		if calls.Load() != after {
			t.Fatal("attached batches repeated hanging admission")
		}
		ls.stop()
	}
}

func revokeFixtureRegistrationAdmission(f liveFixture) {
	if proof := f.server.registrationAdmission(f.keyA, f.sessionDir(f.replyA)); proof != nil {
		proof.Store(false)
	}
}

type admissionLiveHost struct {
	fakeLiveHost
	promotes atomic.Int32
}

func (h *admissionLiveHost) PromoteSession(context.Context, string) (bool, error) {
	h.promotes.Add(1)
	return false, nil
}
func TestLiveAdmissionUsesInProcessHost(t *testing.T) {
	f := newLiveFixture(t, true)
	revokeFixtureRegistrationAdmission(f)
	fastLive(t, time.Hour)
	host := &admissionLiveHost{fakeLiveHost: fakeLiveHost{serve: true}}
	f.server.live.host = host
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			t.Error("in-process host used HTTP admission")
			return errors.New("unexpected HTTP admission")
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	for i := 0; i < 20; i++ {
		if out := admissionIntake(t, f.server, f.keyA); !strings.Contains(out, "ok:") {
			t.Fatal(out)
		}
	}
	if got := host.promotes.Load(); got != 1 {
		t.Fatalf("in-process admissions = %d, want 1", got)
	}
}

func admissionIntake(t *testing.T, s *Server, key string, events ...map[string]any) string {
	t.Helper()
	list := make([]any, len(events))
	for i, event := range events {
		list[i] = event
	}
	resp := s.handleDashboardIntake(json.RawMessage("1"), map[string]any{"session_key": key, "adapter": "pi", "events": list})
	return summaryIntakeText(t, resp)
}

func TestLiveAdmissionRenewalPreservesRunningState(t *testing.T) {
	f := newLiveFixture(t, true)
	// The live session holds its output-rate log open until the hub closes;
	// Windows cannot remove the temp dir while that handle is open.
	t.Cleanup(f.server.live.close)
	fastLive(t, time.Hour)
	f.server.dashboardTouch(f.keyA, f.root, false)
	if out := admissionIntake(t, f.server, f.keyA,
		map[string]any{"kind": "turn_start", "at": 1000}); !strings.Contains(out, "ok:") {
		t.Fatal(out)
	}
	before := f.server.live.existing(f.keyA)
	if before == nil || before.rowAdmission == nil {
		t.Fatal("fixture did not share registration admission")
	}
	// Ending a registration generation revokes write permission while the live
	// owner remains running. Failed renewal must fence writes without stopping
	// that owner or discarding its in-progress turn.
	before.mu.Lock()
	before.pendingOutputRate = &wslive.OutputRate{OutputTps: 42, At: 2000}
	before.mu.Unlock()
	before.rowAdmission.Store(false)
	var writes atomic.Int32

	var attempts atomic.Int32
	refuse := true
	previous := setLiveSeams(func(s *liveSeams) {
		s.writeSnapshot = func(path string, data []byte) error { writes.Add(1); return writeLiveSnapshotFile(path, data) }
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			attempts.Add(1)
			if refuse {
				return errors.New("renewal refused")
			}
			return nil
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	if out := admissionIntake(t, f.server, f.keyA); !strings.Contains(out, "renewal refused") {
		t.Fatal(out)
	}
	if got := f.server.live.existing(f.keyA); got != before || got.isStopped() || got.hasAdmission() {
		t.Fatal("failed renewal changed the running owner or granted writes")
	}
	before.fire()
	if writes.Load() != 0 {
		t.Fatal("revoked owner wrote snapshot")
	}
	if rate, _ := wslive.ReadOutputRate(before.dir); rate != nil {
		t.Fatal("revoked owner appended output rate")
	}
	before.mu.Lock()
	pending := before.pendingOutputRate != nil
	before.mu.Unlock()
	if !pending {
		t.Fatal("fence lost pending output rate")
	}
	refuse = false
	for i := 0; i < 20; i++ {
		if out := admissionIntake(t, f.server, f.keyA); !strings.Contains(out, "ok:") {
			t.Fatal(out)
		}
	}
	if attempts.Load() != 2 {
		t.Fatalf("renewal attempts=%d, want one refused and one successful", attempts.Load())
	}
	after := f.server.live.existing(f.keyA)
	if after != before || !after.hasAdmission() {
		t.Fatal("renewal replaced the running session")
	}
	after.mu.Lock()
	snap := after.state.Snapshot(2000)
	after.mu.Unlock()
	after.fire()
	if writes.Load() != 1 {
		t.Fatalf("renewed writes=%d", writes.Load())
	}
	disk, err := wslive.ReadSnapshot(wslive.SnapshotPath(after.dir))
	if err != nil || disk.Lead.TurnStartedAt != 1000 {
		t.Fatalf("preserved disk turn: %+v %v", disk, err)
	}
	rate, err := wslive.ReadOutputRate(after.dir)
	if err != nil || rate == nil || rate.OutputTps != 42 {
		t.Fatalf("preserved rate: %+v %v", rate, err)
	}
	if snap.Lead.TurnStartedAt != 1000 {
		t.Fatalf("renewal lost turn start: %d", snap.Lead.TurnStartedAt)
	}
}

// The repo seam sets refusal before the write-point check; refusal need not
// serialize atomically with a write that already passed that check.
func TestLiveAdmissionRefusedBeforeWriteCheck(t *testing.T) {
	f := newLiveFixture(t, true)
	fastLive(t, time.Hour)
	f.server.dashboardTouch(f.keyA, f.root, false)
	admissionIntake(t, f.server, f.keyA, map[string]any{"kind": "turn_start", "at": 1000})
	ls := f.server.live.existing(f.keyA)
	entry, _ := f.server.intakeSession(f.keyA)
	var writes atomic.Int32
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error { return errors.New("refused") }
		s.readRepo = func(string) wslive.Repo {
			done := make(chan struct{})
			go func() {
				ls.rowAdmission.Store(false)
				if _, _, err := f.server.attachLiveSession(f.keyA, ls.dir, entry); err == nil {
					t.Error("renewal was not refused")
				}
				close(done)
			}()
			<-done
			return wslive.Repo{}
		}
		s.writeSnapshot = func(string, []byte) error { writes.Add(1); return nil }
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	ls.fire()
	if writes.Load() != 0 {
		t.Fatal("fire wrote despite refusal before its write check")
	}
}

func TestLiveAdmissionEndFlushPrecedesRevocation(t *testing.T) {
	f, _ := newSummaryIntakeFixture(t)
	fastLive(t, time.Hour)
	summaryIntake(t, f.server, f.keyA, map[string]any{"kind": "turn_start", "at": 1000})
	summaryIntake(t, f.server, f.keyA, map[string]any{"kind": "turn_end", "at": 2000})
	ls := f.server.live.existing(f.keyA)
	var writes atomic.Int32
	previous := setLiveSeams(func(s *liveSeams) {
		s.writeSnapshot = func(path string, data []byte) error {
			writes.Add(1)
			return writeLiveSnapshotFile(path, data)
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	ls.finish()
	if writes.Load() != 1 || ls.hasAdmission() {
		t.Fatalf("end writes=%d admission=%v", writes.Load(), ls.hasAdmission())
	}
	ls.fire()
	if writes.Load() != 1 {
		t.Fatal("timer wrote after end")
	}
}

func TestLiveAdmissionSummaryRecoveryRetainsCandidate(t *testing.T) {
	f, _ := newSummaryIntakeFixture(t)
	fastLive(t, time.Hour)
	summaryIntake(t, f.server, f.keyA, map[string]any{"kind": "turn_start", "at": 1000})
	ls := f.server.live.existing(f.keyA)
	store := ls.summaryStore()
	ls.rowAdmission.Store(false)
	entry, _ := f.server.intakeSession(f.keyA)
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	previous := setLiveSeams(func(s *liveSeams) {
		s.now = func() time.Time { return now }
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error { return errors.New("refused") }
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	if _, _, err := f.server.attachLiveSession(f.keyA, ls.dir, entry); err == nil {
		t.Fatal("renewal was not refused")
	}
	// Observe the actual receiver timer reaching its fence, rather than infer
	// absence of disk effects from an elapsed quiet window.
	type recoveryResult struct {
		n   int
		err error
	}
	recovered := make(chan recoveryResult, 1)
	store.SetRecovery(func() (int, error) {
		n, err := ls.recoverSummaryCommits()
		recovered <- recoveryResult{n, err}
		return n, err
	})
	defer store.SetRecovery(ls.recoverSummaryCommits)
	if err := store.Register(wslive.RingEntry{Kind: wslive.RingTurn, SummaryHistory: &wslive.SummaryHistory{V: 1, Commit: wslive.SummaryCommit(f.replyA, "fenced-candidate"), Requests: intakeSummaryFixture().Requests}}); err != nil {
		t.Fatal(err)
	}
	// This budget observes a 30s production cadence, not a latency assertion.
	deadline := time.NewTimer(time.Until(wstestutil.Deadline(t, 45*time.Second)))
	defer deadline.Stop()
	select {
	case result := <-recovered:
		if result.n != 0 || !errors.Is(result.err, errLiveAdmissionRetired) {
			t.Fatalf("autonomous fenced recovery=%d %v", result.n, result.err)
		}
	case <-deadline.C:
		t.Fatal("summary recovery timer did not reach the admission fence")
	}
	store.SetRecovery(ls.recoverSummaryCommits)
	if n, err := ls.recoverSummaryCommits(); n != 0 || !errors.Is(err, errLiveAdmissionRetired) {
		t.Fatalf("fenced recovery=%d %v", n, err)
	}
	ls.retrySummaryCommits()
	if !store.Pending() {
		t.Fatal("fenced retry lost candidate")
	}
	if rows, err := wslive.ReadRing(wslive.RingDir(ls.dir)); err != nil || len(rows) != 0 {
		t.Fatalf("fenced ring=%v %v", rows, err)
	}
	// Re-admit the same live owner and resume the receiver's autonomous callback.
	setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error { return nil }
	})

	renewed, _, err := f.server.attachLiveSession(f.keyA, ls.dir, entry)
	if err != nil || renewed != ls {
		t.Fatalf("renewal=%p %v", renewed, err)
	}
	if n, err := ls.recoverSummaryCommits(); err != nil || n != 1 {
		t.Fatalf("renewed recovery=%d %v", n, err)
	}
	if store.Pending() {
		t.Fatal("successful recovery retained candidate")
	}
}

func TestLiveAdmissionRevokedWriteHorizon(t *testing.T) {
	for _, valid := range []bool{false, true} {
		t.Run(fmt.Sprintf("valid=%v", valid), func(t *testing.T) {
			f := newLiveFixture(t, true)
			fastLive(t, time.Hour)
			now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
			var writes atomic.Int32
			previous := setLiveSeams(func(s *liveSeams) {
				s.now = func() time.Time { return now }
				s.writeSnapshot = func(string, []byte) error { writes.Add(1); return nil }
			})
			defer setLiveSeams(func(s *liveSeams) { *s = previous })
			f.server.dashboardTouch(f.keyA, f.root, false)
			admissionIntake(t, f.server, f.keyA, map[string]any{"kind": "turn_start", "at": 1000})
			ls := f.server.live.existing(f.keyA)
			ls.rowAdmission.Store(valid)
			now = now.Add(liveAdmissionWriteHorizon + time.Second)
			ls.fire()
			if valid && writes.Load() != 1 {
				t.Fatal("valid proof aged out")
			}
			if !valid && writes.Load() != 0 {
				t.Fatal("expired revoked proof wrote")
			}
		})
	}
}

func TestLiveAdmissionStdioEOFCloseFinalSnapshot(t *testing.T) {
	f, _ := newSummaryIntakeFixture(t)
	fastLive(t, time.Hour)
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	var writes atomic.Int32
	previous := setLiveSeams(func(s *liveSeams) {
		s.now = func() time.Time { return now }
		s.writeSnapshot = func(path string, data []byte) error { writes.Add(1); return writeLiveSnapshotFile(path, data) }
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	out := callToolWithKey(t, f.server, 42, f.keyA, dashboardIntakeTool, map[string]any{
		"adapter": "fixture", "events": []any{map[string]any{"kind": "turn_start", "at": 1000}, map[string]any{"kind": "turn_end", "at": 2000}},
	})
	if !strings.Contains(out, "ok:") {
		t.Fatal(out)
	}
	ls := f.server.live.existing(f.keyA)
	if ls == nil || ls.rowAdmission == nil || ls.rowAdmission.Load() || ls.isStopped() {
		t.Fatal("EOF did not revoke only the registration proof")
	}
	if writes.Load() != 0 {
		t.Fatal("fixture timer unexpectedly fired")
	}
	f.server.Close()
	if writes.Load() != 1 || !ls.isStopped() {
		t.Fatalf("close writes=%d stopped=%v", writes.Load(), ls.isStopped())
	}
	disk, err := wslive.ReadSnapshot(wslive.SnapshotPath(ls.dir))
	if err != nil {
		t.Fatal(err)
	}
	ls.mu.Lock()
	want := ls.state.Snapshot(now.UnixMilli()).ForDisk()
	ls.mu.Unlock()
	gotJSON, _ := json.Marshal(disk)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("final snapshot differs: got %s want %s", gotJSON, wantJSON)
	}
	ls.fire()
	if writes.Load() != 1 {
		t.Fatal("stopped timer wrote after close")
	}
}

// An admitted mail barrier must acquire ownership before reducer/ring locks,
// then release it so a competing ordered intake can append without a cycle.
func TestLiveAdmissionIntakeMailOwnershipLockOrder(t *testing.T) {
	f, ls, slot := ownedRingBarrierFixture(t)
	old := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			t.Error("attached append repeated admission")
			return errors.New("unexpected admission")
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = old })
	ls.mu.Lock()
	var unlockOnce sync.Once
	unlock := func() { unlockOnce.Do(ls.mu.Unlock) }
	checkpoint := slot.checkpoint()
	mailDone, intakeDone := make(chan struct{}), make(chan struct{})
	intakeStarted := false
	defer func() {
		unlock()
		checkpoint.release()
		wstestutil.WaitSignal(t, "mail cleanup", mailDone)
		if intakeStarted {
			wstestutil.WaitSignal(t, "intake cleanup", intakeDone)
		}
	}()
	go func() {
		defer close(mailDone)
		f.server.recordLiveMail(f.keyA, []mailboxHistoryEntry{{Body: "hello"}}, nil)
	}()
	wstestutil.WaitSignal(t, "mail owns registration and slot before reducer", checkpoint.entered)
	if !ls.ringMu.TryLock() {
		t.Fatal("mail took ring lock before ownership")
	}
	ls.ringMu.Unlock()
	intakeStarted = true
	go func() {
		defer close(intakeDone)
		if r := ownedRingIntake(f); responseIsError(r) {
			t.Errorf("ordered intake: %s", doResponseText(r))
		}
	}()
	unlock()
	checkpoint.release()
	wstestutil.WaitSignal(t, "mail append", mailDone)
	wstestutil.WaitSignal(t, "competing ordered intake append", intakeDone)
}

// Mail must finish its ring projection without acquiring the hub mutex. Intake
// may hold ls.mu while waiting for ringMu, and session lookup may own the hub.
func TestLiveAdmissionMailRingDoesNotLockHub(t *testing.T) {
	f, _ := newSummaryIntakeFixture(t)
	fastLive(t, time.Hour)
	summaryIntake(t, f.server, f.keyA, map[string]any{"kind": "turn_start"})
	entered, proceed, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var writes atomic.Int32
	old := setLiveSeams(func(s *liveSeams) {
		s.beforeMailRing = func() { close(entered); <-proceed }
		s.appendRing = func(_ string, entries []wslive.RingEntry) (int, error) { writes.Add(1); return len(entries), nil }
	})
	defer setLiveSeams(func(s *liveSeams) { *s = old })
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	go func() {
		f.server.recordLiveMail(f.keyA, []mailboxHistoryEntry{{Body: "hello"}}, nil)
		close(done)
	}()
	defer func() { release(); wstestutil.WaitSignal(t, "mail cleanup", done) }()
	wstestutil.WaitSignal(t, "mail owns ring lock", entered)
	f.server.live.mu.Lock()
	defer f.server.live.mu.Unlock()
	release()
	wstestutil.WaitSignal(t, "mail ring append with hub locked", done)
	if writes.Load() != 1 {
		t.Fatalf("ring writes = %d, want 1", writes.Load())
	}
}

func TestLiveAdmissionHubSessionDoesNotLockReducer(t *testing.T) {
	t.Parallel()

	h := &liveHub{}
	dir := t.TempDir()
	ls, _ := h.session("key", dir, dir, nil, nil, nil)
	defer h.close()
	done := make(chan struct{})
	ls.mu.Lock()
	defer func() { ls.mu.Unlock(); wstestutil.WaitSignal(t, "session lookup cleanup", done) }()
	go func() {
		got, created := h.session("key", dir, dir, nil, nil, nil)
		if got != ls || created {
			t.Error("lookup replaced running session")
		}
		close(done)
	}()
	wstestutil.WaitSignal(t, "session lookup with reducer locked", done)
}
