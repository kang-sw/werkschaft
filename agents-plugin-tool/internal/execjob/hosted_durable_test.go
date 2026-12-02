package execjob

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
)

func TestHolderGoneDurableRetriesFailedTerminalWrite(t *testing.T) {
	store := newMemHostedStore()
	holder := "gc-0123456789abcdef0123456789abcdef-1"
	row := HostedJobRow{ID: "job", HolderID: holder, State: HostedExited}
	j := &hostedJob{row: row, out: NewOutputRings(1<<20, 2<<20).NewJob()}
	h := &Hosted{opts: HostedOptions{Store: store, Log: io.Discard}, jobs: map[string]*hostedJob{"job": j}, byHolder: map[string]*hostedJob{holder: j}}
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
