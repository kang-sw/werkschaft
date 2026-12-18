package wsmeta

import "math"

// HarnessCostCarryPrefix marks folded all-time cost rows in harness_cost_events.
const HarnessCostCarryPrefix = "carry:"

// Reported-cost provenance labels stored with cost events and daily rollups.
const (
	HarnessCostProvenanceProviderActual = "provider_actual"
	HarnessCostProvenancePiEstimate     = "pi_estimate"
	HarnessCostProvenanceNone           = "none"
)

// ReportedCost preserves absent and explicitly free amounts separately.
// Components describe the sender's pricing and never replace or augment Total.
type ReportedCost struct {
	Total             *float64 `json:"total,omitempty"`
	Input             *float64 `json:"input,omitempty"`
	Output            *float64 `json:"output,omitempty"`
	CacheRead         *float64 `json:"cacheRead,omitempty"`
	CacheWrite        *float64 `json:"cacheWrite,omitempty"`
	TotalFromProvider *bool    `json:"totalFromProvider,omitempty"`
}

// WerkUsageDetail carries only the compatibility fields that normalized
// token usage cannot reconstruct. It travels with the event until admission.
// Reasoning is already included in output and never adds to coverage.
type WerkUsageDetail struct {
	Model           string
	ReasoningTokens int64
}

// HarnessCostEvent is the unit of admission for both usage and spend.
// The embedded turn supplies the original identity, time and token denominator.
type HarnessCostEvent struct {
	// OpenRouterFingerprint is SHA-256 hex from credential use. Empty means unattributed.
	OpenRouterFingerprint string `json:"-"`
	SessionTokenUsageTurn
	Werk        *WerkUsageDetail
	Provider    string
	ProjectRoot string
	EventKind   string
	Cost        ReportedCost
}

// CostShare partitions existing tokens. Events distinguishes a zero-dollar
// report with no tokens from the absence of any report.
type CostShare struct {
	USD                                  float64
	Events                               int64
	Input, Output, CacheRead, CacheWrite int64
}

// CostAttribution is joined to usage on read. Only the residual dimensions
// after subtracting both shares are eligible for catalog pricing.
type CostAttribution struct {
	ProviderActual CostShare
	PiEstimate     CostShare
}

// Add folds other into a, component by component. A nil receiver is a no-op.
func (a *CostAttribution) Add(other CostAttribution) {
	if a == nil {
		return
	}
	a.ProviderActual.add(other.ProviderActual)
	a.PiEstimate.add(other.PiEstimate)
}

func (s *CostShare) add(other CostShare) {
	s.USD += other.USD
	s.Events += other.Events
	s.Input += other.Input
	s.Output += other.Output
	s.CacheRead += other.CacheRead
	s.CacheWrite += other.CacheWrite
}

// Attributed classifies this event's authoritative total and existing token
// denominator into the provider-actual or Pi-estimate share. Missing totals
// (including an unparseable value) contribute no share; components never
// replace or augment the total.
func (e HarnessCostEvent) Attributed() CostAttribution {
	cost := normalizeReportedCost(e.Cost)
	provenance := harnessCostProvenance(cost)
	if provenance == HarnessCostProvenanceNone {
		return CostAttribution{}
	}
	share := CostShare{
		USD:        *cost.Total,
		Events:     1,
		Input:      clampNonNegative(e.InputTokens),
		Output:     clampNonNegative(e.OutputTokens),
		CacheRead:  clampNonNegative(e.CacheReadTokens),
		CacheWrite: clampNonNegative(e.CacheWriteTokens),
	}
	if provenance == HarnessCostProvenanceProviderActual {
		return CostAttribution{ProviderActual: share}
	}
	return CostAttribution{PiEstimate: share}
}

// normalizeReportedCost copies pointer fields and drops non-finite values that
// SQLite cannot represent. Finite values, including explicit zero, are kept.
func normalizeReportedCost(c ReportedCost) ReportedCost {
	return ReportedCost{
		Total:             finiteFloatPtr(c.Total),
		Input:             finiteFloatPtr(c.Input),
		Output:            finiteFloatPtr(c.Output),
		CacheRead:         finiteFloatPtr(c.CacheRead),
		CacheWrite:        finiteFloatPtr(c.CacheWrite),
		TotalFromProvider: boolPtrCopy(c.TotalFromProvider),
	}
}

func finiteFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func boolPtrCopy(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func harnessCostPresent(c ReportedCost) bool {
	return c.Total != nil || c.Input != nil || c.Output != nil || c.CacheRead != nil ||
		c.CacheWrite != nil || c.TotalFromProvider != nil
}

// harnessCostProvenance treats only an explicit provider-true total as
// provider actual. A present total with a nil or false flag is a Pi estimate.
func harnessCostProvenance(c ReportedCost) string {
	if c.Total == nil {
		return HarnessCostProvenanceNone
	}
	if c.TotalFromProvider != nil && *c.TotalFromProvider {
		return HarnessCostProvenanceProviderActual
	}
	return HarnessCostProvenancePiEstimate
}
