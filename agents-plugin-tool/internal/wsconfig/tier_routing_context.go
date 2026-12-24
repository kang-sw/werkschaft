package wsconfig

// TierContext is the dynamic-target context one resolution runs in: the
// immediate caller's harness and the tier bundle it was launched from, and
// the same pair for the session tree's root lead. @caller targets read the
// caller pair and @lead targets the lead pair; a blank LeadHarness makes the
// lead side the caller side (harness and bundle together), as Resolve's
// optional lead harness always has.
//
// A bundle is a slug the caller's runner record carries (Record.TierBundle).
// It is looked up live in this graph's bundles at resolution time, so an
// edited bundle applies without a session restart and a deleted or renamed
// one is ignored. A blank bundle is harness-only resolution: every caller
// that passes no bundle resolves exactly as before bundle-first routing.
type TierContext struct {
	CallerHarness string
	LeadHarness   string
	CallerBundle  string
	LeadBundle    string
}

// leadSide is the @lead harness and bundle: the lead pair, or the caller
// pair when no lead harness is set.
func (c TierContext) leadSide() (harness, bundle string) {
	if c.LeadHarness == "" {
		return c.CallerHarness, c.CallerBundle
	}
	return c.LeadHarness, c.LeadBundle
}
