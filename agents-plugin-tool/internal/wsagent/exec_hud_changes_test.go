package wsagent

import (
	"reflect"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExecHUDChangesColdAncestorLabelsWakeOutsideLocks(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)
	root := Record{ReplyID: "root", Label: "root-label", Lead: true}
	ancestor := Record{ReplyID: "ancestor", Label: "old", Parent: &ParentRef{Kind: ParentLead, ReplyID: "root"}}
	leaf := Record{ReplyID: "leaf", Label: "leaf-label", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}}
	other := Record{ReplyID: "other", Label: "unrelated", Lead: true}
	r.mu.Lock()
	for _, rec := range []Record{root, ancestor, leaf, other} {
		r.storeClosedLocked(rec, State{ID: rec.ReplyID, Label: rec.Label, Parent: rec.Parent, Lead: rec.Lead})
		r.indexChildLocked(rec)
		delete(r.closed, rec.ReplyID) // cold summary is now the sole presentation source
	}
	r.mu.Unlock()
	beforeOther := r.Subtree("other")
	beforeRev := r.DescendantRevision()
	notified := make(chan []SubtreeNode, 8)
	// Reentering Subtree takes r.mu, proving callbacks run after mutation locks.
	r.SetExecPresentationChanged(func() { notified <- r.Subtree("root") })
	var initial []SubtreeNode
	wstestutil.Wait(t, "initial presentation callback", func() (bool, string) {
		select {
		case initial = <-notified:
			return true, ""
		default:
			return false, "pending"
		}
	})
	if len(initial) != 3 || !reflect.DeepEqual(initial[2].Path, []string{"old", "leaf-label"}) {
		t.Fatalf("initial=%+v", initial)
	}
	r.mu.Lock()
	ancestor.Label = "renamed"
	// storeClosedLocked overwrites the resident map first; the comparison must
	// use the prior closedSummary, otherwise this label-only wake is lost.
	r.storeClosedLocked(ancestor, State{ID: "ancestor", Label: ancestor.Label, Parent: ancestor.Parent})
	delete(r.closed, "ancestor")
	r.mu.Unlock()
	var changed []SubtreeNode
	wstestutil.Wait(t, "label-only callback", func() (bool, string) {
		select {
		case changed = <-notified:
			return true, ""
		default:
			return false, "pending"
		}
	})
	if len(changed) != 3 || changed[1].Label != "renamed" || changed[2].Depth != 2 || !reflect.DeepEqual(changed[2].Path, []string{"renamed", "leaf-label"}) {
		t.Fatalf("changed=%+v", changed)
	}
	if r.DescendantRevision() != beforeRev {
		t.Fatal("label edit changed edge-only revision")
	}
	if !reflect.DeepEqual(beforeOther, r.Subtree("other")) {
		t.Fatal("unrelated root presentation changed")
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 20; i++ {
		r.Subtree("root")
		r.Subtree("other")
	}
	if ops := wsstate.FileIOCounters()["file_io_total"] - before; ops != 0 {
		t.Fatalf("cold projection hydrated records: %d file ops", ops)
	}
	r.mu.Lock()
	for _, s := range r.closedIndex {
		if s.hydrated {
			t.Error("projection hydrated a closed summary")
		}
	}
	r.mu.Unlock()
}

func TestExecHUDChangesPresentationCoalescesEdgesAndCloseJoins(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)
	entered := make(chan struct{})
	release := make(chan struct{})
	var unblock sync.Once
	t.Cleanup(func() { unblock.Do(func() { close(release) }) })
	var callbacks int
	r.SetExecPresentationChanged(func() {
		callbacks++
		if callbacks == 1 {
			close(entered)
			<-release
		}
		r.Subtree("root")
	})
	wstestutil.WaitSignal(t, "initial callback entered", entered)
	r.mu.Lock()
	for i := 0; i < 100; i++ {
		rec := Record{ReplyID: "child", Parent: &ParentRef{Kind: ParentLead, ReplyID: "root"}}
		r.indexChildLocked(rec)
		r.unindexChildLocked(rec)
	}
	dirty, running := r.execPresentation.dirty, r.execPresentation.running
	r.mu.Unlock()
	if !dirty || !running {
		t.Fatal("mutation batch was not coalesced behind active callback")
	}
	closed := make(chan struct{})
	go func() { r.Close(); close(closed) }()
	wstestutil.Wait(t, "runner entered closing state", func() (bool, string) { r.mu.Lock(); defer r.mu.Unlock(); return r.closing, "closing" })
	select {
	case <-closed:
		t.Fatal("Close returned while callback was held")
	default:
	}
	unblock.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "Close joined callback", closed)
	if callbacks != 1 {
		t.Fatalf("callbacks after close=%d", callbacks)
	}
}
