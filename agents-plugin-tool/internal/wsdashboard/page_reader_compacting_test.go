package wsdashboard

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

type stubPageCompactingMetaHost struct {
	AgentHost
	metas map[string]AgentSessionMeta
}

func (h *stubPageCompactingMetaHost) SessionMeta(id string) (AgentSessionMeta, bool) {
	meta, ok := h.metas[id]
	return meta, ok
}

func TestPageReaderCompactingMetaAndStamp(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	now := func() time.Time { return testNow }
	code := 0
	hostedReg := Registration{
		ReplyID:        "cmp",
		Project:        project,
		Harness:        "pi",
		Agent:          true,
		Hosted:         true,
		HostStopped:    true,
		HostPID:        0,
		HostExitCode:   &code,
		HostExitReason: "child_exited",
		HostStoppedAt:  stampFor(testNow),
		RegisteredAt:   stampFor(testNow),
		HeartbeatAt:    stampFor(testNow),
	}
	nonHostedReg := Registration{
		ReplyID:        "ext",
		Project:        project,
		Harness:        "pi",
		Hosted:         false,
		HostStopped:    true,
		HostExitCode:   &code,
		HostExitReason: "child_exited",
		HostStoppedAt:  stampFor(testNow),
		RegisteredAt:   stampFor(testNow),
		HeartbeatAt:    stampFor(testNow),
	}
	writeTestReg(t, dir, hostedReg)
	writeTestReg(t, dir, nonHostedReg)
	writeSnapshot(t, dir, "cmp", compactingSnap(wslive.PhaseCompacting))

	pages := newPageFake()
	pages.setPage("cmp", PageContent{})
	index := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: now})
	t.Cleanup(index.Close)
	index.Refresh()
	index.Settle()

	// Return Compacting: true for both hosted and non-hosted IDs to verify the
	// reader's hosted gate on indexView.
	host := &stubPageCompactingMetaHost{
		metas: map[string]AgentSessionMeta{
			"cmp": {Hosted: true, Compacting: true},
			"ext": {Hosted: true, Compacting: true},
		},
	}
	r := pageReader{
		dir:       dir,
		index:     index,
		source:    pages,
		entries:   newEntryFiles(),
		snapshots: &SnapshotCache{},
		agents:    host,
		now:       now,
	}

	// (b) readSessionWith populates Compacting from meta host and renders
	// data-compacting="1" without misreporting Stopped.
	view, inputs, _, ok, err := r.readSessionWith("cmp", nil, true, true)
	if !ok || err != nil {
		t.Fatalf("readSessionWith(cmp) ok=%v err=%v", ok, err)
	}
	if !view.Compacting {
		t.Fatalf("view.Compacting=false, want true")
	}
	regions, err := renderSessionRegions(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, "compacting head", string(regions[regionHead].HTML),
		[]string{`data-compacting="1"`, `<span class="phase compacting">`},
		[]string{`ended-chip`, `>Stopped<`, `host-exit`})

	// (a) sessionStamp changes when AgentSessionMeta.Compacting flips, and
	// reverts head rendering when false.
	stampOn, ok := r.sessionStamp("cmp", inputs)
	if !ok {
		t.Fatal("sessionStamp(cmp, on) ok=false")
	}
	host.metas["cmp"] = AgentSessionMeta{Hosted: true, Compacting: false}
	stampOff, ok := r.sessionStamp("cmp", inputs)
	if !ok {
		t.Fatal("sessionStamp(cmp, off) ok=false")
	}
	if stampOn == stampOff {
		t.Fatalf("sessionStamp unchanged across Compacting flip: %q", stampOn)
	}

	viewOff, _, _, ok, err := r.readSessionWith("cmp", nil, true, true)
	if !ok || err != nil {
		t.Fatalf("readSessionWith(cmp, off) ok=%v err=%v", ok, err)
	}
	if viewOff.Compacting {
		t.Fatal("viewOff.Compacting=true when meta.Compacting=false")
	}
	regionsOff, err := renderSessionRegions(viewOff, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, "reverted head", string(regionsOff[regionHead].HTML),
		[]string{`ended-chip`},
		[]string{`data-compacting="1"`})

	// (d) indexView sets IndexRow.Compacting only for hosted rows.
	host.metas["cmp"] = AgentSessionMeta{Hosted: true, Compacting: true}
	iv := r.indexView()
	if iv.Busy != 1 {
		t.Fatalf("indexView Busy=%d, want 1", iv.Busy)
	}
	var gotCmp, gotExt *IndexRow
	for _, g := range iv.Projects {
		for i := range g.Sessions {
			row := &g.Sessions[i]
			switch row.ReplyID {
			case "cmp":
				gotCmp = row
			case "ext":
				gotExt = row
			}
		}
	}
	if gotCmp == nil || !gotCmp.Compacting || gotCmp.Exit != nil {
		t.Fatalf("hosted row cmp=%+v, want Compacting=true Exit=nil", gotCmp)
	}
	if gotExt == nil || gotExt.Compacting {
		t.Fatalf("non-hosted row ext=%+v, want Compacting=false", gotExt)
	}
	idxRegions, err := renderIndexRegions(iv)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, "index sessions", string(idxRegions[regionSessions].HTML),
		[]string{`<span class="phase compacting">`}, nil)

	// (c) readSessionWith with non-empty coldID clears Compacting and omits
	// data-compacting="1" even if agents still reports Compacting=true.
	metaStore, _ := openTestMetaStore(t, dir)
	archive := newSessionArchive(&Daemon{dir: dir, meta: metaStore, index: index, log: io.Discard})
	sess, ok := index.Session("cmp")
	if !ok {
		t.Fatal("index missing cmp")
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		t.Fatal(err)
	}
	row := wsmeta.CatalogRow{
		ReplyID:         "cmp",
		Location:        wsmeta.ArchiveArchived,
		BucketDate:      "20261214",
		ArchiveActivity: testNow.UnixMilli(),
		DateSource:      "activity",
		RowJSON:         raw,
	}
	if err := metaStore.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{row}, nil); err != nil {
		t.Fatal(err)
	}
	coldReader := r
	coldReader.coldID = "cmp"
	coldReader.coldDir = SessionDir(dir, "cmp")
	coldReader.archive = archive
	coldView, _, _, ok, err := coldReader.readSessionWith("cmp", nil, true, true)
	if !ok || err != nil {
		t.Fatalf("cold readSessionWith(cmp) ok=%v err=%v", ok, err)
	}
	if coldView.Compacting || coldView.Hosted {
		t.Fatalf("coldView compacting=%v hosted=%v, want both false", coldView.Compacting, coldView.Hosted)
	}
	coldRegions, err := renderSessionRegions(coldView, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, "cold head", string(coldRegions[regionHead].HTML),
		nil, []string{`data-compacting="1"`})
}
