package wsagent

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestClosedHydrationStartupLeavesUnrequestedRowsCold(t *testing.T) {
	t.Parallel()
	for _, n := range []int{5, 60} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			for _, publication := range []bool{false, true} {
				t.Run(fmt.Sprint(publication), func(t *testing.T) {
					var reads atomic.Int64
					r := NewRunner(Options{Dir: t.TempDir(), closedSnapshotRead: func(string) { reads.Add(1) }})
					for i := 0; i < n; i++ {
						rec := Record{ReplyID: fmt.Sprintf("closed%04d", i), WSKey: "fixture", Root: r.opts.Dir, Backend: BackendClaude, ClosedAt: time.Now().UTC().Format(time.RFC3339)}
						if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, time.Now())); err != nil {
							t.Fatal(err)
						}
						if err := writeRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
							t.Fatal(err)
						}
					}
					if len(r.List()) != 0 {
						t.Fatal("fixture unexpectedly loaded before Start")
					}
					if publication {
						serving := make(chan struct{})
						r.StartForPublication(nil, serving)
						close(serving)
					} else {
						r.Start(nil)
					}
					if len(r.List()) != n {
						t.Fatalf("loaded %d records, want %d", len(r.List()), n)
					}
					// Close joins all startup work, proving the negative after serving.
					r.Close()
					if reads.Load() != 0 || len(r.closedRows) != 0 {
						t.Fatalf("reads=%d rows=%d", reads.Load(), len(r.closedRows))
					}
					t.Logf("N=%d publication=%v closedSnapshotRead=%d", n, publication, reads.Load())
				})
			}
		})
	}
}

func TestClosedHydrationRestartPanelAndExplicitAccess(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	lead := h.lead(BackendClaude, LeadOptions{})
	child := Record{ReplyID: "closedchild", WSKey: "child-key", Backend: BackendClaude, Root: h.root,
		ClosedAt: time.Now().UTC().Format(time.RFC3339), Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}}
	if err := wsdashboard.WriteRegistration(h.dir, registration(child, h.opts.Now())); err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, child.ReplyID), child); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(lead.ID)
	c.do(func() {
		c.live.applyQuietBatch(SpawnAgentEvents(closedState(child), child.WSKey))
		c.live.writeSnapshot()
	})
	h.runner.Close()
	snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, lead.ID)))
	if err != nil || len(snap.Agents) != 1 {
		t.Fatalf("persisted panel: %+v err=%v", snap.Agents, err)
	}
	writeRetentionSnapshotEvidence(t, h.dir, child.ReplyID, "claude-panel", 3456, 200000, "panel-cmd")
	other := child
	other.ReplyID = "unshownchild"
	if err := wsdashboard.WriteRegistration(h.dir, registration(other, h.opts.Now())); err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, other.ReplyID), other); err != nil {
		t.Fatal(err)
	}
	writeRetentionSnapshotEvidence(t, h.dir, other.ReplyID, "claude-explicit", 1234, 200000, "explicit-cmd")

	entered, release := make(chan struct{}), make(chan struct{})
	var once, unblock sync.Once
	var reads, otherReads atomic.Int64
	opts := h.opts
	opts.closedSnapshotRead = func(id string) {
		if id == child.ReplyID {
			reads.Add(1)
			once.Do(func() { close(entered) })
			<-release
		}
		if id == other.ReplyID {
			otherReads.Add(1)
		}
	}
	r := NewRunner(opts)
	serving := make(chan struct{})
	r.StartForPublication(nil, serving)
	t.Cleanup(r.Close)
	t.Cleanup(func() { unblock.Do(func() { close(release) }) })
	close(serving)
	wstestutil.WaitSignal(t, "panel hydration entered", entered)
	parent := r.resident(lead.ID)
	if parent == nil {
		t.Fatal("lead not resident")
	}
	for range 5 {
		parent.do(func() { parent.spawnDirty = true; parent.spawnNext = time.Time{}; parent.seedSpawnRows() })
	}
	if reads.Load() != 1 {
		t.Fatalf("concurrent refresh reads=%d", reads.Load())
	}
	unblock.Do(func() { close(release) })
	wstestutil.Wait(t, "hydrated row republished", func() (bool, string) {
		var found bool
		parent.do(func() {
			for _, a := range parent.live.st.Snapshot(r.opts.Now().UnixMilli()).Agents {
				if a.ID == "pi:"+child.ReplyID {
					found = a.ContextTokens == 3456 && a.ContextWindow == 200000 && a.Observed != nil && a.Observed.Current.Model == "claude-panel"
				}
			}
		})
		return found, "waiting for context and observed model"
	})
	for range 5 {
		parent.do(func() { parent.spawnDirty = true; parent.spawnNext = time.Time{}; parent.seedSpawnRows() })
	}
	if reads.Load() != 1 || otherReads.Load() != 0 {
		t.Fatalf("shown=%d unshown=%d", reads.Load(), otherReads.Load())
	}
	st, err := r.Get(other.ReplyID)
	if err != nil || st.ContextTokens == nil || *st.ContextTokens != 1234 || st.Observed == nil || st.Observed.Model != "claude-explicit" {
		t.Fatalf("Get=%+v err=%v", st, err)
	}
	if _, err := r.Transcript(other.ReplyID); err != nil {
		t.Fatal(err)
	}
	if otherReads.Load() != 1 {
		t.Fatalf("explicit reads=%d", otherReads.Load())
	}
}
