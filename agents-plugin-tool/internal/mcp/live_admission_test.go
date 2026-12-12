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
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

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
		s.appendRing = func(string, []wslive.RingEntry) error { writes.Add(1); return nil }
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	dir := f.sessionDir(f.replyA)
	if f.server.appendLiveRing(f.keyA, dir, nil, nil) {
		t.Fatal("refused standalone ring reported success")
	}
	if writes.Load() != 0 {
		t.Fatal("refused standalone ring wrote")
	}
	refused = false
	if !f.server.appendLiveRing(f.keyA, dir, nil, nil) {
		t.Fatal("admitted standalone ring failed")
	}
	if admissions.Load() != 2 || writes.Load() != 1 {
		t.Fatal("standalone ring did not admit before writing")
	}
	admissionIntake(t, f.server, f.keyA)
	before := admissions.Load()
	for i := 0; i < 20; i++ {
		if !f.server.appendLiveRing(f.keyA, dir, nil, nil) {
			t.Fatal("attached ring failed")
		}
	}
	if admissions.Load() != before {
		t.Fatal("attached ring repeated admission")
	}
	f.server.live.existing(f.keyA).stop()
	if !f.server.appendLiveRing(f.keyA, dir, nil, nil) {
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
	before.rowAdmission.Store(false)
	var attempts atomic.Int32
	refuse := true
	previous := setLiveSeams(func(s *liveSeams) {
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
	if snap.Lead.TurnStartedAt != 1000 {
		t.Fatalf("renewal lost turn start: %d", snap.Lead.TurnStartedAt)
	}
}
