package mcp

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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

// TestRunnerChildMailAppendsTheWorktreeNudge: a child's turn-end mail carries
// ChildWorktreeNudge across empty and custom bodies while holding a lease, and
// omits it after worktree.release.
func TestRunnerChildMailAppendsTheWorktreeNudge(t *testing.T) {
	prevRegistry := childWorktreeLeases
	childWorktreeLeases = newWorktreeLeaseRegistry()
	t.Cleanup(func() { childWorktreeLeases = prevRegistry })

	setupMailboxTestEnv(t)
	t.Setenv(envConfigManifests, wsManifests())
	root, base := worktreeFixture(t)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Harness: "claude"})
	t.Cleanup(s.Close)
	leadKey := mailboxLogin(t, s, 1, root)
	parentID := wsmailbox.ReplyID(leadKey)
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })

	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	backend := &batchTestBackend{procs: make(chan batchTestProcess, 8)}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = backend
	posted := make(chan batchChildMailCall, 8)
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: dir, Keys: NewAgentKeyStore(), TierRoles: PackagedTierRoles,
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		WSMCP:    func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
		ChildMail: func(recipient string, env wsmailbox.Envelope, hold *wsagent.CollectionMailHold) error {
			if err := PostChildMail(recipient, env, hold); err != nil {
				return err
			}
			posted <- batchChildMailCall{recipient: recipient, env: env, hold: hold}
			return nil
		},
		WorktreeNudge: ChildWorktreeNudge,
		RenderAgentPlaybook: func(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: caller.Harness}, caller, ref, resolve)
		},
	})
	daemon := httptest.NewServer(runner.Handler())
	t.Cleanup(daemon.Close)
	runner.SetEndpoint(daemon.URL)
	runner.Start(nil)
	t.Cleanup(runner.Close)
	s.agents, s.callerBinding = runner, runner

	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	select {
	case <-sub.Hard():
	default:
	}

	spawnOut := callToolWithKey(t, s, 2, leadKey, "agent.spawn", map[string]any{
		"prompt":    "initial-work",
		"tier":      "small",
		"authority": "workdir-write",
		"label":     "worker",
	})
	if !strings.Contains(spawnOut, "spawned agent ") {
		t.Fatalf("agent.spawn = %q", spawnOut)
	}
	proc := backend.next(t)
	childID := wsmailbox.ReplyID(proc.key)
	acq := acquireForTest(t, s, 3, proc.key, base, "impl/test/mail-nudge")

	waitSend := func(want string) {
		t.Helper()
		wstestutil.Wait(t, "prompt sent to child", func() (bool, string) {
			_, sends := backend.counts()
			for _, text := range sends {
				if strings.Contains(text, want) {
					return true, ""
				}
			}
			return false, "waiting for " + want
		})
	}
	nextMail := func() batchChildMailCall {
		t.Helper()
		var got batchChildMailCall
		wstestutil.Wait(t, "child mail posted", func() (bool, string) {
			select {
			case got = <-posted:
				return true, ""
			default:
				return false, "no child mail posted yet"
			}
		})
		return got
	}

	for _, tc := range []struct {
		name       string
		sendInput  string
		waitPrompt string
		reply      string
		release    bool
		wantBody   string
		wantNudge  bool
	}{
		{name: "empty_reply_with_lease", waitPrompt: "initial-work", reply: "", wantBody: "(no final message)", wantNudge: true},
		{name: "custom_reply_with_lease", sendInput: "again", waitPrompt: "again", reply: "CUSTOM BODY", wantBody: "CUSTOM BODY", wantNudge: true},
		{name: "released_lease_clears_nudge", sendInput: "final", waitPrompt: "final", release: true, reply: "after release", wantBody: "after release", wantNudge: false},
	} {
		t.Logf("step: %s", tc.name)
		if tc.release {
			if rel := callToolOnce(t, s, 4, "worktree.release", map[string]any{"session_key": leadKey, "path": acq.Path}); toolIsError(t, rel) {
				t.Fatalf("worktree.release: %s", rel)
			}
		}
		if tc.sendInput != "" {
			if _, err := runner.Send(childID, tc.sendInput); err != nil {
				t.Fatalf("Send(%q): %v", tc.sendInput, err)
			}
		}
		waitSend(tc.waitPrompt)
		backend.finish(proc.proc, tc.reply)
		m := nextMail()
		if m.recipient != parentID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+childID || m.hold != nil {
			t.Fatalf("child mail = %+v", m)
		}
		if !strings.HasPrefix(m.env.Content, tc.wantBody) {
			t.Fatalf("mail content = %q, want prefix %q", m.env.Content, tc.wantBody)
		}
		if hasNudge := strings.Contains(m.env.Content, "[unreleased worktrees]"); hasNudge != tc.wantNudge {
			t.Fatalf("mail nudge present = %v, want %v: %q", hasNudge, tc.wantNudge, m.env.Content)
		}
		if tc.wantNudge {
			for _, want := range []string{"- path: " + acq.Path + "\n", "  branch: impl/test/mail-nudge\n", "  worker_key: " + acq.WorkerKey + "\n", "worktree.release"} {
				if !strings.Contains(m.env.Content, want) {
					t.Fatalf("mail content lacks %q: %q", want, m.env.Content)
				}
			}
		}
		wstestutil.WaitSignal(t, "child mail woke mailbox", sub.Hard())
		wstestutil.Wait(t, "child settled after turn", func() (bool, string) {
			st, err := runner.Get(childID)
			rec, ok := runner.RecordByReplyID(childID)
			return err == nil && st.Status == wsagent.StatusIdle && !st.Holding && ok && !rec.TurnOpen && rec.LastTurn != nil, fmt.Sprintf("status=%s holding=%v record_exists=%v turn_open=%v last_turn_present=%v", st.Status, st.Holding, ok, rec.TurnOpen, rec.LastTurn != nil)
		})
		if rec, ok := runner.RecordByReplyID(childID); !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != wsagent.TurnDone {
			t.Fatalf("child record: exists=%v turn_open=%v last_turn_present=%v", ok, rec.TurnOpen, rec.LastTurn != nil)
		}
		out := callToolWithKey(t, s, 5, leadKey, "mailbox.recv", nil)
		if !strings.Contains(out, wsmailbox.ReplyIDPrefix+childID+": "+tc.wantBody) || strings.Contains(out, "[subagent") || strings.Contains(out, "pi.send") {
			t.Fatalf("mailbox.recv = %q", out)
		}
		if hasNudge := strings.Contains(out, "[unreleased worktrees]"); hasNudge != tc.wantNudge {
			t.Fatalf("mailbox.recv nudge present = %v, want %v: %q", hasNudge, tc.wantNudge, out)
		}
	}
}
