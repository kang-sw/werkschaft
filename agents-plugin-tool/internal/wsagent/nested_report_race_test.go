package wsagent

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A nested child's mail is posted to its conversation parent while the
// child's own loop keeps handling events that copy its record (a harness
// command list, offered through the record's playbook commands): the
// settlement and child mail delivery must not race those copies
// (go test -race), and the mail still reaches the parent once.
func TestNestedReportDeliveryDoesNotRaceTheChildLoop(t *testing.T) {
	t.Parallel()
	h := agyRoutingHarness(t)
	got := &reports{h: h}
	h.config.ChildMail = got.add
	h.runner.Close()
	h.start()
	agyLead := verifiedLeadCaller(leadParent.ReplyID, h.root, BackendAgy, h.config.Config)
	parent, pp := h.agentRunning(agyLead, AgentSpawnRequest{Prompt: "work", Tier: "agy.small", Authority: "read-only"})
	child, cp := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "nested", Tier: "agy.small", Authority: "read-only"})
	convRecord := func(id string) (Record, bool) {
		c := h.runner.conv(id)
		if c == nil {
			return Record{}, false
		}
		return c.record(), true
	}
	pp.reply("parent done")
	wstestutil.Wait(t, "parent holding for child", func() (bool, string) {
		rec, ok := convRecord(parent)
		st := h.state(parent)
		return ok && !rec.TurnOpen && rec.LastTurn == nil && rec.Sends > 0 && rec.Voided == rec.Sends &&
				st.Status == StatusIdle && st.Holding && !st.HoldingShell,
			fmt.Sprintf("ok=%v turnOpen=%v lastTurn=%+v status=%s holding=%v shell=%v", ok, rec.TurnOpen, rec.LastTurn, st.Status, st.Holding, st.HoldingShell)
	})
	if leads := got.lead(); len(leads) != 0 {
		t.Fatalf("holding parent mailed lead early: %+v", leads)
	}
	commands := func(n int) {
		for range n {
			cp.events <- Event{Live: &wslive.Event{Kind: wslive.KindCommands, Commands: []wslive.SlashCommand{{Name: "compact"}}}}
		}
	}
	commands(20)
	cp.reply("child done")
	// The settle posts child mail off the child's loop; the loop keeps
	// copying its record for each command list meanwhile.
	commands(200)
	wstestutil.Wait(t, "the nested child mail delivered", func() (bool, string) {
		rec, ok := convRecord(child)
		mails := got.forRecipient(parent)
		return ok && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && len(mails) == 1,
			fmt.Sprintf("ok=%v turnOpen=%v lastTurn=%+v mails=%d", ok, rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.forRecipient(parent)[0]; rep.recipient != parent || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+child || rep.env.Content != "child done" {
		t.Fatalf("child mail = %+v", rep)
	}
	if sent := pp.nextSent(t); sent == "" {
		t.Fatal("the parent got an empty mail turn")
	}
	pp.reply("report read")
	wstestutil.Wait(t, "parent report turn settled", func() (bool, string) {
		rec, ok := convRecord(parent)
		st := h.state(parent)
		leads := got.lead()
		return ok && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone &&
				st.Status == StatusIdle && !st.Holding && len(leads) == 1,
			fmt.Sprintf("ok=%v turnOpen=%v holding=%v leads=%d", ok, rec.TurnOpen, st.Holding, len(leads))
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+parent || rep.env.Content != "report read" {
		t.Fatalf("parent lead mail = %+v", rep)
	}
	h.asleep(child)
	h.asleep(parent)
}
