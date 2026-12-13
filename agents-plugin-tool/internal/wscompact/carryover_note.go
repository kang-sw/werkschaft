package wscompact

import "strings"

// CarryoverUnavailableNote is the one-line note a checkpoint carries, as the
// leading line of its residual details, when the prior checkpoint's carried
// summary could not be recovered because the audit store kept that checkpoint
// only as head and tail under its body cap.
//
// The note is transient: loaders strip it from a prior summary
// (DropCarryoverUnavailableNote), so the resumed session and its summarizer
// see it for one compaction and it never becomes sticky carried prose.
const CarryoverUnavailableNote = "carryover unavailable: prior checkpoint exceeded the audit body cap"

// CarryoverUnavailableSummary is the prior summary a loader returns instead of
// an empty or partial one when carryover is unavailable: only the note, in
// residual details.
func CarryoverUnavailableSummary() *LeadSummary {
	out := &LeadSummary{Prose: make([]string, len(ProseFields()))}
	out.Prose[len(out.Prose)-1] = CarryoverUnavailableNote
	return out
}

// HasCarryoverUnavailableNote reports whether s's residual details lead with
// the carryover-unavailable note.
func HasCarryoverUnavailableNote(s *LeadSummary) bool {
	if s == nil || len(s.Prose) < len(ProseFields()) {
		return false
	}
	_, ok := cutCarryoverNote(s.Prose[len(ProseFields())-1])
	return ok
}

// WithCarryoverUnavailableNote returns prose with the note as the leading line
// of residual details when unavailable is set and it is not already there.
// prose itself is never modified.
func WithCarryoverUnavailableNote(prose []string, unavailable bool) []string {
	n := len(ProseFields())
	if !unavailable || (len(prose) >= n && hasCarryoverNote(prose[n-1])) {
		return prose
	}
	out := make([]string, max(len(prose), n))
	copy(out, prose)
	if residual := strings.TrimSpace(out[n-1]); residual != "" {
		out[n-1] = CarryoverUnavailableNote + "\n\n" + residual
	} else {
		out[n-1] = CarryoverUnavailableNote
	}
	return out
}

// DropCarryoverUnavailableNote returns s without a leading carryover note in
// its residual details (a copy when one was removed), or nil when nothing else
// remains.
func DropCarryoverUnavailableNote(s *LeadSummary) *LeadSummary {
	if !HasCarryoverUnavailableNote(s) {
		return s
	}
	out := s.Clone()
	last := len(ProseFields()) - 1
	out.Prose[last], _ = cutCarryoverNote(out.Prose[last])
	if out.Empty() {
		return nil
	}
	return out
}

func hasCarryoverNote(text string) bool {
	_, ok := cutCarryoverNote(text)
	return ok
}

// cutCarryoverNote removes the note when it is text's whole first line,
// returning the trimmed rest.
func cutCarryoverNote(text string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), CarryoverUnavailableNote)
	if !ok || (rest != "" && rest[0] != '\n' && rest[0] != '\r') {
		return text, false
	}
	return strings.TrimSpace(rest), true
}
