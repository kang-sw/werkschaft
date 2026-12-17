package wsdashboard

// agentUsageSummary is one agent's self-only cumulative usage for HUD and Overview.
type agentUsageSummary struct {
	Input       int64   `json:"input"`
	Output      int64   `json:"output"`
	CacheRead   int64   `json:"cacheRead"`
	CacheWrite  int64   `json:"cacheWrite"`
	CacheHitPct float64 `json:"cacheHitPct"`
	USD         float64 `json:"usd"`
	Priced      bool    `json:"priced"`
}

func newAgentUsageSummary(t tokenMatrixTotals) *agentUsageSummary {
	v := &agentUsageSummary{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite, USD: t.pricedUSDTotal()}
	denom := t.Input + t.CacheRead + t.CacheWrite
	if denom > 0 {
		v.CacheHitPct = float64(t.CacheRead) / float64(denom) * 100
	}
	v.Priced = t.UnpricedTokens == 0 && (denom+t.Output > 0 || t.hasReportedCost())
	return v
}
func (s *planUsageStore) agentUsage(id string, now int64) *agentUsageSummary {
	if v, ok := s.sessionSelfUsage(id, now); ok {
		return newAgentUsageSummary(v.Cumulative)
	}
	return nil
}

// cachedAgentUsage never schedules history reads for Overview list rows.
func (s *planUsageStore) cachedAgentUsage(id string, now int64) *agentUsageSummary {
	if v, ok := s.sessionSelfUsageLookup(id, now, false); ok {
		return newAgentUsageSummary(v.Cumulative)
	}
	return nil
}
func (s *planUsageStore) projectContextUsage(bar *ContextBar, id string, now int64) {
	if bar == nil {
		return
	}
	if v, ok := s.sessionSelfUsage(id, now); ok {
		bar.SelfCumulative, bar.SelfRolling5h, bar.SelfRolling5hBins = &v.Cumulative, &v.Rolling5h, v.Rolling5hBins
	}
}
func (s *planUsageStore) projectHUDUsage(nodes []HUDNode, now int64) {
	for i := range nodes {
		n := &nodes[i]
		if !n.Native && n.ReplyID != "" {
			n.Usage = s.agentUsage(n.ReplyID, now)
		}
		s.projectHUDUsage(n.Children, now)
	}
}

// Warm completion uses the same in-memory wake path as live status changes.
// The set bounds cycles in malformed registration ancestry.
func (d *Daemon) sessionUsageWarmed(id string) {
	seen := map[string]bool{}
	for id != "" && !seen[id] {
		seen[id] = true
		if d.index == nil {
			break
		}
		session, ok := d.index.PeekSession(id)
		if !ok {
			break
		}
		id = session.ParentReplyID
	}
	d.broker.wakeUsagePages(seen)
}

// wakeUsagePages publishes one change frontier and signals each affected stream
// once, even when it depends on several members of the same ancestry chain.
func (b *broker) wakeUsagePages(ids map[string]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	b.anyWake = b.seq
	for id := range ids {
		b.changed[id] = b.seq
	}
	for sub := range b.subs {
		affected := sub.deps == nil
		for id := range ids {
			affected = affected || sub.deps[id]
		}
		if affected {
			b.signal(sub)
		}
	}
}

// Cooldowns survive LRU eviction. Admission metadata also has a hard cap;
// saturated new IDs wait for an expired slot instead of creating a warm storm.
func (c *sessionUsageCache) allowWarm(id string, now int64) bool {
	if c.rewarmAfter[id] > now {
		return false
	}
	if c.rewarmAfter == nil {
		c.rewarmAfter = map[string]int64{}
	}
	if len(c.rewarmAfter) >= sessionUsageRecentCap {
		for key, until := range c.rewarmAfter {
			if until <= now {
				delete(c.rewarmAfter, key)
			}
		}
		if len(c.rewarmAfter) >= sessionUsageRecentCap {
			return false
		}
	}
	c.rewarmAfter[id] = now + 60_000
	return true
}
