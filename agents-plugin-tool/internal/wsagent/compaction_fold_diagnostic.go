package wsagent

import (
	"errors"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// One bounded diagnostic serves the audit error, attempt log and retry prompt.
// Keep even accidentally supplied model text out of all three channels.
const maxFoldDiagnosticBytes = 72

type foldRejection string

func (r foldRejection) Error() string { return EphemeralErrRejectedSummary + " " + string(r) }
func (r foldRejection) Unwrap() error { return errRejectedSummary }

// offset is a one-based byte position in the candidate, or zero if unknown.
func rejectFold(reason, field string, offset int64) error {
	switch reason {
	case "oversized", "invalid_utf8", "extraction_failed", "unterminated_string",
		"syntax_error", "unknown_key", "duplicate_key", "wrong_type", "trailing_data",
		"empty_update", "unchanged_echo":
	default:
		reason = "syntax_error"
	}
	detail := "reason=" + reason
	for _, f := range wscompact.ProseFields() {
		if f.Key == field {
			detail += " field=" + f.Key
			break
		}
	}
	if offset > 0 {
		detail += " byte=" + strconv.FormatInt(offset, 10)
	}
	return foldRejection(detail[:min(len(detail), maxFoldDiagnosticBytes)])
}

// Pool errors can contain arbitrary provider output. Only forward our own detail.
func foldDiagnostic(err error) string {
	var rejection foldRejection
	if errors.As(err, &rejection) {
		return string(rejection)
	}
	return ""
}

// foldRejectionNeedsKeys reports an unknown or duplicate key rejection. It
// reads only rejectFold's own fixed reason token, never the model's key.
func foldRejectionNeedsKeys(err error) bool {
	var rejection foldRejection
	if !errors.As(err, &rejection) {
		return false
	}
	reason, _, _ := strings.Cut(strings.TrimPrefix(string(rejection), "reason="), " ")
	return reason == "unknown_key" || reason == "duplicate_key"
}
