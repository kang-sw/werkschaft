package wsdoc

import "time"

// Soft unstarted-ready advisory thresholds (ticket 261225 decisions
// (7553)/(7557)). They are advisory only: crossing either never refuses a
// promotion and never introduces an execution-slot cap.
const (
	// UnstartedReadyCountThreshold is the unleased ready/ ticket count at or
	// above which the backlog advisory fires.
	UnstartedReadyCountThreshold = 5
	// UnstartedReadyAgeDays is the age, in whole days since `promoted:` (or the
	// stem creation date for legacy undated tickets), at or above which an
	// unleased ready/ ticket counts as stale.
	UnstartedReadyAgeDays = 3
)

// ReadyAgeBasis names which date an unstarted-ready age was measured from.
// Legacy ready/ tickets without `promoted:` fall back to the stem creation
// date and are labelled "created" so the two are never conflated.
const (
	ReadyAgeBasisPromoted = "promoted"
	ReadyAgeBasisCreated  = "created"
)

// ReadyTicketAge is one unleased ready/ ticket's age, measured from Basis.
type ReadyTicketAge struct {
	Stem  string
	Basis string // ReadyAgeBasisPromoted | ReadyAgeBasisCreated
	Date  string // YYYY-MM-DD the age is measured from
	Days  int    // whole days between Date and today (never negative)
}

// ReadyTicketAgeOf resolves info's age basis: `promoted:` when it parses as
// YYYY-MM-DD, else the stem's YYMMDD creation prefix (labelled created). ok is
// false when neither yields a date.
func ReadyTicketAgeOf(info TicketInfo, today time.Time) (ReadyTicketAge, bool) {
	panic("spine: implemented by leaf")
}

// UnstartedReadyAdvisory returns one plain-text advisory line (no "tip:"
// prefix, no trailing newline) describing the unleased ready/ backlog, or ""
// when neither soft threshold is met. ready is a ready/-only listing;
// unleased reports whether a ticket has no active lease (a nil func counts
// every ticket as unleased). Held tickets (unlanded blocked-by) are counted
// too, per decision (8003). The line is bounded: it names at most a few of the
// oldest stale stems so it fits inside the tickets.query discovery budget.
func UnstartedReadyAdvisory(ready []TicketInfo, unleased func(TicketInfo) bool, today time.Time) string {
	panic("spine: implemented by leaf")
}

// ReverseDependent is an open ticket (idea/, todo/, ready/) whose
// `blocked-by:` frontmatter names a just-closed stem.
type ReverseDependent struct {
	Stem   string // dependent ticket stem
	Status string // "idea" | "todo" | "ready"
	Edge   string // the raw blocked-by edge spec that matched (e.g. "<stem>" or "<stem>#phase2")
}

// FindOpenReverseDependents scans only the open ticket directories (idea/,
// todo/, ready/ — never .done/ or .dropped/, never boardByStem) with a
// frontmatter-only projection and returns, sorted by status rank then stem,
// every ticket whose blocked-by edges reference closedStem. Callers treat an
// error as "no notification" (fail-open).
func FindOpenReverseDependents(root string, env []string, closedStem string) ([]ReverseDependent, error) {
	panic("spine: implemented by leaf")
}
