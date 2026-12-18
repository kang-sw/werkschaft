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

// Decode a single object directly into a draft. Consume each exact schema key
// once, including null omissions, so a second value cannot hide a bad first one.
func decodeFoldUpdate(raw, secret string) *wscompact.LeadDraft {
	if len(raw) > wscompact.MaxLeadSummaryBytes || !utf8.ValidString(raw) {
		return nil
	}
	raw, err := extractJSONReply(raw)
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	fields := wscompact.ProseFields()
	remaining := make(map[string]int, len(fields))
	for i, field := range fields {
		remaining[field.Key] = i
	}
	draft := wscompact.NewLeadDraft()
	size := len("{}")
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil
		}
		i, known := remaining[key]
		if !known {
			return nil
		}
		delete(remaining, key)
		value, err := dec.Token()
		if err != nil {
			return nil
		}
		if value == nil {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return nil
		}
		text = strings.TrimSpace(summaryField(text, secret))
		// Scrubbing and escaping can expand a reply. Charge its normalized
		// JSON size without creating a second encoded copy of large fields.
		if size > len("{}") {
			size++ // comma
		}
		size += len(key) + len(`"":""`) + wscompact.SummaryTextBytes(text)
		if size > wscompact.MaxLeadSummaryBytes {
			return nil
		}
		draft.Prose[i], draft.Has[i] = text, true
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	return draft
}

// Keep the full transcript, pool and logging closure out of the per-request
// callback. A blocked transport can retain the request beyond the attempt.
type foldValidator struct {
	prior, resolved *wscompact.LeadSummary
	explicit        *wscompact.LeadDraft
	secret          string
	substantive     bool
}

func (v foldValidator) validate(ctx context.Context, raw string) (*wscompact.LeadSummary, string) {
	if !v.substantive {
		summary, ok, class := classifyPooledSummary(ctx, raw, nil, nil, v.prior)
		if !ok {
			return nil, class
		}
		return mergePooledWorkerSummary(summary, v.explicit, v.resolved), class
	}

	update := decodeFoldUpdate(raw, v.secret)
	if update == nil {
		return nil, EphemeralErrRejectedSummary
	}
	// The prompt snapshot already contains scrubbed, escaped prior prose.
	// Compare both sides under the same worker constraints. A caller's own
	// changes, or a model rewrite the caller masks, cannot prove coverage.
	base := wscompact.ProseOnlyDraft(v.prior)
	before := mergePooledWorkerSummary(base.Summary(), v.explicit, v.resolved)
	after := mergePooledWorkerSummary(update.Overlay(base).Summary(), v.explicit, v.resolved)
	for i, text := range after.Prose {
		if update.Has[i] && text != "" && text != before.Prose[i] {
			return after, "succeeded"
		}
	}
	return nil, EphemeralErrRejectedSummary
}

// The pool runs the validator synchronously before publishing success. Other
// SupervisorPools may just return raw text. Both paths consume the same result.
func (f summaryFold) validatedAttempt(ctx context.Context, prompt string, prior *wscompact.LeadSummary, substantive bool, diag EphemeralFoldDiagnostics) (*wscompact.LeadSummary, string, error) {
	var summary *wscompact.LeadSummary
	var class string
	var usage *EphemeralCallUsage
	validator := foldValidator{
		prior: prior, resolved: f.Resolved, explicit: f.Explicit,
		secret: f.Input.Secret, substantive: substantive,
	}
	f.Request.fold = &diag
	f.Request.captureUsage = func(u *EphemeralCallUsage) { usage = u }
	f.Request.validateReply = func(raw string) error {
		summary, class = validator.validate(ctx, raw)
		if summary == nil {
			return errRejectedSummary
		}
		return nil
	}
	raw, err := f.attempt(ctx, prompt)
	if err == nil && class == "" && ctx.Err() == nil {
		err = f.Request.validateReply(raw)
	}
	if failure := pooledSummaryErrorClass(ctx, err); failure != "" {
		summary, class = nil, failure
	}
	if f.Log != nil {
		f.Log("attempt", foldAttemptDetail(diag, class, usage))
	}
	return summary, class, err
}

func summaryRejected(class string) bool {
	return class == EphemeralErrRejectedSummary || class == EphemeralErrInvalidJSON || class == EphemeralErrSchemaViolation
}

func foldAttemptDetail(d EphemeralFoldDiagnostics, class string, usage *EphemeralCallUsage) string {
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
	return detail
}
