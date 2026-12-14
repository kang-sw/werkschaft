package mcp

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

// TestWorktreeLeaseToolGates: acquire and release are open to delegate keys
// and closed to leaf keys and to unkeyed call discovery; remove and list stay
// lead-only.
func TestWorktreeLeaseToolGates(t *testing.T) {
	t.Parallel()

	for _, tool := range []string{"worktree.acquire", "worktree.release"} {
		if isLeadOnlyTool(tool) {
			t.Errorf("%s is still lead-only", tool)
		}
		if !roleAllowsTool(roleDelegate, tool) || roleAllowsTool(roleLeaf, tool) {
			t.Errorf("%s: delegate %v leaf %v, want true false", tool, roleAllowsTool(roleDelegate, tool), roleAllowsTool(roleLeaf, tool))
		}
		if !readOnlyRefusedTool(tool, nil) {
			t.Errorf("%s is not refused at read-only authority", tool)
		}
	}
	for _, tool := range []string{"worktree.remove", "worktree.list"} {
		if !isLeadOnlyTool(tool) {
			t.Errorf("%s is no longer lead-only", tool)
		}
	}

	s, root, _, lead := worktreeListServer(t)
	delegate, err := s.sessions.mint(canonicalRootForTest(t, root), roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := s.sessions.mint(canonicalRootForTest(t, root), roleLeaf, lead)
	if err != nil {
		t.Fatal(err)
	}
	discover := func(key string) map[string]bool {
		entry, found := s.lookupSession(key)
		return discoveryToolNames(s.callDiscoveryTools(key, entry, found))
	}
	unkeyed, delegateView, leafView := discover(""), discover(delegate), discover(leaf)
	for _, tool := range []string{"worktree.acquire", "worktree.release"} {
		if unkeyed[tool] || leafView[tool] {
			t.Errorf("%s disclosed to unkeyed %v / leaf %v discovery", tool, unkeyed[tool], leafView[tool])
		}
		if !delegateView[tool] {
			t.Errorf("%s hidden from delegate discovery", tool)
		}
	}
	for _, tool := range []string{"worktree.remove", "worktree.list"} {
		if delegateView[tool] {
			t.Errorf("lead-only %s disclosed to a delegate", tool)
		}
	}
}

// TestWorktreeAcquireMintsTheCallersScope: a delegate's acquire mints a
// delegate worktree key under it, a lead's a lead key ((1190)).
func TestWorktreeAcquireMintsTheCallersScope(t *testing.T) {
	t.Parallel()

	s, root, base, lead := worktreeListServer(t)
	delegate, err := s.sessions.mint(canonicalRootForTest(t, root), roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		key   string
		scope toolRole
	}{{delegate, roleDelegate}, {lead, roleLead}} {
		acq := acquireForTest(t, s, 1+i, tc.key, base, "impl/test/scope"+string(rune('a'+i)))
		entry, ok := s.lookupSession(acq.WorkerKey)
		if !ok || entry.scope != tc.scope || entry.parent != tc.key {
			t.Fatalf("worker key of a %s acquire = %+v (found %v), want scope %s parent %s", tc.scope, entry, ok, tc.scope, tc.key)
		}
		if lease, err := readWorktreeLease(context.Background(), wsgit.ExecRunner{}, acq.Path); err != nil || lease == nil || lease.ParentKey != tc.key || lease.WorkerKey != acq.WorkerKey {
			t.Fatalf("lease = %+v err=%v", lease, err)
		}
	}
}

// TestWorktreeReleaseByIdentityForNonRootCallers ((1191), (1188)=b): a
// delegate releases its own lease by path and its worker key's lease; a
// sibling delegate or a parented lead-scoped worker cannot release it by
// naming its worker key or path, nor force it; the root lead still can.
func TestWorktreeReleaseByIdentityForNonRootCallers(t *testing.T) {
	t.Parallel()

	s, root, base, lead := worktreeListServer(t)
	croot := canonicalRootForTest(t, root)
	delegate, err := s.sessions.mint(croot, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := s.sessions.mint(croot, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.sessions.mint(croot, roleLead, lead)
	if err != nil {
		t.Fatal(err)
	}

	own := acquireForTest(t, s, 1, delegate, base, "impl/test/own")
	if rel := callToolOnce(t, s, 2, "worktree.release", map[string]any{"session_key": delegate, "path": own.Path}); toolIsError(t, rel) {
		t.Fatalf("the acquirer's own release failed: %s", rel)
	}
	byWorker := acquireForTest(t, s, 3, delegate, base, "impl/test/byworker")
	if rel := callToolOnce(t, s, 4, "worktree.release", map[string]any{"session_key": byWorker.WorkerKey, "path": byWorker.Path}); toolIsError(t, rel) {
		t.Fatalf("the worker key's own release failed: %s", rel)
	}

	held := acquireForTest(t, s, 5, delegate, base, "impl/test/held")
	draft := writeDraft(t, held.Path)
	for i, args := range []map[string]any{
		{"session_key": sibling, "key": held.WorkerKey},
		{"session_key": sibling, "path": held.Path},
		{"session_key": worker, "key": held.WorkerKey},
		{"session_key": worker, "path": held.Path},
	} {
		rel := callToolOnce(t, s, 10+i, "worktree.release", args)
		if !toolIsError(t, rel) || !strings.Contains(toolText(t, rel), "not to this caller") {
			t.Fatalf("non-root release %v was not refused as another holder's: %s", args, rel)
		}
	}
	for i, key := range []string{sibling, worker, delegate} {
		rel := callToolOnce(t, s, 20+i, "worktree.release", map[string]any{"session_key": key, "path": held.Path, "force": true})
		if !toolIsError(t, rel) || !strings.Contains(toolText(t, rel), "only a root lead session") {
			t.Fatalf("non-root force by %s was not refused: %s", key, rel)
		}
	}
	if _, err := os.Stat(draft); err != nil {
		t.Fatalf("a refused release must keep the uncommitted file: %v", err)
	}
	// The root lead keeps its key-argument release.
	if rel := callToolOnce(t, s, 30, "worktree.release", map[string]any{"session_key": lead, "key": held.WorkerKey, "force": true}); toolIsError(t, rel) {
		t.Fatalf("the root lead's forced key release failed: %s", rel)
	}
}

// TestWorktreeReleaseByAnAncestorLead: a lead releases by path alone what an
// agent it spawned (a parentless delegate key naming it as policy parent)
// acquired, and so does that lead's own ancestor; a sibling agent and an
// unrelated root lead are still refused, and force stays root-only.
func TestWorktreeReleaseByAnAncestorLead(t *testing.T) {
	t.Parallel()

	s, base, root, other := releaseGuardServer(t)
	rootDir, ok := s.sessions.lookup(root)
	if !ok {
		t.Fatal("root lead missing")
	}
	sublead, merr := s.sessions.mint(rootDir.root, roleLead, root)
	if merr != nil {
		t.Fatal(merr)
	}
	child, merr := s.sessions.mintWithPolicyParent(rootDir.root, roleDelegate, "", sublead)
	if merr != nil {
		t.Fatal(merr)
	}
	sibling, merr := s.sessions.mintWithPolicyParent(rootDir.root, roleDelegate, "", sublead)
	if merr != nil {
		t.Fatal(merr)
	}
	if !s.sessions.isAncestor(sublead, child) || !s.sessions.isAncestor(root, child) || s.sessions.isAncestor(child, sublead) || s.sessions.isAncestor(sibling, child) || s.sessions.isAncestor(other, child) || s.sessions.isAncestor(child, child) {
		t.Fatal("isAncestor disagrees with the lineage")
	}

	for i, releaser := range []string{sublead, root} {
		acq := acquireForTest(t, s, 1+10*i, child, base, "impl/test/anc"+string(rune('a'+i)))
		for j, refused := range []string{sibling, other} {
			rel := callToolOnce(t, s, 2+10*i+j, "worktree.release", map[string]any{"session_key": refused, "path": acq.Path})
			if !toolIsError(t, rel) || !strings.Contains(toolText(t, rel), "not to this caller") {
				t.Fatalf("release by non-ancestor %s was not refused: %s", refused, rel)
			}
		}
		if i == 0 {
			rel := callToolOnce(t, s, 5, "worktree.release", map[string]any{"session_key": sublead, "path": acq.Path, "force": true})
			if !toolIsError(t, rel) || !strings.Contains(toolText(t, rel), "only a root lead session") {
				t.Fatalf("a parented ancestor's force was not refused: %s", rel)
			}
		}
		if rel := callToolOnce(t, s, 6+10*i, "worktree.release", map[string]any{"session_key": releaser, "path": acq.Path}); toolIsError(t, rel) {
			t.Fatalf("ancestor %s release by path failed: %s", releaser, rel)
		}
		if lease, err := readWorktreeLease(context.Background(), wsgit.ExecRunner{}, acq.Path); err != nil || lease != nil {
			t.Fatalf("the ancestor release kept the lease: %+v err=%v", lease, err)
		}
	}
}

// countTrackedReads counts readTrackedWorktreeFile calls for the test.
func countTrackedReads(t *testing.T) *int {
	t.Helper()
	n := 0
	prev := readTrackedWorktreeFile
	readTrackedWorktreeFile = func(name string) ([]byte, error) {
		n++
		return prev(name)
	}
	t.Cleanup(func() { readTrackedWorktreeFile = prev })
	return &n
}

// TestChildWorktreeNudge: a child that acquired nothing gets no block and
// costs no file read; one holding a lease (tracked by its key and by its
// conversation) gets a block naming path, branch and worker key, which a
// release (through the tool or out of band) clears; nothing is released.
func TestChildWorktreeNudge(t *testing.T) {
	prevRegistry := childWorktreeLeases
	childWorktreeLeases = newWorktreeLeaseRegistry()
	t.Cleanup(func() { childWorktreeLeases = prevRegistry })
	reads := countTrackedReads(t)
	if got := ChildWorktreeNudge("no-such-key", "nosuchreply"); got != "" || *reads != 0 {
		t.Fatalf("an empty registry: nudge %q after %d reads", got, *reads)
	}
	empty := newWorktreeLeaseRegistry()
	if got := empty.unreleased("a", "b"); got != nil || *reads != 0 {
		t.Fatalf("a fresh registry: %v after %d reads", got, *reads)
	}

	s, root, base, lead := worktreeListServer(t)
	child, err := s.sessions.mintWithPolicyParent(canonicalRootForTest(t, root), roleDelegate, "", lead)
	if err != nil {
		t.Fatal(err)
	}
	s.conversation = "childconvreply"
	acq := acquireForTest(t, s, 1, child, base, "impl/test/nudge")
	s.conversation = ""
	if got := ChildWorktreeNudge("unrelated-key", "unrelatedreply"); got != "" || *reads != 0 {
		t.Fatalf("another child's turn: nudge %q after %d reads", got, *reads)
	}
	for _, ids := range [][2]string{{child, ""}, {"", "childconvreply"}, {child, "childconvreply"}} {
		got := ChildWorktreeNudge(ids[0], ids[1])
		for _, want := range []string{"[unreleased worktrees]", "- path: " + acq.Path + "\n", "  branch: impl/test/nudge\n", "  worker_key: " + acq.WorkerKey + "\n", "worktree.release"} {
			if !strings.Contains(got, want) {
				t.Fatalf("nudge for %v lacks %q: %q", ids, want, got)
			}
		}
		if strings.Count(got, "- path:") != 1 {
			t.Fatalf("one worktree, one line: %q", got)
		}
	}
	if lease, err := readWorktreeLease(context.Background(), wsgit.ExecRunner{}, acq.Path); err != nil || lease == nil {
		t.Fatalf("the nudge released the worktree: %+v err=%v", lease, err)
	}
	if rel := callToolOnce(t, s, 2, "worktree.release", map[string]any{"session_key": lead, "path": acq.Path}); toolIsError(t, rel) {
		t.Fatalf("release: %s", rel)
	}
	before := *reads
	if got := ChildWorktreeNudge(child, "childconvreply"); got != "" || *reads != before {
		t.Fatalf("after release: nudge %q after %d more reads", got, *reads-before)
	}

	// An out-of-band release leaves the entry until the next check, which
	// confirms on disk and evicts it without nudging.
	again := acquireForTest(t, s, 3, child, base, "impl/test/nudge2")
	if err := removeWorktreeLease(context.Background(), wsgit.ExecRunner{}, again.Path); err != nil {
		t.Fatal(err)
	}
	if got := ChildWorktreeNudge(child, ""); got != "" {
		t.Fatalf("a lease released out of band still nudges: %q", got)
	}
	if got := childWorktreeLeases.owned(child); len(got) != 0 {
		t.Fatalf("the stale entry was not evicted: %+v", got)
	}
	// A lease re-acquired by another holder is not this child's.
	third := acquireForTest(t, s, 4, child, base, "impl/test/nudge3")
	if err := writeWorktreeLease(context.Background(), wsgit.ExecRunner{}, third.Path, worktreeLease{WorkerKey: "someone-else", ParentKey: lead}); err != nil {
		t.Fatal(err)
	}
	if got := ChildWorktreeNudge(child, ""); got != "" {
		t.Fatalf("a lease now held by another still nudges: %q", got)
	}
}

// TestAgentTurnReporterAppendsTheWorktreeNudge: a lead's report mail ends
// with the child's unreleased-worktree block, generic or custom body alike.
func TestAgentTurnReporterAppendsTheWorktreeNudge(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	key := mailboxLogin(t, s, 1, root)
	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()
	nudge := worktreeNudgeText([]unreleasedWorktree{{Path: "/pool/wt", Branch: "impl/x/y", WorkerKey: "wk"}})
	report := AgentTurnReporter(io.Discard)
	for i, text := range []string{"", "CUSTOM BODY\n"} {
		report(wsagent.TurnReport{
			Parent:        wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(key)},
			Child:         wsagent.State{ID: "childone"},
			Result:        wsagent.TurnResult{ID: "childone", Status: wsagent.TurnDone, Message: "done"},
			Text:          text,
			WorktreeNudge: nudge,
		})
		select {
		case <-sub.Hard():
		case <-time.After(time.Second):
			t.Fatalf("report %d did not wake the mailbox", i)
		}
	}
	out := callToolWithKey(t, s, 2, key, "mailbox.recv", nil)
	if strings.Count(out, "[unreleased worktrees]") != 2 || !strings.Contains(out, "- path: /pool/wt") || !strings.Contains(out, "worker_key: wk") || !strings.Contains(out, "CUSTOM BODY") {
		t.Fatalf("mail lacks the nudge: %q", out)
	}
}
