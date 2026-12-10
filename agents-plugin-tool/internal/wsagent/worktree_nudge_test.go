package wsagent

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

const testNudge = "\n[unreleased worktrees] test block\n- path: /pool/wt\n"

// nudgeCalls records Options.WorktreeNudge's calls and answers testNudge
// for the reply ids in want, "" otherwise.
type nudgeCalls struct {
	mu   sync.Mutex
	ids  []string
	want map[string]bool
}

func (n *nudgeCalls) nudge(wsKey, replyID string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ids = append(n.ids, replyID)
	if n.want[replyID] {
		return testNudge
	}
	return ""
}

func TestReportTextAppendsTheWorktreeNudge(t *testing.T) {
	t.Parallel()
	rep := TurnReport{Result: TurnResult{ID: "childone", Status: TurnDone, Message: "done"}}
	plain := ReportText(rep)
	rep.WorktreeNudge = testNudge
	if got := ReportText(rep); got != plain+testNudge {
		t.Fatalf("ReportText = %q, want %q", got, plain+testNudge)
	}
	rep.Text = "CUSTOM\n"
	if got := ReportText(rep); got != "CUSTOM\n"+testNudge {
		t.Fatalf("custom ReportText = %q", got)
	}
}

// A lead-parented child's turn-done report carries the block only when the
// child still holds a lease; nothing else about the report changes.
func TestLeadReportCarriesTheWorktreeNudge(t *testing.T) {
	t.Parallel()
	h, got := spawnHarness(t)
	calls := &nudgeCalls{want: map[string]bool{}}
	h.config.WorktreeNudge = calls.nudge
	h.runner.Close()
	h.start()

	clean := h.spawn("clean", leadParent)
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("nothing held")
	eventually(t, "the clean report", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.Result.ID != clean.ID || rep.WorktreeNudge != "" || strings.Contains(ReportText(rep), "unreleased") {
		t.Fatalf("a child holding nothing is nudged: %+v", rep)
	}

	holder := h.spawn("holder", leadParent)
	calls.mu.Lock()
	calls.want[h.record(holder.ID).ReplyID] = true
	calls.mu.Unlock()
	p = h.backend.waitProc(t, 1)
	p.nextSent(t)
	p.reply("still holding")
	eventually(t, "the holder's report", func() bool { return len(got.lead()) == 2 })
	rep := got.lead()[1]
	if rep.Result.ID != holder.ID || rep.WorktreeNudge != testNudge || !strings.HasSuffix(ReportText(rep), testNudge) || !strings.Contains(ReportText(rep), "still holding") {
		t.Fatalf("the holder's report lacks the block: %+v", rep)
	}
}

// A conversation-parented child's report delivered into its parent's turn
// ends with the block.
func TestDeliveredChildReportCarriesTheWorktreeNudge(t *testing.T) {
	h, _ := childHarness(t)
	calls := &nudgeCalls{want: map[string]bool{}}
	h.config.WorktreeNudge = calls.nudge
	h.runner.Close()
	h.start()
	_, wp, _, gc, gp := workerWithChild(t, h)
	calls.mu.Lock()
	calls.want[h.record(gc.ID).ReplyID] = true
	calls.mu.Unlock()
	gp.reply("child result")
	var steered []string
	eventually(t, "the steered report", func() bool {
		steered, _ = wp.steered()
		return len(steered) == 1
	})
	if s := steered[0]; !strings.Contains(s, "child result") || !strings.Contains(s, "[unreleased worktrees] test block") {
		t.Fatalf("steered report lacks the block: %q", s)
	}
}

func TestAgentWSToolsCarryTheLeaseToolsChildSafeDoesNot(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"worktree.acquire", "worktree.release"} {
		if !slices.Contains(AgentWSTools, tool) || slices.Contains(ChildSafeWSTools, tool) {
			t.Errorf("%s: AgentWSTools %v ChildSafeWSTools %v, want true false", tool, slices.Contains(AgentWSTools, tool), slices.Contains(ChildSafeWSTools, tool))
		}
	}
	for _, tool := range []string{"worktree.remove", "worktree.list"} {
		if slices.Contains(AgentWSTools, tool) {
			t.Errorf("lead-only %s reached AgentWSTools", tool)
		}
	}
}
