package wsdashboard

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

const (
	defaultTokenUsageFlushDebounce = 30 * time.Second
	tokenMatrixWeeklyCount         = 5
	tokenMatrixHourlyCount         = wsmeta.HarnessUsageRetentionDays * 24
	tokenMatrixWeekMs              = 7 * 24 * wsmeta.HarnessUsageBucketMs
	tokenMatrix3HBucketMs          = 3 * wsmeta.HarnessUsageBucketMs
	tokenMatrix3HWindowDays        = 8
	tokenMatrix3HWindowMs          = tokenMatrix3HWindowDays * 24 * wsmeta.HarnessUsageBucketMs
	tokenMatrixResetSkewTolerance  = 5 * int64(time.Minute/time.Millisecond)
)

// Named columns keep account filters and the canonical wire roster in sync.
const (
	columnClaude = iota
	columnCodex
	columnAgy
	columnPi
	columnWerk
)

// Retained name check: canonical five-card harness matrix columns matching the
// dashboard usage UI (TestTokenMatrixWeeklyResetAnchoring3HBucketsAndZeroIOHTTP).
var tokenMatrixCanonicalHarnesses = []string{
	columnClaude: "claude",
	columnCodex:  "codex",
	columnAgy:    "agy",
	columnPi:     "pi-rpc",
	columnWerk:   "werk",
}

// HarnessTokenUsageDelta carries one normalized per-turn or per-message token
// delta from a wsagent backend into the dashboard's RAM cache and debounced
// wsmeta WAL store. Input is raw non-cached input tokens.
type HarnessTokenUsageDelta struct {
	// OpenRouterFingerprint is SHA-256 hex from credential use. Empty means unattributed.
	OpenRouterFingerprint string `json:"-"`
	Werk                  *wsmeta.WerkUsageDetail
	Provider              string
	EventKind             string
	Cost                  wsmeta.ReportedCost
	ProjectRoot           string
	AtMs                  int64
	Harness               string
	AccountKey            string
	Model                 string
	Input                 int64
	Output                int64
	CacheRead             int64
	CacheWrite            int64
	Turns                 int64
	SourceEventTokenUsage bool
	EventID               string
	ReplyID               string
	RootReplyID           string
	AgentID               string
	ParentID              string
}

type tokenMatrixTotals struct {
	CostSources        usageCostSources `json:"costSources"`
	PricedUSD          float64          `json:"pricedUSD"`
	PricedTokens       int64            `json:"pricedTokens"`
	UnpricedTokens     int64            `json:"unpricedTokens"`
	UnmatchedModelRows int64            `json:"unmatchedModelRows"`
	Input              int64            `json:"input"`
	Output             int64            `json:"output"`
	CacheRead          int64            `json:"cacheRead"`
	CacheWrite         int64            `json:"cacheWrite"`
	Turns              int64            `json:"turns"`
}

type tokenMatrixModelTotals struct {
	CostSources        usageCostSources `json:"costSources"`
	PricedUSD          float64          `json:"pricedUSD"`
	PricedTokens       int64            `json:"pricedTokens"`
	UnpricedTokens     int64            `json:"unpricedTokens"`
	UnmatchedModelRows int64            `json:"unmatchedModelRows"`
	Model              string           `json:"model"`
	Input              int64            `json:"input"`
	Output             int64            `json:"output"`
	CacheRead          int64            `json:"cacheRead"`
	CacheWrite         int64            `json:"cacheWrite"`
	Turns              int64            `json:"turns"`
	InputSource        string           `json:"inputSource,omitempty"`
	OutputSource       string           `json:"outputSource,omitempty"`
	CacheReadSource    string           `json:"cacheReadSource,omitempty"`
	CacheWriteSource   string           `json:"cacheWriteSource,omitempty"`
}

type tokenMatrixWeeklyWindow struct {
	StartMs int64                    `json:"startMs"`
	EndMs   int64                    `json:"endMs"`
	Current bool                     `json:"current,omitempty"`
	Totals  tokenMatrixTotals        `json:"totals"`
	Models  []tokenMatrixModelTotals `json:"models"`
}

type tokenMatrixBucket3h struct {
	BucketStart int64                    `json:"bucketStart"`
	Totals      tokenMatrixTotals        `json:"totals"`
	Models      []tokenMatrixModelTotals `json:"models"`
}

var tokenMatrixRollingWindows = [...]struct {
	key   string
	hours int64
}{{"3h", 3}, {"24h", 24}, {"7d", 7 * 24}, {"35d", tokenMatrixHourlyCount}}

type tokenMatrixRollingWindow struct {
	StartMs int64                    `json:"startMs"`
	EndMs   int64                    `json:"endMs"`
	Totals  tokenMatrixTotals        `json:"totals"`
	Models  []tokenMatrixModelTotals `json:"models"`
}

// Offset, input, output, cache read, cache write, turns.
type tokenMatrixHourlyRow [6]int64

type tokenMatrixHarnessView struct {
	Harness       string                              `json:"harness"`
	ResetAnchor   string                              `json:"resetAnchor"`
	ResetsAt      int64                               `json:"resetsAt"`
	Totals7d      tokenMatrixTotals                   `json:"totals7d"`
	Totals35d     tokenMatrixTotals                   `json:"totals35d"`
	Models7d      []tokenMatrixModelTotals            `json:"models7d"`
	Models35d     []tokenMatrixModelTotals            `json:"models35d"`
	WeeklyWindows []tokenMatrixWeeklyWindow           `json:"weeklyWindows"`
	Buckets3h     []tokenMatrixBucket3h               `json:"buckets3h"`
	Rolling       map[string]tokenMatrixRollingWindow `json:"rolling"`
	Hourly        []tokenMatrixHourlyRow              `json:"hourly"`
}

// tokenMatrixPayload is the additive /rail/usage?history=1 tokenMatrix response
// backing per-harness 7D reset-window (~5 weeks) and 3H rotating (~8 days) views.
type tokenMatrixPayload struct {
	Slots         []telemetrySlot                   `json:"slots"`
	Pricing       wspricing.Metadata                `json:"pricing"`
	SchemaVersion int                               `json:"schemaVersion"`
	BucketMs      int64                             `json:"bucketMs"`
	Bucket3hMs    int64                             `json:"bucket3hMs"`
	RetentionDays int                               `json:"retentionDays"`
	WeeklyCount   int                               `json:"weeklyCount"`
	Window3hStart int64                             `json:"window3hStart"`
	Window3hEnd   int64                             `json:"window3hEnd"`
	HourlyStart   int64                             `json:"hourlyStart"`
	HourlyCount   int                               `json:"hourlyCount"`
	Harnesses     map[string]tokenMatrixHarnessView `json:"harnesses"`
}

// Retained name check: persisted/wire token-bucket harness aliases normalize
// codex_openai -> codex and legacy pi/pirpc -> pi-rpc
// (TestTokenMatrixWeeklyResetAnchoring3HBucketsAndZeroIOHTTP).
func normalizeTokenMatrixHarness(raw string) string {
	h := strings.ToLower(strings.TrimSpace(raw))
	switch h {
	case codexOpenAIUnifiedHarness:
		return "codex"
	case "pirpc", "pi":
		return "pi-rpc"
	default:
		return h
	}
}

func floorTokenMatrix3HBucket(ms int64) int64 {
	if ms <= 0 {
		return 0
	}
	return (ms / tokenMatrix3HBucketMs) * tokenMatrix3HBucketMs
}

func harnessTokenRetentionCutoffMs(nowMs int64) int64 {
	if nowMs <= wsmeta.HarnessUsageRetentionMs {
		return 0
	}
	return wsmeta.FloorHarnessBucketStart(nowMs - wsmeta.HarnessUsageRetentionMs)
}

func sanitizeHarnessTokenUsageDelta(d HarnessTokenUsageDelta, nowMs int64) (wsmeta.HarnessTokenUsageBucket, bool) {
	harness := normalizeTokenMatrixHarness(d.Harness)
	if harness == "" {
		return wsmeta.HarnessTokenUsageBucket{}, false
	}
	clamp := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	in := clamp(d.Input)
	out := clamp(d.Output)
	cr := clamp(d.CacheRead)
	cw := clamp(d.CacheWrite)
	turns := clamp(d.Turns)
	if in == 0 && out == 0 && cr == 0 && cw == 0 && turns == 0 {
		return wsmeta.HarnessTokenUsageBucket{}, false
	}
	if turns == 0 {
		turns = 1
	}
	at := d.AtMs
	if at <= 0 {
		at = nowMs
	}
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	bucketStart := wsmeta.FloorHarnessBucketStart(at)
	if bucketStart <= 0 {
		return wsmeta.HarnessTokenUsageBucket{}, false
	}
	model := strings.TrimSpace(d.Model)
	if model == "" {
		model = "(unknown)"
	}
	return wsmeta.HarnessTokenUsageBucket{
		BucketStart:      bucketStart,
		Harness:          harness,
		AccountKey:       strings.TrimSpace(d.AccountKey),
		Model:            model,
		InputTokens:      in,
		OutputTokens:     out,
		CacheReadTokens:  cr,
		CacheWriteTokens: cw,
		Turns:            turns,
		UpdatedAt:        at,
	}, true
}

func foldHarnessTokenBucket(dst *wsmeta.HarnessTokenUsageBucket, add wsmeta.HarnessTokenUsageBucket) {
	if dst.Harness == "" {
		dst.BucketStart = add.BucketStart
		dst.Harness = add.Harness
		dst.AccountKey = add.AccountKey
		dst.Model = add.Model
	}
	dst.InputTokens += add.InputTokens
	dst.OutputTokens += add.OutputTokens
	dst.CacheReadTokens += add.CacheReadTokens
	dst.CacheWriteTokens += add.CacheWriteTokens
	dst.Turns += add.Turns
	dst.Attribution.Add(add.Attribution)
	if add.UpdatedAt > dst.UpdatedAt {
		dst.UpdatedAt = add.UpdatedAt
	}
}

func (s *planUsageStore) loadTokenUsageFromMetaLocked(snap *wsmeta.Snapshot) {
	if snap == nil || len(snap.HarnessTokenUsageBuckets) == 0 {
		return
	}
	cutoff := harnessTokenRetentionCutoffMs(s.nowTime().UnixMilli())
	if s.tokenBuckets == nil {
		s.tokenBuckets = make(map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket, len(snap.HarnessTokenUsageBuckets))
	}
	for k, v := range snap.HarnessTokenUsageBuckets {
		if k.BucketStart < cutoff {
			continue
		}
		if bucketEmpty(v) {
			continue
		}
		s.tokenBuckets[k] = v
	}
}

func (s *planUsageStore) tokenDebounce() time.Duration {
	if s.tokenFlushDebounce > 0 {
		return s.tokenFlushDebounce
	}
	return defaultTokenUsageFlushDebounce
}

// recordTokenUsage folds one normalized harness turn delta into memory immediately
// so /rail/usage reads stay zero-I/O, and schedules a debounced SQLite WAL flush.
func (s *planUsageStore) recordTokenUsage(d HarnessTokenUsageDelta) {
	if s == nil {
		return
	}
	d.ProjectRoot = normalizeUsageProjectRoot(d.ProjectRoot)
	if d.SourceEventTokenUsage {
		s.recordPiTokenUsage(d)
		return
	}
	delta, ok := sanitizeHarnessTokenUsageDelta(d, s.nowTime().UnixMilli())
	if !ok {
		return
	}
	key := delta.Key()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sealed {
		return
	}
	if s.tokenBuckets == nil {
		s.tokenBuckets = map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}
	}
	cur := s.tokenBuckets[key]
	foldHarnessTokenBucket(&cur, delta)
	s.tokenBuckets[key] = cur
	s.recordSessionUsageLocked(d, delta, s.nowTime().UnixMilli())

	daily := harnessDailyFromBucket(delta, d.ProjectRoot)
	if daily.DayStart > 0 {
		if s.harnessDaily == nil {
			s.harnessDaily = map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
		}
		addHarnessDaily(s.harnessDaily, daily)
	}
	if s.meta == nil {
		return
	}
	if daily.DayStart > 0 {
		if s.harnessDailyPending == nil {
			s.harnessDailyPending = map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
		}
		addHarnessDaily(s.harnessDailyPending, daily)
	}

	if s.tokenPending == nil {
		s.tokenPending = map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}
	}
	pend := s.tokenPending[key]
	foldHarnessTokenBucket(&pend, delta)
	s.tokenPending[key] = pend

	if s.closed {
		return
	}
	if s.tokenFlushTimer == nil {
		s.tokenFlushTimer = time.AfterFunc(s.tokenDebounce(), s.flushTokenUsageFromTimer)
	}
}

func (s *planUsageStore) flushTokenUsageFromTimer() {
	s.mu.Lock()
	s.tokenFlushTimer = nil
	if s.closed || s.sealed || s.meta == nil || (len(s.tokenPending) == 0 && len(s.sessionPending) == 0 && len(s.costPending) == 0) {
		s.mu.Unlock()
		return
	}
	s.probes.Add(1)
	ctx := s.lifetimeCtx
	s.mu.Unlock()
	defer s.probes.Done()
	_ = s.flushTokenUsage(ctx)
}

func (s *planUsageStore) stopTokenFlushLocked() {
	if s.tokenFlushTimer != nil {
		s.tokenFlushTimer.Stop()
		s.tokenFlushTimer = nil
	}
}

// flushTokenUsage drains pending 1H bucket deltas into wsmeta in one WAL
// transaction with 35-day retention pruning. Transient write errors restore the
// drained batch so no token usage is lost.
func (s *planUsageStore) flushTokenUsage(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.usageFlushMu.Lock()
	defer s.usageFlushMu.Unlock()
	s.mu.Lock()
	s.stopTokenFlushLocked()
	meta := s.meta
	if meta == nil || (len(s.tokenPending) == 0 && len(s.sessionPending) == 0 && len(s.costPending) == 0) {
		s.mu.Unlock()
		return nil
	}
	// Swap pending maps out and mark cost events in-flight under mu; slices and
	// workspace roots are built outside the lock.
	tokenOut := s.tokenPending
	s.tokenPending = nil
	sessionOut := s.sessionPending
	s.sessionPending = nil
	dailyOut := s.harnessDailyPending
	s.harnessDailyPending = nil
	costOut := s.costPending
	s.costPending = nil
	if len(costOut) > 0 {
		if s.costInFlight == nil {
			s.costInFlight = costOut
		} else {
			for id, row := range costOut {
				s.costInFlight[id] = row
			}
		}
	}
	now := s.nowTime()
	nowMs := now.UnixMilli()
	pruneBefore := harnessTokenRetentionCutoffMs(nowMs)
	werkPruneBefore := werkRetentionCutoffMs(nowMs)
	dailyPruneBefore := s.dailyRetentionCutoffMs(now)
	s.mu.Unlock()

	batch := make([]wsmeta.HarnessTokenUsageBucket, 0, len(tokenOut))
	for _, v := range tokenOut {
		batch = append(batch, v)
	}
	sessionBatch := make([]wsmeta.SessionTokenUsageTurn, 0, len(sessionOut))
	for key, row := range sessionOut {
		if _, isCost := costOut[key]; isCost {
			continue
		}
		sessionBatch = append(sessionBatch, row)
	}
	costIDs := sortedCostEventIDs(costOut)
	costEvents := make([]wsmeta.HarnessCostEvent, 0, len(costIDs))
	roots := map[string]bool{}
	for _, id := range costIDs {
		ev := costOut[id].event
		costEvents = append(costEvents, ev)
		roots[ev.ProjectRoot] = true
	}
	dailyBatch := make([]wsmeta.HarnessTokenUsageDaily, 0, len(dailyOut))
	for _, v := range dailyOut {
		dailyBatch = append(dailyBatch, v)
		roots[v.ProjectRoot] = true
	}
	s.mu.Lock()
	workspaces := s.usageWorkspaceBatchLocked(roots, nowMs)
	s.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	acceptedIDs := map[string]bool{}
	err := meta.FlushHarnessTokenUsage(ctx, wsmeta.HarnessTokenUsageFlush{
		CostEvents: costEvents, AcceptedCostIDs: acceptedIDs,
		Buckets: batch, PruneBeforeMs: pruneBefore,
		Daily: dailyBatch, DailyPruneBeforeMs: dailyPruneBefore,
		Workspaces:   workspaces,
		SessionTurns: sessionBatch, SessionPruneBeforeMs: pruneBefore,
		WerkPruneBeforeMs: werkPruneBefore,
	})
	if err != nil {
		s.mu.Lock()
		s.restoreCostSessionPendingLocked(sessionOut)
		if len(costIDs) > 0 {
			if s.costPending == nil {
				s.costPending = map[string]pendingCostEvent{}
			}
			for _, id := range costIDs {
				row, ok := s.costInFlight[id]
				if !ok {
					continue
				}
				delete(s.costInFlight, id)
				if _, exists := s.costPending[id]; !exists {
					s.costPending[id] = row
				}
			}
			if len(s.costInFlight) == 0 {
				s.costInFlight = nil
			}
		}
		if len(batch) > 0 {
			if s.tokenPending == nil {
				s.tokenPending = make(map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket, len(batch))
			}
			for _, v := range batch {
				k := v.Key()
				cur := s.tokenPending[k]
				foldHarnessTokenBucket(&cur, v)
				s.tokenPending[k] = cur
			}
		}
		if len(dailyBatch) > 0 {
			if s.harnessDailyPending == nil {
				s.harnessDailyPending = map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
			}
			for _, v := range dailyBatch {
				addHarnessDaily(s.harnessDailyPending, v)
			}
		}
		if !s.closed && !s.sealed && !errors.Is(err, wsmeta.ErrClosed) && s.tokenFlushTimer == nil {
			s.tokenFlushTimer = time.AfterFunc(s.tokenDebounce(), s.flushTokenUsageFromTimer)
		}
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	s.applyUsageWorkspacesLocked(workspaces)
	werkAdmitted := false
	for _, id := range costIDs {
		row, ok := s.costInFlight[id]
		if !ok {
			continue
		}
		delete(s.costInFlight, id)
		ev := row.event
		if acceptedIDs[id] {
			if _, ok := ev.WerkUsage(); ok {
				werkAdmitted = true
			}
			if row.deferred && s.sessionUsage.remember(id) {
				s.applyCostEventLocked(ev, nowMs, pruneBefore, dailyPruneBefore, false)
			}
		} else if row.deferred {
			s.sessionUsage.remember(id)
		} else {
			s.rollbackCostEventLocked(ev, pruneBefore, dailyPruneBefore, werkPruneBefore)
		}
	}
	if len(s.costInFlight) == 0 {
		s.costInFlight = nil
	}
	for k := range s.harnessDaily {
		if k.DayStart < dailyPruneBefore {
			delete(s.harnessDaily, k)
		}
	}
	if werkAdmitted {
		for k := range s.werkDaily {
			if k.DayStart < dailyPruneBefore {
				delete(s.werkDaily, k)
			}
		}
	}
	s.pruneUsageWorkspacesLocked()
	for k := range s.tokenBuckets {
		if k.BucketStart < pruneBefore {
			delete(s.tokenBuckets, k)
		}
	}
	if werkAdmitted {
		for k := range s.werkBuckets {
			if k.BucketStart < werkPruneBefore {
				delete(s.werkBuckets, k)
			}
		}
	}
	pruneOpenRouterUsageLocked(s.openRouterUsage, werkPruneBefore)
	s.mu.Unlock()
	return nil
}

func nextUTCWeekEndMs(nowMs int64) int64 {
	t := time.UnixMilli(nowMs).UTC()
	daysSinceMon := (int(t.Weekday()) + 6) % 7
	weekStart := time.Date(t.Year(), t.Month(), t.Day()-daysSinceMon, 0, 0, 0, 0, time.UTC)
	end := weekStart.AddDate(0, 0, 7).UnixMilli()
	if end <= nowMs {
		end += tokenMatrixWeekMs
	}
	return end
}

func alignWeeklyResetEndMs(observedResetMs, nowMs int64) (int64, string) {
	if observedResetMs <= 0 {
		return nextUTCWeekEndMs(nowMs), "utc_week"
	}
	end := observedResetMs
	if end <= nowMs {
		steps := (nowMs-end)/tokenMatrixWeekMs + 1
		end += steps * tokenMatrixWeekMs
	} else if end > nowMs+tokenMatrixWeekMs+tokenMatrixResetSkewTolerance {
		steps := (end - nowMs - 1) / tokenMatrixWeekMs
		end -= steps * tokenMatrixWeekMs
	}
	return end, "seven_day"
}

type tokenMatrixModelAgg struct {
	catalog   wspricing.Catalog
	raw       tokenMatrixTotals
	models    map[string]*tokenMatrixModelTotals
	order     []string
	residual  map[string]wspricing.Tokens
	finalized bool
}

func newTokenMatrixModelAgg(catalogs ...wspricing.Catalog) *tokenMatrixModelAgg {
	c := wspricing.Builtin()
	if len(catalogs) > 0 {
		c = catalogs[0]
	}
	return &tokenMatrixModelAgg{catalog: c, models: map[string]*tokenMatrixModelTotals{}, residual: map[string]wspricing.Tokens{}}
}

func (t *tokenMatrixTotals) add(b wsmeta.HarnessTokenUsageBucket) {
	t.CostSources.addAttribution(b.Attribution)
	t.PricedUSD = t.CostSources.combinedUSD()
	t.PricedTokens = t.CostSources.combinedTokens()
	t.Input += b.InputTokens
	t.Output += b.OutputTokens
	t.CacheRead += b.CacheReadTokens
	t.CacheWrite += b.CacheWriteTokens
	t.Turns += b.Turns
}

func subtractAttributedTokens(total int64, shares ...int64) int64 {
	if total <= 0 {
		return 0
	}
	for _, share := range shares {
		if share <= 0 {
			continue
		}
		if share >= total {
			return 0
		}
		total -= share
	}
	return total
}

func residualCatalogTokens(b wsmeta.HarnessTokenUsageBucket) wspricing.Tokens {
	provider, pi := b.Attribution.ProviderActual, b.Attribution.PiEstimate
	return wspricing.Tokens{
		Input:      subtractAttributedTokens(b.InputTokens, provider.Input, pi.Input),
		Output:     subtractAttributedTokens(b.OutputTokens, provider.Output, pi.Output),
		CacheRead:  subtractAttributedTokens(b.CacheReadTokens, provider.CacheRead, pi.CacheRead),
		CacheWrite: subtractAttributedTokens(b.CacheWriteTokens, provider.CacheWrite, pi.CacheWrite),
	}
}

func residualTokensPresent(t wspricing.Tokens) bool {
	return t.Input > 0 || t.Output > 0 || t.CacheRead > 0 || t.CacheWrite > 0
}

// finalize sorts model keys once and prices each model once from accumulated
// integer residual dimensions. Totals and model rows stay exact regardless of
// ingest order because catalog estimates sum in sorted key order.
func (a *tokenMatrixModelAgg) finalize() {
	if a == nil || a.finalized {
		return
	}
	a.order = make([]string, 0, len(a.models))
	for model := range a.models {
		a.order = append(a.order, model)
	}
	sort.Strings(a.order)
	var totalUSD float64
	var totalPriced, totalUnpriced, totalUnmatched int64
	for _, model := range a.order {
		m := a.models[model]
		residual := a.residual[model]
		e := a.catalog.Estimate(model, residual)
		m.CostSources.PricingCatalogEstimate = usageCostSource{USD: e.PricedUSD, Tokens: e.PricedTokens}
		m.PricedUSD = m.CostSources.combinedUSD()
		m.PricedTokens = m.CostSources.combinedTokens()
		m.UnpricedTokens = e.UnpricedTokens
		m.UnmatchedModelRows = 0
		m.InputSource = e.InputSource
		m.OutputSource = e.OutputSource
		m.CacheReadSource = e.CacheReadSource
		m.CacheWriteSource = e.CacheWriteSource
		// Count unmatched model rows once, only when residual tokens need a rate.
		if !e.Matched && residualTokensPresent(residual) {
			m.UnmatchedModelRows = 1
			totalUnmatched++
		}
		totalUSD += e.PricedUSD
		totalPriced += e.PricedTokens
		totalUnpriced += e.UnpricedTokens
	}
	a.raw.CostSources.PricingCatalogEstimate = usageCostSource{USD: totalUSD, Tokens: totalPriced}
	a.raw.PricedUSD = a.raw.CostSources.combinedUSD()
	a.raw.PricedTokens = a.raw.CostSources.combinedTokens()
	a.raw.UnpricedTokens = totalUnpriced
	a.raw.UnmatchedModelRows = totalUnmatched
	a.finalized = true
}

func (a *tokenMatrixModelAgg) totals() tokenMatrixTotals {
	a.finalize()
	return a.raw
}

func (a *tokenMatrixModelAgg) add(b wsmeta.HarnessTokenUsageBucket) {
	if a.finalized {
		a.finalized = false
		a.order = nil
	}
	a.raw.add(b)
	model := b.Model
	if model == "" {
		model = "(unknown)"
	}
	m := a.models[model]
	if m == nil {
		m = &tokenMatrixModelTotals{Model: model}
		a.models[model] = m
	}
	m.CostSources.addAttribution(b.Attribution)
	// Accumulate residual dimensions as integers per model so reported shares
	// are consumed once and pricing is stable regardless of ingest order.
	residual := a.residual[model]
	part := residualCatalogTokens(b)
	residual.Input += part.Input
	residual.Output += part.Output
	residual.CacheRead += part.CacheRead
	residual.CacheWrite += part.CacheWrite
	a.residual[model] = residual
	m.Input += b.InputTokens
	m.Output += b.OutputTokens
	m.CacheRead += b.CacheReadTokens
	m.CacheWrite += b.CacheWriteTokens
	m.Turns += b.Turns
}

func (a *tokenMatrixModelAgg) sortedModels() []tokenMatrixModelTotals {
	if a == nil {
		return []tokenMatrixModelTotals{}
	}
	a.finalize()
	if len(a.models) == 0 {
		return []tokenMatrixModelTotals{}
	}
	rows := make([]tokenMatrixModelTotals, 0, len(a.models))
	for _, model := range a.order {
		rows = append(rows, *a.models[model])
	}
	sort.Slice(rows, func(i, j int) bool {
		ti := rows[i].Input + rows[i].Output + rows[i].CacheRead + rows[i].CacheWrite
		tj := rows[j].Input + rows[j].Output + rows[j].CacheRead + rows[j].CacheWrite
		if ti != tj {
			return ti > tj
		}
		return rows[i].Model < rows[j].Model
	})
	return rows
}

// latestSevenDayResetsLocked inspects only in-memory entries and already-loaded
// history memos (zero disk I/O) for each harness's latest seven_day reset time.
func (s *planUsageStore) latestSevenDayResetsLocked(entries []planUsageEntry) map[string]int64 {
	type bestReset struct {
		asOf    int64
		resetAt int64
	}
	best := map[string]bestReset{}
	consider := func(rawHarness string, kind string, asOf, resetAt int64, disabled bool) {
		if disabled || kind != wslive.LimitSevenDay || resetAt <= 0 {
			return
		}
		h := normalizeTokenMatrixHarness(historyHarnessFor(rawHarness))
		if h == "" {
			return
		}
		prev, ok := best[h]
		if !ok || asOf > prev.asOf || (asOf == prev.asOf && resetAt > prev.resetAt) {
			best[h] = bestReset{asOf: asOf, resetAt: resetAt}
		}
	}
	for _, e := range entries {
		for _, w := range e.Windows {
			asOf := w.AsOf
			if asOf == 0 {
				asOf = e.AsOf
			}
			consider(e.Harness, w.Kind, asOf, w.ResetsAt, w.Disabled)
		}
	}
	for _, memo := range []*planUsageHistoryMemo{&s.hist, &s.agyHist} {
		if !memo.ok {
			continue
		}
		for _, r := range memo.file.Records {
			consider(r.Sample.Harness, r.Sample.Kind, r.Sample.AsOf, r.Sample.ResetsAt, false)
		}
	}
	out := make(map[string]int64, len(best))
	for h, b := range best {
		out[h] = b.resetAt
	}
	return out
}

func activeTokenBucketHarness(b wsmeta.HarnessTokenUsageBucket, cutoff int64) string {
	if b.BucketStart < cutoff || bucketEmpty(b) {
		return ""
	}
	return normalizeTokenMatrixHarness(b.Harness)
}

// tokenMatrixView projects reset-aligned weeks, rolling windows and UTC
// buckets strictly from RAM (zero disk I/O).
func (s *planUsageStore) tokenMatrixView(snapshot *telemetrySnapshot, nowMs int64) *tokenMatrixPayload {
	if s == nil {
		return nil
	}
	if nowMs <= 0 {
		nowMs = s.nowTime().UnixMilli()
	}
	bucket3hNow := floorTokenMatrix3HBucket(nowMs)
	if bucket3hNow <= 0 {
		return nil
	}
	window3hEnd := bucket3hNow + tokenMatrix3HBucketMs
	window3hStart := window3hEnd - tokenMatrix3HWindowMs
	cutoff35d := harnessTokenRetentionCutoffMs(nowMs)
	hourlyEnd := wsmeta.FloorHarnessBucketStart(nowMs) + wsmeta.HarnessUsageBucketMs
	hourlyStart := hourlyEnd - tokenMatrixHourlyCount*wsmeta.HarnessUsageBucketMs

	// Standalone views have no quota entries. History already owns the
	// matching slot set, even if the active account has since changed.
	var piSlot string
	if snapshot == nil {
		piSlot = s.telemetryPiSlot()
	} else if snapshot.slots.choices == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if snapshot == nil {
		snapshot = &telemetrySnapshot{slots: s.telemetrySlotsLocked(nil, piSlot, nowMs)}
	}

	catalog := s.pricingCatalog()
	resets := s.latestSevenDayResetsLocked(snapshot.entries)
	slots := snapshot.slots

	// Group active buckets by harness from RAM.
	byHarness := map[string][]wsmeta.HarnessTokenUsageBucket{}
	harnessSet := map[string]struct{}{}
	activeCount := 0
	for _, b := range s.tokenBuckets {
		h := activeTokenBucketHarness(b, cutoff35d)
		if h == "" {
			continue
		}
		slots.observe(h, b, nowMs)
		harnessSet[h] = struct{}{}
		byHarness[h] = append(byHarness[h], b)
		activeCount++
	}
	if activeCount == 0 {
		return nil
	}
	for _, h := range tokenMatrixCanonicalHarnesses {
		harnessSet[h] = struct{}{}
	}

	harnesses := make(map[string]tokenMatrixHarnessView, len(harnessSet))
	for h := range harnessSet {
		currentEndMs, anchor := alignWeeklyResetEndMs(resets[h], nowMs)
		weeklyWindows := make([]tokenMatrixWeeklyWindow, tokenMatrixWeeklyCount)
		weeklyAggs := make([]*tokenMatrixModelAgg, tokenMatrixWeeklyCount)
		for i := 0; i < tokenMatrixWeeklyCount; i++ {
			wStart := currentEndMs - int64(tokenMatrixWeeklyCount-i)*tokenMatrixWeekMs
			wEnd := wStart + tokenMatrixWeekMs
			weeklyWindows[i] = tokenMatrixWeeklyWindow{
				StartMs: wStart,
				EndMs:   wEnd,
				Current: i == tokenMatrixWeeklyCount-1,
			}
			weeklyAggs[i] = newTokenMatrixModelAgg(catalog)
		}
		agg35d := newTokenMatrixModelAgg(catalog)
		buckets3hAgg := map[int64]*tokenMatrixModelAgg{}
		var hourlyAgg [tokenMatrixHourlyCount]tokenMatrixTotals
		var rollingAggs [len(tokenMatrixRollingWindows)]*tokenMatrixModelAgg
		for i := range rollingAggs {
			rollingAggs[i] = newTokenMatrixModelAgg(catalog)
		}

		for _, b := range byHarness[h] {
			agg35d.add(b)
			if b.BucketStart >= hourlyStart && b.BucketStart < hourlyEnd {
				offset := (b.BucketStart - hourlyStart) / wsmeta.HarnessUsageBucketMs
				hourlyAgg[offset].add(b)
				for i, window := range tokenMatrixRollingWindows {
					if offset >= tokenMatrixHourlyCount-window.hours {
						rollingAggs[i].add(b)
					}
				}
			}
			if b.BucketStart >= weeklyWindows[0].StartMs && b.BucketStart < weeklyWindows[tokenMatrixWeeklyCount-1].EndMs {
				for i := range weeklyWindows {
					if b.BucketStart >= weeklyWindows[i].StartMs && b.BucketStart < weeklyWindows[i].EndMs {
						weeklyAggs[i].add(b)
						break
					}
				}
			}
			if b.BucketStart >= window3hStart && b.BucketStart < window3hEnd {
				b3 := floorTokenMatrix3HBucket(b.BucketStart)
				ba := buckets3hAgg[b3]
				if ba == nil {
					ba = newTokenMatrixModelAgg(catalog)
					buckets3hAgg[b3] = ba
				}
				ba.add(b)
			}
		}

		for i := range weeklyWindows {
			weeklyWindows[i].Totals = weeklyAggs[i].totals()
			weeklyWindows[i].Models = weeklyAggs[i].sortedModels()
		}
		buckets3h := make([]tokenMatrixBucket3h, 0, len(buckets3hAgg))
		for b3, ba := range buckets3hAgg {
			buckets3h = append(buckets3h, tokenMatrixBucket3h{
				BucketStart: b3,
				Totals:      ba.totals(),
				Models:      ba.sortedModels(),
			})
		}
		sort.Slice(buckets3h, func(i, j int) bool {
			return buckets3h[i].BucketStart < buckets3h[j].BucketStart
		})

		hourly := []tokenMatrixHourlyRow{}
		for offset, t := range hourlyAgg {
			if t != (tokenMatrixTotals{}) {
				hourly = append(hourly, tokenMatrixHourlyRow{int64(offset), t.Input, t.Output, t.CacheRead, t.CacheWrite, t.Turns})
			}
		}
		rolling := make(map[string]tokenMatrixRollingWindow, len(tokenMatrixRollingWindows))
		for i, window := range tokenMatrixRollingWindows {
			rolling[window.key] = tokenMatrixRollingWindow{
				StartMs: hourlyEnd - window.hours*wsmeta.HarnessUsageBucketMs,
				EndMs:   hourlyEnd,
				Totals:  rollingAggs[i].totals(),
				Models:  rollingAggs[i].sortedModels(),
			}
		}

		currentAgg := weeklyAggs[tokenMatrixWeeklyCount-1]
		harnesses[h] = tokenMatrixHarnessView{
			Harness:       h,
			ResetAnchor:   anchor,
			ResetsAt:      currentEndMs,
			Totals7d:      currentAgg.totals(),
			Totals35d:     agg35d.totals(),
			Models7d:      currentAgg.sortedModels(),
			Models35d:     agg35d.sortedModels(),
			WeeklyWindows: weeklyWindows,
			Buckets3h:     buckets3h,
			Rolling:       rolling,
			Hourly:        hourly,
		}
	}

	return &tokenMatrixPayload{
		Slots:         slots.sorted(),
		Pricing:       catalog.Metadata(),
		SchemaVersion: 1,
		BucketMs:      wsmeta.HarnessUsageBucketMs,
		Bucket3hMs:    tokenMatrix3HBucketMs,
		RetentionDays: wsmeta.HarnessUsageRetentionDays,
		WeeklyCount:   tokenMatrixWeeklyCount,
		Window3hStart: window3hStart,
		Window3hEnd:   window3hEnd,
		HourlyStart:   hourlyStart,
		HourlyCount:   tokenMatrixHourlyCount,
		Harnesses:     harnesses,
	}
}
