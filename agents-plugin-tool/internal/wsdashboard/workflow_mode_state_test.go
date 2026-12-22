package wsdashboard

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestWorkflowModeMetaProjectedToSessionView pins the RAM projection
// path: AgentSessionMeta's launch-pin fields reach SessionView for a
// hosted session, and the refresh stamp folds them (so a mode flip
// swaps the head region).
func TestWorkflowModeMetaProjectedToSessionView(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	now := func() time.Time { return testNow }
	code := 0
	hostedReg := Registration{
		ReplyID:       "wm",
		Project:       project,
		Harness:       "claude",
		Agent:         true,
		Hosted:        true,
		HostStopped:   true,
		HostExitCode:  &code,
		HostStoppedAt: stampFor(testNow),
		RegisteredAt:  stampFor(testNow),
		HeartbeatAt:   stampFor(testNow),
	}
	writeTestReg(t, dir, hostedReg)
	writeSnapshot(t, dir, "wm", &wslive.Snapshot{ReplyID: "wm", Adapter: "claude", UpdatedAt: testNow.UnixMilli()})

	pages := newPageFake()
	pages.setPage("wm", PageContent{})
	index := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: now})
	t.Cleanup(index.Close)
	index.Refresh()
	index.Settle()

	host := &stubPageCompactingMetaHost{metas: map[string]AgentSessionMeta{
		"wm": {Hosted: true, WorkflowModeApplied: "wsflow", WorkflowModeEffective: "vanilla", WorkflowModeStale: true, WorkflowModeFallback: true},
	}}
	r := pageReader{
		dir:       dir,
		index:     index,
		source:    pages,
		entries:   newEntryFiles(),
		snapshots: &SnapshotCache{},
		agents:    host,
		now:       now,
	}

	view, inputs, _, ok, err := r.readSessionWith("wm", nil, true, true)
	if !ok || err != nil {
		t.Fatalf("readSessionWith ok=%v err=%v", ok, err)
	}
	if view.WorkflowModeApplied != "wsflow" || view.WorkflowModeEffective != "vanilla" ||
		!view.WorkflowModeStale || !view.WorkflowModeFallback {
		t.Fatalf("view workflow = applied:%q effective:%q stale:%v fallback:%v",
			view.WorkflowModeApplied, view.WorkflowModeEffective, view.WorkflowModeStale, view.WorkflowModeFallback)
	}
	stampOn, ok := r.sessionStamp("wm", inputs)
	if !ok {
		t.Fatal("sessionStamp not ok")
	}

	// The stamp moves when the projection flips back to agreed.
	host.metas["wm"] = AgentSessionMeta{Hosted: true, WorkflowModeApplied: "wsflow", WorkflowModeEffective: "wsflow"}
	stampOff, ok := r.sessionStamp("wm", inputs)
	if !ok || stampOff == stampOn {
		t.Fatalf("sessionStamp unchanged across workflow flip: %q", stampOn)
	}
	viewOff, _, _, ok, err := r.readSessionWith("wm", nil, true, true)
	if !ok || err != nil {
		t.Fatalf("readSessionWith(agreed) ok=%v err=%v", ok, err)
	}
	if viewOff.WorkflowModeStale || viewOff.WorkflowModeFallback {
		t.Fatalf("agreed view workflow stale=%v fallback=%v, want both false", viewOff.WorkflowModeStale, viewOff.WorkflowModeFallback)
	}
}
