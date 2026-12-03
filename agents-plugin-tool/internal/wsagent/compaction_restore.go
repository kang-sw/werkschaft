package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// renderPendingNote resolves the marker at the last possible point before a
// send. The marker stays in compactNote until that send succeeds, so a failed
// send retries with newly read state.
func (c *conv) renderPendingNote(note string) string {
	if tail, ok := strings.CutPrefix(note, leadStartStateMarker); ok {
		state, err := c.r.opts.LeadSessionState(c.rec.WSKey)
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: first-turn session state: %v\n", c.rec.ReplyID, err)
			state = "The hosted session state could not be rendered for this turn. Call workflow_state with your existing key before continuing."
		}
		return strings.TrimSpace(state) + "\n\n" + tail
	}
	cause, tail := RestoreCause(""), ""
	switch {
	case strings.HasPrefix(note, compactionRestoreMarker):
		cause, tail = RestoreCompaction, strings.TrimPrefix(note, compactionRestoreMarker)
	case strings.HasPrefix(note, restartRestoreMarker):
		cause, tail = RestoreRestart, strings.TrimPrefix(note, restartRestoreMarker)
	default:
		return note
	}
	rec := c.record()
	cfg := c.r.opts.Config
	cfg.RepoRoot = rec.Root
	caller := LeadCaller(rec.ReplyID, rec.Root, rec.Backend, cfg)
	if !rec.Lead {
		caller = c.r.holderCaller(rec)
	}
	bundle, err := c.r.opts.RestoreBundle(rec.Backend, rec.workDir(), rec.WSKey, cause, c.r.AgentList(caller))
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restore bundle: %v\n", rec.ReplyID, err)
		bundle = fmt.Sprintf("<ws-restore cause=\"%s\" status=\"error\">\nYour ws session key is `%s`. The hosted session-state restore bundle could not be rendered after %s: %s. Call workflow_state with this same key before continuing.\n</ws-restore>\n", wscompact.EscapeXMLAttr(string(cause)), wscompact.EscapeFramingCloseTags(rec.WSKey), wscompact.EscapeFramingCloseTags(string(cause)), wscompact.EscapeFramingCloseTags(err.Error()))
	}
	if cause == RestoreCompaction && c.installedCatalogHash != "" {
		bundle = wscompact.DedupToolCatalog(bundle, c.installedCatalogHash)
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
	return new(wscompact.MailProjection).Project(bundle)
}
