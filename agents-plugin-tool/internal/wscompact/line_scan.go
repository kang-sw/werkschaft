package wscompact

import (
	"regexp"
	"strings"
)

// lineScan finds the non-overlapping matches of a multiline line-anchored
// pattern, (?m)^body, whose first line always contains needle. Go's regexp
// cannot skip ahead to a literal once the pattern starts with ^, so the plain
// FindAll walks every byte of the payload through the NFA; on a restore
// carrying a caller-sized (1 MiB) hint that cost runs on the session actor
// once per scan. lineScan instead jumps between needle occurrences with
// strings.Index and runs the \A-anchored body only at their line starts.
// It returns exactly what (?m)^body's FindAllStringSubmatchIndex returns.
type lineScan struct {
	needle   string
	anchored *regexp.Regexp
}

// newLineScan returns a lineScan using an anchored pattern compiled at package
// init as flags + `\A(?:` + body + `)`; body must not start with ^ and its
// match's first line must contain needle.
func newLineScan(anchored *regexp.Regexp, needle string) lineScan {
	return lineScan{needle: needle, anchored: anchored}
}

func (l lineScan) findAll(s string) [][]int {
	var out [][]int
	tried := -1
	for pos := 0; pos < len(s); {
		i := strings.Index(s[pos:], l.needle)
		if i < 0 {
			break
		}
		at := pos + i
		start := strings.LastIndexByte(s[:at], '\n') + 1
		if start < pos || start == tried {
			pos = at + 1
			continue
		}
		tried = start
		m := l.anchored.FindStringSubmatchIndex(s[start:])
		if m == nil {
			pos = at + 1
			continue
		}
		for j := range m {
			if m[j] >= 0 {
				m[j] += start
			}
		}
		out = append(out, m)
		pos = max(m[1], start+1)
	}
	return out
}
