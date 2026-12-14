package wscompact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ProseFieldBytes bounds mechanically extracted transcript/evidence snippets.
// It never caps caller-authored or model-generated compaction summaries,
// worker task instructions, or other authored continuity prose; those are
// carried whole below MaxLeadSummaryBytes.
const ProseFieldBytes = 2 << 10

// MaxSummaryMetaBytes is only the audit structured-meta threshold used by
// EncodeCompactionSummaryMeta: a summary whose Meta["compaction_summary"]
// value encodes (with encoding/json's default HTML escaping, exactly as the
// audit store sizes metadata) above it omits the key and carries over through
// the checkpoint text (ParseCheckpointSummary). It never bounds a summary
// reply or cuts summary prose.
//
// The value is the audit store's 64 KiB record metadata bound
// (wsauditstore.MetadataBound) minus 16 KiB of headroom for everything else
// that bound counts on a compaction record: the envelope's fixed fields and
// stored_trunc marker (well under 1 KiB), the sibling Meta keys compaction
// writers set (checkpoint_id, mode, trigger, pre_tokens, trigger_path,
// from_backend, to_backend, turn_rotations; well under 1 KiB) and per-span
// body redaction entries (about 70 bytes each). Within that headroom the
// store's metadata bounding drops neither this key nor a sibling; a wsauditstore
// test pins the relation, since wscompact does not import the store.
const MaxSummaryMetaBytes = 48 << 10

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
// when the summary is empty or the map's json.Marshal encoding (the size the
// audit store's metadata bound counts) exceeds MaxSummaryMetaBytes, so callers
// omit the Meta entry and rely on the Envelope.Out fallback without
// triggering wsauditstore.boundMeta truncation of sibling Meta keys.
func EncodeCompactionSummaryMeta(s *LeadSummary, secrets ...string) (map[string]any, bool) {
	snap := SnapshotFromSummary(s, secrets...)
	if snap == nil {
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
	if raw, err := json.Marshal(out); err != nil || len(raw) > MaxSummaryMetaBytes {
		return nil, false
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

// summaryTags are the carried-prose framing elements, lead first.
var summaryTags = [...]string{"lead-summary", "worker-summary"}

// ParseCheckpointSummary recovers carried prose (<lead-summary> or
// <worker-summary>) and <rereads> paths from a rendered checkpoint XML string
// (legacy Envelope.Out or oversized summaries omitted from Meta). Every field
// round-trips the rendered (scrubbed, close-tag-escaped) prose whole.
func ParseCheckpointSummary(xml string) *LeadSummary {
	if strings.TrimSpace(xml) == "" {
		return nil
	}
	out := &LeadSummary{Prose: make([]string, len(ProseFields()))}

	if block, ok := checkpointSummaryBlock(xml); ok {
		parseCheckpointProseBlock(block, out.Prose)
	}

	if block, ok := structuralRereadsBlock(xml); ok {
		out.Paths = parseCheckpointRereadsBlock(block)
	}

	if out.Empty() {
		return nil
	}
	return out
}

// structuralRereadsBlock returns the body of the checkpoint's own <rereads>
// block. BuildCheckpoint escapes every framing close tag in untrusted text, so
// the last </rereads> is structural. Its opener is the last <rereads> ahead of
// it that directly follows (whitespace aside) an unescaped framing close tag
// other than </file> or </rereads>: every structural section rendered before
// <rereads> ends with such a tag, while an opener quoted in prose, the task,
// the hint, or a legacy inlined file body follows other text.
func structuralRereadsBlock(xml string) (string, bool) {
	end := strings.LastIndex(xml, "</rereads>")
	if end < 0 {
		return "", false
	}
	head := xml[:end]
	for limit := len(head); ; {
		start := strings.LastIndex(head[:limit], "<rereads>")
		if start < 0 {
			return "", false
		}
		if followsSectionClose(head[:start]) {
			return head[start+len("<rereads>"):], true
		}
		limit = start
	}
}

// followsSectionClose reports whether prefix, trailing whitespace trimmed, ends
// with an unescaped framing close tag that can precede <rereads>.
func followsSectionClose(prefix string) bool {
	prefix = strings.TrimRight(prefix, " \t\r\n")
	// Framing close tags are short; bound the suffix match to the tail.
	if len(prefix) > 128 {
		prefix = prefix[len(prefix)-128:]
	}
	m := framingCloseSuffixRE.FindStringSubmatch(prefix)
	if m == nil {
		return false
	}
	switch strings.ToLower(m[1]) {
	case "file", "rereads":
		return false
	}
	return true
}

// checkpointSummaryBlock returns the body of the structural summary element.
// BuildCheckpoint escapes framing close tags in every untrusted payload, so the
// first </session>, </task> and </lead-summary> or </worker-summary> are
// structural. The summary must open right after </session> and the optional
// <task> section; opening tags quoted inside the task or the summary are
// therefore never anchors, and nothing inside the summary block cuts it.
// Text without </session> predates session framing and keeps the legacy
// search.
func checkpointSummaryBlock(xml string) (string, bool) {
	_, rest, framed := strings.Cut(xml, "</session>")
	if !framed {
		return legacyCheckpointSummaryBlock(xml)
	}
	rest = strings.TrimLeft(rest, " \t\r\n")
	if task, ok := strings.CutPrefix(rest, "<task>"); ok {
		_, after, closed := strings.Cut(task, "</task>")
		if !closed {
			return "", false
		}
		rest = strings.TrimLeft(after, " \t\r\n")
	}
	for _, tag := range summaryTags {
		if body, ok := strings.CutPrefix(rest, "<"+tag+">"); ok {
			block, _, closed := strings.Cut(body, "</"+tag+">")
			return block, closed
		}
	}
	return "", false
}

// legacyCheckpointSummaryBlock searches text without session framing for a
// summary element ahead of the later checkpoint sections.
func legacyCheckpointSummaryBlock(xml string) (string, bool) {
	for _, stop := range []string{"\n<children>", "\n<exec-jobs>", "\n<rereads>", "\n<dialog>"} {
		if idx := strings.Index(xml, stop); idx >= 0 {
			xml = xml[:idx]
		}
	}
	for _, tag := range summaryTags {
		_, rest, found := strings.Cut(xml, "<"+tag+">")
		if !found {
			continue
		}
		if block, _, closed := strings.Cut(rest, "</"+tag+">"); closed {
			return block, true
		}
	}
	return "", false
}

// escapedHeadingNames are the checkpoint heading names a prose body line must
// not reproduce: the carried-prose fields and the worker task subsections.
var escapedHeadingNames = func() map[string]bool {
	names := map[string]bool{"Original prompt": true, "Latest instruction": true}
	for _, field := range ProseFields() {
		names[field.Heading] = true
	}
	return names
}()

// headingLine reports whether line reads as "### <name>" for a checkpoint
// heading name after any leading backslashes, returning the trimmed name and
// the backslash count.
func headingLine(line string) (name string, backslashes int, ok bool) {
	trimmed := strings.TrimLeft(line, `\`)
	rest, found := strings.CutPrefix(trimmed, "### ")
	if !found {
		return "", 0, false
	}
	name = strings.TrimSpace(rest)
	if !escapedHeadingNames[name] {
		return "", 0, false
	}
	return name, len(line) - len(trimmed), true
}

// escapeProseHeadingLines prefixes one backslash to each body line that reads
// as a checkpoint heading ("### Current work", optionally already
// backslash-escaped), so a body line can never start a field when the
// checkpoint is parsed back; parseCheckpointProseBlock removes it again.
// Every other line is unchanged.
func escapeProseHeadingLines(body string) string {
	if !strings.Contains(body, "### ") {
		return body
	}
	lines := strings.Split(body, "\n")
	changed := false
	for i, line := range lines {
		if _, _, ok := headingLine(line); ok {
			lines[i] = `\` + line
			changed = true
		}
	}
	if !changed {
		return body
	}
	return strings.Join(lines, "\n")
}

func parseCheckpointProseBlock(block string, prose []string) {
	fields := ProseFields()
	headingIndex := make(map[string]int, len(fields))
	for i, field := range fields {
		headingIndex[field.Heading] = i
	}
	lines := strings.Split(block, "\n")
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
		if name, backslashes, ok := headingLine(line); ok {
			if backslashes > 0 {
				line = line[1:] // escaped body line, see escapeProseHeadingLines
			} else if idx, matched := headingIndex[name]; matched {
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

var (
	// framingCloseSuffixRE matches a framing close tag ending the text.
	framingCloseSuffixRE = regexp.MustCompile(`(?:` + framingCloseTagRE.String() + `)\z`)
	// rereadIndexSuffixRE matches the line-count suffix of one index entry.
	rereadIndexSuffixRE = regexp.MustCompile(` \((?:1 line|>?[0-9]+ lines)\)$`)
	// rereadIndexMoreRE matches the index's trailing overflow line.
	rereadIndexMoreRE = regexp.MustCompile(`^\(\+[0-9]+ more paths\)$`)
)

func parseCheckpointRereadsBlock(block string) []string {
	block = strings.ReplaceAll(block, "\r\n", "\n")
	// FormatRereadIndex emits its heading first and alone; legacy headings are
	// not searched inside an index block.
	if index, ok := strings.CutPrefix(strings.TrimLeft(block, " \t\n"), rereadIndexHeading+"\n"); ok {
		return parseRereadIndex(index)
	}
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

// parseRereadIndex extracts bare paths from "- <path> (<N> lines)" entries,
// stripping only the final line-count suffix and skipping the overflow line.
func parseRereadIndex(section string) []string {
	var rawPaths []string
	for _, line := range strings.Split(section, "\n") {
		p, ok := strings.CutPrefix(line, "- ")
		if !ok || rereadIndexMoreRE.MatchString(p) {
			continue
		}
		if loc := rereadIndexSuffixRE.FindStringIndex(p); loc != nil {
			p = p[:loc[0]]
		}
		rawPaths = append(rawPaths, strings.TrimSpace(p))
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
			"description": "Worktree text files the resumed session should re-read itself; the checkpoint lists each path with its line count, never its contents. Single-shot on delta compactions; kept on zero-delta reuse unless set ([] clears).",
		},
	}
	for _, field := range ProseFields() {
		properties[field.Key] = map[string]any{"type": "string"}
	}
	return map[string]any{
		"type": "object", "properties": properties, "additionalProperties": false,
		"description": "Self-compaction summary: omit/null keeps prior carried fields, \"\" clears a field, non-empty updates it; reread lists files to re-read.",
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
