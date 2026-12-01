package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestDashboardAgentBadgeHistoryInvalidation(t *testing.T) {
	f := newWhiteboardFixture(t)
	host := newFakePiAgents()
	host.states["child"] = wsagent.State{ID: "child", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: f.replyID()}}
	f.s.agents = host
	f.update(t, `<wb:topic name="A"><wb:body>work</wb:body><wb:relate agent="id:child" role="review"/></wb:topic><wb:topic name="B"><wb:body>independent</wb:body></wb:topic>`)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	src.history.renders = map[string]int{}
	snap := &wslive.Snapshot{Agents: []wslive.Agent{{ID: "pi:child", Status: "running", Alive: true}, {ID: "pi:other", Status: "running"}}}
	src.SetBoardAgentSources(nil, func(string) *wslive.Snapshot { return snap })
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	first := historyHTML(t, src, reg, "A", "B")
	if !strings.Contains(first["A"], `href="/s/child"`) || !strings.Contains(first["A"], `data-agent-status="running"`) {
		t.Fatal("full history omitted the resolved badge")
	}
	builds, _, renders := historyProbe(src)
	snap.Agents[0].OutputTps++
	snap.Agents[1].Status = "failed"
	historyHTML(t, src, reg, "A", "B")
	if b, _, r := historyProbe(src); b != builds || r["A"] != renders["A"] || r["B"] != renders["B"] {
		t.Fatal("activity or unrelated status invalidated history")
	}
	// Refresh an unaffected topic first; the old A fragment must not become
	// valid under the new status generation without being revalidated.
	snap.Agents[0].Status, snap.Agents[0].Holding = "done", true
	if got := historyHTML(t, src, reg, "B"); got["B"] != first["B"] {
		t.Fatal("unaffected topic changed")
	}
	if _, _, r := historyProbe(src); r["A"] != renders["A"] || r["B"] != renders["B"] {
		t.Fatal("unrequested or unchanged topic rendered")
	}
	if got := historyHTML(t, src, reg, "A")["A"]; !strings.Contains(got, `data-agent-status="done"`) || !strings.Contains(got, "idle") {
		t.Fatal("history retained a stale running badge")
	}
	f.update(t, `<wb:topic name="A"><wb:relate agent="id:child" action="remove"/></wb:topic>`)
	if got := historyHTML(t, src, reg, "A")["A"]; strings.Contains(got, `href="/s/child"`) {
		t.Fatal("history retained an explicitly removed relation")
	}
}
