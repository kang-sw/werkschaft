package wsagent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// RunWebResearch checks Err after resolving ExecOwner and before locking
// webResearch for admission. Pause the first check without canceling the call.
type deleteResearchContext struct {
	context.Context
	afterOwner func()
}

func (ctx deleteResearchContext) Err() error {
	ctx.afterOwner()
	return ctx.Context.Err()
}

func checkDeleteFences(t *testing.T, r *Runner, jobs *fakeExecJobs, id string, want bool) {
	t.Helper()
	jobs.mu.Lock()
	hosted := jobs.fenced[id]
	jobs.mu.Unlock()
	r.webResearch.mu.Lock()
	research := r.webResearch.fenced[id]
	r.webResearch.mu.Unlock()
	if hosted != want || research != want {
		t.Errorf("owner %s fences: hosted=%v research=%v, want both %v (calls %v)", id, hosted, research, want, jobs.log())
	}
}

func TestDeleteIdleWorktreeCompetingClose(t *testing.T) {
	h, c, deadline := newDeleteLead(t, nil)
	r := h.runner
	jobs := newFakeExecJobs()
	r.BindExecJobs(jobs)
	owner, err := r.ExecOwner(c.id)
	if err != nil {
		t.Fatal(err)
	}

	// Both launches have resolved an open owner but neither has entered
	// its admission lock. Keep research here until close has rolled back.
	research := newGate(t, func() {})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	delayed := deleteResearchContext{Context: ctx, afterOwner: sync.OnceFunc(research.wait)}
	var researchErr error
	joinResearch := startDeleteRaceCall(t, "delayed research returned", func() {
		_, researchErr = r.RunWebResearch(delayed, nil, WebResearchRequest{Owner: c.id, Prompt: "research"})
	}, research)
	research.awaitEntered(t)

	// The queued close holds wmu here, but has not marked the lead closed
	// or removed it from liveOwners. Explicit close can still pass open.
	write := newGate(t, func() {})
	if !c.do(func() {
		c.onPersistRecord = func(rec Record) error {
			if rec.DeadBindingClosure != nil {
				write.wait()
			}
			return nil
		}
	}) {
		t.Fatal("lead exited before installing the write barrier")
	}
	loop := queueLeadDeletion(t, h, c, deadline)
	loop.release()
	write.awaitEntered(t)
	checkDeleteFences(t, r, jobs, c.id, true)
	if calls := jobs.log(); slices.Contains(calls, "stop "+c.id) {
		t.Fatalf("unexpected stop before explicit close: %v", calls)
	}
	var closeErr error
	joinClose := startDeleteRaceCall(t, "competing close returned", func() {
		_, closeErr = r.CloseConversation(c.id)
	}, write)
	wstestutil.Wait(t, "explicit close reached stopExec", func() (bool, string) {
		calls := jobs.log()
		return slices.Contains(calls, "stop "+c.id), strings.Join(calls, ", ")
	})
	if live, _ := r.liveOwners.Load(c.id); live != c || c.closedMirror.Load() {
		t.Fatal("queued deletion retired the lead before stopExec")
	}
	write.release()
	wstestutil.WaitSignal(t, "queued deletion retired the lead", c.done)
	joinClose()
	if !errors.Is(closeErr, errClosed) {
		t.Fatalf("competing close error=%v, want %v", closeErr, errClosed)
	}
	if _, live := r.liveOwners.Load(c.id); live || h.record(c.id).DeadBindingClosure == nil {
		t.Fatal("queued deletion did not retire the live owner and persist its closure")
	}
	checkDeleteFences(t, r, jobs, c.id, true)
	if _, err := r.ExecOwner(c.id); !errors.Is(err, errClosed) {
		t.Errorf("retired owner lookup error=%v, want %v", err, errClosed)
	}
	if tryDeleteTestLaunch(jobs, owner.ID) {
		t.Error("hosted launch admitted the owner resolved before deletion")
	}
	research.release()
	joinResearch()
	if researchErr == nil || !strings.Contains(researchErr.Error(), "owner is closing") {
		t.Errorf("delayed web research error=%v, want closing fence refusal", researchErr)
	}
}

func TestDeleteIdleWorktreeFenceRollbackAndRevival(t *testing.T) {
	h, c, deadline := newDeleteLead(t, nil)
	r := h.runner
	jobs := newFakeExecJobs()
	stopErr := errors.New("injected stop failure")
	jobs.stopErr = map[string]error{c.id: stopErr}
	r.BindExecJobs(jobs)
	if _, err := r.CloseConversation(c.id); !errors.Is(err, stopErr) {
		t.Fatalf("ordinary close error=%v, want %v", err, stopErr)
	}
	checkDeleteFences(t, r, jobs, c.id, false)
	jobs.mu.Lock()
	delete(jobs.stopErr, c.id)
	jobs.mu.Unlock()

	// The fake removal leaves the checkout available for an explicit reopen.
	finish := startLeadDeletion(t, h)
	defer close(deadline)
	finish(nil)
	wstestutil.WaitSignal(t, "deleted incarnation exited", c.done)
	checkDeleteFences(t, r, jobs, c.id, true)
	if _, err := r.Reopen(c.id); err != nil {
		t.Fatal(err)
	}
	if next := r.resident(c.id); next == nil || next == c || !r.OwnsLive(c.id) {
		t.Fatal("reopen did not publish a new live incarnation")
	}
	checkDeleteFences(t, r, jobs, c.id, false)
}

// With no saved incarnation, rollback must rely on prior fence ownership.
func TestMoveRollbackAfterWorktreeDeleteRetiresSource(t *testing.T) {
	h, c, deadline := newDeleteLead(t, nil)
	defer close(deadline)
	r := h.runner
	stores := &fakeMigrationStores{}
	r.opts.SessionMigration = stores
	jobs := newFakeExecJobs()
	r.BindExecJobs(jobs)
	owner, err := r.ExecOwner(c.id)
	if err != nil {
		t.Fatal(err)
	}
	research := newGate(t, func() {})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	delayed := deleteResearchContext{Context: ctx, afterOwner: sync.OnceFunc(research.wait)}
	var researchErr error
	joinResearch := startDeleteRaceCall(t, "delayed research returned", func() {
		_, researchErr = r.RunWebResearch(delayed, nil, WebResearchRequest{Owner: c.id, Prompt: "research"})
	}, research)
	research.awaitEntered(t)
	var dstID string
	fencesAfterDelete := 0
	countFences := func() int {
		n := 0
		for _, call := range jobs.log() {
			if call == "fence "+c.id {
				n++
			}
		}
		return n
	}
	stores.onCopyAttachments = func(src, dst string) error {
		if src != c.id || dst == src {
			t.Fatal("expected separate migration destination")
		}
		dstID = dst
		finish := startLeadDeletion(t, h)
		finish(nil)
		wstestutil.WaitSignal(t, "source deletion loop exited before Move fences", c.done)
		if _, live := r.liveOwners.Load(c.id); live {
			t.Fatal("deleted source still owns live ID")
		}
		checkDeleteFences(t, r, jobs, c.id, true)
		fencesAfterDelete = countFences()
		return nil
	}
	_, err = r.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
		SourceReplyID: c.id, Mode: wsdashboard.MigrationMove, TargetRoot: t.TempDir(),
	})
	assertMigrationRefusal(t, "move after committed deletion", err)
	if dstID == "" || fencesAfterDelete == 0 || countFences() != fencesAfterDelete+1 {
		t.Fatalf("Move did not acquire its second fence: dst=%q calls=%v", dstID, jobs.log())
	}
	stores.mu.Lock()
	discards := slices.Clone(stores.discardCalls)
	stores.mu.Unlock()
	if len(discards) != 1 || discards[0].ReplyID != dstID {
		t.Fatalf("destination discards=%+v", discards)
	}
	if _, err := r.Get(dstID); !errors.Is(err, errUnknown) {
		t.Fatalf("destination survived rollback: %v", err)
	}
	// Forcing acquired=true would unfence here: liveOwners was empty, so
	// incarnation is nil and rollbackExec's deletionReleased check cannot help.
	checkDeleteFences(t, r, jobs, c.id, true)
	if tryDeleteTestLaunch(jobs, owner.ID) {
		t.Error("delayed hosted admission bypassed deletion fence")
	}
	research.release()
	joinResearch()
	if researchErr == nil || !strings.Contains(researchErr.Error(), "owner is closing") {
		t.Errorf("delayed research error=%v, want closing fence refusal", researchErr)
	}
	if _, err := r.ExecOwner(c.id); !errors.Is(err, errClosed) {
		t.Errorf("retired owner lookup=%v", err)
	}
	if _, live := r.liveOwners.Load(c.id); live {
		t.Error("delayed admission revived deleted owner")
	}
	checkDeleteFences(t, r, jobs, c.id, true)
}
