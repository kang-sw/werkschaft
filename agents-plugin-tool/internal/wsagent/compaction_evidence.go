package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
)

const compactionCaptureDrainBudget = 2 * time.Second

// compactionAuditReadBudget is the safety ceiling for one rotation's full
// current-window audit read. It mirrors the dashboard's per-request audit scan
// budget (wsdashboard auditSearchBudget); a window beyond it keeps the newest
// records and is marked partial evidence.
const compactionAuditReadBudget = 64 << 20

// compactionAuditCapture is one current-window audit read: the leading prior
// cut and post-cut events of every kind, plus the derived tool evidence used
// by the deterministic fallback and failed-tool checkpoint section.
type compactionAuditCapture struct {
	tools  wscompact.ToolEvidenceSet
	window wsauditstore.CompactionWindow
	ok     bool
}

// compactionToolEvidence reads only the newest audit window's tool records for
// recovery/handoff readers. CurrentWindow's writer barrier orders this read
// after every accepted sink append.
func (r *Runner) compactionToolEvidence(ctx context.Context, session string) wscompact.ToolEvidenceSet {
	return r.readCompactionAudit(ctx, session, wsauditstore.WindowReadLimits{
		Kinds: []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult}, MaxRecords: 512, MaxBytes: 4 << 20,
	}).tools
}

// compactionRotationAudit reads every post-cut kind for the unified flattener,
// bounded only by compactionAuditReadBudget.
func (r *Runner) compactionRotationAudit(ctx context.Context, session string) compactionAuditCapture {
	return r.readCompactionAudit(ctx, session, wsauditstore.WindowReadLimits{MaxBytes: compactionAuditReadBudget})
}

func (r *Runner) readCompactionAudit(ctx context.Context, session string, lim wsauditstore.WindowReadLimits) compactionAuditCapture {
	w, err := r.auditWindow().CurrentWindow(ctx, session, lim)
	set := wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable}
	switch {
	case errors.Is(err, ErrAuditUnavailable):
		set.Status, set.Reason = wscompact.EvidenceUnavailable, "audit-disabled"
	case err != nil:
		set.Status, set.Reason = wscompact.EvidenceUnavailable, "audit-read-failed"
	case !w.Available:
		set.Status, set.Reason = wscompact.EvidenceUnavailable, "audit-unavailable"
	case w.Truncated || w.Lost || w.HistoryUnknown || w.Archived:
		set.Status, set.Reason = wscompact.EvidencePartial, "audit-window-incomplete"
	}
	if err != nil || !w.Available {
		return compactionAuditCapture{tools: set}
	}
	for _, ev := range w.Events {
		if ev.Kind != wsaudit.KindToolCall && ev.Kind != wsaudit.KindToolResult {
			continue
		}
		body := ev.In
		if ev.Kind == wsaudit.KindToolResult {
			body = ev.Out
		}
		parent, _ := ev.Meta["parent_tool"].(string)
		set.Records = append(set.Records, wscompact.ToolEvidence{
			Kind: wscompact.ToolEvidenceKind(ev.Kind), ID: ev.ID, Seq: ev.Seq, At: ev.At,
			CallID: ev.CallID, ParentID: ev.ParentID, ParentTool: parent, Tool: ev.Subkind,
			Body: body, Failed: auditToolFailed(ev.Meta),
			Truncated: ev.Meta["truncated"] == true || ev.StoredTrunc != nil,
			Redacted:  len(ev.Redactions) > 0, Binary: ev.Meta["binary"] == true,
		})
	}
	return compactionAuditCapture{tools: set, window: w, ok: true}
}

// Capture adapters normalize these fields at production time: Claude is_error,
// Codex status/exit_code/error, ACP status, Werk failed, and ws/do inner ok.
// Normalize fields rather than switching on harness, since ws/do is shared.
func auditToolFailed(meta map[string]any) bool {
	if meta["is_error"] == true || meta["failed"] == true || meta["ok"] == false || meta["status"] == "failed" {
		return true
	}
	if v, ok := meta["error"]; ok && v != nil && fmt.Sprint(v) != "" && fmt.Sprint(v) != "null" {
		return true
	}
	if v, ok := meta["exit_code"]; ok {
		// Store replay uses float64; direct fixture/capture values may be ints or
		// json.Number. Decode the numeric value without mistaking a missing field.
		var raw strings.Builder
		encoder := json.NewEncoder(&raw)
		encoder.SetEscapeHTML(false)
		err := encoder.Encode(v)
		var n json.Number
		if err == nil && json.Unmarshal([]byte(raw.String()), &n) == nil {
			f, err := n.Float64()
			return err == nil && f != 0
		}
	}
	return false
}

// captureCompactionEvidence is called on the idle actor before reading its ring
// and before any replacement or cut. Failure is data, never a rotation error.
func (c *conv) captureCompactionEvidence(session string) wscompact.ToolEvidenceSet {
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancel()
	return c.compactionEvidenceAfterDrain(ctx, session)
}

func (c *conv) compactionEvidenceAfterDrain(ctx context.Context, session string) wscompact.ToolEvidenceSet {
	return c.auditAfterDrain(ctx, session, c.r.compactionToolEvidence)
}

// captureRotationEvidence is the rotation counterpart of
// captureCompactionEvidence: the same drain, then one full-window read.
func (c *conv) captureRotationEvidence(session string) compactionAuditCapture {
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancel()
	var out compactionAuditCapture
	out.tools = c.auditAfterDrain(ctx, session, func(ctx context.Context, session string) wscompact.ToolEvidenceSet {
		out = c.r.compactionRotationAudit(ctx, session)
		return out.tools
	})
	return out
}

func (c *conv) auditAfterDrain(ctx context.Context, session string, read func(context.Context, string) wscompact.ToolEvidenceSet) wscompact.ToolEvidenceSet {
	err := flushCompactionCapture(ctx, c.proc)
	// A fresh bounded read still obtains already persisted evidence on timeout.
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancel()
	set := read(ctx, session)
	if err != nil {
		set.Status, set.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
	}
	return set
}

func flushCompactionCapture(ctx context.Context, proc Process) error {
	if p, ok := proc.(interface{ flushAudit(context.Context) error }); ok {
		return p.flushAudit(ctx)
	}
	return nil // Processes without a capture pipeline have nothing accepted there.
}

// captureRotationTranscripts builds both rotation views from one capture: the
// bounded legacy transcript feeds only the deterministic fallback, while the
// unclipped flattened span feeds every pooled summary pass.
func captureRotationTranscripts(in *externalRotationInput, audit compactionAuditCapture, records []wslive.RingRecord) {
	tools := audit.tools
	secrets := []string{in.rec.WSKey}
	in.failedTools = tools.Records
	dialog := in.postCutDialog.Items
	if len(dialog) == 0 {
		dialog = in.dialog.Items
	}
	in.summaryTranscript = wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: dialog, Tools: tools, Secrets: secrets})
	in.span = wscompact.FlattenSpan(wscompact.FlattenInput{
		PriorCut: audit.window.Compaction, Audit: audit.window.Events, AuditOK: audit.ok,
		Ring: records, Secrets: secrets, Status: tools.Status, Reason: tools.Reason,
	})
}

// captureSummaryState runs on the actor, once. Re-rendering a shed prompt must
// never reread state or any other mutable actor-owned input.
func (c *conv) captureSummaryState(in *externalRotationInput) {
	if state := c.r.compactionSummaryWiring().State; state != nil {
		// Agenda/todo JSON is authored state: never byte-slice it into invalid JSON.
		in.summaryState = wscompact.Scrub(state(in.rec.WSKey), in.rec.WSKey)
	}
	// Held mail is restored state (D2): carried whole across every ladder pass.
	in.heldMail = formatHeldMailRestore(in.rec.Mail)
	in.rec.Mail = append([]string(nil), in.rec.Mail...)
}

// summaryPromptFields preserves the old task -> state -> held-mail projection
// order before encoding the separately typed fields. The transcript block is
// the prior cut's whole output followed by the pass's flattened delta share.
func summaryPromptFields(in externalRotationInput, share int) (task, state, transcript, held string, omitted *wscompact.OmittedRange) {
	task = "<worker-task>\n" + wscompact.EscapeFramingCloseTags(wscompact.Scrub(in.initialPrompt+"\n"+in.latestInstruction, in.rec.WSKey)) + "\n</worker-task>"
	state = "<session-state>\n" + wscompact.EscapeFramingCloseTags(in.summaryState) + "\n</session-state>"
	sep := "\n\x00summary-field\x00\n"
	for strings.Contains(task+state, sep) {
		sep += "\x00"
	}
	_, before, held := (*wscompact.Transcript)(nil).StreamWithMail(0, task+sep+state, in.heldMail)
	fields := strings.Split(before, sep)
	transcript, omitted = rotationSummaryStream(in.span, share)
	return fields[0], fields[1], transcript, held, omitted
}

// rotationSummaryStream renders one ladder pass's transcript block: the prior
// compaction output is never trimmed; the delta keeps its newest 1/share and
// announces the trimmed endpoints with the neutral omitted-range notice.
func rotationSummaryStream(span *wscompact.FlatSpan, share int) (string, *wscompact.OmittedRange) {
	stream, omitted := span.Render(share)
	var out strings.Builder
	out.WriteString(priorCompactionOutputBlock(span))
	if notice := wscompact.OmittedNotice(omitted); notice != "" {
		fmt.Fprintf(&out, "<omitted-range>\n%s\n</omitted-range>\n", notice)
	}
	out.WriteString(stream)
	return out.String(), omitted
}

// priorCompactionOutputBlock frames the prior cut's whole output, or "".
func priorCompactionOutputBlock(span *wscompact.FlatSpan) string {
	prior := span.PriorOutput()
	if prior == "" {
		return ""
	}
	return fmt.Sprintf("<prior-compaction-output id=\"%s\">\n%s\n</prior-compaction-output>\n",
		wscompact.EscapeFramingCloseTags(strings.ReplaceAll(span.PriorCutID(), `"`, "")), wscompact.EscapeFramingCloseTags(prior))
}

// addCutLinkMeta records additive (T0) cut linkage: prev_cut_id names the
// preceding cut, summary_pass the accepted ladder pass, and omitted_* the
// endpoint range a trimmed pass (2, 3 or 5) left out of the summarizer input.
func addCutLinkMeta(meta map[string]any, prevCutID string, pass int, omitted *wscompact.OmittedRange) {
	if prevCutID != "" {
		meta["prev_cut_id"] = prevCutID
	}
	if pass > 0 {
		meta["summary_pass"] = pass
	}
	if omitted == nil || omitted.Count <= 0 {
		return
	}
	meta["omitted_first_id"], meta["omitted_last_id"] = omitted.FirstID, omitted.LastID
	meta["omitted_first_source"], meta["omitted_last_source"] = omitted.FirstSource, omitted.LastSource
	if !omitted.FirstAt.IsZero() {
		meta["omitted_first_at"] = omitted.FirstAt.UTC().Format(time.RFC3339Nano)
	}
	if !omitted.LastAt.IsZero() {
		meta["omitted_last_at"] = omitted.LastAt.UTC().Format(time.RFC3339Nano)
	}
	meta["omitted_count"] = omitted.Count
}

func scrubRotationProse(summary *wscompact.LeadSummary) []string {
	prose := make([]string, len(summary.Prose))
	for i, text := range summary.Prose {
		prose[i] = wscompact.Scrub(text)
	}
	return prose
}

func rotationFallback(records []wslive.RingRecord, rec Record, tr *wscompact.Transcript, prior *wscompact.LeadDraft) (*wscompact.LeadSummary, int, bool) {
	fb := wscompact.BuildEvidenceFallbackSummary(records, rec.Root, tr, rec.WSKey)
	if rec.Lead {
		fb.Paths = nil
	}
	return wscompact.DraftFromSummary(fb).Overlay(prior).Summary(), wscompact.FallbackRereadBytes, len(fb.Paths) > 0
}

// rotationFailedTools excludes all tool bodies from explicit lead checkpoints.
func rotationFailedTools(req *compactRequest, in externalRotationInput) []wscompact.ToolEvidence {
	if req.lead != nil {
		return nil
	}
	return in.failedTools
}
