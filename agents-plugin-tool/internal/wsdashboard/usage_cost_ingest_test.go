package wsdashboard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func usageCostStoreFixture(t *testing.T, opts wsmeta.Options) (*planUsageStore, *wsmeta.Store, *atomic.Int64) {
	t.Helper()
	opts.CheckpointIdle = -1
	meta, err := wsmeta.Open(t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = meta.Close() })
	if _, err := meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	clock := &atomic.Int64{}
	clock.Store(time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli())
	s := newPlanUsageStoreBase(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.meta = meta
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	s.tokenFlushDebounce = time.Hour
	t.Cleanup(func() { s.close(context.Background()) })
	return s, meta, clock
}

func usageCostReopenMeta(t *testing.T, dir string, opts wsmeta.Options) *wsmeta.Store {
	t.Helper()
	opts.CheckpointIdle = -1
	meta, err := wsmeta.Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = meta.Close() })
	if _, err := meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	return meta
}

func usageCostPiDelta(event, reply, kind string, at, in, out int64, usd float64, provider bool) HarnessTokenUsageDelta {
	d := HarnessTokenUsageDelta{
		Provider: "openrouter", EventKind: kind, ProjectRoot: "/proj/p",
		AtMs: at, Harness: "pi-rpc", AccountKey: "acct", Model: "openrouter/model",
		Input: in, Output: out, Turns: 1, SourceEventTokenUsage: true, EventID: event, ReplyID: reply,
		Cost: wsmeta.ReportedCost{Total: usageCostF(usd), TotalFromProvider: usageCostB(provider)},
	}
	if reply != "" {
		d.RootReplyID, d.AgentID = reply, reply
	}
	return d
}

func usageCostAttributionSources(attr wsmeta.CostAttribution) usageCostSources {
	var out usageCostSources
	out.addAttribution(attr)
	return out
}

func usageCostDailySum(rows []wsmeta.HarnessTokenUsageDaily) tokenMatrixTotals {
	var out tokenMatrixTotals
	for _, row := range rows {
		s := usageCostAttributionSources(row.Attribution)
		out.CostSources.ProviderActual.add(s.ProviderActual)
		out.CostSources.PiEstimate.add(s.PiEstimate)
		out.Input += row.InputTokens
		out.Output += row.OutputTokens
		out.CacheRead += row.CacheReadTokens
		out.CacheWrite += row.CacheWriteTokens
		out.Turns += row.Turns
	}
	return out
}

func TestUsageCostIngestPiAdmissionIdentityDedupeReplayAndRestart(t *testing.T) {
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	ctx := context.Background()
	now, at := clock.Load(), clock.Load()-1000
	msg := usageCostPiDelta("evt-msg", "root", "message", at, 100, 40, 0.75, true)
	msg.CacheRead, msg.CacheWrite = 10, 5
	compact := usageCostPiDelta("evt-compact", "root", "compaction", at, 20, 10, 0.10, false)
	zero := usageCostPiDelta("evt-zero", "root", "message", at, 0, 0, 0, true)
	anon := usageCostPiDelta("", "", "", at, 7, 3, 0.05, false)
	noID := usageCostPiDelta("", "root", "message", at, 99, 1, 9, true)
	noTS := usageCostPiDelta("evt-no-ts", "root", "message", 0, 77, 1, 7, true)
	for _, d := range []HarnessTokenUsageDelta{msg, msg, compact, compact, zero, zero, anon, noID, noID, noTS} {
		s.recordTokenUsage(d)
	}
	want := tokenMatrixTotals{
		CostSources: usageCostSources{
			ProviderActual: usageCostSource{USD: 0.75, Tokens: 155, Events: 2},
			PiEstimate:     usageCostSource{USD: 0.15, Tokens: 40, Events: 2},
		},
		PricedUSD: 0.90, PricedTokens: 195,
		Input: 127, Output: 53, CacheRead: 10, CacheWrite: 5, Turns: 4,
	}
	check := func(label string, store *planUsageStore) {
		t.Helper()
		view := store.tokenMatrixView(nil, now)
		if view == nil {
			t.Fatalf("%s: missing token matrix", label)
		}
		assertUsageCostTotals(t, label+" global", view.Harnesses["pi-rpc"].Totals35d, want)
		daily := store.HarnessTokenUsageDaily(0)
		if len(daily) != 1 {
			t.Fatalf("%s: daily rows = %+v", label, daily)
		}
		if got := usageCostDailySum(daily); got.Input != want.Input || got.Output != want.Output ||
			got.CacheRead != want.CacheRead || got.CacheWrite != want.CacheWrite || got.Turns != want.Turns ||
			!usageCostShareEqual(got.CostSources.ProviderActual, want.CostSources.ProviderActual) ||
			!usageCostShareEqual(got.CostSources.PiEstimate, want.CostSources.PiEstimate) {
			t.Fatalf("%s: daily sum = %+v, want %+v", label, got, want)
		}
	}
	check("pending", s)
	s.mu.Lock()
	var anonPending bool
	for id := range s.costPending {
		if strings.HasPrefix(id, "anon:") {
			anonPending = true
		}
	}
	s.mu.Unlock()
	if !anonPending {
		t.Fatal("anonymous token-only compatibility did not receive an anon ID")
	}
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	check("flushed", s)
	storedDaily, err := meta.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil || len(storedDaily) != 1 {
		t.Fatalf("stored daily = %+v, %v", storedDaily, err)
	}
	if got := usageCostDailySum(storedDaily); got.Turns != want.Turns ||
		!usageCostShareEqual(got.CostSources.ProviderActual, want.CostSources.ProviderActual) ||
		!usageCostShareEqual(got.CostSources.PiEstimate, want.CostSources.PiEstimate) {
		t.Fatalf("stored daily attribution = %+v", got)
	}
	buckets, err := meta.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(buckets) != 1 {
		t.Fatalf("stored buckets = %+v, %v", buckets, err)
	}
	if got := usageCostAttributionSources(buckets[0].Attribution); !usageCostShareEqual(got.ProviderActual, want.CostSources.ProviderActual) ||
		!usageCostShareEqual(got.PiEstimate, want.CostSources.PiEstimate) {
		t.Fatalf("stored bucket attribution = %+v", got)
	}
	turns, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"root"}})
	if err != nil || len(turns) != 3 {
		t.Fatalf("stored root turns = %+v, %v", turns, err)
	}
	byID := map[string]wsmeta.SessionTokenUsageTurn{}
	for _, turn := range turns {
		byID[turn.EventID] = turn
		if turn.TsMs != at || turn.ReplyID != "root" || turn.Harness != "pi-rpc" || turn.Model != "openrouter/model" {
			t.Fatalf("turn identity/time drifted: %+v", turn)
		}
	}
	if m := byID["evt-msg"]; m.InputTokens != 100 || m.OutputTokens != 40 || m.CacheReadTokens != 10 || m.CacheWriteTokens != 5 ||
		!usageCostShareEqual(usageCostAttributionSources(m.Attribution).ProviderActual, usageCostSource{USD: 0.75, Tokens: 155, Events: 1}) {
		t.Fatalf("message turn = %+v", m)
	}
	if c := byID["evt-compact"]; c.InputTokens != 20 || c.OutputTokens != 10 || c.Turns != 1 ||
		!usageCostShareEqual(usageCostAttributionSources(c.Attribution).PiEstimate, usageCostSource{USD: 0.10, Tokens: 30, Events: 1}) {
		t.Fatalf("compaction turn = %+v", c)
	}
	if z := byID["evt-zero"]; z.InputTokens+z.OutputTokens+z.CacheReadTokens+z.CacheWriteTokens != 0 || z.Turns != 1 ||
		z.Attribution.ProviderActual.USD != 0 || z.Attribution.ProviderActual.Events != 1 {
		t.Fatalf("explicit-zero turn = %+v", z)
	}
	for _, id := range []string{"evt-msg", "evt-compact", "evt-zero"} {
		if seen, err := meta.HarnessCostSeen(ctx, id); err != nil || !seen {
			t.Fatalf("seen(%s) = %v, %v", id, seen, err)
		}
	}
	if seen, err := meta.HarnessCostSeen(ctx, "evt-no-ts"); err != nil || seen {
		t.Fatalf("missing-timestamp event was admitted: %v, %v", seen, err)
	}

	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	meta2 := usageCostReopenMeta(t, meta.Dir(), wsmeta.Options{})
	snap, err := meta2.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := newPlanUsageStoreFromMeta(meta.Dir(), t.TempDir(), func(string) string { return "" }, meta2, snap,
		planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	s2.tokenFlushDebounce = time.Hour
	t.Cleanup(func() { s2.close(ctx) })
	check("restarted", s2)
	rootWant := tokenMatrixTotals{
		CostSources: usageCostSources{
			ProviderActual: usageCostSource{USD: 0.75, Tokens: 155, Events: 2},
			PiEstimate:     usageCostSource{USD: 0.10, Tokens: 30, Events: 1},
		},
		PricedUSD: 0.85, PricedTokens: 185,
		Input: 120, Output: 50, CacheRead: 10, CacheWrite: 5, Turns: 3,
	}
	warm := warmSessionUsageForTest(t, s2, "root")
	assertUsageCostTotals(t, "restarted warm cumulative", warm.Cumulative, rootWant)
	for _, d := range []HarnessTokenUsageDelta{msg, compact, zero, noID, noTS} {
		s2.recordTokenUsage(d)
	}
	check("replayed-restarted", s2)
}

func TestUsageCostIngestDeferredLookupFaultRetryAndReplay(t *testing.T) {
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	ctx := context.Background()
	now, at := clock.Load(), clock.Load()-1000
	rootX := normalizeUsageProjectRoot("/proj/x")
	rootA := normalizeUsageProjectRoot("/proj/a")
	workspaceX := normalizeUsageProjectRoot("/workspace/x")
	workspaceA := normalizeUsageProjectRoot("/workspace/a")
	s.resolveUsageWorkspace = func(root string) string {
		switch root {
		case rootX:
			return workspaceX
		case rootA:
			return workspaceA
		}
		return ""
	}
	x := usageCostPiDelta("evt-x", "root", "message", at, 100, 20, 1.0, true)
	x.Model, x.ProjectRoot = "gpt-5.4", rootX
	a := usageCostPiDelta("evt-a", "root", "message", at, 0, 0, 0, true)
	a.Model, a.ProjectRoot = "openrouter/cost-only", rootA
	xWant := tokenMatrixTotals{
		CostSources: usageCostSources{ProviderActual: usageCostSource{USD: 1, Tokens: 120, Events: 1}},
		PricedUSD:   1, PricedTokens: 120,
		Input: 100, Output: 20, Turns: 1,
	}
	wantBoth := tokenMatrixTotals{
		CostSources: usageCostSources{ProviderActual: usageCostSource{USD: 1, Tokens: 120, Events: 2}},
		PricedUSD:   1, PricedTokens: 120,
		Input: 100, Output: 20, Turns: 2,
	}
	s.recordTokenUsage(x)
	assertUsageCostTotals(t, "verified pending", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, xWant)
	dir := meta.Dir()
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	s.recordTokenUsage(a)
	s.recordTokenUsage(a)
	s.recordTokenUsage(x)
	assertUsageCostTotals(t, "lookup-deferred", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, xWant)
	s.mu.Lock()
	deferredA := s.costPending["evt-a"].deferred
	pendingCount := len(s.costPending)
	s.mu.Unlock()
	if !deferredA || pendingCount != 2 {
		t.Fatalf("deferred pending = %+v", s.costPending)
	}
	var reject atomic.Bool
	reject.Store(true)
	rejectErr := errors.New("fixture before-commit reject")
	meta2 := usageCostReopenMeta(t, dir, wsmeta.Options{Fault: func(stage string) error {
		if stage == "before-commit" && reject.Load() {
			return rejectErr
		}
		return nil
	}})
	s.mu.Lock()
	s.meta = meta2
	s.mu.Unlock()
	if err := s.flushTokenUsage(ctx); !errors.Is(err, rejectErr) {
		t.Fatalf("rejected flush = %v, want %v", err, rejectErr)
	}
	assertUsageCostTotals(t, "rejected flush keeps pending", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, xWant)
	if rows, err := meta2.LoadHarnessTokenUsageDaily(ctx, 0); err != nil || len(rows) != 0 {
		t.Fatalf("rejected flush stored daily = %+v, %v", rows, err)
	}
	if rows, err := meta2.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"root"}}); err != nil || len(rows) != 0 {
		t.Fatalf("rejected flush stored turns = %+v, %v", rows, err)
	}
	s.recordTokenUsage(x)
	s.recordTokenUsage(a)
	s.mu.Lock()
	pendingAfterReplay := len(s.costPending)
	s.mu.Unlock()
	if pendingAfterReplay != 2 {
		t.Fatalf("pending replay duplicated entries: %d", pendingAfterReplay)
	}
	assertUsageCostTotals(t, "replayed pending", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, xWant)
	reject.Store(false)
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	assertUsageCostTotals(t, "committed", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantBoth)
	storedDaily, err := meta2.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil || len(storedDaily) != 2 {
		t.Fatalf("stored daily = %+v, %v", storedDaily, err)
	}
	if got := usageCostDailySum(storedDaily); got.Turns != wantBoth.Turns || got.Input != wantBoth.Input ||
		!usageCostShareEqual(got.CostSources.ProviderActual, wantBoth.CostSources.ProviderActual) {
		t.Fatalf("stored daily sum = %+v", got)
	}
	var costOnlyDaily bool
	for _, row := range storedDaily {
		if row.Model == "openrouter/cost-only" && row.ProjectRoot == rootA && row.Turns == 1 &&
			row.InputTokens+row.OutputTokens+row.CacheReadTokens+row.CacheWriteTokens == 0 &&
			row.Attribution.ProviderActual.Events == 1 && row.Attribution.ProviderActual.USD == 0 {
			costOnlyDaily = true
		}
	}
	if !costOnlyDaily {
		t.Fatalf("cost-only daily row lost: %+v", storedDaily)
	}
	turns, err := meta2.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"root"}})
	if err != nil || len(turns) != 2 {
		t.Fatalf("stored turns = %+v, %v", turns, err)
	}
	for _, turn := range turns {
		if turn.TsMs != at {
			t.Fatalf("turn original timestamp lost: %+v", turn)
		}
	}
	wantMappings := map[string]string{rootX: workspaceX, rootA: workspaceA}
	ramMappings := s.UsageProjectWorkspaces()
	if len(ramMappings) != 2 {
		t.Fatalf("RAM workspace mappings = %+v", ramMappings)
	}
	for _, row := range ramMappings {
		if wantMappings[row.ProjectRoot] != row.Workspace {
			t.Fatalf("RAM workspace mapping = %+v", row)
		}
	}
	storedMappings, err := meta2.LoadUsageProjectWorkspaces(ctx)
	if err != nil || len(storedMappings) != 2 {
		t.Fatalf("stored workspace mappings = %+v, %v", storedMappings, err)
	}
	for _, row := range storedMappings {
		if wantMappings[row.ProjectRoot] != row.Workspace {
			t.Fatalf("stored workspace mapping = %+v", row)
		}
	}
	warm := warmSessionUsageForTest(t, s, "root")
	assertUsageCostTotals(t, "warm cost-only", warm.Cumulative, wantBoth)
	s.recordTokenUsage(x)
	s.recordTokenUsage(a)
	assertUsageCostTotals(t, "replayed after commit", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantBoth)
}

func TestUsageCostIngestInFlightEvictionConcurrentFlushAndRetry(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	var armed atomic.Bool
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{
		Observe: func(stage string) {
			if stage == "before-commit" && armed.Load() {
				enteredOnce.Do(func() { close(entered) })
			}
		},
		Fault: func(stage string) error {
			if stage == "before-commit" && armed.Load() {
				<-release
			}
			return nil
		},
	})
	ctx := context.Background()
	now, at := clock.Load(), clock.Load()-1000
	var replayDone chan struct{}
	var flushDone chan struct{}
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		if replayDone != nil {
			<-replayDone
		}
		if flushDone != nil {
			<-flushDone
		}
	})
	target := usageCostPiDelta("evt-flight", "flight", "message", at, 60, 20, 0.4, true)
	target.Model = "openrouter/flight-model"
	s.recordTokenUsage(target)
	armed.Store(true)
	flushDone = make(chan struct{})
	var flushErr error
	go func() {
		flushErr = s.flushTokenUsage(ctx)
		close(flushDone)
	}()
	wstestutil.WaitSignal(t, "flush entered transaction", entered)
	for i := 0; i < sessionUsageRecentCap; i++ {
		s.recordTokenUsage(HarnessTokenUsageDelta{
			ReplyID: "filler", EventID: fmt.Sprintf("fill-%d", i), AtMs: at,
			Harness: "claude", Model: "gpt-5.4", Input: 1,
		})
	}
	s.mu.Lock()
	evicted := !s.sessionUsage.hasRecent("evt-flight")
	inFlight := len(s.costInFlight) == 1
	s.mu.Unlock()
	if !evicted || !inFlight {
		t.Fatalf("eviction/in-flight precondition failed: evicted=%v inFlight=%v", evicted, inFlight)
	}
	replayDone = make(chan struct{})
	go func() {
		s.recordTokenUsage(target)
		close(replayDone)
	}()
	wstestutil.WaitSignal(t, "in-flight duplicate rejected", replayDone)
	s.mu.Lock()
	_, pendingTarget := s.costPending["evt-flight"]
	_, reservedTarget := s.costReserved["evt-flight"]
	_, inFlightTarget := s.costInFlight["evt-flight"]
	s.mu.Unlock()
	if pendingTarget || reservedTarget || !inFlightTarget {
		t.Fatalf("in-flight replay crossed admission: pending=%v reserved=%v inFlight=%v",
			pendingTarget, reservedTarget, inFlightTarget)
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "flush committed", flushDone)
	if flushErr != nil {
		t.Fatal(flushErr)
	}
	wantTarget := tokenMatrixTotals{
		CostSources: usageCostSources{ProviderActual: usageCostSource{USD: 0.4, Tokens: 80, Events: 1}},
		PricedUSD:   0.4, PricedTokens: 80,
		Input: 60, Output: 20, Turns: 1,
	}
	view := s.tokenMatrixView(nil, now)
	assertUsageCostTotals(t, "in-flight flush once", view.Harnesses["pi-rpc"].Totals35d, wantTarget)
	storedDaily, err := meta.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil || len(storedDaily) != 1 {
		t.Fatalf("stored daily after in-flight flush = %+v, %v", storedDaily, err)
	}
	if storedDaily[0].Model != "openrouter/flight-model" || storedDaily[0].Attribution.ProviderActual.Events != 1 ||
		storedDaily[0].Attribution.ProviderActual.Input != 60 || storedDaily[0].Attribution.ProviderActual.Output != 20 {
		t.Fatalf("stored target daily = %+v", storedDaily[0])
	}
	var conc sync.WaitGroup
	errs := make(chan error, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		conc.Add(1)
		go func() {
			defer conc.Done()
			<-start
			errs <- s.flushTokenUsage(ctx)
		}()
	}
	close(start)
	flushJoined := make(chan struct{})
	go func() {
		conc.Wait()
		close(flushJoined)
	}()
	wstestutil.WaitSignal(t, "concurrent flushes joined", flushJoined)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	view = s.tokenMatrixView(nil, now)
	if got := view.Harnesses["claude"].Totals35d; got.Input != int64(sessionUsageRecentCap) || got.Turns != int64(sessionUsageRecentCap) {
		t.Fatalf("concurrent flush duplicated filler usage: %+v", got)
	}
	storedDaily, err = meta.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var fillerStored bool
	for _, row := range storedDaily {
		if row.Harness == "claude" && row.Model == "gpt-5.4" {
			fillerStored = row.InputTokens == int64(sessionUsageRecentCap) && row.Turns == int64(sessionUsageRecentCap)
		}
	}
	if !fillerStored {
		t.Fatalf("concurrent flush stored filler daily = %+v", storedDaily)
	}
	turns, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"filler"}})
	if err != nil || len(turns) != sessionUsageRecentCap {
		t.Fatalf("concurrent flush session turns = %d, %v", len(turns), err)
	}
}

func TestUsageCostIngestLateExpiredPruningRestartAndReplay(t *testing.T) {
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	ctx := context.Background()
	now := clock.Load()
	atRecent := now - 1000
	atLate := now - 40*wsmeta.UsageDayMs
	atExpired := now - 200*wsmeta.UsageDayMs
	daily := func(event string, at, in, out int64, usd float64) HarnessTokenUsageDelta {
		d := usageCostPiDelta(event, "root", "message", at, in, out, usd, true)
		d.Model, d.ProjectRoot = "gpt-5.4", "/proj/p"
		return d
	}
	recent := daily("evt-recent", atRecent, 10, 5, 1)
	late := daily("evt-late", atLate, 30, 15, 2)
	expired := daily("evt-expired", atExpired, 40, 20, 4)
	s.recordTokenUsage(recent)
	s.recordTokenUsage(late)
	s.recordTokenUsage(expired)
	wantRecent := tokenMatrixTotals{
		CostSources: usageCostSources{ProviderActual: usageCostSource{USD: 1, Tokens: 15, Events: 1}},
		PricedUSD:   1, PricedTokens: 15,
		Input: 10, Output: 5, Turns: 1,
	}
	assertUsageCostTotals(t, "late pending 35d", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantRecent)
	pendingDaily := s.HarnessTokenUsageDaily(0)
	if got := usageCostDailySum(pendingDaily); len(pendingDaily) != 2 || got.Turns != 2 ||
		got.CostSources.ProviderActual.USD != 3 || got.CostSources.ProviderActual.Events != 2 {
		t.Fatalf("late pending daily = %+v sum=%+v", pendingDaily, got)
	}
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if got := usageCostDailySum(mustLoadUsageCostDaily(t, meta, ctx, 0)); got.Input != 40 || got.Output != 20 ||
		got.CostSources.ProviderActual.USD != 3 || got.CostSources.ProviderActual.Events != 2 {
		t.Fatalf("stored late daily = %+v", got)
	}
	if buckets, err := meta.LoadHarnessTokenUsage(ctx, 0); err != nil || len(buckets) != 1 || buckets[0].InputTokens != 10 {
		t.Fatalf("35d buckets = %+v, %v", buckets, err)
	}
	turns, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"root"}})
	if err != nil || len(turns) != 2 {
		t.Fatalf("late session turns = %+v, %v", turns, err)
	}
	carryID := wsmeta.SessionTokenUsageCarryEventID("root", "pi-rpc", "acct", "gpt-5.4")
	var carry, detail wsmeta.SessionTokenUsageTurn
	for _, turn := range turns {
		if turn.EventID == carryID {
			carry = turn
		} else if turn.EventID == "evt-recent" {
			detail = turn
		}
	}
	if carry.TsMs != atLate || carry.InputTokens != 30 || carry.OutputTokens != 15 ||
		carry.Attribution.ProviderActual.USD != 2 || carry.Attribution.ProviderActual.Events != 1 {
		t.Fatalf("late carry row = %+v", carry)
	}
	if detail.TsMs != atRecent || detail.InputTokens != 10 || detail.Attribution.ProviderActual.USD != 1 {
		t.Fatalf("recent detail row = %+v", detail)
	}

	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	meta2 := usageCostReopenMeta(t, meta.Dir(), wsmeta.Options{})
	s2, err := newPlanUsageStoreFromMeta(meta.Dir(), t.TempDir(), func(string) string { return "" }, meta2,
		mustLoadUsageCostSnapshot(t, meta2, ctx), planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	s2.tokenFlushDebounce = time.Hour
	t.Cleanup(func() { s2.close(ctx) })
	assertUsageCostTotals(t, "restarted late 35d", s2.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantRecent)
	if got := usageCostDailySum(mustLoadUsageCostDaily(t, meta2, ctx, 0)); got.Input != 40 || got.CostSources.ProviderActual.Events != 2 {
		t.Fatalf("restarted late daily = %+v", got)
	}
	warm := warmSessionUsageForTest(t, s2, "root")
	wantAll := tokenMatrixTotals{
		CostSources: usageCostSources{ProviderActual: usageCostSource{USD: 3, Tokens: 60, Events: 2}},
		PricedUSD:   3, PricedTokens: 60,
		Input: 40, Output: 20, Turns: 2,
	}
	assertUsageCostTotals(t, "restarted warm all-time carry", warm.Cumulative, wantAll)
	assertUsageCostTotals(t, "restarted warm rolling", warm.Rolling5h, wantRecent)
	s2.recordTokenUsage(recent)
	s2.recordTokenUsage(late)
	assertUsageCostTotals(t, "replay before prune", s2.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantRecent)

	newNow := now + 200*wsmeta.UsageDayMs
	clock.Store(newNow)
	s2.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	fresh := daily("evt-fresh", newNow-1000, 5, 2, 0.2)
	s2.recordTokenUsage(fresh)
	if err := s2.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	storedDaily := mustLoadUsageCostDaily(t, meta2, ctx, 0)
	if len(storedDaily) != 1 || storedDaily[0].InputTokens != 5 || storedDaily[0].UpdatedAt != newNow-1000 {
		t.Fatalf("pruned daily = %+v", storedDaily)
	}
	if buckets, err := meta2.LoadHarnessTokenUsage(ctx, 0); err != nil || len(buckets) != 1 || buckets[0].InputTokens != 5 {
		t.Fatalf("pruned buckets = %+v, %v", buckets, err)
	}
	turns, err = meta2.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"root"}})
	if err != nil {
		t.Fatal(err)
	}
	var carryCount, freshCount int
	for _, turn := range turns {
		if turn.EventID == carryID {
			carryCount++
			if turn.InputTokens != 40 || turn.OutputTokens != 20 || turn.Turns != 2 ||
				turn.Attribution.ProviderActual.USD != 3 || turn.Attribution.ProviderActual.Events != 2 {
				t.Fatalf("pruned carry row = %+v", turn)
			}
		}
		if !turn.IsCarry() {
			freshCount++
			if turn.EventID != "evt-fresh" || turn.TsMs != newNow-1000 || turn.InputTokens != 5 {
				t.Fatalf("pruned detail turn = %+v", turn)
			}
		}
	}
	if carryCount != 1 || freshCount != 1 {
		t.Fatalf("pruned session rows = %+v", turns)
	}
	s2.recordTokenUsage(recent)
	s2.recordTokenUsage(late)
	s2.recordTokenUsage(daily("evt-expired", atExpired, 40, 20, 4))
	if got := mustLoadUsageCostDaily(t, meta2, ctx, 0); len(got) != 1 || got[0].InputTokens != 5 {
		t.Fatalf("expired replay changed daily = %+v", got)
	}
	if got := usageCostDailySum(mustLoadUsageCostDaily(t, meta2, ctx, 0)); got.CostSources.ProviderActual.USD != 0.2 {
		t.Fatalf("expired replay changed cost = %+v", got)
	}

	s2.close(ctx)
	if err := meta2.Close(); err != nil {
		t.Fatal(err)
	}
	meta3 := usageCostReopenMeta(t, meta.Dir(), wsmeta.Options{})
	s3, err := newPlanUsageStoreFromMeta(meta.Dir(), t.TempDir(), func(string) string { return "" }, meta3,
		mustLoadUsageCostSnapshot(t, meta3, ctx), planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(newNow) }})
	if err != nil {
		t.Fatal(err)
	}
	s3.tokenFlushDebounce = time.Hour
	t.Cleanup(func() { s3.close(ctx) })
	wantFresh := tokenMatrixTotals{
		CostSources: usageCostSources{ProviderActual: usageCostSource{USD: 0.2, Tokens: 7, Events: 1}},
		PricedUSD:   0.2, PricedTokens: 7,
		Input: 5, Output: 2, Turns: 1,
	}
	assertUsageCostTotals(t, "post-prune restart 35d", s3.tokenMatrixView(nil, newNow).Harnesses["pi-rpc"].Totals35d, wantFresh)
	if got := usageCostDailySum(mustLoadUsageCostDaily(t, meta3, ctx, 0)); len(mustLoadUsageCostDaily(t, meta3, ctx, 0)) != 1 || got.CostSources.ProviderActual.USD != 0.2 {
		t.Fatalf("post-prune restart daily = %+v", got)
	}
	s3.recordTokenUsage(recent)
	s3.recordTokenUsage(late)
	assertUsageCostTotals(t, "post-prune restart replay", s3.tokenMatrixView(nil, newNow).Harnesses["pi-rpc"].Totals35d, wantFresh)
}

func TestUsageCostIngestSourceBitNonPiAndAliases(t *testing.T) {
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	ctx := context.Background()
	now, at := clock.Load(), clock.Load()-1000

	nonPi := usageCostPiDelta("evt-custom", "custom-reply", "message", at, 100, 20, 0.5, true)
	nonPi.Harness, nonPi.Model = "custom-source", "custom/model"
	s.recordTokenUsage(nonPi)
	s.recordTokenUsage(nonPi)
	wantNonPi := tokenMatrixTotals{
		CostSources: usageCostSources{ProviderActual: usageCostSource{USD: 0.5, Tokens: 120, Events: 1}},
		PricedUSD:   0.5, PricedTokens: 120, Input: 100, Output: 20, Turns: 1,
	}
	assertUsageCostTotals(t, "non-pi pending", s.tokenMatrixView(nil, now).Harnesses["custom-source"].Totals35d, wantNonPi)

	aliasPi := usageCostPiDelta("evt-alias-pi", "alias-root", "message", at, 10, 5, 0.25, true)
	aliasPi.Harness = " pi "
	aliasPirpc := usageCostPiDelta("evt-alias-pirpc", "alias-root", "compaction", at, 7, 3, 0.10, false)
	aliasPirpc.Harness = "PIRPC"
	s.recordTokenUsage(aliasPi)
	s.recordTokenUsage(aliasPirpc)
	wantAlias := tokenMatrixTotals{
		CostSources: usageCostSources{
			ProviderActual: usageCostSource{USD: 0.25, Tokens: 15, Events: 1},
			PiEstimate:     usageCostSource{USD: 0.10, Tokens: 10, Events: 1},
		},
		PricedUSD: 0.35, PricedTokens: 25, Input: 17, Output: 8, Turns: 2,
	}
	view := s.tokenMatrixView(nil, now)
	assertUsageCostTotals(t, "pi alias normalized", view.Harnesses["pi-rpc"].Totals35d, wantAlias)
	if _, ok := view.Harnesses["pi"]; ok {
		t.Fatal("alias harness pi leaked into token matrix")
	}
	if _, ok := view.Harnesses["pirpc"]; ok {
		t.Fatal("alias harness pirpc leaked into token matrix")
	}

	checkPersisted := func(label string) {
		t.Helper()
		daily := mustLoadUsageCostDaily(t, meta, ctx, 0)
		var customDaily, piDaily []wsmeta.HarnessTokenUsageDaily
		for _, row := range daily {
			if row.Harness == "pi" || row.Harness == "pirpc" {
				t.Fatalf("%s: alias harness persisted in daily row %+v", label, row)
			}
			switch row.Harness {
			case "custom-source":
				customDaily = append(customDaily, row)
			case "pi-rpc":
				piDaily = append(piDaily, row)
			}
		}
		checkDaily := func(label string, rows []wsmeta.HarnessTokenUsageDaily, want tokenMatrixTotals) {
			t.Helper()
			got := usageCostDailySum(rows)
			if got.Input != want.Input || got.Output != want.Output || got.CacheRead != want.CacheRead ||
				got.CacheWrite != want.CacheWrite || got.Turns != want.Turns ||
				!usageCostShareEqual(got.CostSources.ProviderActual, want.CostSources.ProviderActual) ||
				!usageCostShareEqual(got.CostSources.PiEstimate, want.CostSources.PiEstimate) {
				t.Fatalf("%s: daily = %+v, want tokens/turns/sources %+v", label, got, want)
			}
		}
		checkDaily(label+" custom daily", customDaily, wantNonPi)
		checkDaily(label+" pi daily", piDaily, wantAlias)

		buckets, err := meta.LoadHarnessTokenUsage(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		var customIn, piIn int64
		for _, b := range buckets {
			if b.Harness == "pi" || b.Harness == "pirpc" {
				t.Fatalf("%s: alias harness persisted in bucket %+v", label, b)
			}
			switch b.Harness {
			case "custom-source":
				customIn += b.InputTokens
			case "pi-rpc":
				piIn += b.InputTokens
			}
		}
		if customIn != 100 || piIn != 17 {
			t.Fatalf("%s: bucket inputs custom=%d pi=%d", label, customIn, piIn)
		}
		turns, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"custom-reply", "alias-root"}})
		if err != nil || len(turns) != 3 {
			t.Fatalf("%s: stored turns = %+v, %v", label, turns, err)
		}
		for _, turn := range turns {
			if turn.Harness == "pi" || turn.Harness == "pirpc" {
				t.Fatalf("%s: alias harness persisted in turn %+v", label, turn)
			}
		}
	}
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	checkPersisted("flushed")

	s.recordTokenUsage(nonPi)
	s.recordTokenUsage(aliasPi)
	s.recordTokenUsage(aliasPirpc)
	view = s.tokenMatrixView(nil, now)
	assertUsageCostTotals(t, "replayed non-pi", view.Harnesses["custom-source"].Totals35d, wantNonPi)
	assertUsageCostTotals(t, "replayed pi aliases", view.Harnesses["pi-rpc"].Totals35d, wantAlias)
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	checkPersisted("replayed")
}

func TestUsageCostIngestSourceBitFalseRoutesAggregate(t *testing.T) {
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	ctx := context.Background()
	now, at := clock.Load(), clock.Load()-1000
	costOnly := usageCostPiDelta("evt-false-cost-only", "reply", "message", at, 0, 0, 5, true)
	costOnly.Harness, costOnly.SourceEventTokenUsage, costOnly.Turns = "pi-rpc", false, 0
	s.recordTokenUsage(costOnly)
	agg := usageCostPiDelta("evt-false-agg", "reply", "message", at, 40, 10, 2, true)
	agg.Harness, agg.Model, agg.SourceEventTokenUsage = "pi", "unlisted-model-xyz", false
	s.recordTokenUsage(agg)
	want := tokenMatrixTotals{
		UnpricedTokens: 50, UnmatchedModelRows: 1, Input: 40, Output: 10, Turns: 1,
	}
	assertUsageCostTotals(t, "false source bit aggregate", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, want)
	s.mu.Lock()
	pending := len(s.costPending)
	s.mu.Unlock()
	if pending != 0 {
		t.Fatalf("false source bit entered cost ledger: %d pending", pending)
	}
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	daily := mustLoadUsageCostDaily(t, meta, ctx, 0)
	if got := usageCostDailySum(daily); got.Input != 40 || got.Output != 10 || got.CostSources.hasReported() {
		t.Fatalf("false source bit daily = %+v", got)
	}
	turns, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"reply"}})
	if err != nil || len(turns) != 1 || turns[0].EventID != "evt-false-agg" || turns[0].Harness != "pi-rpc" ||
		usageCostAttributionSources(turns[0].Attribution).hasReported() {
		t.Fatalf("false source bit turns = %+v, %v", turns, err)
	}
}

func mustLoadUsageCostDaily(t *testing.T, meta *wsmeta.Store, ctx context.Context, since int64) []wsmeta.HarnessTokenUsageDaily {
	t.Helper()
	rows, err := meta.LoadHarnessTokenUsageDaily(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func mustLoadUsageCostSnapshot(t *testing.T, meta *wsmeta.Store, ctx context.Context) *wsmeta.Snapshot {
	t.Helper()
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

const (
	usageCostLateEventID = "evt-late-shutdown"
	usageCostLateUSD     = 2.5
)

func usageCostLateDelta(eventID string, at int64) HarnessTokenUsageDelta {
	return HarnessTokenUsageDelta{
		Werk:                  &wsmeta.WerkUsageDetail{Model: "openrouter/late-werk", ReasoningTokens: 7},
		Provider:              "openrouter",
		EventKind:             "werk_message",
		AtMs:                  at,
		Harness:               "werk",
		AccountKey:            "acct-late",
		ProjectRoot:           "/proj/late",
		Model:                 "openrouter/late-model",
		Input:                 120,
		Output:                30,
		CacheRead:             10,
		CacheWrite:            5,
		Turns:                 1,
		SourceEventTokenUsage: true,
		EventID:               eventID,
		ReplyID:               "late-reply",
		RootReplyID:           "late-reply",
		AgentID:               "late-reply",
		Cost: wsmeta.ReportedCost{
			Total:             usageCostF(usageCostLateUSD),
			TotalFromProvider: usageCostB(true),
		},
	}
}

func usageCostLateTotals() tokenMatrixTotals {
	return tokenMatrixTotals{
		CostSources: usageCostSources{
			ProviderActual: usageCostSource{USD: usageCostLateUSD, Tokens: 165, Events: 1},
		},
		PricedUSD:    usageCostLateUSD,
		PricedTokens: 165,
		Input:        120,
		Output:       30,
		CacheRead:    10,
		CacheWrite:   5,
		Turns:        1,
	}
}

func usageCostAggregateDelta(eventID, replyID string, at int64) HarnessTokenUsageDelta {
	return HarnessTokenUsageDelta{
		Provider:    "openrouter",
		EventKind:   "message",
		ProjectRoot: "/proj/agg",
		AtMs:        at,
		Harness:     "claude",
		AccountKey:  "acct-agg",
		Model:       "aggregate-model-xyz",
		Input:       40,
		Output:      10,
		CacheRead:   4,
		CacheWrite:  2,
		Turns:       1,
		EventID:     eventID,
		ReplyID:     replyID,
		RootReplyID: replyID,
		AgentID:     replyID,
	}
}

func usageCostLegacyWerkDelta(model string, at int64) WerkUsageDelta {
	return WerkUsageDelta{
		ProjectRoot:      "/proj/legacy",
		Provider:         "openrouter",
		AccountKey:       "acct-legacy",
		Model:            model,
		InputTokens:      200,
		OutputTokens:     50,
		CachedTokens:     20,
		CacheWriteTokens: 10,
		ReasoningTokens:  5,
		CostUSD:          0.75,
		At:               at,
	}
}

func usageCostCheck(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}

func usageCostNoErr(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func usageCostAssertExactOnce(t *testing.T, meta *wsmeta.Store, d HarnessTokenUsageDelta) {
	t.Helper()
	ctx := context.Background()
	snap := mustLoadUsageCostSnapshot(t, meta, ctx)
	usageCostCheck(t, len(snap.HarnessTokenUsageBuckets) == 1, "harness bucket rows = %d, want 1", len(snap.HarnessTokenUsageBuckets))
	usageCostCheck(t, len(snap.HarnessTokenUsageDaily) == 1, "harness daily rows = %d, want 1", len(snap.HarnessTokenUsageDaily))
	usageCostCheck(t, len(snap.WerkModelUsage) == 1, "werk lifetime rows = %d, want 1", len(snap.WerkModelUsage))
	usageCostCheck(t, len(snap.WerkModelUsageBuckets) == 1, "werk bucket rows = %d, want 1", len(snap.WerkModelUsageBuckets))
	usageCostCheck(t, len(snap.WerkModelUsageDaily) == 1, "werk daily rows = %d, want 1", len(snap.WerkModelUsageDaily))

	cost, root := *d.Cost.Total, normalizeUsageProjectRoot(d.ProjectRoot)
	attr := wsmeta.CostAttribution{
		ProviderActual: wsmeta.CostShare{
			USD:        cost,
			Events:     1,
			Input:      d.Input,
			Output:     d.Output,
			CacheRead:  d.CacheRead,
			CacheWrite: d.CacheWrite,
		},
	}
	bucket := wsmeta.HarnessTokenUsageBucket{
		Attribution:      attr,
		BucketStart:      wsmeta.FloorHarnessBucketStart(d.AtMs),
		Harness:          d.Harness,
		AccountKey:       d.AccountKey,
		Model:            d.Model,
		InputTokens:      d.Input,
		OutputTokens:     d.Output,
		CacheReadTokens:  d.CacheRead,
		CacheWriteTokens: d.CacheWrite,
		Turns:            d.Turns,
		UpdatedAt:        d.AtMs,
	}
	gotBucket, ok := snap.HarnessTokenUsageBuckets[bucket.Key()]
	usageCostCheck(t, ok, "missing harness bucket %+v", bucket.Key())
	usageCostCheck(t, gotBucket == bucket, "harness bucket = %+v, want %+v", gotBucket, bucket)

	daily := wsmeta.HarnessTokenUsageDaily{
		Attribution:      attr,
		DayStart:         wsmeta.FloorUTCDayStart(d.AtMs),
		Harness:          d.Harness,
		AccountKey:       d.AccountKey,
		Model:            d.Model,
		ProjectRoot:      root,
		InputTokens:      d.Input,
		OutputTokens:     d.Output,
		CacheReadTokens:  d.CacheRead,
		CacheWriteTokens: d.CacheWrite,
		Turns:            d.Turns,
		UpdatedAt:        d.AtMs,
	}
	gotDaily, ok := snap.HarnessTokenUsageDaily[daily.Key()]
	usageCostCheck(t, ok, "missing harness daily %+v", daily.Key())
	usageCostCheck(t, gotDaily == daily, "harness daily = %+v, want %+v", gotDaily, daily)

	turns, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{d.ReplyID}})
	usageCostNoErr(t, err, "load session turns")
	usageCostCheck(t, len(turns) == 1, "session turns = %d, want 1", len(turns))
	wantTurn := wsmeta.SessionTokenUsageTurn{
		Attribution:      attr,
		EventID:          d.EventID,
		TsMs:             d.AtMs,
		RootReplyID:      d.RootReplyID,
		ReplyID:          d.ReplyID,
		AgentID:          d.AgentID,
		ParentID:         d.ParentID,
		Harness:          d.Harness,
		AccountKey:       d.AccountKey,
		Model:            d.Model,
		InputTokens:      d.Input,
		OutputTokens:     d.Output,
		CacheReadTokens:  d.CacheRead,
		CacheWriteTokens: d.CacheWrite,
		Turns:            d.Turns,
	}
	usageCostCheck(t, turns[0] == wantTurn, "session turn = %+v, want %+v", turns[0], wantTurn)

	werkIn := d.Input + d.CacheRead
	werk := wsmeta.WerkModelUsage{
		Provider:         d.Provider,
		AccountKey:       d.AccountKey,
		Model:            d.Werk.Model,
		Requests:         1,
		InputTokens:      werkIn,
		OutputTokens:     d.Output,
		CachedTokens:     d.CacheRead,
		CacheWriteTokens: d.CacheWrite,
		ReasoningTokens:  d.Werk.ReasoningTokens,
		CostUSD:          cost,
		UpdatedAt:        d.AtMs,
	}
	gotWerk, ok := snap.WerkModelUsage[werk.Key()]
	usageCostCheck(t, ok, "missing werk lifetime %+v", werk.Key())
	usageCostCheck(t, gotWerk == werk, "werk lifetime = %+v, want %+v", gotWerk, werk)

	werkBucket := wsmeta.WerkModelUsageBucket{
		BucketStart:      wsmeta.FloorWerkBucketStart(d.AtMs),
		Provider:         d.Provider,
		AccountKey:       d.AccountKey,
		Model:            d.Werk.Model,
		Requests:         1,
		InputTokens:      werkIn,
		OutputTokens:     d.Output,
		CachedTokens:     d.CacheRead,
		CacheWriteTokens: d.CacheWrite,
		ReasoningTokens:  d.Werk.ReasoningTokens,
		CostUSD:          cost,
		UpdatedAt:        d.AtMs,
	}
	gotWerkBucket, ok := snap.WerkModelUsageBuckets[werkBucket.Key()]
	usageCostCheck(t, ok, "missing werk bucket %+v", werkBucket.Key())
	usageCostCheck(t, gotWerkBucket == werkBucket, "werk bucket = %+v, want %+v", gotWerkBucket, werkBucket)

	werkDaily := wsmeta.WerkModelUsageDaily{
		DayStart:         wsmeta.FloorUTCDayStart(d.AtMs),
		Provider:         d.Provider,
		AccountKey:       d.AccountKey,
		Model:            d.Werk.Model,
		ProjectRoot:      root,
		Requests:         1,
		InputTokens:      werkIn,
		OutputTokens:     d.Output,
		CachedTokens:     d.CacheRead,
		CacheWriteTokens: d.CacheWrite,
		ReasoningTokens:  d.Werk.ReasoningTokens,
		CostUSD:          cost,
		UpdatedAt:        d.AtMs,
	}
	gotWerkDaily, ok := snap.WerkModelUsageDaily[werkDaily.Key()]
	usageCostCheck(t, ok, "missing werk daily %+v", werkDaily.Key())
	usageCostCheck(t, gotWerkDaily == werkDaily, "werk daily = %+v, want %+v", gotWerkDaily, werkDaily)
}

func usageCostAssertRawCostEvent(t *testing.T, dbPath, eventID string, want int) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
	usageCostNoErr(t, err, "open raw sqlite")
	defer db.Close()

	var count int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM harness_cost_events WHERE event_id = ?`, eventID).Scan(&count)
	usageCostNoErr(t, err, "read raw cost event count")
	usageCostCheck(t, count == want, "raw cost events for %q = %d, want %d", eventID, count, want)
	if want == 0 {
		return
	}

	var (
		gotID, provenance string
		cost              float64
		fromProvider      int64
	)
	err = db.QueryRowContext(ctx, `SELECT event_id, cost_total_usd, total_from_provider, provenance FROM harness_cost_events WHERE event_id = ?`, eventID).Scan(&gotID, &cost, &fromProvider, &provenance)
	usageCostNoErr(t, err, "read raw cost event row")
	usageCostCheck(t, gotID == eventID, "raw cost event id = %q, want %q", gotID, eventID)
	usageCostCheck(t, cost == usageCostLateUSD, "raw cost total = %v, want %v", cost, usageCostLateUSD)
	usageCostCheck(t, fromProvider == 1, "raw cost total_from_provider = %d, want 1", fromProvider)
	usageCostCheck(t, provenance == wsmeta.HarnessCostProvenanceProviderActual, "raw cost provenance = %q, want %q", provenance, wsmeta.HarnessCostProvenanceProviderActual)
}

func TestUsageCostIngestShutdownDrainExactOnceFlushAndReplay(t *testing.T) {
	ctx := context.Background()
	var armed atomic.Bool
	var enteredOnce, releaseOnce sync.Once
	entered, release := make(chan struct{}), make(chan struct{})
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{
		Observe: func(stage string) {
			if stage == "before-commit" && armed.Load() {
				enteredOnce.Do(func() { close(entered) })
			}
		},
		Fault: func(stage string) error {
			if stage == "before-commit" && armed.Load() {
				<-release
			}
			return nil
		},
	})
	now, at, dbPath := clock.Load(), clock.Load()-1000, meta.Path()
	var done []chan struct{}
	t.Cleanup(func() {
		armed.Store(false)
		releaseOnce.Do(func() { close(release) })
		for _, ch := range done {
			<-ch
		}
	})

	s.beginClose()
	s.waitClose(ctx)
	armed.Store(true)
	writeDone := make(chan struct{})
	done = append(done, writeDone)
	var writeErr error
	go func() {
		writeErr = meta.PutUsageLatestEntry(ctx, wsmeta.UsageSourcePlan, "shutdown-drain-hold", []byte(`{}`))
		close(writeDone)
	}()
	wstestutil.WaitSignal(t, "unrelated wsmeta write reached before-commit", entered)

	late := usageCostLateDelta(usageCostLateEventID, at)
	admissionDone := make(chan struct{})
	done = append(done, admissionDone)
	go func() {
		s.recordTokenUsage(late)
		close(admissionDone)
	}()
	wstestutil.WaitSignal(t, "drain admission completed without a seen lookup", admissionDone)

	s.mu.Lock()
	row, pending := s.costPending[late.EventID]
	noTimers := s.tokenFlushTimer == nil && s.werkFlushTimer == nil
	noInFlight := len(s.costReserved) == 0 && len(s.costInFlight) == 0
	noPending := len(s.sessionPending) == 0
	tokenBuckets, dailyRows := len(s.tokenBuckets), len(s.harnessDaily)
	werkLife, werkBuckets, werkDaily := len(s.werkUsage), len(s.werkBuckets), len(s.werkDaily)
	s.mu.Unlock()
	usageCostCheck(t, pending && row.deferred, "drain event pending=%v deferred=%v, want deferred", pending, row.deferred)
	usageCostCheck(t, noTimers, "drain admission started a flush timer")
	usageCostCheck(t, noInFlight && noPending, "drain admission reserved/in-flight=%v sessionPending=%v", noInFlight, noPending)
	usageCostCheck(t, tokenBuckets == 0 && dailyRows == 0 && werkLife == 0 && werkBuckets == 0 && werkDaily == 0,
		"drain admission mutated RAM: buckets=%d daily=%d werk=%d/%d/%d", tokenBuckets, dailyRows, werkLife, werkBuckets, werkDaily)

	probeDone := make(chan struct{})
	done = append(done, probeDone)
	go func() {
		s.probes.Wait()
		close(probeDone)
	}()
	wstestutil.WaitSignal(t, "drain admission started no probe", probeDone)

	armed.Store(false)
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "unrelated wsmeta write released", writeDone)
	usageCostNoErr(t, writeErr, "unrelated wsmeta write")
	usageCostNoErr(t, s.finishClose(ctx), "finishClose")
	usageCostNoErr(t, s.finishClose(ctx), "second finishClose")

	want := usageCostLateTotals()
	assertUsageCostTotals(t, "finishClose RAM", s.tokenMatrixView(nil, now).Harnesses["werk"].Totals35d, want)
	post := usageCostLateDelta("evt-late-shutdown-post-seal", at)
	s.recordTokenUsage(post)
	s.mu.Lock()
	_, postPending := s.costPending[post.EventID]
	sealed := s.sealed
	postRecent := s.sessionUsage.hasRecent(post.EventID)
	s.mu.Unlock()
	usageCostCheck(t, sealed, "finishClose did not seal usage admission")
	usageCostCheck(t, !postPending, "post-seal event queued in costPending")
	usageCostCheck(t, !postRecent, "post-seal event entered recent session usage")

	usageCostNoErr(t, meta.Close(), "close metadata")
	usageCostAssertRawCostEvent(t, dbPath, late.EventID, 1)
	usageCostAssertRawCostEvent(t, dbPath, post.EventID, 0)

	meta2 := usageCostReopenMeta(t, meta.Dir(), wsmeta.Options{})
	s2, err := newPlanUsageStoreFromMeta(
		meta.Dir(),
		t.TempDir(),
		func(string) string { return "" },
		meta2,
		mustLoadUsageCostSnapshot(t, meta2, ctx),
		planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(now) }},
	)
	usageCostNoErr(t, err, "reopen store")
	t.Cleanup(func() { s2.close(ctx) })
	usageCostAssertExactOnce(t, meta2, late)
	s2.recordTokenUsage(late)
	usageCostNoErr(t, s2.flushTokenUsage(ctx), "replay flush")
	usageCostAssertExactOnce(t, meta2, late)
	usageCostNoErr(t, meta2.Close(), "close reopened metadata")
	usageCostAssertRawCostEvent(t, dbPath, late.EventID, 1)
}

func TestUsageCostIngestShutdownDrainAggregateLegacyAndPostSeal(t *testing.T) {
	ctx := context.Background()
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	now, at := clock.Load(), clock.Load()-1000
	agg := usageCostAggregateDelta("evt-agg-drain", "agg-reply", at)
	legacy := usageCostLegacyWerkDelta("legacy/werk-drain", at)
	s.beginClose()
	s.waitClose(ctx)
	s.recordTokenUsage(agg)
	s.recordWerkUsage(legacy)

	s.mu.Lock()
	closed, sealed := s.closed, s.sealed
	openDrain := closed && !sealed
	noTimers := s.tokenFlushTimer == nil && s.werkFlushTimer == nil
	sessionPending, werkPending, costPending := len(s.sessionPending), len(s.werkPending), len(s.costPending)
	s.mu.Unlock()
	usageCostCheck(t, openDrain, "open drain closed=%v sealed=%v", closed, sealed)
	usageCostCheck(t, noTimers, "open drain started a flush timer")
	usageCostCheck(t, sessionPending == 1 && werkPending == 1, "staged sessionPending=%d werkPending=%d, want 1/1", sessionPending, werkPending)
	usageCostCheck(t, costPending == 0, "aggregate/legacy staged cost events = %d, want 0", costPending)

	wantAgg := tokenMatrixTotals{UnpricedTokens: 56, UnmatchedModelRows: 1, Input: 40, Output: 10, CacheRead: 4, CacheWrite: 2, Turns: 1}
	assertUsageCostTotals(t, "drain aggregate RAM", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d, wantAgg)
	usageCostNoErr(t, s.finishClose(ctx), "finishClose")
	s.recordTokenUsage(usageCostAggregateDelta("evt-agg-post-seal", "agg-post-reply", at))
	s.recordWerkUsage(usageCostLegacyWerkDelta("legacy/werk-post-seal", at))
	assertUsageCostTotals(t, "post-seal aggregate RAM", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d, wantAgg)
	usageCostNoErr(t, meta.Close(), "close metadata")

	meta2 := usageCostReopenMeta(t, meta.Dir(), wsmeta.Options{})
	snap := mustLoadUsageCostSnapshot(t, meta2, ctx)
	usageCostCheck(t, len(snap.HarnessTokenUsageBuckets) == 1, "harness bucket rows = %d, want 1", len(snap.HarnessTokenUsageBuckets))
	usageCostCheck(t, len(snap.HarnessTokenUsageDaily) == 1, "harness daily rows = %d, want 1", len(snap.HarnessTokenUsageDaily))
	usageCostCheck(t, len(snap.WerkModelUsage) == 1, "werk lifetime rows = %d, want 1", len(snap.WerkModelUsage))
	usageCostCheck(t, len(snap.WerkModelUsageBuckets) == 1, "werk bucket rows = %d, want 1", len(snap.WerkModelUsageBuckets))
	usageCostCheck(t, len(snap.WerkModelUsageDaily) == 1, "werk daily rows = %d, want 1", len(snap.WerkModelUsageDaily))

	aggBucket := snap.HarnessTokenUsageBuckets[wsmeta.HarnessTokenUsageKey{
		BucketStart: wsmeta.FloorHarnessBucketStart(at),
		Harness:     "claude",
		AccountKey:  agg.AccountKey,
		Model:       agg.Model,
	}]
	usageCostCheck(t, aggBucket.InputTokens == 40 && aggBucket.OutputTokens == 10, "aggregate bucket = %+v", aggBucket)
	aggDaily := snap.HarnessTokenUsageDaily[wsmeta.HarnessTokenUsageDailyKey{
		DayStart:    wsmeta.FloorUTCDayStart(at),
		Harness:     "claude",
		AccountKey:  agg.AccountKey,
		Model:       agg.Model,
		ProjectRoot: normalizeUsageProjectRoot(agg.ProjectRoot),
	}]
	usageCostCheck(t, aggDaily.InputTokens == 40, "aggregate daily = %+v", aggDaily)

	werk := snap.WerkModelUsage[wsmeta.WerkModelUsageKey{
		Provider:   legacy.Provider,
		AccountKey: legacy.AccountKey,
		Model:      legacy.Model,
	}]
	usageCostCheck(t, werk.Requests == 1 && werk.InputTokens == 200 && werk.CostUSD == 0.75, "legacy werk lifetime = %+v", werk)
	werkBucket := snap.WerkModelUsageBuckets[wsmeta.WerkModelUsageBucketKey{
		BucketStart: wsmeta.FloorWerkBucketStart(at),
		Provider:    legacy.Provider,
		AccountKey:  legacy.AccountKey,
		Model:       legacy.Model,
	}]
	usageCostCheck(t, werkBucket.InputTokens == 200, "legacy werk bucket = %+v", werkBucket)
	werkDaily := snap.WerkModelUsageDaily[wsmeta.WerkModelUsageDailyKey{
		DayStart:    wsmeta.FloorUTCDayStart(at),
		Provider:    legacy.Provider,
		AccountKey:  legacy.AccountKey,
		Model:       legacy.Model,
		ProjectRoot: normalizeUsageProjectRoot(legacy.ProjectRoot),
	}]
	usageCostCheck(t, werkDaily.InputTokens == 200 && werkDaily.CostUSD == 0.75, "legacy werk daily = %+v", werkDaily)
}

func TestUsageCostIngestShutdownDrainMemoryOnlyAdmission(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 15, 36, 20, 0, time.UTC).UnixMilli()
	now := at + 1000
	s := newPlanUsageStoreBase(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.now = func() time.Time { return time.UnixMilli(now) }
	t.Cleanup(func() { s.close(ctx) })
	s.beginClose()
	s.waitClose(ctx)
	s.recordTokenUsage(usageCostLateDelta(usageCostLateEventID, at))
	s.recordTokenUsage(usageCostAggregateDelta("evt-agg-memory", "agg-memory-reply", at))
	s.recordWerkUsage(usageCostLegacyWerkDelta("legacy/werk-memory", at))

	s.mu.Lock()
	closed, sealed := s.closed, s.sealed
	openDrain := closed && !sealed
	noTimers := s.tokenFlushTimer == nil && s.werkFlushTimer == nil
	costPending, werkLife := len(s.costPending), len(s.werkUsage)
	s.mu.Unlock()
	usageCostCheck(t, openDrain, "memory-only drain closed=%v sealed=%v", closed, sealed)
	usageCostCheck(t, noTimers, "memory-only drain started a flush timer")
	usageCostCheck(t, costPending == 0, "memory-only drain queued %d cost events", costPending)
	usageCostCheck(t, werkLife == 2, "memory-only werk RAM rows = %d, want 2", werkLife)

	assertUsageCostTotals(t, "memory-only late", s.tokenMatrixView(nil, now).Harnesses["werk"].Totals35d, usageCostLateTotals())
	wantAgg := tokenMatrixTotals{UnpricedTokens: 56, UnmatchedModelRows: 1, Input: 40, Output: 10, CacheRead: 4, CacheWrite: 2, Turns: 1}
	assertUsageCostTotals(t, "memory-only aggregate", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d, wantAgg)
	usageCostNoErr(t, s.finishClose(ctx), "finishClose")

	latePost := usageCostLateDelta("evt-late-memory-post-seal", at)
	aggPost := usageCostAggregateDelta("evt-agg-memory-post-seal", "agg-memory-post-reply", at)
	s.recordTokenUsage(latePost)
	s.recordTokenUsage(aggPost)
	s.recordWerkUsage(usageCostLegacyWerkDelta("legacy/werk-memory-post-seal", at))
	assertUsageCostTotals(t, "post-seal late", s.tokenMatrixView(nil, now).Harnesses["werk"].Totals35d, usageCostLateTotals())
	assertUsageCostTotals(t, "post-seal aggregate", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d, wantAgg)

	s.mu.Lock()
	sealed = s.sealed
	noTimers = s.tokenFlushTimer == nil && s.werkFlushTimer == nil
	werkLife = len(s.werkUsage)
	costPending = len(s.costPending)
	lateRecent := s.sessionUsage.hasRecent(latePost.EventID)
	aggRecent := s.sessionUsage.hasRecent(aggPost.EventID)
	s.mu.Unlock()
	usageCostCheck(t, sealed, "memory-only finishClose did not seal usage admission")
	usageCostCheck(t, noTimers, "post-seal memory-only event started a flush timer")
	usageCostCheck(t, werkLife == 2 && costPending == 0, "post-seal memory-only werk=%d costPending=%d, want 2/0", werkLife, costPending)
	usageCostCheck(t, !lateRecent && !aggRecent, "post-seal memory-only turns recent=%v/%v, want false/false", lateRecent, aggRecent)
}
