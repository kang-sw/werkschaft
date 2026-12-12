package wsdashboard

import (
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
