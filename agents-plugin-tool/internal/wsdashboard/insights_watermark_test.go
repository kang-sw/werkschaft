package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func watermarkHost() *insightsHost {
	return &insightsHost{aggregate: wsinsights.New(wsinsights.State{}), readRingRecords: wslive.ReadRingRecords,
		stop: make(chan struct{}), backfilled: map[string]bool{}, known: map[string]bool{}, registrations: map[string]Registration{},
		watermarks: map[string]wsinsights.RingWatermark{}, evidenceHydrated: map[string]bool{}, evidenceEpoch: map[string]uint64{},
		resolveWorkspace: func(s string) string { return s }}
}

func TestInsightsWatermarkRestartEmptyModifiedAndNoop(t *testing.T) {
	dir := t.TempDir()
	var commits atomic.Int64
	meta, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	idx := NewIndex(IndexOptions{Dir: dir, Source: fakeConvSessionSource{}})
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("watermark%06d", i)
		reg := Registration{ReplyID: id, Project: dir, Harness: "codex", EndedAt: time.Now().Format(time.RFC3339Nano)}
		writeTestReg(t, dir, reg)
		if i != 0 {
			if err := wslive.AppendRing(wslive.RingDir(SessionDir(dir, id)), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "closed input"}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Hydrate registrations before start; the restart must not reread them.
	idx.Refresh()
	d := &Daemon{dir: dir, meta: meta, index: idx}
	d.openInsights()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	d.closeInsights()
	var rings, regs atomic.Int64
	hook := func(op string) {
		if op == "ring-history-read" {
			rings.Add(1)
		}
		if op == "registration-read" {
			regs.Add(1)
		}
	}
	insightsFileHook.Store(&hook)
	defer insightsFileHook.Store(nil)
	base := commits.Load()
	before := wsstate.FileIOCounters()
	d.openInsights()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	after := wsstate.FileIOCounters()
	if rings.Load() != 0 || regs.Load() != 0 || commits.Load() != base {
		t.Fatalf("unchanged rings=%d registrations=%d commits=%d", rings.Load(), regs.Load(), commits.Load()-base)
	}
	// Other startup components may inspect project metadata, but ring bodies
	// have no opens/reads; the host hook independently pins the actual reader.
	// Scope file I/O checks to insights/ring/registry call sites so unrelated
	// background goroutines from earlier tests in the process cannot flake.
	var siteOpen, siteRead int64
	for _, site := range []string{
		"wslive/ring_store.go",
		"wslive/ring.go",
		"wsdashboard/registry.go",
		"wsdashboard/insights_host.go",
		"wsdashboard/insights_backfill.go",
	} {
		siteOpen += ioDelta(before, after, site, "open")
		siteRead += ioDelta(before, after, site, "read_file")
	}
	if siteOpen != 0 || siteRead != 0 {
		t.Fatalf("unchanged restart opened/read files at insights/ring/registry sites: open=%d read_file=%d", siteOpen, siteRead)
	}
	t.Logf("unchanged restart: ring reads=0 registration reads=0 WAL commits=0; site open delta=%d read_file delta=%d", siteOpen, siteRead)
	d.closeInsights()
	insightsFileHook.Store(nil)
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(dir, "watermark000001")), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "offline input"}}); err != nil {
		t.Fatal(err)
	}
	rings.Store(0)
	insightsFileHook.Store(&hook)
	d.openInsights()
	defer d.closeInsights()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if rings.Load() != 1 || insightsTotals(d).Inputs != 10 {
		t.Fatalf("incremental rings=%d totals=%+v", rings.Load(), insightsTotals(d))
	}
	base = commits.Load()
	d.insights.enqueueDelta("watermark000001", nil)
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	first := commits.Load()
	if first-base != 1 {
		t.Fatalf("first invalidation commits=%d", first-base)
	}
	d.insights.enqueueDelta("watermark000001", nil)
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != first {
		t.Fatal("duplicate notification committed")
	}
}

func TestInsightsWatermarkEligibilityAndPreReadRace(t *testing.T) {
	dir := t.TempDir()
	d := &Daemon{dir: dir}
	h := watermarkHost()
	now := time.Now().Format(time.RFC3339Nano)
	for _, tc := range []struct {
		id   string
		reg  *Registration
		want bool
	}{
		{"active", &Registration{HeartbeatAt: now}, false}, {"idle", &Registration{}, true},
		{"ended", &Registration{EndedAt: now}, true}, {"retired", nil, true},
	} {
		if tc.reg != nil {
			h.registrations[tc.id] = *tc.reg
		}
		if got := d.isInsightsWatermarkEligible(h, tc.id); got != tc.want {
			t.Fatalf("%s eligible=%v", tc.id, got)
		}
	}
	id := "racing000000001"
	ring := wslive.RingDir(SessionDir(dir, id))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "first"}}); err != nil {
		t.Fatal(err)
	}
	h.registrations[id] = Registration{EndedAt: now}
	h.readRingRecords = func(dir string) ([]wslive.RingRecord, error) {
		if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "racing append"}}); err != nil {
			return nil, err
		}
		return wslive.ReadRingRecords(dir)
	}
	d.insightsBackfill(h, id)
	wm := h.watermarks[id]
	fp, err := wslive.RingWatermarkFingerprint(ring)
	if err != nil || wm.Fingerprint == fp {
		t.Fatalf("post-read fingerprint stamped: %v", err)
	}
	h.readRingRecords = wslive.ReadRingRecords
	delete(h.backfilled, id)
	d.insightsBackfill(h, id)
	if c, _ := h.aggregate.Cursor(id); c.Entries != 2 {
		t.Fatalf("double count=%+v", c)
	}
	if h.watermarks[id].Fingerprint != fp {
		t.Fatal("next pass failed to reconcile")
	}
	// An older writer can advance cursors independently of watermark rows.
	wm = h.watermarks[id]
	wm.CursorEntries--
	h.watermarks[id] = wm
	delete(h.backfilled, id)
	beforeReads := h.ringReads
	d.insightsBackfill(h, id)
	if h.ringReads-beforeReads != 1 {
		t.Fatal("cursor mismatch trusted stale watermark")
	}
	// Authoritative ownership must protect even a published EndedAt.
	d.index = NewIndex(IndexOptions{OwnedLive: func(string) bool { return true }})
	if d.isInsightsWatermarkEligible(h, id) {
		t.Fatal("ended but owned ring eligible")
	}
	d.index = nil
	unpin := wslive.PinRing(ring)
	if d.isInsightsWatermarkEligible(h, id) {
		t.Fatal("pinned closed ring eligible")
	}
	if err := unpin(); err != nil {
		t.Fatal(err)
	}
	// A listing failure cannot stamp completion.
	bad := "badring0000001"
	h.registrations[bad] = Registration{EndedAt: now}
	if err := os.MkdirAll(SessionDir(dir, bad), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(SessionDir(dir, bad), "ring"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	d.insightsBackfill(h, bad)
	if _, ok := h.watermarks[bad]; ok {
		t.Fatal("failed listing stamped")
	}
}

type insightsWaitingAgentHost struct {
	fakeConvAgentHost
	meta AgentSessionMeta
}

func (*insightsWaitingAgentHost) OwnsLive(string) bool { return true }
func (h *insightsWaitingAgentHost) SessionMeta(string) (AgentSessionMeta, bool) {
	return h.meta, true
}

func TestInsightsWatermarkWaitingChildRestartAndWake(t *testing.T) {
	dir := t.TempDir()
	id := "waiting000001"
	ring := wslive.RingDir(SessionDir(dir, id))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "before waiting"}}); err != nil {
		t.Fatal(err)
	}
	// Parked children are still owned; their SessionMeta.Closed reflects a
	// cached record even though registration.EndedAt is deliberately absent.
	host := &insightsWaitingAgentHost{meta: AgentSessionMeta{IsChild: true, Closed: true}}
	d := &Daemon{dir: dir, agents: host}
	h := watermarkHost()
	h.registrations[id] = Registration{ReplyID: id, HeartbeatAt: time.Now().Format(time.RFC3339Nano)}
	d.insightsBackfill(h, id)
	if _, ok := h.watermarks[id]; !ok {
		t.Fatal("parked owned child did not stamp watermark")
	}
	// A fresh host models a daemon restart: aggregate state/watermarks recover,
	// but neither evidence nor backfilled flags are retained.
	restarted := watermarkHost()
	restarted.aggregate = h.aggregate
	restarted.watermarks[id] = h.watermarks[id]
	restarted.registrations[id] = h.registrations[id]
	d.insightsBackfill(restarted, id)
	if restarted.ringReads != 0 || len(restarted.evidence) != 0 {
		t.Fatal("unchanged waiting child reread ring history at restart")
	}
	d.insightsDrain(restarted)
	assertInsightsKnown(t, restarted, id)
	host.meta = AgentSessionMeta{IsChild: true} // Resident idle child, no process.
	delete(restarted.backfilled, id)
	d.insightsBackfill(restarted, id)
	if restarted.ringReads != 0 {
		t.Fatal("unchanged idle waiting child reread ring")
	}
	// A changed fingerprint still reconciles a waiting child before skipping.
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "offline change"}}); err != nil {
		t.Fatal(err)
	}
	delete(restarted.backfilled, id)
	d.insightsBackfill(restarted, id)
	if c, _ := restarted.aggregate.Cursor(id); restarted.ringReads != 1 || c.Entries != 2 {
		t.Fatalf("changed waiting ring: reads=%d cursor=%+v", restarted.ringReads, c)
	}
	for _, meta := range []AgentSessionMeta{
		{IsChild: true, Active: true}, {IsChild: true, HasProcess: true}, {Active: true}, {},
	} {
		host.meta = meta
		if d.isInsightsWatermarkEligible(restarted, id) {
			t.Fatalf("active or unknown owned session eligible: %+v", meta)
		}
	}
	host.meta = AgentSessionMeta{IsChild: true}
	unpin := wslive.PinRing(ring)
	t.Cleanup(func() { _ = unpin() })
	if d.isInsightsWatermarkEligible(restarted, id) {
		t.Fatal("pinned waiting child eligible")
	}
	if err := unpin(); err != nil {
		t.Fatal(err)
	}
	// On wake, the same fingerprint must not skip an active/process-backed
	// child, and its old completion watermark must be invalidated.
	host.meta = AgentSessionMeta{IsChild: true, Active: true, HasProcess: true}
	delete(restarted.backfilled, id)
	d.insightsBackfill(restarted, id)
	if restarted.ringReads != 2 {
		t.Fatal("waking child trusted waiting watermark")
	}
	if _, ok := restarted.watermarks[id]; ok {
		t.Fatal("wake retained waiting watermark")
	}
}

func TestInsightsWatermarkIdleWithoutEndedAt(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	h := watermarkHost()
	id := "idle000000001"
	h.registrations[id] = Registration{ReplyID: id, HeartbeatAt: time.Now().Add(-2 * LiveWindow).Format(time.RFC3339Nano)}
	d.insightsBackfill(h, id)
	if _, ok := h.watermarks[id]; !ok {
		t.Fatal("idle unended session did not stamp watermark")
	}
	delete(h.backfilled, id)
	d.insightsBackfill(h, id)
	if h.ringReads != 1 {
		t.Fatalf("idle empty ring reread: %d", h.ringReads)
	}
	// Exercise the index branch as well as registration-only recovery.
	writeTestReg(t, d.dir, h.registrations[id])
	d.index = NewIndex(IndexOptions{Dir: d.dir, Source: fakeConvSessionSource{}})
	d.index.Refresh()
	if !d.isInsightsWatermarkEligible(h, id) {
		t.Fatal("indexed idle unended session ineligible")
	}
}

func TestInsightsOverflowRecoversBeforeNewerDelta(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	h := watermarkHost()
	id := "overflow000001"
	ring := wslive.RingDir(SessionDir(d.dir, id))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "older"}, {Kind: wslive.RingUser, Text: "newer"}}); err != nil {
		t.Fatal(err)
	}
	records, err := wslive.ReadRingRecords(ring)
	if err != nil {
		t.Fatal(err)
	}
	h.backfilled[id] = true
	h.queueRecords = insightsMaxQueueRecords
	h.enqueueDelta(id, records[:1])
	h.queueRecords = 0
	// No later delta is necessary for recovery.
	d.insightsDrain(h)
	if c, _ := h.aggregate.Cursor(id); c.Entries != 2 {
		t.Fatalf("dropped-only catchup=%+v", c)
	}
	assertInsightsKnown(t, h, id)
	h = watermarkHost()
	const untouched = "untouched00001"
	writeTestReg(t, d.dir, Registration{ReplyID: untouched, EndedAt: time.Now().Format(time.RFC3339Nano)})
	d.insightsBackfill(h, untouched)
	untouchedReads := 0
	h.readRingRecords = func(dir string) ([]wslive.RingRecord, error) {
		if dir == wslive.RingDir(SessionDir(d.dir, untouched)) {
			untouchedReads++
		}
		return wslive.ReadRingRecords(dir)
	}
	for i := 0; i < insightsMaxOverflowIDs; i++ {
		h.queueRecords = insightsMaxQueueRecords
		h.enqueueDelta(fmt.Sprintf("overflow%06d", i), records[:1])
	}
	if !h.overflowRescan {
		t.Fatal("overflow cap did not request rescan")
	}
	h.queueRecords = 0
	h.backfilled[id] = true
	h.enqueueDelta(id, records[1:])
	d.insightsDrain(h)
	if c, _ := h.aggregate.Cursor(id); c.Entries != 2 {
		t.Fatalf("newer cursor skipped dropped history: %+v", c)
	}
	if untouchedReads != 0 {
		t.Fatal("overflow recovery discarded valid closed watermark")
	}
	assertInsightsKnown(t, h, id, untouched)
	if h.pendingKnown != nil {
		t.Fatal("full rescan retained pending known identities")
	}
}

func TestInsightsHydrationNewestBudgetPartialAndEviction(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	h := watermarkHost()
	now := time.Now()
	ws := filepath.Clean("/p")
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("hydrate%07d", i)
		rec := wslive.RingRecord{Name: "x", At: now.Add(time.Duration(i) * time.Second), RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "quote"}}
		h.aggregate.Ingest(wsinsights.Session{ID: id, Workspace: ws}, []wslive.RingRecord{rec})
		h.known[id] = true
		h.registrations[id] = Registration{EndedAt: now.Format(time.RFC3339Nano), Project: ws}
	}
	snapshot := InsightsOverview{SinceMs: now.Add(-time.Hour).UnixMilli(), UntilMs: now.Add(time.Hour).UnixMilli(), Workspaces: []InsightsWorkspace{{Key: ws}}}
	req := &insightsHydrationRequest{ctx: context.Background(), snapshot: snapshot, done: make(chan error, 1)}
	d.insightsHydrationCandidates(h, req)
	if len(req.ids) == 0 {
		t.Fatal("no hydration candidates")
	}
	if req.ids[0] != "hydrate0000019" {
		t.Fatalf("newest=%v", req.ids)
	}
	reads := 0
	h.readRingRecords = func(string) ([]wslive.RingRecord, error) { reads++; return nil, nil }
	if d.insightsHydrationStep(h, req) {
		t.Fatal("one step consumed all candidates")
	}
	if reads != insightsBackfillBatchRingReads {
		t.Fatalf("step reads=%d", reads)
	}
	session := wsinsights.Session{ID: "old", Workspace: ws}
	record := wslive.RingRecord{Name: "old", At: now, RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "quote"}}
	rememberInsightsEvidence(h, session, []wslive.RingRecord{record})
	if h.evidenceHydrated["old"] {
		t.Fatal("partial delta marked hydrated")
	}
	rememberFullInsightsEvidence(h, session, []wslive.RingRecord{record})
	many := make([]wslive.RingRecord, insightsEvidenceCacheItems+insightsEvidenceCacheSlack)
	for i := range many {
		many[i] = wslive.RingRecord{Name: fmt.Sprint(i), At: now.Add(time.Hour), RingEntry: record.RingEntry}
	}
	rememberInsightsEvidence(h, wsinsights.Session{ID: "new", Workspace: ws}, many)
	if h.evidenceHydrated["old"] || len(h.evidence) != insightsEvidenceCacheItems {
		t.Fatal("eviction left stale hydration")
	}
	if !insightsHydrationBudgetFull(h, InsightsOverview{SinceMs: now.UnixMilli(), UntilMs: now.Add(2 * time.Hour).UnixMilli(), Workspaces: snapshot.Workspaces}) {
		t.Fatal("cache cap not recognized")
	}
}

func TestInsightsPacingFlushAndCancellation(t *testing.T) {
	for _, checkpoint := range []bool{false, true} {
		t.Run(fmt.Sprint(checkpoint), func(t *testing.T) {
			dir := t.TempDir()
			for i := 0; i < 40; i++ {
				writeTestReg(t, dir, Registration{ReplyID: fmt.Sprintf("pace%010d", i), EndedAt: time.Now().Format(time.RFC3339Nano)})
			}
			meta, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
			if err != nil {
				t.Fatal(err)
			}
			defer meta.Close()
			d := &Daemon{dir: dir, meta: meta, index: NewIndex(IndexOptions{Dir: dir, Source: fakeConvSessionSource{}})}
			d.openInsights()
			gate, notice := make(chan time.Time), make(chan time.Duration, 4)
			d.insights.pace = func(delay time.Duration) <-chan time.Time { notice <- delay; return gate }
			d.startInsightsBackfill()
			<-notice
			gate <- time.Time{}
			if delay := <-notice; delay != insightsBackfillPaceInterval {
				t.Fatalf("pace=%v", delay)
			}
			// The loop has yielded after eight reads, and remains responsive to a
			// checkpoint or shutdown while the next disk-reading step is gated.
			if checkpoint {
				if err := d.FlushInsights(); err != nil {
					t.Fatal(err)
				}
				if d.insights.ringReads != 40 {
					t.Fatalf("checkpoint coverage=%d", d.insights.ringReads)
				}
			}
			d.closeInsights()
			if !checkpoint && d.insights.ringReads != insightsBackfillBatchRingReads {
				t.Fatalf("shutdown read beyond step: %d", d.insights.ringReads)
			}
		})
	}
}

func TestInsightsAsyncReportHydratesSkippedQuotes(t *testing.T) {
	d, _, roots := seedEditorialHost(t)
	d.closeInsights() // Seed retained history offline, before attaching observers.
	id := "lazyreport00001"
	writeTestReg(t, d.dir, Registration{ReplyID: id, EndedAt: time.Now().Format(time.RFC3339Nano), Project: roots[0], Harness: "codex"})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(d.dir, id)), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "lazy full ring quote"}}); err != nil {
		t.Fatal(err)
	}
	d.openInsights()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	d.closeInsights()
	d.openInsights()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if d.insights.ringReads != 0 {
		t.Fatal("normal restart hydrated report evidence")
	}
	gate, entered := make(chan struct{}), make(chan struct{})
	d.insightsReports.beforeRender = func() { close(entered); <-gate }
	var quote atomic.Bool
	d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
		var payload struct{ Pack insightsEvidencePack }
		if err := json.Unmarshal([]byte(req.Prompt), &payload); err != nil {
			return "", err
		}
		for _, ev := range payload.Pack.Evidence {
			if ev.Quote == "lazy full ring quote" {
				quote.Store(true)
			}
		}
		return editorialJSON(t, editorialFixture(payload.Pack)), nil
	}}
	response := reportRequest(t, d, "POST", "/api/insights/jobs", `{"llm":true,"harness":"codex"}`)
	if response.Code != 202 {
		t.Fatalf("admission=%d %s", response.Code, response.Body.String())
	}
	<-entered
	if d.insights.ringReads != 0 {
		t.Fatal("request synchronously hydrated")
	}
	var started map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	close(gate)
	if job := waitReportJob(t, d, started["job_id"]); job.Status != "done" {
		t.Fatalf("job=%+v", job)
	}
	if !quote.Load() {
		t.Fatal("async job omitted closed-session quote")
	}
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if d.insights.ringReads != 1 {
		t.Fatalf("lazy reads=%d", d.insights.ringReads)
	}
}

func TestInsightsHydrationShutdownAndAsyncEvidenceLimit(t *testing.T) {
	t.Run("closed coordinator", func(t *testing.T) {
		d := &Daemon{insights: watermarkHost()}
		h := d.insights
		h.start = make(chan struct{})
		h.hydrate = make(chan *insightsHydrationRequest)
		h.done = make(chan struct{})
		close(h.stop)
		if err := d.hydrateInsightsEvidence(context.Background(), InsightsOverview{}); err == nil {
			t.Fatal("shutdown did not release waiter")
		}
	})
	t.Run("async evidence limit", func(t *testing.T) {
		d, _, roots := seedEditorialHost(t)
		// Oversized retained evidence is accepted as a job, then rejected before
		// invoking the model or writing a report.
		d.insights.evidenceMu.Lock()
		for key, ev := range d.insights.evidence {
			ev.evidence.Quote = strings.Repeat("x", insightsEvidencePackBytes)
			d.insights.evidence[key] = ev
		}
		d.insights.evidenceMu.Unlock()
		_ = roots
		var calls atomic.Int64
		d.director.pool = fakeCompanionPool{exec: func(context.Context, CompanionEphemeralRequest) (string, error) { calls.Add(1); return "", nil }}
		response := reportRequest(t, d, "POST", "/api/insights/jobs", `{"llm":true,"harness":"codex"}`)
		if response.Code != 202 {
			t.Fatalf("expected async admission: %d %s", response.Code, response.Body.String())
		}
		var started map[string]string
		_ = json.Unmarshal(response.Body.Bytes(), &started)
		job := waitReportJob(t, d, started["job_id"])
		if job.Status != "failed" || !strings.Contains(job.Reason, "evidence_limit") || calls.Load() != 0 {
			t.Fatalf("job=%+v calls=%d", job, calls.Load())
		}
	})
}
