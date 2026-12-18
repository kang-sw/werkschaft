package wsdashboard

import (
	"math"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

// openRouterUsageKey identifies one collapsed OpenRouter ledger projection.
// AccountKey and ProjectRoot are intentionally absent: the ledger snapshot
// collapses both, while BucketStart 0 is the lifetime aggregate and positive
// values are 3-hour UTC detail buckets. Fingerprint keeps credential identities
// separate in RAM; empty means unattributed.
type openRouterUsageKey struct {
	BucketStart int64
	Harness     string
	Model       string
	Fingerprint string
}

// normalizeOpenRouterFingerprint keeps canonical lowercase SHA-256 hex and
// treats every other value as unattributed, matching wsmeta's ledger rule.
func normalizeOpenRouterFingerprint(raw string) string {
	if wsmeta.ValidOpenRouterFingerprint(raw) {
		return raw
	}
	return ""
}

func normalizeOpenRouterLedgerHarness(raw string) string {
	// Retained name check: canonical persisted OpenRouter ledger harness values
	// are normalized before dashboard projection (TestOpenRouterUsageSQLitePipelineMixedLegacyProvenanceReplayAndRestart).
	h := wsmeta.OpenRouterUsageHarness(normalizeTokenMatrixHarness(raw))
	switch h {
	case wsmeta.HarnessPiRPC, wsmeta.HarnessWerk:
		return h
	default:
		return ""
	}
}

// normalizeOpenRouterModel strips a single leading "openrouter/" qualifier,
// matching wsmeta's SQL normalization for admitted ledger rows.
func normalizeOpenRouterModel(raw string) string {
	model := strings.TrimSpace(raw)
	if strings.HasPrefix(model, "openrouter/") {
		model = model[len("openrouter/"):]
	}
	return model
}

func openRouterWireHarness(canonical string) string {
	// Retained name check: the public OpenRouter usage wire preserves the short
	// Pi alias (TestOpenRouterUsageSQLitePipelineMixedLegacyProvenanceReplayAndRestart).
	switch canonical {
	case wsmeta.HarnessPiRPC:
		return wsmeta.HarnessPiAlias
	case wsmeta.HarnessWerk:
		return wsmeta.HarnessWerk
	default:
		return canonical
	}
}

// loadOpenRouterUsageFromMetaLocked hydrates the RAM OpenRouter projection from
// the startup SQLite snapshot.
func (s *planUsageStore) loadOpenRouterUsageFromMetaLocked(snap *wsmeta.Snapshot) {
	if snap == nil || len(snap.OpenRouterUsage) == 0 {
		return
	}
	if s.openRouterUsage == nil {
		s.openRouterUsage = make(map[openRouterUsageKey]wsmeta.HarnessTokenUsageBucket, len(snap.OpenRouterUsage))
	}
	for _, b := range snap.OpenRouterUsage {
		harness := normalizeOpenRouterLedgerHarness(b.Harness)
		model := strings.TrimSpace(b.Model)
		bucketStart := b.BucketStart
		if bucketStart > 0 {
			bucketStart = wsmeta.FloorWerkBucketStart(bucketStart)
			if bucketStart <= 0 {
				continue
			}
		} else {
			bucketStart = 0
		}
		if harness == "" || model == "" {
			continue
		}
		fp := normalizeOpenRouterFingerprint(b.OpenRouterFingerprint)
		row := b
		row.BucketStart = bucketStart
		row.Harness = harness
		row.AccountKey = ""
		row.Model = model
		row.OpenRouterFingerprint = fp
		key := openRouterUsageKey{BucketStart: bucketStart, Harness: harness, Model: model, Fingerprint: fp}
		cur := s.openRouterUsage[key]
		foldHarnessTokenBucket(&cur, row)
		s.openRouterUsage[key] = cur
	}
}

func (s *planUsageStore) applyOpenRouterUsageLocked(ev wsmeta.HarnessCostEvent, werkCutoff int64) {
	if strings.TrimSpace(ev.Provider) != wsmeta.ProviderOpenRouter {
		return
	}
	harness := normalizeOpenRouterLedgerHarness(ev.Harness)
	model := normalizeOpenRouterModel(ev.Model)
	if harness == "" || model == "" {
		return
	}
	fp := normalizeOpenRouterFingerprint(ev.OpenRouterFingerprint)
	base := wsmeta.HarnessTokenUsageBucket{
		Attribution:           ev.Attributed(),
		BucketStart:           0,
		Harness:               harness,
		Model:                 model,
		OpenRouterFingerprint: fp,
		InputTokens:           clampNonNegative(ev.InputTokens),
		OutputTokens:          clampNonNegative(ev.OutputTokens),
		CacheReadTokens:       clampNonNegative(ev.CacheReadTokens),
		CacheWriteTokens:      clampNonNegative(ev.CacheWriteTokens),
		Turns:                 1,
		UpdatedAt:             clampNonNegative(ev.TsMs),
	}
	if s.openRouterUsage == nil {
		s.openRouterUsage = map[openRouterUsageKey]wsmeta.HarnessTokenUsageBucket{}
	}
	lifeKey := openRouterUsageKey{Harness: harness, Model: model, Fingerprint: fp}
	cur := s.openRouterUsage[lifeKey]
	foldHarnessTokenBucket(&cur, base)
	s.openRouterUsage[lifeKey] = cur

	if bucketStart := wsmeta.FloorWerkBucketStart(ev.TsMs); bucketStart > 0 && (werkCutoff <= 0 || bucketStart >= werkCutoff) {
		detail := base
		detail.BucketStart = bucketStart
		detailKey := openRouterUsageKey{BucketStart: bucketStart, Harness: harness, Model: model, Fingerprint: fp}
		dcur := s.openRouterUsage[detailKey]
		foldHarnessTokenBucket(&dcur, detail)
		s.openRouterUsage[detailKey] = dcur
	}
}

func (s *planUsageStore) rollbackOpenRouterUsageLocked(ev wsmeta.HarnessCostEvent, werkCutoff int64) {
	if strings.TrimSpace(ev.Provider) != wsmeta.ProviderOpenRouter {
		return
	}
	harness := normalizeOpenRouterLedgerHarness(ev.Harness)
	model := normalizeOpenRouterModel(ev.Model)
	if harness == "" || model == "" {
		return
	}
	fp := normalizeOpenRouterFingerprint(ev.OpenRouterFingerprint)
	base := wsmeta.HarnessTokenUsageBucket{
		Attribution:           ev.Attributed(),
		Harness:               harness,
		Model:                 model,
		OpenRouterFingerprint: fp,
		InputTokens:           clampNonNegative(ev.InputTokens),
		OutputTokens:          clampNonNegative(ev.OutputTokens),
		CacheReadTokens:       clampNonNegative(ev.CacheReadTokens),
		CacheWriteTokens:      clampNonNegative(ev.CacheWriteTokens),
		Turns:                 1,
	}
	lifeKey := openRouterUsageKey{Harness: harness, Model: model, Fingerprint: fp}
	if cur, ok := s.openRouterUsage[lifeKey]; ok {
		subtractBucket(&cur, base)
		if bucketEmpty(cur) {
			delete(s.openRouterUsage, lifeKey)
		} else {
			s.openRouterUsage[lifeKey] = cur
		}
	}
	if bucketStart := wsmeta.FloorWerkBucketStart(ev.TsMs); bucketStart > 0 && (werkCutoff <= 0 || bucketStart >= werkCutoff) {
		detail := base
		detail.BucketStart = bucketStart
		detailKey := openRouterUsageKey{BucketStart: bucketStart, Harness: harness, Model: model, Fingerprint: fp}
		if cur, ok := s.openRouterUsage[detailKey]; ok {
			subtractBucket(&cur, detail)
			if bucketEmpty(cur) {
				delete(s.openRouterUsage, detailKey)
			} else {
				s.openRouterUsage[detailKey] = cur
			}
		}
	}
}

func pruneOpenRouterUsageLocked(m map[openRouterUsageKey]wsmeta.HarnessTokenUsageBucket, beforeMs int64) {
	if beforeMs <= 0 {
		return
	}
	for k := range m {
		if k.BucketStart > 0 && k.BucketStart < beforeMs {
			delete(m, k)
		}
	}
}

// applyWerkCompatibilityLocked folds an admitted event's Werk compatibility
// delta into the RAM lifetime, account, daily and 3-hour projections. SQLite
// derivation happens atomically in the cost-event flush; no pending SQL delta
// is queued here.
func (s *planUsageStore) applyWerkCompatibilityLocked(ev wsmeta.HarnessCostEvent, dailyCutoff, werkCutoff int64) {
	usage, ok := ev.WerkUsage()
	if !ok {
		return
	}
	if s.werkUsage == nil {
		s.werkUsage = map[wsmeta.WerkModelUsageKey]wsmeta.WerkModelUsage{}
	}
	key := usage.Key()
	cur := s.werkUsage[key]
	foldWerkUsage(&cur, usage)
	s.werkUsage[key] = cur

	bucketStart := wsmeta.FloorWerkBucketStart(usage.UpdatedAt)
	bucket := wsmeta.WerkModelUsageBucket{
		BucketStart:      bucketStart,
		Provider:         usage.Provider,
		AccountKey:       usage.AccountKey,
		Model:            usage.Model,
		Requests:         usage.Requests,
		InputTokens:      usage.InputTokens,
		OutputTokens:     usage.OutputTokens,
		CachedTokens:     usage.CachedTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		ReasoningTokens:  usage.ReasoningTokens,
		CostUSD:          usage.CostUSD,
		UpdatedAt:        usage.UpdatedAt,
	}
	if bucketStart > 0 && (werkCutoff <= 0 || bucketStart >= werkCutoff) {
		if s.werkBuckets == nil {
			s.werkBuckets = map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket{}
		}
		bk := bucket.Key()
		bcur := s.werkBuckets[bk]
		foldWerkUsageBucket(&bcur, bucket)
		s.werkBuckets[bk] = bcur
	}

	daily := werkDailyFromBucket(bucket, normalizeUsageProjectRoot(ev.ProjectRoot))
	if daily.DayStart > 0 && (dailyCutoff <= 0 || daily.DayStart >= dailyCutoff) {
		if s.werkDaily == nil {
			s.werkDaily = map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
		}
		addWerkDaily(s.werkDaily, daily)
	}
}

func subtractWerkUsageRow(dst *wsmeta.WerkModelUsage, sub wsmeta.WerkModelUsage) {
	dst.Requests = clampNonNegative(dst.Requests - sub.Requests)
	dst.InputTokens = clampNonNegative(dst.InputTokens - sub.InputTokens)
	dst.OutputTokens = clampNonNegative(dst.OutputTokens - sub.OutputTokens)
	dst.CachedTokens = clampNonNegative(dst.CachedTokens - sub.CachedTokens)
	dst.CacheWriteTokens = clampNonNegative(dst.CacheWriteTokens - sub.CacheWriteTokens)
	dst.ReasoningTokens = clampNonNegative(dst.ReasoningTokens - sub.ReasoningTokens)
	dst.CostUSD -= sub.CostUSD
	if dst.CostUSD < 0 || math.Abs(dst.CostUSD) < 1e-15 {
		dst.CostUSD = 0
	}
}

func werkUsageRowEmpty(u wsmeta.WerkModelUsage) bool {
	return u.Requests == 0 && u.InputTokens == 0 && u.OutputTokens == 0 && u.CachedTokens == 0 &&
		u.CacheWriteTokens == 0 && u.ReasoningTokens == 0 && u.CostUSD == 0
}

func subtractWerkUsageBucketRow(dst *wsmeta.WerkModelUsageBucket, sub wsmeta.WerkModelUsageBucket) {
	dst.Requests = clampNonNegative(dst.Requests - sub.Requests)
	dst.InputTokens = clampNonNegative(dst.InputTokens - sub.InputTokens)
	dst.OutputTokens = clampNonNegative(dst.OutputTokens - sub.OutputTokens)
	dst.CachedTokens = clampNonNegative(dst.CachedTokens - sub.CachedTokens)
	dst.CacheWriteTokens = clampNonNegative(dst.CacheWriteTokens - sub.CacheWriteTokens)
	dst.ReasoningTokens = clampNonNegative(dst.ReasoningTokens - sub.ReasoningTokens)
	dst.CostUSD -= sub.CostUSD
	if dst.CostUSD < 0 || math.Abs(dst.CostUSD) < 1e-15 {
		dst.CostUSD = 0
	}
}

func werkUsageBucketEmpty(u wsmeta.WerkModelUsageBucket) bool {
	return u.Requests == 0 && u.InputTokens == 0 && u.OutputTokens == 0 && u.CachedTokens == 0 &&
		u.CacheWriteTokens == 0 && u.ReasoningTokens == 0 && u.CostUSD == 0
}

func subtractWerkDailyRow(dst *wsmeta.WerkModelUsageDaily, sub wsmeta.WerkModelUsageDaily) {
	dst.Requests = clampNonNegative(dst.Requests - sub.Requests)
	dst.InputTokens = clampNonNegative(dst.InputTokens - sub.InputTokens)
	dst.OutputTokens = clampNonNegative(dst.OutputTokens - sub.OutputTokens)
	dst.CachedTokens = clampNonNegative(dst.CachedTokens - sub.CachedTokens)
	dst.CacheWriteTokens = clampNonNegative(dst.CacheWriteTokens - sub.CacheWriteTokens)
	dst.ReasoningTokens = clampNonNegative(dst.ReasoningTokens - sub.ReasoningTokens)
	dst.CostUSD -= sub.CostUSD
	if dst.CostUSD < 0 || math.Abs(dst.CostUSD) < 1e-15 {
		dst.CostUSD = 0
	}
}

func werkUsageDailyEmpty(d wsmeta.WerkModelUsageDaily) bool {
	return d.Requests == 0 && d.InputTokens == 0 && d.OutputTokens == 0 && d.CachedTokens == 0 &&
		d.CacheWriteTokens == 0 && d.ReasoningTokens == 0 && d.CostUSD == 0
}

// rollbackWerkCompatibilityLocked reverses applyWerkCompatibilityLocked for an
// event that SQLite did not admit.
func (s *planUsageStore) rollbackWerkCompatibilityLocked(ev wsmeta.HarnessCostEvent, dailyCutoff, werkCutoff int64) {
	usage, ok := ev.WerkUsage()
	if !ok {
		return
	}
	key := usage.Key()
	if cur, exists := s.werkUsage[key]; exists {
		subtractWerkUsageRow(&cur, usage)
		if werkUsageRowEmpty(cur) {
			delete(s.werkUsage, key)
		} else {
			s.werkUsage[key] = cur
		}
	}
	bucketStart := wsmeta.FloorWerkBucketStart(usage.UpdatedAt)
	bucket := wsmeta.WerkModelUsageBucket{
		BucketStart:      bucketStart,
		Provider:         usage.Provider,
		AccountKey:       usage.AccountKey,
		Model:            usage.Model,
		Requests:         usage.Requests,
		InputTokens:      usage.InputTokens,
		OutputTokens:     usage.OutputTokens,
		CachedTokens:     usage.CachedTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		ReasoningTokens:  usage.ReasoningTokens,
		CostUSD:          usage.CostUSD,
		UpdatedAt:        usage.UpdatedAt,
	}
	if bucketStart > 0 && (werkCutoff <= 0 || bucketStart >= werkCutoff) {
		bk := bucket.Key()
		if cur, exists := s.werkBuckets[bk]; exists {
			subtractWerkUsageBucketRow(&cur, bucket)
			if werkUsageBucketEmpty(cur) {
				delete(s.werkBuckets, bk)
			} else {
				s.werkBuckets[bk] = cur
			}
		}
	}
	daily := werkDailyFromBucket(bucket, normalizeUsageProjectRoot(ev.ProjectRoot))
	if daily.DayStart > 0 && (dailyCutoff <= 0 || daily.DayStart >= dailyCutoff) {
		dk := daily.Key()
		if cur, exists := s.werkDaily[dk]; exists {
			subtractWerkDailyRow(&cur, daily)
			if werkUsageDailyEmpty(cur) {
				delete(s.werkDaily, dk)
			} else {
				s.werkDaily[dk] = cur
			}
		}
	}
}

// usageModelHarnessBreakdown is the additive per-harness row embedded in
// unified OpenRouter lifetime model rows and 3-hour history buckets.
type usageModelHarnessBreakdown struct {
	Harness          string           `json:"harness"`
	InputTokens      int64            `json:"inputTokens"`
	OutputTokens     int64            `json:"outputTokens"`
	CachedTokens     int64            `json:"cachedTokens,omitempty"`
	CacheWriteTokens int64            `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  int64            `json:"reasoningTokens,omitempty"`
	Tokens           int64            `json:"tokens"`
	Requests         int64            `json:"requests"`
	CostUSD          float64          `json:"costUsd"`
	CostSources      usageCostSources `json:"costSources"`
	UnpricedTokens   int64            `json:"unpricedTokens"`
	LegacyCostUSD    float64          `json:"legacyCostUsd"`
	LegacyTokens     int64            `json:"legacyTokens"`
	InputSource      string           `json:"inputSource,omitempty"`
	OutputSource     string           `json:"outputSource,omitempty"`
	CacheReadSource  string           `json:"cacheReadSource,omitempty"`
	CacheWriteSource string           `json:"cacheWriteSource,omitempty"`
}

type openRouterHarnessAgg struct {
	bucket           wsmeta.HarnessTokenUsageBucket
	seenUnified      bool
	legacyInput      int64
	legacyOutput     int64
	legacyCached     int64
	legacyCacheWrite int64
	legacyReasoning  int64
	legacyRequests   int64
	legacyCost       float64
	legacyPresent    bool
	updatedAt        int64
}

func (a *openRouterHarnessAgg) addBucket(b wsmeta.HarnessTokenUsageBucket) {
	a.seenUnified = true
	a.bucket.InputTokens += b.InputTokens
	a.bucket.OutputTokens += b.OutputTokens
	a.bucket.CacheReadTokens += b.CacheReadTokens
	a.bucket.CacheWriteTokens += b.CacheWriteTokens
	a.bucket.Turns += b.Turns
	a.bucket.Attribution.Add(b.Attribution)
	if b.UpdatedAt > a.updatedAt {
		a.updatedAt = b.UpdatedAt
	}
}

func (a *openRouterHarnessAgg) addLegacy(in, out, cached, cacheWrite, reasoning, requests int64, cost float64, updatedAt int64) {
	if in == 0 && out == 0 && cached == 0 && cacheWrite == 0 && reasoning == 0 && requests == 0 && cost == 0 {
		return
	}
	a.legacyPresent = true
	a.legacyInput += in
	a.legacyOutput += out
	a.legacyCached += cached
	a.legacyCacheWrite += cacheWrite
	a.legacyReasoning += reasoning
	a.legacyRequests += requests
	a.legacyCost += cost
	if updatedAt > a.updatedAt {
		a.updatedAt = updatedAt
	}
}

func (a *openRouterHarnessAgg) present() bool {
	if a == nil {
		return false
	}
	if a.seenUnified || a.legacyPresent {
		return true
	}
	return a.bucket.InputTokens != 0 || a.bucket.OutputTokens != 0 || a.bucket.CacheReadTokens != 0 ||
		a.bucket.CacheWriteTokens != 0 || a.bucket.Turns != 0 || !costAttributionEmpty(a.bucket.Attribution)
}

func (a *openRouterHarnessAgg) finalize(harness, model string, catalog wspricing.Catalog) usageModelHarnessBreakdown {
	// The display key omits the provider. Restore it so an unqualified
	// slug cannot borrow a first-party rate absent a vendor identity.
	e := catalog.Estimate(wsmeta.ProviderOpenRouter+"/"+model, residualCatalogTokens(a.bucket))
	sources := usageCostSources{}
	sources.addAttribution(a.bucket.Attribution)
	sources.PricingCatalogEstimate = usageCostSource{USD: e.PricedUSD, Tokens: e.PricedTokens}
	legacyTokens := a.legacyInput + a.legacyOutput + a.legacyCacheWrite
	tokens := a.bucket.InputTokens + a.bucket.OutputTokens + a.bucket.CacheReadTokens + a.bucket.CacheWriteTokens
	b := usageModelHarnessBreakdown{
		Harness:          harness,
		InputTokens:      a.bucket.InputTokens + a.bucket.CacheReadTokens + a.legacyInput,
		OutputTokens:     a.bucket.OutputTokens + a.legacyOutput,
		CachedTokens:     a.bucket.CacheReadTokens + a.legacyCached,
		CacheWriteTokens: a.bucket.CacheWriteTokens + a.legacyCacheWrite,
		ReasoningTokens:  a.legacyReasoning,
		Tokens:           tokens + legacyTokens,
		Requests:         a.bucket.Turns + a.legacyRequests,
		CostUSD:          sources.combinedUSD() + a.legacyCost,
		CostSources:      sources,
		UnpricedTokens:   e.UnpricedTokens,
		LegacyCostUSD:    a.legacyCost,
		LegacyTokens:     legacyTokens,
	}
	if e.Matched {
		b.InputSource = e.InputSource
		b.OutputSource = e.OutputSource
		b.CacheReadSource = e.CacheReadSource
		b.CacheWriteSource = e.CacheWriteSource
	}
	return b
}

type openRouterLegacyAgg struct {
	requests   int64
	input      int64
	output     int64
	cached     int64
	cacheWrite int64
	reasoning  int64
	cost       float64
	updatedAt  int64
}

func (l *openRouterLegacyAgg) add(u wsmeta.WerkModelUsage) {
	l.requests += u.Requests
	l.input += u.InputTokens
	l.output += u.OutputTokens
	l.cached += u.CachedTokens
	l.cacheWrite += u.CacheWriteTokens
	l.reasoning += u.ReasoningTokens
	l.cost += u.CostUSD
	if u.UpdatedAt > l.updatedAt {
		l.updatedAt = u.UpdatedAt
	}
}

func (l *openRouterLegacyAgg) addBucket(b wsmeta.WerkModelUsageBucket) {
	l.requests += b.Requests
	l.input += b.InputTokens
	l.output += b.OutputTokens
	l.cached += b.CachedTokens
	l.cacheWrite += b.CacheWriteTokens
	l.reasoning += b.ReasoningTokens
	l.cost += b.CostUSD
	if b.UpdatedAt > l.updatedAt {
		l.updatedAt = b.UpdatedAt
	}
}

func (l *openRouterLegacyAgg) present() bool {
	return l != nil && (l.requests != 0 || l.input != 0 || l.output != 0 || l.cached != 0 ||
		l.cacheWrite != 0 || l.reasoning != 0 || l.cost != 0)
}

func (l *openRouterLegacyAgg) addTo(a *openRouterHarnessAgg) {
	if l == nil {
		return
	}
	a.addLegacy(l.input, l.output, l.cached, l.cacheWrite, l.reasoning, l.requests, l.cost, l.updatedAt)
}

// subtractNewWerkOverlap removes admitted Werk ledger amounts from the legacy
// Werk compatibility aggregate. The legacy totals already include admitted
// Werk events; the unified ledger rows are added separately once.
func (l *openRouterLegacyAgg) subtractNewWerkOverlap(werk *openRouterHarnessAgg) {
	if l == nil || werk == nil {
		return
	}
	b := werk.bucket
	l.input = clampNonNegative(l.input - (b.InputTokens + b.CacheReadTokens))
	l.output = clampNonNegative(l.output - b.OutputTokens)
	l.cached = clampNonNegative(l.cached - b.CacheReadTokens)
	l.cacheWrite = clampNonNegative(l.cacheWrite - b.CacheWriteTokens)
	l.requests = clampNonNegative(l.requests - b.Turns)
	reported := b.Attribution.ProviderActual.USD + b.Attribution.PiEstimate.USD
	l.cost -= reported
	if l.cost < 0 || math.Abs(l.cost) < 1e-15 {
		l.cost = 0
	}
}

func buildBreakdowns(aggs map[string]*openRouterHarnessAgg, model string, catalog wspricing.Catalog) []usageModelHarnessBreakdown {
	if len(aggs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(aggs))
	for h, a := range aggs {
		if a != nil && a.present() {
			keys = append(keys, h)
		}
	}
	sort.Strings(keys)
	out := make([]usageModelHarnessBreakdown, 0, len(keys))
	for _, h := range keys {
		out = append(out, aggs[h].finalize(openRouterWireHarness(h), model, catalog))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func openRouterModelRowFromBreakdowns(model string, bd []usageModelHarnessBreakdown, updatedAt int64) (werkModelUsageRow, bool) {
	if len(bd) == 0 {
		return werkModelUsageRow{}, false
	}
	row := werkModelUsageRow{Model: model, UpdatedAt: updatedAt, Harnesses: bd}
	for _, b := range bd {
		row.InputTokens += b.InputTokens
		row.OutputTokens += b.OutputTokens
		row.CachedTokens += b.CachedTokens
		row.CacheWriteTokens += b.CacheWriteTokens
		row.ReasoningTokens += b.ReasoningTokens
		row.Tokens += b.Tokens
		row.Requests += b.Requests
		row.CostUSD += b.CostUSD
		row.CostSources.add(b.CostSources)
		row.UnpricedTokens += b.UnpricedTokens
		row.LegacyCostUSD += b.LegacyCostUSD
		row.LegacyTokens += b.LegacyTokens
		if row.InputSource == "" {
			row.InputSource = b.InputSource
		}
		if row.OutputSource == "" {
			row.OutputSource = b.OutputSource
		}
		if row.CacheReadSource == "" {
			row.CacheReadSource = b.CacheReadSource
		}
		if row.CacheWriteSource == "" {
			row.CacheWriteSource = b.CacheWriteSource
		}
	}
	return row, true
}

func openRouterBucketViewFromBreakdowns(bucketStart int64, model string, bd []usageModelHarnessBreakdown) (werkModelBucketView, bool) {
	if len(bd) == 0 {
		return werkModelBucketView{}, false
	}
	row := werkModelBucketView{
		BucketStart: bucketStart,
		Provider:    string(wsmeta.ProviderOpenRouter),
		Model:       model,
		Harnesses:   bd,
	}
	for _, b := range bd {
		row.InputTokens += b.InputTokens
		row.OutputTokens += b.OutputTokens
		row.CachedTokens += b.CachedTokens
		row.CacheWriteTokens += b.CacheWriteTokens
		row.ReasoningTokens += b.ReasoningTokens
		row.Tokens += b.Tokens
		row.Requests += b.Requests
		row.CostUSD += b.CostUSD
		row.CostSources.add(b.CostSources)
		row.UnpricedTokens += b.UnpricedTokens
		row.LegacyCostUSD += b.LegacyCostUSD
		row.LegacyTokens += b.LegacyTokens
		if row.InputSource == "" {
			row.InputSource = b.InputSource
		}
		if row.OutputSource == "" {
			row.OutputSource = b.OutputSource
		}
		if row.CacheReadSource == "" {
			row.CacheReadSource = b.CacheReadSource
		}
		if row.CacheWriteSource == "" {
			row.CacheWriteSource = b.CacheWriteSource
		}
	}
	return row, true
}

// openRouterModelRowsFromAggs builds lifetime model rows and totals from
// per-model, per-harness aggregates using the canonical breakdown and row
// helpers. Map order is made deterministic by the same cost/token/model sort.
func openRouterModelRowsFromAggs(aggs map[string]map[string]*openRouterHarnessAgg, catalog wspricing.Catalog) ([]werkModelUsageRow, int64, int64, float64, int64) {
	rows := make([]werkModelUsageRow, 0, len(aggs))
	var totalIn, totalOut, latestAt int64
	var totalCost float64
	for model, byHarness := range aggs {
		bd := buildBreakdowns(byHarness, model, catalog)
		updatedAt := int64(0)
		for _, a := range byHarness {
			if a.updatedAt > updatedAt {
				updatedAt = a.updatedAt
			}
		}
		row, ok := openRouterModelRowFromBreakdowns(model, bd, updatedAt)
		if !ok {
			continue
		}
		rows = append(rows, row)
		totalIn += row.InputTokens
		totalOut += row.OutputTokens
		totalCost += row.CostUSD
		if row.UpdatedAt > latestAt {
			latestAt = row.UpdatedAt
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CostUSD != rows[j].CostUSD {
			return rows[i].CostUSD > rows[j].CostUSD
		}
		ti := rows[i].InputTokens + rows[i].OutputTokens
		tj := rows[j].InputTokens + rows[j].OutputTokens
		if ti != tj {
			return ti > tj
		}
		return rows[i].Model < rows[j].Model
	})
	return rows, totalIn, totalOut, totalCost, latestAt
}

// openRouterUnifiedModelsLocked projects unified lifetime model rows from RAM
// only: admitted ledger lifetime buckets plus pre-ledger Werk history with the
// admitted Werk overlap subtracted.
func (s *planUsageStore) openRouterUnifiedModelsLocked(catalog wspricing.Catalog) ([]werkModelUsageRow, int64, int64, float64, int64) {
	// Retained name check: legacy Werk usage overlaps the admitted ledger and is
	// subtracted before unified model projection (TestOpenRouterUsageSQLitePipelineMixedLegacyProvenanceReplayAndRestart).
	aggs := map[string]map[string]*openRouterHarnessAgg{}
	ensure := func(model, harness string) *openRouterHarnessAgg {
		byHarness := aggs[model]
		if byHarness == nil {
			byHarness = map[string]*openRouterHarnessAgg{}
			aggs[model] = byHarness
		}
		a := byHarness[harness]
		if a == nil {
			a = &openRouterHarnessAgg{}
			byHarness[harness] = a
		}
		return a
	}
	for k, b := range s.openRouterUsage {
		if k.BucketStart != 0 {
			continue
		}
		ensure(k.Model, k.Harness).addBucket(b)
	}
	legacy := map[string]*openRouterLegacyAgg{}
	for key, u := range s.werkUsage {
		if strings.TrimSpace(key.Provider) != wsmeta.ProviderOpenRouter {
			continue
		}
		model := normalizeOpenRouterModel(key.Model)
		if model == "" {
			continue
		}
		l := legacy[model]
		if l == nil {
			l = &openRouterLegacyAgg{}
			legacy[model] = l
		}
		l.add(u)
	}
	for model, l := range legacy {
		werk := aggs[model][wsmeta.HarnessWerk]
		l.subtractNewWerkOverlap(werk)
		if l.present() {
			l.addTo(ensure(model, wsmeta.HarnessWerk))
		}
	}
	return openRouterModelRowsFromAggs(aggs, catalog)
}

type openRouterHistoryKey struct {
	bucketStart int64
	model       string
}

// openRouterHistoryRowsFromAggs builds history bucket rows from per-window,
// per-harness aggregates using the canonical breakdown and row helpers.
func openRouterHistoryRowsFromAggs(aggs map[openRouterHistoryKey]map[string]*openRouterHarnessAgg, catalog wspricing.Catalog) []werkModelBucketView {
	rows := make([]werkModelBucketView, 0, len(aggs))
	for hk, byHarness := range aggs {
		bd := buildBreakdowns(byHarness, hk.model, catalog)
		row, ok := openRouterBucketViewFromBreakdowns(hk.bucketStart, hk.model, bd)
		if !ok {
			continue
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].BucketStart != rows[j].BucketStart {
			return rows[i].BucketStart < rows[j].BucketStart
		}
		return rows[i].Model < rows[j].Model
	})
	return rows
}

// openRouterUnifiedHistoryLocked projects unified OpenRouter 3-hour bucket rows
// within the history cutoff from RAM only.
func (s *planUsageStore) openRouterUnifiedHistoryLocked(catalog wspricing.Catalog, cutoff int64) []werkModelBucketView {
	// Retained name check: legacy Werk usage overlaps the admitted ledger and is
	// subtracted before unified history projection (TestOpenRouterUsageSQLitePipelineMixedLegacyProvenanceReplayAndRestart).
	aggs := map[openRouterHistoryKey]map[string]*openRouterHarnessAgg{}
	ensure := func(k openRouterHistoryKey, harness string) *openRouterHarnessAgg {
		byHarness := aggs[k]
		if byHarness == nil {
			byHarness = map[string]*openRouterHarnessAgg{}
			aggs[k] = byHarness
		}
		a := byHarness[harness]
		if a == nil {
			a = &openRouterHarnessAgg{}
			byHarness[harness] = a
		}
		return a
	}
	for k, b := range s.openRouterUsage {
		if k.BucketStart <= 0 || k.BucketStart < cutoff {
			continue
		}
		ensure(openRouterHistoryKey{bucketStart: k.BucketStart, model: k.Model}, k.Harness).addBucket(b)
	}
	legacy := map[openRouterHistoryKey]*openRouterLegacyAgg{}
	for key, b := range s.werkBuckets {
		if strings.TrimSpace(key.Provider) != wsmeta.ProviderOpenRouter {
			continue
		}
		if key.BucketStart <= 0 || key.BucketStart < cutoff {
			continue
		}
		if b.Requests == 0 && b.InputTokens == 0 && b.OutputTokens == 0 &&
			b.CachedTokens == 0 && b.CacheWriteTokens == 0 && b.ReasoningTokens == 0 && b.CostUSD == 0 {
			continue
		}
		model := normalizeOpenRouterModel(key.Model)
		if model == "" {
			continue
		}
		hk := openRouterHistoryKey{bucketStart: key.BucketStart, model: model}
		l := legacy[hk]
		if l == nil {
			l = &openRouterLegacyAgg{}
			legacy[hk] = l
		}
		l.addBucket(b)
	}
	for hk, l := range legacy {
		werk := aggs[hk][wsmeta.HarnessWerk]
		l.subtractNewWerkOverlap(werk)
		if l.present() {
			l.addTo(ensure(hk, wsmeta.HarnessWerk))
		}
	}
	return openRouterHistoryRowsFromAggs(aggs, catalog)
}

type openRouterCostAgg struct {
	models  map[string]map[string]*openRouterHarnessAgg
	history map[openRouterHistoryKey]map[string]*openRouterHarnessAgg
}

// openRouterCostsLocked projects key-scoped lifetime and optional detailed
// cost views from RAM only. The result is keyed by canonical credential
// fingerprint with "" holding unattributed/legacy rows; balances are excluded.
// Retained name check: old persisted Werk ledger rows and legacy Werk usage
// overlap are subtracted per key before projection
// (TestOpenRouterCostsRotationSourcesLegacyOverlapAndZero).
// Callers must hold s.mu.
func (s *planUsageStore) openRouterCostsLocked(nowMs int64, includeHistory bool) map[string]openRouterUnattributed {
	out := map[string]openRouterUnattributed{}
	if s == nil {
		return out
	}
	catalog := s.pricingCatalog()
	var windowEnd, cutoff int64
	historyReady := false
	if includeHistory {
		if bucketNow := wsmeta.FloorWerkBucketStart(nowMs); bucketNow > 0 {
			windowEnd = bucketNow + wsmeta.WerkUsageBucketMs
			cutoff = windowEnd - werkHistoryWindowMs
			historyReady = true
		}
	}

	byFingerprint := map[string]*openRouterCostAgg{}
	ensureFP := func(fp string) *openRouterCostAgg {
		agg := byFingerprint[fp]
		if agg == nil {
			agg = &openRouterCostAgg{}
			byFingerprint[fp] = agg
		}
		return agg
	}
	ensureModel := func(fp, model, harness string) *openRouterHarnessAgg {
		agg := ensureFP(fp)
		if agg.models == nil {
			agg.models = map[string]map[string]*openRouterHarnessAgg{}
		}
		byHarness := agg.models[model]
		if byHarness == nil {
			byHarness = map[string]*openRouterHarnessAgg{}
			agg.models[model] = byHarness
		}
		a := byHarness[harness]
		if a == nil {
			a = &openRouterHarnessAgg{}
			byHarness[harness] = a
		}
		return a
	}
	ensureHistory := func(fp string, hk openRouterHistoryKey, harness string) *openRouterHarnessAgg {
		agg := ensureFP(fp)
		if agg.history == nil {
			agg.history = map[openRouterHistoryKey]map[string]*openRouterHarnessAgg{}
		}
		byHarness := agg.history[hk]
		if byHarness == nil {
			byHarness = map[string]*openRouterHarnessAgg{}
			agg.history[hk] = byHarness
		}
		a := byHarness[harness]
		if a == nil {
			a = &openRouterHarnessAgg{}
			byHarness[harness] = a
		}
		return a
	}

	// One traversal of the admitted ledger serves both windows. Werk rows are
	// also folded across every fingerprint for legacy overlap subtraction.
	werkLife := map[string]*openRouterHarnessAgg{}
	werkHist := map[openRouterHistoryKey]*openRouterHarnessAgg{}
	for k, b := range s.openRouterUsage {
		fp := normalizeOpenRouterFingerprint(k.Fingerprint)
		if k.BucketStart == 0 {
			ensureModel(fp, k.Model, k.Harness).addBucket(b)
			if k.Harness == wsmeta.HarnessWerk {
				a := werkLife[k.Model]
				if a == nil {
					a = &openRouterHarnessAgg{}
					werkLife[k.Model] = a
				}
				a.addBucket(b)
			}
			continue
		}
		if !historyReady || k.BucketStart < cutoff {
			continue
		}
		hk := openRouterHistoryKey{bucketStart: k.BucketStart, model: k.Model}
		ensureHistory(fp, hk, k.Harness).addBucket(b)
		if k.Harness == wsmeta.HarnessWerk {
			a := werkHist[hk]
			if a == nil {
				a = &openRouterHarnessAgg{}
				werkHist[hk] = a
			}
			a.addBucket(b)
		}
	}

	legacyLife := map[string]*openRouterLegacyAgg{}
	for key, u := range s.werkUsage {
		if strings.TrimSpace(key.Provider) != wsmeta.ProviderOpenRouter {
			continue
		}
		model := normalizeOpenRouterModel(key.Model)
		if model == "" {
			continue
		}
		l := legacyLife[model]
		if l == nil {
			l = &openRouterLegacyAgg{}
			legacyLife[model] = l
		}
		l.add(u)
	}
	for model, l := range legacyLife {
		l.subtractNewWerkOverlap(werkLife[model])
		if l.present() {
			l.addTo(ensureModel("", model, wsmeta.HarnessWerk))
		}
	}

	if historyReady {
		legacyHist := map[openRouterHistoryKey]*openRouterLegacyAgg{}
		for key, b := range s.werkBuckets {
			if strings.TrimSpace(key.Provider) != wsmeta.ProviderOpenRouter {
				continue
			}
			if key.BucketStart <= 0 || key.BucketStart < cutoff {
				continue
			}
			if b.Requests == 0 && b.InputTokens == 0 && b.OutputTokens == 0 &&
				b.CachedTokens == 0 && b.CacheWriteTokens == 0 && b.ReasoningTokens == 0 && b.CostUSD == 0 {
				continue
			}
			model := normalizeOpenRouterModel(key.Model)
			if model == "" {
				continue
			}
			hk := openRouterHistoryKey{bucketStart: key.BucketStart, model: model}
			l := legacyHist[hk]
			if l == nil {
				l = &openRouterLegacyAgg{}
				legacyHist[hk] = l
			}
			l.addBucket(b)
		}
		for hk, l := range legacyHist {
			l.subtractNewWerkOverlap(werkHist[hk])
			if l.present() {
				l.addTo(ensureHistory("", hk, wsmeta.HarnessWerk))
			}
		}
	}

	for fp, agg := range byFingerprint {
		var entry openRouterUnattributed
		if len(agg.models) > 0 {
			rows, totalIn, totalOut, totalCost, _ := openRouterModelRowsFromAggs(agg.models, catalog)
			if len(rows) > 0 {
				entry.Usage = openRouterUsageView{
					TotalInputTokens:  totalIn,
					TotalOutputTokens: totalOut,
					TotalCostUSD:      totalCost,
					Models:            rows,
				}
			}
		}
		if historyReady && len(agg.history) > 0 {
			rows := openRouterHistoryRowsFromAggs(agg.history, catalog)
			if len(rows) > 0 {
				entry.History = &werkHistoryPayload{
					SchemaVersion:  1,
					BucketMs:       wsmeta.WerkUsageBucketMs,
					WindowEnd:      windowEnd,
					RetentionDays:  wsmeta.WerkUsageRetentionDays,
					ModelBuckets:   rows,
					BalanceBuckets: []openRouterBalanceViewRow{},
				}
			}
		}
		if len(entry.Usage.Models) == 0 && entry.History == nil {
			continue
		}
		out[fp] = entry
	}
	return out
}
