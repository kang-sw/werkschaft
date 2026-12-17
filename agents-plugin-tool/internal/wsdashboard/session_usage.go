package wsdashboard

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	sessionUsageViewedCap = 256
	// Active deltas get a five-hour residency preference, subject to the hard
	// entry/byte budgets. Cold history remains recoverable from the ledger.
	sessionUsageEntryCap  = 1280
	sessionUsageByteCap   = 32 << 20
	sessionUsageRecentCap = 8192
	sessionUsage5hMs      = 5 * wsmeta.HarnessUsageBucketMs
	sessionUsageBinMs     = wsmeta.HarnessUsageBucketMs / 4
	// Two wsmeta.CostShare values (USD, events, four token dimensions).
	costAttributionBytes = 2 * (2*8 + 4*8)
)

var sessionUsageSequence atomic.Uint64

type sessionSelfUsageView struct {
	Cumulative    tokenMatrixTotals
	Rolling5h     tokenMatrixTotals
	Rolling5hBins []int64
}

type sessionUsageEntry struct {
	identity      wsmeta.SessionTokenUsageTurn
	warm, warming bool
	touched       uint64
	activeAt      int64
	totals        map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket
	rows          []wsmeta.SessionTokenUsageTurn
	bytes         int
}

type sessionUsageCache struct {
	entries     map[string]*sessionUsageEntry
	recent      map[[32]byte]bool
	recentOrder [][32]byte
	recentNext  int
	clock       uint64
	rewarmAfter map[string]int64
}

func sessionTurnBucket(t wsmeta.SessionTokenUsageTurn) wsmeta.HarnessTokenUsageBucket {
	return wsmeta.HarnessTokenUsageBucket{
		Attribution: t.Attribution,
		Harness:     normalizeTokenMatrixHarness(t.Harness), AccountKey: t.AccountKey, Model: t.Model,
		BucketStart: wsmeta.FloorHarnessBucketStart(t.TsMs), UpdatedAt: t.TsMs,
		InputTokens: t.InputTokens, OutputTokens: t.OutputTokens, CacheReadTokens: t.CacheReadTokens,
		CacheWriteTokens: t.CacheWriteTokens, Turns: t.Turns,
	}
}

func (c *sessionUsageCache) entry(id string) *sessionUsageEntry {
	if c.entries == nil {
		c.entries = map[string]*sessionUsageEntry{}
	}
	e := c.entries[id]
	if e == nil {
		e = &sessionUsageEntry{totals: map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}, bytes: 128 + len(id) + costAttributionBytes}
		c.entries[id] = e
	}
	c.clock++
	e.touched = c.clock
	return e
}

func (e *sessionUsageEntry) add(t wsmeta.SessionTokenUsageTurn, now int64, memoryOnly bool) {
	if e.identity.ReplyID == "" {
		e.identity = t
	}
	b := sessionTurnBucket(t)
	// Cumulative keys intentionally omit time.
	k := b.Key()
	k.BucketStart = 0
	cur, exists := e.totals[k]
	if !exists {
		e.bytes += 256 + len(k.Harness) + len(k.AccountKey) + len(k.Model) + costAttributionBytes
	}
	foldHarnessTokenBucket(&cur, b)
	e.totals[k] = cur
	cutoff := now - sessionUsage5hMs
	if memoryOnly {
		cutoff = harnessTokenRetentionCutoffMs(now)
	}
	if !t.IsCarry() && t.TsMs > cutoff {
		e.rows = append(e.rows, t)
		e.bytes += sessionTurnBytes(t)
	}
}

func sessionTurnBytes(t wsmeta.SessionTokenUsageTurn) int {
	return 192 + len(t.EventID) + len(t.ReplyID) + len(t.RootReplyID) + len(t.AgentID) + len(t.ParentID) + len(t.Harness) + len(t.AccountKey) + len(t.Model) + costAttributionBytes
}

func (e *sessionUsageEntry) prune(now int64, memoryOnly bool) {
	cutoff := now - sessionUsage5hMs
	if memoryOnly {
		cutoff = harnessTokenRetentionCutoffMs(now)
	}
	kept := e.rows[:0]
	for _, t := range e.rows {
		if t.TsMs > cutoff {
			kept = append(kept, t)
		} else {
			e.bytes -= sessionTurnBytes(t)
		}
	}
	clear(e.rows[len(kept):])
	e.rows = kept
	// Release the backing array after large windows expire.
	if cap(e.rows) > 2*len(e.rows)+64 {
		e.rows = append([]wsmeta.SessionTokenUsageTurn(nil), e.rows...)
	}
}

// bound evicts idle views first, then oldest active entries under the hard
// budget. Warming entries are pinned until their single-flight load completes.
func (c *sessionUsageCache) bound(now int64, protect string) {
	for {
		idle, bytes := 0, 0
		oldestIdle, oldestAny := "", ""
		for id, e := range c.entries {
			bytes += e.bytes
			inactive := e.activeAt == 0 || e.activeAt <= now-sessionUsage5hMs
			if inactive {
				idle++
			}
			if e.warming || id == protect {
				continue
			}
			if oldestAny == "" || e.touched < c.entries[oldestAny].touched {
				oldestAny = id
			}
			if inactive && (oldestIdle == "" || e.touched < c.entries[oldestIdle].touched) {
				oldestIdle = id
			}
		}
		if idle <= sessionUsageViewedCap && len(c.entries) <= sessionUsageEntryCap && bytes <= sessionUsageByteCap {
			return
		}
		victim := oldestIdle
		if victim == "" {
			victim = oldestAny
		}
		if victim == "" {
			return
		}
		delete(c.entries, victim)
	}
}

func (c *sessionUsageCache) hasRecent(eventID string) bool {
	if eventID == "" {
		return false
	}
	return c.recent[sha256.Sum256([]byte(eventID))]
}

func (c *sessionUsageCache) remember(eventID string) bool {
	id := sha256.Sum256([]byte(eventID))
	if c.recent[id] {
		return false
	}
	if c.recent == nil {
		c.recent = map[[32]byte]bool{}
	}
	if len(c.recentOrder) < sessionUsageRecentCap {
		c.recentOrder = append(c.recentOrder, id)
	} else {
		delete(c.recent, c.recentOrder[c.recentNext])
		c.recentOrder[c.recentNext] = id
		c.recentNext = (c.recentNext + 1) % sessionUsageRecentCap
	}
	c.recent[id] = true
	return true
}

// recordSessionUsageLocked shares the global bucket's already-sanitized values.
// Duplicate deliveries affect neither the session cache nor its pending ledger.
func (s *planUsageStore) recordSessionUsageLocked(d HarnessTokenUsageDelta, b wsmeta.HarnessTokenUsageBucket, now int64) {
	id := strings.TrimSpace(d.ReplyID)
	if id == "" {
		return
	}
	event := strings.TrimSpace(d.EventID)
	if event == "" {
		event = fmt.Sprintf("%s:d:%d:%d", id, b.UpdatedAt, sessionUsageSequence.Add(1))
	}
	if _, ok := s.sessionPending[event]; ok {
		return
	}
	if !s.sessionUsage.remember(event) {
		return
	}
	root, agent := strings.TrimSpace(d.RootReplyID), strings.TrimSpace(d.AgentID)
	if root == "" {
		root = id
	}
	if agent == "" {
		agent = id
	}
	t := wsmeta.SessionTokenUsageTurn{
		EventID: event, TsMs: b.UpdatedAt, ReplyID: id, RootReplyID: root, AgentID: agent, ParentID: strings.TrimSpace(d.ParentID),
		Harness: b.Harness, AccountKey: b.AccountKey, Model: b.Model,
		InputTokens: b.InputTokens, OutputTokens: b.OutputTokens, CacheReadTokens: b.CacheReadTokens, CacheWriteTokens: b.CacheWriteTokens, Turns: b.Turns,
	}
	e := s.sessionUsage.entry(id)
	e.activeAt = now
	if s.meta == nil {
		e.warm = true
	}
	if e.warm {
		e.prune(now, s.meta == nil)
		e.add(t, now, s.meta == nil)
	}
	if s.meta != nil {
		if s.sessionPending == nil {
			s.sessionPending = map[string]wsmeta.SessionTokenUsageTurn{}
		}
		s.sessionPending[event] = t
	}
	s.sessionUsage.bound(now, "")
}

func (s *planUsageStore) setSessionUsageWarmHook(fn func(replyID string)) {
	s.mu.Lock()
	s.sessionWarmHook = fn
	s.mu.Unlock()
}

// sessionSelfUsage performs no SQLite or file I/O, including on a cold miss.
func (s *planUsageStore) sessionSelfUsage(replyID string, nowMs int64) (sessionSelfUsageView, bool) {
	return s.sessionSelfUsageLookup(replyID, nowMs, true)
}

// sessionSelfUsageLookup admits cold loads only for targeted projections.
func (s *planUsageStore) sessionSelfUsageLookup(replyID string, nowMs int64, warm bool) (sessionSelfUsageView, bool) {
	if s == nil || replyID == "" {
		return sessionSelfUsageView{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if nowMs <= 0 {
		nowMs = s.nowTime().UnixMilli()
	}
	if !warm {
		e := s.sessionUsage.entries[replyID]
		if e == nil || !e.warm {
			return sessionSelfUsageView{}, false
		}
	}
	e := s.sessionUsage.entry(replyID)
	if s.meta == nil {
		e.warm = true
	}
	if !e.warm {
		if !e.warming && !s.closed && s.sessionUsage.allowWarm(replyID, nowMs) {
			// Refuse new pinned loads at the hard entry budget.
			s.sessionUsage.bound(nowMs, replyID)
			if len(s.sessionUsage.entries) <= sessionUsageEntryCap {
				e.warming = true
				s.probes.Add(1)
				go s.warmSessionUsage(replyID, e)
			}
		}
		s.sessionUsage.bound(nowMs, "")
		return sessionSelfUsageView{}, false
	}
	e.prune(nowMs, s.meta == nil)
	all, rolling := newTokenMatrixModelAgg(s.pricingCatalog()), newTokenMatrixModelAgg(s.pricingCatalog())
	for _, b := range e.totals {
		all.add(b)
	}
	bins := make([]int64, 20)
	for _, t := range e.rows {
		if t.TsMs <= nowMs-sessionUsage5hMs || t.TsMs > nowMs {
			continue
		}
		b := sessionTurnBucket(t)
		rolling.add(b)
		// Right-closed bins: the newest bin includes the exact 'now' turn.
		idx := (t.TsMs - (nowMs - sessionUsage5hMs) - 1) / sessionUsageBinMs
		bins[idx] += b.InputTokens + b.OutputTokens + b.CacheReadTokens + b.CacheWriteTokens
	}
	s.sessionUsage.bound(nowMs, "")
	return sessionSelfUsageView{all.totals(), rolling.totals(), bins}, true
}

func (s *planUsageStore) warmSessionUsage(id string, e *sessionUsageEntry) {
	defer s.probes.Done()
	s.usageFlushMu.Lock()
	ctx := s.lifetimeCtx
	if ctx == nil {
		ctx = context.Background()
	}
	now := s.nowTime().UnixMilli()
	snapshot, err := s.meta.LoadSessionTokenUsageSnapshot(ctx, id, now-sessionUsage5hMs)
	candidate := &sessionUsageEntry{totals: map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}, bytes: 128 + len(id) + costAttributionBytes}
	if err == nil {
		for _, t := range snapshot.Totals {
			// These aggregates include carry but must not enter rolling rows.
			t.EventID = wsmeta.SessionTokenUsageCarryPrefix
			candidate.add(t, now, false)
		}
		candidate.rows = snapshot.Rows
		for _, t := range candidate.rows {
			candidate.bytes += sessionTurnBytes(t)
		}
	}
	// This set covers only the current debounce's pending identities, never
	// retained history. The flush barrier keeps them stable until publication.
	seen := map[string]bool{}
	for err == nil {
		s.mu.Lock()
		var pending []wsmeta.SessionTokenUsageTurn
		for event, t := range s.sessionPending {
			if t.ReplyID == id && !seen[event] {
				pending = append(pending, t)
			}
		}
		if len(pending) == 0 {
			// No ingest can cross this final check/publication under mu.
			candidate.touched, candidate.activeAt = e.touched, e.activeAt
			candidate.warm = true
			*e = *candidate
			for _, t := range e.rows[max(0, len(e.rows)-sessionUsageRecentCap):] {
				s.sessionUsage.remember(t.EventID)
			}
			// Refresh pending IDs last so loading the window cannot evict them.
			for event := range seen {
				s.sessionUsage.remember(event)
			}
			hook := s.sessionWarmHook
			s.sessionUsage.bound(s.nowTime().UnixMilli(), "")
			s.mu.Unlock()
			s.usageFlushMu.Unlock()
			if hook != nil {
				hook(id)
			}
			return
		}
		s.mu.Unlock()

		ids := make([]string, len(pending))
		for i, t := range pending {
			ids[i] = t.EventID
		}
		var persisted map[string]bool
		persisted, err = s.meta.LoadSessionTokenUsageEventIDs(ctx, ids)
		if err != nil {
			break
		}
		for _, t := range pending {
			seen[t.EventID] = true
			if !persisted[t.EventID] {
				candidate.add(t, now, false)
			}
		}
		if len(candidate.rows) > wsmeta.SessionTokenUsageWindowRowCap {
			err = wsmeta.ErrSessionTokenUsageWindowLimit
		}
		// Ingestion during either query remains in sessionPending. Reconcile
		// that next batch outside mu before exposing the complete candidate.
	}
	s.mu.Lock()
	e.warming = false
	// A full window is a capacity refusal, not a transient store error. Keep
	// normal admission pacing so repeated renders cannot start a warm storm.
	if !errors.Is(err, wsmeta.ErrSessionTokenUsageWindowLimit) {
		delete(s.sessionUsage.rewarmAfter, id)
	}
	s.sessionUsage.bound(s.nowTime().UnixMilli(), "")
	s.mu.Unlock()
	s.usageFlushMu.Unlock()
}
