package wslock

import "testing"

func qosTestConfig() *EffectiveElastic {
	return &EffectiveElastic{MaxSlots: 6, WinBaseCPUWeight: 8, WinElasticCPUWeight: 2, WinBurstCPUPct: 85, WinBurstHardCapPct: 25}
}

func TestElasticQoSPlan(t *testing.T) {
	cfg := qosTestConfig()
	for _, tc := range []struct {
		level elasticQoSLevel
		want  elasticQoSPlan
	}{
		{qosBase, elasticQoSPlan{0x4000, 0x3, 8}},
		{qosElastic, elasticQoSPlan{0x40, 0x3, 2}},
		{qosBurstCap, elasticQoSPlan{0x40, 0x5, 2500}},
	} {
		if got := planElasticQoS(tc.level, cfg); got != tc.want {
			t.Fatalf("level %v: %+v, want %+v", tc.level, got, tc.want)
		}
	}
}

func TestElasticQoSHysteresis(t *testing.T) {
	cfg := qosTestConfig()
	var state elasticQoSState
	for i, tc := range []struct {
		rank int
		cpu  float64
		ok   bool
		want elasticQoSLevel
	}{
		{0, 100, true, qosBase},
		{2, 0, false, qosElastic},
		{2, 85, true, qosElastic},
		{2, 84, true, qosElastic}, // low breaks the high streak
		{2, 100, true, qosElastic},
		{2, 100, false, qosElastic}, // unavailable breaks it too
		{2, 85, true, qosElastic},
		{2, 85, true, qosBurstCap},
		{2, 70, true, qosBurstCap},
		{2, 70, true, qosBurstCap},
		{2, 71, true, qosBurstCap}, // interrupted low streak
		{2, 70, true, qosBurstCap},
		{2, 70, false, qosBurstCap},
		{2, 70, true, qosBurstCap},
		{2, 70, true, qosBurstCap},
		{2, 70, true, qosElastic},
		{2, 85, true, qosElastic},
		{2, 85, true, qosBurstCap},
		{1, 100, true, qosBase},   // promotion clears HARD_CAP immediately
		{2, 85, true, qosElastic}, // promotion reset counters
	} {
		if got := state.step(tc.rank, 2, tc.cpu, tc.ok, cfg); got != tc.want {
			t.Fatalf("step %d: %v, want %v", i, got, tc.want)
		}
	}
	cfg.WinBurstCPUPct = 10
	state = elasticQoSState{level: qosBurstCap}
	for i := 0; i < 3; i++ {
		state.step(2, 2, 0, true, cfg)
	}
	if state.level != qosElastic {
		t.Fatal("revert threshold did not clamp at zero", state)
	}
}

func TestElasticQoSFIFORank(t *testing.T) {
	p := func(id string, ticket uint64, at int64, phase string) elasticQoSPeer {
		return elasticQoSPeer{entry: entry{id: id, ticket: ticket, phase: phase}, acquiredAt: at}
	}
	peers := []elasticQoSPeer{
		p("legacy2", 9, 0, "held"), p("legacy1", 1, 0, "held"),
		p("new", 2, 200, "held"), p("tie1", 3, 100, "held"),
		p("tie2", 4, 100, "held"), p("wait", 0, 0, "waiting"),
	}
	for _, tc := range []struct {
		i, want int
	}{{0, 1}, {1, 0}, {2, 4}, {3, 2}, {4, 3}} {
		if got := elasticQoSRank(peers[tc.i], peers); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}
