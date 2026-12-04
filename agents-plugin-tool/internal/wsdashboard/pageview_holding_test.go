package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wslive"
	"testing"
)

func TestHoldingActiveProjections(t *testing.T) {
	for _, tc := range []struct {
		name           string
		holding, shell bool
		want           int
	}{
		{"children", true, false, 1}, {"shell", true, true, 1}, {"idle", false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := wslive.Agent{ID: "child", Status: wslive.StatusDone, Holding: tc.holding, HoldingShell: tc.shell, Alive: true}
			lookup := lookupOf(nil, nil)
			c, rows := subagentProjection("self", []wslive.Agent{a}, lookup, testNow)
			if c.Direct != tc.want || c.Deep != 0 || len(rows) != tc.want || levelOneRunning([]wslive.Agent{a}) != tc.want {
				t.Fatalf("counts=%+v rows=%v", c, rows)
			}
			nested := a
			nested.ID = "grandchild"
			nested.ParentID = a.ID
			c, _ = subagentProjection("self", []wslive.Agent{a, nested}, lookup, testNow)
			if c.Direct != tc.want || c.Deep != tc.want {
				t.Fatalf("nested=%+v", c)
			}
			snap := liveSnap(testNow, wslive.Lead{}, a)
			session := liveSession("self", "/p", testNow)
			v := buildSessionView(pageInputs{Session: session, Snapshot: snap, Now: testNow, Lookup: lookup})
			if v.Tree.Running != tc.want || v.Tree.Finished != 1-tc.want || len(v.Tree.RunningAgents()) != tc.want || len(v.Tree.EndedAgents()) != 1-tc.want {
				t.Fatalf("tree=%+v", v.Tree)
			}
			if d, s := panelRunning(v.Tree.Agents); d != tc.want || s != 0 {
				t.Fatalf("panel=%d,%d", d, s)
			}
			r := railRow(railInput{Session: session, Snapshot: snap}, true, testNow)
			railSetBusy(&r)
			if v.Conversation.Subagents.Direct != tc.want {
				t.Fatal("composer count")
			}
			hosted := session
			hosted.Hosted = true
			rail := buildRailView([]railInput{{Session: hosted, Snapshot: snap}}, nil, nil, testNow)
			if rail.CountSleep != 1-tc.want {
				t.Fatalf("sleep count=%d", rail.CountSleep)
			}
			if r.Subagents != tc.want || r.runningAgents != tc.want || r.Active != tc.holding || r.Busy != tc.holding {
				t.Fatalf("rail=%+v", r)
			}
			if railKidBusy([]RailRow{r}) != tc.want {
				t.Fatal("kid busy")
			}
			if running, idle, subs := railKidTokens([]RailRow{r}); running != tc.want || idle != 1-tc.want || subs != 1+tc.want {
				t.Fatalf("kid tokens=%d,%d,%d", running, idle, subs)
			}
			act := hoverChild([]wslive.Agent{a})
			if tc.holding && (act == nil || act.Kind != ActChild) || !tc.holding && act != nil {
				t.Fatalf("activity=%+v", act)
			}
			if tc.holding && hudNodeState(a) != "holding" {
				t.Fatal("HUD state changed")
			}
			peer := buildSessionView(pageInputs{Session: session, Snapshot: liveSnap(testNow, wslive.Lead{}), Now: testNow, Page: PageContent{Contacts: []Contact{{Address: "id:peer", ReplyID: "peer", LastExchange: testNow}}}, Lookup: lookupOf(map[string]Session{"peer": liveSession("peer", "/p", testNow)}, map[string]*wslive.Snapshot{"peer": snap})})
			if got := peer.Tree.Peers.Live[0].RunningAgents; got != tc.want {
				t.Fatalf("peer count=%d", got)
			}
			node := AgentNode{Agent: a}
			if node.IsRunning() || node.Rate() != 0 || node.ActiveSince() != 0 {
				t.Fatal("holding must not inherit turn metrics")
			}
		})
	}
}
