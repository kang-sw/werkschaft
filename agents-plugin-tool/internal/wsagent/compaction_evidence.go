package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

const compactionCaptureDrainBudget = 2 * time.Second

// compactionAuditReadBudget is the safety ceiling for one rotation's full
// current-window audit read. It mirrors the dashboard's per-request audit scan
// budget (wsdashboard auditSearchBudget); a window beyond it keeps the newest
// records and is marked partial evidence.
const compactionAuditReadBudget = 64 << 20

// compactionAuditReadTimeout is the full-window read's own time safety cap. The
// read runs off the actor under the rotation's context, so it is decoupled from
// compactionCaptureDrainBudget: only the byte ceiling above marks it partial.
const compactionAuditReadTimeout = 2 * time.Minute

// compactionAuditCapture is one current-window audit read: the leading prior
// cut and selected post-cut events, plus the derived tool evidence used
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
	return r.readCompactionAudit(ctx, session, compactionToolEvidenceLimits()).tools
}

func compactionToolEvidenceLimits() wsauditstore.WindowReadLimits {
	return wsauditstore.WindowReadLimits{
		Kinds: []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult}, MaxRecords: 512, MaxBytes: 4 << 20,
	}
}

// compactionRotationAudit reads only kinds that can contribute to a fold.
// FlattenSpan filters system subkinds and inner ws/do records after the
// store applies the byte budget. The prior cut is selected independently.
func (r *Runner) compactionRotationAudit(ctx context.Context, session string) compactionAuditCapture {
	return r.readCompactionAudit(ctx, session, wsauditstore.WindowReadLimits{
		Kinds: []wsaudit.Kind{
			wsaudit.KindUser, wsaudit.KindAssistantText, wsaudit.KindSystemReminder,
			wsaudit.KindToolCall, wsaudit.KindToolResult, wsaudit.KindCompaction, wsaudit.KindSystem,
		},
		MaxBytes: compactionAuditReadBudget,
	})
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
	// The store masked what was live when it wrote. An older row can hold a value
	// known only now, so mask again before any cut. The window is this read's own.
	live := wsredact.LiveLookup(r.LiveTokens)
	for i := range w.Events {
		ev := &w.Events[i]
		ev.In, ev.Out = live.Mask(ev.In), live.Mask(ev.Out)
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

// captureRotationEvidence is the actor half of rotation evidence, run before
// any replacement or cut: the same drain as captureCompactionEvidence under
// compactionCaptureDrainBudget, then only the bounded tool-evidence read the
// synchronous decisions need (delta detection, the deterministic fallback,
// failed tools) plus the prior cut it leads with. The full-window read the
// summarizer flattens runs off the actor (readRotationSpan). drainTimedOut
// carries the drain outcome to that read.
func (c *conv) captureRotationEvidence(session string) (audit compactionAuditCapture, drainTimedOut bool) {
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancel()
	drainErr := flushCompactionCapture(ctx, c.proc)
	// A fresh bounded read still obtains already persisted evidence on timeout.
	readCtx, cancelRead := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancelRead()
	audit = c.r.readCompactionAudit(readCtx, session, compactionToolEvidenceLimits())
	if drainErr != nil {
		audit.tools.Status, audit.tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
	}
	return audit, drainErr != nil
}

// rotationSpanCapture is what the actor fixes for the off-actor flatten: the
// session, the ring snapshot, the drain outcome and the capture boundary.
type rotationSpanCapture struct {
	session, secret string
	ring            []wslive.RingRecord
	drainTimedOut   bool
	bound           rotationAuditBound
}

// rotationAuditBound is the newest audit seq that belongs to this compaction;
// known is false when the actor could not establish it.
type rotationAuditBound struct {
	seq   uint64
	known bool
}

// captureRotationBound fixes the capture boundary on the actor, after
// retirement and before the summarizer starts: the newest retained audit seq
// (a one-record read of any kind). The off-actor read keeps only events at or
// below it, so it sees the span this compaction captured. A failed probe
// leaves the boundary unknown and the read unbounded by seq.
func (c *conv) captureRotationBound(session string) rotationAuditBound {
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancel()
	w, err := c.r.auditWindow().CurrentWindow(ctx, session, wsauditstore.WindowReadLimits{MaxRecords: 1})
	if err != nil || !w.Available {
		return rotationAuditBound{}
	}
	bound := rotationAuditBound{known: true}
	if w.Compaction != nil {
		bound.seq = w.Compaction.Seq
	}
	for _, ev := range w.Events {
		bound.seq = max(bound.seq, ev.Seq)
	}
	return bound
}

// readRotationSpan is the off-actor half of rotation evidence: one full-window
// audit read, bounded by compactionAuditReadBudget (partial when exceeded) and
// by the actor's capture boundary, flattened with the ring snapshot. ctx is the
// rotation's own (close, quit, interrupt), never the drain deadline.
func (r *Runner) readRotationSpan(ctx context.Context, sc rotationSpanCapture) *wscompact.FlatSpan {
	ctx, cancel := context.WithTimeout(ctx, compactionAuditReadTimeout)
	defer cancel()
	audit := r.compactionRotationAudit(ctx, sc.session)
	if sc.drainTimedOut {
		audit.tools.Status, audit.tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
	}
	if sc.bound.known && slices.ContainsFunc(audit.window.Events, func(ev wsaudit.Envelope) bool { return ev.Seq > sc.bound.seq }) {
		kept := make([]wsaudit.Envelope, 0, len(audit.window.Events))
		for _, ev := range audit.window.Events {
			if ev.Seq <= sc.bound.seq {
				kept = append(kept, ev)
			}
		}
		audit.window.Events = kept
	}
	return flattenRotationAudit(audit, sc.ring, sc.secret)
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

// flattenRotationAudit is the unclipped view every pooled summary pass reads:
// the prior cut, model-visible post-cut audit events and ring-only kinds.
func flattenRotationAudit(audit compactionAuditCapture, ring []wslive.RingRecord, secret string) *wscompact.FlatSpan {
	return wscompact.FlattenSpan(wscompact.FlattenInput{
		PriorCut: audit.window.Compaction, Audit: audit.window.Events, AuditOK: audit.ok,
		Ring: ring, Secrets: []string{secret}, Status: audit.tools.Status, Reason: audit.tools.Reason,
		StripMedia: true,
	})
}

// rotationFallbackTranscript is the bounded legacy transcript only the
// deterministic fallback reads. It is built where that fallback is prepared and
// never retained on the rotation input, so the summarizer's flat span is the
// only rendered copy that outlives the actor's capture.
func rotationFallbackTranscript(in externalRotationInput, tools wscompact.ToolEvidenceSet) *wscompact.Transcript {
	dialog := in.postCutDialog.Items
	if len(dialog) == 0 {
		dialog = in.dialog.Items
	}
	return wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: dialog, Tools: tools, Secrets: []string{in.rec.WSKey}})
}

// captureSummaryState runs on the actor, once. Rendering fold windows must
// never reread state or any other mutable actor-owned input.
func (c *conv) captureSummaryState(in *externalRotationInput) {
	if state := c.r.compactionSummaryWiring().State; state != nil {
		// Agenda/todo JSON is authored state: never byte-slice it into invalid JSON.
		in.summaryState = state(in.rec.WSKey)
	}
	// Held mail is restored state (D2): carried whole across every window.
	in.heldMail = formatHeldMailRestore(in.rec.Mail)
	in.rec.Mail = append([]string(nil), in.rec.Mail...)
}

func summaryWorkerTask(initial, latest, secret string) string {
	return "<worker-task>\n" + summaryField(initial+"\n"+latest, secret) + "\n</worker-task>"
}

// summaryPromptFields projects task, state and held mail together once so
// mail references keep the same survivor across all windows and retries.
func summaryPromptFields(in externalRotationInput) (task, state, held string) {
	task = summaryWorkerTask(in.initialPrompt, in.latestInstruction, in.rec.WSKey)
	state = "<session-state>\n" + summaryField(in.summaryState, in.rec.WSKey) + "\n</session-state>"
	sep := "\n\x00summary-field\x00\n"
	for strings.Contains(task+state, sep) {
		sep += "\x00"
	}
	_, before, held := (*wscompact.Transcript)(nil).StreamWithMail(0, task+sep+state, wscompact.Scrub(in.heldMail, in.rec.WSKey))
	fields := strings.Split(before, sep)
	return fields[0], fields[1], held
}

func externalFoldInput(in externalRotationInput) summaryFoldInput {
	task, state, held := summaryPromptFields(in)
	input := newSummaryFoldInput(in.span, in.span.FoldInput(), in.priorSummary, in.hint, in.rec.WSKey,
		summarySnapshotFields{Task: task, State: state, HeldMail: &held})
	if in.latestInstruction != "" {
		input.InitialTask = summaryWorkerTask(in.initialPrompt, "", in.rec.WSKey)
	}
	return input
}

// priorCompactionOutputBlock frames the prior cut's whole output, or "".
// A trailing fallback dialog is stripped first: escaping would leave its
// <dialog> opening raw for the summarizer to copy into summary prose.
func priorCompactionOutputBlock(span *wscompact.FlatSpan) string {
	prior := span.PriorOutput()
	if prior == "" {
		return ""
	}
	// Strip before escaping; escaping rewrites the </dialog> anchor.
	prior = wscompact.StripCheckpointDialog(prior)
	return fmt.Sprintf("<prior-compaction-output id=\"%s\">\n%s\n</prior-compaction-output>\n",
		wscompact.EscapeXMLAttr(span.PriorCutID()), wscompact.EscapeFramingCloseTags(prior))
}

// addCutLinkMeta records additive (T0) cut linkage: prev_cut_id names the
// preceding cut, summary_pass the completed window count. Preserve omitted_*
// for discarded folds and legacy cuts that recorded a trimmed range.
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

func scrubRotationProse(summary *wscompact.LeadSummary, live wsredact.LiveLookup) []string {
	prose := make([]string, len(summary.Prose))
	for i, text := range summary.Prose {
		prose[i] = wscompact.Scrub(live.Mask(text))
	}
	return prose
}

func rotationFallback(records []wslive.RingRecord, rec Record, tr *wscompact.Transcript, prior *wscompact.LeadDraft) (*wscompact.LeadSummary, bool) {
	fb := wscompact.BuildEvidenceFallbackSummary(records, rec.Root, tr, rec.WSKey)
	if rec.Lead {
		fb.Paths = nil
	}
	return wscompact.DraftFromSummary(fb).Overlay(prior).Summary(), len(fb.Paths) > 0
}

// buildRotationCheckpoint constructs the compaction checkpoint text together
// with the scrubbed prose and effective reread paths recorded on the cut.
func buildRotationCheckpoint(in externalRotationInput, live wsredact.LiveLookup, noExplicitLead bool, workerRotation int, omitLeadChildren bool) (checkpoint string, prose, effectivePaths []string) {
	prose = wscompact.WithCarryoverUnavailableNote(scrubRotationProse(in.summary, live), in.carryoverUnavailable)
	// <dialog> is only a safety net for the mechanical fallback (pool disabled
	// or incomplete fold). A complete fold sets summaryPass >= 1, and
	// zero-delta or explicit (req.lead) rotations carry authored/prior prose.
	dialog := ""
	if in.hasDelta && noExplicitLead && in.summaryPass == 0 {
		dialog = in.dialog.Dialog
	}
	notice := wscompact.OmittedNotice
	if in.summaryPass == 0 {
		notice = wscompact.FailedFoldNotice
	}
	rereads, effectivePaths := formatRotationRereads(in.rec.Root, in.rec.WSKey, in.summary.Paths, in.autoFallback)
	checkpoint = wscompact.BuildCheckpoint(wscompact.CheckpointInput{
		Lead:                in.rec.Lead,
		WorkerRotation:      workerRotation,
		WorkerRotationLimit: compactTurnRotationCap,
		Ticket:              in.ticket,
		Playbook:            in.dialog.Playbook,
		InitialPrompt:       in.initialPrompt,
		LatestInstruction:   in.latestInstruction,
		State:               in.state,
		OmitChildren:        in.rec.Lead && omitLeadChildren,
		LiveStateOnly:       true,
		Prose:               prose,
		Rereads:             rereads,
		Dialog:              dialog,
		OmittedNotice:       notice(in.omitted),
		Hint:                in.hint,
		Secrets:             []string{in.rec.WSKey},
		LiveTokens:          live,
	})
	return checkpoint, prose, wscompact.MaskAll(effectivePaths, live)
}
