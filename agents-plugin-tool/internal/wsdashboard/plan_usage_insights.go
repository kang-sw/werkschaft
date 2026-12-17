package wsdashboard

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

var _ InsightsDailyUsageSource = (*planUsageStore)(nil)

// Retained name check: provider daily rows project the persisted harness label
// used by normalized telemetry (TestInsightsDailyPlanUsageRetainedOverviewAndZeroIO).
// InsightsDailyUsage freezes the daily rows and their workspace attribution
// under the same owner lock. Every call copies current RAM, including deltas
// recorded since startup; neither requests nor project refresh read recovery
// storage through this source.
func (s *planUsageStore) InsightsDailyUsage() InsightsDailyUsageSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := InsightsDailyUsageSnapshot{
		Rows:              make([]InsightsDailyUsageRow, 0, len(s.harnessDaily)+len(s.werkDaily)),
		ProjectWorkspaces: make(map[string]string, len(s.usageWorkspaces)),
	}
	// Provider is absent from harness telemetry; match its remaining identity
	// dimensions before preferring the provider rows. OpenRouter Werk rows also
	// reconcile the provider-qualified and raw vendor/slug model spellings.
	werkKeys := make(map[wsmeta.HarnessTokenUsageDailyKey]bool, len(s.werkDaily))
	openRouterWerkKeys := make(map[wsmeta.HarnessTokenUsageDailyKey]bool, len(s.werkDaily))
	for _, row := range s.werkDaily {
		key := wsmeta.HarnessTokenUsageDailyKey{
			DayStart: row.DayStart, Harness: "werk", AccountKey: row.AccountKey,
			Model: row.Model, ProjectRoot: row.ProjectRoot,
		}
		werkKeys[key] = true
		if strings.TrimSpace(row.Provider) == wsmeta.ProviderOpenRouter {
			if model := normalizeOpenRouterModel(row.Model); model != "" {
				key.Model = model
				openRouterWerkKeys[key] = true
			}
		}
	}
	for _, row := range s.harnessDaily {
		// Werk emits both provider usage and normalized harness telemetry for
		// the same response. Prefer matching provider rows, retaining historical
		// harness-only rows when no provider row exists.
		key := row.Key()
		if werkKeys[key] {
			continue
		}
		if key.Harness == "werk" {
			if model := normalizeOpenRouterModel(key.Model); model != "" {
				key.Model = model
				if openRouterWerkKeys[key] {
					continue
				}
			}
		}
		snapshot.Rows = append(snapshot.Rows, InsightsDailyUsageRow{
			ProjectRoot: row.ProjectRoot,
			Bucket: wsmeta.HarnessTokenUsageBucket{
				BucketStart: row.DayStart, Harness: row.Harness,
				AccountKey: row.AccountKey, Model: row.Model,
				InputTokens: row.InputTokens, OutputTokens: row.OutputTokens,
				CacheReadTokens: row.CacheReadTokens, CacheWriteTokens: row.CacheWriteTokens,
				Turns: row.Turns, UpdatedAt: row.UpdatedAt,
			},
		})
	}
	for _, row := range s.werkDaily {
		// Match the persisted Werk provider row shape: provider input includes
		// cached input and reasoning is already part of output. CostUSD is
		// provider-reported, while Insights estimates API-equivalent cost from
		// these token units. OpenRouter rows keep the vendor/slug identity used
		// by pricing after reconciling any provider-qualified alias.
		model := row.Model
		if strings.TrimSpace(row.Provider) == wsmeta.ProviderOpenRouter {
			if normalized := normalizeOpenRouterModel(row.Model); normalized != "" {
				model = normalized
			}
		}
		snapshot.Rows = append(snapshot.Rows, InsightsDailyUsageRow{
			ProjectRoot: row.ProjectRoot,
			Bucket: wsmeta.HarnessTokenUsageBucket{
				BucketStart: row.DayStart, Harness: "werk",
				AccountKey: row.AccountKey, Model: model,
				InputTokens: max(0, row.InputTokens-row.CachedTokens), OutputTokens: row.OutputTokens,
				CacheReadTokens: row.CachedTokens, CacheWriteTokens: row.CacheWriteTokens,
				Turns: row.Requests, UpdatedAt: row.UpdatedAt,
			},
		})
	}
	for root, row := range s.usageWorkspaces {
		snapshot.ProjectWorkspaces[root] = row.Workspace
	}
	return snapshot
}
