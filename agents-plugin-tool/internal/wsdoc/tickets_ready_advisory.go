package wsdoc

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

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
	basis, date := "", ""
	var at time.Time
	if p := strings.TrimSpace(info.Promoted); p != "" {
		if t, err := time.ParseInLocation("2006-01-02", p, today.Location()); err == nil {
			basis, date, at = ReadyAgeBasisPromoted, p, t
		}
	}
	if basis == "" {
		if len(info.Stem) < 6 {
			return ReadyTicketAge{}, false
		}
		d := "20" + info.Stem[0:2] + "-" + info.Stem[2:4] + "-" + info.Stem[4:6]
		t, err := time.ParseInLocation("2006-01-02", d, today.Location())
		if err != nil {
			return ReadyTicketAge{}, false
		}
		basis, date, at = ReadyAgeBasisCreated, d, t
	}
	y, m, dd := today.Date()
	midnight := time.Date(y, m, dd, 0, 0, 0, 0, today.Location())
	days := int(midnight.Sub(at).Hours()/24 + 0.5)
	if days < 0 {
		days = 0
	}
	return ReadyTicketAge{Stem: info.Stem, Basis: basis, Date: date, Days: days}, true
}

// UnstartedReadyAdvisory returns one plain-text advisory line (no "tip:"
// prefix, no trailing newline) describing the unleased ready/ backlog, or ""
// when neither soft threshold is met. ready is a ready/-only listing;
// unleased reports whether a ticket has no active lease (a nil func counts
// every ticket as unleased). Held tickets (unlanded blocked-by) are counted
// too, per decision (8003). The line is bounded: it names at most a few of the
// oldest stale stems so it fits inside the tickets.query discovery budget.
func UnstartedReadyAdvisory(ready []TicketInfo, unleased func(TicketInfo) bool, today time.Time) string {
	n := 0
	var stale []ReadyTicketAge
	for _, t := range ready {
		if t.Status != "ready" || (unleased != nil && !unleased(t)) {
			continue
		}
		n++
		if age, ok := ReadyTicketAgeOf(t, today); ok && age.Days >= UnstartedReadyAgeDays {
			stale = append(stale, age)
		}
	}
	countHit := n >= UnstartedReadyCountThreshold
	if !countHit && len(stale) == 0 {
		return ""
	}
	sort.Slice(stale, func(i, j int) bool {
		if stale[i].Days != stale[j].Days {
			return stale[i].Days > stale[j].Days
		}
		return stale[i].Stem < stale[j].Stem
	})
	var b strings.Builder
	b.WriteString("unstarted-ready (soft):")
	if countHit {
		fmt.Fprintf(&b, " %d unleased ready/ ticket(s) (soft threshold %d)", n, UnstartedReadyCountThreshold)
	}
	if len(stale) > 0 {
		if countHit {
			b.WriteString(";")
		}
		fmt.Fprintf(&b, " %d unstarted >= %dd:", len(stale), UnstartedReadyAgeDays)
		const maxNamed = 3
		for i, a := range stale {
			if i >= maxNamed {
				fmt.Fprintf(&b, ", +%d more", len(stale)-maxNamed)
				break
			}
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, " %s (%s: %s, %dd)", a.Stem, a.Basis, a.Date, a.Days)
		}
	}
	b.WriteString("; start, lease, or demote them — this never blocks promotion.")
	return b.String()
}

// ReverseDependent is an open ticket (idea/, todo/, ready/) whose
// `blocked-by:` frontmatter names a just-closed stem.
type ReverseDependent struct {
	Stem   string // dependent ticket stem
	Status string // "idea" | "todo" | "ready"
	Edge   string // the raw blocked-by edge spec that matched (e.g. "<stem>" or "<stem>#phase2")
}

// FindOpenReverseDependents scans only the open ticket directories (idea/,
// todo/, ready/ — never .done/ or .dropped/ or the archive dirs, never
// boardByStem, no git index lookup) through the stat-cached ticket parse (a
// full parse on a cache miss) and returns, sorted by status rank then stem,
// every ticket whose blocked-by edges reference closedStem. Callers treat an
// error as "no notification" (fail-open).
func FindOpenReverseDependents(root string, env []string, closedStem string) ([]ReverseDependent, error) {
	infos, err := scanTickets(root, ticketScanOptions{Statuses: []string{"idea", "todo", "ready"}, Resolve: resolveOff, Env: env})
	if err != nil {
		return nil, err
	}
	var out []ReverseDependent
	for _, info := range infos {
		if info.Stem == closedStem {
			continue
		}
		for _, spec := range info.BlockedBy {
			edge, ok := parseBlockedByEdge(spec)
			if !ok || edge.Stem != closedStem {
				continue
			}
			out = append(out, ReverseDependent{Stem: info.Stem, Status: info.Status, Edge: edge.Raw})
			break
		}
	}
	return out, nil
}
