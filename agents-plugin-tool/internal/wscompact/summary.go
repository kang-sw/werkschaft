package wscompact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ProseFieldBytes bounds mechanically extracted transcript/evidence snippets.
// It never caps caller-authored or model-generated compaction summaries,
// worker task instructions, or other authored continuity prose; those are
// carried whole below MaxLeadSummaryBytes.
const ProseFieldBytes = 2 << 10

// MaxSummaryBytes is only the audit structured-meta threshold used by
// EncodeCompactionSummaryMeta: larger summaries omit Meta["compaction_summary"]
// and carry over through the checkpoint text. It never bounds a summary reply
// or cuts summary prose.
const MaxSummaryBytes = 32 << 10

// MaxLeadSummaryBytes is only a memory-DoS ceiling for one summary argument or
// generated summary reply (Werk and pooled summarizers): a larger reply is
// rejected whole, never truncated. It is far above any legitimate carry-forward.
const MaxLeadSummaryBytes = 1 << 20

// ProseFields are the carry-forward fields, in checkpoint order.
func ProseFields() [7]struct{ Key, Heading string } {
	return [7]struct{ Key, Heading string }{
		{"user_preferences", "User preferences and style"},
		{"working_practices", "Agreed working practices"},
		{"unrecorded_decisions", "Decisions not yet recorded"},
		{"current_work", "Current work"},
		{"next_step", "Immediate next step"},
		{"mood_rapport", "Mood and rapport"},
		{"residual_details", "Residual details"},
	}
}

const maxRereads = 12

// LeadSummary holds validated carry-forward prose for the next checkpoint.
type LeadSummary struct {
	Prose []string
	Paths []string
}

// Empty reports whether s carries neither non-blank prose nor reread paths.
func (s *LeadSummary) Empty() bool {
	if s == nil {
		return true
	}
	if len(s.Paths) > 0 {
		return false
	}
	for _, text := range s.Prose {
		if strings.TrimSpace(text) != "" {
			return false
		}
	}
	return true
}

// Clone returns a deep copy of s with a full-length Prose slice, or nil when s
// is nil.
func (s *LeadSummary) Clone() *LeadSummary {
	if s == nil {
		return nil
	}
	out := &LeadSummary{Prose: make([]string, len(ProseFields()))}
	copy(out.Prose, s.Prose)
	if len(s.Paths) > 0 {
		out.Paths = append([]string(nil), s.Paths...)
	}
	return out
}

// LeadDraft is a leniently parsed lead_summary that remembers which fields the
// caller actually supplied, so a retry can overlay only what changed.
type LeadDraft struct {
	Prose     []string
	Has       []bool
	Paths     []string
	HasReread bool
}

// NewLeadDraft returns an empty draft with every field unset.
func NewLeadDraft() *LeadDraft {
	n := len(ProseFields())
	return &LeadDraft{Prose: make([]string, n), Has: make([]bool, n)}
}

// DraftFromSummary converts s into a LeadDraft whose non-blank prose fields
// and reread paths are marked present. A nil or empty summary returns an empty
// draft.
func DraftFromSummary(s *LeadSummary) *LeadDraft {
	out := NewLeadDraft()
	if s == nil {
		return out
	}
	for i := range out.Prose {
		if i < len(s.Prose) {
			if text := strings.TrimSpace(s.Prose[i]); text != "" {
				out.Prose[i] = text
				out.Has[i] = true
			}
		}
	}
	if len(s.Paths) > 0 {
		out.Paths = append([]string(nil), s.Paths...)
		out.HasReread = true
	}
	return out
}

// ProseOnlyDraft converts s into a LeadDraft carrying only its non-blank prose
// fields (dropping reread paths so single-shot delta merges never keep stale
// reread paths sticky).
func ProseOnlyDraft(s *LeadSummary) *LeadDraft {
	out := DraftFromSummary(s)
	out.Paths = nil
	out.HasReread = false
	return out
}

// SummarySnapshot is the T0 structured compaction summary shape persisted in
// wsaudit.Envelope.Meta[wsaudit.MetaCompactionSummary] and werk checkpoint
// records. Empty fields are omitted to keep JSONL records compact.
type SummarySnapshot struct {
	UserPreferences     string   `json:"user_preferences,omitempty"`
	WorkingPractices    string   `json:"working_practices,omitempty"`
	UnrecordedDecisions string   `json:"unrecorded_decisions,omitempty"`
	CurrentWork         string   `json:"current_work,omitempty"`
	NextStep            string   `json:"next_step,omitempty"`
	MoodRapport         string   `json:"mood_rapport,omitempty"`
	ResidualDetails     string   `json:"residual_details,omitempty"`
	Reread              []string `json:"reread,omitempty"`
}

// Empty reports whether snap carries neither prose nor reread paths.
func (snap *SummarySnapshot) Empty() bool {
	if snap == nil {
		return true
	}
	return snap.UserPreferences == "" &&
		snap.WorkingPractices == "" &&
		snap.UnrecordedDecisions == "" &&
		snap.CurrentWork == "" &&
		snap.NextStep == "" &&
		snap.MoodRapport == "" &&
		snap.ResidualDetails == "" &&
		len(snap.Reread) == 0
}

// Summary converts snap into a fresh LeadSummary, validating and bounding
// reread paths. Returns nil when snap is nil or empty.
func (snap *SummarySnapshot) Summary() *LeadSummary {
	if snap == nil {
		return nil
	}
	out := &LeadSummary{Prose: []string{
		strings.Clone(strings.TrimSpace(snap.UserPreferences)),
		strings.Clone(strings.TrimSpace(snap.WorkingPractices)),
		strings.Clone(strings.TrimSpace(snap.UnrecordedDecisions)),
		strings.Clone(strings.TrimSpace(snap.CurrentWork)),
		strings.Clone(strings.TrimSpace(snap.NextStep)),
		strings.Clone(strings.TrimSpace(snap.MoodRapport)),
		strings.Clone(strings.TrimSpace(snap.ResidualDetails)),
	}}
	out.Paths = sanitizeRereadPaths(snap.Reread)
	if out.Empty() {
		return nil
	}
	return out
}

// SnapshotFromSummary builds a scrubbed SummarySnapshot from s, or nil when s
// carries no non-blank prose or valid reread paths.
func SnapshotFromSummary(s *LeadSummary, secrets ...string) *SummarySnapshot {
	if s == nil {
		return nil
	}
	prose := make([]string, len(ProseFields()))
	for i := range prose {
		if i < len(s.Prose) {
			if text := strings.TrimSpace(Scrub(s.Prose[i], secrets...)); text != "" {
				prose[i] = strings.Clone(text)
			}
		}
	}
	var scrubbedPaths []string
	if len(s.Paths) > 0 {
		scrubbedPaths = make([]string, 0, len(s.Paths))
		for _, p := range s.Paths {
			scrubbedPaths = append(scrubbedPaths, Scrub(p, secrets...))
		}
	}
	snap := &SummarySnapshot{
		UserPreferences:     prose[0],
		WorkingPractices:    prose[1],
		UnrecordedDecisions: prose[2],
		CurrentWork:         prose[3],
		NextStep:            prose[4],
		MoodRapport:         prose[5],
		ResidualDetails:     prose[6],
		Reread:              sanitizeRereadPaths(scrubbedPaths),
	}
	if snap.Empty() {
		return nil
	}
	return snap
}

// EncodeCompactionSummaryMeta builds the bounded Meta["compaction_summary"] map
// for a KindCompaction envelope. It scrubs all strings and returns (nil, false)
// when the summary is empty or its JSON encoding exceeds MaxSummaryBytes so
// callers omit the Meta entry and rely on Envelope.Out fallback without
// triggering wsauditstore.boundMeta truncation of sibling Meta keys.
func EncodeCompactionSummaryMeta(s *LeadSummary, secrets ...string) (map[string]any, bool) {
	snap := SnapshotFromSummary(s, secrets...)
	if snap == nil {
		return nil, false
	}
	raw, err := encodeJSON(snap)
	if err != nil || len(raw) > MaxSummaryBytes {
		return nil, false
	}
	out := make(map[string]any, len(ProseFields())+1)
	fields := ProseFields()
	values := [...]string{
		snap.UserPreferences,
		snap.WorkingPractices,
		snap.UnrecordedDecisions,
		snap.CurrentWork,
		snap.NextStep,
		snap.MoodRapport,
		snap.ResidualDetails,
	}
	for i, field := range fields {
		if values[i] != "" {
			out[field.Key] = values[i]
		}
	}
	if len(snap.Reread) > 0 {
		out["reread"] = append([]string(nil), snap.Reread...)
	}
	return out, true
}

// DecodeCompactionSummaryMeta extracts a fresh LeadSummary from an immutable
// wsaudit Meta["compaction_summary"] value without mutating raw.
func DecodeCompactionSummaryMeta(raw any) (*LeadSummary, bool) {
	if raw == nil {
		return nil, false
	}
	switch v := raw.(type) {
	case *SummarySnapshot:
		s := v.Summary()
		return s, !s.Empty()
	case SummarySnapshot:
		s := v.Summary()
		return s, !s.Empty()
	case map[string]any:
		out := &LeadSummary{Prose: make([]string, len(ProseFields()))}
		for i, field := range ProseFields() {
			if str, ok := v[field.Key].(string); ok {
				if trimmed := strings.TrimSpace(str); trimmed != "" {
					out.Prose[i] = strings.Clone(trimmed)
				}
			}
		}
		switch paths := v["reread"].(type) {
		case []string:
			out.Paths = sanitizeRereadPaths(paths)
		case []any:
			rawPaths := make([]string, 0, len(paths))
			for _, item := range paths {
				if str, ok := item.(string); ok {
					rawPaths = append(rawPaths, str)
				}
			}
			out.Paths = sanitizeRereadPaths(rawPaths)
		}
		if out.Empty() {
			return nil, false
		}
		return out, true
	default:
		return nil, false
	}
}

var xmlAttrUnescaper = strings.NewReplacer(
	"&quot;", `"`,
	"&lt;", "<",
	"&gt;", ">",
	"&amp;", "&",
)

// ParseCheckpointSummary recovers carried prose (<lead-summary> or
// <worker-summary>) and <rereads> paths from a rendered checkpoint XML string
// (legacy Envelope.Out or oversized summaries omitted from Meta).
func ParseCheckpointSummary(xml string) *LeadSummary {
	if strings.TrimSpace(xml) == "" {
		return nil
	}
	out := &LeadSummary{Prose: make([]string, len(ProseFields()))}

	// Restrict summary extraction to before <exec-jobs> / <dialog> when present
	// so quoted tags inside dialog cannot spoof a summary block.
	proseSearch := xml
	if afterSession := strings.Index(proseSearch, "</session>"); afterSession >= 0 {
		proseSearch = proseSearch[afterSession+len("</session>"):]
	}
	for _, stop := range []string{"\n<children>", "\n<exec-jobs>", "\n<rereads>", "\n<dialog>"} {
		if idx := strings.Index(proseSearch, stop); idx >= 0 {
			proseSearch = proseSearch[:idx]
		}
	}
	for _, tag := range []string{"lead-summary", "worker-summary"} {
		openTag := "<" + tag + ">"
		closeTag := "</" + tag + ">"
		start := strings.Index(proseSearch, openTag)
		if start < 0 {
			continue
		}
		rest := proseSearch[start+len(openTag):]
		end := strings.Index(rest, closeTag)
		if end < 0 {
			continue
		}
		parseCheckpointProseBlock(rest[:end], out.Prose)
		break
	}

	// Restrict reread extraction to after </exec-jobs> when present (matching
	// BuildCheckpoint layout) so file paths inside dialog or prose cannot spoof
	// <rereads>.
	rereadSearch := xml
	if afterExec := strings.Index(rereadSearch, "</exec-jobs>"); afterExec >= 0 {
		rereadSearch = rereadSearch[afterExec+len("</exec-jobs>"):]
	}
	if start := strings.Index(rereadSearch, "<rereads>"); start >= 0 {
		rest := rereadSearch[start+len("<rereads>"):]
		if end := strings.Index(rest, "</rereads>"); end >= 0 {
			out.Paths = parseCheckpointRereadsBlock(rest[:end])
		}
	}

	if out.Empty() {
		return nil
	}
	return out
}

func parseCheckpointProseBlock(block string, prose []string) {
	fields := ProseFields()
	headingIndex := make(map[string]int, len(fields))
	for i, field := range fields {
		headingIndex[field.Heading] = i
	}
	lines := strings.Split(strings.ReplaceAll(block, "\r\n", "\n"), "\n")
	current := -1
	var buf []string
	flush := func() {
		if current >= 0 && current < len(prose) {
			if body := strings.TrimSpace(strings.Join(buf, "\n")); body != "" {
				prose[current] = strings.Clone(body)
			}
		}
		buf = nil
	}
	for _, line := range lines {
		if rest, ok := strings.CutPrefix(line, "### "); ok {
			if idx, matched := headingIndex[strings.TrimSpace(rest)]; matched {
				flush()
				current = idx
				continue
			}
		}
		if current >= 0 {
			buf = append(buf, line)
		}
	}
	flush()
}

func parseCheckpointRereadsBlock(block string) []string {
	block = strings.ReplaceAll(block, "\r\n", "\n")
	var rawPaths []string

	// Split inlined vs deferred subsections.
	inlinedSection := ""
	deferredSection := ""
	inlinedIdx := strings.Index(block, "## Required re-reads (inlined)")
	deferredIdx := strings.Index(block, "## Required re-reads (to read first)")
	if inlinedIdx >= 0 {
		start := inlinedIdx + len("## Required re-reads (inlined)")
		if deferredIdx > inlinedIdx {
			inlinedSection = block[start:deferredIdx]
		} else {
			inlinedSection = block[start:]
		}
	}
	if deferredIdx >= 0 {
		start := deferredIdx + len("## Required re-reads (to read first)")
		if inlinedIdx > deferredIdx {
			deferredSection = block[start:inlinedIdx]
		} else {
			deferredSection = block[start:]
		}
	}

	// Parse inlined <file path="...">...</file> entries by stepping over each
	// closed </file> body so file contents cannot spoof a <file path="..."> tag.
	for rest := inlinedSection; len(rest) > 0; {
		openIdx := strings.Index(rest, `<file path="`)
		if openIdx < 0 {
			break
		}
		afterOpen := rest[openIdx+len(`<file path="`):]
		closeAttr := strings.Index(afterOpen, `">`)
		if closeAttr < 0 {
			break
		}
		if nl := strings.IndexByte(afterOpen[:closeAttr], '\n'); nl >= 0 {
			rest = afterOpen[nl+1:]
			continue
		}
		rawPaths = append(rawPaths, xmlAttrUnescaper.Replace(afterOpen[:closeAttr]))
		body := afterOpen[closeAttr+len(`">`):]
		if endFile := strings.Index(body, "</file>"); endFile >= 0 {
			rest = body[endFile+len("</file>"):]
		} else {
			break
		}
	}

	// Parse deferred "- <path>" list lines.
	for _, line := range strings.Split(deferredSection, "\n") {
		if p, ok := strings.CutPrefix(line, "- "); ok {
			rawPaths = append(rawPaths, strings.TrimSpace(p))
		}
	}
	return sanitizeRereadPaths(rawPaths)
}

func sanitizeRereadPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(paths), maxRereads))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if !validRereadPath(p) || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, strings.Clone(p))
		if len(out) >= maxRereads {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Empty reports whether no field was supplied.
func (d *LeadDraft) Empty() bool {
	if d == nil {
		return true
	}
	if d.HasReread {
		return false
	}
	for _, has := range d.Has {
		if has {
			return false
		}
	}
	return true
}

// Overlay returns base with every field set in d replacing the base value; a
// field d explicitly set to "" replaces too. Neither input is modified.
func (d *LeadDraft) Overlay(base *LeadDraft) *LeadDraft {
	out := NewLeadDraft()
	if base != nil {
		copy(out.Prose, base.Prose)
		copy(out.Has, base.Has)
		out.Paths, out.HasReread = append([]string(nil), base.Paths...), base.HasReread
	}
	if d == nil {
		return out
	}
	for i := range out.Prose {
		if i < len(d.Has) && d.Has[i] {
			out.Prose[i], out.Has[i] = d.Prose[i], true
		}
	}
	if d.HasReread {
		out.Paths, out.HasReread = append([]string(nil), d.Paths...), true
	}
	return out
}

// Summary finalizes the draft; unset fields become empty strings.
func (d *LeadDraft) Summary() *LeadSummary {
	out := &LeadSummary{Prose: make([]string, len(ProseFields()))}
	if d == nil {
		return out
	}
	copy(out.Prose, d.Prose)
	out.Paths = append([]string(nil), d.Paths...)
	return out
}

// LeadSummarySchema is the optional compact tool argument seen at discovery.
// No field is required: the server fills omitted ones, so a retry may resend
// only what changed.
func LeadSummarySchema() map[string]any {
	properties := map[string]any{
		"reread": map[string]any{
			"type": "array", "maxItems": maxRereads, "items": map[string]any{"type": "string"},
			"description": "Worktree text files to inline. Single-shot on delta compactions; kept on zero-delta reuse unless set ([] clears).",
		},
	}
	for _, field := range ProseFields() {
		properties[field.Key] = map[string]any{"type": "string"}
	}
	return map[string]any{
		"type": "object", "properties": properties, "additionalProperties": false,
		"description": "Self-compaction summary: omit/null keeps prior carried fields, \"\" clears a field, non-empty updates it; reread paths.",
	}
}

func validRereadPath(path string) bool {
	return strings.TrimSpace(path) != "" && len(path) <= 1024 && !strings.ContainsAny(path, "\r\n\x00")
}

// ParseLeadSummaryDraft leniently parses a compact summary payload (exposed as
// `summary`, with legacy `lead_summary` accepted as a silent alias). Recoverable
// problems (missing or null fields, scalar values, bad or surplus reread paths,
// unknown keys) become warnings. A non-coercible field or a non-object value is
// an error, but the draft still carries every field that parsed so the caller
// can keep them for a retry; draft is nil only when raw is not an object.
func ParseLeadSummaryDraft(raw json.RawMessage) (draft *LeadDraft, warnings []string, err error) {
	if len(raw) > MaxLeadSummaryBytes {
		return nil, nil, fmt.Errorf("summary exceeds the %d byte safety ceiling", MaxLeadSummaryBytes)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, nil, errors.New("summary must be a JSON object")
	}
	draft = NewLeadDraft()
	var problems []string
	for i, field := range ProseFields() {
		value, present := fields[field.Key]
		delete(fields, field.Key)
		value = bytes.TrimSpace(value)
		if !present || string(value) == "null" {
			if present {
				warnings = append(warnings, "summary."+field.Key+" is null; ignored")
			}
			continue
		}
		var text string
		if json.Unmarshal(value, &text) == nil {
			draft.Prose[i], draft.Has[i] = strings.TrimSpace(text), true
			continue
		}
		var scalar json.Number
		var flag bool
		switch {
		case json.Unmarshal(value, &flag) == nil:
			draft.Prose[i], draft.Has[i] = fmt.Sprint(flag), true
		case json.Unmarshal(value, &scalar) == nil:
			draft.Prose[i], draft.Has[i] = scalar.String(), true
		default:
			problems = append(problems, "summary."+field.Key+" must be a string")
			continue
		}
		warnings = append(warnings, "summary."+field.Key+" was not a string; coerced to text")
	}
	if value, ok := fields["reread"]; ok {
		delete(fields, "reread")
		var items []any
		switch v := bytes.TrimSpace(value); {
		case string(v) == "null":
			warnings = append(warnings, "summary.reread is null; ignored")
		case json.Unmarshal(v, &items) != nil:
			problems = append(problems, "summary.reread must be an array of strings")
		default:
			draft.HasReread = true
			dropped := 0
			for _, item := range items {
				if path, ok := item.(string); ok && validRereadPath(path) {
					draft.Paths = append(draft.Paths, path)
				} else {
					dropped++
				}
			}
			if dropped > 0 {
				warnings = append(warnings, fmt.Sprintf("summary.reread dropped %d blank or invalid path(s)", dropped))
			}
			if len(draft.Paths) > maxRereads {
				warnings = append(warnings, fmt.Sprintf("summary.reread kept the first %d of %d paths", maxRereads, len(draft.Paths)))
				draft.Paths = draft.Paths[:maxRereads]
			}
		}
	}
	if len(fields) != 0 {
		unknown := make([]string, 0, len(fields))
		for key := range fields {
			unknown = append(unknown, key)
		}
		sort.Strings(unknown)
		warnings = append(warnings, "summary ignored unknown key(s): "+strings.Join(unknown, ", "))
	}
	if len(problems) > 0 {
		err = errors.New(strings.Join(problems, "; "))
	}
	return draft, warnings, err
}

// ParseLeadSummary parses lead_summary leniently into a finished summary,
// dropping the warnings; only a non-object or non-coercible field is refused.
func ParseLeadSummary(raw json.RawMessage) (*LeadSummary, error) {
	draft, _, err := ParseLeadSummaryDraft(raw)
	if err != nil {
		return nil, err
	}
	return draft.Summary(), nil
}
