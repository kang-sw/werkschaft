package wsagent

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// exploreRender is a fake playbook renderer: it resolves the spec's size
// (small when omitted) and returns a leaf body carrying the meta marker.
func exploreRender(_ AgentCaller, ref AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
	size := ref.Size
	if size == "" {
		size = "small"
	}
	if _, err := resolve(size); err != nil {
		return AgentPlaybook{}, err
	}
	body := PlaybookMetaMarker(ref.Stem, "") + "\n" + PlaybookNoDelegatesMarker + "\nWork."
	return AgentPlaybook{Role: ref.Stem, Bind: func(string) string { return body }}, nil
}

// spawnPlaybookRunning spawns spec from caller and waits for the child's
// first turn, returning its id.
func spawnPlaybookRunning(h *harness, caller AgentCaller, spec string) string {
	h.t.Helper()
	id, _ := spawnPlaybookProc(h, caller, spec)
	return id
}

func spawnPlaybookProc(h *harness, caller AgentCaller, spec string) (string, *fakeProc) {
	h.t.Helper()
	n := h.backend.startCount()
	res, err := h.runner.AgentSpawnPlaybook(caller, AgentPlaybookSpawnRequest{Playbook: spec, Prompt: "look", Authority: "read-only"}, exploreRender)
	if err != nil {
		h.t.Fatalf("spawn %s: %v", spec, err)
	}
	p := h.backend.waitProc(h.t, n)
	p.nextSent(h.t)
	return agentID(res.Address), p
}

// A delegating explorer's `waiting:` turn while its helpers are open is
// held: the parent gets no interim TurnDone mail, only the final report
// turn after the helper's report wakes it.
func TestExploreDelegationWaitingTurnHeld(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, nil)
	h.runner.opts.Keys = webResearchKeys{h.keys}
	e, ep := spawnPlaybookProc(h, h.leadCaller(), "explore:medium")
	helper, hp := spawnPlaybookProc(h, h.holderOf(e), ExploreDelegateTarget)

	ep.reply("waiting: helper " + helper)
	eventually(t, "the explorer idle and holding", func() bool {
		st := h.state(e)
		return st.Status == StatusIdle && st.Holding
	})
	requireNoLeadMail(t, h, got, e, "waiting turn while the helper is open")

	hp.reply("helper evidence")
	if next := ep.nextSent(t); !strings.Contains(next, "(child) helper evidence") {
		t.Fatalf("next explorer turn = %q, want the helper report", next)
	}
	eventually(t, "explorer holding cleared", func() bool { return !h.state(e).Holding })
	requireNoLeadMail(t, h, got, e, "waiting turn superseded by the report turn")

	ep.reply("done: report sent")
	eventually(t, "explorer final mail posted", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+e || rep.env.Content != "done: report sent" {
		t.Fatalf("lead mail = %+v, want only the final turn", rep)
	}
}

func TestExploreDelegationAdmission(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	h.runner.opts.Keys = webResearchKeys{h.keys}
	lead := h.leadCaller()
	medium := h.holderOf(spawnPlaybookRunning(h, lead, "explore:medium"))
	if medium.HolderPlaybook() != ExplorePlaybookStem || medium.holder.Tier != "medium" {
		t.Fatalf("explore:medium holder = %+v", medium.holder)
	}

	// The one admitted child: an explore:small helper, by spec or default size.
	small := h.holderOf(spawnPlaybookRunning(h, medium, ExploreDelegateTarget))
	spawnPlaybookRunning(h, medium, ExplorePlaybookStem)

	playbook := func(caller AgentCaller, spec string) error {
		_, err := h.runner.AgentSpawnPlaybook(caller, AgentPlaybookSpawnRequest{Playbook: spec, Prompt: "look", Authority: "read-only"}, exploreRender)
		return err
	}
	agentRefused(t, playbook(medium, "explore:medium"), http.StatusForbidden, AgentSpawnPlaybookTool, ExploreDelegateTarget, `resolves to size "medium"`)
	// Above the holder's own tier the existing cap refuses first.
	agentRefused(t, playbook(medium, "explore:large"), http.StatusForbidden)
	agentRefused(t, playbook(medium, "implement:small"), http.StatusForbidden, ExploreDelegateTarget, `playbook "implement"`)
	// Helpers stay read-only; the refusal names it before the ceiling check.
	_, err := h.runner.AgentSpawnPlaybook(medium, AgentPlaybookSpawnRequest{Playbook: ExploreDelegateTarget, Prompt: "look", Authority: "workdir-write"}, exploreRender)
	agentRefused(t, err, http.StatusForbidden, ExploreDelegateTarget, "authority must be read-only")
	_, err = h.runner.AgentSpawn(medium, AgentSpawnRequest{Prompt: "raw", Tier: "small", Authority: "read-only"})
	agentRefused(t, err, http.StatusForbidden, "agent.spawn", ExploreDelegateTarget, "raw agent.spawn")
	for _, collect := range []bool{false, true} {
		out, err := h.runner.AgentSpawnBatch(medium, AgentBatchRequest{Collect: collect, Agents: []AgentBatchItem{
			{Playbook: &AgentPlaybookSpawnRequest{Playbook: ExploreDelegateTarget, Prompt: "look", Authority: "read-only"}},
		}}, exploreRender)
		if len(out.Results) != 0 {
			t.Fatalf("collect=%v batch launched: %+v", collect, out)
		}
		agentRefused(t, err, http.StatusForbidden, AgentSpawnBatchTool, ExploreDelegateTarget)
	}
	// The per-item member check backs the batch refusal up.
	err = h.runner.checkExploreDelegation(medium, AgentSpawnPlaybookTool, PermissionReadOnly,
		&agentPlaybookLaunch{ref: AgentPlaybookRef{Stem: ExplorePlaybookStem, Size: ExploreDelegateSize}}, &collectionMember{})
	agentRefused(t, err, http.StatusForbidden, "members are not admitted")

	// An explore:small helper is a leaf.
	agentRefused(t, playbook(small, ExploreDelegateTarget), http.StatusForbidden, ExploreDelegateTarget, "below medium")

	// Depth is relative to explore holders: an explorer whose parent is an
	// explorer, or whose parent cannot be traced, is a leaf at any size.
	launch := &agentPlaybookLaunch{ref: AgentPlaybookRef{Stem: ExplorePlaybookStem, Size: ExploreDelegateSize}}
	for _, parent := range []string{medium.holder.ReplyID, "missing-parent"} {
		rec := *medium.holder
		rec.ReplyID, rec.Tier = "nested", "large"
		rec.Parent = &ParentRef{Kind: ParentConversation, ReplyID: parent}
		err := h.runner.checkExploreDelegation(AgentCaller{holder: &rec}, AgentSpawnPlaybookTool, PermissionReadOnly, launch, nil)
		agentRefused(t, err, http.StatusForbidden, ExploreDelegateTarget, "spawned by an explorer")
	}

	// Existing caps stay as they were for non-explore holders.
	worker := h.holderOf(spawnRunningID(h, lead, AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "read-only"}))
	if worker.HolderPlaybook() != "" {
		t.Fatalf("raw worker playbook = %q", worker.HolderPlaybook())
	}
	explorer := h.holderOf(spawnPlaybookRunning(h, worker, "explore:medium"))
	spawnPlaybookRunning(h, explorer, ExploreDelegateTarget)
	if _, err := h.runner.AgentSpawn(worker, AgentSpawnRequest{Prompt: "raw", Tier: "small", Authority: "read-only"}); err != nil {
		t.Fatalf("non-explore raw spawn: %v", err)
	}
	_, err = h.runner.AgentSpawn(worker, AgentSpawnRequest{Prompt: "raw", Tier: "large", Authority: "read-only"})
	agentRefused(t, err, http.StatusForbidden)
}

func spawnRunningID(h *harness, caller AgentCaller, req AgentSpawnRequest) string {
	h.t.Helper()
	id, _ := h.agentRunning(caller, req)
	return id
}

func TestExploreDelegateScopeProfile(t *testing.T) {
	t.Parallel()
	original := builtinProfile(t, AgentWorkerProfile(BackendClaude))
	for _, tool := range []string{"agent.spawn", AgentSpawnPlaybookTool, AgentSpawnBatchTool} {
		if !slices.Contains(original.WSTools, tool) {
			t.Fatalf("worker profile lacks %s", tool)
		}
	}
	meta := PlaybookMetaMarker(ExplorePlaybookStem, "") + "\n"
	for _, tc := range []struct {
		name, system string
		keep         bool
	}{
		// A runner that knows the scoped marker keeps only spawn_playbook.
		{"scoped", meta + PlaybookNoDelegatesMarker + "\n" + PlaybookExploreDelegateScopeMarker + "\nbody", true},
		// Without the scoped line the legacy line strips every spawn tool.
		// (An older runner applies exactly this predicate to a scoped render;
		// TestExploreDelegateScopeInlineRender pins that the delegating render
		// keeps the legacy line on its own line.)
		{"legacy-only", meta + PlaybookNoDelegatesMarker + "\nbody", false},
		{"non-explore-stem", PlaybookMetaMarker("implement", "") + "\n" + PlaybookNoDelegatesMarker + "\n" + PlaybookExploreDelegateScopeMarker, false},
		{"marker-not-own-line", meta + PlaybookNoDelegatesMarker + "\nsee " + PlaybookExploreDelegateScopeMarker, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := playbookProfile(original, tc.system)
			for _, tool := range []string{"agent.spawn", AgentSpawnBatchTool} {
				if slices.Contains(profile.WSTools, tool) {
					t.Errorf("%s kept", tool)
				}
			}
			if slices.Contains(profile.WSTools, AgentSpawnPlaybookTool) != tc.keep {
				t.Errorf("%s kept = %v, want %v", AgentSpawnPlaybookTool, !tc.keep, tc.keep)
			}
		})
	}
	// The scoped line alone never relaxes anything: without the legacy line
	// nothing is stripped, as before.
	profile := playbookProfile(original, meta+PlaybookExploreDelegateScopeMarker+"\nbody")
	if !slices.Equal(profile.WSTools, original.WSTools) {
		t.Fatal("scoped marker without the legacy line changed the profile")
	}
	if PlaybookDelegateScopeMarker(ExplorePlaybookStem, ExploreDelegateTarget) != PlaybookExploreDelegateScopeMarker ||
		PlaybookDelegateScopeMarker("implement", "implement:small") != "" ||
		PlaybookDelegateScopeMarker(ExplorePlaybookStem, "explore:medium") != "" {
		t.Fatal("PlaybookDelegateScopeMarker honored an unsupported scope")
	}
}
