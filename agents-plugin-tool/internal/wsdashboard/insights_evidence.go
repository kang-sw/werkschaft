package wsdashboard

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsredact"
)

const (
	insightsEvidenceHeadBytes = insightsEvidenceQuoteRunes * utf8.UTFMax
	// Covers token minimum lengths and fixed rule suffixes beyond the head.
	insightsEvidenceLookaheadBytes = 1024
)

// wsredact's URL userinfo rule can look arbitrarily far ahead for '@'. An
// authority crossing our scan boundary must be masked even if '@' is outside
// the bounded input. Match the same slash/whitespace boundary as wsredact.
var insightsEvidenceOpenAuthority = regexp.MustCompile(`(?i)https?://[^/\s]*$`)

func insightsEvidenceRedactionInput(text string) (string, int) {
	limit := insightsEvidenceHeadBytes + insightsEvidenceLookaheadBytes
	if len(text) <= limit {
		return text, len(text)
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	head := insightsEvidenceHeadBytes
	for !utf8.RuneStart(text[head]) {
		head--
	}
	text = text[:limit]
	if insightsEvidenceOpenAuthority.MatchString(text) {
		// A synthetic terminator makes Secrets mask the entire unresolved
		// authority. It lies in lookahead and cannot enter the quote.
		text += "@"
	}
	return text, head
}

func insightsEvidenceQuote(text string) string {
	input, head := insightsEvidenceRedactionInput(strings.TrimSpace(text))
	redacted, matches := wsredact.Redact(input)
	// Redaction can collapse thousands of bytes to a few masks. Never pull
	// lookahead into the quote, where a cut token may be too short to match.
	redacted = redacted[:wsredact.MapOffset(matches, head)]
	n := 0
	for at := range redacted {
		if n == insightsEvidenceQuoteRunes {
			redacted = redacted[:at]
			break
		}
		n++
	}
	// A no-match redaction aliases input; do not retain the original ring body.
	return strings.Clone(redacted)
}
