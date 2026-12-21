package execjob

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// launchRemoteRunningJob mirrors the direct-record fixtures: a running hosted
// row bound to the exact (profile, lane, domain) triple, not yet exited.
func launchRemoteRunningJob(t *testing.T, fx *hostedFixture) (view HostedView) {
	t.Helper()
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.LockDomain, j.row.LockLane, j.row.LockProfile = "remote", "build", "builder"
	fx.h.hudTouchLocked(j)
	fx.h.hudProofChangedLocked(j)
	fx.h.mu.Unlock()
	return v
}

// The durable wake path Puts a running row's proof transition before the
// route may answer 204, yet the pending gate keeps projector/census
// eligibility until the row's own terminal Put succeeds.
func TestHostedRemoteCleanupDurableRunningPutKeepsGateClosed(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := launchRemoteRunningJob(t, fx)

	raw := json.RawMessage(`{"cleanup_acknowledged":true}`)
	before := cleanupPutCount(fx.store)
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if got := cleanupPutCount(fx.store); got != before+1 {
		t.Fatalf("durable running proof puts=%d, want %d", got, before+1)
	}
	row, ok := fx.store.row(v.ID)
	if !ok || row.RemoteCleanupState != RemoteCleanupAcked {
		t.Fatalf("persisted running row=%+v", row)
	}
	if row.RemoteCleanupProven() {
		t.Fatalf("running row cannot be proven: %+v", row)
	}
	if got := fx.h.LockSurvivors(); len(got) != 1 || got[0].LockDomain != "remote" {
		t.Fatalf("pending durable proof leaked census pass: %+v", got)
	}

	// An identical retry is unchanged durable proof: no extra write.
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if got := cleanupPutCount(fx.store); got != before+1 {
		t.Fatalf("identical durable retry wrote again: puts=%d, want %d", got, before+1)
	}

	fx.holders.exit(v.HolderID, 0)
	row, ok = fx.store.row(v.ID)
	if !ok || !row.RemoteCleanupProven() || row.RemoteCleanupState != RemoteCleanupAcked {
		t.Fatalf("terminal row=%+v", row)
	}
	if got := fx.h.LockSurvivors(); len(got) != 0 {
		t.Fatalf("survivors=%+v", got)
	}
}

// A failed running durable Put reverts the in-memory transition so the
// identical controller retry re-attempts the write instead of being deduped
// against state that never reached the store.
func TestHostedRemoteCleanupDurableRunningPutFailureRetries(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := launchRemoteRunningJob(t, fx)

	attempts := 0
	fx.store.beforePut = func(HostedJobRow) { attempts++ }
	fx.store.mu.Lock()
	fx.store.failPut = func(HostedJobRow) bool { return true }
	fx.store.mu.Unlock()

	raw := json.RawMessage(`{"cleanup_acknowledged":true}`)
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err == nil {
		t.Fatal("failed durable Put accepted")
	}
	if row, _ := fx.store.row(v.ID); row.RemoteCleanupState != "" {
		t.Fatalf("failed Put persisted proof: %+v", row)
	}
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err == nil {
		t.Fatal("second failed durable Put accepted")
	}
	if attempts != 2 {
		t.Fatalf("failed durable retries=%d, want 2 re-attempted Puts", attempts)
	}
	if got := fx.h.LockSurvivors(); len(got) != 1 {
		t.Fatalf("failed durable Put cleared survivor: %+v", got)
	}

	fx.store.mu.Lock()
	fx.store.failPut = nil
	fx.store.mu.Unlock()
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if row, _ := fx.store.row(v.ID); row.RemoteCleanupState != RemoteCleanupAcked || row.RemoteCleanupProven() {
		t.Fatalf("retried durable row=%+v", row)
	}
	before := attempts
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if attempts != before {
		t.Fatalf("unchanged durable proof re-Put: attempts=%d want %d", attempts, before)
	}

	fx.holders.exit(v.HolderID, 0)
	if got := fx.h.LockSurvivors(); len(got) != 0 {
		t.Fatalf("survivors=%+v", got)
	}
}

func TestHostedRemoteCleanupDurableNeverStartedRunning(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := launchRemoteRunningJob(t, fx)

	raw := json.RawMessage(`{"cleanup_state":"never_started"}`)
	before := cleanupPutCount(fx.store)
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if got := cleanupPutCount(fx.store); got != before+1 {
		t.Fatalf("durable never_started puts=%d, want %d", got, before+1)
	}
	if row, _ := fx.store.row(v.ID); row.RemoteCleanupState != RemoteCleanupNeverStarted || row.RemoteCleanupProven() {
		t.Fatalf("running never_started row=%+v", row)
	}
	if got := fx.h.LockSurvivors(); len(got) != 1 {
		t.Fatalf("pending never_started leaked census pass: %+v", got)
	}
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if got := cleanupPutCount(fx.store); got != before+1 {
		t.Fatalf("identical never_started retry wrote again: puts=%d", got)
	}

	fx.holders.exit(v.HolderID, 0)
	if row, _ := fx.store.row(v.ID); !row.RemoteCleanupProven() || row.RemoteCleanupState != RemoteCleanupNeverStarted {
		t.Fatalf("terminal never_started row=%+v", row)
	}
	if got := fx.h.LockSurvivors(); len(got) != 0 {
		t.Fatalf("survivors=%+v", got)
	}
}

// Terminal rows keep the direct path's dedup: the durable variant Puts once
// and an identical retry writes nothing.
func TestHostedRemoteCleanupDurableTerminalDedup(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := launchRemoteRunningJob(t, fx)
	fx.holders.exit(v.HolderID, 0)

	raw := json.RawMessage(`{"cleanup_acknowledged":true}`)
	before := cleanupPutCount(fx.store)
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if got := cleanupPutCount(fx.store); got != before+1 {
		t.Fatalf("terminal durable puts=%d, want %d", got, before+1)
	}
	if row, _ := fx.store.row(v.ID); !row.RemoteCleanupProven() {
		t.Fatalf("terminal durable row=%+v", row)
	}
	if err := fx.h.RecordRemoteCleanupDurable("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if got := cleanupPutCount(fx.store); got != before+1 {
		t.Fatalf("identical terminal retry wrote again: puts=%d", got)
	}
}
