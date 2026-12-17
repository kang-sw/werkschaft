package wsdashboard

import (
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

// InsightsDailyUsageSource is the optional retention-rollup join. Implementors
// return owned copies from RAM, never query SQLite or touch files here. Daily
// rows replace (not add to) the account-wide hourly source when installed.
// ProjectWorkspaces maps agent roots to their registered workspace. Missing
// mappings fall back to ProjectRoot. ProjectRoot="" is historical,
// unattributed usage and appears only in machine-wide totals/breakdowns.
type InsightsDailyUsageSource interface {
	InsightsDailyUsage() InsightsDailyUsageSnapshot
}

type InsightsDailyUsageSnapshot struct {
	// Rows combine harness and Werk daily rollups, normalized into token units.
	Rows              []InsightsDailyUsageRow
	ProjectWorkspaces map[string]string
}

type InsightsDailyUsageRow struct {
	// ProjectRoot is the durable agent root, empty for unattributed history.
	ProjectRoot string
	// BucketStart is UTC day start. All four token dimensions are independent;
	// InputTokens excludes cache read/write, as in the telemetry matrix.
	Bucket wsmeta.HarnessTokenUsageBucket
}

// InsightsUsage is a role-agnostic estimate. Scope is "account-wide" without
// daily attribution, otherwise "workspace" or "machine-wide". Available=false
// means all nullable metrics are absent. Tokens is the sum of Input, Output,
// CacheRead, CacheWrite. CacheHitRatio divides cache read by input+cache read+
// cache write. EstimatedUSD is null when no tokens can be priced; partial
// estimates retain PricedTokens/UnpricedTokens and UnmatchedModelRows.
// Pricing is the same immutable catalog metadata as Telemetry View D.
// Span is actual observed usage coverage, which can be shorter than rings.
// ByWorkspace is populated only for the machine-wide daily source, including
// a Key="" unattributed row. Estimate is always true (API-equivalent, not bill).
type InsightsUsage struct {
	Available          bool                     `json:"available"`
	Scope              string                   `json:"scope"`
	Estimate           bool                     `json:"estimate"`
	Tokens             *int64                   `json:"tokens"`
	Input              *int64                   `json:"input"`
	Output             *int64                   `json:"output"`
	CacheRead          *int64                   `json:"cache_read"`
	CacheWrite         *int64                   `json:"cache_write"`
	CacheHitRatio      *float64                 `json:"cache_hit_ratio"`
	EstimatedUSD       *float64                 `json:"estimated_usd"`
	PricedTokens       int64                    `json:"priced_tokens"`
	UnpricedTokens     int64                    `json:"unpriced_tokens"`
	UnmatchedModelRows int64                    `json:"unmatched_model_rows"`
	Pricing            wspricing.Metadata       `json:"pricing"`
	Span               InsightsSpan             `json:"span"`
	ByWorkspace        []InsightsUsageWorkspace `json:"by_workspace"`
}

// InsightsUsageWorkspace is one attributed token/cost breakdown. An empty Key
// means unattributed, never a workspace selector target. Label uses the same
// collision disambiguation as workspace rows. Usage.ByWorkspace is empty here.
type InsightsUsageWorkspace struct {
	Key   string        `json:"key"`
	Label string        `json:"label"`
	Usage InsightsUsage `json:"usage"`
}

type insightsUsageResult struct {
	total     InsightsUsage
	harnesses map[string]InsightsUsage
}

type insightsUsageAgg struct {
	agg         *tokenMatrixModelAgg
	first, last int64
	count       int
}

func (a *insightsUsageAgg) add(b wsmeta.HarnessTokenUsageBucket, width int64) {
	// InsightsUsage is deliberately estimate-only: daily rows already drop
	// attribution, and account-wide reads pass whole live buckets.
	b.Attribution = wsmeta.CostAttribution{}
	a.agg.add(b)
	if a.count == 0 || b.BucketStart < a.first {
		a.first = b.BucketStart
	}
	a.last = max(a.last, b.BucketStart+width)
	a.count++
}

func (a *insightsUsageAgg) view(scope string, since int64) InsightsUsage {
	v := InsightsUsage{Scope: scope, Estimate: true, Pricing: a.agg.catalog.Metadata(), ByWorkspace: []InsightsUsageWorkspace{}}
	if a.count == 0 {
		return v
	}
	v.Available = true
	t := a.agg.totals()
	v.Input = insightsPtr(t.Input)
	v.Output = insightsPtr(t.Output)
	v.CacheRead = insightsPtr(t.CacheRead)
	v.CacheWrite = insightsPtr(t.CacheWrite)
	v.Tokens = insightsPtr(t.Input + t.Output + t.CacheRead + t.CacheWrite)
	v.CacheHitRatio = insightsRatio(t.CacheRead, t.Input+t.CacheRead+t.CacheWrite)
	v.PricedTokens = t.PricedTokens
	v.UnpricedTokens = t.UnpricedTokens
	v.UnmatchedModelRows = t.UnmatchedModelRows
	if t.PricedTokens > 0 {
		v.EstimatedUSD = insightsPtr(t.PricedUSD)
	}
	v.Span = insightsSpan(a.first, a.last, since)
	return v
}

// SetInsightsDailyUsageSource wires the retention accessor before publishing
// it. Identity warming is deliberately outside overview requests. The source
// can change its copied snapshot; refresh warms newly added roots as well.
func (d *Daemon) SetInsightsDailyUsageSource(source InsightsDailyUsageSource) {
	if d.insights == nil {
		return
	}
	h := d.insights
	if source != nil {
		snap := source.InsightsDailyUsage()
		for _, row := range snap.Rows {
			root := row.ProjectRoot
			if mapped := snap.ProjectWorkspaces[root]; mapped != "" {
				root = mapped
			}
			if root != "" {
				h.projects.resolve(root)
			}
		}
	}
	h.projects.mu.Lock()
	h.projects.daily = source
	h.projects.mu.Unlock()
}

func (d *Daemon) insightsUsage(since, until int64, workspace string) insightsUsageResult {
	catalog := d.planUsage.pricingCatalog()
	newAgg := func() *insightsUsageAgg { return &insightsUsageAgg{agg: newTokenMatrixModelAgg(catalog)} }
	total := newAgg()
	harnesses := map[string]*insightsUsageAgg{}
	byWorkspace := map[string]*insightsUsageAgg{}
	scope := "account-wide"
	var rows []InsightsDailyUsageRow
	width := wsmeta.HarnessUsageBucketMs
	var source InsightsDailyUsageSource
	if d.insights != nil {
		d.insights.projects.mu.RLock()
		source = d.insights.projects.daily
		d.insights.projects.mu.RUnlock()
	}
	var mappings map[string]string
	if source != nil {
		snapshot := source.InsightsDailyUsage()
		rows = snapshot.Rows
		mappings = snapshot.ProjectWorkspaces
		width = 24 * 60 * 60 * 1000
		scope = "machine-wide"
		if workspace != "" {
			scope = "workspace"
		}
	} else if s := d.planUsage; s != nil {
		s.mu.Lock()
		for _, b := range s.tokenBuckets {
			rows = append(rows, InsightsDailyUsageRow{Bucket: b})
		}
		s.mu.Unlock()
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Bucket.BucketStart != b.Bucket.BucketStart {
			return a.Bucket.BucketStart < b.Bucket.BucketStart
		}
		if a.Bucket.Harness != b.Bucket.Harness {
			return a.Bucket.Harness < b.Bucket.Harness
		}
		if a.Bucket.Model != b.Bucket.Model {
			return a.Bucket.Model < b.Bucket.Model
		}
		if a.Bucket.AccountKey != b.Bucket.AccountKey {
			return a.Bucket.AccountKey < b.Bucket.AccountKey
		}
		return a.ProjectRoot < b.ProjectRoot
	})
	for _, row := range rows {
		b := row.Bucket
		if b.BucketStart < since || b.BucketStart >= until {
			continue
		}
		if source == nil && b.BucketStart < harnessTokenRetentionCutoffMs(until-wsmeta.HarnessUsageBucketMs) {
			continue
		}
		if b.InputTokens == 0 && b.OutputTokens == 0 && b.CacheReadTokens == 0 && b.CacheWriteTokens == 0 && b.Turns == 0 {
			continue
		}
		h := normalizeTokenMatrixHarness(b.Harness)
		if h == "" {
			continue
		}
		key := ""
		if source != nil {
			key = row.ProjectRoot
			if key != "" {
				if mapped := mappings[key]; mapped != "" {
					key = mapped
				}
				key = d.insights.projects.cached(filepath.Clean(key))
			}
			if workspace != "" && (key == "" || key != workspace) {
				continue
			}
		}
		total.add(b, width)
		if harnesses[h] == nil {
			harnesses[h] = newAgg()
		}
		harnesses[h].add(b, width)
		if source != nil && workspace == "" {
			if byWorkspace[key] == nil {
				byWorkspace[key] = newAgg()
			}
			byWorkspace[key].add(b, width)
		}
	}
	result := insightsUsageResult{total: total.view(scope, since), harnesses: map[string]InsightsUsage{}}
	for k, v := range harnesses {
		result.harnesses[k] = v.view(scope, since)
	}
	keys := map[string]bool{}
	for k := range byWorkspace {
		keys[k] = true
	}
	labels := insightsLabels(keys)
	for k, v := range byWorkspace {
		label := labels[k]
		if k == "" {
			label = "unattributed"
		}
		result.total.ByWorkspace = append(result.total.ByWorkspace, InsightsUsageWorkspace{Key: k, Label: label, Usage: v.view("workspace", since)})
	}
	sort.Slice(result.total.ByWorkspace, func(i, j int) bool { return result.total.ByWorkspace[i].Key < result.total.ByWorkspace[j].Key })
	return result
}
