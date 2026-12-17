package wsagent

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	piUsageEventMessage    = "message"
	piUsageEventCompaction = "compaction"
	piUsageSourcePrefix    = "sha256:"
)

// pirpcUsage is the cost-bearing usage object Pi emits on assistant
// message_end and compaction_end events. Pointer members preserve the wire's
// distinction between an absent field and an explicit zero (including the
// provenance flag).
type pirpcUsage struct {
	Input       int64                `json:"input"`
	Output      int64                `json:"output"`
	CacheRead   int64                `json:"cacheRead"`
	CacheWrite  int64                `json:"cacheWrite"`
	TotalTokens int64                `json:"totalTokens"`
	Cost        *wsmeta.ReportedCost `json:"cost"`
}

// reportedCost returns the exact optional wire cost fields. The parsed cost is
// immutable, so its pointers are shared rather than deep-cloned. Components are
// retained for audit/display only and are never summed into Total.
func (u *pirpcUsage) reportedCost() wsmeta.ReportedCost {
	if u == nil || u.Cost == nil {
		return wsmeta.ReportedCost{}
	}
	return *u.Cost
}

func (u *pirpcUsage) tokenDelta(provider, model, eventKind, eventID, fingerprint string, at time.Time) TokenUsageDelta {
	if u == nil {
		return TokenUsageDelta{}
	}
	if provider != "openrouter" {
		fingerprint = ""
	}
	return TokenUsageDelta{
		Provider:              provider,
		EventKind:             eventKind,
		Cost:                  u.reportedCost(),
		At:                    at,
		Harness:               BackendPiRPC,
		Model:                 model,
		Input:                 u.Input,
		Output:                u.Output,
		CacheRead:             u.CacheRead,
		CacheWrite:            u.CacheWrite,
		EventID:               eventID,
		OpenRouterFingerprint: piOpenRouterFingerprint(fingerprint),
	}
}

// piOpenRouterFingerprint accepts only a canonical lowercase SHA-256 hex
// fingerprint. Absent, whitespace-padded, uppercase, or malformed values are
// unattributed and return empty.
func piOpenRouterFingerprint(value string) string {
	if len(value) != 64 {
		return ""
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return ""
		}
	}
	return value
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

// piUsageStableEventID names one Pi usage observation from its event kind, the
// provider, and the wire response id or SDK pre-replay wsUsageID stamp. The
// length-framed SHA-256 keeps distinct fields and kinds collision-free, never
// exposes unbounded or carry-prefixed wire values, and stays bounded. An empty
// return lets the runner use its holder sequence fallback (or leave an
// unstamped seq-0 legacy event unidentified rather than minting a process-local
// counter).
func piUsageStableEventID(kind, provider, responseID, wsUsageID string) string {
	id := strings.TrimSpace(responseID)
	if id == "" {
		id = strings.TrimSpace(wsUsageID)
	}
	if id == "" {
		return ""
	}
	h := sha256.New()
	var length [8]byte
	for _, field := range []string{strings.TrimSpace(kind), strings.TrimSpace(provider), id} {
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		_, _ = h.Write(length[:])
		_, _ = h.Write([]byte(field))
	}
	return piUsageSourcePrefix + hex.EncodeToString(h.Sum(nil))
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

// piUsageAuditBody preserves the audit usage fields, the legacy cost_usd
// total, and the provenance flag alongside the nested cost object. Missing
// pointers are omitted while an explicit zero or false flag is written.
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
		cost["input"] = *c.Input
	}
	if c.Output != nil {
		cost["output"] = *c.Output
	}
	if c.CacheRead != nil {
		cost["cacheRead"] = *c.CacheRead
	}
	if c.CacheWrite != nil {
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
