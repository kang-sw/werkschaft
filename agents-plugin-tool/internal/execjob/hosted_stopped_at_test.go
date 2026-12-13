package execjob

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

type replayRecoveryHolders struct {
	*fakeExecHolders
	mu      sync.Mutex
	onReply func(id string)
}

func (r *replayRecoveryHolders) ReplayRestored(_ context.Context, id string) error {
	r.mu.Lock()
	fn := r.onReply
	r.mu.Unlock()
	if fn != nil {
		fn(id)
	}
	return nil
}

func (r *replayRecoveryHolders) RetainsExits() bool { return true }

func TestHostedRecoveryPreservesDistinctStoppedAtAcrossJobsAndNotices(t *testing.T) {
	tBase := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tJob1Start := tBase
	tJob1Exit := tBase.Add(5 * time.Second)
	tJob2Start := tBase.Add(10 * time.Second)
	tJob2Exit := tBase.Add(35 * time.Second)
	tRecover := tBase.Add(110*time.Minute + 2*time.Second)

	holders := &replayRecoveryHolders{fakeExecHolders: newFakeExecHolders()}
	sessions := newFakeExecSessions()
	store := newMemHostedStore()
	exitDir := t.TempDir()

	// Seed two running Core jobs that exited at different times while the daemon was down.
	holders.mu.Lock()
	holders.live["gc-holder-1"] = json.RawMessage(`{"kind":"exec","exec_id":"exec_recover-one-job"}`)
	holders.live["gc-holder-2"] = json.RawMessage(`{"kind":"exec","exec_id":"exec_recover-two-job"}`)
	holders.exited["gc-holder-1"] = true
	holders.exited["gc-holder-2"] = true
	holders.mu.Unlock()

	for _, row := range []HostedJobRow{
		{ID: "exec_recover-one-job", Owner: "lead", Gen: 1, HolderID: "gc-holder-1", State: HostedRunning, StartedAt: tJob1Start.UnixMilli(), Notify: true, Command: "sleep 5"},
		{ID: "exec_recover-two-job", Owner: "lead", Gen: 1, HolderID: "gc-holder-2", State: HostedRunning, StartedAt: tJob2Start.UnixMilli(), Notify: true, Command: "sleep 25"},
	} {
		if err := store.Put(row); err != nil {
			t.Fatal(err)
		}
	}

	h, err := NewHosted(HostedOptions{
		Holders:  holders,
		Store:    store,
		Sessions: sessions,
		ExitDir:  exitDir,
		Now:      func() time.Time { return tRecover },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	holders.fakeExecHolders.mu.Lock()
	holders.fakeExecHolders.sink = h
	holders.fakeExecHolders.mu.Unlock()

	code0 := 0
	holders.onReply = func(holderID string) {
		stoppedAt := tJob1Exit
		if holderID == "gc-holder-2" {
			stoppedAt = tJob2Exit
		}
		h.HolderEvent(holderID, wsholder.Event{Event: "exec_replay_begin"})
		h.HolderEvent(holderID, wsholder.Event{
			Event:     "exit",
			Seq:       1,
			ExitCode:  &code0,
			Reason:    "exit",
			StoppedAt: stoppedAt.Format(time.RFC3339Nano),
		})
		h.HolderEvent(holderID, wsholder.Event{Event: "exec_replay_done"})
	}

	h.Start()

	v1, err := h.Get("lead", "exec_recover-one-job")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := h.Get("lead", "exec_recover-two-job")
	if err != nil {
		t.Fatal(err)
	}
	if v1.EndedAt != tJob1Exit.UnixMilli() {
		t.Fatalf("job1 EndedAt = %d, want %d", v1.EndedAt, tJob1Exit.UnixMilli())
	}
	if v2.EndedAt != tJob2Exit.UnixMilli() {
		t.Fatalf("job2 EndedAt = %d, want %d", v2.EndedAt, tJob2Exit.UnixMilli())
	}

	notices := sessions.noticeList()
	if len(notices) != 2 {
		t.Fatalf("notices = %d, want 2: %+v", len(notices), notices)
	}
	byEvent := map[string]string{}
	for _, n := range notices {
		byEvent[n.event] = n.text
	}
	if !strings.Contains(byEvent["exec:exec_recover-one-job:exit"], "after 5s.") {
		t.Fatalf("job1 notice = %q, want 'after 5s.'", byEvent["exec:exec_recover-one-job:exit"])
	}
	if !strings.Contains(byEvent["exec:exec_recover-two-job:exit"], "after 25s.") {
		t.Fatalf("job2 notice = %q, want 'after 25s.'", byEvent["exec:exec_recover-two-job:exit"])
	}
}

func TestHostedEndFromExitCopyAndFallbacks(t *testing.T) {
	tStart := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tExitCopy := tStart.Add(7 * time.Second)
	tRecover := tStart.Add(2 * time.Hour)

	holders := newFakeExecHolders()
	sessions := newFakeExecSessions()
	store := newMemHostedStore()
	exitDir := t.TempDir()

	code0 := 0
	copyBytes, err := json.Marshal(wsholder.Exit{
		ExitCode:  &code0,
		Reason:    "child_exited",
		StoppedAt: tExitCopy.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exitDir, "exec_copy-job.json"), copyBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, row := range []HostedJobRow{
		{ID: "exec_copy-job", Owner: "lead", Gen: 1, HolderID: "legacy-gone-1", State: HostedRunning, StartedAt: tStart.UnixMilli()},
		{ID: "exec_lost-job", Owner: "lead", Gen: 1, HolderID: "legacy-gone-2", State: HostedRunning, StartedAt: tStart.UnixMilli()},
	} {
		if err := store.Put(row); err != nil {
			t.Fatal(err)
		}
	}

	h, err := NewHosted(HostedOptions{
		Holders:  holders,
		Store:    store,
		Sessions: sessions,
		ExitDir:  exitDir,
		Now:      func() time.Time { return tRecover },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	h.Start()

	vCopy, err := h.Get("lead", "exec_copy-job")
	if err != nil {
		t.Fatal(err)
	}
	if vCopy.EndedAt != tExitCopy.UnixMilli() {
		t.Fatalf("exit-copy EndedAt = %d, want %d", vCopy.EndedAt, tExitCopy.UnixMilli())
	}

	vLost, err := h.Get("lead", "exec_lost-job")
	if err != nil {
		t.Fatal(err)
	}
	if vLost.State != HostedLost || vLost.EndedAt != tRecover.UnixMilli() {
		t.Fatalf("lost job state=%s EndedAt=%d, want %s / %d", vLost.State, vLost.EndedAt, HostedLost, tRecover.UnixMilli())
	}
}

func TestHostedEndFromExitAndResolveEndedAtFallbacksAndClamp(t *testing.T) {
	tStart := time.Date(2026, 12, 13, 10, 0, 0, 500*int(time.Millisecond), time.UTC)
	tNow := tStart.Add(30 * time.Second)
	tExit := tStart.Add(4 * time.Second)

	fx := &hostedFixture{
		t:        t,
		holders:  newFakeExecHolders(),
		sessions: newFakeExecSessions(),
		store:    newMemHostedStore(),
		exitDir:  t.TempDir(),
		now:      func() time.Time { return tNow },
	}
	fx.open(5 * time.Second)
	t.Cleanup(func() { _ = fx.h.Close() })

	// 1. resolveEndedAt handles valid timestamp, unset/invalid fallback, and pre-start clamp.
	if got := fx.h.resolveEndedAt(tStart.UnixMilli(), tExit.Format(time.RFC3339Nano)); got != tExit.UnixMilli() {
		t.Fatalf("valid StoppedAt = %d, want %d", got, tExit.UnixMilli())
	}
	if got := fx.h.resolveEndedAt(tStart.UnixMilli(), ""); got != tNow.UnixMilli() {
		t.Fatalf("empty StoppedAt = %d, want fallback %d", got, tNow.UnixMilli())
	}
	if got := fx.h.resolveEndedAt(tStart.UnixMilli(), "not-a-timestamp"); got != tNow.UnixMilli() {
		t.Fatalf("invalid StoppedAt = %d, want fallback %d", got, tNow.UnixMilli())
	}
	skewedBefore := tStart.Add(-5 * time.Second).Format(time.RFC3339Nano)
	if got := fx.h.resolveEndedAt(tStart.UnixMilli(), skewedBefore); got != tStart.UnixMilli() {
		t.Fatalf("skewed pre-start StoppedAt = %d, want clamped %d", got, tStart.UnixMilli())
	}

	// 2. HolderGone (endFromExit) preserves StoppedAt.
	j := &hostedJob{
		done: make(chan struct{}),
		out:  fx.h.rings.NewJob("exec_gone-exit"),
		row: HostedJobRow{
			ID:        "exec_gone-exit",
			Owner:     "lead",
			Gen:       1,
			HolderID:  "gc-holder-gone",
			State:     HostedRunning,
			StartedAt: tStart.UnixMilli(),
		},
	}
	fx.h.mu.Lock()
	fx.h.jobs[j.row.ID] = j
	fx.h.byHolder[j.row.HolderID] = j
	fx.h.mu.Unlock()

	code0 := 0
	session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: j.row.ID})
	fx.h.HolderGone(
		wsholder.Descriptor{ID: j.row.HolderID, Session: session},
		wsholder.Exit{ExitCode: &code0, Reason: "exit", StoppedAt: tExit.Format(time.RFC3339Nano)},
	)
	got, err := fx.h.Get("lead", j.row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EndedAt != tExit.UnixMilli() {
		t.Fatalf("HolderGone EndedAt = %d, want %d", got.EndedAt, tExit.UnixMilli())
	}
}
