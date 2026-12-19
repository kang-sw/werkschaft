package wslive

// QuotaAdmission is an in-memory, slot/model-scoped view for pre-dispatch
// admission. It is not a wire or persisted format. Missing evidence is the
// zero value; post-failure reset backfill must never populate Exhausted.
type QuotaAdmission struct {
	// Exhausted reports confirmed cached exhaustion (>=100% or disabled),
	// independent of whether a future reset timestamp is available.
	Exhausted    bool
	Percent      float64
	PercentKnown bool
	ResetsAt     int64 // epoch milliseconds; zero means unknown
	// HealthyProbeAt is the completion time (epoch milliseconds) of a
	// successful, generation-valid live probe for the queried normalized
	// slot and model quota group. All relevant windows must be present,
	// valid, non-disabled and below 100%. Cache loads, attempts, partial or
	// failed probes cannot establish health. Producers invalidate evidence
	// when its account generation or relevant coverage ceases to be valid.
	HealthyProbeAt int64
}
