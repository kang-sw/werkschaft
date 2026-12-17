package wsmeta

import (
	"context"
	"strconv"
	"strings"
)

// Persisted ledger harness values. HarnessPiAlias is the short dashboard wire
// alias for HarnessPiRPC and is never written into the ledger.
const (
	HarnessWerk    = "werk"
	HarnessPiRPC   = "pi-rpc"
	HarnessPiAlias = "pi"
)

// ProviderOpenRouter is the persisted provider value for OpenRouter usage.
const ProviderOpenRouter = "openrouter"

// openRouterUsageModel normalizes a ledger model identity to vendor/slug by
// stripping a single leading "openrouter/" qualifier.
const openRouterUsageModel = `CASE WHEN substr(c.model,1,11) = 'openrouter/' THEN substr(c.model,12) ELSE c.model END`

const openRouterUsageAttributionSelect = `COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' AND c.cost_total_usd IS NOT NULL THEN c.cost_total_usd END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' AND c.cost_total_usd IS NOT NULL THEN c.event_count END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' AND c.cost_total_usd IS NOT NULL THEN c.input_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' AND c.cost_total_usd IS NOT NULL THEN c.output_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' AND c.cost_total_usd IS NOT NULL THEN c.cache_read_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' AND c.cost_total_usd IS NOT NULL THEN c.cache_write_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' AND c.cost_total_usd IS NOT NULL THEN c.cost_total_usd END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' AND c.cost_total_usd IS NOT NULL THEN c.event_count END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' AND c.cost_total_usd IS NOT NULL THEN c.input_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' AND c.cost_total_usd IS NOT NULL THEN c.output_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' AND c.cost_total_usd IS NOT NULL THEN c.cache_read_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' AND c.cost_total_usd IS NOT NULL THEN c.cache_write_tokens END), 0)`

const openRouterUsageSelectColumns = `c.harness, '', ` + openRouterUsageModel + `, ` + openRouterUsageFingerprint + `,
 COALESCE(SUM(c.input_tokens), 0), COALESCE(SUM(c.output_tokens), 0),
 COALESCE(SUM(c.cache_read_tokens), 0), COALESCE(SUM(c.cache_write_tokens), 0),
 COALESCE(SUM(c.event_count), 0), COALESCE(MAX(c.ts_ms), 0),
 ` + openRouterUsageAttributionSelect

// openRouterUsageFingerprint resolves the canonical fingerprint only through the
// additive mapping table; legacy rows and malformed values stay unattributed.
const openRouterUsageFingerprint = `CASE WHEN k.fingerprint IS NOT NULL AND length(k.fingerprint) = 64 AND k.fingerprint NOT GLOB '*[^0-9a-f]*' THEN k.fingerprint ELSE '' END`

const openRouterUsageLifetimeSQL = `SELECT 0, ` + openRouterUsageSelectColumns + `
 FROM harness_cost_events c
 LEFT JOIN harness_cost_event_kinds k ON k.encoded_kind = c.event_kind
 WHERE c.provider = ? AND c.harness IN (?, ?)
 GROUP BY c.harness, ` + openRouterUsageModel + `, ` + openRouterUsageFingerprint + `
 ORDER BY c.harness, ` + openRouterUsageModel + `, ` + openRouterUsageFingerprint

var openRouterUsageDetailSQL = `SELECT ((c.ts_ms / ` + strconv.FormatInt(WerkUsageBucketMs, 10) + `) * ` +
	strconv.FormatInt(WerkUsageBucketMs, 10) + `), ` + openRouterUsageSelectColumns + `
 FROM harness_cost_events c
 LEFT JOIN harness_cost_event_kinds k ON k.encoded_kind = c.event_kind
 WHERE c.provider = ? AND c.harness IN (?, ?)
   AND substr(c.event_id,1,6) <> 'carry:'
   AND c.ts_ms >= ` + strconv.FormatInt(WerkUsageBucketMs, 10) + `
   AND c.ts_ms >= (SELECT COALESCE(MAX(ts_ms), 0) - ` + strconv.FormatInt(WerkUsageRetentionMs, 10) + ` FROM harness_cost_events)
 GROUP BY ((c.ts_ms / ` + strconv.FormatInt(WerkUsageBucketMs, 10) + `) * ` +
	strconv.FormatInt(WerkUsageBucketMs, 10) + `), c.harness, ` + openRouterUsageModel + `, ` + openRouterUsageFingerprint + `
 ORDER BY 1, 2, 4, 5`

func loadOpenRouterUsageBuckets(ctx context.Context, q querier, query string) ([]HarnessTokenUsageBucket, error) {
	rows, err := q.QueryContext(driverCtx(ctx), query, ProviderOpenRouter, HarnessPiRPC, HarnessWerk)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HarnessTokenUsageBucket
	for rows.Next() {
		var b HarnessTokenUsageBucket
		attr, err := scanCostAttribution(rows,
			&b.BucketStart, &b.Harness, &b.AccountKey, &b.Model, &b.OpenRouterFingerprint,
			&b.InputTokens, &b.OutputTokens, &b.CacheReadTokens, &b.CacheWriteTokens,
			&b.Turns, &b.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		b.OpenRouterFingerprint = normalizeOpenRouterFingerprint(b.OpenRouterFingerprint)
		b.Attribution = attr
		out = append(out, b)
	}
	return out, rows.Err()
}

// loadOpenRouterUsageSnapshot preaggregates admitted OpenRouter ledger subsets
// for both Pi and Werk directly in SQLite. Lifetime rows collapse carry rows and
// retain all history with BucketStart 0; detailed rows exclude carry rows and
// cover only the retained 14-day Werk window in positive 3-hour UTC buckets.
// Account and project attribution collapse, model identity is normalized to
// vendor/slug, and request count comes from event_count rather than turns.
func loadOpenRouterUsageSnapshot(ctx context.Context, q querier, snap *Snapshot) error {
	lifetime, err := loadOpenRouterUsageBuckets(ctx, q, openRouterUsageLifetimeSQL)
	if err != nil {
		return err
	}
	detail, err := loadOpenRouterUsageBuckets(ctx, q, openRouterUsageDetailSQL)
	if err != nil {
		return err
	}
	if len(lifetime)+len(detail) == 0 {
		return nil
	}
	snap.OpenRouterUsage = make([]HarnessTokenUsageBucket, 0, len(lifetime)+len(detail))
	snap.OpenRouterUsage = append(snap.OpenRouterUsage, lifetime...)
	snap.OpenRouterUsage = append(snap.OpenRouterUsage, detail...)
	return nil
}

// OpenRouterUsageHarness returns the persisted ledger harness value for a
// dashboard wire harness name, mapping the short "pi" alias to "pi-rpc".
func OpenRouterUsageHarness(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == HarnessPiAlias {
		return HarnessPiRPC
	}
	return raw
}
