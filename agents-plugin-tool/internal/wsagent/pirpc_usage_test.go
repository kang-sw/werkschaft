package wsagent

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

const piUsageEmpiricalMessageLine = `{"type":"message_end","message":{"role":"assistant","responseId":"gen-empirical-1","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","content":[{"type":"text","text":"hi"}],"usage":{"input":296,"output":3,"cacheRead":256,"cacheWrite":0,"totalTokens":555,"cost":{"input":0.0001776,"output":0.000009,"cacheRead":0.00003072,"cacheWrite":0,"total":0.00001126,"totalFromProvider":true}},"stopReason":"stop","timestamp":1700000001234}}`

func piUsageOpenRouterMapper() *pirpcMapper {
	m := newPiRPCMapper("pi-s1", "", false)
	m.provider = "openrouter"
	m.model = "deepseek/deepseek-v4.1-flash-1214"
	return m
}

func piUsageOneDelta(t *testing.T, evs []Event) TokenUsageDelta {
	t.Helper()
	deltas := collectTokenUsages(evs)
	if len(deltas) != 1 {
		t.Fatalf("emitted %d deltas, want 1: %+v", len(deltas), deltas)
	}
	return deltas[0]
}

func piUsageOptionalFloat(t *testing.T, name string, p *float64, present bool, want float64) {
	t.Helper()
	if !present {
		if p != nil {
			t.Errorf("%s = %v, want absent", name, *p)
		}
		return
	}
	if p == nil || *p != want {
		t.Errorf("%s = %v (present=%v), want %v", name, p, p != nil, want)
	}
}

func piUsageOptionalBool(t *testing.T, name string, p *bool, present bool, want bool) {
	t.Helper()
	if !present {
		if p != nil {
			t.Errorf("%s = %v, want absent", name, *p)
		}
		return
	}
	if p == nil || *p != want {
		t.Errorf("%s = %v (present=%v), want %v", name, p, p != nil, want)
	}
}

func piUsageEmitThroughRunner(t *testing.T, deltas []TokenUsageDelta, seq uint64) []TokenUsageDelta {
	t.Helper()
	var got []TokenUsageDelta
	r := NewRunner(Options{
		Now:          func() time.Time { return time.UnixMilli(7777) },
		OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) },
	})
	c := &conv{
		r:   r,
		rec: Record{Root: "/session/root", ReplyID: "child", HolderID: "holder", Backend: BackendPiRPC, AccountSlotID: "slot-work", Model: "fallback-model", Parent: &ParentRef{ReplyID: "root"}},
	}
	c.emitTokenUsages(seq, deltas)
	return got
}

func TestPiRPCUsageMessageAndCompactionThroughRunner(t *testing.T) {
	t.Parallel()
	m := newPiRPCMapper("pi-s1", "", false)
	m.now = func() int64 { return 1700000999000 }

	msgEvs := m.mapLine([]byte(piUsageEmpiricalMessageLine), nopReplies{})
	msg := piUsageOneDelta(t, msgEvs)
	if msg.Harness != BackendPiRPC || msg.Provider != "openrouter" || msg.Model != "openrouter/deepseek/deepseek-v4.1-flash-1214" ||
		msg.EventKind != piUsageEventMessage || !msg.At.Equal(time.UnixMilli(1700000001234)) || msg.Input != 296 || msg.Output != 3 || msg.CacheRead != 256 || msg.CacheWrite != 0 {
		t.Fatalf("message delta = %+v", msg)
	}
	if !strings.HasPrefix(msg.EventID, piUsageSourcePrefix) || len(msg.EventID) != len(piUsageSourcePrefix)+64 {
		t.Fatalf("message event id = %q", msg.EventID)
	}

	compLine := `{"type":"compaction_end","reason":"overflow","willRetry":false,"timestamp":1700000998000,"wsObservedAt":1700000999000,"wsUsageID":"stamp-ignored","result":{"summary":"brief","tokensBefore":52000,"responseId":"resp-comp-1","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","timestamp":1700000002222,"usage":{"input":1200,"output":30,"cacheRead":0,"cacheWrite":256,"totalTokens":1486,"cost":{"input":0.00072,"output":0.00009,"cacheWrite":0.00003072,"total":0.00004444,"totalFromProvider":true}}}}`
	compEvs := m.mapLine([]byte(compLine), nopReplies{})
	comp := piUsageOneDelta(t, compEvs)
	if comp.Harness != BackendPiRPC || comp.Provider != "openrouter" || comp.Model != "openrouter/deepseek/deepseek-v4.1-flash-1214" ||
		comp.EventKind != piUsageEventCompaction || !comp.At.Equal(time.UnixMilli(1700000002222)) || comp.Input != 1200 || comp.Output != 30 || comp.CacheRead != 0 || comp.CacheWrite != 256 {
		t.Fatalf("compaction delta = %+v", comp)
	}
	if comp.EventID == msg.EventID || !strings.HasPrefix(comp.EventID, piUsageSourcePrefix) || len(comp.EventID) != len(piUsageSourcePrefix)+64 {
		t.Fatalf("compaction event id = %q, message id = %q", comp.EventID, msg.EventID)
	}
	sawCompact := false
	for _, ev := range compEvs {
		if ev.Live != nil && ev.Live.Phase == "end" && ev.Live.Trigger == "auto" {
			sawCompact = true
		}
	}
	if !sawCompact {
		t.Fatalf("compaction events = %+v", compEvs)
	}

	msgRan := piUsageEmitThroughRunner(t, []TokenUsageDelta{msg}, 5)
	if len(msgRan) != 1 {
		t.Fatalf("runner emitted %d message deltas, want 1", len(msgRan))
	}
	rm := msgRan[0]
	if rm.ReplyID != "child" || rm.AgentID != "child" || rm.ParentID != "root" || rm.RootReplyID != "root" || rm.ProjectRoot != "/session/root" ||
		rm.Harness != BackendPiRPC || !rm.SourceEventTokenUsage || rm.AccountKey != "slot-work" || rm.Model != msg.Model || rm.Provider != msg.Provider ||
		rm.EventKind != msg.EventKind || rm.EventID != msg.EventID || !rm.At.Equal(msg.At) ||
		rm.Input != msg.Input || rm.Output != msg.Output || rm.CacheRead != msg.CacheRead || rm.CacheWrite != msg.CacheWrite {
		t.Fatalf("runner message delta = %+v, want source %+v", rm, msg)
	}
	piUsageOptionalFloat(t, "runner message cost total", rm.Cost.Total, true, 0.00001126)
	piUsageOptionalBool(t, "runner message totalFromProvider", rm.Cost.TotalFromProvider, true, true)

	compRan := piUsageEmitThroughRunner(t, []TokenUsageDelta{comp}, 6)
	if len(compRan) != 1 {
		t.Fatalf("runner emitted %d compaction deltas, want 1", len(compRan))
	}
	rc := compRan[0]
	if rc.ReplyID != "child" || rc.AgentID != "child" || rc.ParentID != "root" || rc.RootReplyID != "root" || rc.ProjectRoot != "/session/root" ||
		rc.Harness != BackendPiRPC || !rc.SourceEventTokenUsage || rc.AccountKey != "slot-work" || rc.Model != comp.Model || rc.Provider != comp.Provider ||
		rc.EventKind != comp.EventKind || rc.EventID != comp.EventID || !rc.At.Equal(comp.At) ||
		rc.Input != comp.Input || rc.Output != comp.Output || rc.CacheRead != comp.CacheRead || rc.CacheWrite != comp.CacheWrite {
		t.Fatalf("runner compaction delta = %+v, want source %+v", rc, comp)
	}
	piUsageOptionalFloat(t, "runner compaction cost total", rc.Cost.Total, true, 0.00004444)
	piUsageOptionalBool(t, "runner compaction totalFromProvider", rc.Cost.TotalFromProvider, true, true)
}

func TestPiRPCCostEmpiricalProviderTotalIsNotComponentSum(t *testing.T) {
	t.Parallel()
	m := piUsageOpenRouterMapper()
	evs := m.mapLine([]byte(piUsageEmpiricalMessageLine), nopReplies{})
	d := piUsageOneDelta(t, evs)
	piUsageOptionalFloat(t, "provider total", d.Cost.Total, true, 0.00001126)
	piUsageOptionalFloat(t, "component input", d.Cost.Input, true, 0.0001776)
	piUsageOptionalFloat(t, "component output", d.Cost.Output, true, 0.000009)
	piUsageOptionalFloat(t, "component cacheRead", d.Cost.CacheRead, true, 0.00003072)
	piUsageOptionalFloat(t, "component cacheWrite", d.Cost.CacheWrite, true, 0)
	piUsageOptionalBool(t, "totalFromProvider", d.Cost.TotalFromProvider, true, true)

	componentSum := *d.Cost.Input + *d.Cost.Output + *d.Cost.CacheRead + *d.Cost.CacheWrite
	if math.Abs(componentSum-0.00021732) > 1e-12 {
		t.Fatalf("component sum = %.12f, want 0.00021732", componentSum)
	}
	if *d.Cost.Total == componentSum || *d.Cost.Total > componentSum/19 {
		t.Fatalf("provider total %v must not be the ~19x component sum %v", *d.Cost.Total, componentSum)
	}
	if ratio := componentSum / *d.Cost.Total; ratio <= 19 {
		t.Fatalf("component sum/total ratio = %.3f, want > 19", ratio)
	}

	var liveFound bool
	var liveUSD float64
	var liveEstimate bool
	for _, ev := range evs {
		if ev.Live != nil && ev.Live.Cost != nil {
			liveFound, liveUSD, liveEstimate = true, ev.Live.Cost.USD, ev.Live.Cost.Estimate
		}
	}
	if !liveFound || math.Abs(liveUSD-0.00001126) > 1e-12 || liveEstimate {
		t.Fatalf("live provider-actual cost = found:%v usd:%v estimate:%v", liveFound, liveUSD, liveEstimate)
	}
}

func TestPiRPCCostFlagsNullablesAndZeroPresence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		usage         string
		emitted       bool
		hasTotal      bool
		total         float64
		hasInput      bool
		input         float64
		hasOutput     bool
		output        float64
		hasCacheRead  bool
		cacheRead     float64
		hasCacheWrite bool
		cacheWrite    float64
		hasFlag       bool
		flag          bool
		hasLiveCost   bool
		liveEstimate  bool
		liveCostUSD   float64
	}{
		{
			name:     "provider_true",
			usage:    `{"input":10,"output":2,"cacheRead":3,"cacheWrite":4,"totalTokens":19,"cost":{"total":0.5,"input":0.2,"output":0.1,"cacheRead":0.05,"cacheWrite":0.01,"totalFromProvider":true}}`,
			emitted:  true,
			hasTotal: true, total: 0.5,
			hasInput: true, input: 0.2,
			hasOutput: true, output: 0.1,
			hasCacheRead: true, cacheRead: 0.05,
			hasCacheWrite: true, cacheWrite: 0.01,
			hasFlag: true, flag: true,
			hasLiveCost: true, liveEstimate: false, liveCostUSD: 0.5,
		},
		{
			name:     "provider_false",
			usage:    `{"input":10,"output":2,"cacheRead":3,"cacheWrite":4,"totalTokens":19,"cost":{"total":0.5,"totalFromProvider":false}}`,
			emitted:  true,
			hasTotal: true, total: 0.5,
			hasFlag: true, flag: false,
			hasLiveCost: true, liveEstimate: true, liveCostUSD: 0.5,
		},
		{
			name:     "flag_absent",
			usage:    `{"input":10,"output":2,"cacheRead":3,"cacheWrite":4,"totalTokens":19,"cost":{"total":0.5}}`,
			emitted:  true,
			hasTotal: true, total: 0.5,
			hasLiveCost: true, liveEstimate: true, liveCostUSD: 0.5,
		},
		{
			name:     "nullable_components",
			usage:    `{"input":10,"output":2,"cacheRead":3,"cacheWrite":4,"totalTokens":19,"cost":{"total":1.25}}`,
			emitted:  true,
			hasTotal: true, total: 1.25,
			hasLiveCost: true, liveEstimate: true, liveCostUSD: 1.25,
		},
		{
			name:     "explicit_zero_components",
			usage:    `{"input":10,"output":2,"cacheRead":3,"cacheWrite":4,"totalTokens":19,"cost":{"total":0,"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalFromProvider":true}}`,
			emitted:  true,
			hasTotal: true, total: 0,
			hasInput: true, input: 0,
			hasOutput: true, output: 0,
			hasCacheRead: true, cacheRead: 0,
			hasCacheWrite: true, cacheWrite: 0,
			hasFlag: true, flag: true,
			hasLiveCost: true, liveEstimate: false, liveCostUSD: 0,
		},
		{
			name:     "absent_total_components_only",
			usage:    `{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"input":0.1,"totalFromProvider":true}}`,
			emitted:  true,
			hasInput: true, input: 0.1,
			hasFlag: true, flag: true,
		},
		{
			name:     "cost_only_explicit_zero_total",
			usage:    `{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"total":0,"totalFromProvider":true}}`,
			emitted:  true,
			hasTotal: true, total: 0,
			hasFlag: true, flag: true,
		},
		{
			name:    "zero_tokens_without_cost",
			usage:   `{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0}`,
			emitted: false,
		},
		{
			name:    "absent_cost_nonzero_tokens",
			usage:   `{"input":5,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":7}`,
			emitted: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := piUsageOpenRouterMapper()
			line := `{"type":"message_end","message":{"role":"assistant","responseId":"resp-` + tc.name + `","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","usage":` + tc.usage + `,"timestamp":1700000001234}}`
			evs := m.mapLine([]byte(line), nopReplies{})
			deltas := collectTokenUsages(evs)
			if !tc.emitted {
				if len(deltas) != 0 {
					t.Fatalf("emitted %d deltas, want none: %+v", len(deltas), deltas)
				}
				return
			}
			if len(deltas) != 1 {
				t.Fatalf("emitted %d deltas, want 1: %+v", len(deltas), deltas)
			}
			d := deltas[0]
			piUsageOptionalFloat(t, "total", d.Cost.Total, tc.hasTotal, tc.total)
			piUsageOptionalFloat(t, "input", d.Cost.Input, tc.hasInput, tc.input)
			piUsageOptionalFloat(t, "output", d.Cost.Output, tc.hasOutput, tc.output)
			piUsageOptionalFloat(t, "cacheRead", d.Cost.CacheRead, tc.hasCacheRead, tc.cacheRead)
			piUsageOptionalFloat(t, "cacheWrite", d.Cost.CacheWrite, tc.hasCacheWrite, tc.cacheWrite)
			piUsageOptionalBool(t, "totalFromProvider", d.Cost.TotalFromProvider, tc.hasFlag, tc.flag)
			var liveFound bool
			var liveUSD float64
			var liveEstimate bool
			for _, ev := range evs {
				if ev.Live != nil && ev.Live.Cost != nil {
					liveFound, liveUSD, liveEstimate = true, ev.Live.Cost.USD, ev.Live.Cost.Estimate
				}
			}
			if liveFound != tc.hasLiveCost || tc.hasLiveCost && (liveUSD != tc.liveCostUSD || liveEstimate != tc.liveEstimate) {
				t.Fatalf("live cost = found:%v usd:%v estimate:%v, want found:%v usd:%v estimate:%v", liveFound, liveUSD, liveEstimate, tc.hasLiveCost, tc.liveCostUSD, tc.liveEstimate)
			}
		})
	}
}

func TestPiRPCUsageSessionStatsAndReplayNeverDoubleCount(t *testing.T) {
	t.Parallel()
	m := newPiRPCMapper("pi-s1", "", false)
	first := piUsageOneDelta(t, m.mapLine([]byte(piUsageEmpiricalMessageLine), nopReplies{}))
	if first.Input != 296 || first.Output != 3 || first.CacheRead != 256 {
		t.Fatalf("message delta = %+v", first)
	}
	statsLine := `{"id":"st1","type":"response","command":"get_session_stats","success":true,"data":{"sessionId":"pi-s1","tokens":{"input":5312,"output":108,"cacheRead":0,"cacheWrite":0,"total":5420},"cost":0.011704,"contextUsage":{"tokens":1107,"contextWindow":500000,"percent":0.2214}}}`
	for i := 0; i < 3; i++ {
		statsEvs := m.mapLine([]byte(statsLine), nopReplies{})
		if deltas := collectTokenUsages(statsEvs); len(deltas) != 0 {
			t.Fatalf("stats response %d emitted token deltas: %+v", i, deltas)
		}
	}

	compLine := `{"type":"compaction_end","reason":"manual","result":{"summary":"brief","usage":{"input":50,"output":5,"cacheRead":0,"cacheWrite":0,"totalTokens":55,"cost":{"total":0.0001,"totalFromProvider":true}},"responseId":"resp-comp-stats","timestamp":1700000002222}}`
	comp := piUsageOneDelta(t, m.mapLine([]byte(compLine), nopReplies{}))
	if comp.Input != 50 || comp.Output != 5 || comp.EventKind != piUsageEventCompaction {
		t.Fatalf("compaction delta = %+v", comp)
	}

	replayed := piUsageOneDelta(t, m.mapLine([]byte(piUsageEmpiricalMessageLine), nopReplies{}))
	if replayed.EventID != first.EventID || replayed.Harness != first.Harness || replayed.Provider != first.Provider ||
		replayed.Model != first.Model || replayed.EventKind != first.EventKind || !replayed.At.Equal(first.At) {
		t.Fatalf("replayed message identity changed: first=%+v replay=%+v", first, replayed)
	}

	var recorded []TokenUsageDelta
	r := NewRunner(Options{OnTokenUsage: func(d TokenUsageDelta) { recorded = append(recorded, d) }})
	c := &conv{r: r, rec: Record{ReplyID: "child", HolderID: "holder", Backend: BackendPiRPC, Model: "fallback"}}
	c.handle(Event{Replay: true, TokenUsages: []TokenUsageDelta{first, comp}})
	if len(recorded) != 0 {
		t.Fatalf("replayed token usages emitted %d live callbacks: %+v", len(recorded), recorded)
	}
}

func TestPiRPCUsageIdentityOpenRouterAndUnconstrainedSlug(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                        string
		activeProvider, activeModel string
		wireProvider, wireModel     string
		wantProvider, wantModel     string
	}{
		{"explicit_openrouter", "", "", "openrouter", "deepseek/deepseek-v4.1-flash-1214", "openrouter", "openrouter/deepseek/deepseek-v4.1-flash-1214"},
		{"legacy_openrouter_vendor", "", "", "openrouter/deepseek", "deepseek-v4.1-flash-1214", "openrouter", "openrouter/deepseek/deepseek-v4.1-flash-1214"},
		{"unconstrained_slug", "", "", "", "deepseek/deepseek-v4.1-flash-1214", "", "deepseek/deepseek-v4.1-flash-1214"},
		{"explicit_non_openrouter_provider", "", "", "deepseek", "deepseek-v4.1-flash-1214", "deepseek", "deepseek-v4.1-flash-1214"},
		{"active_openrouter_fallback", "openrouter", "deepseek/deepseek-v4.1-flash-1214", "", "", "openrouter", "openrouter/deepseek/deepseek-v4.1-flash-1214"},
		{"openrouter_active_model_fallback", "openrouter", "openrouter/deepseek/deepseek-v4.1-flash-1214", "openrouter", "", "openrouter", "openrouter/deepseek/deepseek-v4.1-flash-1214"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, model := piUsageIdentity(tc.activeProvider, tc.activeModel, tc.wireProvider, tc.wireModel)
			if provider != tc.wantProvider || model != tc.wantModel {
				t.Fatalf("identity = (%q, %q), want (%q, %q)", provider, model, tc.wantProvider, tc.wantModel)
			}
		})
	}

	mUnconstrained := newPiRPCMapper("pi-s1", "", false)
	unconstrained := piUsageOneDelta(t, mUnconstrained.mapLine([]byte(`{"type":"message_end","message":{"role":"assistant","responseId":"r-slug","model":"deepseek/deepseek-v4.1-flash-1214","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"timestamp":1700000001234}}`), nopReplies{}))
	if unconstrained.Provider != "" || unconstrained.Model != "deepseek/deepseek-v4.1-flash-1214" {
		t.Fatalf("unconstrained slug inferred identity: %+v", unconstrained)
	}
	mExplicit := newPiRPCMapper("pi-s1", "", false)
	explicit := piUsageOneDelta(t, mExplicit.mapLine([]byte(`{"type":"message_end","message":{"role":"assistant","responseId":"r-openrouter","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"timestamp":1700000001234}}`), nopReplies{}))
	if explicit.Provider != "openrouter" || explicit.Model != "openrouter/deepseek/deepseek-v4.1-flash-1214" {
		t.Fatalf("explicit openrouter identity = %+v", explicit)
	}

	idA := piUsageStableEventID(piUsageEventMessage, "openrouter", "ab", "c")
	idB := piUsageStableEventID(piUsageEventMessage, "openrouter", "a", "bc")
	idComp := piUsageStableEventID(piUsageEventCompaction, "openrouter", "ab", "c")
	idOtherProvider := piUsageStableEventID(piUsageEventMessage, "", "ab", "c")
	if idA != piUsageStableEventID(piUsageEventMessage, "openrouter", "ab", "other") {
		t.Fatal("response id must win over changed SDK id")
	}
	if idA == idB || idA == idComp || idA == idOtherProvider {
		t.Fatalf("stable ids collided: A=%s B=%s comp=%s other=%s", idA, idB, idComp, idOtherProvider)
	}
	if len(idA) != len(piUsageSourcePrefix)+64 || !strings.HasPrefix(idA, piUsageSourcePrefix) {
		t.Fatalf("stable id shape = %q", idA)
	}
}

func TestPiRPCUsageTimestampReplayRetriesAndHolderFallback(t *testing.T) {
	t.Parallel()
	t.Run("wire_timestamp_preferred_over_sdk_observed_at", func(t *testing.T) {
		m := newPiRPCMapper("pi-s1", "", false)
		m.now = func() int64 { return 1700000009000 }
		line := `{"type":"message_end","wsUsageID":"ws-ts","wsObservedAt":1700000009000,"message":{"role":"assistant","responseId":"resp-ts","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"timestamp":1700000001000}}`
		d := piUsageOneDelta(t, m.mapLine([]byte(line), nopReplies{}))
		if !d.At.Equal(time.UnixMilli(1700000001000)) {
			t.Fatalf("wire timestamp not preferred: at=%v", d.At)
		}
	})

	t.Run("compaction_timestamp_fallbacks", func(t *testing.T) {
		m := newPiRPCMapper("pi-s1", "", false)
		m.now = func() int64 { return 1700000019000 }
		for _, tc := range []struct {
			name string
			line string
			want int64
		}{
			{
				name: "result_timestamp_first",
				line: `{"type":"compaction_end","reason":"manual","timestamp":1700000004444,"wsObservedAt":1700000005555,"result":{"usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"timestamp":1700000003333,"responseId":"comp-ts-1"}}`,
				want: 1700000003333,
			},
			{
				name: "envelope_timestamp_second",
				line: `{"type":"compaction_end","reason":"manual","timestamp":1700000006666,"wsObservedAt":1700000005555,"result":{"usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"responseId":"comp-ts-2"}}`,
				want: 1700000006666,
			},
			{
				name: "sdk_observed_at_third",
				line: `{"type":"compaction_end","reason":"manual","wsObservedAt":1700000007777,"result":{"usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"responseId":"comp-ts-3"}}`,
				want: 1700000007777,
			},
		} {
			d := piUsageOneDelta(t, m.mapLine([]byte(tc.line), nopReplies{}))
			if !d.At.Equal(time.UnixMilli(tc.want)) {
				t.Fatalf("%s: at=%v want %d", tc.name, d.At, tc.want)
			}
		}
	})

	t.Run("sdk_observed_replay_after_180d_with_reset_counters", func(t *testing.T) {
		oldMS := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli()
		futureNow := time.UnixMilli(oldMS).Add(200 * 24 * time.Hour).UnixMilli()
		line := fmt.Sprintf(`{"type":"message_end","wsUsageID":"stamp-old","wsObservedAt":%d,"message":{"role":"assistant","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12}}}`, oldMS)
		liveMapper := newPiRPCMapper("pi-s1", "", false)
		liveMapper.now = func() int64 { return oldMS + 1000 }
		live := piUsageOneDelta(t, liveMapper.mapLineSeq([]byte(line), nopReplies{}, 7))
		if !live.At.Equal(time.UnixMilli(oldMS)) {
			t.Fatalf("live SDK observed fallback at=%v want %d", live.At, oldMS)
		}

		replayMapper := newPiRPCMapper("pi-s1", "", false)
		replayMapper.now = func() int64 { return futureNow }
		replay := piUsageOneDelta(t, replayMapper.mapLineSeq([]byte(line), silentReplies{}, 0))
		if replay.EventID != live.EventID || !strings.HasPrefix(replay.EventID, piUsageSourcePrefix) {
			t.Fatalf("replay event id=%q live=%q", replay.EventID, live.EventID)
		}
		if !replay.At.Equal(time.UnixMilli(oldMS)) {
			t.Fatalf("replay re-dated >180d event: at=%v want %d", replay.At, oldMS)
		}
	})

	t.Run("legacy_replay_never_uses_replay_clock", func(t *testing.T) {
		future := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
		line := `{"type":"message_end","message":{"role":"assistant","responseId":"resp-legacy","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12}}}`
		m := newPiRPCMapper("pi-s1", "", false)
		m.now = func() int64 { return future.UnixMilli() }
		live := piUsageOneDelta(t, m.mapLineSeq([]byte(line), nopReplies{}, 0))
		if !live.At.Equal(future) {
			t.Fatalf("live mapper timestamp = %v, want %v", live.At, future)
		}
		replay := piUsageOneDelta(t, m.mapLineSeq([]byte(line), silentReplies{}, 0))
		if !replay.At.IsZero() {
			t.Fatalf("legacy replay was re-dated to %v", replay.At)
		}
		if replay.EventID != live.EventID || replay.EventID == "" {
			t.Fatalf("legacy response id replay id=%q live=%q", replay.EventID, live.EventID)
		}
	})

	t.Run("repeated_response_id_changed_sdk_id", func(t *testing.T) {
		m := newPiRPCMapper("pi-s1", "", false)
		line := func(responseID, stamp string, ts int64) string {
			rid := ""
			if responseID != "" {
				rid = `"responseId":"` + responseID + `",`
			}
			return fmt.Sprintf(`{"type":"message_end","wsUsageID":%q,"message":{"role":"assistant",%s"provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"timestamp":%d}}`, stamp, rid, ts)
		}
		first := piUsageOneDelta(t, m.mapLine([]byte(line("resp-shared", "sdk-1", 1700000001000)), nopReplies{}))
		second := piUsageOneDelta(t, m.mapLine([]byte(line("resp-shared", "sdk-2", 1700000002000)), nopReplies{}))
		if first.EventID != second.EventID || first.EventID == "" {
			t.Fatalf("response id not preferred over changed SDK id: %q vs %q", first.EventID, second.EventID)
		}
		sdkA := piUsageOneDelta(t, m.mapLine([]byte(line("", "sdk-only-a", 1700000003000)), nopReplies{}))
		sdkAReplay := piUsageOneDelta(t, m.mapLine([]byte(line("", "sdk-only-a", 1700000003000)), nopReplies{}))
		sdkB := piUsageOneDelta(t, m.mapLine([]byte(line("", "sdk-only-b", 1700000004000)), nopReplies{}))
		if sdkA.EventID == "" || sdkA.EventID != sdkAReplay.EventID || sdkA.EventID == sdkB.EventID {
			t.Fatalf("sdk fallback ids A=%q A2=%q B=%q", sdkA.EventID, sdkAReplay.EventID, sdkB.EventID)
		}
	})

	t.Run("distinct_retries_and_event_kinds", func(t *testing.T) {
		m := newPiRPCMapper("pi-s1", "", false)
		line := func(responseID string, ts int64) string {
			return fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","responseId":%q,"provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12},"timestamp":%d}}`, responseID, ts)
		}
		retry1 := piUsageOneDelta(t, m.mapLine([]byte(line("resp-retry-1", 1700000001000)), nopReplies{}))
		retry2 := piUsageOneDelta(t, m.mapLine([]byte(line("resp-retry-2", 1700000002000)), nopReplies{}))
		if retry1.EventID == "" || retry1.EventID == retry2.EventID {
			t.Fatalf("retry event ids not distinct: %q vs %q", retry1.EventID, retry2.EventID)
		}
		compLine := `{"type":"compaction_end","reason":"manual","result":{"summary":"s","responseId":"resp-retry-1","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","timestamp":1700000003000,"usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"totalTokens":12}}}`
		comp := piUsageOneDelta(t, m.mapLine([]byte(compLine), nopReplies{}))
		if comp.EventID == retry1.EventID {
			t.Fatalf("message and compaction ids collided: %q", comp.EventID)
		}
	})

	t.Run("holder_fallback_and_generic_identity", func(t *testing.T) {
		var got []TokenUsageDelta
		r := NewRunner(Options{
			Now:          func() time.Time { return time.UnixMilli(1234) },
			OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) },
		})
		c := &conv{r: r, rec: Record{ReplyID: "child", HolderID: "holder", Backend: BackendPiRPC, Model: "model"}}
		c.emitTokenUsages(12, []TokenUsageDelta{{Harness: BackendPiRPC, Model: "m", Input: 1}})
		c.emitTokenUsages(0, []TokenUsageDelta{{Harness: BackendPiRPC, Model: "m", Input: 1}})
		c.emitTokenUsages(0, []TokenUsageDelta{{Harness: BackendPiRPC, Model: "m", Input: 1, EventID: "sha256:already"}})
		c.emitTokenUsages(0, []TokenUsageDelta{{Harness: BackendClaude, Model: "m", Input: 1}})
		if len(got) != 4 {
			t.Fatalf("got %d deltas, want 4: %+v", len(got), got)
		}
		if got[0].EventID != "child:holder:12:0" {
			t.Fatalf("Pi holder sequence fallback = %q", got[0].EventID)
		}
		if got[1].EventID != "" {
			t.Fatalf("unstamped Pi seq-0 minted event id %q", got[1].EventID)
		}
		if got[2].EventID != "sha256:already" {
			t.Fatalf("Pi source id replaced by holder fallback: %q", got[2].EventID)
		}
		if !got[0].SourceEventTokenUsage || !got[1].SourceEventTokenUsage || !got[2].SourceEventTokenUsage || got[3].SourceEventTokenUsage {
			t.Fatalf("resolved source-event bits = %v/%v/%v/%v", got[0].SourceEventTokenUsage, got[1].SourceEventTokenUsage, got[2].SourceEventTokenUsage, got[3].SourceEventTokenUsage)
		}
		if !strings.HasPrefix(got[3].EventID, "child:d:1234:") {
			t.Fatalf("generic non-Pi delivery id = %q", got[3].EventID)
		}
	})
}

func TestPiRPCAuditUsageProvenanceAndComponents(t *testing.T) {
	t.Parallel()
	_, audit := newPiRPCMapper("pi-s1", "", false).newAudit("s1")
	usageBodyFor := func(t *testing.T, line string, kind wsaudit.Kind, subkind string) map[string]any {
		t.Helper()
		ok, _, evs := audit.mapLine([]byte(line), time.Unix(1700000100, 0))
		if !ok {
			t.Fatalf("line not recognized: %.80s", line)
		}
		for _, ae := range evs {
			ev := ae.ev
			if ev.Kind != kind || ev.Subkind != subkind {
				continue
			}
			var body map[string]any
			if subkind == "usage" {
				if err := json.Unmarshal([]byte(ev.Out), &body); err != nil {
					t.Fatalf("usage out %q: %v", ev.Out, err)
				}
				return body
			}
			raw, err := json.Marshal(ev.Meta["usage"])
			if err != nil {
				t.Fatalf("usage meta: %v", err)
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatalf("usage meta %s: %v", raw, err)
			}
			return body
		}
		t.Fatalf("no %s/%s event: %+v", kind, subkind, evs)
		return nil
	}

	bodyTrue := usageBodyFor(t, `{"type":"message_end","message":{"role":"assistant","responseId":"audit-1","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","content":[{"type":"text","text":"ok"}],"usage":{"input":296,"output":3,"cacheRead":256,"cacheWrite":0,"totalTokens":555,"cost":{"input":0.0001776,"output":0.000009,"cacheRead":0.00003072,"cacheWrite":0,"total":0.00001126,"totalFromProvider":true}},"timestamp":1700000001234}}`,
		wsaudit.KindSystem, "usage")
	if bodyTrue["input"] != float64(296) || bodyTrue["output"] != float64(3) || bodyTrue["cache_read"] != float64(256) ||
		bodyTrue["cache_write"] != float64(0) || bodyTrue["total_tokens"] != float64(555) ||
		bodyTrue["cost_usd"] != 0.00001126 || bodyTrue["total_from_provider"] != true {
		t.Fatalf("provider true usage body = %+v", bodyTrue)
	}
	costTrue, ok := bodyTrue["cost"].(map[string]any)
	if !ok || costTrue["total"] != 0.00001126 || costTrue["input"] != 0.0001776 || costTrue["output"] != 0.000009 ||
		costTrue["cacheRead"] != 0.00003072 || costTrue["cacheWrite"] != float64(0) || costTrue["totalFromProvider"] != true {
		t.Fatalf("provider true nested cost = %+v", bodyTrue["cost"])
	}
	if _, dup := bodyTrue["cost_input"]; dup {
		t.Fatalf("flat component duplicate remained: %+v", bodyTrue)
	}

	bodyFalse := usageBodyFor(t, `{"type":"message_end","message":{"role":"assistant","responseId":"audit-2","usage":{"input":5,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":5,"cost":{"total":0,"totalFromProvider":false}}}}`,
		wsaudit.KindSystem, "usage")
	if v, present := bodyFalse["cost_usd"]; !present || v != float64(0) {
		t.Fatalf("explicit zero cost_usd = %v present=%v", v, present)
	}
	if v, present := bodyFalse["total_from_provider"]; !present || v != false {
		t.Fatalf("explicit false provenance = %v present=%v", v, present)
	}
	costFalse, ok := bodyFalse["cost"].(map[string]any)
	if !ok || costFalse["total"] != float64(0) || costFalse["totalFromProvider"] != false {
		t.Fatalf("false nested cost = %+v", bodyFalse["cost"])
	}

	bodyAbsent := usageBodyFor(t, `{"type":"message_end","message":{"role":"assistant","responseId":"audit-3","usage":{"input":5,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":5,"cost":{"input":0.1}}}}`,
		wsaudit.KindSystem, "usage")
	if _, present := bodyAbsent["cost_usd"]; present {
		t.Fatalf("absent total wrote cost_usd: %+v", bodyAbsent)
	}
	if _, present := bodyAbsent["total_from_provider"]; present {
		t.Fatalf("absent flag wrote provenance: %+v", bodyAbsent)
	}
	costAbsent, ok := bodyAbsent["cost"].(map[string]any)
	if !ok || costAbsent["input"] != 0.1 {
		t.Fatalf("absent total nested cost = %+v", bodyAbsent["cost"])
	}
	if _, present := costAbsent["total"]; present {
		t.Fatalf("absent total written in nested cost: %+v", costAbsent)
	}

	compBody := usageBodyFor(t, `{"type":"compaction_end","reason":"overflow","result":{"summary":"brief","tokensBefore":52000,"responseId":"audit-comp","provider":"openrouter","model":"deepseek/deepseek-v4.1-flash-1214","timestamp":1700000002222,"usage":{"input":1200,"output":30,"cacheRead":0,"cacheWrite":256,"totalTokens":1486,"cost":{"input":0.00072,"output":0.00009,"cacheWrite":0.00003072,"total":0.00004444,"totalFromProvider":true}}}}`,
		wsaudit.KindCompaction, "")
	if compBody["cost_usd"] != 0.00004444 || compBody["total_from_provider"] != true || compBody["total_tokens"] != float64(1486) {
		t.Fatalf("compaction usage body = %+v", compBody)
	}
	compCost, ok := compBody["cost"].(map[string]any)
	if !ok || compCost["total"] != 0.00004444 || compCost["cacheWrite"] != 0.00003072 || compCost["totalFromProvider"] != true {
		t.Fatalf("compaction nested cost = %+v", compBody["cost"])
	}
}
