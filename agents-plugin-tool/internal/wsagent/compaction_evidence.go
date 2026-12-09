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

// compactionToolEvidence reads only the newest audit window. CurrentWindow's
// writer barrier orders this read after every accepted sink append.
func (r *Runner) compactionToolEvidence(ctx context.Context, session string) wscompact.ToolEvidenceSet {
	w, err := r.auditWindow().CurrentWindow(ctx, session, wsauditstore.WindowReadLimits{
		Kinds: []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult}, MaxRecords: 512, MaxBytes: 4 << 20,
	})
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
		return set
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
	return set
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
	err := flushCompactionCapture(ctx, c.proc)
	// A fresh bounded read still obtains already persisted evidence on timeout.
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancel()
	set := c.r.compactionToolEvidence(ctx, session)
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

func captureRotationTranscripts(in *externalRotationInput, tools wscompact.ToolEvidenceSet) {
	secrets := []string{in.rec.WSKey}
	in.failedTools = tools.Records
	dialog := in.postCutDialog.Items
	if len(dialog) == 0 {
		dialog = in.dialog.Items
	}
	in.summaryTranscript = wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: dialog, Tools: tools, Secrets: secrets})
}

// captureSummaryState runs on the actor, once. Re-rendering a shed prompt must
// never reread state or any other mutable actor-owned input.
func (c *conv) captureSummaryState(in *externalRotationInput) {
	if state := c.r.compactionSummaryWiring().State; state != nil {
		in.summaryState = wscompact.BoundedText(wscompact.Scrub(state(in.rec.WSKey), in.rec.WSKey), 16<<10)
	}
	in.heldMail = wscompact.BoundedText(formatHeldMailRestore(in.rec.Mail), wscompact.DialogBytes)
	in.rec.Mail = append([]string(nil), in.rec.Mail...)
}

// summaryPromptFields preserves the old task -> state -> dialog -> held-mail
// projection order before encoding the separately typed fields.
func summaryPromptFields(in externalRotationInput, percent int) (task, state, transcript, held string) {
	task = "<worker-task>\n" + wscompact.EscapeFramingCloseTags(wscompact.BoundedText(wscompact.Scrub(in.initialPrompt+"\n"+in.latestInstruction, in.rec.WSKey), wscompact.WorkerTaskBytes)) + "\n</worker-task>"
	state = "<session-state>\n" + wscompact.EscapeFramingCloseTags(in.summaryState) + "\n</session-state>"
	sep := "\n\x00summary-field\x00\n"
	for strings.Contains(task+state, sep) {
		sep += "\x00"
	}
	transcript, before, held := in.summaryTranscript.StreamWithMail(percent, task+sep+state, in.heldMail)
	fields := strings.Split(before, sep)
	return fields[0], fields[1], transcript, held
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
