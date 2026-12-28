package wsdashboard

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func stoppedLiveSession(id, reason string, heartbeatAt time.Time) Session {
	s := liveSession(id, "/project", heartbeatAt)
	s.Hosted = true
	s.HostStopped = true
	s.HostExitReason = reason
	s.HostStoppedAt = stampFor(testNow)
	return s
}

func stoppedLiveInt(value int) *int { return &value }

func stoppedLiveRow(s Session, snap *wslive.Snapshot, in railInput) RailRow {
	in.Session = s
	in.Snapshot = snap
	return railRow(in, s.Registration.Live(testNow), testNow)
}

func renderStoppedLiveRail(t *testing.T, row RailRow, lang string) string {
	t.Helper()
	region, err := renderRailRegion(RailView{Workspaces: []RailWorkspace{{
		Path:     "/project",
		Sessions: []RailRow{row},
	}}}, lang)
	if err != nil {
		t.Fatal(err)
	}
	return string(region.HTML)
}

func stoppedLiveSurfaces(t *testing.T, html, replyID string) (row, hover string) {
	t.Helper()
	marker := `data-rid="` + replyID + `"`
	start := strings.Index(html, marker)
	if start < 0 {
		t.Fatalf("rendered rail lacks %s:\n%s", marker, html)
	}
	templateStart := strings.Index(html[start:], `<template class="shp-source"`)
	if templateStart < 0 {
		t.Fatalf("rendered rail lacks hover source for %s:\n%s", replyID, html[start:])
	}
	templateStart += start
	end := strings.Index(html[templateStart:], `</template>`)
	if end < 0 {
		t.Fatalf("hover source for %s is unterminated:\n%s", replyID, html[templateStart:])
	}
	end += templateStart + len(`</template>`)
	return html[start:templateStart], html[templateStart:end]
}

func stoppedLivePill(t *testing.T, hover string) string {
	t.Helper()
	start := strings.Index(hover, `<span class="rhc-pill`)
	if start < 0 {
		t.Fatalf("hover source lacks rhc-pill:\n%s", hover)
	}
	end := strings.Index(hover[start:], `</span>`)
	if end < 0 {
		t.Fatalf("rhc-pill is unterminated:\n%s", hover[start:])
	}
	return hover[start : start+end+len(`</span>`)]
}

func assertStoppedLiveSurfaces(t *testing.T, html, replyID, lang string, live bool) {
	t.Helper()
	row, hover := stoppedLiveSurfaces(t, html, replyID)
	pill := stoppedLivePill(t, hover)
	if live {
		assertContains(t, replyID+" rrow", row, nil, []string{`class="rstate"`, `중단됨`, `Stopped`})
		assertContains(t, replyID+" hitip", row, nil, []string{`aria-label="pi · 중단됨"`, `aria-label="pi · Stopped"`})
		assertContains(t, replyID+" rhc-pill", pill, []string{`<span class="rhc-pill wait">`}, []string{`class="rhc-pill end"`, `중단됨`, `중지됨`, `Stopped`})
		return
	}
	if lang == "ko" {
		assertContains(t, replyID+" rrow", row, []string{`class="rstate">중단됨</span>`}, nil)
		assertContains(t, replyID+" hitip", row, []string{`aria-label="pi · 중단됨"`}, nil)
		assertContains(t, replyID+" rhc-pill", pill, []string{`class="rhc-pill end">중단됨</span>`}, nil)
	} else {
		assertContains(t, replyID+" rrow", row, []string{`class="rstate">Stopped</span>`}, nil)
		assertContains(t, replyID+" hitip", row, []string{`aria-label="pi · Stopped"`}, nil)
		assertContains(t, replyID+" rhc-pill", pill, []string{`class="rhc-pill end">Stopped</span>`}, nil)
	}
}

func TestRailStoppedLive(t *testing.T) {
	t.Run("own exec jobs", railStoppedLiveOwnExecJobs)
	t.Run("fresh snapshot agents", railStoppedLiveFreshSnapshotAgents)
	t.Run("child propagation", railStoppedLiveChildPropagation)
	t.Run("stale snapshot", railStoppedLiveStaleSnapshot)
	t.Run("project exec jobs", railStoppedLiveProjectExecJobs)
	t.Run("rhc and asleep", railStoppedLiveRHCAndAsleep)
	t.Run("descendant exec jobs", railStoppedLiveDescendantExecJobs)
}

func railStoppedLiveOwnExecJobs(t *testing.T) {
	aged := testNow.Add(-LiveWindow - time.Second)
	s := stoppedLiveSession("own-exec", "child_exited", aged)
	row := stoppedLiveRow(s, liveSnap(testNow, wslive.Lead{}), railInput{
		OwnExecJobs:      1,
		OwnAgentExecJobs: 1,
	})
	railSetBusy(&row)
	if row.Live {
		t.Fatalf("stopped own-exec row unexpectedly live: %+v", row)
	}
	if row.Lifecycle != SessionStopped || !row.Active || !row.Busy || !row.LiveWork() || row.StoppedLabel() {
		t.Fatalf("stopped own-exec row = %+v", row)
	}
	html := renderStoppedLiveRail(t, row, "ko")
	assertStoppedLiveSurfaces(t, html, s.Registration.ReplyID, "ko", true)
	assertContains(t, "own-exec rail", html,
		[]string{`class="rs stopped`, `data-busy="1"`, `data-active="1"`, `data-stale="1"`},
		[]string{`class="rstate"`, `중단됨`})
}

func railStoppedLiveFreshSnapshotAgents(t *testing.T) {
	aged := testNow.Add(-LiveWindow - time.Second)
	s := stoppedLiveSession("snapshot-agents", "child_exited", aged)
	snap := liveSnap(testNow, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseTool}},
		wslive.Agent{ID: "level-one", Status: wslive.StatusRunning},
		wslive.Agent{ID: "deep-grandchild", ParentID: "level-one", Status: wslive.StatusRunning},
	)
	snap.Host = &wslive.Host{Failure: &wslive.Notice{Kind: "login"}}
	row := stoppedLiveRow(s, snap, railInput{})
	railSetBusy(&row)
	if row.Live {
		t.Fatalf("fresh stopped snapshot row unexpectedly live: %+v", row)
	}
	if row.Working || row.Approval != nil || row.Failure != nil || row.Subagents != 1 || row.runningAgents != 2 || !row.Active {
		t.Fatalf("fresh stopped snapshot row = %+v", row)
	}
	if !row.Busy || !row.LiveWork() || row.StoppedLabel() {
		t.Fatalf("fresh stopped snapshot busy state = %+v", row)
	}
	html := renderStoppedLiveRail(t, row, "ko")
	assertStoppedLiveSurfaces(t, html, s.Registration.ReplyID, "ko", true)
	assertContains(t, "snapshot-agents rail", html,
		[]string{`class="sbn"`, `aria-label="서브에이전트 1개 실행 중"`, `×1`, `data-busy="1"`, `data-active="1"`},
		[]string{`중단됨`})

	background := stoppedLiveSession("snapshot-background", "child_exited", aged)
	backgroundSnap := liveSnap(testNow, wslive.Lead{})
	backgroundSnap.Usage = &wslive.Usage{Background: stoppedLiveInt(2)}
	backgroundRow := stoppedLiveRow(background, backgroundSnap, railInput{})
	railSetBusy(&backgroundRow)
	if backgroundRow.Live {
		t.Fatalf("fresh stopped background row unexpectedly live: %+v", backgroundRow)
	}
	if backgroundRow.BackgroundTasks != 2 || !backgroundRow.Active || !backgroundRow.Busy || backgroundRow.StoppedLabel() {
		t.Fatalf("fresh stopped background row = %+v", backgroundRow)
	}
	backgroundHTML := renderStoppedLiveRail(t, backgroundRow, "en")
	assertStoppedLiveSurfaces(t, backgroundHTML, background.Registration.ReplyID, "en", true)
	backgroundRowHTML, _ := stoppedLiveSurfaces(t, backgroundHTML, background.Registration.ReplyID)
	assertContains(t, "snapshot-background rail", backgroundHTML,
		[]string{`class="chip bgt"`, `aria-label="pi · background"`, `background`},
		nil)
	assertContains(t, "snapshot-background row", backgroundRowHTML, nil, []string{`Stopped`})
}

func railStoppedLiveChildPropagation(t *testing.T) {
	aged := testNow.Add(-LiveWindow - time.Second)
	parent := stoppedLiveSession("stopped-parent", "child_exited", aged)
	workingChild := liveSession("working-child", "/project", testNow)
	stoppedChild := stoppedLiveSession("stopped-child", "child_exited", aged)
	subagentSnap := liveSnap(testNow, wslive.Lead{}, wslive.Agent{ID: "child-subagent", Status: wslive.StatusRunning})
	sessions := []railInput{
		{Session: parent, Snapshot: liveSnap(testNow, wslive.Lead{})},
		{Session: workingChild, Snapshot: liveSnap(testNow, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}})},
		{Session: stoppedChild, Snapshot: subagentSnap},
	}
	// The rail view cleans the project path, which changes the separators on Windows.
	project := filepath.FromSlash("/project")
	repos := map[string]railRepo{project: {Read: true, Entries: []railWorktreeEntry{{Path: project, Branch: "main"}}}}
	view := buildRailView(sessions, repos, nil, testNow)
	doc := emptyLayout()
	doc.Workspaces[project] = &railLayoutWS{Children: map[string][]string{
		parent.Registration.ReplyID: {workingChild.Registration.ReplyID, stoppedChild.Registration.ReplyID},
	}}
	orderRailView(&view, doc, railFactsOf(view))
	parentRow := view.Workspaces[0].Sessions[0]
	if parentRow.ReplyID != parent.Registration.ReplyID || len(parentRow.Children) != 2 {
		t.Fatalf("ordered stopped parent = %+v", parentRow)
	}
	if parentRow.Live {
		t.Fatalf("stopped parent unexpectedly live: %+v", parentRow)
	}
	if parentRow.Children[1].Live {
		t.Fatalf("stopped child unexpectedly live: %+v", parentRow.Children[1])
	}
	if !parentRow.Active || !parentRow.Busy || !parentRow.LiveWork() || parentRow.StoppedLabel() || parentRow.KidBusy != 2 || parentRow.KidRunning != 2 || parentRow.KidSubagents != 3 {
		t.Fatalf("stopped parent child rollup = %+v", parentRow)
	}
	if parentRow.Children[1].Subagents != 1 || parentRow.Children[1].runningAgents != 1 {
		t.Fatalf("stopped child snapshot counts = %+v", parentRow.Children[1])
	}
	html := renderStoppedLiveRail(t, parentRow, "ko")
	assertStoppedLiveSurfaces(t, html, parent.Registration.ReplyID, "ko", true)
	assertContains(t, "child propagation rail", html,
		[]string{`data-busy="1"`, `data-active="1"`, `class="b-tok sub"`, `>3</span>`},
		[]string{`중단됨`})
}

func railStoppedLiveStaleSnapshot(t *testing.T) {
	aged := testNow.Add(-LiveWindow - time.Second)
	s := stoppedLiveSession("stale-snapshot", "child_exited", aged)
	snap := liveSnap(testNow.Add(-time.Hour), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseTool}},
		wslive.Agent{ID: "leftover", Status: wslive.StatusRunning},
	)
	snap.Usage = &wslive.Usage{Background: stoppedLiveInt(3)}
	row := stoppedLiveRow(s, snap, railInput{})
	railSetBusy(&row)
	if row.Live {
		t.Fatalf("stale stopped row unexpectedly live: %+v", row)
	}
	if !snap.Stale(testNow) || row.Subagents != 0 || row.runningAgents != 0 || row.BackgroundTasks != 0 || row.Active || row.Busy || row.LiveWork() || !row.StoppedLabel() {
		t.Fatalf("stale stopped row = %+v", row)
	}
	html := renderStoppedLiveRail(t, row, "ko")
	assertStoppedLiveSurfaces(t, html, s.Registration.ReplyID, "ko", false)
	assertContains(t, "stale snapshot rail", html,
		[]string{`class="rs stopped`},
		[]string{`class="sbn"`, `data-busy="1"`, `data-active="1"`})
}

func railStoppedLiveProjectExecJobs(t *testing.T) {
	for _, tc := range []struct {
		name string
		beat time.Time
		live bool
	}{
		{name: "aged heartbeat", beat: testNow.Add(-LiveWindow - time.Second), live: false},
		{name: "fresh heartbeat", beat: testNow, live: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := stoppedLiveSession("project-exec-"+tc.name, "child_exited", tc.beat)
			row := stoppedLiveRow(s, liveSnap(testNow, wslive.Lead{}), railInput{ExecJobs: 3})
			if row.Live != tc.live {
				t.Fatalf("Live = %v, want %v", row.Live, tc.live)
			}
			railSetBusy(&row)
			if row.Busy || row.Active || row.LiveWork() || !row.StoppedLabel() {
				t.Fatalf("project-wide stopped row = %+v", row)
			}
			html := renderStoppedLiveRail(t, row, "ko")
			assertStoppedLiveSurfaces(t, html, s.Registration.ReplyID, "ko", false)
			assertContains(t, tc.name+" rail", html, nil, []string{`data-busy="1"`})
		})
	}
}

func railStoppedLiveRHCAndAsleep(t *testing.T) {
	aged := testNow.Add(-LiveWindow - time.Second)
	stopped := stoppedLiveSession("live-pill", "child_exited", aged)
	row := stoppedLiveRow(stopped, liveSnap(testNow, wslive.Lead{}), railInput{OwnExecJobs: 1})
	railSetBusy(&row)
	if row.Live {
		t.Fatalf("stopped live-pill row unexpectedly live: %+v", row)
	}
	for _, lang := range []string{"ko", "en"} {
		html := renderStoppedLiveRail(t, row, lang)
		assertStoppedLiveSurfaces(t, html, stopped.Registration.ReplyID, lang, true)
	}

	asleep := stoppedLiveSession("asleep-pill", "stop", testNow)
	asleepSnap := liveSnap(testNow, wslive.Lead{}, wslive.Agent{ID: "asleep-agent", Status: wslive.StatusRunning})
	asleepRow := stoppedLiveRow(asleep, asleepSnap, railInput{})
	railSetBusy(&asleepRow)
	if asleepRow.Lifecycle != SessionAsleep || asleepRow.Subagents != 0 || asleepRow.runningAgents != 0 || asleepRow.Active || asleepRow.Busy {
		t.Fatalf("asleep snapshot row = %+v", asleepRow)
	}
	asleepHTML := renderStoppedLiveRail(t, asleepRow, "ko")
	_, asleepHover := stoppedLiveSurfaces(t, asleepHTML, asleep.Registration.ReplyID)
	assertContains(t, "asleep rhc-pill", asleepHover, []string{`class="rhc-pill end">중지됨</span>`}, []string{`class="rhc-pill wait"`})
}

func railStoppedLiveDescendantExecJobs(t *testing.T) {
	aged := testNow.Add(-LiveWindow - time.Second)
	s := stoppedLiveSession("descendant-exec", "child_exited", aged)
	row := stoppedLiveRow(s, liveSnap(testNow, wslive.Lead{}), railInput{DescendantExecJobs: 2})
	railSetBusy(&row)
	if row.Live {
		t.Fatalf("descendant-only stopped row unexpectedly live: %+v", row)
	}
	if row.SubtreeExecJobs != 2 || !row.LiveWork() || row.StoppedLabel() || row.Active || row.Busy {
		t.Fatalf("descendant-only stopped row = %+v", row)
	}
	html := renderStoppedLiveRail(t, row, "ko")
	assertStoppedLiveSurfaces(t, html, s.Registration.ReplyID, "ko", true)
	assertContains(t, "descendant-exec rail", html,
		[]string{`class="ebn"`, `data-bgexec="2"`},
		[]string{`중단됨`, `data-active="1"`, `data-busy="1"`})
}
