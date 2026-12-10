package wslock

// These Windows API values live here so the planner can run on every host.
const (
	qosBelowNormal = 0x4000
	qosIdle        = 0x40
	qosRateEnable  = 0x1
	qosRateWeight  = 0x2
	qosRateHardCap = 0x4
)

type elasticQoSLevel uint8

const (
	qosBase elasticQoSLevel = iota
	qosElastic
	qosBurstCap
)

type elasticQoSPlan struct {
	priorityClass, rateFlags, rateValue uint32
}

func planElasticQoS(level elasticQoSLevel, cfg *EffectiveElastic) elasticQoSPlan {
	switch level {
	case qosBase:
		return elasticQoSPlan{qosBelowNormal, qosRateEnable | qosRateWeight, uint32(cfg.WinBaseCPUWeight)}
	case qosBurstCap:
		return elasticQoSPlan{qosIdle, qosRateEnable | qosRateHardCap, uint32(cfg.WinBurstHardCapPct * 100)}
	default:
		return elasticQoSPlan{qosIdle, qosRateEnable | qosRateWeight, uint32(cfg.WinElasticCPUWeight)}
	}
}

type elasticQoSState struct {
	level     elasticQoSLevel
	high, low int
}

func (s *elasticQoSState) step(rank, baseSlots int, cpuPct float64, cpuOK bool, cfg *EffectiveElastic) elasticQoSLevel {
	if rank < baseSlots {
		*s = elasticQoSState{level: qosBase}
		return s.level
	}
	if s.level == qosBase {
		s.level = qosElastic
	}
	if s.level == qosElastic {
		s.low = 0
		if cpuOK && cpuPct >= cfg.WinBurstCPUPct {
			s.high++
		} else {
			s.high = 0
		}
		if s.high >= 2 {
			s.level, s.high = qosBurstCap, 0
		}
	} else {
		s.high = 0
		if cpuOK && cpuPct <= max(0, cfg.WinBurstCPUPct-15) {
			s.low++
		} else {
			s.low = 0
		}
		if s.low >= 3 {
			s.level, s.low = qosElastic, 0
		}
	}
	return s.level
}

type elasticQoSPeer struct {
	entry      entry
	acquiredAt int64
}

// Heartbeat mtimes are deliberately absent: legacy holders are always oldest,
// ordered by ticket, followed by timestamped holders with ticket tie-breaking.
func elasticQoSRank(self elasticQoSPeer, peers []elasticQoSPeer) int {
	rank := 0
	for _, p := range peers {
		if p.entry.id == self.entry.id || p.entry.phase == "waiting" || p.entry.phase == "done" {
			continue
		}
		before := p.acquiredAt < self.acquiredAt
		if p.acquiredAt == 0 || self.acquiredAt == 0 {
			before = p.acquiredAt == 0 && self.acquiredAt != 0
		}
		if p.acquiredAt == self.acquiredAt {
			before = p.entry.less(self.entry)
		}
		if before {
			rank++
		}
	}
	return rank
}
