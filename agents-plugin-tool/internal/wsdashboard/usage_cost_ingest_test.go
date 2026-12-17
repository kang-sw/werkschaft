package wsdashboard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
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
	s.resolveUsageWorkspace = func(root string) string {
		switch root {
		case "/proj/x":
			return "/workspace/x"
		case "/proj/a":
			return "/workspace/a"
		}
		return ""
	}
	x := usageCostPiDelta("evt-x", "root", "message", at, 100, 20, 1.0, true)
	x.Model, x.ProjectRoot = "gpt-5.4", "/proj/x"
	a := usageCostPiDelta("evt-a", "root", "message", at, 0, 0, 0, true)
	a.Model, a.ProjectRoot = "openrouter/cost-only", "/proj/a"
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
		if row.Model == "openrouter/cost-only" && row.ProjectRoot == "/proj/a" && row.Turns == 1 &&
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
	wantMappings := map[string]string{"/proj/x": "/workspace/x", "/proj/a": "/workspace/a"}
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
	usageCostLateEventID   = "evt-late-shutdown"
	usageCostLateReplyID   = "late-reply"
	usageCostLateProject   = "/proj/late"
	usageCostLateModel     = "openrouter/late-model"
	usageCostLateWerkModel = "openrouter/late-werk"
	usageCostLateUSD       = 2.5
)

func usageCostLateDelta(eventID string, at int64) HarnessTokenUsageDelta {
	d := usageCostPiDelta(eventID, usageCostLateReplyID, "message", at, 120, 30, usageCostLateUSD, true)
	d.ProjectRoot = usageCostLateProject
	d.Model = usageCostLateModel
	d.CacheRead, d.CacheWrite = 10, 5
	d.Werk = &wsmeta.WerkUsageDetail{Model: usageCostLateWerkModel, ReasoningTokens: 7}
	return d
}

func usageCostLateTotals() tokenMatrixTotals {
	return tokenMatrixTotals{
		CostSources: usageCostSources{
			ProviderActual: usageCostSource{USD: usageCostLateUSD, Tokens: 165, Events: 1},
		},
		PricedUSD: usageCostLateUSD, PricedTokens: 165,
		Input: 120, Output: 30, CacheRead: 10, CacheWrite: 5, Turns: 1,
	}
}

func usageCostAggregateDelta(eventID, replyID string, at int64) HarnessTokenUsageDelta {
	return HarnessTokenUsageDelta{
		Provider: "openrouter", EventKind: "message", ProjectRoot: "/proj/agg",
		AtMs: at, Harness: "claude", AccountKey: "acct-agg", Model: "aggregate-model-xyz",
		Input: 40, Output: 10, CacheRead: 4, CacheWrite: 2, Turns: 1,
		EventID: eventID, ReplyID: replyID, RootReplyID: replyID, AgentID: replyID,
	}
}

func usageCostLegacyWerkDelta(model string, at int64) WerkUsageDelta {
	return WerkUsageDelta{
		ProjectRoot: "/proj/legacy", Provider: "openrouter", AccountKey: "acct-legacy", Model: model,
		InputTokens: 200, OutputTokens: 50, CachedTokens: 20, CacheWriteTokens: 10, ReasoningTokens: 5,
		CostUSD: 0.75, At: at,
	}
}

func usageCostAssertNear(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-12 {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

// usageCostAssertDurableExactOnce checks every durable surface derived from one
// provider-priced Werk source event has exactly its single contribution.
func usageCostAssertDurableExactOnce(t *testing.T, meta *wsmeta.Store, d HarnessTokenUsageDelta) {
	t.Helper()
	ctx := context.Background()
	if d.Werk == nil || d.Cost.Total == nil {
		t.Fatal("fixture event must carry Werk detail and reported cost")
	}
	cost := *d.Cost.Total
	if seen, err := meta.HarnessCostSeen(ctx, d.EventID); err != nil || !seen {
		t.Fatalf("seen(%s) = %v, %v", d.EventID, seen, err)
	}

	buckets, err := meta.LoadHarnessTokenUsage(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	bucketKey := wsmeta.HarnessTokenUsageKey{
		BucketStart: wsmeta.FloorHarnessBucketStart(d.AtMs), Harness: "pi-rpc",
		AccountKey: d.AccountKey, Model: d.Model,
	}
	var bucketCount int
	for _, b := range buckets {
		if b.Key() != bucketKey {
			continue
		}
		bucketCount++
		if b.InputTokens != d.Input || b.OutputTokens != d.Output || b.CacheReadTokens != d.CacheRead ||
			b.CacheWriteTokens != d.CacheWrite || b.Turns != d.Turns || b.UpdatedAt != d.AtMs {
			t.Fatalf("harness bucket = %+v, want event tokens/turns once", b)
		}
		usageCostAssertNear(t, "harness bucket provider USD", b.Attribution.ProviderActual.USD, cost)
		if b.Attribution.ProviderActual.Events != 1 || b.Attribution.PiEstimate.Events != 0 {
			t.Fatalf("harness bucket attribution = %+v", b.Attribution)
		}
	}
	if bucketCount != 1 {
		t.Fatalf("harness bucket rows for %+v = %d, want 1", bucketKey, bucketCount)
	}

	daily, err := meta.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	dailyKey := wsmeta.HarnessTokenUsageDailyKey{
		DayStart: wsmeta.FloorUTCDayStart(d.AtMs), Harness: "pi-rpc",
		AccountKey: d.AccountKey, Model: d.Model, ProjectRoot: d.ProjectRoot,
	}
	var dailyCount int
	for _, row := range daily {
		if row.Key() != dailyKey {
			continue
		}
		dailyCount++
		if row.InputTokens != d.Input || row.OutputTokens != d.Output || row.CacheReadTokens != d.CacheRead ||
			row.CacheWriteTokens != d.CacheWrite || row.Turns != d.Turns || row.UpdatedAt != d.AtMs {
			t.Fatalf("harness daily = %+v, want event tokens/turns once", row)
		}
		usageCostAssertNear(t, "harness daily provider USD", row.Attribution.ProviderActual.USD, cost)
		if row.Attribution.ProviderActual.Events != 1 || row.Attribution.PiEstimate.Events != 0 {
			t.Fatalf("harness daily attribution = %+v", row.Attribution)
		}
	}
	if dailyCount != 1 {
		t.Fatalf("harness daily rows for %+v = %d, want 1", dailyKey, dailyCount)
	}

	turns, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{d.ReplyID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 {
		t.Fatalf("session turns for %q = %+v, want exactly one", d.ReplyID, turns)
	}
	turn := turns[0]
	if turn.EventID != d.EventID || turn.TsMs != d.AtMs || turn.RootReplyID != d.RootReplyID || turn.ReplyID != d.ReplyID ||
		turn.AgentID != d.AgentID || turn.Harness != "pi-rpc" || turn.AccountKey != d.AccountKey || turn.Model != d.Model ||
		turn.InputTokens != d.Input || turn.OutputTokens != d.Output || turn.CacheReadTokens != d.CacheRead ||
		turn.CacheWriteTokens != d.CacheWrite || turn.Turns != d.Turns {
		t.Fatalf("session turn = %+v, want one exact contribution", turn)
	}
	usageCostAssertNear(t, "session turn provider USD", turn.Attribution.ProviderActual.USD, cost)
	if turn.Attribution.ProviderActual.Events != 1 || turn.Attribution.PiEstimate.Events != 0 {
		t.Fatalf("session turn attribution = %+v", turn.Attribution)
	}

	snap := mustLoadUsageCostSnapshot(t, meta, ctx)
	werkKey := wsmeta.WerkModelUsageKey{Provider: d.Provider, AccountKey: d.AccountKey, Model: d.Werk.Model}
	usage, ok := snap.WerkModelUsage[werkKey]
	if !ok {
		t.Fatalf("missing Werk lifetime row %+v in %+v", werkKey, snap.WerkModelUsage)
	}
	wantWerkIn := d.Input + d.CacheRead
	if usage.Requests != 1 || usage.InputTokens != wantWerkIn || usage.OutputTokens != d.Output ||
		usage.CachedTokens != d.CacheRead || usage.CacheWriteTokens != d.CacheWrite ||
		usage.ReasoningTokens != d.Werk.ReasoningTokens || usage.UpdatedAt != d.AtMs {
		t.Fatalf("Werk lifetime = %+v, want one exact contribution", usage)
	}
	usageCostAssertNear(t, "Werk lifetime cost", usage.CostUSD, cost)

	werkBucketKey := wsmeta.WerkModelUsageBucketKey{
		BucketStart: wsmeta.FloorWerkBucketStart(d.AtMs), Provider: d.Provider,
		AccountKey: d.AccountKey, Model: d.Werk.Model,
	}
	werkBucket, ok := snap.WerkModelUsageBuckets[werkBucketKey]
	if !ok {
		t.Fatalf("missing Werk bucket row %+v in %+v", werkBucketKey, snap.WerkModelUsageBuckets)
	}
	if werkBucket.Requests != 1 || werkBucket.InputTokens != wantWerkIn || werkBucket.OutputTokens != d.Output ||
		werkBucket.CachedTokens != d.CacheRead || werkBucket.CacheWriteTokens != d.CacheWrite ||
		werkBucket.ReasoningTokens != d.Werk.ReasoningTokens || werkBucket.UpdatedAt != d.AtMs {
		t.Fatalf("Werk bucket = %+v, want one exact contribution", werkBucket)
	}
	usageCostAssertNear(t, "Werk bucket cost", werkBucket.CostUSD, cost)

	werkDaily, err := meta.LoadWerkModelUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	werkDailyKey := wsmeta.WerkModelUsageDailyKey{
		DayStart: wsmeta.FloorUTCDayStart(d.AtMs), Provider: d.Provider,
		AccountKey: d.AccountKey, Model: d.Werk.Model, ProjectRoot: d.ProjectRoot,
	}
	var werkDailyCount int
	for _, row := range werkDaily {
		if row.Key() != werkDailyKey {
			continue
		}
		werkDailyCount++
		if row.Requests != 1 || row.InputTokens != wantWerkIn || row.OutputTokens != d.Output ||
			row.CachedTokens != d.CacheRead || row.CacheWriteTokens != d.CacheWrite ||
			row.ReasoningTokens != d.Werk.ReasoningTokens || row.UpdatedAt != d.AtMs {
			t.Fatalf("Werk daily = %+v, want one exact contribution", row)
		}
		usageCostAssertNear(t, "Werk daily cost", row.CostUSD, cost)
	}
	if werkDailyCount != 1 {
		t.Fatalf("Werk daily rows for %+v = %d, want 1", werkDailyKey, werkDailyCount)
	}
}

// usageCostAssertRawCostEventOnce reads the closed SQLite file directly so the
// durable cost ledger row itself (not only seen/derived rows) is checked.
func usageCostAssertRawCostEventOnce(t *testing.T, dbPath string, d HarnessTokenUsageDelta) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM harness_cost_events WHERE event_id = ?`, d.EventID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("cost event rows for %q = %d, want 1", d.EventID, count)
	}
	var seenCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM harness_cost_seen WHERE event_id = ?`, d.EventID).Scan(&seenCount); err != nil {
		t.Fatal(err)
	}
	if seenCount != 1 {
		t.Fatalf("cost seen rows for %q = %d, want 1", d.EventID, seenCount)
	}
	var (
		tsMs, input, output, cacheRead, cacheWrite, turns, eventCount int64
		root, reply, agent, harness, account, provider, model         string
		project, kind, provenance                                     string
		costTotal                                                     sql.NullFloat64
		totalFromProvider                                             sql.NullInt64
	)
	err = db.QueryRowContext(ctx, `SELECT ts_ms, root_reply_id, reply_id, agent_id, harness, account_key,
		provider, model, project_root, event_kind, input_tokens, output_tokens, cache_read_tokens,
		cache_write_tokens, turns, cost_total_usd, total_from_provider, provenance, event_count
		FROM harness_cost_events WHERE event_id = ?`, d.EventID).Scan(
		&tsMs, &root, &reply, &agent, &harness, &account, &provider, &model, &project, &kind,
		&input, &output, &cacheRead, &cacheWrite, &turns, &costTotal, &totalFromProvider, &provenance, &eventCount)
	if err != nil {
		t.Fatal(err)
	}
	if tsMs != d.AtMs || root != d.RootReplyID || reply != d.ReplyID || agent != d.AgentID ||
		harness != "pi-rpc" || account != d.AccountKey || provider != d.Provider || model != d.Model ||
		project != d.ProjectRoot || kind != d.EventKind || input != d.Input || output != d.Output ||
		cacheRead != d.CacheRead || cacheWrite != d.CacheWrite || turns != d.Turns {
		t.Fatalf("stored cost event identity/tokens drifted: ts=%d root=%q reply=%q agent=%q harness=%q account=%q provider=%q model=%q project=%q kind=%q tokens=%d/%d/%d/%d turns=%d",
			tsMs, root, reply, agent, harness, account, provider, model, project, kind, input, output, cacheRead, cacheWrite, turns)
	}
	if !costTotal.Valid || d.Cost.Total == nil {
		t.Fatalf("stored cost total = %+v, want %v", costTotal, d.Cost.Total)
	}
	usageCostAssertNear(t, "raw cost total", costTotal.Float64, *d.Cost.Total)
	if !totalFromProvider.Valid || totalFromProvider.Int64 != 1 ||
		provenance != wsmeta.HarnessCostProvenanceProviderActual || eventCount != 1 {
		t.Fatalf("stored cost provenance = totalFromProvider %+v provenance %q event_count %d", totalFromProvider, provenance, eventCount)
	}
}

func usageCostAssertNoRawCostEvent(t *testing.T, dbPath, eventID string) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"harness_cost_events", "harness_cost_seen"} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE event_id = ?`, eventID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("post-seal event %q persisted in %s: %d rows", eventID, table, count)
		}
	}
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
	s.werkFlushDebounce = time.Hour
	now, at := clock.Load(), clock.Load()-1000
	dbPath := meta.Path()
	var writeDone, admissionDone, probeDone chan struct{}
	t.Cleanup(func() {
		armed.Store(false)
		releaseOnce.Do(func() { close(release) })
		if writeDone != nil {
			<-writeDone
		}
		if admissionDone != nil {
			<-admissionDone
		}
		if probeDone != nil {
			<-probeDone
		}
	})

	s.beginClose()
	s.waitClose(ctx)
	s.mu.Lock()
	closed, sealed := s.closed, s.sealed
	s.mu.Unlock()
	if !closed || sealed {
		t.Fatalf("after beginClose/waitClose: closed=%v sealed=%v, want closed and not sealed", closed, sealed)
	}

	armed.Store(true)
	writeDone = make(chan struct{})
	var writeErr error
	go func() {
		writeErr = meta.PutUsageLatestEntry(ctx, wsmeta.UsageSourcePlan, "shutdown-drain-hold", []byte(`{}`))
		close(writeDone)
	}()
	wstestutil.WaitSignal(t, "unrelated wsmeta write reached before-commit", entered)

	late := usageCostLateDelta(usageCostLateEventID, at)
	admissionDone = make(chan struct{})
	go func() {
		s.recordTokenUsage(late)
		close(admissionDone)
	}()
	wstestutil.WaitSignal(t, "drain admission completed without a seen lookup", admissionDone)

	s.mu.Lock()
	pendingRow, pending := s.costPending[late.EventID]
	deferred := pending && pendingRow.deferred
	tokenTimer, werkTimer := s.tokenFlushTimer != nil, s.werkFlushTimer != nil
	reserved, inFlight := len(s.costReserved), len(s.costInFlight)
	sessionPending := len(s.sessionPending)
	recent := s.sessionUsage.hasRecent(late.EventID)
	tokenBuckets, daily := len(s.tokenBuckets), len(s.harnessDaily)
	werkLife, werkBuckets, werkDaily := len(s.werkUsage), len(s.werkBuckets), len(s.werkDaily)
	s.mu.Unlock()
	if !deferred || reserved != 0 || inFlight != 0 || sessionPending != 0 || recent || tokenTimer || werkTimer ||
		tokenBuckets != 0 || daily != 0 || werkLife != 0 || werkBuckets != 0 || werkDaily != 0 {
		t.Fatalf("drain admission mutated RAM or scheduled work: pending=%v deferred=%v timers=%v/%v reserved=%d inFlight=%d sessionPending=%d recent=%v buckets=%d daily=%d werk=%d/%d/%d",
			pending, deferred, tokenTimer, werkTimer, reserved, inFlight, sessionPending, recent, tokenBuckets, daily, werkLife, werkBuckets, werkDaily)
	}
	probeDone = make(chan struct{})
	go func() {
		s.probes.Wait()
		close(probeDone)
	}()
	wstestutil.WaitSignal(t, "drain admission started no probe", probeDone)

	armed.Store(false)
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "unrelated wsmeta write released", writeDone)
	if writeErr != nil {
		t.Fatal(writeErr)
	}

	if err := s.finishClose(ctx); err != nil {
		t.Fatalf("finishClose: %v", err)
	}
	if err := s.finishClose(ctx); err != nil {
		t.Fatalf("second finishClose: %v", err)
	}
	s.mu.Lock()
	sealed = s.sealed
	s.mu.Unlock()
	if !sealed {
		t.Fatal("finishClose did not seal usage admission")
	}
	wantTotals := usageCostLateTotals()
	assertUsageCostTotals(t, "finishClose RAM", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantTotals)

	post := usageCostLateDelta("evt-late-shutdown-post-seal", at)
	s.recordTokenUsage(post)
	assertUsageCostTotals(t, "post-seal rejected", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantTotals)
	s.mu.Lock()
	_, postPending := s.costPending[post.EventID]
	_, postReserved := s.costReserved[post.EventID]
	_, postInFlight := s.costInFlight[post.EventID]
	postRecent := s.sessionUsage.hasRecent(post.EventID)
	s.mu.Unlock()
	if postPending || postReserved || postInFlight || postRecent {
		t.Fatalf("post-seal event crossed admission: pending=%v reserved=%v inFlight=%v recent=%v",
			postPending, postReserved, postInFlight, postRecent)
	}

	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	usageCostAssertRawCostEventOnce(t, dbPath, late)
	usageCostAssertNoRawCostEvent(t, dbPath, post.EventID)

	meta2 := usageCostReopenMeta(t, meta.Dir(), wsmeta.Options{})
	s2, err := newPlanUsageStoreFromMeta(meta.Dir(), t.TempDir(), func(string) string { return "" }, meta2,
		mustLoadUsageCostSnapshot(t, meta2, ctx), planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	s2.tokenFlushDebounce, s2.werkFlushDebounce = time.Hour, time.Hour
	t.Cleanup(func() { s2.close(ctx) })
	usageCostAssertDurableExactOnce(t, meta2, late)
	if seen, err := meta2.HarnessCostSeen(ctx, post.EventID); err != nil || seen {
		t.Fatalf("post-seal seen(%s) = %v, %v", post.EventID, seen, err)
	}
	assertUsageCostTotals(t, "reopened token matrix", s2.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantTotals)

	s2.recordTokenUsage(late)
	if err := s2.flushTokenUsage(ctx); err != nil {
		t.Fatalf("replay flush: %v", err)
	}
	usageCostAssertDurableExactOnce(t, meta2, late)
	assertUsageCostTotals(t, "replayed token matrix", s2.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, wantTotals)
	if err := meta2.Close(); err != nil {
		t.Fatal(err)
	}
	usageCostAssertRawCostEventOnce(t, dbPath, late)
	usageCostAssertNoRawCostEvent(t, dbPath, post.EventID)
}

func TestUsageCostIngestShutdownDrainAggregateLegacyAndPostSeal(t *testing.T) {
	ctx := context.Background()
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	s.tokenFlushDebounce, s.werkFlushDebounce = time.Hour, time.Hour
	now, at := clock.Load(), clock.Load()-1000
	agg := usageCostAggregateDelta("evt-agg-drain", "agg-reply", at)
	legacy := usageCostLegacyWerkDelta("legacy/werk-drain", at)

	s.beginClose()
	s.waitClose(ctx)
	s.recordTokenUsage(agg)
	s.recordWerkUsage(legacy)
	s.mu.Lock()
	closed, sealed := s.closed, s.sealed
	tokenTimer, werkTimer := s.tokenFlushTimer != nil, s.werkFlushTimer != nil
	_, aggPending := s.sessionPending[agg.EventID]
	_, legacyPending := s.werkPending[wsmeta.WerkModelUsageKey{Provider: legacy.Provider, AccountKey: legacy.AccountKey, Model: legacy.Model}]
	tokenPend, werkPend := len(s.tokenPending), len(s.werkPending)
	costEvents := len(s.costPending)
	s.mu.Unlock()
	if !closed || sealed || tokenTimer || werkTimer || !aggPending || !legacyPending || tokenPend == 0 || werkPend == 0 || costEvents != 0 {
		t.Fatalf("open drain staging: closed=%v sealed=%v timers=%v/%v aggPending=%v legacyPending=%v tokenPending=%d werkPending=%d costPending=%d",
			closed, sealed, tokenTimer, werkTimer, aggPending, legacyPending, tokenPend, werkPend, costEvents)
	}

	if err := s.finishClose(ctx); err != nil {
		t.Fatalf("finishClose: %v", err)
	}
	if err := s.finishClose(ctx); err != nil {
		t.Fatalf("second finishClose: %v", err)
	}
	assertUsageCostTotals(t, "aggregate drain RAM", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d,
		tokenMatrixTotals{UnpricedTokens: 56, UnmatchedModelRows: 1, Input: 40, Output: 10, CacheRead: 4, CacheWrite: 2, Turns: 1})

	aggPost := usageCostAggregateDelta("evt-agg-post-seal", "agg-post-reply", at)
	aggPost.Input = 999
	legacyPost := usageCostLegacyWerkDelta("legacy/werk-post-seal", at)
	legacyPost.InputTokens = 999
	s.recordTokenUsage(aggPost)
	s.recordWerkUsage(legacyPost)
	s.mu.Lock()
	_, postTurn := s.sessionPending[aggPost.EventID]
	_, postWerk := s.werkUsage[wsmeta.WerkModelUsageKey{Provider: legacyPost.Provider, AccountKey: legacyPost.AccountKey, Model: legacyPost.Model}]
	tokenTimer, werkTimer = s.tokenFlushTimer != nil, s.werkFlushTimer != nil
	s.mu.Unlock()
	if postTurn || postWerk || tokenTimer || werkTimer {
		t.Fatalf("post-seal aggregate/legacy crossed admission: turn=%v werk=%v timers=%v/%v", postTurn, postWerk, tokenTimer, werkTimer)
	}
	assertUsageCostTotals(t, "post-seal aggregate RAM", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d,
		tokenMatrixTotals{UnpricedTokens: 56, UnmatchedModelRows: 1, Input: 40, Output: 10, CacheRead: 4, CacheWrite: 2, Turns: 1})

	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	meta2 := usageCostReopenMeta(t, meta.Dir(), wsmeta.Options{})

	buckets, err := meta2.LoadHarnessTokenUsage(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	bucketKey := wsmeta.HarnessTokenUsageKey{BucketStart: wsmeta.FloorHarnessBucketStart(at), Harness: "claude", AccountKey: agg.AccountKey, Model: agg.Model}
	var bucketCount int
	for _, b := range buckets {
		if b.Key() != bucketKey {
			continue
		}
		bucketCount++
		if b.InputTokens != 40 || b.OutputTokens != 10 || b.CacheReadTokens != 4 || b.CacheWriteTokens != 2 || b.Turns != 1 || b.UpdatedAt != at {
			t.Fatalf("aggregate bucket = %+v", b)
		}
	}
	if bucketCount != 1 {
		t.Fatalf("aggregate bucket rows = %d, want 1", bucketCount)
	}

	daily, err := meta2.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	dailyKey := wsmeta.HarnessTokenUsageDailyKey{DayStart: wsmeta.FloorUTCDayStart(at), Harness: "claude", AccountKey: agg.AccountKey, Model: agg.Model, ProjectRoot: agg.ProjectRoot}
	var dailyCount int
	for _, row := range daily {
		if row.Key() != dailyKey {
			continue
		}
		dailyCount++
		if row.InputTokens != 40 || row.OutputTokens != 10 || row.CacheReadTokens != 4 || row.CacheWriteTokens != 2 || row.Turns != 1 || row.UpdatedAt != at {
			t.Fatalf("aggregate daily = %+v", row)
		}
	}
	if dailyCount != 1 {
		t.Fatalf("aggregate daily rows = %d, want 1", dailyCount)
	}

	turns, err := meta2.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{agg.ReplyID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].EventID != agg.EventID || turns[0].InputTokens != 40 || turns[0].OutputTokens != 10 ||
		turns[0].CacheReadTokens != 4 || turns[0].CacheWriteTokens != 2 || turns[0].Turns != 1 || turns[0].TsMs != at {
		t.Fatalf("aggregate session turns = %+v", turns)
	}
	if postTurns, err := meta2.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{aggPost.ReplyID}}); err != nil || len(postTurns) != 0 {
		t.Fatalf("post-seal aggregate turn persisted = %+v, %v", postTurns, err)
	}

	snap := mustLoadUsageCostSnapshot(t, meta2, ctx)
	werkKey := wsmeta.WerkModelUsageKey{Provider: legacy.Provider, AccountKey: legacy.AccountKey, Model: legacy.Model}
	usage, ok := snap.WerkModelUsage[werkKey]
	if !ok || usage.Requests != 1 || usage.InputTokens != 200 || usage.OutputTokens != 50 || usage.CachedTokens != 20 ||
		usage.CacheWriteTokens != 10 || usage.ReasoningTokens != 5 || usage.UpdatedAt != at {
		t.Fatalf("legacy Werk lifetime = %+v (found %v)", usage, ok)
	}
	usageCostAssertNear(t, "legacy Werk lifetime cost", usage.CostUSD, 0.75)
	if _, ok := snap.WerkModelUsage[wsmeta.WerkModelUsageKey{Provider: legacyPost.Provider, AccountKey: legacyPost.AccountKey, Model: legacyPost.Model}]; ok {
		t.Fatalf("post-seal legacy Werk lifetime persisted: %+v", snap.WerkModelUsage)
	}
	werkBucketKey := wsmeta.WerkModelUsageBucketKey{BucketStart: wsmeta.FloorWerkBucketStart(at), Provider: legacy.Provider, AccountKey: legacy.AccountKey, Model: legacy.Model}
	werkBucket, ok := snap.WerkModelUsageBuckets[werkBucketKey]
	if !ok || werkBucket.Requests != 1 || werkBucket.InputTokens != 200 || werkBucket.OutputTokens != 50 || werkBucket.CachedTokens != 20 ||
		werkBucket.CacheWriteTokens != 10 || werkBucket.ReasoningTokens != 5 || werkBucket.UpdatedAt != at {
		t.Fatalf("legacy Werk bucket = %+v (found %v)", werkBucket, ok)
	}
	usageCostAssertNear(t, "legacy Werk bucket cost", werkBucket.CostUSD, 0.75)

	werkDaily, err := meta2.LoadWerkModelUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	werkDailyKey := wsmeta.WerkModelUsageDailyKey{DayStart: wsmeta.FloorUTCDayStart(at), Provider: legacy.Provider, AccountKey: legacy.AccountKey, Model: legacy.Model, ProjectRoot: legacy.ProjectRoot}
	var werkDailyCount int
	for _, row := range werkDaily {
		if row.Key() != werkDailyKey {
			continue
		}
		werkDailyCount++
		if row.Requests != 1 || row.InputTokens != 200 || row.OutputTokens != 50 || row.CachedTokens != 20 ||
			row.CacheWriteTokens != 10 || row.ReasoningTokens != 5 || row.UpdatedAt != at {
			t.Fatalf("legacy Werk daily = %+v", row)
		}
		usageCostAssertNear(t, "legacy Werk daily cost", row.CostUSD, 0.75)
	}
	if werkDailyCount != 1 {
		t.Fatalf("legacy Werk daily rows = %d, want 1", werkDailyCount)
	}
}

func TestUsageCostIngestShutdownDrainMemoryOnlyAdmission(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 15, 36, 20, 0, time.UTC).UnixMilli()
	now := at + 1000
	s := newPlanUsageStoreBase(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.now = func() time.Time { return time.UnixMilli(now) }
	s.tokenFlushDebounce, s.werkFlushDebounce = time.Hour, time.Hour
	t.Cleanup(func() { s.close(ctx) })

	s.beginClose()
	s.waitClose(ctx)
	late := usageCostLateDelta(usageCostLateEventID, at)
	agg := usageCostAggregateDelta("evt-agg-memory", "agg-memory-reply", at)
	legacy := usageCostLegacyWerkDelta("legacy/werk-memory", at)
	s.recordTokenUsage(late)
	s.recordTokenUsage(agg)
	s.recordWerkUsage(legacy)

	s.mu.Lock()
	closed, sealed := s.closed, s.sealed
	tokenTimer, werkTimer := s.tokenFlushTimer != nil, s.werkFlushTimer != nil
	costPending, sessionPending := len(s.costPending), len(s.sessionPending)
	reserved, inFlight := len(s.costReserved), len(s.costInFlight)
	tokenPend, werkPend := len(s.tokenPending), len(s.werkPending)
	harnessDailyPend, werkBucketPend, werkDailyPend := len(s.harnessDailyPending), len(s.werkBucketPending), len(s.werkDailyPending)
	bucketCount, dailyCount := len(s.tokenBuckets), len(s.harnessDaily)
	werkLife, werkBuckets, werkDaily := len(s.werkUsage), len(s.werkBuckets), len(s.werkDaily)
	legacyUsage := s.werkUsage[wsmeta.WerkModelUsageKey{Provider: legacy.Provider, AccountKey: legacy.AccountKey, Model: legacy.Model}]
	s.mu.Unlock()
	if !closed || sealed || tokenTimer || werkTimer || costPending != 0 || sessionPending != 0 || reserved != 0 || inFlight != 0 ||
		tokenPend != 0 || werkPend != 0 || harnessDailyPend != 0 || werkBucketPend != 0 || werkDailyPend != 0 ||
		bucketCount == 0 || dailyCount == 0 || werkLife == 0 || werkBuckets == 0 || werkDaily == 0 {
		t.Fatalf("memory-only drain state: closed=%v sealed=%v timers=%v/%v pending cost=%d session=%d reserved=%d inflight=%d token=%d werk=%d daily=%d/%d/%d RAM buckets=%d daily=%d werk=%d/%d/%d",
			closed, sealed, tokenTimer, werkTimer, costPending, sessionPending, reserved, inFlight,
			tokenPend, werkPend, harnessDailyPend, werkBucketPend, werkDailyPend, bucketCount, dailyCount, werkLife, werkBuckets, werkDaily)
	}
	if legacyUsage.Requests != 1 || legacyUsage.InputTokens != 200 || legacyUsage.CostUSD != 0.75 {
		t.Fatalf("memory-only legacy Werk RAM = %+v", legacyUsage)
	}
	assertUsageCostTotals(t, "memory-only drain pi", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, usageCostLateTotals())
	wantAgg := tokenMatrixTotals{UnpricedTokens: 56, UnmatchedModelRows: 1, Input: 40, Output: 10, CacheRead: 4, CacheWrite: 2, Turns: 1}
	assertUsageCostTotals(t, "memory-only drain aggregate", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d, wantAgg)

	if err := s.finishClose(ctx); err != nil {
		t.Fatalf("finishClose memory-only: %v", err)
	}
	if err := s.finishClose(ctx); err != nil {
		t.Fatalf("second finishClose memory-only: %v", err)
	}
	latePost := usageCostLateDelta("evt-late-memory-post-seal", at)
	aggPost := usageCostAggregateDelta("evt-agg-memory-post-seal", "agg-memory-post-reply", at)
	aggPost.Input = 999
	legacyPost := usageCostLegacyWerkDelta("legacy/werk-memory-post-seal", at)
	legacyPost.InputTokens = 999
	s.recordTokenUsage(latePost)
	s.recordTokenUsage(aggPost)
	s.recordWerkUsage(legacyPost)
	assertUsageCostTotals(t, "post-seal memory-only pi", s.tokenMatrixView(nil, now).Harnesses["pi-rpc"].Totals35d, usageCostLateTotals())
	assertUsageCostTotals(t, "post-seal memory-only aggregate", s.tokenMatrixView(nil, now).Harnesses["claude"].Totals35d, wantAgg)
	s.mu.Lock()
	sealed = s.sealed
	tokenTimer, werkTimer = s.tokenFlushTimer != nil, s.werkFlushTimer != nil
	postLateRecent := s.sessionUsage.hasRecent(latePost.EventID)
	postAggRecent := s.sessionUsage.hasRecent(aggPost.EventID)
	_, postLatePending := s.costPending[latePost.EventID]
	_, postWerk := s.werkUsage[wsmeta.WerkModelUsageKey{Provider: legacyPost.Provider, AccountKey: legacyPost.AccountKey, Model: legacyPost.Model}]
	postWerkPending := len(s.werkPending) != 0
	s.mu.Unlock()
	if !sealed || tokenTimer || werkTimer || postLateRecent || postAggRecent || postLatePending || postWerk || postWerkPending {
		t.Fatalf("post-seal memory-only admission: sealed=%v timers=%v/%v lateRecent=%v aggRecent=%v latePending=%v werk=%v werkPending=%v",
			sealed, tokenTimer, werkTimer, postLateRecent, postAggRecent, postLatePending, postWerk, postWerkPending)
	}
}
