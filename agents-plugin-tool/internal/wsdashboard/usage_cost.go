package wsdashboard

// usageCostSource counts covered tokens independently of spend. For reported
// sources Events preserves cost-only observations, including explicit zero.
type usageCostSource struct {
	USD    float64 `json:"usd"`
	Tokens int64   `json:"tokens"`
	Events int64   `json:"events,omitempty"`
}

type usageCostSources struct {
	ProviderActual         usageCostSource `json:"provider_actual"`
	PiEstimate             usageCostSource `json:"pi_estimate"`
	PricingCatalogEstimate usageCostSource `json:"pricing_catalog_estimate"`
}
