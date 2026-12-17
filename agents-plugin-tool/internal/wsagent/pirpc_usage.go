package wsagent

import (
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	piUsageEventMessage    = "message"
	piUsageEventCompaction = "compaction"
)

// pirpcUsage is the cost-bearing usage object Pi emits on assistant
// message_end and compaction_end events. Pointer members preserve the wire's
// distinction between an absent field and an explicit zero (including the
// provenance flag).
type pirpcUsage struct {
	Input       int64           `json:"input"`
	Output      int64           `json:"output"`
	CacheRead   int64           `json:"cacheRead"`
	CacheWrite  int64           `json:"cacheWrite"`
	TotalTokens int64           `json:"totalTokens"`
	Cost        *pirpcUsageCost `json:"cost"`
}

type pirpcUsageCost struct {
	Total             *float64 `json:"total"`
	Input             *float64 `json:"input"`
	Output            *float64 `json:"output"`
	CacheRead         *float64 `json:"cacheRead"`
	CacheWrite        *float64 `json:"cacheWrite"`
	TotalFromProvider *bool    `json:"totalFromProvider"`
}

func cloneCostFloat(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneCostBool(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// reportedCost copies the exact optional wire cost fields. Components are
// retained for audit/display only and are never summed into Total.
func (u *pirpcUsage) reportedCost() wsmeta.ReportedCost {
	if u == nil || u.Cost == nil {
		return wsmeta.ReportedCost{}
	}
	c := u.Cost
	return wsmeta.ReportedCost{
		Total:             cloneCostFloat(c.Total),
		Input:             cloneCostFloat(c.Input),
		Output:            cloneCostFloat(c.Output),
		CacheRead:         cloneCostFloat(c.CacheRead),
		CacheWrite:        cloneCostFloat(c.CacheWrite),
		TotalFromProvider: cloneCostBool(c.TotalFromProvider),
	}
}

func (u *pirpcUsage) tokenDelta(provider, model, eventKind, eventID string, at time.Time) TokenUsageDelta {
	if u == nil {
		return TokenUsageDelta{}
	}
	return TokenUsageDelta{
		Provider:   provider,
		EventKind:  eventKind,
		Cost:       u.reportedCost(),
		At:         at,
		Harness:    BackendPiRPC,
		Model:      model,
		Input:      u.Input,
		Output:     u.Output,
		CacheRead:  u.CacheRead,
		CacheWrite: u.CacheWrite,
		EventID:    eventID,
	}
}

// piUsageIdentity resolves the provider/model written onto a usage delta.
// It never guesses OpenRouter from an arbitrary vendor/model slug: only an
// explicit wire provider (including the legacy openrouter/<vendor> form) or
// the active selection supplies it. Explicitly routed OpenRouter usage is
// emitted with the fully qualified openrouter/<vendor>/<model> identity the
// catalog guards expect, without changing the live model string.
func piUsageIdentity(activeProvider, activeModel, wireProvider, wireModel string) (string, string) {
	activeProvider, activeModel = strings.TrimSpace(activeProvider), strings.TrimSpace(activeModel)
	provider, model := strings.TrimSpace(wireProvider), strings.TrimSpace(wireModel)
	if vendor, ok := strings.CutPrefix(provider, "openrouter/"); ok {
		provider = "openrouter"
		if vendor != "" && model != "" && !strings.HasPrefix(model, vendor+"/") && !strings.HasPrefix(model, "openrouter/") {
			model = vendor + "/" + model
		}
	}
	if provider == "" {
		provider = activeProvider
		if model == "" {
			model = activeModel
		}
	}
	if provider == "openrouter" {
		if model == "" {
			model = activeModel
		}
		model = strings.TrimPrefix(model, "openrouter/")
		if model == "" {
			return "openrouter", ""
		}
		return "openrouter", "openrouter/" + model
	}
	if model == "" {
		model = activeModel
	}
	return provider, model
}

// piUsageStableEventID prefers the provider-qualified stable response id,
// then the SDK's pre-replay wsUsageID stamp. An empty return lets the runner
// use its holder sequence fallback (or leave an unstamped seq-0 legacy event
// unidentified rather than minting a process-local counter).
func piUsageStableEventID(provider, responseID, wsUsageID string) string {
	if id := strings.TrimSpace(responseID); id != "" {
		return strings.TrimSpace(provider) + ":" + id
	}
	return strings.TrimSpace(wsUsageID)
}

func (m *pirpcMapper) piUsageAt(timestamp, observedAt int64, replaying bool) time.Time {
	if timestamp > 0 {
		return time.UnixMilli(timestamp)
	}
	if observedAt > 0 {
		return time.UnixMilli(observedAt)
	}
	// A legacy unstamped replay has no original observation time. Never
	// re-date it with the replay-time clock.
	if !replaying && m.now != nil {
		if ms := m.now(); ms > 0 {
			return time.UnixMilli(ms)
		}
	}
	return time.Time{}
}

// piUsageAuditBody preserves the audit usage fields plus optional cost
// components and provider provenance. Missing pointers are omitted while an
// explicit zero is written.
func piUsageAuditBody(u *pirpcUsage) map[string]any {
	if u == nil {
		return nil
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.Input + u.Output + u.CacheRead + u.CacheWrite
	}
	body := map[string]any{
		"input": u.Input, "output": u.Output, "cache_read": u.CacheRead, "cache_write": u.CacheWrite,
		"total_tokens": total,
	}
	if u.Cost == nil {
		return body
	}
	c := u.Cost
	cost := map[string]any{}
	if c.Total != nil {
		body["cost_usd"] = *c.Total
		cost["total"] = *c.Total
	}
	if c.Input != nil {
		body["cost_input"] = *c.Input
		cost["input"] = *c.Input
	}
	if c.Output != nil {
		body["cost_output"] = *c.Output
		cost["output"] = *c.Output
	}
	if c.CacheRead != nil {
		body["cost_cache_read"] = *c.CacheRead
		cost["cacheRead"] = *c.CacheRead
	}
	if c.CacheWrite != nil {
		body["cost_cache_write"] = *c.CacheWrite
		cost["cacheWrite"] = *c.CacheWrite
	}
	if c.TotalFromProvider != nil {
		body["total_from_provider"] = *c.TotalFromProvider
		cost["totalFromProvider"] = *c.TotalFromProvider
	}
	if len(cost) > 0 {
		body["cost"] = cost
	}
	return body
}
