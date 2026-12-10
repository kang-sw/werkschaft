package wsagent

import (
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorkerLifecycleCapturesHolderIdentityAndSyntheticEnd(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	lead := h.lead(BackendClaude, LeadOptions{})
	var mu sync.Mutex
	var got []LifecycleTransition
	stop := h.runner.Watch(func(st State) {
		if st.Transition != nil {
			mu.Lock()
			got = append(got, *st.Transition)
			mu.Unlock()
		}
	})
	defer stop()
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite,
		delegatedAuthority: true, Root: h.root, Prompt: "work", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, `{"type":"agent_start"}`)
	waitKind := func(kind string) LifecycleTransition {
		t.Helper()
		var found LifecycleTransition
		eventually(t, "lifecycle "+kind, func() bool {
			mu.Lock()
			defer mu.Unlock()
			for _, event := range got {
				if event.Kind == kind {
					found = event
					return true
				}
			}
			return false
		})
		return found
	}
	started := waitKind("started")
	if started.HolderID != holder || started.At.IsZero() {
		t.Fatalf("identity=%+v", started)
	}
	// A process exit synthesizes TurnEnd without a backend TurnID.
	h.holders.exit(holder, 1)
	failed := waitKind("failed")
	if failed.HolderID != holder || failed.TurnStartSeq != started.TurnStartSeq {
		t.Fatalf("lost turn identity %+v vs %+v", started, failed)
	}
	if _, err := h.runner.CloseConversation(child.ID); err != nil {
		t.Fatal(err)
	}
	closed := waitKind("closed")
	if closed.OpenGen != 1 {
		t.Fatalf("close generation %+v", closed)
	}
	// The observer's captured identity must not alias later runner mutation.
	before := started
	c := h.runner.conv(child.ID)
	if c != nil {
		c.mu.Lock()
		c.rec.HolderID = "changed"
		c.mu.Unlock()
	}
	if started != before {
		t.Fatal("captured identity mutated")
	}
}

// Recovery must preserve the interrupted result while emitting the existing
// failed lifecycle kind understood by whiteboard append-only history readers.
func TestInterruptedRecoveryEmitsFailedLifecycle(t *testing.T) {
	t.Parallel()
	h, _ := spawnHarness(t)
	id := h.spawn("first", leadParent).ID
	h.backend.waitProc(t, 0).nextSent(t)
	wstestutil.Wait(t, "open turn", func() (bool, string) {
		rec := h.runner.conv(id).record()
		return rec.TurnOpen, "waiting for durable turn boundary"
	})
	h.runner.Close()
	h.runner = NewRunner(h.config)
	t.Cleanup(h.runner.Close)
	var mu sync.Mutex
	var transitions []LifecycleTransition
	stop := h.runner.Watch(func(st State) {
		if st.ID == id && st.Transition != nil {
			mu.Lock()
			transitions = append(transitions, *st.Transition)
			mu.Unlock()
		}
	})
	defer stop()
	h.runner.Start(nil)
	wstestutil.Wait(t, "recovery lifecycle", func() (bool, string) {
		mu.Lock()
		defer mu.Unlock()
		return len(transitions) > 0, "waiting for recovery transition"
	})
	h.runner.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(transitions) != 1 || transitions[0].Kind != "failed" {
		t.Fatalf("recovery transitions = %+v", transitions)
	}
	rec := h.runner.conv(id).record()
	if rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnInterrupted || rec.TurnOpen {
		t.Fatalf("recovered record = %+v", rec)
	}
}
