package wsagent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// takeGrantSteer waits until a capability-grant notice is steered into p's
// running turn, then answers the steer and reports it taken, as a steering
// harness does, and waits until c has settled the acceptance. It returns
// the steered notice text.
func takeGrantSteer(t *testing.T, c *conv, p *fakeProc) string {
	t.Helper()
	var notice string
	wstestutil.Wait(t, "capability notice steered into the running turn", func() (bool, string) {
		steered, _ := p.steered()
		for _, s := range steered {
			if strings.Contains(s, "Capability grant") {
				notice = s
				return true, ""
			}
		}
		return false, fmt.Sprintf("steered=%q", steered)
	})
	p.events <- Event{SteerAnswer: &SteerAnswer{}}
	p.events <- Event{UserTaken: notice}
	wstestutil.Wait(t, "steered capability notice taken", func() (bool, string) {
		var n int
		c.do(func() { n = len(c.steered) })
		return n == 0, fmt.Sprintf("steered=%d", n)
	})
	return notice
}

// A grant notice to a running worker is a steered daemon system notice: it
// reaches the running turn instead of waiting for the turn end, and it never
// becomes the worker's recorded instruction.
func TestCapabilityGrantNoticeSteersRunningWorkerWithoutInstruction(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	c := h.runner.conv(id)
	before := c.record()
	if before.InitialPrompt == "" {
		t.Fatal("spawn recorded no initial prompt")
	}
	grant := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraCommands: []string{"make"}, Note: "build it"})
	notice := takeGrantSteer(t, c, p)
	if !strings.Contains(notice, grant.Grant.ID) || !strings.Contains(notice, "build it") {
		t.Fatalf("steered notice = %q", notice)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn {
			failf("the steered notice ended or replaced the running turn")
		}
		if rec := c.record(); rec.InitialPrompt != before.InitialPrompt || rec.LatestInstruction != before.LatestInstruction {
			failf("notice recorded as instruction: initial=%q latest=%q", rec.InitialPrompt, rec.LatestInstruction)
		}
	})
	p.reply("done")
	wstestutil.Wait(t, "worker turn settles", func() (bool, string) {
		var turn bool
		c.do(func() { turn = c.turn || c.holding })
		return !turn, "turn still running"
	})
	if rec := c.record(); rec.LatestInstruction != before.LatestInstruction || len(rec.Reports) != 0 || len(rec.Queued) != 0 {
		t.Fatalf("taken notice resurfaced: latest=%q reports=%q queued=%d", rec.LatestInstruction, rec.Reports, len(rec.Queued))
	}
}
