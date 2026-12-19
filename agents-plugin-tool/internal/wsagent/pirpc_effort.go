package wsagent

import (
	"regexp"
	"slices"
	"strings"
)

// piEffortFieldPattern names the request fields providers blame for an
// unsupported thinking level: OpenAI/OpenRouter reasoning effort spellings
// and the thinking_config / thinking effort / thinking level spellings.
// The trailing word boundaries keep longer tokens such as
// "reasoning_effortfoo" from matching the effort/config/level field names.
var piEffortFieldPattern = regexp.MustCompile(`(?i)\breasoning(?:[._\s-]*efforts?\b|['"]?\s*[:.]\s*['"]?efforts?\b)|\bthinking[._\s-]*(?:config|efforts?|levels?)\b`)

// piEffortListAnchorPattern matches only the explicit introducers of a
// supported-values list. A bare mention of a level near an anchor is never
// trusted unless it is part of the token run anchored by one of these.
var piEffortListAnchorPattern = regexp.MustCompile(`(?i)(?:\bexpects?\b|\bexpected(?:\s+(?:values?|efforts?|levels?))?\b|\bsupported(?:\s+(?:values?|efforts?|levels?))?(?:\s+(?:are|is))?\s*[:\-=]?|\ballowed(?:\s+(?:values?|efforts?|levels?))?(?:\s+(?:are|is))?\s*[:\-=]?|\bmust\s+be\s+one\s+of\b|\bshould\s+be\s+one\s+of\b|\bone\s+of\b|\bpermitted(?:\s+(?:values?|efforts?|levels?))?(?:\s+(?:are|is))?\s*[:\-=]?)`)

var piEffortTokenPattern = regexp.MustCompile(`[A-Za-z]+`)

// Context-window overflow is excluded even when a reasoning field is
// mentioned nearby: the remedy is compaction, not an effort step-down.
var piEffortContextPattern = regexp.MustCompile(`(?i)context\s*(?:window|length|overflow)|context[_ ]length|maximum\s+context|max\s+context|exceeds?\s+(?:the\s+)?(?:maximum\s+)?(?:context|token)|too\s+many\s+tokens|prompt\s+is\s+too\s+long|input\s+tokens?\s+exceed`)

// Tool-call failures are excluded: they carry their own retry/compaction
// handling and must never teach the effort cache. No trailing word
// boundary: forms such as tool_call_id, function_call, and
// tool_calls[0] are tool-call mentions too.
var piEffortToolCallPattern = regexp.MustCompile(`(?i)\btool[._\s-]*(?:calls?|uses?)|\bfunction[._\s-]*(?:calls?|uses?)`)

// piEffortIndicatorPattern matches rejection indicators as whole words or
// phrases only, so substrings inside unrelated words ("unexpected",
// "unexpectedly") never qualify a message as an effort rejection.
var piEffortIndicatorPattern = regexp.MustCompile(`(?i)\b(?:unsupported|not\s+supported|does\s+not\s+support|doesn't\s+support|invalid|expects?|expected|must\s+be|should\s+be|one\s+of|allowed|permitted|unrecognized|not\s+allowed)\b`)

var piEffortStandaloneCapabilityPattern = regexp.MustCompile(`(?i)\b(?:reasoning|thinking)\b`)

func canonicalPiEffortLevel(level string) string {
	return strings.ToLower(strings.TrimSpace(level))
}

// piEffortProviderLevel maps a provider-spelled level onto the pi scale:
// "none" is the OpenAI/OpenRouter spelling of pi "off" (mirroring Werk's
// normalizeEffort), so supported lists naming "none" permit off.
func piEffortProviderLevel(level string) string {
	level = canonicalPiEffortLevel(level)
	if level == "none" {
		return "off"
	}
	return level
}

// validPiStoredEfforts reports whether every token in a persisted learned
// list is a pi level (or the provider spelling "none"). A nil list is
// valid (unknown); unknown tokens make the whole row corrupt.
func validPiStoredEfforts(levels []string) bool {
	for _, level := range levels {
		if !validPiThinkingLevel(piEffortProviderLevel(level)) {
			return false
		}
	}
	return true
}

func piEffortRank(level string) int {
	return slices.Index(piThinkingLevels, canonicalPiEffortLevel(level))
}

// canonicalPiEfforts reduces a level list to the pi scale: valid levels
// only (with "none" normalized to "off"), deduplicated, in
// piThinkingLevels order. A nil input stays nil (unknown); a non-nil
// input stays non-nil even when every entry was discarded, so an
// explicit empty supported list remains the non-nil empty off-only set.
func canonicalPiEfforts(levels []string) []string {
	if levels == nil {
		return nil
	}
	seen := make(map[string]bool, len(levels))
	for _, level := range levels {
		level = piEffortProviderLevel(level)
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
		level = piEffortProviderLevel(level)
		if validPiThinkingLevel(level) {
			set[level] = true
		}
	}
	return set, true
}

// piEffortToken is one alphabetic token of an error message with its byte
// span, lowercased for level/filler comparisons.
type piEffortToken struct {
	lower      string
	start, end int
}

func piEffortTokens(message string) []piEffortToken {
	locs := piEffortTokenPattern.FindAllStringIndex(message, -1)
	tokens := make([]piEffortToken, 0, len(locs))
	for _, loc := range locs {
		tokens = append(tokens, piEffortToken{
			lower: strings.ToLower(message[loc[0]:loc[1]]),
			start: loc[0],
			end:   loc[1],
		})
	}
	return tokens
}

// piAnchorNegated reports whether the list anchor starting at token index
// startTok is negated ("is not supported: xhigh", "will not be supported",
// "isn't supported"). Such an anchor names the rejected value that
// follows, not a supported list, so it must never introduce a list.
func piAnchorNegated(tokens []piEffortToken, startTok int) bool {
	prev := func(d int) string {
		if startTok-d < 0 {
			return ""
		}
		return tokens[startTok-d].lower
	}
	negated := func(tok string) bool {
		switch tok {
		case "not", "never", "cannot", "isnt", "dont", "cant", "wont", "didnt", "doesnt", "arent", "wasnt", "werent":
			return true
		}
		return false
	}
	if negated(prev(1)) || prev(1) == "no" {
		return true
	}
	// n't spellings tokenize as two tokens ("isn", "t").
	if prev(1) == "t" && strings.HasSuffix(prev(2), "n") {
		return true
	}
	if prev(1) == "be" {
		if negated(prev(2)) {
			return true
		}
		if prev(2) == "t" && strings.HasSuffix(prev(3), "n") {
			return true
		}
	}
	return false
}

// parsePiSupportedList extracts the level run introduced by an explicit
// list anchor. The run is the contiguous token sequence after the anchor:
// filler words may precede the first level, "or"/"and" may join levels,
// and the first other word ends the run, so a rejected value echoed after
// the list ("expected low/high, got xhigh") is never absorbed into it.
// "none" in a list counts as "off". An explicit empty list ("[]") yields
// the non-nil empty off-only set.
//
// The message is tokenized once. Anchor positions and token positions are
// both consumed monotonically, and a failed anchor scan records the token
// index where its filler run broke: every later anchor whose following
// tokens lie inside that already-scanned filler run would break at the
// same token, so it is skipped in O(1). Total work stays linear even for
// adversarial messages repeating anchors over long filler runs.
func parsePiSupportedList(message string) ([]string, bool) {
	tokens := piEffortTokens(message)
	anchors := piEffortListAnchorPattern.FindAllStringIndex(message, -1)
	startPtr, endPtr := 0, 0
	deadUntil := -1
	for _, loc := range anchors {
		for startPtr < len(tokens) && tokens[startPtr].start < loc[0] {
			startPtr++
		}
		for endPtr < len(tokens) && tokens[endPtr].start < loc[1] {
			endPtr++
		}
		if piAnchorNegated(tokens, startPtr) {
			continue
		}
		if endPtr <= deadUntil {
			continue
		}
		// An explicit empty list between the anchor and the next token.
		gapEnd := len(message)
		if endPtr < len(tokens) {
			gapEnd = tokens[endPtr].start
		}
		if gap := message[loc[1]:gapEnd]; strings.Contains(gap, "[]") || strings.Contains(gap, "()") {
			return []string{}, true
		}
		seen := map[string]bool{}
		found := false
		started := false
		breakIdx := len(tokens)
		for i := endPtr; i < len(tokens); i++ {
			token := tokens[i].lower
			if validPiThinkingLevel(token) {
				seen[token] = true
				found = true
				started = true
				continue
			}
			if token == "none" {
				seen["off"] = true
				found = true
				started = true
				continue
			}
			if !started {
				switch token {
				case "the", "following", "values", "value", "are", "is", "be", "one", "of", "to", "a", "an", "in", "include", "includes", "included", "only", "level", "levels", "effort", "efforts", "thinking", "reasoning":
					continue
				}
				breakIdx = i
				break
			}
			if token == "or" || token == "and" {
				continue
			}
			breakIdx = i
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
		if breakIdx > deadUntil {
			deadUntil = breakIdx
		}
	}
	return nil, false
}

func piEffortIsLetter(b byte) bool {
	return b >= 'a' && b <= 'z'
}

// piCompletePhraseOccurrence reports whether phrase at byte offset i is a
// whole-capability rejection. A letter continuing the final word
// ("reasoningfoo") disqualifies it, and when fieldSuffix is set a
// following effort/config/level field name ("reasoning_effort",
// "thinking_config") makes it the field-plus-indicator case instead.
func piCompletePhraseOccurrence(msg string, i int, phrase string, fieldSuffix bool) bool {
	afterStart := i + len(phrase)
	if afterStart < len(msg) && piEffortIsLetter(msg[afterStart]) {
		return false
	}
	if !fieldSuffix {
		return true
	}
	after := strings.TrimLeft(msg[afterStart:], " \t\r\n._-")
	for _, suffix := range []string{"effort", "config", "level"} {
		if strings.HasPrefix(after, suffix) {
			return false
		}
	}
	return true
}

func piContainsCompletePhrase(msg, phrase string, fieldSuffix bool) bool {
	for start := 0; ; {
		i := strings.Index(msg[start:], phrase)
		if i < 0 {
			return false
		}
		i += start
		if piCompletePhraseOccurrence(msg, i, phrase, fieldSuffix) {
			return true
		}
		start = i + len(phrase)
	}
}

// containsPiCompletePhrase finds phrase as a standalone rejection of the
// whole capability. An occurrence that merely prefixes a field name
// ("unsupported reasoning_effort", "unsupported thinking_config") is the
// field-plus-indicator case, not the complete case, and must not be
// misread as an explicit "no reasoning at all" list.
func containsPiCompletePhrase(msg, phrase string) bool {
	return piContainsCompletePhrase(msg, phrase, true)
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
	// Whole-capability phrases count only when they name the capability
	// itself, not a field of it: "does not support reasoning_effort=xhigh"
	// and "does not support thinking_config" are field rejections (step
	// down one level, no list), never the off-only complete case. The
	// "unsupported parameter" form likewise requires a standalone
	// reasoning/thinking word, not reasoning inside a field token.
	complete := piContainsCompletePhrase(msg, "does not support reasoning", true) ||
		piContainsCompletePhrase(msg, "doesn't support reasoning", true) ||
		piContainsCompletePhrase(msg, "reasoning is not supported", false) ||
		piContainsCompletePhrase(msg, "reasoning not supported", false) ||
		containsPiCompletePhrase(msg, "unsupported reasoning") ||
		piContainsCompletePhrase(msg, "reasoning unsupported", false) ||
		piContainsCompletePhrase(msg, "does not support thinking", true) ||
		piContainsCompletePhrase(msg, "doesn't support thinking", true) ||
		containsPiCompletePhrase(msg, "unsupported thinking") ||
		(piContainsCompletePhrase(msg, "unsupported parameter", false) &&
			piEffortStandaloneCapabilityPattern.MatchString(msg))
	if !complete && !field {
		return nil, false
	}
	// A field-named rejection always needs a whole-word indicator; the
	// complete phrases carry their own indicator wording, so requiring
	// one in the field case does not lose any complete-only rejection.
	if field && !piEffortIndicatorPattern.MatchString(msg) {
		return nil, false
	}
	if list, ok := parsePiSupportedList(message); ok {
		return list, true
	}
	if complete && !field {
		return []string{}, true
	}
	return nil, true
}

// piFallbackEffort picks the level to retry after current was rejected.
// With an explicit supported list (non-nil, possibly empty or naming
// "none" for off) it chooses the nearest permitted level, ties favoring
// the lower, but never returns current itself; an empty list falls back
// to off. With no list (nil) it steps one level down. When available is
// non-nil it holds the SDK's selectable levels and every candidate must
// be in it; a nil available means unknown and imposes no constraint. An
// off current never falls back to anything. The bool reports whether the
// returned level differs from current.
func piFallbackEffort(current string, supported []string, available []string) (string, bool) {
	canonical := piEffortProviderLevel(current)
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
