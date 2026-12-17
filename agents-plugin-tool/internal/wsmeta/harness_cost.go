package wsmeta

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

// HarnessCostEvent is the unit of admission for both usage and spend.
// The embedded turn supplies the original identity, time and token denominator.
type HarnessCostEvent struct {
	SessionTokenUsageTurn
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
