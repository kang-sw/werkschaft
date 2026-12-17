package wsrationale

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parseDateBounds validates the since/until arguments as YYYY-MM-DD and returns
// them normalized (empty when unset). A malformed date is an error, not an
// ignored filter.
func parseDateBounds(since, until string) (string, string, error) {
	s, err := normalizeDate("since", since)
	if err != nil {
		return "", "", err
	}
	u, err := normalizeDate("until", until)
	if err != nil {
		return "", "", err
	}
	return s, u, nil
}

func normalizeDate(name, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if _, err := time.Parse("2006-01-02", value); err != nil {
		return "", fmt.Errorf("%s must be a YYYY-MM-DD date: %q", name, value)
	}
	return value, nil
}

// sourceDate puts invalid source dates at the undated tail so cursor dates
// always satisfy the same validation as query input.
func sourceDate(value string) string {
	date, _ := normalizeDate("date", value)
	return date
}

// beforeCursor is a parsed Options.Before value. A zero value filters nothing.
type beforeCursor struct {
	set bool
	// composite marks a cursor carrying a pointer (`<date>|<ts>|<pointer>` or
	// legacy `<date>|<pointer>`); date may then be empty to address undated
	// records, which sort last under order "time".
	composite bool
	// timestamped marks the new `<date>|<ts>|<pointer>` form with an explicit
	// numeric timestamp (including an explicit 0). Only this form uses the
	// timestamp-aware boundary; legacy cursors keep their date/pointer
	// predicates even though they lack that boundary.
	timestamped bool
	date        string
	unix        int64
	pointer     string
}

// parseBefore parses the before argument: "" (no cursor), `YYYY-MM-DD`
// (date-only), `<YYYY-MM-DD>|<ts>|<pointer>` (the current next_before form),
// or legacy `<YYYY-MM-DD>|<pointer>`. The new form is recognized when the
// segment after the first `|` is a base-10 int64 timestamp and a pointer
// follows it; only those first two `|` are separators, so the pointer retains
// any embedded pipes (and undated forms `|<ts>|<pointer>` are valid). All
// legacy forms split at the FIRST `|` and retain every pipe in the pointer.
//
// Mixed-version semantics: a legacy cursor has no timestamp, so its existing
// pointer-only same-day boundary is preserved and does not become lossless
// same-day continuation. An old reader receiving the new form splits at the
// first `|` and treats `ts|pointer` as the pointer; it stays syntactically
// parseable but its pointer predicate does not reproduce the timestamp order,
// so continuation across a reader-version change is not lossless in either
// direction.
func parseBefore(value string) (beforeCursor, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return beforeCursor{}, nil
	}
	bad := fmt.Errorf("before must be YYYY-MM-DD or <YYYY-MM-DD>|<pointer>, or <YYYY-MM-DD>|<ts>|<pointer> (a next_before value): %q", value)
	date, rest, composite := strings.Cut(value, "|")
	if !composite {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return beforeCursor{}, bad
		}
		return beforeCursor{set: true, date: date}, nil
	}
	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return beforeCursor{}, bad
		}
	}
	if tsText, pointer, hasPointer := strings.Cut(rest, "|"); hasPointer {
		if unix, err := strconv.ParseInt(tsText, 10, 64); err == nil && pointer != "" {
			return beforeCursor{set: true, composite: true, timestamped: true, date: date, unix: unix, pointer: pointer}, nil
		}
	}
	if rest == "" {
		return beforeCursor{}, bad
	}
	return beforeCursor{set: true, composite: true, date: date, pointer: rest}, nil
}

// keeps reports whether rec lies strictly past the cursor. Date-only keeps
// `Date < d` (lexicographic; undated records pass, matching their tail
// position under order "time"). Legacy composite keeps records strictly after
// the cursor in the (Date desc, Pointer asc) order, so a cursor taken from a
// page's last record resumes at the next group. New timestamp-bearing cursors
// keep records strictly after the cursor in the (Date desc, committer ts desc,
// Pointer asc) order sortRecords uses for "time".
func (c beforeCursor) keeps(rec Record) bool {
	if !c.set {
		return true
	}
	if !c.composite {
		return rec.Date < c.date
	}
	if !c.timestamped {
		return rec.Date < c.date || (rec.Date == c.date && rec.Pointer() > c.pointer)
	}
	if rec.Date != c.date {
		return rec.Date < c.date
	}
	if rec.committerUnix != c.unix {
		return rec.committerUnix < c.unix
	}
	return rec.Pointer() > c.pointer
}

// cursorOf renders a record's next_before cursor in the timestamp-bearing
// `<date>|<ts>|<pointer>` form. Records without a timestamp (tickets and
// undated entries) emit an explicit 0 so the cursor remains unambiguously
// timestamp-bearing.
func cursorOf(rec Record) string {
	return rec.Date + "|" + strconv.FormatInt(rec.committerUnix, 10) + "|" + rec.Pointer()
}

// dateInBounds compares ISO dates lexicographically, which is a correct date
// order for the YYYY-MM-DD form. An empty record date passes both bounds so a
// record with an unknown date is never silently dropped.
func dateInBounds(date, since, until string) bool {
	if date == "" {
		return true
	}
	if since != "" && date < since {
		return false
	}
	if until != "" && date > until {
		return false
	}
	return true
}
