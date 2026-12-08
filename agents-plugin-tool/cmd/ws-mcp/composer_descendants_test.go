package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

type composerRunnerDescendantFake struct {
	composerRunnerFake
	ids         map[string][]string
	rev         uint64
	subtreeCall int
}

func (r *composerRunnerDescendantFake) ExecOwner(id string) (wsagent.ExecOwner, error) {
	return wsagent.ExecOwner{ID: id, Gen: 1, Lead: true}, nil
}

func (r *composerRunnerDescendantFake) Subtree(rootID string) []wsagent.SubtreeNode {
	r.subtreeCall++
	return []wsagent.SubtreeNode{{ID: rootID, Label: rootID, Depth: 0}}
}

func (r *composerRunnerDescendantFake) DescendantIDs(rootID string) []string {
	return slices.Clone(r.ids[rootID])
}

func (r *composerRunnerDescendantFake) DescendantRevision() uint64 {
	return r.rev
}

type composerRunnerPlainFake struct {
	composerRunnerFake
	subtreeCalls int
}

func (r *composerRunnerPlainFake) ExecOwner(id string) (wsagent.ExecOwner, error) {
	if id == "" {
		return wsagent.ExecOwner{}, errors.New("missing")
	}
	return wsagent.ExecOwner{ID: id, Gen: 1, Lead: true}, nil
}

func (r *composerRunnerPlainFake) Subtree(rootID string) []wsagent.SubtreeNode {
	r.subtreeCalls++
	return []wsagent.SubtreeNode{
		{ID: rootID, Label: rootID, Depth: 0},
		{ID: "child-via-subtree", Label: "child", Depth: 1},
	}
}

func TestComposerExecDescendantAdapterDelegatesWithoutSubtreeFallback(t *testing.T) {
	type descendantSvc interface {
		DescendantIDs(string) []string
		DescendantRevision() uint64
	}

	// Real *wsagent.Runner satisfies the dashboard's expected interface through composerExec.
	realRunner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir()})
	t.Cleanup(realRunner.Close)
	realRunner.Start(nil)

	var svc any = composerExec{runner: realRunner}
	ds, ok := svc.(descendantSvc)
	if !ok {
		t.Fatal("composerExec does not implement DescendantIDs/DescendantRevision")
	}
	if ids := ds.DescendantIDs("lead"); len(ids) != 0 {
		t.Fatalf("empty realRunner DescendantIDs = %v, want empty", ids)
	}
	if rev := ds.DescendantRevision(); rev != 0 {
		t.Fatalf("empty realRunner DescendantRevision = %d, want 0", rev)
	}

	// When runner implements execDescendantRunner, composerExec delegates directly without Subtree.
	withDesc := &composerRunnerDescendantFake{
		ids: map[string][]string{"lead": {"child-1", "grand-1"}},
		rev: 7,
	}
	cDesc := composerExec{runner: withDesc}
	if got := cDesc.DescendantIDs("lead"); !slices.Equal(got, []string{"child-1", "grand-1"}) {
		t.Fatalf("DescendantIDs = %v, want [child-1 grand-1]", got)
	}
	if rev := cDesc.DescendantRevision(); rev != 7 {
		t.Fatalf("DescendantRevision = %d, want 7", rev)
	}
	if withDesc.subtreeCall != 0 {
		t.Fatalf("DescendantIDs unexpectedly called Subtree %d times", withDesc.subtreeCall)
	}

	// Plain fake inheriting composerRunnerFake's no-work sibling stubs returns nil/0 without calling Subtree.
	plain := &composerRunnerPlainFake{}
	cPlain := composerExec{runner: plain}
	if got := cPlain.DescendantIDs("lead"); got != nil {
		t.Fatalf("plain fake DescendantIDs = %v, want nil", got)
	}
	if rev := cPlain.DescendantRevision(); rev != 0 {
		t.Fatalf("plain fake DescendantRevision = %d, want 0", rev)
	}
	if plain.subtreeCalls != 0 {
		t.Fatalf("plain fake fell back to Subtree %d times", plain.subtreeCalls)
	}
}
