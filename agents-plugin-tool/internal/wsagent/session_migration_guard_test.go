package wsagent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// assertMoveRolledBack checks that a refused Move discarded exactly its
// destination, left no redirect behind and kept the source open.
func assertMoveRolledBack(t *testing.T, h *leadHarness, stores *fakeMigrationStores, srcID, dstID string) {
	t.Helper()
	stores.mu.Lock()
	discards := slices.Clone(stores.discardCalls)
	stores.mu.Unlock()
	if len(discards) != 1 || discards[0].ReplyID != dstID {
		t.Fatalf("DiscardDestination calls = %+v, want [%s]", discards, dstID)
	}
	if _, err := h.runner.Get(dstID); !errors.Is(err, errUnknown) {
		t.Fatalf("Get(dst) after abort = %v, want errUnknown", err)
	}
	if _, ok := h.runner.MailRedirect(srcID); ok || h.runner.RetiredByMove(srcID) {
		t.Fatal("aborted move left a redirect behind")
	}
	if st := h.state(srcID); st.Status == StatusClosed {
		t.Fatalf("source state after aborted move = %+v, want open", st)
	}
}

// A turn that started and settled between the checkpoint and step 6 (seen as
// a turn-generation change on the source's actor) aborts the Move, because
// the destination's restore checkpoint would miss it.
func TestExecuteSessionMigrationMoveAbortsOnTurnGenerationChange(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	src := h.lead(BackendClaude, LeadOptions{Label: "Generation Source"})
	var dstID string
	stores.onCopyAttachments = func(_, dst string) error {
		dstID = dst
		c := h.runner.conv(src.ID)
		if c == nil {
			return errors.New("source conversation is not resident")
		}
		// A whole turn's start and end, as the source's actor records it.
		if !c.do(func() { c.turnGen.Add(1) }) {
			return errors.New("source actor is gone")
		}
		return nil
	}

	_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src.ID,
		Mode:          wsdashboard.MigrationMove,
		TargetRoot:    t.TempDir(),
	})
	refusal := assertMigrationRefusal(t, "move after a settled turn", err)
	if _, ok := findBlocker(refusal.Blockers, wsdashboard.BlockTurn); !ok {
		t.Fatalf("refusal blockers = %+v, want BlockTurn", refusal.Blockers)
	}
	assertMoveRolledBack(t, h, stores, src.ID, dstID)

	// The released hold leaves the source ready to Move again.
	rd, err := h.runner.SessionMigrationReadiness(context.Background(), src.ID)
	if err != nil || !rd.MoveReady {
		t.Fatalf("readiness after abort = (%+v, %v), want move-ready", rd, err)
	}
}

// A worktree lease taken after readiness and before step 6 aborts the Move
// with a worktree refusal.
func TestExecuteSessionMigrationMoveAbortsWhenLeaseAppearsBeforeRetirement(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := newLeadHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	src := h.lead(BackendClaude, LeadOptions{Label: "Late Lease Source"})
	var dstID string
	stores.onCopyAttachments = func(_, dst string) error {
		dstID = dst
		stores.mu.Lock()
		stores.leased = []string{"late-lease"}
		stores.mu.Unlock()
		return nil
	}

	_, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src.ID,
		Mode:          wsdashboard.MigrationMove,
		TargetRoot:    t.TempDir(),
	})
	refusal := assertMigrationRefusal(t, "move after a late lease", err)
	b, ok := findBlocker(refusal.Blockers, wsdashboard.BlockWorktree)
	if !ok {
		t.Fatalf("refusal blockers = %+v, want BlockWorktree", refusal.Blockers)
	}
	if !slices.Contains(b.Items, "late-lease") {
		t.Fatalf("worktree blocker = %+v, want item late-lease", b)
	}
	stores.mu.Lock()
	calls := stores.leasedCalls
	stores.mu.Unlock()
	if calls < 2 {
		t.Fatalf("LeasedWorktrees calls = %d, want the readiness check and the step-6 re-check", calls)
	}
	assertMoveRolledBack(t, h, stores, src.ID, dstID)
}
