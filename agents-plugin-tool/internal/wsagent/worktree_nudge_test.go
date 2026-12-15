package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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

func TestChildMailAppendsTheWorktreeNudge(t *testing.T) {
	t.Parallel()
	mail := &childMailRecorder{}
	calls := &nudgeCalls{want: map[string]bool{"childone": true}}
	r := &Runner{opts: Options{
		ChildMail:     mail.add,
		WorktreeNudge: calls.nudge,
	}}
	rec := Record{ReplyID: "childone", WSKey: "ws-childone"}
	plain := childMailBody(TurnResult{ID: "childone", Status: TurnDone, Message: "done"})
	if plain != "done" {
		t.Fatalf("childMailBody(done) = %q, want %q", plain, "done")
	}
	nudge := r.worktreeNudge(rec)
	if nudge != testNudge {
		t.Fatalf("worktreeNudge = %q, want %q", nudge, testNudge)
	}
	if err := r.postChildMail(rec, leadParent, plain+nudge); err != nil {
		t.Fatalf("postChildMail: %v", err)
	}
	emptyRes := TurnResult{ID: "childtwo", Status: TurnDone}
	if got := childMailBody(emptyRes) + r.worktreeNudge(Record{ReplyID: "childtwo"}); got != "(no final message)" {
		t.Fatalf("empty childMailBody + no nudge = %q", got)
	}
	failedRes := TurnResult{ID: "childone", Status: TurnFailed, Error: "boom", Message: "partial"}
	if got := childMailBody(failedRes) + r.worktreeNudge(rec); got != "turn failed: boom\n\npartial"+testNudge {
		t.Fatalf("failed childMailBody + nudge = %q", got)
	}
	got := mail.list()
	if len(got) != 1 || got[0].recipient != leadParent.ReplyID ||
		got[0].env.From != "" || got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+"childone" ||
		got[0].env.Label != "" || got[0].env.Content != plain+testNudge {
		t.Fatalf("posted child mail = %+v", got)
	}
}

// A lead-parented child's turn-done mail carries the block only when the
// child still holds a lease; nothing else about the mail changes.
func TestLeadChildMailCarriesTheWorktreeNudge(t *testing.T) {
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
	wstestutil.Wait(t, "the clean child mail", func() (bool, string) {
		n := len(got.lead())
		return n == 1, fmt.Sprintf("lead mail count=%d", n)
	})
	rep := got.lead()[0]
	if rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+clean.ID ||
		rep.env.Label != "" || rep.env.Content != "nothing held" || strings.Contains(rep.env.Content, "unreleased") {
		t.Fatalf("a child holding nothing is nudged: %+v", rep)
	}
	h.settledLoop(clean.ID)
	if rec := h.record(clean.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || h.state(clean.ID).Holding {
		t.Fatalf("clean child durable/holding state = %+v, holding=%v", rec.LastTurn, h.state(clean.ID).Holding)
	}
	calls.mu.Lock()
	cleanChecked := slices.Contains(calls.ids, clean.ID)
	calls.mu.Unlock()
	if !cleanChecked {
		t.Fatalf("WorktreeNudge was not consulted for %q", clean.ID)
	}

	holder := h.spawn("holder", leadParent)
	calls.mu.Lock()
	calls.want[h.record(holder.ID).ReplyID] = true
	calls.mu.Unlock()
	p = h.backend.waitProc(t, 1)
	p.nextSent(t)
	p.reply("still holding")
	wstestutil.Wait(t, "the holder's child mail", func() (bool, string) {
		n := len(got.lead())
		return n == 2, fmt.Sprintf("lead mail count=%d", n)
	})
	rep = got.lead()[1]
	if rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+holder.ID ||
		rep.env.Label != "" || rep.env.Content != "still holding"+testNudge {
		t.Fatalf("the holder's child mail lacks the block: %+v", rep)
	}
	h.settledLoop(holder.ID)
	if rec := h.record(holder.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || h.state(holder.ID).Holding {
		t.Fatalf("holder child durable/holding state = %+v, holding=%v", rec.LastTurn, h.state(holder.ID).Holding)
	}
}

// A conversation-parented child's mail delivered into its parent's turn
// ends with the block.
func TestDeliveredChildMailCarriesTheWorktreeNudge(t *testing.T) {
	h, got := childHarness(t)
	calls := &nudgeCalls{want: map[string]bool{}}
	h.config.WorktreeNudge = calls.nudge
	h.runner.Close()
	h.start()
	w, wp, _, gc, gp := workerWithChild(t, h)
	calls.mu.Lock()
	calls.want[h.record(gc.ID).ReplyID] = true
	calls.mu.Unlock()
	gp.reply("child result")
	var steered []string
	wstestutil.Wait(t, "the steered child mail", func() (bool, string) {
		steered, _ = wp.steered()
		return len(steered) == 1, fmt.Sprintf("steered count=%d", len(steered))
	})
	if s := steered[0]; s != "(child) child result"+testNudge {
		t.Fatalf("steered child mail = %q, want %q", s, "(child) child result"+testNudge)
	}
	if childMails := got.forRecipient(w.ID); len(childMails) != 1 || childMails[0].env.From != "" ||
		childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || childMails[0].env.Label != "" ||
		childMails[0].env.Content != "child result"+testNudge {
		t.Fatalf("child mail = %+v", childMails)
	}
	h.settledLoop(gc.ID)
	if rec := h.record(gc.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || h.state(gc.ID).Holding {
		t.Fatalf("grandchild durable/holding state = %+v, holding=%v", rec.LastTurn, h.state(gc.ID).Holding)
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
