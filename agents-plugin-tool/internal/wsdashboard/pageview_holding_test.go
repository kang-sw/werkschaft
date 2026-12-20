package wsdashboard

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
	"io"
	"path/filepath"
	"testing"
	"time"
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

func TestHoldingStampRefreshesCachedRailWithoutWake(t *testing.T) {
	now := testNow
	stats := &streamStats{}
	d := &Daemon{dir: t.TempDir(), log: io.Discard, stats: stats, broker: newBroker(stats), railMsgs: newRailMessages(), snapshots: &SnapshotCache{}, workspaces: openWorkspaceStore(filepath.Join(t.TempDir(), "workspaces.json"))}
	if _, err := d.workspaces.add("/rail-test", false); err != nil {
		t.Fatal(err)
	}
	d.broker.after = func(time.Duration, func()) {}
	d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
	reg := Registration{ReplyID: "lead0", Project: "/rail-test", Harness: "pi", Hosted: true, HeartbeatAt: stampFor(now)}
	session := Session{Registration: reg, Rev: 1, SnapshotUpdatedAt: now}
	d.index.sessions[reg.ReplyID] = &indexEntry{session: session}
	d.index.publishRowsForTest()
	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}
	src := d.railSource(pages, "en", "")
	cache := newPageCache(d.broker, stats)
	cache.now = func() time.Time { return now }
	cache.wait = func(delay time.Duration) { now = now.Add(delay) }
	page := cache.acquire(src.key)
	defer cache.release(src.key, page)
	var previousStamp string
	var previousHash string
	var initialStamp string
	for step, holding := range []bool{false, true, false} {
		// All snapshot fields except Holding stay fixed, including StatusDone and
		// UpdatedAt. A nested child keeps the level-one stamp component at zero,
		// isolating adapterStampOf's all-depth active count.
		snap := wslive.Snapshot{SchemaVersion: 1, ReplyID: reg.ReplyID, Adapter: "pi", HeartbeatMs: 30000, UpdatedAt: testNow.UnixMilli(), Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}, Agents: []wslive.Agent{
			{ID: "parent", Status: wslive.StatusDone},
			{ID: "child", ParentID: "parent", Status: wslive.StatusDone, Holding: holding},
		}}
		d.snapshots.SetLive(d.dir, reg.ReplyID, snap) // Deliberately no broker wake or index revision.
		present, stamp := pages.adapterStamp(reg.ReplyID, now)
		if !present {
			t.Fatal("resident adapter missing")
		}
		if step > 0 && stamp == previousStamp {
			t.Fatalf("step %d Holding=%v did not advance adapter stamp", step, holding)
		}
		if step == 0 {
			initialStamp = stamp
		} else if step == 2 && stamp != initialStamp {
			t.Fatal("settled stamp did not return to initial state")
		}
		previousStamp = stamp
		before := stats.RailRenders.Load()
		now = now.Add(pageStampInterval + time.Millisecond)
		rendered, _ := cache.get(page, src, step > 0)
		region := rendered.regions[regionRail]
		if len(region.HTML) == 0 || stats.RailRenders.Load() != before+1 {
			t.Fatalf("step %d did not render an updated nonempty rail", step)
		}
		if step > 0 && region.Hash == previousHash {
			t.Fatalf("step %d reused stale rail HTML", step)
		}
		previousHash = region.Hash
		view, ok := rendered.reads.(RailView)
		if !ok || len(view.Workspaces) != 1 {
			t.Fatalf("step %d missing rail observations: %+v", step, rendered.reads)
		}
		rows := view.Workspaces[0].AllSessions()
		want := 0
		if holding {
			want = 1
		}
		if len(rows) != 1 || rows[0].Subagents != 0 || rows[0].runningAgents != want || rows[0].Busy != holding || rows[0].Active != holding || view.CountSleep != 1-want {
			t.Fatalf("step %d rail=%+v rows=%+v", step, view, rows)
		}
		v := buildSessionView(pageInputs{Session: session, Snapshot: pages.snapshots.lastKnown(d.dir, reg.ReplyID), Now: now, Lookup: lookupOf(nil, nil)})
		if v.Tree.Running != want || v.Tree.Finished != 2-want {
			t.Fatalf("step %d running=%d finished=%d", step, v.Tree.Running, v.Tree.Finished)
		}
		if step == 0 {
			cache.get(page, src, true) // Establish the stamp, then prove unchanged refresh reuses it.
			now = now.Add(pageStampInterval + time.Millisecond)
			skips := stats.RefreshSkips.Load()
			cache.get(page, src, true)
			if stats.RefreshSkips.Load() != skips+1 {
				t.Fatal("unchanged resident snapshot did not reuse cached rail")
			}
		}
	}
}

// TestActiveSinceActivityUnionHeldDone pins the cumulative-clock split: an
// authoritative open union segment ticks a held-done row (turn metrics stay
// cleared), while grace/mail holding, terminal, retired and stale rows never
// tick from a projected start.
func TestActiveSinceActivityUnionHeldDone(t *testing.T) {
	start := testNow.UnixMilli()
	union := start - 60_000
	held := func(mut func(*wslive.Agent)) wslive.Agent {
		a := wslive.Agent{ID: "held", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, ActiveMs: 12_000, ActivityStartedAt: union, OutputTps: 9}
		mut(&a)
		return a
	}
	for _, tc := range []struct {
		name string
		a    wslive.Agent
		want int64
		tick bool
	}{
		{"processless held-done", held(func(a *wslive.Agent) { a.Holding = true }), union - 12_000, true},
		{"held-done alive", held(func(a *wslive.Agent) { a.Alive = true }), union - 12_000, true},
		{"held-done background", held(func(a *wslive.Agent) { a.BackgroundTasks = 2 }), union - 12_000, true},
		{"running union aligned to turn", held(func(a *wslive.Agent) { a.Status, a.TurnStartedAt = wslive.StatusRunning, union }), union - 12_000, true},
		{"running legacy turn fallback", held(func(a *wslive.Agent) {
			a.Status, a.ActivityStartedAt, a.TurnStartedAt = wslive.StatusRunning, 0, start-30_000
		}), start - 42_000, true},
		{"grace/mail holding has no segment", held(func(a *wslive.Agent) {
			a.Holding, a.Alive, a.ActivityStartedAt = true, true, 0
		}), 0, false},
		{"failed stale segment", held(func(a *wslive.Agent) {
			a.Status, a.Holding, a.Alive = wslive.StatusFailed, true, true
		}), 0, false},
		{"done without live evidence is stale", held(func(a *wslive.Agent) { a.EndedAt = start }), 0, false},
		{"retired pi stale segment", held(func(a *wslive.Agent) { a.Harness, a.Holding = "pi", true }), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := AgentNode{Agent: tc.a}
			if got := node.ActiveSince(); got != tc.want || node.TickerEligible() != tc.tick {
				t.Fatalf("ActiveSince=%d tick=%v, want %d/%v (%+v)", got, node.TickerEligible(), tc.want, tc.tick, tc.a)
			}
			if tc.a.Status == wslive.StatusDone && (node.IsRunning() || node.Rate() != 0) {
				t.Fatalf("held-done inherited turn metrics: running=%v rate=%d turn=%d", node.IsRunning(), node.Rate(), tc.a.TurnStartedAt)
			}
		})
	}
}

func TestHoldingActiveSinceHUDAndRenderedCard(t *testing.T) {
	start := testNow.UnixMilli()
	held := wslive.Agent{ID: "held", ReplyID: "held", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, Holding: true, ActivityStartedAt: start - 60_000, ActiveMs: 12_000}
	legacy := wslive.Agent{ID: "legacy", ReplyID: "legacy", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusRunning, TurnStartedAt: start - 30_000, ActiveMs: 12_000}
	snap := liveSnap(testNow, wslive.Lead{}, held, legacy)
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", testNow), Snapshot: snap, Now: testNow, Lookup: lookupOf(nil, nil)})
	byID := map[string]HUDNode{}
	var walk func(nodes []HUDNode)
	walk = func(nodes []HUDNode) {
		for _, n := range nodes {
			byID[n.ID] = n
			walk(n.Children)
		}
	}
	walk(v.Tree.HUD.Roots)
	heldNode, legacyNode := byID["held"], byID["legacy"]
	if heldNode.ActiveSince != start-72_000 || heldNode.TurnStartedAtMs != 0 || heldNode.ElapsedMs != 12_000 {
		t.Fatalf("held HUD node=%+v", heldNode)
	}
	if got := start - heldNode.ActiveSince; got != heldNode.ElapsedMs+(start-held.ActivityStartedAt) {
		t.Fatalf("HUD elapsed at now=%d, want settled+open=%d", got, heldNode.ElapsedMs+(start-held.ActivityStartedAt))
	}
	if raw, _ := json.Marshal(heldNode); strings.Contains(string(raw), "turnStartedAtMs") || !strings.Contains(string(raw), fmt.Sprintf(`"activeSince":%d`, start-72_000)) {
		t.Fatalf("held HUD JSON=%s", raw)
	}
	if legacyNode.ActiveSince != start-42_000 || legacyNode.TurnStartedAtMs != start-30_000 {
		t.Fatalf("legacy HUD node=%+v, want turnStartedAt-ActiveMs fallback", legacyNode)
	}

	elapsedCell := func(html string) string {
		el := html[strings.Index(html, `<span class="agp-el">`):]
		return el[:strings.Index(el, "</span>")]
	}
	d1 := AgentPanel{Depth: 1}
	html := renderNamed(t, "agent", AgentNode{Agent: held, Panel: d1})
	el := elapsedCell(html)
	if !strings.Contains(el, fmt.Sprintf(`data-ms="%d" data-f="since"`, start-72_000)) {
		t.Fatalf("held-done card elapsed=%s html=%s", el, html)
	}
	if strings.Count(el, "<time") != 1 || strings.Count(el, "data-f=") != 1 {
		t.Fatalf("held-done card elapsed has a second clock/indicator: %s", el)
	}
	for name, row := range map[string]wslive.Agent{
		"grace holding": {ID: "g", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, Holding: true, Alive: true, ActiveMs: 12_000, EndedAt: start},
		"stale done":    {ID: "s", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, ActivityStartedAt: start - 60_000, ActiveMs: 12_000, EndedAt: start},
		"failed stale":  {ID: "f", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusFailed, Holding: true, ActivityStartedAt: start - 60_000, ActiveMs: 12_000, EndedAt: start},
	} {
		el = elapsedCell(renderNamed(t, "agent", AgentNode{Agent: row, Panel: d1}))
		if !strings.Contains(el, `data-f="ago"`) || strings.Contains(el, `data-f="since"`) {
			t.Fatalf("%s card elapsed=%s, want frozen ago only", name, el)
		}
	}
}
