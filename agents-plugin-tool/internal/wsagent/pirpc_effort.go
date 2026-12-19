package wsagent

import (
	"regexp"
	"slices"
	"strings"
)

// piEffortFieldPattern names the request fields providers blame for an
// unsupported thinking level: OpenAI/OpenRouter reasoning effort spellings
// and the thinking_config / thinking effort / thinking level spellings.
var piEffortFieldPattern = regexp.MustCompile(`(?i)reasoning[._\s-]*effort|reasoning['"]?\s*[:.]\s*['"]?effort|thinking[._\s-]*(?:config|effort|level|levels)`)

// piEffortListAnchorPattern matches only the explicit introducers of a
// supported-values list. A bare mention of a level near an anchor is never
// trusted unless it is part of the token run anchored by one of these.
var piEffortListAnchorPattern = regexp.MustCompile(`(?i)(?:\bexpects?\b|\bexpected(?:\s+(?:values?|efforts?|levels?))?\b|\bsupported(?:\s+(?:values?|efforts?|levels?))?(?:\s+(?:are|is))?\s*[:\-=]?|\ballowed(?:\s+(?:values?|efforts?|levels?))?(?:\s+(?:are|is))?\s*[:\-=]?|\bmust\s+be\s+one\s+of\b|\bshould\s+be\s+one\s+of\b|\bone\s+of\b|\bpermitted(?:\s+(?:values?|efforts?|levels?))?(?:\s+(?:are|is))?\s*[:\-=]?)`)

var piEffortTokenPattern = regexp.MustCompile(`[A-Za-z]+`)

// Context-window overflow is excluded even when a reasoning field is
// mentioned nearby: the remedy is compaction, not an effort step-down.
var piEffortContextPattern = regexp.MustCompile(`(?i)context\s*(?:window|length|overflow)|context[_ ]length|maximum\s+context|max\s+context|exceeds?\s+(?:the\s+)?(?:maximum\s+)?(?:context|token)|too\s+many\s+tokens|prompt\s+is\s+too\s+long|input\s+tokens?\s+exceed`)

// Tool-call failures are excluded: they carry their own retry/compaction
// handling and must never teach the effort cache.
var piEffortToolCallPattern = regexp.MustCompile(`(?i)\btool[_\s-]*(?:calls?|uses?)\b|\bfunction\s+calls?\b`)

func canonicalPiEffortLevel(level string) string {
	return strings.ToLower(strings.TrimSpace(level))
}

func piEffortRank(level string) int {
	return slices.Index(piThinkingLevels, canonicalPiEffortLevel(level))
}

// canonicalPiEfforts reduces a level list to the pi scale: valid levels
// only, deduplicated, in piThinkingLevels order. "none" is discarded, not
// normalized to "off": they are different tokens on different providers'
// scales. A nil input stays nil (unknown); a non-nil input stays non-nil
// even when every entry was discarded.
func canonicalPiEfforts(levels []string) []string {
	if levels == nil {
		return nil
	}
	seen := make(map[string]bool, len(levels))
	for _, level := range levels {
		level = canonicalPiEffortLevel(level)
		if validPiThinkingLevel(level) {
			seen[level] = true
		}
	}
	out := make([]string, 0, len(seen))
	for _, level := range piThinkingLevels {
		if seen[level] {
			out = append(out, level)
		}
	}
	return out
}

func piEffortLevelSet(levels []string) (map[string]bool, bool) {
	if levels == nil {
		return nil, false
	}
	set := make(map[string]bool, len(levels))
	for _, level := range levels {
		level = canonicalPiEffortLevel(level)
		if validPiThinkingLevel(level) {
			set[level] = true
		}
	}
	return set, true
}

// parsePiSupportedList extracts the level run introduced by an explicit
// list anchor. The run is the contiguous token sequence after the anchor:
// filler words may precede the first level, "or"/"and" may join levels,
// and the first other word ends the run, so a rejected value echoed after
// the list ("expected low/high, got xhigh") is never absorbed into it.
func parsePiSupportedList(message string) ([]string, bool) {
	for _, loc := range piEffortListAnchorPattern.FindAllStringIndex(message, -1) {
		seen := map[string]bool{}
		found := false
		started := false
		for _, raw := range piEffortTokenPattern.FindAllString(message[loc[1]:], -1) {
			token := strings.ToLower(raw)
			if validPiThinkingLevel(token) {
				seen[token] = true
				found = true
				started = true
				continue
			}
			if token == "none" {
				// An explicit list member on the provider's scale, but
				// not a pi level: record that a list was present
				// without inventing an "off" entry for it.
				found = true
				started = true
				continue
			}
			if !started {
				switch token {
				case "the", "following", "values", "value", "are", "is", "be", "one", "of", "to", "a", "an", "in", "include", "includes", "included", "only", "level", "levels", "effort", "efforts", "thinking", "reasoning":
					continue
				}
				break
			}
			if token == "or" || token == "and" {
				continue
			}
			break
		}
		if found {
			out := make([]string, 0, len(seen))
			for _, level := range piThinkingLevels {
				if seen[level] {
					out = append(out, level)
				}
			}
			return out, true
		}
	}
	return nil, false
}

// containsPiCompletePhrase finds phrase as a standalone rejection of the
// whole capability. An occurrence that merely prefixes a field name
// ("unsupported reasoning_effort", "unsupported thinking_config") is the
// field-plus-indicator case, not the complete case, and must not be
// misread as an explicit "no reasoning at all" list.
func containsPiCompletePhrase(msg, phrase string) bool {
	for start := 0; ; {
		i := strings.Index(msg[start:], phrase)
		if i < 0 {
			return false
		}
		i += start
		after := strings.TrimLeft(msg[i+len(phrase):], " \t")
		after = strings.TrimLeft(after, "._-")
		if !strings.HasPrefix(after, "effort") && !strings.HasPrefix(after, "config") {
			return true
		}
		start = i + len(phrase)
	}
}

// classifyPiEffort reports whether a failed pi turn was rejected for its
// thinking level and, when the error enumerates one, the supported set.
// It is strict by design: only an authoritative HTTP 400 plus an explicit
// effort field/rejection signal (or a complete "reasoning unsupported"
// phrase) qualifies. The returned supported slice is nil when no list was
// parseable, and a non-nil empty slice when reasoning is explicitly
// unsupported altogether (the pi "off" only set).
func classifyPiEffort(status int, message string) (supported []string, rejected bool) {
	if status != 400 || strings.TrimSpace(message) == "" {
		return nil, false
	}
	msg := strings.ToLower(message)
	if piEffortContextPattern.MatchString(msg) || piEffortToolCallPattern.MatchString(msg) {
		return nil, false
	}
	field := piEffortFieldPattern.MatchString(msg)
	complete := strings.Contains(msg, "does not support reasoning") ||
		strings.Contains(msg, "doesn't support reasoning") ||
		strings.Contains(msg, "reasoning is not supported") ||
		strings.Contains(msg, "reasoning not supported") ||
		containsPiCompletePhrase(msg, "unsupported reasoning") ||
		strings.Contains(msg, "reasoning unsupported") ||
		strings.Contains(msg, "does not support thinking") ||
		strings.Contains(msg, "doesn't support thinking") ||
		containsPiCompletePhrase(msg, "unsupported thinking") ||
		(strings.Contains(msg, "unsupported parameter") &&
			(strings.Contains(msg, "reasoning") || strings.Contains(msg, "thinking")))
	if !complete && !field {
		return nil, false
	}
	if !complete {
		indicator := false
		for _, phrase := range []string{
			"unsupported", "not supported", "does not support", "doesn't support",
			"invalid", "expects", "expected", "must be", "should be", "one of",
			"allowed", "permitted", "unrecognized", "not allowed",
		} {
			if strings.Contains(msg, phrase) {
				indicator = true
				break
			}
		}
		if !indicator {
			return nil, false
		}
	}
	if list, ok := parsePiSupportedList(message); ok {
		return list, true
	}
	if complete {
		return []string{}, true
	}
	return nil, true
}

// piFallbackEffort picks the level to retry after current was rejected.
// With an explicit supported list (non-nil) it chooses the nearest
// permitted level, ties favoring the lower, but never returns current
// itself. With no list (nil) it steps one level down. When available is
// non-nil it holds the SDK's selectable levels and every candidate must
// be in it; a nil available means unknown and imposes no constraint. An
// off current never falls back to anything. The bool reports whether the
// returned level differs from current.
func piFallbackEffort(current string, supported []string, available []string) (string, bool) {
	canonical := canonicalPiEffortLevel(current)
	rank := piEffortRank(canonical)
	if rank < 0 {
		return current, false
	}
	if canonical == "off" {
		return "off", false
	}
	availableSet, hasAvailable := piEffortLevelSet(available)
	if supported == nil {
		for r := rank - 1; r >= 0; r-- {
			candidate := piThinkingLevels[r]
			if hasAvailable && !availableSet[candidate] {
				continue
			}
			return candidate, true
		}
		return canonical, false
	}
	supportedSet, _ := piEffortLevelSet(supported)
	bestRank, bestDistance := -1, len(piThinkingLevels)+1
	for r, candidate := range piThinkingLevels {
		if candidate == canonical || !supportedSet[candidate] {
			continue
		}
		if hasAvailable && !availableSet[candidate] {
			continue
		}
		distance := r - rank
		if distance < 0 {
			distance = -distance
		}
		if distance < bestDistance {
			bestRank, bestDistance = r, distance
		}
	}
	if bestRank >= 0 {
		return piThinkingLevels[bestRank], true
	}
	if !hasAvailable || availableSet["off"] {
		return "off", true
	}
	return canonical, false
}
