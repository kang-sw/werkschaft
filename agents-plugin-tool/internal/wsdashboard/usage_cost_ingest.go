package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// costEventProjection records the exact RAM delta folded for one admitted Pi
// event so a durable rejection can be rolled back without touching newer work.
type costEventProjection struct {
	bucket       wsmeta.HarnessTokenUsageBucket
	bucketAdded  bool
	daily        wsmeta.HarnessTokenUsageDaily
	dailyAdded   bool
	sessionTurn  wsmeta.SessionTokenUsageTurn
	pendingKey   string
	entryID      string
	entryCreated bool
	warmAdded    bool
	rowAdded     bool
}

func clampNonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func finiteCostFloat(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func cloneReportedCost(c wsmeta.ReportedCost) wsmeta.ReportedCost {
	out := wsmeta.ReportedCost{
		Total:      finiteCostFloat(c.Total),
		Input:      finiteCostFloat(c.Input),
		Output:     finiteCostFloat(c.Output),
		CacheRead:  finiteCostFloat(c.CacheRead),
		CacheWrite: finiteCostFloat(c.CacheWrite),
	}
	if c.TotalFromProvider != nil {
		v := *c.TotalFromProvider
		out.TotalFromProvider = &v
	}
	return out
}

func reportedCostPresent(c wsmeta.ReportedCost) bool {
	return c.Total != nil || c.Input != nil || c.Output != nil || c.CacheRead != nil ||
		c.CacheWrite != nil || c.TotalFromProvider != nil
}

func newAnonymousCostEventID(at int64) string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return fmt.Sprintf("anon:%d:%s", at, hex.EncodeToString(buf[:]))
	}
	return fmt.Sprintf("anon:%d:%d", at, sessionUsageSequence.Add(1))
}

func (s *planUsageStore) buildPiCostEvent(d HarnessTokenUsageDelta, at int64) (wsmeta.HarnessCostEvent, bool) {
	if normalizeTokenMatrixHarness(d.Harness) != "pi-rpc" {
		return wsmeta.HarnessCostEvent{}, false
	}
	in := clampNonNegative(d.Input)
	out := clampNonNegative(d.Output)
	cr := clampNonNegative(d.CacheRead)
	cw := clampNonNegative(d.CacheWrite)
	turns := clampNonNegative(d.Turns)
	cost := cloneReportedCost(d.Cost)
	if in == 0 && out == 0 && cr == 0 && cw == 0 && turns == 0 && !reportedCostPresent(cost) {
		return wsmeta.HarnessCostEvent{}, false
	}
	if turns == 0 {
		turns = 1
	}
	reply := strings.TrimSpace(d.ReplyID)
	root := strings.TrimSpace(d.RootReplyID)
	agent := strings.TrimSpace(d.AgentID)
	if root == "" && reply != "" {
		root = reply
	}
	if agent == "" && reply != "" {
		agent = reply
	}
	eventID := strings.TrimSpace(d.EventID)
	if eventID == "" {
		if reply != "" {
			eventID = fmt.Sprintf("%s:d:%d:%d", reply, at, sessionUsageSequence.Add(1))
		} else {
			eventID = newAnonymousCostEventID(at)
		}
	}
	model := strings.TrimSpace(d.Model)
	if model == "" {
		model = "(unknown)"
	}
	return wsmeta.HarnessCostEvent{
		SessionTokenUsageTurn: wsmeta.SessionTokenUsageTurn{
			EventID:          eventID,
			TsMs:             at,
			RootReplyID:      root,
			ReplyID:          reply,
			AgentID:          agent,
			ParentID:         strings.TrimSpace(d.ParentID),
			Harness:          "pi-rpc",
			AccountKey:       strings.TrimSpace(d.AccountKey),
			Model:            model,
			InputTokens:      in,
			OutputTokens:     out,
			CacheReadTokens:  cr,
			CacheWriteTokens: cw,
			Turns:            turns,
		},
		Provider:    strings.TrimSpace(d.Provider),
		ProjectRoot: strings.TrimSpace(d.ProjectRoot),
		EventKind:   strings.TrimSpace(d.EventKind),
		Cost:        cost,
	}, true
}

func bucketFromCostEvent(ev wsmeta.HarnessCostEvent, attr wsmeta.CostAttribution) wsmeta.HarnessTokenUsageBucket {
	return wsmeta.HarnessTokenUsageBucket{
		Attribution:      attr,
		BucketStart:      wsmeta.FloorHarnessBucketStart(ev.TsMs),
		Harness:          ev.Harness,
		AccountKey:       ev.AccountKey,
		Model:            ev.Model,
		InputTokens:      ev.InputTokens,
		OutputTokens:     ev.OutputTokens,
		CacheReadTokens:  ev.CacheReadTokens,
		CacheWriteTokens: ev.CacheWriteTokens,
		Turns:            ev.Turns,
		UpdatedAt:        ev.TsMs,
	}
}

func dailyFromCostEvent(ev wsmeta.HarnessCostEvent, attr wsmeta.CostAttribution) wsmeta.HarnessTokenUsageDaily {
	return wsmeta.HarnessTokenUsageDaily{
		Attribution:      attr,
		DayStart:         wsmeta.FloorUTCDayStart(ev.TsMs),
		Harness:          ev.Harness,
		AccountKey:       ev.AccountKey,
		Model:            ev.Model,
		ProjectRoot:      ev.ProjectRoot,
		InputTokens:      ev.InputTokens,
		OutputTokens:     ev.OutputTokens,
		CacheReadTokens:  ev.CacheReadTokens,
		CacheWriteTokens: ev.CacheWriteTokens,
		Turns:            ev.Turns,
		UpdatedAt:        ev.TsMs,
	}
}

func sessionTurnFromCostEvent(ev wsmeta.HarnessCostEvent, attr wsmeta.CostAttribution) wsmeta.SessionTokenUsageTurn {
	return wsmeta.SessionTokenUsageTurn{
		Attribution:      attr,
		EventID:          ev.EventID,
		TsMs:             ev.TsMs,
		RootReplyID:      ev.RootReplyID,
		ReplyID:          ev.ReplyID,
		AgentID:          ev.AgentID,
		ParentID:         ev.ParentID,
		Harness:          ev.Harness,
		AccountKey:       ev.AccountKey,
		Model:            ev.Model,
		InputTokens:      ev.InputTokens,
		OutputTokens:     ev.OutputTokens,
		CacheReadTokens:  ev.CacheReadTokens,
		CacheWriteTokens: ev.CacheWriteTokens,
		Turns:            ev.Turns,
	}
}

func bucketEmpty(b wsmeta.HarnessTokenUsageBucket) bool {
	return b.InputTokens == 0 && b.OutputTokens == 0 && b.CacheReadTokens == 0 && b.CacheWriteTokens == 0 &&
		b.Turns == 0 && costAttributionEmpty(b.Attribution)
}

func dailyEmpty(d wsmeta.HarnessTokenUsageDaily) bool {
	return d.InputTokens == 0 && d.OutputTokens == 0 && d.CacheReadTokens == 0 && d.CacheWriteTokens == 0 &&
		d.Turns == 0 && costAttributionEmpty(d.Attribution)
}

func subtractBucket(dst *wsmeta.HarnessTokenUsageBucket, sub wsmeta.HarnessTokenUsageBucket) {
	subNonNeg := func(v, by int64) int64 {
		if v <= by {
			return 0
		}
		return v - by
	}
	dst.InputTokens = subNonNeg(dst.InputTokens, sub.InputTokens)
	dst.OutputTokens = subNonNeg(dst.OutputTokens, sub.OutputTokens)
	dst.CacheReadTokens = subNonNeg(dst.CacheReadTokens, sub.CacheReadTokens)
	dst.CacheWriteTokens = subNonNeg(dst.CacheWriteTokens, sub.CacheWriteTokens)
	dst.Turns = subNonNeg(dst.Turns, sub.Turns)
	dst.Attribution = subCostAttribution(dst.Attribution, sub.Attribution)
}

func subtractDaily(dst *wsmeta.HarnessTokenUsageDaily, sub wsmeta.HarnessTokenUsageDaily) {
	subNonNeg := func(v, by int64) int64 {
		if v <= by {
			return 0
		}
		return v - by
	}
	dst.InputTokens = subNonNeg(dst.InputTokens, sub.InputTokens)
	dst.OutputTokens = subNonNeg(dst.OutputTokens, sub.OutputTokens)
	dst.CacheReadTokens = subNonNeg(dst.CacheReadTokens, sub.CacheReadTokens)
	dst.CacheWriteTokens = subNonNeg(dst.CacheWriteTokens, sub.CacheWriteTokens)
	dst.Turns = subNonNeg(dst.Turns, sub.Turns)
	dst.Attribution = subCostAttribution(dst.Attribution, sub.Attribution)
}

func (s *planUsageStore) costDuplicateLocked(id string) bool {
	if s.sessionUsage.hasRecent(id) {
		return true
	}
	if _, ok := s.sessionPending[id]; ok {
		return true
	}
	if _, ok := s.costPending[id]; ok {
		return true
	}
	if _, ok := s.costInFlight[id]; ok {
		return true
	}
	if _, ok := s.costReserved[id]; ok {
		return true
	}
	return false
}

func (s *planUsageStore) projectCostEventLocked(ev wsmeta.HarnessCostEvent, now, pruneBefore, dailyCutoff int64) costEventProjection {
	attr := ev.Attributed()
	var proj costEventProjection
	detail := pruneBefore <= 0 || ev.TsMs >= pruneBefore
	bucket := bucketFromCostEvent(ev, attr)
	if detail && bucket.BucketStart > 0 && (pruneBefore <= 0 || bucket.BucketStart >= pruneBefore) {
		if s.tokenBuckets == nil {
			s.tokenBuckets = map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}
		}
		key := bucket.Key()
		cur := s.tokenBuckets[key]
		foldHarnessTokenBucket(&cur, bucket)
		s.tokenBuckets[key] = cur
		proj.bucket = bucket
		proj.bucketAdded = true
	}
	daily := dailyFromCostEvent(ev, attr)
	if daily.DayStart > 0 && (dailyCutoff <= 0 || daily.DayStart >= dailyCutoff) {
		if s.harnessDaily == nil {
			s.harnessDaily = map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
		}
		addHarnessDaily(s.harnessDaily, daily)
		proj.daily = daily
		proj.dailyAdded = true
	}
	if ev.ReplyID != "" {
		turn := sessionTurnFromCostEvent(ev, attr)
		_, existed := s.sessionUsage.entries[ev.ReplyID]
		e := s.sessionUsage.entry(ev.ReplyID)
		e.activeAt = now
		memoryOnly := s.meta == nil
		if memoryOnly {
			e.warm = true
		}
		if e.warm {
			e.prune(now, memoryOnly)
			cutoff := now - sessionUsage5hMs
			if memoryOnly {
				cutoff = harnessTokenRetentionCutoffMs(now)
			}
			rowAdded := !turn.IsCarry() && turn.TsMs > cutoff
			e.add(turn, now, memoryOnly)
			proj.warmAdded = true
			proj.rowAdded = rowAdded
		}
		if s.meta != nil {
			if s.sessionPending == nil {
				s.sessionPending = map[string]wsmeta.SessionTokenUsageTurn{}
			}
			s.sessionPending[turn.EventID] = turn
			proj.pendingKey = turn.EventID
		}
		proj.sessionTurn = turn
		proj.entryID = ev.ReplyID
		proj.entryCreated = !existed
		s.sessionUsage.bound(now, "")
	}
	return proj
}

func (s *planUsageStore) rollbackCostProjectionLocked(proj costEventProjection) {
	if proj.bucketAdded {
		key := proj.bucket.Key()
		if cur, ok := s.tokenBuckets[key]; ok {
			subtractBucket(&cur, proj.bucket)
			if bucketEmpty(cur) {
				delete(s.tokenBuckets, key)
			} else {
				s.tokenBuckets[key] = cur
			}
		}
	}
	if proj.dailyAdded {
		key := proj.daily.Key()
		if cur, ok := s.harnessDaily[key]; ok {
			subtractDaily(&cur, proj.daily)
			if dailyEmpty(cur) {
				delete(s.harnessDaily, key)
			} else {
				s.harnessDaily[key] = cur
			}
		}
	}
	if proj.warmAdded && proj.entryID != "" {
		if e := s.sessionUsage.entries[proj.entryID]; e != nil {
			b := sessionTurnBucket(proj.sessionTurn)
			k := b.Key()
			k.BucketStart = 0
			if cur, ok := e.totals[k]; ok {
				subtractBucket(&cur, b)
				if bucketEmpty(cur) {
					delete(e.totals, k)
					e.bytes -= 256 + len(k.Harness) + len(k.AccountKey) + len(k.Model) + costAttributionBytes
				} else {
					e.totals[k] = cur
				}
			}
			if proj.rowAdded {
				for i := range e.rows {
					if e.rows[i].EventID == proj.sessionTurn.EventID {
						e.bytes -= sessionTurnBytes(e.rows[i])
						e.rows = append(e.rows[:i], e.rows[i+1:]...)
						break
					}
				}
			}
		}
	}
	if proj.entryCreated && proj.entryID != "" {
		if e := s.sessionUsage.entries[proj.entryID]; e != nil && len(e.totals) == 0 && len(e.rows) == 0 {
			delete(s.sessionUsage.entries, proj.entryID)
		}
	}
}

func (s *planUsageStore) restoreCostSessionPendingLocked(rows map[string]wsmeta.SessionTokenUsageTurn) {
	if len(rows) == 0 {
		return
	}
	if s.sessionPending == nil {
		s.sessionPending = map[string]wsmeta.SessionTokenUsageTurn{}
	}
	for key, row := range rows {
		if _, exists := s.sessionPending[key]; exists {
			continue
		}
		s.sessionPending[key] = row
	}
}

func (s *planUsageStore) recordPiTokenUsage(d HarnessTokenUsageDelta) {
	nowTime := s.nowTime()
	now := nowTime.UnixMilli()
	at := d.AtMs
	if at <= 0 {
		return
	}
	dailyCutoff := s.dailyRetentionCutoffMs(nowTime)
	if wsmeta.FloorUTCDayStart(at) < dailyCutoff {
		return
	}
	ev, ok := s.buildPiCostEvent(d, at)
	if !ok {
		return
	}
	id := ev.EventID
	s.mu.Lock()
	if s.costDuplicateLocked(id) {
		s.mu.Unlock()
		return
	}
	if s.costReserved == nil {
		s.costReserved = map[string]wsmeta.HarnessCostEvent{}
	}
	s.costReserved[id] = ev
	meta := s.meta
	closed := s.closed
	s.mu.Unlock()

	if meta != nil && !closed {
		seen, err := meta.HarnessCostSeen(context.Background(), id)
		if err == nil && seen {
			s.mu.Lock()
			delete(s.costReserved, id)
			s.sessionUsage.remember(id)
			s.mu.Unlock()
			return
		}
	}
	pruneBefore := harnessTokenRetentionCutoffMs(now)
	s.mu.Lock()
	delete(s.costReserved, id)
	if s.costDuplicateLocked(id) {
		s.mu.Unlock()
		return
	}
	if !s.sessionUsage.remember(id) {
		s.mu.Unlock()
		return
	}
	proj := s.projectCostEventLocked(ev, now, pruneBefore, dailyCutoff)
	if s.meta != nil {
		if s.costPending == nil {
			s.costPending = map[string]wsmeta.HarnessCostEvent{}
		}
		s.costPending[id] = ev
		if s.costProjected == nil {
			s.costProjected = map[string]costEventProjection{}
		}
		s.costProjected[id] = proj
		if !s.closed && s.tokenFlushTimer == nil {
			s.tokenFlushTimer = time.AfterFunc(s.tokenDebounce(), s.flushTokenUsageFromTimer)
		}
	}
	s.mu.Unlock()
}

// sortedCostEventIDs returns a stable transaction order for a pending map.
func sortedCostEventIDs(rows map[string]wsmeta.HarnessCostEvent) []string {
	ids := make([]string, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
