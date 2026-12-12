package wsdashboard

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestRailBurstReadsOnlyNamedSessionAndKeepsTrailingPass(t *testing.T) {
	now := time.Now()
	stats := &streamStats{}
	d := &Daemon{dir: t.TempDir(), log: io.Discard, stats: stats, broker: newBroker(stats), railMsgs: newRailMessages(), snapshots: &SnapshotCache{}, workspaces: openWorkspaceStore(filepath.Join(t.TempDir(), "workspaces.json"))}
	if _, err := d.workspaces.add("/rail-test", false); err != nil {
		t.Fatal(err)
	}
	// No background timers or daemon: the page cache's wait advances time.
	d.broker.after = func(time.Duration, func()) {}
	d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
	reads := map[string]int{}
	d.railInputs.onRead = func(id string) { reads[id]++ }
	for i := range 60 {
		id := fmt.Sprintf("session%d", i)
		reg := Registration{ReplyID: id, Project: "/rail-test", Harness: "pi", HeartbeatAt: stampFor(now)}
		d.index.sessions[id] = &indexEntry{session: Session{Registration: reg, Rev: 1, SnapshotUpdatedAt: now}}
		d.index.publishRowsForTest()
		d.snapshots.SetLive(d.dir, id, wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}}})
	}
	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}
	src := d.railSource(pages, "en", "")
	cache := newPageCache(d.broker, stats)
	cache.now = func() time.Time { return now }
	var waits []time.Duration
	cache.wait = func(delay time.Duration) { waits = append(waits, delay); now = now.Add(delay) }
	page := cache.acquire(src.key)
	defer cache.release(src.key, page)
	cache.get(page, src, false)
	if len(reads) != 60 {
		t.Fatalf("initial input reads = %d, want 60", len(reads))
	}

	// A hundred wakes naming one session: 99 before a pass and the last
	// while it renders. The latter must remain stale and get a trailing pass.
	d.index.sessions["session0"].session.Label = "burst"
	d.index.publishRowsForTest()
	for range 99 {
		d.broker.wake("session0")
	}
	render := src.render
	passes := 0
	src.render = func(prev *liveRender) pageRender {
		passes++
		r := render(prev)
		if passes == 1 {
			d.index.sessions["session0"].session.Label = "trailing-final"
			d.index.publishRowsForTest()
			d.broker.wake("session0")
		}
		return r
	}
	_, at := cache.get(page, src, false)
	if d.broker.unchangedSince(nil, at) {
		t.Fatal("a change during the render lost its trailing pass")
	}
	last, at := cache.get(page, src, false)
	cache.get(page, src, false)
	if passes != 2 || stats.RailRenders.Load() != 3 || len(waits) != 2 || waits[0] != time.Second || waits[1] != time.Second {
		t.Fatalf("burst passes=%d renders=%d waits=%v; want two passes one second apart after the initial render", passes, stats.RailRenders.Load(), waits)
	}
	if !d.broker.unchangedSince(nil, at) || !strings.Contains(string(last.regions[regionRail].HTML), "trailing-final") {
		t.Fatal("the last change was not rendered")
	}
	for id, n := range reads {
		want := 1
		if id == "session0" {
			want = 3
		}
		if n != want {
			t.Errorf("%s input reads = %d, want %d", id, n, want)
		}
	}
	t.Log("60 sessions / 100 wakes: 60 inputs per pass -> 1; two burst passes spaced 1 s, including trailing final state")

	// Unrelated/global wakes re-evaluate layout and clock but no session
	// stores. A refresh without wakes ages stale badges from memory too.
	d.broker.wake("")
	cache.get(page, src, false)
	now = now.Add(91 * time.Second)
	stale, _ := cache.get(page, src, true)
	if stale.regions[regionRail].Hash == last.regions[regionRail].Hash {
		t.Fatal("a clock-only refresh failed to age the live badges")
	}
	for id, n := range reads {
		if id != "session0" && n != 1 || id == "session0" && n != 3 {
			t.Fatalf("clock/global wake reread %s (%d reads)", id, n)
		}
	}

	// A heartbeat handed to the index without a revision restores a fresh
	// cached snapshot in memory; it must not leave the badge falsely stale.
	d.index.SetSnapshotUpdatedAt("session0", now, now.Add(90*time.Second))
	view := d.railBaseView(pages)
	if view.Live != 60 {
		t.Fatalf("registration liveness changed unexpectedly: %d", view.Live)
	}
	working := 0
	for _, ws := range view.Workspaces {
		for _, row := range ws.Sessions {
			if row.Working {
				working++
				if row.ReplyID != "session0" {
					t.Fatalf("stale session %s still working", row.ReplyID)
				}
			}
		}
	}
	if working != 1 {
		t.Fatalf("heartbeat handoff restored %d working rows, want only session0", working)
	}
	if reads["session0"] != 3 {
		t.Fatal("heartbeat-only handoff reread inputs")
	}
}

func TestAdapterStampLeadPhaseAndApprovalTransitions(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Millisecond)
	opens := 0
	cache := &SnapshotCache{load: func(path string) (parsedSnapshot, error) { opens++; return loadSnapshot(path) }}
	index := NewIndex(IndexOptions{})
	reg := Registration{ReplyID: "alpha", Project: dir, Harness: "pi", Hosted: true, HeartbeatAt: stampFor(now)}
	index.sessions["alpha"] = &indexEntry{session: Session{Registration: reg, Rev: 1, SnapshotUpdatedAt: now}}
	index.publishRowsForTest()
	r := pageReader{dir: dir, index: index, snapshots: cache, now: func() time.Time { return now }}
	in := refreshInputs{ids: []string{"alpha"}}

	setSnap := func(snap wslive.Snapshot) (string, string, string) {
		t.Helper()
		snap.SchemaVersion = 1
		snap.ReplyID = "alpha"
		snap.Adapter = "pi"
		snap.HeartbeatMs = 30000
		cache.SetLive(dir, "alpha", snap)
		present, evidence := r.adapterStamp("alpha", now)
		if !present {
			t.Fatalf("adapterStamp reported present=false for %+v", snap)
		}
		idxStamp, ok := r.indexStamp()
		if !ok {
			t.Fatal("indexStamp returned ok=false")
		}
		sessStamp, ok := r.sessionStamp("alpha", in)
		if !ok {
			t.Fatal("sessionStamp returned ok=false")
		}
		return evidence, idxStamp, sessStamp
	}

	evThink, idxThink, sessThink := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
	})
	evIdle, idxIdle, sessIdle := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})
	if evThink == evIdle || idxThink == idxIdle || sessThink == sessIdle {
		t.Fatalf("thinking->idle did not advance stamps: ev=(%q,%q) idx=(%q,%q) sess=(%q,%q)", evThink, evIdle, idxThink, idxIdle, sessThink, sessIdle)
	}

	// Healthy heartbeat on unchanged idle state must keep the exact same stamp.
	now = now.Add(5 * time.Second)
	index.sessions["alpha"].session.Registration.HeartbeatAt = stampFor(now)
	index.publishRowsForTest()
	evIdleBeat, idxIdleBeat, sessIdleBeat := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})
	if evIdleBeat != evIdle || idxIdleBeat != idxIdle || sessIdleBeat != sessIdle {
		t.Fatalf("idle heartbeat churned stamps: ev=(%q,%q) idx=(%q,%q) sess=(%q,%q)", evIdle, evIdleBeat, idxIdle, idxIdleBeat, sessIdle, sessIdleBeat)
	}

	// Permission / approval transition advances the stamp, and changing tool/args advances it again.
	evPerm1, idxPerm1, sessPerm1 := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead: wslive.Lead{Activity: wslive.Activity{
			Phase:      wslive.PhasePermission,
			Permission: &wslive.Permission{ToolName: "bash", ArgsPreview: "ls", StartedAt: now.UnixMilli()},
		}},
	})
	if evPerm1 == evIdle || idxPerm1 == idxIdle || sessPerm1 == sessIdle {
		t.Fatal("idle->permission did not advance stamps")
	}
	evPerm2, idxPerm2, _ := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead: wslive.Lead{Activity: wslive.Activity{
			Phase:      wslive.PhasePermission,
			Permission: &wslive.Permission{ToolName: "edit", ArgsPreview: "a.go", StartedAt: now.UnixMilli() + 1},
		}},
	})
	if evPerm2 == evPerm1 || idxPerm2 == idxPerm1 {
		t.Fatal("permission payload change did not advance stamps")
	}

	// Subagent, background task, and failure changes advance the stamp too.
	evSub, idxSub, _ := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		Agents:    []wslive.Agent{{ID: "kid-1", Status: wslive.StatusRunning}},
	})
	if evSub == evIdle || idxSub == idxIdle {
		t.Fatal("running subagent change did not advance stamps")
	}
	bg := 1
	evBg, idxBg, _ := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		Host:      &wslive.Host{Background: &bg},
	})
	if evBg == evIdle || idxBg == idxIdle {
		t.Fatal("background task change did not advance stamps")
	}
	evFail, idxFail, _ := setSnap(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		Host:      &wslive.Host{Failure: &wslive.Notice{Kind: wslive.NoticeLogin, Text: "login needed"}},
	})
	if evFail == evIdle || idxFail == idxIdle {
		t.Fatal("host failure change did not advance stamps")
	}
	if opens != 0 {
		t.Fatalf("stamps probed disk %d times, want 0", opens)
	}
}

func TestRailRefreshAdvancesOnMissedLiveDepWakeAndSkipsUnchanged(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	stats := &streamStats{}
	d := &Daemon{dir: t.TempDir(), log: io.Discard, stats: stats, broker: newBroker(stats), railMsgs: newRailMessages(), snapshots: &SnapshotCache{}, workspaces: openWorkspaceStore(filepath.Join(t.TempDir(), "workspaces.json"))}
	if _, err := d.workspaces.add("/rail-test", false); err != nil {
		t.Fatal(err)
	}
	d.broker.after = func(time.Duration, func()) {}
	d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
	reg := Registration{ReplyID: "lead0", Project: "/rail-test", Harness: "pi", Hosted: true, HeartbeatAt: stampFor(now)}
	d.index.sessions["lead0"] = &indexEntry{session: Session{Registration: reg, Rev: 1, SnapshotUpdatedAt: now}}
	d.index.publishRowsForTest()

	setLiveNoWake := func(snap wslive.Snapshot) {
		snap.SchemaVersion = 1
		snap.ReplyID = "lead0"
		snap.Adapter = "pi"
		snap.HeartbeatMs = 30000
		d.snapshots.SetLive(d.dir, "lead0", snap)
	}
	setLiveNoWake(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
	})

	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}
	src := d.railSource(pages, "en", "")
	cache := newPageCache(d.broker, stats)
	cache.now = func() time.Time { return now }
	cache.wait = func(delay time.Duration) { now = now.Add(delay) }
	page := cache.acquire(src.key)
	defer cache.release(src.key, page)

	// Initial render + first refresh tick establish p.stamp while Lead.Phase == thinking.
	r0, _ := cache.get(page, src, false)
	if !strings.Contains(string(r0.regions[regionRail].HTML), `class="hbr"`) {
		t.Fatalf("initial thinking rail missing spinner:\n%s", r0.regions[regionRail].HTML)
	}
	cache.get(page, src, true)

	// Unchanged snapshot past pageStampInterval skips via RefreshSkips without re-rendering.
	now = now.Add(pageStampInterval + time.Millisecond)
	skipsBefore := stats.RefreshSkips.Load()
	rendersBefore := stats.RailRenders.Load()
	cache.get(page, src, true)
	if stats.RefreshSkips.Load() != skipsBefore+1 || stats.RailRenders.Load() != rendersBefore {
		t.Fatalf("unchanged thinking snapshot did not skip: skips %d->%d renders %d->%d",
			skipsBefore, stats.RefreshSkips.Load(), rendersBefore, stats.RailRenders.Load())
	}

	// Simulate missed liveDep wake: transition thinking -> idle in SnapshotCache without waking broker.
	setLiveNoWake(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})
	now = now.Add(pageStampInterval + time.Millisecond)
	skipsBefore = stats.RefreshSkips.Load()
	rendersBefore = stats.RailRenders.Load()
	rIdle, _ := cache.get(page, src, true)
	if stats.RefreshSkips.Load() != skipsBefore || stats.RailRenders.Load() != rendersBefore+1 {
		t.Fatalf("thinking->idle without wake skipped or failed to render: skips %d->%d renders %d->%d",
			skipsBefore, stats.RefreshSkips.Load(), rendersBefore, stats.RailRenders.Load())
	}
	if strings.Contains(string(rIdle.regions[regionRail].HTML), `class="hbr"`) {
		t.Fatalf("idle rail still shows stale spinner:\n%s", rIdle.regions[regionRail].HTML)
	}

	// Healthy heartbeat on idle state keeps the stamp identical and hits RefreshSkips.
	now = now.Add(pageStampInterval + time.Millisecond)
	d.index.sessions["lead0"].session.Registration.HeartbeatAt = stampFor(now)
	d.index.publishRowsForTest()
	setLiveNoWake(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead:      wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})
	skipsBefore = stats.RefreshSkips.Load()
	rendersBefore = stats.RailRenders.Load()
	cache.get(page, src, true)
	if stats.RefreshSkips.Load() != skipsBefore+1 || stats.RailRenders.Load() != rendersBefore {
		t.Fatalf("idle heartbeat did not skip: skips %d->%d renders %d->%d",
			skipsBefore, stats.RefreshSkips.Load(), rendersBefore, stats.RailRenders.Load())
	}

	// Transition idle -> permission without liveDep wake triggers refresh and shows approval.
	setLiveNoWake(wslive.Snapshot{
		UpdatedAt: now.UnixMilli(),
		Lead: wslive.Lead{Activity: wslive.Activity{
			Phase:      wslive.PhasePermission,
			Permission: &wslive.Permission{ToolName: "bash", ArgsPreview: "pwd", StartedAt: now.UnixMilli()},
		}},
	})
	now = now.Add(pageStampInterval + time.Millisecond)
	skipsBefore = stats.RefreshSkips.Load()
	rendersBefore = stats.RailRenders.Load()
	rPerm, _ := cache.get(page, src, true)
	if stats.RefreshSkips.Load() != skipsBefore || stats.RailRenders.Load() != rendersBefore+1 {
		t.Fatalf("idle->permission without wake skipped: skips %d->%d renders %d->%d",
			skipsBefore, stats.RefreshSkips.Load(), rendersBefore, stats.RailRenders.Load())
	}
	if !strings.Contains(string(rPerm.regions[regionRail].HTML), `data-ap="1"`) {
		t.Fatalf("permission rail missing approval attribute:\n%s", rPerm.regions[regionRail].HTML)
	}
}
