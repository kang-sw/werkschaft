package wsagent

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func sessionGCFixture(t *testing.T, width int) *Runner {
	t.Helper()
	r := NewRunner(Options{Dir: t.TempDir()})
	r.loadClosed(Record{ReplyID: "root", ClosedAt: "2026-01-01T00:00:00Z"})
	parent := safeStopParent("root", false)
	for i := 0; i < width; i++ {
		id := fmt.Sprintf("child%d", i)
		r.loadClosed(Record{ReplyID: id, Parent: &parent, ClosedAt: "2026-01-01T00:00:00Z"})
	}
	r.mu.Lock()
	r.closed["root"] = Record{ReplyID: "root", ClosedAt: "2026-01-01T00:00:00Z"}
	for id := range r.closed {
		if id != "root" {
			delete(r.closed, id)
		}
	}
	r.mu.Unlock()
	return r
}

func TestSessionGCWideColdSteps(t *testing.T) {
	r := sessionGCFixture(t, 257)
	steps := 0
	proof := r.prepareChildGC(context.Background(), "root", func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		steps++
		if len(r.closed) != 1 {
			t.Error("walk hydrated cold records")
		}
	})
	if proof == nil || steps != 4 {
		t.Fatalf("proof=%v steps=%d", proof != nil, steps)
	}
	finish := proof(func() bool { return true })
	if finish == nil {
		t.Fatal("commit vetoed")
	}
	finish()
}

func TestSessionGCInvalidation(t *testing.T) {
	for _, mode := range []string{"park-before", "park-after", "pending-before", "pending-after", "pending-descendant-after", "edge", "midwalk", "cancel", "cancel-after", "closing", "missing", "live", "unparking", "expiring", "unknown", "cycle", "depth", "lead", "non-ended"} {
		t.Run(mode, func(t *testing.T) {
			r := sessionGCFixture(t, 130)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			park := func() {
				r.mu.Lock()
				rec, _ := r.closedRecordLocked("child0")
				r.registerParkedLocked(rec)
				r.mu.Unlock()
			}
			pending := func() func() {
				// Legacy closed-only rows are allowed reservation parents.
				r.mu.Lock()
				delete(r.closedIndex, "root")
				r.mu.Unlock()
				_, release, err := r.reserveParentSlot(safeStopParent("root", false), false)
				if err != nil {
					t.Fatal(err)
				}
				return release
			}
			switch mode {
			case "park-before":
				park()
			case "pending-before":
				defer pending()()
			case "cancel":
				cancel()
			case "closing":
				r.closing = true
			case "missing":
				delete(r.closed, "root")
				delete(r.closedIndex, "root")
			case "live":
				r.convs["root"] = &conv{}
			case "unparking":
				r.unparking = map[string]chan struct{}{"root": make(chan struct{})}
			case "expiring":
				r.expiring = map[string]chan struct{}{"root": make(chan struct{})}
			case "lead":
				rec := r.closed["root"]
				rec.Lead = true
				r.closed["root"] = rec
			case "non-ended":
				rec := r.closed["root"]
				rec.ClosedAt = ""
				r.closed["root"] = rec
			case "unknown":
				r.childrenIndex[safeStopParent("root", false)]["unknown"] = true
			case "cycle":
				p := safeStopParent("child0", false)
				rec := r.closed["root"]
				rec.Parent = &p
				r.closed["root"] = rec
				r.childrenIndex[p] = map[string]bool{"root": true}
			case "depth":
				for i := 0; i < 34; i++ {
					p := safeStopParent("root", false)
					if i > 0 {
						p = safeStopParent(fmt.Sprintf("deep%d", i-1), false)
					}
					r.loadClosed(Record{ReplyID: fmt.Sprintf("deep%d", i), Parent: &p, ClosedAt: "2026-01-01T00:00:00Z"})
				}
			}
			if mode == "pending-descendant-after" {
				r.mu.Lock()
				rec, _ := r.closedRecordLocked("child0")
				r.closed["child0"] = rec
				delete(r.closedIndex, "child0")
				r.mu.Unlock()
			}
			var step func()
			if mode == "midwalk" {
				step = park
			}
			proof := r.prepareChildGC(ctx, "root", step)
			switch mode {
			case "park-after":
				park()
			case "pending-after":
				before := r.descendantRev.Load()
				release := pending()
				release()
				if before != r.descendantRev.Load() {
					t.Fatal("reservation changed edges")
				}
			case "pending-descendant-after":
				before := r.descendantRev.Load()
				_, release, err := r.reserveParentSlot(safeStopParent("child0", false), false)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
				if before != r.descendantRev.Load() {
					t.Fatal("reservation changed edges")
				}
			case "edge":
				r.mu.Lock()
				before := r.childGCRev
				parent := safeStopParent("root", false)
				r.indexChildEdgeLocked(&parent, "new")
				after := r.childGCRev
				r.mu.Unlock()
				if before != after {
					t.Fatal("edge changed transition revision")
				}
			case "cancel-after":
				cancel()
			}
			if proof != nil && proof(func() bool { t.Fatal("invalid proof called detach"); return true }) != nil {
				t.Fatal("invalid commit")
			}
			if mode == "park-after" || mode == "pending-after" || mode == "pending-descendant-after" || mode == "edge" || mode == "cancel-after" {
				if proof == nil {
					t.Fatal("expected initial proof")
				}
			} else if proof != nil {
				t.Fatal("expected preparation veto")
			}
		})
	}
}

func sessionGCGroupFixture(t *testing.T) (*Runner, string, string) {
	t.Helper()
	r := NewRunner(Options{Dir: t.TempDir()})
	parent := safeStopParent("grppar0001", false)
	r.loadClosed(Record{ReplyID: "grppar0001", ClosedAt: "2026-01-01T00:00:00Z"})
	r.loadClosed(Record{ReplyID: "grpchld001", Parent: &parent, ClosedAt: "2026-01-01T00:00:00Z"})
	r.loadClosed(Record{ReplyID: "grpchld002", Parent: &parent, HandedOffAt: "2026-01-01T00:00:00Z"})
	return r, "grpchld001", "grpchld002"
}

func TestSessionGCGroupPlanner(t *testing.T) {
	ctx := context.Background()
	t.Run("nil-and-empty", func(t *testing.T) {
		r, _, _ := sessionGCGroupFixture(t)
		if r.PrepareChildGCGroup(ctx, nil) != nil || r.PrepareChildGCGroup(ctx, []string{}) != nil || r.PrepareChildGCGroup(ctx, []string{""}) != nil {
			t.Fatal("empty group produced proof")
		}
	})
	t.Run("rejects-lead", func(t *testing.T) {
		r, child, _ := sessionGCGroupFixture(t)
		r.loadClosed(Record{ReplyID: "grplead001", Lead: true, ClosedAt: "2026-01-01T00:00:00Z"})
		if r.PrepareChildGCGroup(ctx, []string{"grplead001"}) != nil {
			t.Fatal("lead accepted")
		}
		if r.PrepareChildGCGroup(ctx, []string{child, "grplead001"}) != nil {
			t.Fatal("mixed lead group accepted")
		}
	})
	t.Run("accepts-dedup-and-cleans-once", func(t *testing.T) {
		r, first, second := sessionGCGroupFixture(t)
		store, snap := openCutoverTestMeta(t, r.opts.Dir)
		r.SetMeta(store, snap)
		t.Cleanup(r.Close)
		r.mu.Lock()
		rec, _ := r.closedRecordLocked(first)
		rec.Backend, rec.WebResearchOnly = "werk", true
		r.closed[first] = rec
		r.mu.Unlock()
		scratch, err := PrepareWebResearchScratchDir(r.opts.Dir, first)
		if err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		rec, _ = r.closedRecordLocked(first)
		rec.Cwd = scratch
		r.closed[first] = rec
		r.mu.Unlock()
		for _, id := range []string{first, second} {
			if err := store.PutRecord(ctx, id, "", []byte(`{"reply_id":"`+id+`"}`)); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{ReplyID: first, Backend: "werk", JSON: []byte(`{"reply_id":"grpchld001"}`)}); err != nil {
			t.Fatal(err)
		}
		proof := r.PrepareChildGCGroup(ctx, []string{first, "", first, second})
		if proof == nil {
			t.Fatal("valid child group rejected")
		}
		detaches := 0
		finish := proof(func() bool {
			detaches++
			return true
		})
		if finish == nil || detaches != 1 {
			t.Fatalf("commit finish=%v detaches=%d", finish != nil, detaches)
		}
		r.mu.Lock()
		for _, id := range []string{first, second} {
			if _, ok := r.closedRecordLocked(id); ok {
				t.Fatalf("%s retained in runner", id)
			}
		}
		r.mu.Unlock()
		if proof(func() bool { t.Fatal("reused proof"); return true }) != nil {
			t.Fatal("reused group proof")
		}
		finish()
		if _, err := os.Stat(scratch); !os.IsNotExist(err) {
			t.Fatalf("scratch survived finish: %v", err)
		}
		for _, id := range []string{first, second} {
			if _, found, err := store.Record(ctx, id); err != nil || found {
				t.Fatalf("meta record %s survived finish: found=%v err=%v", id, found, err)
			}
		}
		if _, found, err := store.DurableAgentRecord(ctx, first); err != nil || found {
			t.Fatalf("durable record survived finish: found=%v err=%v", found, err)
		}
	})
	t.Run("detach-false-retains-and-consumes", func(t *testing.T) {
		r, child, _ := sessionGCGroupFixture(t)
		proof := r.PrepareChildGCGroup(ctx, []string{child})
		if proof == nil {
			t.Fatal("no proof")
		}
		if proof(func() bool { return false }) != nil {
			t.Fatal("failed detach committed")
		}
		r.mu.Lock()
		_, retained := r.closedRecordLocked(child)
		r.mu.Unlock()
		if !retained {
			t.Fatal("failed detach removed child")
		}
		if proof(func() bool { t.Fatal("consumed proof retried detach"); return true }) != nil {
			t.Fatal("failed proof was reusable")
		}
	})
	for _, mode := range []string{"descendant-edge", "childGCRev", "cancel"} {
		t.Run("invalidates/"+mode, func(t *testing.T) {
			r, child, _ := sessionGCGroupFixture(t)
			groupCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			proof := r.PrepareChildGCGroup(groupCtx, []string{child})
			if proof == nil {
				t.Fatal("no proof")
			}
			switch mode {
			case "descendant-edge":
				r.mu.Lock()
				p := safeStopParent(child, false)
				r.indexChildEdgeLocked(&p, "grpchld999")
				r.mu.Unlock()
			case "childGCRev":
				r.mu.Lock()
				r.childGCRev++
				r.mu.Unlock()
			case "cancel":
				cancel()
			}
			if proof(func() bool { t.Fatal("stale proof detached"); return true }) != nil {
				t.Fatal("stale proof committed")
			}
			r.mu.Lock()
			_, retained := r.closedRecordLocked(child)
			r.mu.Unlock()
			if !retained {
				t.Fatal("stale proof removed child")
			}
		})
	}
}

func TestSessionGCDetachAtomicAndOneUse(t *testing.T) {
	r := sessionGCFixture(t, 0)
	proof := r.PrepareChildGC(context.Background(), "root")
	if proof == nil {
		t.Fatal("no proof")
	}
	if proof(func() bool { return false }) != nil {
		t.Fatal("failed rename committed")
	}
	if _, ok := r.closed["root"]; !ok {
		t.Fatal("failure removed runner")
	}
	if proof(func() bool { t.Fatal("reused failed proof"); return true }) != nil {
		t.Fatal("reused")
	}
	scratch, err := PrepareWebResearchScratchDir(r.opts.Dir, "root")
	if err != nil {
		t.Fatal(err)
	}
	rec := r.closed["root"]
	rec.WebResearchOnly = true
	rec.Cwd = scratch
	r.closed["root"] = rec
	proof = r.PrepareChildGC(context.Background(), "root")
	finish := proof(func() bool {
		if _, ok := r.closed["root"]; !ok {
			t.Fatal("removed before detach")
		}
		return true
	})
	if finish == nil {
		t.Fatal("no finish")
	}
	if _, ok := r.closed["root"]; ok {
		t.Fatal("runner retained after commit")
	}
	if _, err := os.Stat(scratch); err != nil {
		t.Fatal(err)
	}
	finish()
	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove scratch: %v", err)
	}
	if proof(func() bool { t.Fatal("reused success"); return true }) != nil {
		t.Fatal("reused")
	}
}
