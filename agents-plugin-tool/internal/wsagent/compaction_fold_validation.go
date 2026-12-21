package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// decodeFoldUpdate runs Tier 1 (unchanged extraction plus the strict token
// decoder). Only an extraction failure may enter Tier 2 escape repair; a
// candidate that is valid JSON but schema-invalid is never repaired. Tier 2
// output is re-validated by the same strict decoder without re-extraction.
func decodeFoldUpdate(raw, secret string) (*wscompact.LeadDraft, foldRepairTelemetry, error) {
	if len(raw) > wscompact.MaxLeadSummaryBytes {
		return nil, foldRepairTelemetry{}, rejectFold("oversized", "", 0)
	}
	if !utf8.ValidString(raw) {
		return nil, foldRepairTelemetry{}, rejectFold("invalid_utf8", "", 0)
	}
	candidate, err := extractJSONReply(raw)
	if err == nil {
		draft, derr := decodeFoldUpdateStrict(candidate, secret)
		if derr != nil {
			return nil, foldRepairTelemetry{}, derr
		}
		return draft, foldRepairTelemetry{}, nil
	}
	repaired, telemetry, rerr := repairFoldCandidate(raw)
	if rerr != nil {
		return nil, foldRepairTelemetry{}, rerr
	}
	draft, derr := decodeFoldUpdateStrict(repaired, secret)
	if derr != nil {
		return nil, foldRepairTelemetry{}, derr
	}
	return draft, telemetry, nil
}

// Decode a single object directly into a draft. Consume each exact schema key
// once, including null omissions, so a second value cannot hide a bad first one.
func decodeFoldUpdateStrict(candidate, secret string) (*wscompact.LeadDraft, error) {
	// The wire bytes themselves are bounded, even when the normalized
	// (trimmed/scrubbed) text would shrink back under the ceiling.
	if len(candidate) > wscompact.MaxLeadSummaryBytes {
		return nil, rejectFold("oversized", "", 0)
	}
	dec := json.NewDecoder(strings.NewReader(candidate))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, rejectFold("syntax_error", "", dec.InputOffset())
	}
	fields := wscompact.ProseFields()
	remaining := make(map[string]int, len(fields))
	canonical := make(map[string]bool, len(fields))
	for i, field := range fields {
		remaining[field.Key] = i
		canonical[field.Key] = true
	}
	draft := wscompact.NewLeadDraft()
	size := len("{}")
	currentField := ""
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, rejectFold("syntax_error", currentField, dec.InputOffset())
		}
		currentField = key
		i, known := remaining[key]
		if !known {
			if canonical[key] {
				return nil, rejectFold("duplicate_key", key, dec.InputOffset())
			}
			return nil, rejectFold("unknown_key", key, dec.InputOffset())
		}
		delete(remaining, key)
		value, err := dec.Token()
		if err != nil {
			return nil, rejectFold("syntax_error", key, dec.InputOffset())
		}
		if value == nil {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return nil, rejectFold("wrong_type", key, dec.InputOffset())
		}
		text = strings.TrimSpace(summaryField(text, secret))
		// Scrubbing and escaping can expand a reply. Charge its normalized
		// JSON size without creating a second encoded copy of large fields.
		if size > len("{}") {
			size++ // comma
		}
		size += len(key) + len(`"":""`) + wscompact.SummaryTextBytes(text)
		if size > wscompact.MaxLeadSummaryBytes {
			return nil, rejectFold("oversized", key, dec.InputOffset())
		}
		draft.Prose[i], draft.Has[i] = text, true
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, rejectFold("syntax_error", currentField, dec.InputOffset())
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, rejectFold("trailing_data", "", dec.InputOffset())
	}
	return draft, nil
}

// Keep the full transcript, pool and logging closure out of the per-request
// callback. A blocked transport can retain the request beyond the attempt.
type foldValidator struct {
	prior, resolved *wscompact.LeadSummary
	explicit        *wscompact.LeadDraft
	secret          string
	substantive     bool
}

func (v foldValidator) validate(ctx context.Context, raw string) (*wscompact.LeadSummary, string, foldRepairTelemetry, error) {
	if !v.substantive {
		summary, ok, class := classifyPooledSummary(ctx, raw, nil, nil, v.prior)
		if !ok {
			return nil, class, foldRepairTelemetry{}, errRejectedSummary
		}
		return mergePooledWorkerSummary(summary, v.explicit, v.resolved), class, foldRepairTelemetry{}, nil
	}

	update, telemetry, err := decodeFoldUpdate(raw, v.secret)
	if err != nil {
		return nil, EphemeralErrRejectedSummary, foldRepairTelemetry{}, err
	}
	// The prompt snapshot already contains scrubbed, escaped prior prose.
	// Compare both sides under the same worker constraints. A caller's own
	// changes, or a model rewrite the caller masks, cannot prove coverage.
	base := wscompact.ProseOnlyDraft(v.prior)
	before := mergePooledWorkerSummary(base.Summary(), v.explicit, v.resolved)
	after := mergePooledWorkerSummary(update.Overlay(base).Summary(), v.explicit, v.resolved)
	for i, text := range after.Prose {
		if update.Has[i] && text != "" && text != before.Prose[i] {
			return after, "succeeded", telemetry, nil
		}
	}
	reason, field := "empty_update", ""
	for i, text := range update.Prose {
		if update.Has[i] && text != "" {
			reason = "unchanged_echo"
			field = wscompact.ProseFields()[i].Key
			break
		}
	}
	return nil, EphemeralErrRejectedSummary, foldRepairTelemetry{}, rejectFold(reason, field, 0)
}

// The pool runs the validator synchronously before publishing success. Other
// SupervisorPools may just return raw text. Both paths consume the same result.
func (f summaryFold) validatedAttempt(ctx context.Context, prompt, retrySuffix string, prior *wscompact.LeadSummary, substantive bool, diag EphemeralFoldDiagnostics) (*wscompact.LeadSummary, string, error) {
	var summary *wscompact.LeadSummary
	var class string
	var usage *EphemeralCallUsage
	var validationErr error
	var repairs foldRepairTelemetry
	validator := foldValidator{
		prior: prior, resolved: f.Resolved, explicit: f.Explicit,
		secret: f.Input.Secret, substantive: substantive,
	}
	f.Request.fold = &diag
	f.Request.captureUsage = func(u *EphemeralCallUsage) { usage = u }
	f.Request.validateReply = func(raw string) error {
		summary, class, repairs, validationErr = validator.validate(ctx, raw)
		if validationErr != nil {
			return validationErr
		}
		if summary == nil {
			return errRejectedSummary
		}
		return nil
	}
	raw, err := f.attempt(ctx, prompt, retrySuffix)
	if err == nil && class == "" && ctx.Err() == nil {
		err = f.Request.validateReply(raw)
	}
	if failure := pooledSummaryErrorClass(ctx, err); failure != "" {
		summary, class = nil, failure
	}
	if f.Log != nil {
		f.Log("attempt", foldAttemptDetail(diag, class, usage, validationErr, repairs))
	}
	return summary, class, err
}

func summaryRejected(class string) bool {
	return class == EphemeralErrRejectedSummary || class == EphemeralErrInvalidJSON || class == EphemeralErrSchemaViolation
}

func foldAttemptDetail(d EphemeralFoldDiagnostics, class string, usage *EphemeralCallUsage, validationErr error, repairs foldRepairTelemetry) string {
	rejected := summaryRejected(class)
	switch {
	case rejected:
		d.Validation = "rejected"
	case class == "succeeded" || strings.HasPrefix(class, "pooled_salvaged"):
		d.Validation = "accepted"
	default:
		d.Validation = "failed"
	}
	detail := fmt.Sprintf("pass=%d attempt=%d observed_window=%d effective_window=%d source=%s fixed_bytes=%d delta_bytes=%d delta_budget=%d validation=%s rejected=%t class=%q",
		d.Pass, d.Attempt, d.ObservedWindow, d.EffectiveWindow, d.Source, d.FixedBytes, d.DeltaBytes, d.DeltaBudget, d.Validation, rejected, class)
	if usage != nil {
		if usage.ThoughtTokens != nil {
			detail += fmt.Sprintf(" thought_tokens=%d", *usage.ThoughtTokens)
		}
		if usage.VisibleOutputTokens != nil {
			detail += fmt.Sprintf(" visible_output_tokens=%d", *usage.VisibleOutputTokens)
		}
	}
	if rejected {
		if diagnostic := foldDiagnostic(validationErr); diagnostic != "" {
			detail += fmt.Sprintf(" diagnostic=%q", diagnostic)
		}
	} else if repairs.repaired && (class == "succeeded" || strings.HasPrefix(class, "pooled_salvaged")) {
		detail += " repaired=true"
		if repairs.unescapedQuote > 0 {
			detail += fmt.Sprintf(" unescaped_quote=%d", repairs.unescapedQuote)
		}
		if repairs.invalidBackslash > 0 {
			detail += fmt.Sprintf(" invalid_backslash=%d", repairs.invalidBackslash)
		}
		if repairs.rawNewline > 0 {
			detail += fmt.Sprintf(" raw_newline=%d", repairs.rawNewline)
		}
	}
	return detail
}
