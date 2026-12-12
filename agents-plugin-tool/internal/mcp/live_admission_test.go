package mcp

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveAdmissionBatchesAndReopen(t *testing.T) {
	f := newLiveFixture(t, true)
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
		if out := intake(t, f.server, f.keyA); !strings.Contains(out, "ok:") {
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
	intake(t, f.server, f.keyA)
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
	previous := setLiveSeams(func(s *liveSeams) {
		s.admit = func(context.Context, string, string, ...sessionHotOptions) error {
			return errors.New("admission refused")
		}
	})
	defer setLiveSeams(func(s *liveSeams) { *s = previous })
	out := intake(t, f.server, f.keyA)
	if !strings.Contains(out, "admission refused") {
		t.Fatal(out)
	}
	if ls := f.server.live.existing(f.keyA); ls != nil {
		t.Fatal("failed admission created live state/slot")
	}
}

func TestLiveAdmissionSummaryCallbacksReuseProof(t *testing.T) {
	f, _ := newSummaryIntakeFixture(t)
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
