package wsdashboard

import (
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"strings"
	"testing"
	"time"
)

func TestSessionUsageSummary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		totals tokenMatrixTotals
		hit    float64
		priced bool
	}{
		{"empty", tokenMatrixTotals{}, 0, false},
		{"output only", tokenMatrixTotals{Output: 2}, 0, true},
		{"fully priced", tokenMatrixTotals{Input: 20, CacheRead: 60, CacheWrite: 20, PricedUSD: 1.25}, 60, true},
		{"partial", tokenMatrixTotals{Input: 20, CacheRead: 60, CacheWrite: 20, UnpricedTokens: 1}, 60, false},
		{"unknown model", tokenMatrixTotals{Input: 8, UnpricedTokens: 8, UnmatchedModelRows: 1}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newAgentUsageSummary(tc.totals)
			if v.CacheHitPct != tc.hit || v.Priced != tc.priced || v.USD != tc.totals.PricedUSD || v.Input != tc.totals.Input || v.Output != tc.totals.Output || v.CacheRead != tc.totals.CacheRead || v.CacheWrite != tc.totals.CacheWrite {
				t.Fatalf("%+v", v)
			}
		})
	}
}

func TestSessionUsageContextBarHUDOverviewProjection(t *testing.T) {
	s, _, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	s.recordTokenUsage(sessionUsageDelta("self", "self-event", now, 20))
	s.recordTokenUsage(sessionUsageDelta("child", "child-event", now, 90))
	// Block the ledger warm at its flush boundary: projections must still return.
	s.usageFlushMu.Lock()
	locked := true
	defer func() {
		if locked {
			s.usageFlushMu.Unlock()
		}
	}()
	bar := &ContextBar{}
	s.projectContextUsage(bar, "self", now)
	nodes := []HUDNode{{ReplyID: "child"}, {Native: true, ReplyID: "self"}}
	s.projectHUDUsage(nodes, now)
	if bar.SelfCumulative != nil || bar.SelfRolling5h != nil || bar.SelfRolling5hBins != nil || nodes[0].Usage != nil || nodes[1].Usage != nil {
		t.Fatal("cold projection exposed usage")
	}
	raw, _ := json.Marshal(nodes)
	if strings.Contains(string(raw), "\"usage\"") {
		t.Fatal(string(raw))
	}
	done := make(chan struct{}, 2)
	s.setSessionUsageWarmHook(func(string) { done <- struct{}{} })
	s.usageFlushMu.Unlock()
	locked = false
	wstestutil.WaitSignal(t, "first projection warm", done)
	wstestutil.WaitSignal(t, "second projection warm", done)
	s.probes.Wait()
	// Warm projections must succeed even while ledger reads cannot pass.
	s.usageFlushMu.Lock()
	locked = true
	s.projectContextUsage(bar, "self", now)
	s.projectHUDUsage(nodes, now)
	p := overviewProjection{d: &Daemon{planUsage: s}, snaps: map[string]*wslive.Snapshot{}, records: map[string]AgentRecordSnapshot{}}
	item, _ := p.item("child")
	if bar.SelfCumulative == nil || bar.SelfCumulative.Input != 20 || bar.SelfRolling5h.Input != 20 || len(bar.SelfRolling5hBins) != 20 {
		t.Fatalf("%+v", bar)
	}
	if nodes[0].Usage == nil || nodes[0].Usage.Input != 90 || !nodes[0].Usage.Priced || nodes[1].Usage != nil || item.Usage == nil || *item.Usage != *nodes[0].Usage {
		t.Fatalf("%+v %+v", nodes, item)
	}
	raw, _ = json.Marshal(item)
	if !strings.Contains(string(raw), "\"usage\":") {
		t.Fatal(string(raw))
	}
	s.usageFlushMu.Unlock()
	locked = false
}

func TestSessionUsageWarmStormBound(t *testing.T) {
	s, _, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	warms := 0
	s.setSessionUsageWarmHook(func(string) { warms++ })
	// Join every warm before continuing so this also covers the worst-case
	// eviction order of a render larger than the idle resident budget.
	for pass := 0; pass < 3; pass++ {
		for i := 0; i < sessionUsageViewedCap+20; i++ {
			s.sessionSelfUsage(fmt.Sprintf("session-%d", i), now)
			s.probes.Wait()
		}
	}
	if warms != sessionUsageViewedCap+20 {
		t.Fatalf("warm storm: %d", warms)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sessionUsage.entries) > sessionUsageViewedCap {
		t.Fatal("idle entry cap exceeded")
	}
}

func TestSessionUsageWarmRefresh(t *testing.T) {
	b := newBroker(&streamStats{})
	b.after = func(_ time.Duration, _ func()) {}
	d := &Daemon{broker: b}
	sub, cancel := b.subscribe()
	defer cancel()
	d.sessionUsageWarmed("self")
	wstestutil.WaitSignal(t, "warm page refresh", sub.ch)
	if b.changed["self"] != 1 || b.seq != 1 {
		t.Fatalf("unexpected wakes: %+v", b.changed)
	}
	b.flushWake("self")
	select {
	case <-sub.ch:
		t.Fatal("duplicate warm refresh")
	default:
	}
}

// A page can depend on both the warmed child and several ancestors. A single
// completion publishes all dependency tokens but sends only one signal.
func TestSessionUsageWarmRefreshCoalescesAncestors(t *testing.T) {
	b := newBroker(&streamStats{})
	sub, cancel := b.subscribe()
	defer cancel()
	sub.deps = map[string]bool{"child": true, "parent": true, "root": true}
	unrelated, stop := b.subscribe()
	defer stop()
	unrelated.deps = map[string]bool{"other": true}
	b.wakeUsagePages(map[string]bool{"child": true, "parent": true, "root": true})
	wstestutil.WaitSignal(t, "coalesced ancestry refresh", sub.ch)
	if b.stats.Signals.Load() != 1 {
		t.Fatalf("signals: %d", b.stats.Signals.Load())
	}
	for _, id := range []string{"child", "parent", "root"} {
		if b.changed[id] != 1 {
			t.Fatalf("missing dependency frontier: %s", id)
		}
	}
	select {
	case <-unrelated.ch:
		t.Fatal("unrelated page woke")
	default:
	}
}

func TestSessionUsageOverviewColdListDoesNotWarm(t *testing.T) {
	s, _, clock := sessionUsageFixture(t, wsmeta.Options{})
	warms := 0
	s.setSessionUsageWarmHook(func(string) { warms++ })
	p := overviewProjection{d: &Daemon{planUsage: s}, snaps: map[string]*wslive.Snapshot{}, records: map[string]AgentRecordSnapshot{}}
	for pass := 0; pass < 3; pass++ {
		clock.Add(61_000)
		for i := 0; i < sessionUsageViewedCap+20; i++ {
			item, _ := p.item(fmt.Sprintf("ended-%d", i))
			if item.Usage != nil {
				t.Fatal("cold row exposed usage")
			}
		}
		s.probes.Wait()
	}
	s.mu.Lock()
	entries, admissions := len(s.sessionUsage.entries), len(s.sessionUsage.rewarmAfter)
	s.mu.Unlock()
	if warms != 0 || entries != 0 || admissions != 0 {
		t.Fatalf("warms=%d entries=%d admissions=%d", warms, entries, admissions)
	}
	s.recordTokenUsage(sessionUsageDelta("target", "event", clock.Load(), 17))
	warmSessionUsageForTest(t, s, "target")
	item, _ := p.item("target")
	if item.Usage == nil || item.Usage.Input != 17 {
		t.Fatalf("cached usage missing: %+v", item)
	}
}
