package wsrationale

import (
	"fmt"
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
	// composite marks a `<date>|<pointer>` cursor; date may then be empty to
	// address undated records, which sort last under order "time".
	composite bool
	date      string
	pointer   string
}

// parseBefore parses the before argument: "" (no cursor), `YYYY-MM-DD`
// (date-only), or `<YYYY-MM-DD>|<pointer>` split at the FIRST `|` (a
// next_before value; ticket pointers may themselves contain `|`).
func parseBefore(value string) (beforeCursor, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return beforeCursor{}, nil
	}
	bad := fmt.Errorf("before must be YYYY-MM-DD or <YYYY-MM-DD>|<pointer> (a next_before value): %q", value)
	date, pointer, composite := strings.Cut(value, "|")
	if !composite {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return beforeCursor{}, bad
		}
		return beforeCursor{set: true, date: date}, nil
	}
	if pointer == "" {
		return beforeCursor{}, bad
	}
	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return beforeCursor{}, bad
		}
	}
	return beforeCursor{set: true, composite: true, date: date, pointer: pointer}, nil
}

// keeps reports whether rec lies strictly past the cursor. Date-only keeps
// `Date < d` (lexicographic; undated records pass, matching their tail
// position under order "time"). Composite keeps records strictly after the
// cursor in the (Date desc, Pointer asc) order sortRecords uses for "time",
// so a cursor taken from a page's last record resumes at the next group.
func (c beforeCursor) keeps(rec Record) bool {
	if !c.set {
		return true
	}
	if !c.composite {
		return rec.Date < c.date
	}
	return rec.Date < c.date || (rec.Date == c.date && rec.Pointer() > c.pointer)
}

// cursorOf renders a record's next_before cursor.
func cursorOf(rec Record) string {
	return rec.Date + "|" + rec.Pointer()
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
