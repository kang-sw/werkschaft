package wsagent

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// stampLeadModeForRouterTest stamps a resident lead's workflow mode with
// a binding that validates against its own launch identity, mirroring a
// successful fresh launch or rotation landing on the lead.
func stampLeadModeForRouterTest(t *testing.T, r *Runner, leadID string, mode wsflowmode.ModeID) {
	t.Helper()
	c := r.resident(leadID)
	if c == nil {
		t.Fatal("missing resident lead")
	}
	if !c.do(func() {
		if c.rec.HolderID == "" {
			c.rec.HolderID = "holder-router-test"
		}
		if c.rec.SessionID == "" {
			c.rec.SessionID = "sess-router-test"
		}
		stampWorkflowMode(&c.rec, mode, c.rec.HolderID, c.rec.SessionID, c.rec.SessionFile)
	}) {
		t.Fatal("lead loop refused the stamp")
	}
	if got := appliedWorkflowMode(c.record()); got != mode {
		t.Fatalf("appliedWorkflowMode after stamp = %q, want %q", got, mode)
	}
}

func stampedLeadCopy(rec Record, mode wsflowmode.ModeID) Record {
	rec.HolderID = "holder-router-test"
	rec.SessionID = "sess-router-test"
	rec.WorkflowModeBinding = nil
	stampWorkflowMode(&rec, mode, rec.HolderID, rec.SessionID, rec.SessionFile)
	return rec
}

// TestWorkflowModeRouterWorkerSpecPropagatesLeadMode pins the spec-level
// contract: a validated vanilla lead propagates its mode onto both the
// silent explorer and the board executor specs, filtering subtracts the
// software-workflow tools without mutating the shared lists, and an
// unpinned legacy lead reads the logical wsflow baseline (no restriction
// recorded, legacy tools verbatim).
func TestWorkflowModeRouterWorkerSpecPropagatesLeadMode(t *testing.T) {
	f := newSilentFixture(t)
	exploreBefore := slices.Clone(routerExploreTools)
	boardBefore := slices.Clone(boardSidecarPrivateWSTools)

	vanillaLead := stampedLeadCopy(f.lead, wsflowmode.ModeVanilla)
	spec, err := f.runner.routerExploreSpec(vanillaLead)
	if err != nil {
		t.Fatal(err)
	}
	if spec.parentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("explorer spec mode = %q, want vanilla", spec.parentWorkflowMode)
	}
	filtered := filterWSToolsForParentMode(routerExploreTools, spec.parentWorkflowMode)
	for _, hidden := range []string{"tickets.query", "git.status", "git.diff", "git.log"} {
		if slices.Contains(filtered, hidden) {
			t.Fatalf("vanilla explorer tools %v still contain %s", filtered, hidden)
		}
	}
	for _, kept := range []string{"fs.read", "fs.grep", "fs.list", "fs.glob", "transcript.read", "transcript.search"} {
		if !slices.Contains(filtered, kept) {
			t.Fatalf("vanilla explorer tools %v lost %s", filtered, kept)
		}
	}
	var applied Record
	spec.apply(&applied)
	if applied.ParentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("applied record mode = %q, want vanilla", applied.ParentWorkflowMode)
	}
	if !slices.Equal(routerExploreTools, exploreBefore) {
		t.Fatalf("shared routerExploreTools mutated: %v -> %v", exploreBefore, routerExploreTools)
	}

	// Legacy unstamped lead: logical wsflow baseline, nothing recorded,
	// tools byte-identical to the legacy list.
	legacyLead := f.lead
	legacyLead.WorkflowModeApplied = ""
	legacyLead.WorkflowModeBinding = nil
	legacySpec, err := f.runner.routerExploreSpec(legacyLead)
	if err != nil {
		t.Fatal(err)
	}
	if legacySpec.parentWorkflowMode != wsflowmode.ModeWSFlow {
		t.Fatalf("legacy explorer spec mode = %q, want wsflow baseline", legacySpec.parentWorkflowMode)
	}
	if got := filterWSToolsForParentMode(routerExploreTools, legacySpec.parentWorkflowMode); !slices.Equal(got, exploreBefore) {
		t.Fatalf("legacy filtered tools = %v, want %v", got, exploreBefore)
	}
	var legacyApplied Record
	legacySpec.apply(&legacyApplied)
	if legacyApplied.ParentWorkflowMode != "" {
		t.Fatalf("legacy record mode = %q, want unset", legacyApplied.ParentWorkflowMode)
	}

	// An untrusted vanilla stamp (contradictory session) never restricts:
	// it reads as the same logical wsflow baseline.
	untrustedLead := stampedLeadCopy(f.lead, wsflowmode.ModeVanilla)
	untrustedLead.SessionID = "sess-other"
	untrustedSpec, err := f.runner.routerExploreSpec(untrustedLead)
	if err != nil {
		t.Fatal(err)
	}
	if untrustedSpec.parentWorkflowMode != wsflowmode.ModeWSFlow {
		t.Fatalf("untrusted explorer spec mode = %q, want wsflow baseline", untrustedSpec.parentWorkflowMode)
	}

	// Board executor spec carries the same propagation.
	bf := newBoardRunner(t)
	boardSpec, err := bf.runner.boardWorkerSpec(stampedLeadCopy(bf.lead, wsflowmode.ModeVanilla))
	if err != nil {
		t.Fatal(err)
	}
	if boardSpec.parentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("board spec mode = %q, want vanilla", boardSpec.parentWorkflowMode)
	}
	if boardSpec.Playbook != "whiteboard-executor" || boardSpec.Role != "worker" {
		t.Fatalf("board spec identity = %q/%q", boardSpec.Playbook, boardSpec.Role)
	}
	if got := filterWSToolsForParentMode(boardSidecarPrivateWSTools, boardSpec.parentWorkflowMode); !slices.Equal(got, boardBefore) {
		t.Fatalf("vanilla board tools = %v, want unchanged %v (no board tool is software-workflow)", got, boardBefore)
	}
	if !slices.Equal(boardSidecarPrivateWSTools, boardBefore) {
		t.Fatalf("shared boardSidecarPrivateWSTools mutated: %v -> %v", boardBefore, boardSidecarPrivateWSTools)
	}
}

// TestWorkflowModeRouterExploreLaunchFiltersToolsAndEnv runs a real
// silent explorer launch under a vanilla lead and pins the whole launch
// surface: backend profile tools, direct tools, MCP env allowlist and
// workflow-mode stamp, hello env, and the persisted record restriction.
func TestWorkflowModeRouterExploreLaunchFiltersToolsAndEnv(t *testing.T) {
	f := newSilentFixture(t)
	stampLeadModeForRouterTest(t, f.runner, f.lead.ReplyID, wsflowmode.ModeVanilla)

	n := f.backend.startCount()
	id, ch, err := f.runner.runRouterExplore(f.lead.ReplyID, f.lead.OpenGen, "", "which file?")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var p *fakeProc
	wstestutil.Wait(t, "vanilla explorer launch", func() (bool, string) {
		if f.backend.startCount() > n {
			p = f.backend.proc(n)
			return true, ""
		}
		return len(ch) > 0, "waiting for backend or settlement"
	})
	if p == nil {
		t.Fatalf("launch failed: %+v", <-ch)
	}
	select {
	case prompt := <-p.sent:
		if !strings.Contains(prompt, "which file?") {
			t.Fatalf("wrong prompt %q", prompt)
		}
	case res := <-ch:
		t.Fatalf("settled before send: %+v", res)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	want := []string{"fs.read", "fs.grep", "fs.list", "fs.glob", "transcript.read", "transcript.search"}
	spec := f.backend.start(n)
	if spec.parentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("launch spec mode = %q, want vanilla", spec.parentWorkflowMode)
	}
	if !slices.Equal(spec.Profile.WSTools, want) {
		t.Fatalf("launch Profile.WSTools = %v, want filtered %v", spec.Profile.WSTools, want)
	}
	if !slices.Equal(spec.workerDirectTools, want) {
		t.Fatalf("launch direct tools = %v, want filtered %v", spec.workerDirectTools, want)
	}
	env := spec.WSMCP.Env
	if env[EnvWorkflowMode] != string(wsflowmode.ModeVanilla) {
		t.Fatalf("launch mode env = %q, want vanilla (%v)", env[EnvWorkflowMode], env)
	}
	if env[EnvAllowedTools] != strings.Join(want, ",") {
		t.Fatalf("launch allowlist env = %q, want %q", env[EnvAllowedTools], strings.Join(want, ","))
	}
	if env[EnvAgentSessionKey] != "" {
		t.Fatal("silent launch exposed its key in the backend descriptor env")
	}

	session := spec.MCPSession
	session.Started(nil, 123)
	hello, void, ok := f.runner.ResolveMCPToken(session.Token)
	key := hello.Env[EnvAgentSessionKey]
	if !ok || !hello.RouterExplore || hello.Env[EnvWorkflowMode] != string(wsflowmode.ModeVanilla) ||
		hello.Env[EnvAllowedTools] != strings.Join(want, ",") {
		t.Fatalf("hello env = %v, want vanilla filtered stamp", hello.Env)
	}
	if !f.runner.RouterExploreActive(id, key) {
		t.Fatal("vanilla explorer lost its live binding")
	}
	c := f.runner.resident(id)
	if c == nil || c.record().ParentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("child record mode = %q, want vanilla", c.record().ParentWorkflowMode)
	}

	p.reply("evidence.go:1")
	silentReceipt(t, ch, id, TurnDone, "evidence.go:1")
	f.runner.closeRouterExplore(id)
	f.gone(t, silentWorker{c: c, p: p, hello: hello, token: session.Token, void: void})
	if slices.Contains(routerExploreTools, "mutated.by.test") || !slices.Contains(routerExploreTools, "tickets.query") {
		t.Fatalf("shared routerExploreTools mutated by launch: %v", routerExploreTools)
	}
}

// TestWorkflowModeRouterExploreReuseRejectsRotatedLead launches the
// explorer under the legacy wsflow baseline, rotates the lead onto
// vanilla, and pins that the stale binding dies: the live MCP identity
// no longer resolves and reuse refuses instead of serving the new mode
// through the old launch surface.
func TestWorkflowModeRouterExploreReuseRejectsRotatedLead(t *testing.T) {
	f := newSilentFixture(t)
	w := f.explore(t)
	w.p.reply("one.go:42")
	silentReceipt(t, w.receipt, w.c.id, TurnDone, "one.go:42")

	key := w.hello.Env[EnvAgentSessionKey]
	if !f.runner.RouterExploreActive(w.c.id, key) {
		t.Fatal("legacy explorer binding should be live before rotation")
	}
	stampLeadModeForRouterTest(t, f.runner, f.lead.ReplyID, wsflowmode.ModeVanilla)
	if f.runner.RouterExploreActive(w.c.id, key) || f.runner.RouterTranscriptOwns(w.c.id, key, f.lead.ReplyID) {
		t.Fatal("stale wsflow explorer binding survived the lead's vanilla rotation")
	}
	if _, ch, err := f.runner.runRouterExplore(f.lead.ReplyID, f.lead.OpenGen, w.c.id, "follow-up"); err == nil || ch != nil {
		t.Fatalf("stale reuse accepted: ch=%v err=%v", ch, err)
	}
	if got := f.backend.startCount(); got != 1 {
		t.Fatalf("backend starts = %d, want the single legacy launch", got)
	}
	f.runner.closeRouterExplore(w.c.id)
	f.gone(t, w)
}

// TestWorkflowModeRouterBoardLaunchAndStaleSpec pins the board path: a
// vanilla lead's private executor launches with the workflow env stamp,
// and a spec captured at admission before the lead rotates onto vanilla
// is rebuilt at run time instead of launching under the stale mode.
func TestWorkflowModeRouterBoardLaunchAndStaleSpec(t *testing.T) {
	assertVanillaBoardLaunch := func(t *testing.T, f *boardRunnerFixture, b *boardRoute, route interface{ Start() }, w silentWorker) {
		t.Helper()
		spec := f.backend.start(0)
		if spec.parentWorkflowMode != wsflowmode.ModeVanilla {
			t.Fatalf("board launch spec mode = %q, want vanilla", spec.parentWorkflowMode)
		}
		if got := spec.WSMCP.Env[EnvWorkflowMode]; got != string(wsflowmode.ModeVanilla) {
			t.Fatalf("board launch mode env = %q, want vanilla", got)
		}
		if got := w.hello.Env[EnvWorkflowMode]; got != string(wsflowmode.ModeVanilla) {
			t.Fatalf("board hello mode env = %q, want vanilla", got)
		}
		if _, ok := f.runner.RouterBoardOwner(w.c.id, w.hello.Env[EnvAgentSessionKey]); !ok {
			t.Fatal("vanilla board executor lost its private ownership")
		}
		w.p.reply("board answer")
		f.settled(t, b, TurnDone)
		f.gone(t, w)
	}

	t.Run("vanilla lead", func(t *testing.T) {
		f := newBoardRunner(t)
		stampLeadModeForRouterTest(t, f.runner, f.c.id, wsflowmode.ModeVanilla)
		b, route := f.admit(t, boardDirect, routerQuestion(boardQuestion))
		w := f.launch(t, route)
		assertVanillaBoardLaunch(t, f, b, route, w)
	})

	t.Run("stale admission spec rebuilt after rotation", func(t *testing.T) {
		f := newBoardRunner(t)
		b, route := f.admit(t, boardDirect, routerQuestion(boardQuestion))
		stampLeadModeForRouterTest(t, f.runner, f.c.id, wsflowmode.ModeVanilla)
		w := f.launch(t, route)
		assertVanillaBoardLaunch(t, f, b, route, w)
	})
}
