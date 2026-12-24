package wsdashboard

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

type countingWorkflowModeMetaHost struct {
	AgentHost
	metas   map[string]AgentSessionMeta
	lookups int
}

func (h *countingWorkflowModeMetaHost) SessionMeta(id string) (AgentSessionMeta, bool) {
	h.lookups++
	meta, ok := h.metas[id]
	return meta, ok
}

// TestWorkflowModeMetaProjectedToSessionView pins the RAM projection
// path: AgentSessionMeta's launch-pin, active, and override fields reach
// SessionView for a hosted session, the refresh stamp folds them (so
// mode/override flips swap the head region), and cold/history clears them.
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
		"wm": {
			Hosted:                true,
			WorkflowModeApplied:   "wsflow",
			WorkflowModeEffective: "vanilla",
			WorkflowModeActive:    "wsflow",
			WorkflowModeOverride:  true,
			WorkflowModeStale:     true,
			WorkflowModeFallback:  true,
		},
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
		view.WorkflowModeActive != "wsflow" || !view.WorkflowModeOverride ||
		!view.WorkflowModeStale || !view.WorkflowModeFallback {
		t.Fatalf("view workflow = applied:%q effective:%q active:%q override:%v stale:%v fallback:%v",
			view.WorkflowModeApplied, view.WorkflowModeEffective, view.WorkflowModeActive,
			view.WorkflowModeOverride, view.WorkflowModeStale, view.WorkflowModeFallback)
	}
	stampOn, ok := r.sessionStamp("wm", inputs)
	if !ok {
		t.Fatal("sessionStamp not ok")
	}

	// Flipping only WorkflowModeOverride invalidates the stamp.
	host.metas["wm"] = AgentSessionMeta{
		Hosted:                true,
		WorkflowModeApplied:   "wsflow",
		WorkflowModeEffective: "vanilla",
		WorkflowModeActive:    "wsflow",
		WorkflowModeOverride:  false,
		WorkflowModeStale:     true,
		WorkflowModeFallback:  true,
	}
	stampOverrideFlip, ok := r.sessionStamp("wm", inputs)
	if !ok || stampOverrideFlip == stampOn {
		t.Fatalf("sessionStamp unchanged across WorkflowModeOverride flip: %q", stampOn)
	}

	// Flipping only WorkflowModeActive invalidates the stamp.
	host.metas["wm"] = AgentSessionMeta{
		Hosted:                true,
		WorkflowModeApplied:   "wsflow",
		WorkflowModeEffective: "vanilla",
		WorkflowModeActive:    "vanilla",
		WorkflowModeOverride:  false,
		WorkflowModeStale:     true,
		WorkflowModeFallback:  true,
	}
	stampActiveFlip, ok := r.sessionStamp("wm", inputs)
	if !ok || stampActiveFlip == stampOverrideFlip {
		t.Fatalf("sessionStamp unchanged across WorkflowModeActive flip: %q", stampOverrideFlip)
	}

	// The stamp also moves when the projection flips back to agreed.
	host.metas["wm"] = AgentSessionMeta{
		Hosted:                true,
		WorkflowModeApplied:   "wsflow",
		WorkflowModeEffective: "wsflow",
		WorkflowModeActive:    "wsflow",
	}
	stampOff, ok := r.sessionStamp("wm", inputs)
	if !ok || stampOff == stampActiveFlip {
		t.Fatalf("sessionStamp unchanged across workflow flip: %q", stampActiveFlip)
	}
	viewOff, _, _, ok, err := r.readSessionWith("wm", nil, true, true)
	if !ok || err != nil {
		t.Fatalf("readSessionWith(agreed) ok=%v err=%v", ok, err)
	}
	if viewOff.WorkflowModeActive != "wsflow" || viewOff.WorkflowModeOverride ||
		viewOff.WorkflowModeStale || viewOff.WorkflowModeFallback {
		t.Fatalf("agreed view workflow active=%q override=%v stale=%v fallback=%v",
			viewOff.WorkflowModeActive, viewOff.WorkflowModeOverride, viewOff.WorkflowModeStale, viewOff.WorkflowModeFallback)
	}

	// Cold/history path clears all workflow mode fields even if RAM meta is populated.
	host.metas["wm"] = AgentSessionMeta{
		Hosted:                true,
		WorkflowModeApplied:   "vanilla",
		WorkflowModeEffective: "vanilla",
		WorkflowModeActive:    "vanilla",
		WorkflowModeOverride:  true,
		WorkflowModeStale:     true,
		WorkflowModeFallback:  true,
	}
	metaStore, _ := openTestMetaStore(t, dir)
	archive := newSessionArchive(&Daemon{dir: dir, meta: metaStore, index: index, log: io.Discard})
	sess, ok := index.Session("wm")
	if !ok {
		t.Fatal("index missing wm")
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		t.Fatal(err)
	}
	catRow := wsmeta.CatalogRow{
		ReplyID:         "wm",
		Location:        wsmeta.ArchiveArchived,
		BucketDate:      "20261224",
		ArchiveActivity: testNow.UnixMilli(),
		DateSource:      "activity",
		RowJSON:         raw,
	}
	if err := metaStore.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{catRow}, nil); err != nil {
		t.Fatal(err)
	}
	coldReader := r
	coldReader.coldID = "wm"
	coldReader.coldDir = SessionDir(dir, "wm")
	coldReader.archive = archive
	coldView, _, _, ok, err := coldReader.readSessionWith("wm", nil, true, true)
	if !ok || err != nil {
		t.Fatalf("cold readSessionWith(wm) ok=%v err=%v", ok, err)
	}
	if coldView.WorkflowModeApplied != "" || coldView.WorkflowModeEffective != "" ||
		coldView.WorkflowModeActive != "" || coldView.WorkflowModeOverride ||
		coldView.WorkflowModeStale || coldView.WorkflowModeFallback {
		t.Fatalf("cold view retained workflow fields: applied=%q effective=%q active=%q override=%v stale=%v fallback=%v",
			coldView.WorkflowModeApplied, coldView.WorkflowModeEffective, coldView.WorkflowModeActive,
			coldView.WorkflowModeOverride, coldView.WorkflowModeStale, coldView.WorkflowModeFallback)
	}
}

func TestRailRowWorkflowModeRAMOnlyProjection(t *testing.T) {
	missingProject := filepath.Join(t.TempDir(), "does-not-exist")
	openHosted := liveSession("openwm", missingProject, testNow)
	openHosted.Hosted = true

	closedHosted := liveSession("closedwm", missingProject, testNow)
	closedHosted.Hosted = true

	nonHosted := liveSession("extwm", missingProject, testNow)
	nonHosted.Hosted = false

	host := &countingWorkflowModeMetaHost{
		metas: map[string]AgentSessionMeta{
			"openwm": {
				Hosted:               true,
				WorkflowModeActive:   "vanilla",
				WorkflowModeOverride: true,
				WorkflowModeFallback: true,
			},
			"closedwm": {
				Hosted:               true,
				Closed:               true,
				WorkflowModeActive:   "vanilla",
				WorkflowModeOverride: true,
				WorkflowModeFallback: true,
			},
			"extwm": {
				Hosted:               false,
				WorkflowModeActive:   "vanilla",
				WorkflowModeOverride: true,
				WorkflowModeFallback: true,
			},
		},
	}

	gotOpen := railRow(railInput{Session: openHosted, AgentMeta: host}, true, testNow)
	if host.lookups != 1 {
		t.Fatalf("open hosted railRow SessionMeta lookups=%d, want 1", host.lookups)
	}
	if gotOpen.WorkflowModeActive != "vanilla" || !gotOpen.WorkflowModeOverride || !gotOpen.WorkflowModeFallback {
		t.Fatalf("open hosted row workflow = active:%q override:%v fallback:%v",
			gotOpen.WorkflowModeActive, gotOpen.WorkflowModeOverride, gotOpen.WorkflowModeFallback)
	}

	host.lookups = 0
	gotClosed := railRow(railInput{Session: closedHosted, AgentMeta: host}, true, testNow)
	if host.lookups != 1 {
		t.Fatalf("closed hosted railRow SessionMeta lookups=%d, want 1", host.lookups)
	}
	if gotClosed.WorkflowModeActive != "" || gotClosed.WorkflowModeOverride || gotClosed.WorkflowModeFallback {
		t.Fatalf("closed hosted row leaked workflow = active:%q override:%v fallback:%v",
			gotClosed.WorkflowModeActive, gotClosed.WorkflowModeOverride, gotClosed.WorkflowModeFallback)
	}

	host.lookups = 0
	gotExt := railRow(railInput{Session: nonHosted, AgentMeta: host}, true, testNow)
	if host.lookups != 1 {
		t.Fatalf("non-hosted railRow SessionMeta lookups=%d, want 1", host.lookups)
	}
	if gotExt.WorkflowModeActive != "" || gotExt.WorkflowModeOverride || gotExt.WorkflowModeFallback {
		t.Fatalf("non-hosted row leaked workflow = active:%q override:%v fallback:%v",
			gotExt.WorkflowModeActive, gotExt.WorkflowModeOverride, gotExt.WorkflowModeFallback)
	}
}
