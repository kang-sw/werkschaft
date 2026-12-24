package wscompact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wslive"
)

// FlatSource names where a flattened event came from.
const (
	FlatSourceAudit = "audit"
	FlatSourceRing  = "ring"
)

// FlatEvent is one chronologically ordered entry of the post-cut compaction delta.
type FlatEvent struct {
	Source string // FlatSourceAudit | FlatSourceRing
	ID     string // audit Envelope.ID, or ring RingRecord.Name
	Kind   string // audit kind or ring-only kind
	At     time.Time
	Text   string // rendered, scrubbed, framing-escaped record text (whole; never clipped)
}

// FlattenInput supplies the post-cut audit and ring sources for FlattenSpan.
type FlattenInput struct {
	PriorCut *wsaudit.Envelope   // leading KindCompaction envelope from CurrentWindow (nil = session start)
	Audit    []wsaudit.Envelope  // post-cut candidates, filtered for model visibility before rendering
	AuditOK  bool                // false when audit is disabled/unavailable
	Ring     []wslive.RingRecord // full ring records (flattener selects post-cut itself via the last RingCompact marker)
	Secrets  []string            // session WSKey + other configured secrets; Scrub applied to every text
	Status   EvidenceStatus      // availability marker carried into the rendered stream
	Reason   string
	// StripMedia replaces inline base64/data-URL media spans in record bodies
	// with "[binary/media omitted: ~N bytes]" markers. Only compaction callers
	// set it; the zero value keeps transcript.read rendering byte-identical.
	StripMedia bool
}

type flatSpanEvent struct {
	event  FlatEvent
	dialog bool
}

// FlatSpan holds an immutable, chronologically merged post-cut compaction delta.
// It is safe for concurrent Render calls after FlattenSpan returns.
type FlatSpan struct {
	priorCutID  string
	priorOutput string
	events      []flatSpanEvent
	totalBytes  int
	status      EvidenceStatus
	reason      string
}

// OmittedRange identifies a trimmed prefix or an entire unreconciled delta.
// It persists inside a checkpoint's cut_link.omitted with the snake_case keys
// its audit-meta twin uses (omitted_first_id, ...).
type OmittedRange struct {
	FirstID     string    `json:"first_id,omitempty"` // event ID (audit ID or ring entry name)
	LastID      string    `json:"last_id,omitempty"`
	FirstSource string    `json:"first_source,omitempty"` // FlatSourceAudit | FlatSourceRing
	LastSource  string    `json:"last_source,omitempty"`
	FirstAt     time.Time `json:"first_at"`
	LastAt      time.Time `json:"last_at"`
	Count       int       `json:"count,omitempty"`
}

// FlattenSpan merges model-visible post-cut audit events with ring-only kinds
// in chronological order (stable by At, then source order). It keeps outer tool
// calls and results whole and excludes inner ws/do previews and control traffic.
// When AuditOK is false it falls back to ALL post-cut ring kinds
// (user/reply/tools/turn/mail/wake/...) so the delta is never empty merely because audit is off.
// Ring kinds that duplicate captured audit kinds (tools, turn, compact, permission_denied) are
// dropped when AuditOK is true. Ring user/reply are dropped only if the audit capture policy
// stores user/assistant text; it does not today, so the ring stays the dialog's only source.
func FlattenSpan(in FlattenInput) *FlatSpan {
	status := in.Status
	if status != EvidenceAvailable && status != EvidencePartial && status != EvidenceUnavailable {
		status = EvidenceAvailable
	}
	reason, _ := transcriptClean(in.Reason, in.Secrets)

	var priorCutID, priorOutput string
	if in.PriorCut != nil {
		priorCutID = strings.Clone(Scrub(in.PriorCut.ID, in.Secrets...))
		priorOutput = strings.Clone(Scrub(in.PriorCut.Out, in.Secrets...))
	}

	ringStart := newestCompactCut(in.Ring) + 1
	ringSlice := in.Ring[ringStart:]

	capHint := len(ringSlice)
	if in.AuditOK {
		capHint += len(in.Audit)
	}
	events := make([]flatSpanEvent, 0, capHint)

	if in.AuditOK {
		for _, ev := range in.Audit {
			if !auditModelVisible(ev) {
				continue
			}
			events = append(events, flattenAuditEnvelope(ev, in.Secrets, in.StripMedia))
		}
	}

	for _, rec := range ringSlice {
		if in.AuditOK && isAuditDuplicatingRingKind(rec.Kind) {
			continue
		}
		events = append(events, flattenRingRecord(rec, in.Secrets, in.StripMedia))
	}

	slices.SortStableFunc(events, func(a, b flatSpanEvent) int {
		return a.event.At.Compare(b.event.At)
	})

	totalBytes := 0
	for _, ev := range events {
		totalBytes += len(ev.event.Text)
	}

	return &FlatSpan{
		priorCutID:  priorCutID,
		priorOutput: priorOutput,
		events:      events,
		totalBytes:  totalBytes,
		status:      status,
		reason:      reason,
	}
}

// PriorCutID returns the leading compaction cut's ID, or "" when none.
func (s *FlatSpan) PriorCutID() string {
	if s == nil {
		return ""
	}
	return s.priorCutID
}

// PriorOutput returns the scrubbed, unclipped prior compaction output, or "" when none.
func (s *FlatSpan) PriorOutput() string {
	if s == nil {
		return ""
	}
	return s.priorOutput
}

// Events returns a chronological copy of the flattened events.
func (s *FlatSpan) Events() []FlatEvent {
	if s == nil || len(s.events) == 0 {
		return nil
	}
	out := make([]FlatEvent, len(s.events))
	for i, item := range s.events {
		out[i] = item.event
	}
	return out
}

// Bytes returns the total flattened byte mass of Events (sum of len(Text)).
func (s *FlatSpan) Bytes() int {
	if s == nil {
		return 0
	}
	return s.totalBytes
}

// HasDelta reports whether the post-cut span contains at least one event.
func (s *FlatSpan) HasDelta() bool {
	return s != nil && len(s.events) > 0
}

// FullRange links every post-cut event when the entire fold chain is discarded.
// Only the endpoints are needed, even for a multi-window span.
func (s *FlatSpan) FullRange() *OmittedRange {
	if s == nil {
		return nil
	}
	return omittedRange(s.events)
}

func omittedRange(events []flatSpanEvent) *OmittedRange {
	if len(events) == 0 {
		return nil
	}
	first, last := events[0].event, events[len(events)-1].event
	return &OmittedRange{
		FirstID:     first.ID,
		LastID:      last.ID,
		FirstSource: first.Source,
		LastSource:  last.Source,
		FirstAt:     first.At,
		LastAt:      last.At,
		Count:       len(events),
	}
}

// Render keeps the NEWEST 1/share of the flattened byte mass (share ∈ {1,2,4}; others clamp to 1).
// Keep newest events (walking backwards) while cumulative bytes <= Bytes()/share; the single newest
// event is always kept whole even if it alone exceeds the share (no clipping). Returns the stream
// text (same xml-jsonl framing family as Transcript.Stream: XML dialog for user/assistant text,
// one-line JSON for tool/evidence/other records) and the omitted range (nil when nothing trimmed).
func (s *FlatSpan) Render(share int) (stream string, omitted *OmittedRange) {
	if s == nil {
		return "", nil
	}
	if share != 1 && share != 2 && share != 4 {
		share = 1
	}

	marker := s.evidenceMarker()
	if len(s.events) == 0 {
		return marker, nil
	}

	keptStart, keptBytes := 0, s.totalBytes
	if share > 1 {
		budget := s.totalBytes / share
		keptStart = len(s.events) - 1
		cum := len(s.events[keptStart].event.Text)
		for i := len(s.events) - 2; i >= 0; i-- {
			n := len(s.events[i].event.Text)
			if cum+n > budget {
				break
			}
			cum += n
			keptStart = i
		}
		keptBytes = cum
	}

	// Presize exactly: kept event bytes, one newline each, and one framing pair
	// per dialog run, so the builder never regrows.
	size := len(marker) + keptBytes + len(s.events) - keptStart
	for i, item := range s.events[keptStart:] {
		if item.dialog && (i == 0 || !s.events[keptStart+i-1].dialog) {
			size += len(dialogOpenTag) + len(dialogCloseTag) + 2
		}
	}
	var out strings.Builder
	out.Grow(size)
	out.WriteString(marker)

	omitted = omittedRange(s.events[:keptStart])

	inDialog := false
	for _, item := range s.events[keptStart:] {
		if item.dialog {
			if !inDialog {
				out.WriteString(dialogOpenTag + "\n")
				inDialog = true
			}
			out.WriteString(item.event.Text)
			out.WriteByte('\n')
			continue
		}
		if inDialog {
			out.WriteString(dialogCloseTag + "\n")
			inDialog = false
		}
		out.WriteString(item.event.Text)
		out.WriteByte('\n')
	}
	if inDialog {
		out.WriteString(dialogCloseTag + "\n")
	}
	return out.String(), omitted
}

// OmittedNotice renders the one-paragraph omitted-range notice used in both the summarizer prompt
// and the restored checkpoint; it names ws/transcript.read (by source and id) and
// ws/transcript.search as the way back to the omitted span. Returns "" for nil.
func OmittedNotice(r *OmittedRange) string {
	return omittedNotice(r, false)
}

// FailedFoldNotice points to retained history even when the deterministic
// fallback repeats some of the same events in its dialog or tool evidence.
func FailedFoldNotice(r *OmittedRange) string {
	return omittedNotice(r, true)
}

func omittedNotice(r *OmittedRange, failedFold bool) string {
	if r == nil || r.Count <= 0 {
		return ""
	}
	noun := "events"
	if r.Count == 1 {
		noun = "event"
	}
	firstID := nonEmptyOr(EscapeFramingCloseTags(r.FirstID), "(unknown)")
	lastID := nonEmptyOr(EscapeFramingCloseTags(r.LastID), "(unknown)")
	firstSrc := nonEmptyOr(EscapeFramingCloseTags(r.FirstSource), "unknown")
	lastSrc := nonEmptyOr(EscapeFramingCloseTags(r.LastSource), "unknown")
	firstAt := formatOmittedStamp(r.FirstAt)
	lastAt := formatOmittedStamp(r.LastAt)
	if failedFold {
		return fmt.Sprintf(
			"The summary failed to reconcile %d captured %s, from %s [%s] at %s through %s [%s] at %s. The fallback may cover only part of this span. Use ws/transcript.read with the source and ID of either endpoint or ws/transcript.search to find retained events.",
			r.Count, noun, firstID, firstSrc, firstAt, lastID, lastSrc, lastAt,
		)
	}
	return fmt.Sprintf(
		"%d earlier %s omitted from this view to fit context (first: %s [%s] at %s; last: %s [%s] at %s). Only the newer portion is shown; read the omitted span verbatim with ws/transcript.read (source and id of the first or last event above) or search it with ws/transcript.search.",
		r.Count, noun, firstID, firstSrc, firstAt, lastID, lastSrc, lastAt,
	)
}

func (s *FlatSpan) evidenceMarker() string {
	if s.status == EvidenceAvailable {
		return ""
	}
	data, err := encodeJSON(struct {
		Type   string         `json:"type"`
		Status EvidenceStatus `json:"status"`
		Reason string         `json:"reason,omitempty"`
	}{"evidence", s.status, s.reason})
	if err != nil {
		return ""
	}
	return string(data) + "\n"
}

func isAuditDuplicatingRingKind(kind string) bool {
	switch kind {
	case wslive.RingUser:
		return wsaudit.KindUser.InCaptureScope()
	case wslive.RingReply:
		return wsaudit.KindAssistantText.InCaptureScope()
	case wslive.RingTools,
		wslive.RingTurn,
		wslive.RingCompact,
		wslive.RingPermissionDenied:
		return true
	default:
		return false
	}
}

func flattenStamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339Nano)
}

func formatOmittedStamp(at time.Time) string {
	if at.IsZero() {
		return "unknown time"
	}
	return at.UTC().Format(time.RFC3339Nano)
}

func nonEmptyOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// transcriptCleanStrip cleans s and, when strip is set, replaces inline media
// spans in the cleaned text. The redacted flag reflects cleaning only.
func transcriptCleanStrip(s string, secrets []string, strip bool) (string, bool) {
	clean, red := transcriptClean(s, secrets)
	if strip {
		clean = stripTranscriptMedia(clean)
	}
	return clean, red
}

func cleanAttrValue(s string, secrets []string) string {
	clean := Scrub(s, secrets...)
	return strings.ToValidUTF8(clean, "")
}

func renderXMLMessage(role string, at time.Time, subkind string, truncated bool, body string, secrets []string, strip bool) string {
	cleanBody, _ := transcriptCleanStrip(body, secrets, strip)
	var attrs strings.Builder
	appendAttr(&attrs, "role", role)
	if stamp := flattenStamp(at); stamp != "" {
		appendAttr(&attrs, "timestamp", stamp)
	}
	if subkind != "" {
		appendAttr(&attrs, "subkind", cleanAttrValue(subkind, secrets))
	}
	if truncated {
		attrs.WriteString(` truncated="true"`)
	}
	return "<message" + attrs.String() + ">\n" + cleanBody + "\n</message>"
}

type flatAuditJSON struct {
	Type       string         `json:"type"`
	ID         string         `json:"id,omitempty"`
	Seq        uint64         `json:"seq,omitempty"`
	At         string         `json:"at,omitempty"`
	Subkind    string         `json:"subkind,omitempty"`
	Turn       string         `json:"turn,omitempty"`
	CallID     string         `json:"call_id,omitempty"`
	ParentID   string         `json:"parent_id,omitempty"`
	ParentTool string         `json:"parent_tool,omitempty"`
	AgentID    string         `json:"agent_id,omitempty"`
	Tool       string         `json:"tool,omitempty"`
	Args       string         `json:"args,omitempty"`
	Status     string         `json:"status,omitempty"`
	Body       string         `json:"body,omitempty"`
	BodyBytes  int            `json:"body_bytes,omitempty"`
	In         string         `json:"in,omitempty"`
	Out        string         `json:"out,omitempty"`
	Raw        string         `json:"raw,omitempty"`
	Truncated  bool           `json:"truncated,omitempty"`
	Redacted   bool           `json:"redacted,omitempty"`
	Meta       map[string]any `json:"meta,omitempty"`
}

// auditModelVisible selects evidence for pooled compaction. ModelSeen tracks
// the compaction cut, so it cannot distinguish wire traffic from context.
func auditModelVisible(ev wsaudit.Envelope) bool {
	if parent, _ := ev.Meta["parent_tool"].(string); parent == "do" || strings.HasPrefix(ev.ID, "do/") {
		return false
	}
	switch ev.Kind {
	case wsaudit.KindUser, wsaudit.KindAssistantText, wsaudit.KindSystemReminder,
		wsaudit.KindToolCall, wsaudit.KindToolResult, wsaudit.KindCompaction:
		return true
	case wsaudit.KindSystem:
		switch ev.Subkind {
		case "compact_summary", "synthetic_user", "local_command":
			return true
		}
	}
	return false
}

// RenderAuditText renders one whole, scrubbed transcript record regardless
// of whether it contributes to pooled compaction.
func RenderAuditText(ev wsaudit.Envelope, secrets []string) string {
	return flattenAuditEnvelope(ev, secrets, false).event.Text
}

func flattenAuditEnvelope(ev wsaudit.Envelope, secrets []string, strip bool) flatSpanEvent {
	base := FlatEvent{
		Source: FlatSourceAudit,
		ID:     ev.ID,
		Kind:   string(ev.Kind),
		At:     ev.At,
	}

	switch ev.Kind {
	case wsaudit.KindUser:
		body := ev.Out
		if body == "" {
			body = ev.In
		}
		base.Text = renderXMLMessage("user", ev.At, ev.Subkind, ev.StoredTrunc != nil || ev.Meta["truncated"] == true, body, secrets, strip)
		return flatSpanEvent{event: base, dialog: true}

	case wsaudit.KindAssistantText:
		body := ev.Out
		if body == "" {
			body = ev.In
		}
		base.Text = renderXMLMessage("assistant", ev.At, ev.Subkind, ev.StoredTrunc != nil || ev.Meta["truncated"] == true, body, secrets, strip)
		return flatSpanEvent{event: base, dialog: true}

	case wsaudit.KindToolCall:
		cleanID, redID := transcriptClean(ev.ID, secrets)
		cleanTool, redTool := transcriptClean(ev.Subkind, secrets)
		cleanCallID, redCall := transcriptClean(ev.CallID, secrets)
		cleanParentID, redPID := transcriptClean(ev.ParentID, secrets)
		parentTool, _ := ev.Meta["parent_tool"].(string)
		cleanParentTool, redPT := transcriptClean(parentTool, secrets)
		cleanArgs, redArgs := transcriptCleanStrip(ev.In, secrets, strip)
		rec := flatAuditJSON{
			Type:       string(ev.Kind),
			ID:         cleanID,
			Seq:        ev.Seq,
			At:         flattenStamp(ev.At),
			CallID:     cleanCallID,
			ParentID:   cleanParentID,
			ParentTool: cleanParentTool,
			Tool:       cleanTool,
			Args:       cleanArgs,
			Truncated:  ev.Meta["truncated"] == true || ev.StoredTrunc != nil,
			Redacted:   len(ev.Redactions) > 0 || redID || redTool || redCall || redPID || redPT || redArgs,
		}
		base.Text = mustEncodeJSONLine(rec)
		return flatSpanEvent{event: base}

	case wsaudit.KindToolResult:
		cleanID, redID := transcriptClean(ev.ID, secrets)
		cleanTool, redTool := transcriptClean(ev.Subkind, secrets)
		cleanCallID, redCall := transcriptClean(ev.CallID, secrets)
		cleanParentID, redPID := transcriptClean(ev.ParentID, secrets)
		parentTool, _ := ev.Meta["parent_tool"].(string)
		cleanParentTool, redPT := transcriptClean(parentTool, secrets)
		cleanBody, redBody := transcriptCleanStrip(ev.Out, secrets, strip)
		status := "ok"
		if auditMetaFailed(ev.Meta) {
			status = "failed"
		}
		rec := flatAuditJSON{
			Type:       string(ev.Kind),
			ID:         cleanID,
			Seq:        ev.Seq,
			At:         flattenStamp(ev.At),
			CallID:     cleanCallID,
			ParentID:   cleanParentID,
			ParentTool: cleanParentTool,
			Tool:       cleanTool,
			Status:     status,
			Body:       cleanBody,
			BodyBytes:  len(ev.Out),
			Truncated:  ev.Meta["truncated"] == true || ev.StoredTrunc != nil,
			Redacted:   len(ev.Redactions) > 0 || redID || redTool || redCall || redPID || redPT || redBody,
		}
		base.Text = mustEncodeJSONLine(rec)
		return flatSpanEvent{event: base}

	default:
		cleanID, redID := transcriptClean(ev.ID, secrets)
		cleanSubkind, redSub := transcriptClean(ev.Subkind, secrets)
		cleanTurn, redTurn := transcriptClean(ev.Turn, secrets)
		cleanCallID, redCall := transcriptClean(ev.CallID, secrets)
		cleanParentID, redPID := transcriptClean(ev.ParentID, secrets)
		cleanAgentID, redAID := transcriptClean(ev.AgentID, secrets)
		cleanIn, redIn := transcriptCleanStrip(ev.In, secrets, strip)
		cleanOut, redOut := transcriptCleanStrip(ev.Out, secrets, strip)
		cleanRaw, redRaw := transcriptCleanStrip(ev.Raw, secrets, strip)
		cleanMeta, redMeta := cleanMetaMap(ev.Meta, secrets, 0, strip)
		rec := flatAuditJSON{
			Type:      string(ev.Kind),
			ID:        cleanID,
			Seq:       ev.Seq,
			At:        flattenStamp(ev.At),
			Subkind:   cleanSubkind,
			Turn:      cleanTurn,
			CallID:    cleanCallID,
			ParentID:  cleanParentID,
			AgentID:   cleanAgentID,
			In:        cleanIn,
			Out:       cleanOut,
			Raw:       cleanRaw,
			Truncated: ev.Meta["truncated"] == true || ev.StoredTrunc != nil,
			Redacted:  len(ev.Redactions) > 0 || redID || redSub || redTurn || redCall || redPID || redAID || redIn || redOut || redRaw || redMeta,
			Meta:      cleanMeta,
		}
		base.Text = mustEncodeJSONLine(rec)
		return flatSpanEvent{event: base}
	}
}

type flatRingJSON struct {
	Type             string                   `json:"type"`
	Source           string                   `json:"source"`
	ID               string                   `json:"id,omitempty"`
	At               string                   `json:"at,omitempty"`
	Origin           string                   `json:"origin,omitempty"`
	Caption          string                   `json:"caption,omitempty"`
	Text             string                   `json:"text,omitempty"`
	Truncated        bool                     `json:"truncated,omitempty"`
	Done             int                      `json:"done,omitempty"`
	Failed           int                      `json:"failed,omitempty"`
	DurationMs       int64                    `json:"duration_ms,omitempty"`
	AddedTokens      int64                    `json:"added_tokens,omitempty"`
	Reason           string                   `json:"reason,omitempty"`
	Trigger          string                   `json:"trigger,omitempty"`
	CompactFailed    bool                     `json:"compact_failed,omitempty"`
	Tools            *wslive.ToolSummary      `json:"tools,omitempty"`
	Card             *wslive.CardRef          `json:"card,omitempty"`
	UI               *wslive.UICommand        `json:"ui,omitempty"`
	Notice           *wslive.Notice           `json:"notice,omitempty"`
	PermissionDenial *wslive.PermissionDenial `json:"permission_denial,omitempty"`
}

func flattenRingRecord(rec wslive.RingRecord, secrets []string, strip bool) flatSpanEvent {
	base := FlatEvent{
		Source: FlatSourceRing,
		ID:     rec.Name,
		Kind:   rec.Kind,
		At:     rec.At,
	}
	e := rec.RingEntry

	switch e.Kind {
	case wslive.RingUser:
		base.Text = renderXMLMessage("user", rec.At, "", e.Truncated, e.Text, secrets, strip)
		return flatSpanEvent{event: base, dialog: true}

	case wslive.RingReply:
		base.Text = renderXMLMessage("assistant", rec.At, "", e.Truncated, e.Text, secrets, strip)
		return flatSpanEvent{event: base, dialog: true}

	case wslive.RingMail:
		var attrs strings.Builder
		appendAttr(&attrs, "history-key", cleanAttrValue(e.HistoryKey, secrets))
		appendAttr(&attrs, "direction", cleanAttrValue(e.Direction, secrets))
		appendAttr(&attrs, "peer", cleanAttrValue(e.Peer, secrets))
		appendAttr(&attrs, "title", cleanAttrValue(e.Title, secrets))
		if stamp := flattenStamp(rec.At); stamp != "" {
			appendAttr(&attrs, "timestamp", stamp)
		}
		if e.Truncated {
			attrs.WriteString(` truncated="true"`)
		}
		if e.Text == "" {
			base.Text = "<mail" + attrs.String() + "/>"
		} else {
			cleanBody, _ := transcriptCleanStrip(e.Text, secrets, strip)
			base.Text = "<mail" + attrs.String() + ">\n" + cleanBody + "\n</mail>"
		}
		return flatSpanEvent{event: base, dialog: true}

	case wslive.RingWake:
		var attrs strings.Builder
		appendAttr(&attrs, "cause", cleanAttrValue(e.Cause, secrets))
		appendAttr(&attrs, "source", cleanAttrValue(e.Source, secrets))
		appendAttr(&attrs, "caption", cleanAttrValue(e.Caption, secrets))
		if stamp := flattenStamp(rec.At); stamp != "" {
			appendAttr(&attrs, "timestamp", stamp)
		}
		if e.Truncated {
			attrs.WriteString(` truncated="true"`)
		}
		if e.Text == "" {
			base.Text = "<wake" + attrs.String() + "/>"
		} else {
			cleanBody, _ := transcriptCleanStrip(e.Text, secrets, strip)
			base.Text = "<wake" + attrs.String() + ">\n" + cleanBody + "\n</wake>"
		}
		return flatSpanEvent{event: base, dialog: true}

	case wslive.RingCommand:
		var attrs strings.Builder
		appendAttr(&attrs, "cmd", cleanAttrValue(e.Command, secrets))
		if stamp := flattenStamp(rec.At); stamp != "" {
			appendAttr(&attrs, "timestamp", stamp)
		}
		if e.Truncated {
			attrs.WriteString(` truncated="true"`)
		}
		if e.Text == "" {
			base.Text = "<command" + attrs.String() + "/>"
		} else {
			cleanBody, _ := transcriptCleanStrip(e.Text, secrets, strip)
			base.Text = "<command" + attrs.String() + ">\n" + cleanBody + "\n</command>"
		}
		return flatSpanEvent{event: base, dialog: true}

	default:
		cleanID, _ := transcriptClean(rec.Name, secrets)
		cleanOrigin, _ := transcriptClean(e.Origin, secrets)
		cleanCaption, _ := transcriptClean(e.Caption, secrets)
		cleanText, _ := transcriptCleanStrip(e.Text, secrets, strip)
		cleanReason, _ := transcriptClean(e.Reason, secrets)
		cleanTrigger, _ := transcriptClean(e.Trigger, secrets)
		recJSON := flatRingJSON{
			Type:             e.Kind,
			Source:           FlatSourceRing,
			ID:               cleanID,
			At:               flattenStamp(rec.At),
			Origin:           cleanOrigin,
			Caption:          cleanCaption,
			Text:             cleanText,
			Truncated:        e.Truncated,
			Done:             e.Done,
			Failed:           e.Failed,
			DurationMs:       e.DurationMs,
			AddedTokens:      e.AddedTokens,
			Reason:           cleanReason,
			Trigger:          cleanTrigger,
			CompactFailed:    e.CompactFailed,
			Tools:            cleanToolSummary(e.Tools, secrets, strip),
			Card:             cleanCardRef(e.Card, secrets),
			UI:               cleanUICommand(e.UI, secrets),
			Notice:           cleanNotice(e.Notice, secrets, strip),
			PermissionDenial: cleanPermissionDenial(e.PermissionDenial, secrets, strip),
		}
		base.Text = mustEncodeJSONLine(recJSON)
		return flatSpanEvent{event: base}
	}
}

func cleanToolSummary(ts *wslive.ToolSummary, secrets []string, strip bool) *wslive.ToolSummary {
	if ts == nil {
		return nil
	}
	out := *ts
	if len(ts.Tools) > 0 {
		out.Tools = make([]wslive.ToolTally, len(ts.Tools))
		for i, t := range ts.Tools {
			t.Name, _ = transcriptClean(t.Name, secrets)
			out.Tools[i] = t
		}
	}
	if len(ts.Batches) > 0 {
		out.Batches = make([]wslive.ToolBatch, len(ts.Batches))
		for i, b := range ts.Batches {
			if len(b.Names) > 0 {
				names := make([]string, len(b.Names))
				for j, n := range b.Names {
					names[j], _ = transcriptClean(n, secrets)
				}
				b.Names = names
			}
			if len(b.Tools) > 0 {
				tools := make([]wslive.ToolTally, len(b.Tools))
				for j, t := range b.Tools {
					t.Name, _ = transcriptClean(t.Name, secrets)
					tools[j] = t
				}
				b.Tools = tools
			}
			if len(b.CallArgs) > 0 {
				calls := make([]wslive.ToolCallArgs, len(b.CallArgs))
				for j, c := range b.CallArgs {
					c.ParentID, _ = transcriptClean(c.ParentID, secrets)
					c.Name, _ = transcriptClean(c.Name, secrets)
					c.ArgsPreview, _ = transcriptCleanStrip(c.ArgsPreview, secrets, strip)
					c.ID, _ = transcriptClean(c.ID, secrets)
					calls[j] = c
				}
				b.CallArgs = calls
			}
			out.Batches[i] = b
		}
	}
	return &out
}

func cleanCardRef(c *wslive.CardRef, secrets []string) *wslive.CardRef {
	if c == nil {
		return nil
	}
	out := *c
	out.Store, _ = transcriptClean(c.Store, secrets)
	out.Alias, _ = transcriptClean(c.Alias, secrets)
	out.Title, _ = transcriptClean(c.Title, secrets)
	return &out
}

func cleanUICommand(u *wslive.UICommand, secrets []string) *wslive.UICommand {
	if u == nil {
		return nil
	}
	out := *u
	out.Op, _ = transcriptClean(u.Op, secrets)
	out.Arg, _ = transcriptClean(u.Arg, secrets)
	out.Comment, _ = transcriptClean(u.Comment, secrets)
	return &out
}

func cleanNotice(n *wslive.Notice, secrets []string, strip bool) *wslive.Notice {
	if n == nil {
		return nil
	}
	out := *n
	out.Kind, _ = transcriptClean(n.Kind, secrets)
	out.Text, _ = transcriptCleanStrip(n.Text, secrets, strip)
	return &out
}

func cleanPermissionDenial(p *wslive.PermissionDenial, secrets []string, strip bool) *wslive.PermissionDenial {
	if p == nil {
		return nil
	}
	out := *p
	out.Tool, _ = transcriptClean(p.Tool, secrets)
	out.ToolUseID, _ = transcriptClean(p.ToolUseID, secrets)
	out.Command, _ = transcriptClean(p.Command, secrets)
	out.ReasonType, _ = transcriptClean(p.ReasonType, secrets)
	out.Reason, _ = transcriptCleanStrip(p.Reason, secrets, strip)
	out.Message, _ = transcriptCleanStrip(p.Message, secrets, strip)
	out.ChildID, _ = transcriptClean(p.ChildID, secrets)
	out.ChildLabel, _ = transcriptClean(p.ChildLabel, secrets)
	return &out
}

func cleanMetaMap(m map[string]any, secrets []string, depth int, strip bool) (map[string]any, bool) {
	if len(m) == 0 || depth > 32 {
		return nil, false
	}
	out := make(map[string]any, len(m))
	redacted := false
	for k, v := range m {
		ck, rk := transcriptClean(k, secrets)
		cv, rv := cleanMetaValue(v, secrets, depth+1, strip)
		out[ck] = cv
		redacted = redacted || rk || rv
	}
	return out, redacted
}

func cleanMetaValue(v any, secrets []string, depth int, strip bool) (any, bool) {
	if depth > 32 || v == nil {
		return v, false
	}
	switch x := v.(type) {
	case string:
		return transcriptCleanStrip(x, secrets, strip)
	case []string:
		out := make([]string, len(x))
		red := false
		for i, item := range x {
			var r bool
			out[i], r = transcriptCleanStrip(item, secrets, strip)
			red = red || r
		}
		return out, red
	case []any:
		out := make([]any, len(x))
		red := false
		for i, item := range x {
			var r bool
			out[i], r = cleanMetaValue(item, secrets, depth+1, strip)
			red = red || r
		}
		return out, red
	case map[string]string:
		out := make(map[string]string, len(x))
		red := false
		for k, val := range x {
			ck, rk := transcriptClean(k, secrets)
			cv, rv := transcriptCleanStrip(val, secrets, strip)
			out[ck] = cv
			red = red || rk || rv
		}
		return out, red
	case map[string]any:
		return cleanMetaMap(x, secrets, depth+1, strip)
	default:
		return v, false
	}
}

func auditMetaFailed(meta map[string]any) bool {
	if len(meta) == 0 {
		return false
	}
	if meta["is_error"] == true || meta["failed"] == true || meta["ok"] == false || meta["status"] == "failed" {
		return true
	}
	if v, ok := meta["error"]; ok && v != nil && fmt.Sprint(v) != "" && fmt.Sprint(v) != "null" {
		return true
	}
	if v, ok := meta["exit_code"]; ok {
		var raw bytes.Buffer
		e := json.NewEncoder(&raw)
		e.SetEscapeHTML(false)
		var n json.Number
		if e.Encode(v) == nil && json.Unmarshal(raw.Bytes(), &n) == nil {
			f, err := n.Float64()
			return err == nil && f != 0
		}
	}
	return false
}

func mustEncodeJSONLine(v any) string {
	data, err := encodeJSON(v)
	if err != nil {
		return "{}"
	}
	return string(data)
}
