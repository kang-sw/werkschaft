package werk

import (
	"fmt"
	"regexp"
	"strings"
)

// EffortUnsupportedError reports an endpoint's reasoning capability rejection.
// Err retains the original HTTPError for status and retry classification.
type EffortUnsupportedError struct {
	Requested string
	Supported []string
	// Unsupported means the endpoint rejects reasoning altogether.
	Unsupported bool
	Err         error
}

func (e *EffortUnsupportedError) Error() string {
	return fmt.Sprintf("reasoning effort unsupported: %v", e.Err)
}
func (e *EffortUnsupportedError) Unwrap() error { return e.Err }

var effortScale = []string{"off", "minimal", "low", "medium", "high", "xhigh"}

func normalizeEffort(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "none" {
		return "off"
	}
	return s
}

// SelectFallbackEffort chooses the nearest advertised non-off effort, breaking
// ties downward. Empty means omit reasoning. The bool reports a changed value.
func SelectFallbackEffort(requested string, supported []string) (string, bool) {
	original := requested
	requested = normalizeEffort(requested)
	allowed := map[string]bool{}
	for _, s := range supported {
		allowed[strings.ToLower(strings.TrimSpace(s))] = true
	}
	choose := func(s string) (string, bool) { return s, s != original }
	if len(supported) == 0 {
		return choose("")
	}
	if requested == "" || requested == "off" {
		if allowed["off"] {
			return choose("off")
		}
		return choose("")
	}
	rank := -1
	for i, s := range effortScale {
		if s == requested {
			rank = i
		}
	}
	if rank < 0 {
		return choose("")
	}
	best, distance := "", len(effortScale)+1
	for i, s := range effortScale[1:] {
		d := i + 1 - rank
		if d < 0 {
			d = -d
		}
		if allowed[s] && d < distance {
			best, distance = s, d
		}
	}
	return choose(best)
}

var effortField = regexp.MustCompile(`(?i)reasoning[._ ]effort|reasoning['"]?\s*[:.]\s*['"]?effort`)
var effortValue = regexp.MustCompile(`(?i)\b(off|none|minimal|low|medium|high|xhigh)\b`)
var effortList = regexp.MustCompile(`(?i)(?:expects?|\bsupported(?: values| efforts)?|allowed(?: values)?|must be one of|should be|one of|permitted)[^a-z]*(.*)`)
var effortRequested = regexp.MustCompile(`(?i)reasoning[._ ]effort['"]?\s*(?:[:=]|value)?\s*['"]?(off|none|minimal|low|medium|high|xhigh)\b`)

// detectEffortUnsupported is deliberately restricted to HTTP 400 capability
// errors; ordinary malformed requests retain the normal nonretryable path.
func detectEffortUnsupported(h *HTTPError, detail string) error {
	if h.Status != 400 {
		return h
	}
	msg := strings.ToLower(detail)
	field := effortField.MatchString(msg)
	complete := strings.Contains(msg, "reasoning") && (strings.Contains(msg, "does not support reasoning") ||
		strings.Contains(msg, "reasoning is not supported") ||
		strings.Contains(msg, "reasoning not supported") ||
		strings.Contains(msg, "unsupported parameter") ||
		strings.Contains(msg, "unsupported reasoning") ||
		strings.Contains(msg, "does not support thinking"))
	rejected := strings.Contains(msg, "unsupported") || strings.Contains(msg, "not supported") || strings.Contains(msg, "does not support") ||
		strings.Contains(msg, "invalid") || strings.Contains(msg, "expects") ||
		strings.Contains(msg, "must be") || strings.Contains(msg, "should be")
	if !complete && !(field && rejected) {
		return h
	}
	e := &EffortUnsupportedError{Err: h, Unsupported: complete && !field}
	if m := effortRequested.FindStringSubmatch(detail); len(m) > 1 {
		e.Requested = normalizeEffort(m[1])
	}
	if field {
		if m := effortList.FindStringSubmatch(detail); len(m) > 1 {
			seen := map[string]bool{}
			for _, s := range effortValue.FindAllString(m[1], -1) {
				s = strings.ToLower(s)
				if !seen[s] {
					seen[s] = true
					e.Supported = append(e.Supported, s)
				}
			}
		}
	}
	return e
}
