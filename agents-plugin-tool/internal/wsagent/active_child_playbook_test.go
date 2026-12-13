package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type stubProcess struct{ Process }

func TestHasActiveChildPlaybookStatusAndMatching(t *testing.T) {
	t.Parallel()

	var nilRunner *Runner
	leadParent := ParentRef{Kind: ParentLead, ReplyID: "lead-1"}
	convParent := ParentRef{Kind: ParentConversation, ReplyID: "lead-1"}
	if nilRunner.HasActiveChildPlaybook(leadParent, "review-handler") {
		t.Fatal("nil runner returned true")
	}

	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)

	if r.HasActiveChildPlaybook(ParentRef{Kind: ParentLead, ReplyID: ""}, "review-handler") {
		t.Fatal("empty parent ReplyID returned true")
	}
	if r.HasActiveChildPlaybook(leadParent, "") {
		t.Fatal("empty playbook returned true")
	}

	addConv := func(id string, c *conv) {
		c.r = r
		c.id = id
		r.mu.Lock()
		if r.convs == nil {
			r.convs = map[string]*conv{}
		}
		r.convs[id] = c
		r.indexChildLocked(c.rec)
		r.mu.Unlock()
		t.Cleanup(func() {
			r.mu.Lock()
			delete(r.convs, id)
			r.mu.Unlock()
		})
	}

	cases := []struct {
		name   string
		parent ParentRef
		c      *conv
		want   bool
	}{
		{
			name:   "running",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-running", Parent: &leadParent, Playbook: "review-handler"}, turn: true},
			want:   true,
		},
		{
			name:   "standalone_compaction",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-compacting", Parent: &leadParent, Playbook: "review-handler"}, cmpActive: true},
			want:   true,
		},
		{
			name:   "background",
			parent: convParent,
			c:      &conv{rec: Record{ReplyID: "c-bg", Parent: &convParent, Playbook: "review-handler"}, bgTasks: 1},
			want:   true,
		},
		{
			name:   "starting_held",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-start-held", Parent: &leadParent, Playbook: "review-handler"}, held: 1},
			want:   true,
		},
		{
			name:   "starting_mail",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-start-mail", Parent: &leadParent, Playbook: "review-handler", Mail: []string{"m1"}}},
			want:   true,
		},
		{
			name:   "idle_process",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-idle", Parent: &leadParent, Playbook: "review-handler"}, proc: stubProcess{}, held: 1},
			want:   false,
		},
		{
			name:   "waiting",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-waiting", Parent: &leadParent, Playbook: "review-handler"}},
			want:   false,
		},
		{
			name:   "failed_starting",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-failed", Parent: &leadParent, Playbook: "review-handler"}, held: 1, lastErr: "boom"},
			want:   false,
		},
		{
			name:   "failed_unrequested_warn",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-warn", Parent: &leadParent, Playbook: "review-handler"}, held: 1, unrequestedCmdWarn: "warn"},
			want:   false,
		},
		{
			name:   "closed_flag",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-closed", Parent: &leadParent, Playbook: "review-handler"}, turn: true, closed: true},
			want:   false,
		},
		{
			name:   "closed_at",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-closed-at", Parent: &leadParent, Playbook: "review-handler", ClosedAt: "2026-12-13T00:00:00Z"}, turn: true},
			want:   false,
		},
		{
			name:   "handed_off",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-handoff", Parent: &leadParent, Playbook: "review-handler", HandedOffAt: "2026-12-13T00:00:00Z"}, turn: true},
			want:   false,
		},
		{
			name:   "parked_out",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-parked", Parent: &leadParent, Playbook: "review-handler"}, turn: true, parkedOut: true},
			want:   false,
		},
		{
			name:   "other_playbook",
			parent: leadParent,
			c:      &conv{rec: Record{ReplyID: "c-other-pb", Parent: &leadParent, Playbook: "delegate-implementer"}, turn: true},
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sub := NewRunner(Options{Dir: t.TempDir()})
			t.Cleanup(sub.Close)
			tc.c.r = sub
			tc.c.id = tc.c.rec.ReplyID
			sub.mu.Lock()
			sub.convs = map[string]*conv{tc.c.id: tc.c}
			sub.mu.Unlock()
			t.Cleanup(func() {
				sub.mu.Lock()
				delete(sub.convs, tc.c.id)
				sub.mu.Unlock()
			})

			got := sub.HasActiveChildPlaybook(tc.parent, "review-handler")
			if got != tc.want {
				t.Fatalf("HasActiveChildPlaybook = %v, want %v", got, tc.want)
			}
			// Verify parity with AgentStatus(c.memoryState()) for non-parked live states.
			if !tc.c.parkedOut && tc.c.rec.ClosedAt == "" && !tc.c.rec.handedOff() && tc.c.rec.Playbook == "review-handler" {
				st := tc.c.memoryState()
				status := AgentStatus(st)
				wantActive := status == AgentRunning || status == AgentStarting || status == AgentBackground
				if got != wantActive {
					t.Fatalf("HasActiveChildPlaybook=%v disagrees with AgentStatus=%q", got, status)
				}
			}
		})
	}

	// Verify ParentLead vs ParentConversation isolation and direct-parent-only matching.
	grandchildParent := ParentRef{Kind: ParentConversation, ReplyID: "child-conv"}
	addConv("child-conv", &conv{rec: Record{ReplyID: "child-conv", Parent: &leadParent, Playbook: "delegate-implementer"}, turn: true})
	addConv("grandchild", &conv{rec: Record{ReplyID: "grandchild", Parent: &grandchildParent, Playbook: "review-handler"}, turn: true})

	if r.HasActiveChildPlaybook(leadParent, "review-handler") {
		t.Fatal("grandchild matched grandparent")
	}
	if !r.HasActiveChildPlaybook(grandchildParent, "review-handler") {
		t.Fatal("direct parent did not match active grandchild")
	}
	if r.HasActiveChildPlaybook(convParent, "delegate-implementer") {
		t.Fatal("ParentConversation matched ParentLead child")
	}
	if !r.HasActiveChildPlaybook(leadParent, "delegate-implementer") {
		t.Fatal("ParentLead did not match direct child")
	}
}

func TestHasActiveChildPlaybookColdChildNoStorageIO(t *testing.T) {
	clk := newTestClock()
	leadParent := ParentRef{Kind: ParentLead, ReplyID: "lead-cold"}

	t.Run("sqlite_cold_child_closed_store", func(t *testing.T) {
		dir := t.TempDir()
		store, _ := openCutoverTestMeta(t, dir)
		coldRec := Record{
			ReplyID:   "coldreview",
			Root:      "/root",
			WSKey:     "ws-cold-review",
			Backend:   "fixture",
			Parent:    &leadParent,
			Playbook:  "review-handler",
			CreatedAt: clk.Now().Add(-3 * day).UTC().Format(time.RFC3339),
			ClosedAt:  clk.Now().Add(-2 * day).UTC().Format(time.RFC3339),
		}
		raw, err := json.Marshal(coldRec)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(context.Background(), coldRec.ReplyID, "", raw); err != nil {
			t.Fatal(err)
		}
		snap, err := store.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		r := NewRunner(Options{Dir: dir, Now: clk.Now, closedColdCap: 1})
		t.Cleanup(r.Close)
		r.SetMeta(store, snap)

		r.mu.Lock()
		r.indexChildLocked(coldRec)
		r.indexClosedLocked(coldRec, closedState(coldRec))
		// Evict warm closed record so only cold closedIndex + childrenIndex remain.
		delete(r.closed, coldRec.ReplyID)
		r.mu.Unlock()

		// Close SQLite store: any store probe after index lookup would fail.
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		if _, ok := r.RecordByReplyID(coldRec.ReplyID); ok {
			t.Fatal("expected RecordByReplyID on cold child to fail against closed SQLite store")
		}

		before := wsstate.FileIOCounters()
		if r.HasActiveChildPlaybook(leadParent, "review-handler") {
			t.Fatal("cold child reported active")
		}
		if after := wsstate.FileIOCounters(); !reflect.DeepEqual(after, before) {
			t.Fatalf("HasActiveChildPlaybook touched disk: before=%+v after=%+v", before, after)
		}
		if allocs := testing.AllocsPerRun(50, func() {
			if r.HasActiveChildPlaybook(leadParent, "review-handler") {
				t.Fatal("cold child reported active")
			}
		}); allocs != 0 {
			t.Fatalf("cold child HasActiveChildPlaybook allocs=%g, want 0", allocs)
		}
	})

	t.Run("legacy_file_cold_child_zero_io", func(t *testing.T) {
		dir := t.TempDir()
		r := NewRunner(Options{Dir: dir, Now: clk.Now, closedColdCap: 1})
		t.Cleanup(r.Close)

		coldRec := Record{
			ReplyID:   "cold-legacy",
			Root:      "/root",
			WSKey:     "ws-cold-legacy",
			Backend:   "fixture",
			Parent:    &leadParent,
			Playbook:  "review-handler",
			CreatedAt: clk.Now().Add(-3 * day).UTC().Format(time.RFC3339),
			ClosedAt:  clk.Now().Add(-2 * day).UTC().Format(time.RFC3339),
		}
		if err := writeRecord(wsdashboard.SessionDir(dir, coldRec.ReplyID), coldRec); err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		r.indexChildLocked(coldRec)
		r.indexClosedLocked(coldRec, closedState(coldRec))
		delete(r.closed, coldRec.ReplyID)
		r.mu.Unlock()

		before := wsstate.FileIOCounters()
		if r.HasActiveChildPlaybook(leadParent, "review-handler") {
			t.Fatal("cold legacy child reported active")
		}
		if after := wsstate.FileIOCounters(); !reflect.DeepEqual(after, before) {
			t.Fatalf("HasActiveChildPlaybook touched disk: before=%+v after=%+v", before, after)
		}

		// Contrast: RecordByReplyID hits disk for the same cold child.
		if rec, ok := r.RecordByReplyID(coldRec.ReplyID); !ok || rec.ReplyID != coldRec.ReplyID {
			t.Fatalf("RecordByReplyID(%q) = %+v, %v", coldRec.ReplyID, rec, ok)
		}
		if after := wsstate.FileIOCounters(); reflect.DeepEqual(after, before) {
			t.Fatal("expected RecordByReplyID to perform file I/O on cold legacy child")
		}
	})
}

func TestHasActiveChildPlaybookClosureAndCoolingRace(t *testing.T) {
	t.Parallel()

	parent := ParentRef{Kind: ParentLead, ReplyID: "lead-race"}
	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)

	for i := range 20 {
		id := fmt.Sprintf("race-%d", i)
		c := &conv{
			r:    r,
			id:   id,
			rec:  Record{ReplyID: id, Parent: &parent, Playbook: "review-handler"},
			turn: true,
		}
		r.mu.Lock()
		if r.convs == nil {
			r.convs = map[string]*conv{}
		}
		r.convs[id] = c
		r.indexChildLocked(c.rec)
		r.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 20 {
				_ = r.HasActiveChildPlaybook(parent, "review-handler")
			}
		}()
		go func() {
			defer wg.Done()
			c.mu.Lock()
			if i%2 == 0 {
				c.closed = true
				c.rec.ClosedAt = "2026-12-13T00:00:00Z"
			} else {
				c.parkedOut = true
			}
			c.mu.Unlock()
			r.mu.Lock()
			delete(r.convs, id)
			r.mu.Unlock()
		}()
		wg.Wait()

		if r.HasActiveChildPlaybook(parent, "review-handler") {
			t.Fatalf("iteration %d: closed/parked child still reported active", i)
		}
	}
}
