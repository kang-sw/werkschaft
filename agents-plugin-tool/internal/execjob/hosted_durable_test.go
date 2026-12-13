package execjob

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

func TestHolderGoneDurableRetriesFailedTerminalWrite(t *testing.T) {
	store := newMemHostedStore()
	holder := "gc-0123456789abcdef0123456789abcdef-1"
	row := HostedJobRow{ID: "job", HolderID: holder, State: HostedExited}
	j := &hostedJob{row: row, out: NewOutputRings(RingOptions{ChunkBytes: 131072, HeadChunks: 64, TailChunks: 192, RAMBytes: 1048576, IdleTTL: -1}).NewJob("")}
	h := &Hosted{opts: HostedOptions{Store: store, Log: io.Discard, MaxResidentBytes: HostedMaxResidentBytes, MaxHistoryJobs: HostedMaxHistoryJobs, MinOwnerRetained: HostedMinOwnerRetained}, jobs: map[string]*hostedJob{"job": j}, byHolder: map[string]*hostedJob{holder: j}, rings: j.out.rings}
	h.initHUD()
	h.hudTouchLocked(j)
	session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: "job"})
	desc := wsholder.Descriptor{ID: holder, Session: session}
	store.failPut = func(HostedJobRow) bool { return true }
	if err := h.HolderGoneDurable(desc, wsholder.Exit{}); err == nil {
		t.Fatal("failed store write reported durable")
	}
	if _, ok := store.row("job"); ok {
		t.Fatal("failed write stored row")
	}
	store.failPut = nil
	if err := h.HolderGoneDurable(desc, wsholder.Exit{}); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.row("job"); !ok || !got.Terminal() {
		t.Fatalf("terminal retry missing: %+v", got)
	}
}

func TestHolderGoneDurableWaitsForBindingAndDeletion(t *testing.T) {
	session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: "job"})
	desc := wsholder.Descriptor{ID: "gc-0123456789abcdef0123456789abcdef-1", Session: session}
	h := &Hosted{jobs: map[string]*hostedJob{"job": {row: HostedJobRow{ID: "job", State: HostedRunning}}}}
	if err := h.HolderGoneDurable(desc, wsholder.Exit{}); err == nil {
		t.Fatal("unbound launch acknowledged")
	}
	h.jobs["job"].row.HolderID = "newer-holder"
	if err := h.HolderGoneDurable(desc, wsholder.Exit{}); err != nil {
		t.Fatalf("stale holder exit: %v", err)
	}
	delete(h.jobs, "job")
	h.deleting = map[string]*tombstone{"job": {claim: 1}}
	if err := h.HolderGoneDurable(desc, wsholder.Exit{}); err == nil {
		t.Fatal("pending row deletion acknowledged")
	}
	delete(h.deleting, "job")
	if err := h.HolderGoneDurable(desc, wsholder.Exit{}); err != nil {
		t.Fatalf("unowned orphan exit: %v", err)
	}
}

func TestHolderGoneDurableIgnoresLegacyCopyForCore(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	defer fx.h.Close()
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.HolderID = "gc-0123456789abcdef0123456789abcdef-1"
	fx.h.mu.Unlock()
	path := filepath.Join(fx.exitDir, v.ID+".json")
	if err := os.WriteFile(path, []byte(`{"exit_code":7,"reason":"child_exited"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !fx.h.endFromExitCopy(j, true) {
		t.Fatal("complete census did not settle missing Core child")
	}
	fx.h.mu.Lock()
	state := j.row.State
	fx.h.mu.Unlock()
	if state != HostedLost {
		t.Fatalf("Core child consumed stale legacy exit: %s", state)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("Core cleanup removed unrelated legacy copy: %v", err)
	}
}

// A census retry can arrive after NewHosted binds but before Start recovers
// the holder ring. It must leave the row running and Core unacknowledged.
func TestHolderGoneDurableWaitsForOutputRecovery(t *testing.T) {
	holder := "gc-0123456789abcdef0123456789abcdef-1"
	session := json.RawMessage(`{"kind":"exec","exec_id":"job"}`)
	j := &hostedJob{row: HostedJobRow{ID: "job", HolderID: holder, State: HostedRunning}, recovering: true}
	h := &Hosted{jobs: map[string]*hostedJob{"job": j}}
	code := 7
	if err := h.HolderGoneDurable(wsholder.Descriptor{ID: holder, Session: session}, wsholder.Exit{ExitCode: &code}); err == nil {
		t.Fatal("unreplayed exit acknowledged")
	}
	if j.row.Terminal() {
		t.Fatal("unreplayed row ended")
	}
}
