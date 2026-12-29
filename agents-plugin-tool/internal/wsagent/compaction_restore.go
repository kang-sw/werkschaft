package wsagent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// compactionRestoreNote returns the compact-note form of a checkpoint
// body: a lazy compaction-restore marker prefix when a RestoreBundle
// provider exists (renderPendingNote resolves it to a fresh bundle,
// catalog included, at send time), or the bare body when none does
// (the no-bundle fallback delivers the prose as-is). Any marker
// already on the body is normalized away first so the prose appears
// exactly once.
func (c *conv) compactionRestoreNote(body string) string {
	body = strings.TrimSpace(strings.TrimPrefix(body, compactionRestoreMarker))
	if c.r == nil || c.r.opts.RestoreBundle == nil {
		return body
	}
	return compactionRestoreMarker + body
}

// armRestoreID gives a new compaction handoff its restore identity. A rotation
// only stages it in memory: the rotation's own checked record write, which
// always follows, commits or rolls it back.
func (c *conv) armRestoreID() {
	id := newReportID()
	if c.compactRotated {
		c.mu.Lock()
		c.rec.PendingRestoreID = id
		c.mu.Unlock()
		return
	}
	_ = c.update(func(rec *Record) { rec.PendingRestoreID = id })
}

// clearRestoreID ends the handoff once a send carrying its restore succeeded.
func (c *conv) clearRestoreID() {
	if c.record().PendingRestoreID != "" {
		_ = c.update(func(rec *Record) { rec.PendingRestoreID = "" })
	}
}

// PendingCompactionRestoreID returns the restore identity of the compaction
// handoff pending for wsKey's open conversation, or "". A restore renderer
// calls it on that conversation's own loop, so it must never enter the loop.
func (r *Runner) PendingCompactionRestoreID(wsKey string) string {
	if wsKey == "" {
		return ""
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		if rec := c.record(); rec.WSKey == wsKey && rec.PendingRestoreID != "" {
			return rec.PendingRestoreID
		}
	}
	return ""
}

// renderPendingNote resolves the marker at the last possible point before a
// send. The marker stays in compactNote until that send succeeds, so a failed
// send retries with newly read state.
func (c *conv) renderPendingNote(note string) (rendered string) {
	defer func() { c.measurePendingCompactionNote(note, rendered) }()
	c.pendingNoteDelivered = nil
	if tail, ok := strings.CutPrefix(note, leadStartStateMarker); ok {
		rec := c.record()
		state, err := c.r.opts.LeadSessionState(rec.Backend, rec.workDir(), rec.WSKey)
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: first-turn session state: %v\n", c.rec.ReplyID, err)
			// Only startLead queues this marker, so the reader is a hosted lead.
			state = LeadStartState{Text: "The hosted session state could not be rendered for this turn. Call workflow_state with your existing key before continuing."}
		}
		c.pendingNoteDelivered = state.Delivered
		return strings.TrimSpace(state.Text) + "\n\n" + tail
	}
	cause, tail := RestoreCause(""), ""
	switch {
	case strings.HasPrefix(note, compactionRestoreMarker):
		cause, tail = RestoreCompaction, strings.TrimPrefix(note, compactionRestoreMarker)
	case strings.HasPrefix(note, restartRestoreMarker):
		cause, tail = RestoreRestart, strings.TrimPrefix(note, restartRestoreMarker)
	default:
		if strings.HasPrefix(note, "<ws-restore cause=\"compaction\"") {
			return new(wscompact.MailProjection).ProjectRestore(note, string(RestoreCompaction))
		}
		return note
	}
	if cause == RestoreCompaction && c.record().PendingRestoreID == "" {
		// A handoff from an older daemon or a migration carries no identity;
		// record one before the first render so every retry reuses it.
		c.armRestoreID()
	}
	rec := c.record()
	cfg := c.r.opts.Config
	cfg.RepoRoot = rec.Root
	caller := LeadCaller(rec.ReplyID, rec.Root, rec.Backend, cfg)
	if !rec.Lead {
		caller = c.r.holderCaller(rec)
	}
	var bundle string
	var err error
	if !rec.Lead && c.r.opts.WorkerRestoreBundle != nil && c.r.opts.WorkerRestoreBundleWithExposure != nil {
		bundle, err = c.r.opts.WorkerRestoreBundleWithExposure(rec.Backend, rec.workDir(), rec.WSKey, cause, c.r.AgentList(caller), c.workerAllowedTools, c.workerPermissionLevel, c.workerForwards, c.restoreToolExposure())
	} else if rec.Lead && c.r.opts.RestoreBundleWithExposure != nil {
		bundle, err = c.r.opts.RestoreBundleWithExposure(rec.Backend, rec.workDir(), rec.WSKey, cause, c.r.AgentList(caller), c.restoreToolExposure())
	} else if !rec.Lead && c.r.opts.WorkerRestoreBundle != nil {
		bundle, err = c.r.opts.WorkerRestoreBundle(rec.Backend, rec.workDir(), rec.WSKey, cause, c.r.AgentList(caller), c.workerAllowedTools, c.workerPermissionLevel, c.workerForwards)
	} else {
		bundle, err = c.r.opts.RestoreBundle(rec.Backend, rec.workDir(), rec.WSKey, cause, c.r.AgentList(caller))
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restore bundle: %v\n", rec.ReplyID, err)
		recovery := "Call workflow_state with this same key before continuing."
		if !rec.Lead {
			recovery = c.workerStateRecoveryHint()
		}
		bundle = fmt.Sprintf("<ws-restore cause=\"%s\" status=\"error\">\nYour ws session key is `%s`. The hosted session-state restore bundle could not be rendered after %s: %s. %s\n</ws-restore>\n", wscompact.EscapeXMLAttr(string(cause)), wscompact.EscapeFramingCloseTags(rec.WSKey), wscompact.EscapeFramingCloseTags(string(cause)), wscompact.EscapeFramingCloseTags(err.Error()), recovery)
	}
	if cause == RestoreCompaction && c.installedCatalogHash != "" {
		bundle = wscompact.DedupToolCatalog(bundle, c.installedCatalogHash)
	}
	if cause == RestoreCompaction && c.scratchWrites {
		scratch := c.r.scratchBinding(rec)
		if n, ok := wsstate.ScratchOccupancy(scratch.RootReplyID); scratch.Enabled() && ok && n > wsstate.ScratchWarnBytes {
			bundle = insertBeforeRestoreClose(bundle, fmt.Sprintf("Scratchpad `%s` uses approximately %.1f GiB; remove files no longer needed.", scratch.SessionDir(), float64(n)/(1<<30)))
		}
	}
	bundle = insertBeforeRestoreClose(bundle, c.r.CollectionRestoreState(rec.ReplyID))
	if c.installedWhiteboardGuidance {
		bundle = wscompact.OmitWhiteboardQuickCard(bundle)
	}
	if strings.Contains(bundle, "### agenda:") && wscompact.HasStructuralDialog(tail) {
		bundle = insertBeforeRestoreClose(bundle, "Agenda is carried state; the appended dialog contains newer activity.")
	}
	if strings.TrimSpace(tail) != "" {
		bundle = strings.TrimSpace(bundle) + "\n\n" + strings.TrimSpace(tail)
	}
	return new(wscompact.MailProjection).ProjectRestore(bundle, string(cause))
}

// workerStateRecoveryHint tells a hosted worker how to re-read its carried
// session state when no restore bundle was rendered. workflow_state is
// lead-only, and a worker's allowlist (a read-only child's in particular) may
// lack any state reader, so the hint names only the readers its own
// allowlist grants.
func (c *conv) workerStateRecoveryHint() string {
	var readers []string
	if slices.Contains(c.workerAllowedTools, "agenda.list") {
		readers = append(readers, "agenda.list (pass key, or full: true, for complete values)")
	}
	var todo []string
	for _, name := range []string{"todo.list", "todo.read"} {
		if slices.Contains(c.workerAllowedTools, name) {
			todo = append(todo, name)
		}
	}
	if len(todo) > 0 {
		readers = append(readers, strings.Join(todo, " or "))
	}
	if slices.Contains(c.workerAllowedTools, "note.query") {
		readers = append(readers, "note.query")
	}
	if len(readers) == 0 {
		return "This session cannot re-read its carried state; continue from your task context and report to your lead if something you need is missing."
	}
	return "Re-read your carried state with " + strings.Join(readers, "; ") + ", using this same key, before continuing."
}

const heldMailRestoreByteBudget = 4 * 1024

func formatHeldMailRestore(mails []string) string {
	if len(mails) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<held-mail>\n## Held Undelivered Mail\n")
	remaining := heldMailRestoreByteBudget - len("</held-mail>\n") - b.Len()
	for i, raw := range mails {
		if remaining <= 40 {
			fmt.Fprintf(&b, "- ... %d more held message(s) will deliver with your next input turn.\n", len(mails)-i)
			break
		}
		escaped := wscompact.EscapeFramingCloseTags(strings.TrimSpace(raw))
		if escaped == "" {
			escaped = "(empty)"
		}
		if len(escaped) > remaining-16 {
			escaped = wscompact.EscapeFramingCloseTags(wscompact.BoundedText(escaped, max(32, remaining-16)))
		}
		line := fmt.Sprintf("- [%d] %s\n", i+1, escaped)
		if len(line) > remaining && i > 0 {
			fmt.Fprintf(&b, "- ... %d more held message(s) will deliver with your next input turn.\n", len(mails)-i)
			break
		}
		b.WriteString(line)
		remaining -= len(line)
	}
	b.WriteString("</held-mail>")
	return b.String()
}

func insertBeforeRestoreClose(bundle, section string) string {
	if section == "" {
		return bundle
	}
	if idx := strings.LastIndex(bundle, "</ws-restore>"); idx >= 0 {
		head := strings.TrimRight(bundle[:idx], "\n")
		return head + "\n\n" + section + "\n" + bundle[idx:]
	}
	return strings.TrimSpace(bundle) + "\n\n" + section
}

// consumeCompactionMail removes only the captured prefix. Later arrivals retain
// their original envelopes (including sender attribution) and FIFO order.
func consumeCompactionMail(rec *Record, mails []string) {
	if len(mails) > 0 && len(rec.Mail) >= len(mails) && slices.Equal(rec.Mail[:len(mails)], mails) {
		rec.Mail = slices.Clone(rec.Mail[len(mails):])
	}
}
