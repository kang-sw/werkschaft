package wscompact

import "strings"

// hintBody returns a caller's compactor hint scrubbed (the session's own keys
// plus configured secrets) and framing-escaped, otherwise verbatim: never
// truncated, summarized or reworded. An empty or whitespace-only hint is "".
func hintBody(hint string, secrets ...string) string {
	if strings.TrimSpace(hint) == "" {
		return ""
	}
	return EscapeFramingCloseTags(Scrub(hint, secrets...))
}

// HintSection frames a compactor hint for a summarizer prompt. It sits outside
// the flattened delta, so no ladder pass trims it or counts it toward the
// delta's byte-mass share. An empty hint renders "".
func HintSection(hint string, secrets ...string) string {
	body := hintBody(hint, secrets...)
	if body == "" {
		return ""
	}
	return "<hint>\n" + body + "\n</hint>\n"
}
