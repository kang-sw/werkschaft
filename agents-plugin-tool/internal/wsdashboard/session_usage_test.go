package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sessionUsageFixture(t *testing.T, opts wsmeta.Options) (*planUsageStore, *wsmeta.Store, *atomic.Int64) {
	t.Helper()
	meta := openUsageDailyMeta(t, opts)
	clock := &atomic.Int64{}
	clock.Store(time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli())
	s := newPlanUsageStoreBase(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.meta = meta
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	s.tokenFlushDebounce = time.Hour
	t.Cleanup(func() { s.close(context.Background()) })
	return s, meta, clock
}

func sessionUsageDelta(id, event string, at, input int64) HarnessTokenUsageDelta {
	return HarnessTokenUsageDelta{ReplyID: id, EventID: event, AtMs: at, Harness: "codex", Model: "gpt-5.4", Input: input}
}

func sessionUsageRequest(t *testing.T, d *Daemon, id, method string) (*httptest.ResponseRecorder, sessionUsagePayload) {
	t.Helper()
	rr := httptest.NewRecorder()
	d.handleSessionRoutes(rr, httptest.NewRequest(method, "/s/"+id+"/usage", nil))
	var got sessionUsagePayload
	if rr.Code == http.StatusOK && method != http.MethodHead {
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
	}
	if rr.Header().Get("Content-Type") != "application/json" || rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("usage headers: %v", rr.Header())
	}
	return rr, got
}

func warmSessionUsageForTest(t *testing.T, s *planUsageStore, id string) sessionSelfUsageView {
	t.Helper()
	done := make(chan struct{}, 1)
	s.setSessionUsageWarmHook(func(reply string) {
		if reply == id {
			done <- struct{}{}
		}
	})
	view, ok := s.sessionSelfUsage(id, s.nowTime().UnixMilli())
	if !ok {
		wstestutil.WaitSignal(t, "session usage warm", done)
		view, ok = s.sessionSelfUsage(id, s.nowTime().UnixMilli())
	}
	if !ok {
		t.Fatal("session did not become warm")
	}
	s.setSessionUsageWarmHook(nil)
	return view
}

func TestSessionUsageIngestSanitizationDedupAndGlobalParity(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	warmSessionUsageForTest(t, s, "self")
	d := sessionUsageDelta("self", "one", 0, 10)
	d.Harness = " codex_openai "
	d.Model = " "
	d.Input = -10
	d.Output = 7
	d.CacheRead = 3
	d.CacheWrite = -1
	s.recordTokenUsage(d)
	s.recordTokenUsage(d)
	view, ok := s.sessionSelfUsage("self", now)
	if !ok || view.Cumulative.Output != 7 || view.Cumulative.CacheRead != 3 || view.Cumulative.Input != 0 ||
		view.Cumulative.UnpricedTokens != 10 || view.Cumulative.UnmatchedModelRows != 1 || view.Cumulative.Turns != 1 {
		t.Fatalf("sanitized duplicate hot view: %+v, %v", view, ok)
	}
	daemon := &Daemon{dir: s.dir, planUsage: s}
	_, got := sessionUsageRequest(t, daemon, "self", http.MethodGet)
	if got.Self.Cumulative != view.Cumulative {
		t.Fatalf("hot/endpoint mismatch: %+v / %+v", view, got)
	}
	global := s.tokenMatrixView(nil, now).Harnesses["codex"].Totals35d
	if global.Output != 14 || global.CacheRead != 6 || global.Turns != 2 {
		t.Fatalf("global behavior changed: %+v", global)
	}
	s.recordTokenUsage(sessionUsageDelta("", "anonymous", now, 9))
	fallback := sessionUsageDelta("fallback", "", 0, 4)
	s.recordTokenUsage(fallback)
	s.recordTokenUsage(fallback)
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := meta.LoadSessionTokenUsageTurns(context.Background(), wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"self", "fallback", ""}})
	if err != nil || len(rows) != 3 {
		t.Fatalf("ledger rows: %+v, %v", rows, err)
	}
	for _, row := range rows {
		if row.ReplyID == "" || row.RootReplyID != row.ReplyID || row.AgentID != row.ReplyID || row.TsMs != now {
			t.Fatalf("identity/default time: %+v", row)
		}
	}
	if rows[0].EventID == rows[1].EventID {
		t.Fatal("fallback IDs collided")
	}
}

func TestSessionUsageEphemeralEmptyReplyIDOnlyUpdatesGlobalUsage(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	daemon := &Daemon{dir: s.dir, planUsage: s}
	// Even with caller metadata, an empty ReplyID must never charge the parent.
	daemon.RecordHarnessTokenUsage(HarnessTokenUsageDelta{
		Harness: "werk", AtMs: now, Input: 11, Output: 7, CacheRead: 5, CacheWrite: 3,
		ReplyID: "", RootReplyID: "parent", ParentID: "parent", AgentID: "worker",
	})

	bucket := wsmeta.HarnessTokenUsageBucket{
		BucketStart: wsmeta.FloorHarnessBucketStart(now), Harness: "werk", Model: "(unknown)",
		InputTokens: 11, OutputTokens: 7, CacheReadTokens: 5, CacheWriteTokens: 3, Turns: 1, UpdatedAt: now,
	}
	daily := wsmeta.HarnessTokenUsageDaily{
		DayStart: wsmeta.FloorUTCDayStart(now), Harness: "werk", Model: "(unknown)",
		InputTokens: 11, OutputTokens: 7, CacheReadTokens: 5, CacheWriteTokens: 3, Turns: 1, UpdatedAt: now,
	}
	s.mu.Lock()
	if len(s.tokenBuckets) != 1 || s.tokenBuckets[bucket.Key()] != bucket ||
		len(s.harnessDaily) != 1 || s.harnessDaily[daily.Key()] != daily {
		t.Errorf("global usage in memory: buckets=%+v daily=%+v", s.tokenBuckets, s.harnessDaily)
	}
	if len(s.sessionUsage.entries) != 0 || len(s.sessionPending) != 0 {
		t.Errorf("unexpected session attribution: entries=%v pending=%+v", s.sessionUsage.entries, s.sessionPending)
	}
	s.mu.Unlock()

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	snap := usageDailyMetaSnapshot(t, meta)
	if len(snap.HarnessTokenUsageBuckets) != 1 || snap.HarnessTokenUsageBuckets[bucket.Key()] != bucket ||
		len(snap.HarnessTokenUsageDaily) != 1 || snap.HarnessTokenUsageDaily[daily.Key()] != daily {
		t.Fatalf("persisted global usage: buckets=%+v daily=%+v", snap.HarnessTokenUsageBuckets, snap.HarnessTokenUsageDaily)
	}
	if len(snap.WerkModelUsageDaily) != 0 || len(snap.UsageProjectWorkspaces) != 0 {
		t.Fatalf("unexpected cost or workspace rows: %+v %+v", snap.WerkModelUsageDaily, snap.UsageProjectWorkspaces)
	}
	rows, err := meta.LoadSessionTokenUsageTurns(ctx, wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"", "parent", "worker"}})
	if err != nil || len(rows) != 0 {
		t.Fatalf("session ledger rows = %+v, err = %v", rows, err)
	}
}

func TestSessionUsageMemoryOnlySelfWindowsBinsAndPricing(t *testing.T) {
	now := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli()
	s := &planUsageStore{now: func() time.Time { return time.UnixMilli(now) }}
	for i, age := range []int64{sessionUsage5hMs + 1, sessionUsage5hMs, sessionUsage5hMs - 1, sessionUsageBinMs, 0, -1} {
		delta := sessionUsageDelta("self", fmt.Sprint(i), now-age, 10)
		delta.Output = 2
		delta.CacheRead = 3
		delta.CacheWrite = 4
		s.recordTokenUsage(delta)
	}
	s.recordTokenUsage(sessionUsageDelta("child", "child", now, 100))
	view, ok := s.sessionSelfUsage("self", now)
	if !ok || view.Cumulative.Input != 60 || view.Rolling5h.Input != 30 || len(view.Rolling5hBins) != 20 ||
		view.Rolling5hBins[0] != 19 || view.Rolling5hBins[18] != 19 || view.Rolling5hBins[19] != 19 {
		t.Fatalf("self window/bins: %+v, %v", view, ok)
	}
	rr, got := sessionUsageRequest(t, &Daemon{dir: t.TempDir(), planUsage: s}, "self", http.MethodGet)
	if rr.Code != 200 || got.Self.Cumulative.Input != 60 || got.TreeMatrix.ActiveSessionsAll != 1 {
		t.Fatalf("memory endpoint: %d %+v", rr.Code, got)
	}
	p := &planUsageStore{now: s.now}
	delta := sessionUsageDelta("priced", "priced", now, 1000000)
	delta.Output = 300
	delta.CacheRead = 20
	delta.CacheWrite = 5
	p.recordTokenUsage(delta)
	_, got = sessionUsageRequest(t, &Daemon{dir: t.TempDir(), planUsage: p}, "priced", http.MethodGet)
	global := p.tokenMatrixView(nil, now).Harnesses["codex"].Totals35d
	tree := got.TreeMatrix.Harnesses["codex"].TotalsAll
	if tree != global || tree.PricedUSD <= 0 {
		t.Fatalf("pricing mismatch: %+v / %+v", tree, global)
	}
	p.recordTokenUsage(HarnessTokenUsageDelta{ReplyID: "priced", EventID: "unknown", AtMs: now, Harness: "codex", Model: "notpriced", Input: 17})
	_, got = sessionUsageRequest(t, &Daemon{dir: t.TempDir(), planUsage: p}, "priced", http.MethodGet)
	tree = got.TreeMatrix.Harnesses["codex"].TotalsAll
	if tree.UnpricedTokens != global.UnpricedTokens+17 || tree.UnmatchedModelRows != 1 || math.Abs(tree.PricedUSD-global.PricedUSD) > 1e-12 {
		t.Fatalf("unknown model: %+v", tree)
	}
}

func TestSessionUsageAsyncSingleFlightPendingAndLoadedDedup(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	s.recordTokenUsage(sessionUsageDelta("self", "disk", now, 5))
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.recordTokenUsage(sessionUsageDelta("self", "pending", now, 7))
	var hooks atomic.Int32
	done := make(chan struct{}, 1)
	s.setSessionUsageWarmHook(func(id string) { hooks.Add(1); done <- struct{}{} })
	s.usageFlushMu.Lock()
	locked := true
	t.Cleanup(func() {
		if locked {
			s.usageFlushMu.Unlock()
		}
	})
	// All callers must return while the async reader is held behind the barrier.
	// A synchronous ledger read cannot finish in this fixture state.
	returned := make(chan struct{})
	var bad atomic.Bool
	go func() {
		var callers sync.WaitGroup
		for i := 0; i < 40; i++ {
			callers.Add(1)
			go func() {
				defer callers.Done()
				if _, ok := s.sessionSelfUsage("self", now); ok {
					bad.Store(true)
				}
			}()
		}
		callers.Wait()
		close(returned)
	}()
	wstestutil.WaitSignal(t, "cold hot reads return behind flush barrier", returned)
	if bad.Load() {
		t.Fatal("cold entry exposed partial data")
	}
	s.mu.Lock()
	e := s.sessionUsage.entries["self"]
	if !e.warming || e.warm || len(e.totals) != 0 {
		t.Errorf("cold entry state: %+v", e)
	}
	s.mu.Unlock()
	s.recordTokenUsage(sessionUsageDelta("self", "during", now, 11))
	s.usageFlushMu.Unlock()
	locked = false
	wstestutil.WaitSignal(t, "single async warm completed", done)
	s.probes.Wait()
	if hooks.Load() != 1 {
		t.Fatalf("warm loads/hooks: %d", hooks.Load())
	}
	view, ok := s.sessionSelfUsage("self", now)
	if !ok || view.Cumulative.Input != 23 {
		t.Fatalf("merged warm: %+v", view)
	}
	// A loaded event redelivered later must not increment the warm cache.
	s.recordTokenUsage(sessionUsageDelta("self", "disk", now, 5))
	view, _ = s.sessionSelfUsage("self", now)
	if view.Cumulative.Input != 23 {
		t.Fatalf("loaded duplicate counted: %+v", view)
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := meta.LoadSessionTokenUsageTurns(context.Background(), wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"self"}})
	if err != nil || len(rows) != 3 {
		t.Fatalf("flush rows: %+v %v", rows, err)
	}
}

func TestSessionUsageRollingTreeBoundsAndDistinctCounts(t *testing.T) {
	now := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli()
	hour := wsmeta.HarnessUsageBucketMs
	var rows []wsmeta.SessionTokenUsageTurn
	for i, age := range []int64{0, 5 * hour, 5*hour - 1, 24 * hour, 24*hour - 1, 7 * 24 * hour, 7*24*hour - 1, -1} {
		rows = append(rows, wsmeta.SessionTokenUsageTurn{EventID: fmt.Sprint(i), TsMs: now - age, ReplyID: fmt.Sprint(i), Harness: "codex_openai", Model: "gpt-5.4", InputTokens: 10, Turns: 1})
	}
	other := rows[0]
	other.EventID = "other"
	other.Harness = "claude"
	rows = append(rows, other)
	carry := rows[0]
	carry.EventID = "carry:folded"
	carry.ReplyID = "folded"
	carry.InputTokens = 100
	rows = append(rows, carry)
	got := buildSessionUsagePayload("0", rows, 7, now, wspricing.Builtin())
	tm := got.TreeMatrix
	if tm.ActiveSessionsAll != 9 || tm.ActiveSessionsRolling["5h"] != 2 || tm.ActiveSessionsRolling["24h"] != 4 || tm.ActiveSessionsRolling["7d"] != 6 {
		t.Fatalf("distinct counts: %+v", tm)
	}
	for _, tc := range []struct {
		key          string
		hours, input int64
		active       int
	}{{"5h", 5, 20, 2}, {"24h", 24, 40, 4}, {"7d", 168, 60, 6}} {
		w := tm.Harnesses["codex"].Rolling[tc.key]
		if w.StartMs != now-tc.hours*hour || w.EndMs != now || w.Totals.Input != tc.input || w.ActiveSessions != tc.active {
			t.Errorf("%s: %+v", tc.key, w)
		}
	}
	if tm.Harnesses["codex"].TotalsAll.Input != 180 {
		t.Fatalf("all/carry totals: %+v", tm)
	}
	var hourlyInput int64
	for _, row := range tm.Hourly {
		hourlyInput += row[1]
	}
	if hourlyInput != 80 {
		t.Fatalf("hourly includes carry/future: %+v", tm.Hourly)
	}
	// The modal bins hourly offsets against hourlyStart + hourlyCount hours.
	if tm.HourlyCount != tokenMatrixHourlyCount || tm.HourlyStart+int64(tm.HourlyCount)*hour != wsmeta.FloorHarnessBucketStart(now)+hour {
		t.Fatalf("hourly grid: start %d count %d", tm.HourlyStart, tm.HourlyCount)
	}
}

func TestSessionUsageEndpointRecursiveRetainedDescendantsAndStatuses(t *testing.T) {
	s, _, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	regs := []Registration{
		{ReplyID: "top"}, {ReplyID: "mid", ParentReplyID: "top"},
		{ReplyID: "ended", ParentReplyID: "mid", EndedAt: time.UnixMilli(now).Format(time.RFC3339)},
		{ReplyID: "zero", ParentReplyID: "ended", HostStopped: true},
		{ReplyID: "sibling", ParentReplyID: "top"},
	}
	for _, reg := range regs {
		if err := WriteRegistration(s.dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		id, parent string
		input      int64
	}{{"mid", "top", 1}, {"ended", "mid", 2}, {"ledger", "ended", 4}, {"deep", "ledger", 8}, {"sibling", "top", 100}, {"unrelated", "top", 200}} {
		delta := sessionUsageDelta(tc.id, tc.id, now, tc.input)
		delta.RootReplyID = "top"
		delta.ParentID = tc.parent
		s.recordTokenUsage(delta)
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A pending ledger-only child also participates in the parent-edge walk.
	delta := sessionUsageDelta("pending", "pending", now, 16)
	delta.RootReplyID = "top"
	delta.ParentID = "deep"
	s.recordTokenUsage(delta)
	s.recordTokenUsage(delta)
	d := &Daemon{dir: s.dir, planUsage: s}
	rr, got := sessionUsageRequest(t, d, "mid", http.MethodGet)
	if rr.Code != 200 || got.SchemaVersion != 1 || got.Scope != "session_tree" || got.RootReplyID != "mid" || got.DescendantCount != 5 ||
		got.Self.Cumulative.Input != 1 || got.TreeMatrix.Scope != "session_tree" || got.TreeMatrix.Harnesses["codex"].TotalsAll.Input != 31 ||
		got.TreeMatrix.ActiveSessionsAll != 5 {
		t.Fatalf("subtree: %d %+v", rr.Code, got)
	}
	// Ledger-only ID, unknown ID, malformed ID, known zero, and hot-only ID.
	rr, got = sessionUsageRequest(t, d, "ledger", http.MethodGet)
	if rr.Code != 200 || got.DescendantCount != 2 || got.TreeMatrix.Harnesses["codex"].TotalsAll.Input != 28 {
		t.Fatalf("ledger-only: %d %+v", rr.Code, got)
	}
	for _, id := range []string{"missing", "bad-id"} {
		rr, _ = sessionUsageRequest(t, d, id, http.MethodGet)
		var body map[string]string
		if rr.Code != 404 || json.Unmarshal(rr.Body.Bytes(), &body) != nil || body["error"] == "" {
			t.Fatalf("404: %s %d %s", id, rr.Code, rr.Body)
		}
	}
	rr, got = sessionUsageRequest(t, d, "zero", http.MethodGet)
	if rr.Code != 200 || got.Self.Cumulative != (tokenMatrixTotals{}) || got.TreeMatrix.Harnesses == nil || len(got.TreeMatrix.Harnesses) != 0 {
		t.Fatalf("known zero: %d %+v", rr.Code, got)
	}
	s.mu.Lock()
	s.sessionUsage.entry("hot")
	s.mu.Unlock()
	rr, _ = sessionUsageRequest(t, d, "hot", http.MethodGet)
	if rr.Code != 200 {
		t.Fatalf("hot-only: %d", rr.Code)
	}
	rr, _ = sessionUsageRequest(t, d, "mid", http.MethodHead)
	if rr.Code != 200 || rr.Body.Len() != 0 {
		t.Fatalf("HEAD: %d %s", rr.Code, rr.Body)
	}
	rr, _ = sessionUsageRequest(t, d, "mid", http.MethodPost)
	if rr.Code != 405 || rr.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST: %d", rr.Code)
	}
}

func TestSessionUsageRetentionCarryMatchesRewarm(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	s.recordTokenUsage(sessionUsageDelta("self", "old", now, 100))
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := warmSessionUsageForTest(t, s, "self")
	clock.Add(40 * 24 * wsmeta.HarnessUsageBucketMs)
	s.recordTokenUsage(sessionUsageDelta("self", "new", clock.Load(), 1))
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := meta.LoadSessionTokenUsageTurns(context.Background(), wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"self"}})
	if err != nil || len(rows) != 2 {
		t.Fatalf("retained ledger: %+v %v", rows, err)
	}
	carries := 0
	for _, row := range rows {
		if row.IsCarry() {
			carries++
		}
	}
	if carries != 1 {
		t.Fatalf("carry row absent: %+v", rows)
	}
	cached, _ := s.sessionSelfUsage("self", clock.Load())
	s.mu.Lock()
	delete(s.sessionUsage.entries, "self")
	s.mu.Unlock()
	warmed := warmSessionUsageForTest(t, s, "self")
	_, got := sessionUsageRequest(t, &Daemon{dir: s.dir, planUsage: s}, "self", http.MethodGet)
	if before.Cumulative.Input != 100 || cached.Cumulative.Input != 101 || !reflect.DeepEqual(cached, warmed) ||
		got.Self.Cumulative != warmed.Cumulative || got.Self.Rolling5h.Input != 1 {
		t.Fatalf("retention parity: %+v %+v %+v", cached, warmed, got)
	}
	h := got.TreeMatrix.Harnesses["codex"]
	for _, w := range h.Rolling {
		if w.Totals.Input != 1 {
			t.Errorf("carry in rolling: %+v", w)
		}
	}
	if len(got.TreeMatrix.Hourly) != 1 || got.TreeMatrix.Hourly[0][1] != 1 {
		t.Fatalf("carry in hourly: %+v", got.TreeMatrix.Hourly)
	}
}

func TestSessionUsageFlushAtomicRetrySessionOnlyAndClose(t *testing.T) {
	var fail atomic.Bool
	var commits atomic.Int32
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{
		Fault: func(stage string) error {
			if stage == "before-commit" && fail.Load() {
				return errors.New("injected failure")
			}
			return nil
		},
		Observe: func(stage string) {
			if stage == "before-commit" && !fail.Load() {
				commits.Add(1)
			}
		},
	})
	baseline := commits.Load()
	s.recordTokenUsage(sessionUsageDelta("self", "one", clock.Load(), 10))
	fail.Store(true)
	if err := s.flushTokenUsage(context.Background()); err == nil {
		t.Fatal("expected fault")
	}
	rows, err := meta.LoadSessionTokenUsageTurns(context.Background(), wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"self"}})
	if err != nil || len(rows) != 0 || len(usageDailyMetaSnapshot(t, meta).HarnessTokenUsageBuckets) != 0 {
		t.Fatal("failed transaction wrote partial telemetry")
	}
	s.recordTokenUsage(sessionUsageDelta("self", "two", clock.Load(), 20))
	if len(s.sessionPending) != 2 {
		t.Fatalf("pending not restored: %+v", s.sessionPending)
	}
	fail.Store(false)
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != baseline+1 {
		t.Fatalf("global/session flush used %d commits", commits.Load()-baseline)
	}
	rows, err = meta.LoadSessionTokenUsageTurns(context.Background(), wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"self"}})
	if err != nil || len(rows) != 2 {
		t.Fatalf("retry rows: %+v %v", rows, err)
	}
	global := usageDailyMetaSnapshot(t, meta)
	for _, b := range global.HarnessTokenUsageBuckets {
		if b.InputTokens != 30 {
			t.Fatalf("global retry: %+v", b)
		}
	}
	s.recordTokenUsage(sessionUsageDelta("self", "only", clock.Load(), 5))
	// Exercise a flush whose only queued work is the new session ledger.
	s.mu.Lock()
	s.tokenPending = nil
	s.harnessDailyPending = nil
	s.mu.Unlock()
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.recordTokenUsage(sessionUsageDelta("self", "close", clock.Load(), 7))
	s.close(context.Background())
	rows, err = meta.LoadSessionTokenUsageTurns(context.Background(), wsmeta.SessionTokenUsageQuery{ReplyIDs: []string{"self"}})
	if err != nil || len(rows) != 4 {
		t.Fatalf("session-only/close rows: %+v %v", rows, err)
	}
}

func TestSessionUsageCacheBoundsEvictionAndRewarm(t *testing.T) {
	s, _, clock := sessionUsageFixture(t, wsmeta.Options{})
	s.recordTokenUsage(sessionUsageDelta("self", "one", clock.Load(), 10))
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	warmSessionUsageForTest(t, s, "self")
	// Advance beyond the active preference so viewed LRU policy owns this entry.
	clock.Add(sessionUsage5hMs + 1)
	for i := 0; i < sessionUsageViewedCap; i++ {
		id := fmt.Sprintf("view%d", i)
		warmSessionUsageForTest(t, s, id)
	}
	s.mu.Lock()
	_, resident := s.sessionUsage.entries["self"]
	count := len(s.sessionUsage.entries)
	s.mu.Unlock()
	if resident || count > sessionUsageViewedCap {
		t.Fatalf("view cap/eviction: resident=%v count=%d", resident, count)
	}
	got := warmSessionUsageForTest(t, s, "self")
	if got.Cumulative.Input != 10 || got.Rolling5h.Input != 0 {
		t.Fatalf("evicted rewarm: %+v", got)
	}
	memory := &planUsageStore{now: s.now}
	for i := 0; i < sessionUsageEntryCap+10; i++ {
		memory.recordTokenUsage(sessionUsageDelta(fmt.Sprint(i), fmt.Sprint(i), clock.Load(), 1))
	}
	if len(memory.sessionUsage.entries) > sessionUsageEntryCap {
		t.Fatalf("active entry hard cap: %d", len(memory.sessionUsage.entries))
	}
	for i := 0; i < sessionUsageRecentCap+10; i++ {
		memory.sessionUsage.remember(fmt.Sprint(i))
	}
	if len(memory.sessionUsage.recent) > sessionUsageRecentCap {
		t.Fatalf("event ID cap: %d", len(memory.sessionUsage.recent))
	}
}

func TestSessionUsageZeroUsageLedgerAncestorAndWarmErrorRetry(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	delta := sessionUsageDelta("leaf", "one", clock.Load(), 10)
	delta.ParentID = "ancestor"
	delta.RootReplyID = "top"
	s.recordTokenUsage(delta)
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	rr, got := sessionUsageRequest(t, &Daemon{dir: s.dir, planUsage: s}, "ancestor", http.MethodGet)
	if rr.Code != 200 || got.DescendantCount != 1 || got.Self.Cumulative.Input != 0 || got.TreeMatrix.Harnesses["codex"].TotalsAll.Input != 10 {
		t.Fatalf("ledger-only zero-usage ancestor: %d %+v", rr.Code, got)
	}
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	var hooks atomic.Int32
	s.setSessionUsageWarmHook(func(string) { hooks.Add(1) })
	if _, ok := s.sessionSelfUsage("leaf", clock.Load()); ok {
		t.Fatal("closed ledger unexpectedly warm")
	}
	s.probes.Wait()
	s.mu.Lock()
	entry := s.sessionUsage.entries["leaf"]
	cold := !entry.warming && !entry.warm
	s.mu.Unlock()
	if !cold || hooks.Load() != 0 {
		t.Fatalf("warm error did not return cold: %+v hooks=%d", entry, hooks.Load())
	}
	// Replace the failed store only after joining the failed warm. A later read
	// retries on demand rather than spinning in the background.
	s.meta = openUsageDailyMeta(t, wsmeta.Options{})
	s.recordTokenUsage(sessionUsageDelta("leaf", "pending", clock.Load(), 3))
	view := warmSessionUsageForTest(t, s, "leaf")
	if view.Cumulative.Input != 3 {
		t.Fatalf("warm retry: %+v", view)
	}
}

func TestSessionUsageWarmReadsAndIngestTouchNoFiles(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	warmSessionUsageForTest(t, s, "self")
	// The metadata store is closed after warm. Cache reads and ingest must still
	// succeed, proving neither operation consults SQLite (the flush is separate).
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		s.recordTokenUsage(sessionUsageDelta("self", fmt.Sprint(i), clock.Load(), 1))
		view, ok := s.sessionSelfUsage("self", clock.Load())
		if !ok || view.Cumulative.Input != int64(i+1) {
			t.Fatalf("hot operation consulted closed ledger: %+v", view)
		}
	}
}

func TestSessionUsageLargeWarmKeepsPendingEventDedup(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	// Cold history can overflow the recent-ID ring while a new turn is pending.
	// The pending turn merged at warm completion must remain a recent event.
	turns := make([]wsmeta.SessionTokenUsageTurn, sessionUsageRecentCap+1)
	for i := range turns {
		turns[i] = wsmeta.SessionTokenUsageTurn{EventID: fmt.Sprintf("disk%d", i), ReplyID: "self", RootReplyID: "self",
			AgentID: "self", Harness: "codex", Model: "gpt-5.4", TsMs: now - 1, InputTokens: 1, Turns: 1}
	}
	if err := meta.FlushHarnessTokenUsage(context.Background(), wsmeta.HarnessTokenUsageFlush{SessionTurns: turns}); err != nil {
		t.Fatal(err)
	}
	delta := sessionUsageDelta("self", "pending", now, 10)
	s.recordTokenUsage(delta)
	view := warmSessionUsageForTest(t, s, "self")
	if view.Cumulative.Input != int64(len(turns))+10 {
		t.Fatalf("large warm: %+v", view)
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.recordTokenUsage(delta)
	after, _ := s.sessionSelfUsage("self", now)
	if after.Cumulative.Input != view.Cumulative.Input {
		t.Fatalf("warm displaced pending dedup: before=%+v after=%+v", view, after)
	}
}

func TestSessionUsageLedgerOnlyMiddleSubtree(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	var turns []wsmeta.SessionTokenUsageTurn
	for _, tc := range []struct {
		id, parent, root string
		input            int64
	}{
		{"leaf", "middle", "top", 2},
		{"grandleaf", "leaf", "top", 3},
		{"sibling", "top", "top", 100},
		{"unrelated", "other", "other", 1000},
	} {
		turns = append(turns, wsmeta.SessionTokenUsageTurn{EventID: tc.id, ReplyID: tc.id, ParentID: tc.parent, RootReplyID: tc.root, Harness: "codex", Model: "gpt-5.4", TsMs: clock.Load(), InputTokens: tc.input, Turns: 1})
	}
	if err := meta.FlushHarnessTokenUsage(context.Background(), wsmeta.HarnessTokenUsageFlush{SessionTurns: turns}); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{dir: s.dir, planUsage: s}
	rr, got := sessionUsageRequest(t, d, "middle", http.MethodGet)
	if rr.Code != 200 || got.DescendantCount != 2 || got.Self.Cumulative.Input != 0 || got.TreeMatrix.Harnesses["codex"].TotalsAll.Input != 5 {
		t.Fatalf("ledger-only middle subtree: %d %+v", rr.Code, got)
	}
	// Crossing from a persisted edge back into registry/pending edges must
	// discover another persisted grandchild at the next frontier.
	if err := WriteRegistration(s.dir, Registration{ReplyID: "zero", ParentReplyID: "grandleaf"}); err != nil {
		t.Fatal(err)
	}
	extra := turns[0]
	extra.EventID, extra.ReplyID, extra.ParentID, extra.InputTokens = "extra", "extra", "zero", 7
	if err := meta.FlushHarnessTokenUsage(context.Background(), wsmeta.HarnessTokenUsageFlush{SessionTurns: []wsmeta.SessionTokenUsageTurn{extra}}); err != nil {
		t.Fatal(err)
	}
	delta := sessionUsageDelta("pending", "pending", clock.Load(), 11)
	delta.ParentID, delta.RootReplyID = "extra", "top"
	s.recordTokenUsage(delta)
	rr, got = sessionUsageRequest(t, d, "middle", http.MethodGet)
	if rr.Code != 200 || got.DescendantCount != 5 || got.TreeMatrix.Harnesses["codex"].TotalsAll.Input != 23 {
		t.Fatalf("mixed-source deeper subtree: %d %+v", rr.Code, got)
	}
	rr, _ = sessionUsageRequest(t, d, "missing", http.MethodGet)
	if rr.Code != 404 {
		t.Fatalf("unknown ledger ID: %d", rr.Code)
	}
}

func TestSessionUsageWarmAggregateWithLargeOldHistory(t *testing.T) {
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	oldCount := wsmeta.SessionTokenUsageWindowRowCap + 100
	turns := make([]wsmeta.SessionTokenUsageTurn, 0, oldCount+4)
	for i := 0; i < oldCount; i++ {
		turns = append(turns, wsmeta.SessionTokenUsageTurn{EventID: fmt.Sprint(i), ReplyID: "self", Harness: "codex", Model: "gpt-5.4", TsMs: now - sessionUsage5hMs - 1, InputTokens: 1, Turns: 1})
	}
	carry := turns[0]
	carry.EventID, carry.TsMs, carry.InputTokens = "carry-source", now-40*24*wsmeta.HarnessUsageBucketMs, 100
	turns = append(turns, carry)
	for i := 0; i < 3; i++ {
		row := turns[0]
		row.EventID, row.TsMs, row.InputTokens = fmt.Sprintf("recent%d", i), now, 2
		turns = append(turns, row)
	}
	if err := meta.FlushHarnessTokenUsage(context.Background(), wsmeta.HarnessTokenUsageFlush{SessionTurns: turns, SessionPruneBeforeMs: harnessTokenRetentionCutoffMs(now)}); err != nil {
		t.Fatal(err)
	}
	view := warmSessionUsageForTest(t, s, "self")
	s.mu.Lock()
	entry := s.sessionUsage.entries["self"]
	rowCount, modelCount, recentCount, bytes := len(entry.rows), len(entry.totals), len(s.sessionUsage.recent), entry.bytes
	s.mu.Unlock()
	if view.Cumulative.Input != int64(oldCount)+106 || view.Rolling5h.Input != 6 || rowCount != 3 || modelCount != 1 || recentCount != 3 || bytes > 4096 {
		t.Fatalf("unbounded/incorrect warm: view=%+v rows=%d models=%d recent=%d bytes=%d", view, rowCount, modelCount, recentCount, bytes)
	}
}

func TestSessionUsageWarmConcurrentPendingAndPersistedRedelivery(t *testing.T) {
	var enabled atomic.Bool
	loaded, releaseLoad := make(chan struct{}), make(chan struct{})
	reconciled, releaseReconcile := make(chan struct{}), make(chan struct{})
	var loadOnce, reconcileOnce, releaseLoadOnce, releaseReconcileOnce sync.Once
	s, meta, clock := sessionUsageFixture(t, wsmeta.Options{Observe: func(stage string) {
		if !enabled.Load() {
			return
		}
		switch stage {
		case "session-usage-snapshot-loaded":
			loadOnce.Do(func() { close(loaded); <-releaseLoad })
		case "session-usage-event-ids-loaded":
			reconcileOnce.Do(func() { close(reconciled); <-releaseReconcile })
		}
	}})
	t.Cleanup(func() {
		releaseLoadOnce.Do(func() { close(releaseLoad) })
		releaseReconcileOnce.Do(func() { close(releaseReconcile) })
		s.probes.Wait()
	})
	now := clock.Load()
	warmSessionUsageForTest(t, s, "hot")
	turns := []wsmeta.SessionTokenUsageTurn{
		{EventID: "old", ReplyID: "self", Harness: "codex", Model: "gpt-5.4", TsMs: now - sessionUsage5hMs - 1, InputTokens: 5, Turns: 1},
		{EventID: "recent", ReplyID: "self", Harness: "codex", Model: "gpt-5.4", TsMs: now, InputTokens: 3, Turns: 1},
	}
	if err := meta.FlushHarnessTokenUsage(context.Background(), wsmeta.HarnessTokenUsageFlush{SessionTurns: turns}); err != nil {
		t.Fatal(err)
	}
	// The old redelivery is outside both the loaded window and recent-ID ring.
	s.recordTokenUsage(sessionUsageDelta("self", "old", turns[0].TsMs, 5))
	s.recordTokenUsage(sessionUsageDelta("self", "pending", now, 7))
	done := make(chan struct{}, 1)
	s.setSessionUsageWarmHook(func(id string) {
		if id == "self" {
			done <- struct{}{}
		}
	})
	enabled.Store(true)
	if _, ok := s.sessionSelfUsage("self", now); ok {
		t.Fatal("cold entry exposed before snapshot")
	}
	wstestutil.WaitSignal(t, "snapshot loaded before publication", loaded)
	hotReturned := make(chan struct{})
	go func() {
		s.recordTokenUsage(sessionUsageDelta("hot", "hot", now, 1))
		s.sessionSelfUsage("hot", now)
		// This persisted duplicate arrives after the disk snapshot.
		s.recordTokenUsage(sessionUsageDelta("self", "recent", now, 3))
		s.recordTokenUsage(sessionUsageDelta("self", "during-load", now, 11))
		close(hotReturned)
	}()
	wstestutil.WaitSignal(t, "hot projection and ingest remain available during warm", hotReturned)
	releaseLoadOnce.Do(func() { close(releaseLoad) })
	wstestutil.WaitSignal(t, "pending batch reconciled before publication", reconciled)
	s.recordTokenUsage(sessionUsageDelta("self", "during-reconcile", now, 13))
	releaseReconcileOnce.Do(func() { close(releaseReconcile) })
	wstestutil.WaitSignal(t, "complete warm published", done)
	s.probes.Wait()
	s.setSessionUsageWarmHook(nil)
	view, ok := s.sessionSelfUsage("self", now)
	if !ok || view.Cumulative.Input != 39 || view.Rolling5h.Input != 34 {
		t.Fatalf("warm lost or doubled concurrent turns: %+v warm=%v", view, ok)
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	delete(s.sessionUsage.entries, "self")
	s.mu.Unlock()
	// Eviction preserves the admission cooldown; advance the fixture clock.
	clock.Add(60_001)
	rewarmed := warmSessionUsageForTest(t, s, "self")
	// Pending-map and ledger order can change floating-point pricing's last bit.
	if math.Abs(view.Cumulative.PricedUSD-rewarmed.Cumulative.PricedUSD) > 1e-12 ||
		math.Abs(view.Rolling5h.PricedUSD-rewarmed.Rolling5h.PricedUSD) > 1e-12 {
		t.Fatalf("flush/rewarm changed pricing: %+v -> %+v", view, rewarmed)
	}
	view.Cumulative.PricedUSD, rewarmed.Cumulative.PricedUSD = 0, 0
	view.Rolling5h.PricedUSD, rewarmed.Rolling5h.PricedUSD = 0, 0
	if !reflect.DeepEqual(view, rewarmed) {
		t.Fatalf("flush/rewarm changed exact token totals: %+v -> %+v", view, rewarmed)
	}
}
