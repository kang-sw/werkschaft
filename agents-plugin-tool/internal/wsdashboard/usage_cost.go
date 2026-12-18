package wsdashboard

import "github.com/kang-sw/devenv/internal/wsmeta"

// usageCostSource counts covered tokens independently of spend. For reported
// sources Events preserves cost-only observations, including explicit zero.
type usageCostSource struct {
	USD    float64 `json:"usd"`
	Tokens int64   `json:"tokens"`
	Events int64   `json:"events,omitempty"`
}

func (s *usageCostSource) add(other usageCostSource) {
	if s == nil {
		return
	}
	s.USD += other.USD
	s.Tokens += other.Tokens
	s.Events += other.Events
}

func (s usageCostSource) present() bool {
	return s.USD != 0 || s.Tokens != 0 || s.Events != 0
}

// Retained name check: external usage API JSON fields read by dashboard
// clients (provider_actual, pi_estimate, pricing_catalog_estimate).
type usageCostSources struct {
	ProviderActual         usageCostSource `json:"provider_actual"`
	PiEstimate             usageCostSource `json:"pi_estimate"`
	PricingCatalogEstimate usageCostSource `json:"pricing_catalog_estimate"`
}

func usageCostSourceForShare(share wsmeta.CostShare) usageCostSource {
	return usageCostSource{
		USD:    share.USD,
		Tokens: share.Input + share.Output + share.CacheRead + share.CacheWrite,
		Events: share.Events,
	}
}

func (s *usageCostSources) addAttribution(add wsmeta.CostAttribution) {
	if s == nil {
		return
	}
	s.ProviderActual.add(usageCostSourceForShare(add.ProviderActual))
	s.PiEstimate.add(usageCostSourceForShare(add.PiEstimate))
}

func (s *usageCostSources) add(other usageCostSources) {
	if s == nil {
		return
	}
	s.ProviderActual.add(other.ProviderActual)
	s.PiEstimate.add(other.PiEstimate)
	s.PricingCatalogEstimate.add(other.PricingCatalogEstimate)
}

func (s usageCostSources) any() bool {
	return s.ProviderActual.present() || s.PiEstimate.present() || s.PricingCatalogEstimate.present()
}

func (s usageCostSources) hasReported() bool {
	return s.ProviderActual.present() || s.PiEstimate.present()
}

func (s usageCostSources) combinedUSD() float64 {
	return s.ProviderActual.USD + s.PiEstimate.USD + s.PricingCatalogEstimate.USD
}

func (s usageCostSources) combinedTokens() int64 {
	return s.ProviderActual.Tokens + s.PiEstimate.Tokens + s.PricingCatalogEstimate.Tokens
}

// Legacy summary fields stay populated from the authoritative source split.
// Tests and legacy callers may construct totals without sources, in which case
// the already-combined legacy fields remain the fallback.
func (t tokenMatrixTotals) pricedUSDTotal() float64 {
	if t.CostSources.any() {
		return t.CostSources.combinedUSD()
	}
	return t.PricedUSD
}

func (t tokenMatrixTotals) pricedTokenTotal() int64 {
	if t.CostSources.any() {
		return t.CostSources.combinedTokens()
	}
	return t.PricedTokens
}

func (t tokenMatrixTotals) hasReportedCost() bool {
	return t.CostSources.hasReported()
}

func costAttributionEmpty(a wsmeta.CostAttribution) bool {
	return shareEmpty(a.ProviderActual) && shareEmpty(a.PiEstimate)
}

func shareEmpty(share wsmeta.CostShare) bool {
	return share.USD == 0 && share.Events == 0 && share.Input == 0 && share.Output == 0 &&
		share.CacheRead == 0 && share.CacheWrite == 0
}

func subShare(dst, sub wsmeta.CostShare) wsmeta.CostShare {
	subNonNeg := func(v, by int64) int64 {
		if v <= by {
			return 0
		}
		return v - by
	}
	dst.USD -= sub.USD
	if dst.USD < 0 {
		dst.USD = 0
	}
	dst.Events = subNonNeg(dst.Events, sub.Events)
	dst.Input = subNonNeg(dst.Input, sub.Input)
	dst.Output = subNonNeg(dst.Output, sub.Output)
	dst.CacheRead = subNonNeg(dst.CacheRead, sub.CacheRead)
	dst.CacheWrite = subNonNeg(dst.CacheWrite, sub.CacheWrite)
	return dst
}

func subCostAttribution(dst, sub wsmeta.CostAttribution) wsmeta.CostAttribution {
	return wsmeta.CostAttribution{
		ProviderActual: subShare(dst.ProviderActual, sub.ProviderActual),
		PiEstimate:     subShare(dst.PiEstimate, sub.PiEstimate),
	}
}
