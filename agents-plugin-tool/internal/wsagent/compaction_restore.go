package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsstate"
)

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
	rec := c.record()
	cfg := c.r.opts.Config
	cfg.RepoRoot = rec.Root
	caller := LeadCaller(rec.ReplyID, rec.Root, rec.Backend, cfg)
	if !rec.Lead {
		caller = c.r.holderCaller(rec)
	}
	var bundle string
	var err error
	if !rec.Lead && c.r.opts.WorkerRestoreBundle != nil {
		bundle, err = c.r.opts.WorkerRestoreBundle(rec.Backend, rec.workDir(), rec.WSKey, cause, c.r.AgentList(caller), c.workerAllowedTools, c.workerPermissionLevel, c.workerForwards)
	} else {
		bundle, err = c.r.opts.RestoreBundle(rec.Backend, rec.workDir(), rec.WSKey, cause, c.r.AgentList(caller))
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restore bundle: %v\n", rec.ReplyID, err)
		bundle = fmt.Sprintf("<ws-restore cause=\"%s\" status=\"error\">\nYour ws session key is `%s`. The hosted session-state restore bundle could not be rendered after %s: %s. Call workflow_state with this same key before continuing.\n</ws-restore>\n", wscompact.EscapeXMLAttr(string(cause)), wscompact.EscapeFramingCloseTags(rec.WSKey), wscompact.EscapeFramingCloseTags(string(cause)), wscompact.EscapeFramingCloseTags(err.Error()))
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
	if strings.Contains(bundle, "### agenda:") && strings.Contains(tail, "<dialog>") {
		bundle = insertBeforeRestoreClose(bundle, "Agenda is carried state; the appended dialog contains newer activity.")
	}
	if strings.TrimSpace(tail) != "" {
		bundle = strings.TrimSpace(bundle) + "\n\n" + strings.TrimSpace(tail)
	}
	return new(wscompact.MailProjection).ProjectRestore(bundle, string(cause))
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
