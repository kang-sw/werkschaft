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

// pendingCostEvent carries one raw admitted Pi event until its durable flush
// outcome is known. Deferred marks an event whose pre-projection durability
// lookup failed: it stays out of RAM until wsmeta accepts it.
type pendingCostEvent struct {
	event    wsmeta.HarnessCostEvent
	deferred bool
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

func newAnonymousCostEventID(at int64) (string, bool) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return fmt.Sprintf("anon:%d:%s", at, hex.EncodeToString(buf[:])), true
	}
	return "", false
}

func (s *planUsageStore) buildPiCostEvent(d HarnessTokenUsageDelta, at int64) (wsmeta.HarnessCostEvent, bool) {
	harness := normalizeTokenMatrixHarness(d.Harness)
	if harness == "" {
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
		// A missing ID cannot safely identify a replayable Pi event. Keep the
		// legacy anonymous, token-only compatibility path non-replayable, but
		// fail closed for session-bound or event-kind-tagged observations.
		if reply != "" || root != "" || agent != "" || strings.TrimSpace(d.ParentID) != "" || strings.TrimSpace(d.EventKind) != "" {
			return wsmeta.HarnessCostEvent{}, false
		}
		var ok bool
		eventID, ok = newAnonymousCostEventID(at)
		if !ok {
			return wsmeta.HarnessCostEvent{}, false
		}
	}
	// wsmeta rejects carry-prefixed cost events; fail before projecting them.
	if strings.HasPrefix(eventID, wsmeta.HarnessCostCarryPrefix) {
		return wsmeta.HarnessCostEvent{}, false
	}
	model := strings.TrimSpace(d.Model)
	if model == "" {
		model = "(unknown)"
	}
	provider := strings.TrimSpace(d.Provider)
	fingerprint := ""
	if provider == wsmeta.ProviderOpenRouter {
		fingerprint = normalizeOpenRouterFingerprint(d.OpenRouterFingerprint)
	}
	var werk *wsmeta.WerkUsageDetail
	if d.Werk != nil {
		detail := *d.Werk
		werk = &detail
	}
	return wsmeta.HarnessCostEvent{
		Werk:                  werk,
		OpenRouterFingerprint: fingerprint,
		SessionTokenUsageTurn: wsmeta.SessionTokenUsageTurn{
			EventID:          eventID,
			TsMs:             at,
			RootReplyID:      root,
			ReplyID:          reply,
			AgentID:          agent,
			ParentID:         strings.TrimSpace(d.ParentID),
			Harness:          harness,
			AccountKey:       strings.TrimSpace(d.AccountKey),
			Model:            model,
			InputTokens:      in,
			OutputTokens:     out,
			CacheReadTokens:  cr,
			CacheWriteTokens: cw,
			Turns:            turns,
		},
		Provider:    provider,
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

func (s *planUsageStore) applyCostEventLocked(ev wsmeta.HarnessCostEvent, now, pruneBefore, dailyCutoff int64, queueSession bool) {
	attr := ev.Attributed()
	detail := pruneBefore <= 0 || ev.TsMs >= pruneBefore
	if detail {
		bucket := bucketFromCostEvent(ev, attr)
		if bucket.BucketStart > 0 && (pruneBefore <= 0 || bucket.BucketStart >= pruneBefore) {
			if s.tokenBuckets == nil {
				s.tokenBuckets = map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}
			}
			key := bucket.Key()
			cur := s.tokenBuckets[key]
			foldHarnessTokenBucket(&cur, bucket)
			s.tokenBuckets[key] = cur
		}
	}
	daily := dailyFromCostEvent(ev, attr)
	if daily.DayStart > 0 && (dailyCutoff <= 0 || daily.DayStart >= dailyCutoff) {
		if s.harnessDaily == nil {
			s.harnessDaily = map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
		}
		addHarnessDaily(s.harnessDaily, daily)
	}
	if ev.ReplyID != "" {
		turn := ev.SessionTokenUsageTurn
		turn.Attribution = attr
		e := s.sessionUsage.entry(ev.ReplyID)
		e.activeAt = now
		memoryOnly := s.meta == nil
		if memoryOnly {
			e.warm = true
		}
		if e.warm {
			e.prune(now, memoryOnly)
			e.add(turn, now, memoryOnly)
		}
		if queueSession && s.meta != nil {
			if s.sessionPending == nil {
				s.sessionPending = map[string]wsmeta.SessionTokenUsageTurn{}
			}
			s.sessionPending[turn.EventID] = turn
		}
		s.sessionUsage.bound(now, "")
	}
	werkCutoff := werkRetentionCutoffMs(now)
	s.applyWerkCompatibilityLocked(ev, dailyCutoff, werkCutoff)
	s.applyOpenRouterUsageLocked(ev, werkCutoff)
}

func (s *planUsageStore) rollbackCostEventLocked(ev wsmeta.HarnessCostEvent, pruneBefore, dailyCutoff, werkCutoff int64) {
	attr := ev.Attributed()
	detail := pruneBefore <= 0 || ev.TsMs >= pruneBefore
	if detail {
		bucket := bucketFromCostEvent(ev, attr)
		if bucket.BucketStart > 0 && (pruneBefore <= 0 || bucket.BucketStart >= pruneBefore) {
			key := bucket.Key()
			if cur, ok := s.tokenBuckets[key]; ok {
				subtractBucket(&cur, bucket)
				if bucketEmpty(cur) {
					delete(s.tokenBuckets, key)
				} else {
					s.tokenBuckets[key] = cur
				}
			}
		}
	}
	daily := dailyFromCostEvent(ev, attr)
	if daily.DayStart > 0 && (dailyCutoff <= 0 || daily.DayStart >= dailyCutoff) {
		key := daily.Key()
		if cur, ok := s.harnessDaily[key]; ok {
			subtractDaily(&cur, daily)
			if dailyEmpty(cur) {
				delete(s.harnessDaily, key)
			} else {
				s.harnessDaily[key] = cur
			}
		}
	}
	if ev.ReplyID != "" {
		s.invalidateWarmSessionUsageLocked(ev.ReplyID)
	}
	s.rollbackWerkCompatibilityLocked(ev, dailyCutoff, werkCutoff)
	s.rollbackOpenRouterUsageLocked(ev, werkCutoff)
}

// invalidateWarmSessionUsageLocked drops the projected warm view so the next
// read rebuilds it from committed rows plus current pending turns. Keeping the
// entry (and its warming flag) preserves a pinned single-flight warm.
func (s *planUsageStore) invalidateWarmSessionUsageLocked(replyID string) {
	e := s.sessionUsage.entries[replyID]
	if e == nil {
		return
	}
	if !e.warm && !e.warming {
		if len(e.totals) == 0 && len(e.rows) == 0 {
			delete(s.sessionUsage.entries, replyID)
		}
		return
	}
	e.warm = false
	e.identity = wsmeta.SessionTokenUsageTurn{}
	e.totals = map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}
	e.rows = nil
	e.bytes = 128 + len(replyID) + costAttributionBytes
	if !e.warming {
		delete(s.sessionUsage.rewarmAfter, replyID)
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

func (s *planUsageStore) scheduleTokenFlushLocked() {
	if !s.closed && !s.sealed && s.tokenFlushTimer == nil {
		s.tokenFlushTimer = time.AfterFunc(s.tokenDebounce(), s.flushTokenUsageFromTimer)
	}
}

// stageVerifiedPiCostEventLocked commits admission after a successful seen
// lookup (or a memory-only store) and folds RAM once. A missing durable row is
// projected optimistically and queued with its raw event for the WAL flush.
func (s *planUsageStore) stageVerifiedPiCostEventLocked(ev wsmeta.HarnessCostEvent, id string, now, pruneBefore, dailyCutoff int64, seen bool) {
	delete(s.costReserved, id)
	if s.costDuplicateLocked(id) {
		return
	}
	if seen {
		s.sessionUsage.remember(id)
		return
	}
	if !s.sessionUsage.remember(id) {
		return
	}
	queue := s.meta != nil
	s.applyCostEventLocked(ev, now, pruneBefore, dailyCutoff, queue)
	if queue {
		if s.costPending == nil {
			s.costPending = map[string]pendingCostEvent{}
		}
		s.costPending[id] = pendingCostEvent{event: ev}
		s.scheduleTokenFlushLocked()
	}
}

// stageDeferredPiCostEventLocked queues an event whose seen lookup failed
// without touching RAM or sessionPending; only a durable acceptance projects it.
func (s *planUsageStore) stageDeferredPiCostEventLocked(ev wsmeta.HarnessCostEvent, id string) {
	delete(s.costReserved, id)
	if s.costDuplicateLocked(id) {
		return
	}
	if s.costPending == nil {
		s.costPending = map[string]pendingCostEvent{}
	}
	s.costPending[id] = pendingCostEvent{event: ev, deferred: true}
	s.scheduleTokenFlushLocked()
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
	pruneBefore := harnessTokenRetentionCutoffMs(now)
	s.mu.Lock()
	if s.sealed || s.costDuplicateLocked(id) {
		s.mu.Unlock()
		return
	}
	meta := s.meta
	if s.closed {
		// Draining: no reservations, probes, or seen reads. Durably backed
		// events are deferred until the final transactional acceptance; memory
		// stores keep their synchronous in-RAM admission.
		if meta == nil {
			s.stageVerifiedPiCostEventLocked(ev, id, now, pruneBefore, dailyCutoff, false)
		} else {
			s.stageDeferredPiCostEventLocked(ev, id)
		}
		s.mu.Unlock()
		return
	}
	if s.costReserved == nil {
		s.costReserved = map[string]wsmeta.HarnessCostEvent{}
	}
	s.costReserved[id] = ev
	if meta == nil {
		s.stageVerifiedPiCostEventLocked(ev, id, now, pruneBefore, dailyCutoff, false)
		s.mu.Unlock()
		return
	}
	s.probes.Add(1)
	s.mu.Unlock()

	seen, err := meta.HarnessCostSeen(context.Background(), id)
	s.mu.Lock()
	if err != nil {
		s.stageDeferredPiCostEventLocked(ev, id)
	} else {
		s.stageVerifiedPiCostEventLocked(ev, id, now, pruneBefore, dailyCutoff, seen)
	}
	s.mu.Unlock()
	s.probes.Done()
}

// sortedCostEventIDs returns a stable transaction order for a pending map.
func sortedCostEventIDs(rows map[string]pendingCostEvent) []string {
	ids := make([]string, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
