package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsusercmd"
)

func alertSameRoot(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// prepareAlertCommand runs for both in-process and internal-HTTP dispatch.
// Never accept status, generation or root from the sender.
func (d *Daemon) prepareAlertCommand(a UserAlert) (UserAlert, error) {
	a.OpenGen = 0
	a.WorktreeRoot = ""
	// Command-less alerts keep the zero window like OpenGen/WorktreeRoot, so
	// RAM and wire envelopes stay equal; history stores "" epoch as -1.
	a.DispatchedDaemonEpoch, a.DispatchedCompactionCount = "", 0
	if a.Command == nil {
		return a, nil
	}
	c, err := a.Command.Definition()
	if err != nil {
		return a, err
	}
	p := d.composer.svc.Load()
	if p == nil {
		return a, errors.New("alert commands require an open hosted lead")
	}
	root, gen, err := (*p).Root(a.ReplyID)
	if err != nil {
		return a, err
	}
	if root == "" {
		return a, errors.New("the lead has no worktree")
	}
	cwd := c.Cwd
	if cwd == "" {
		cwd = root
	} else if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(root, cwd)
	}
	if _, err = wsusercmd.ValidateWorktreeCwd(root, cwd); err != nil {
		return a, err
	}
	if d.alertHistory.Load() == nil {
		return a, errors.New("alert commands require durable alert history")
	}
	c.Cwd = filepath.Clean(cwd)
	c.Status = "pending"
	c.Available = true
	a.Command = &c
	a.OpenGen = gen
	a.WorktreeRoot = root
	// The compaction window the lead asked in; a non-resident lead has none
	// and its run's notice repeats the request (fail-open).
	a.DispatchedDaemonEpoch, a.DispatchedCompactionCount = d.composer.daemonEpoch(), -1
	if r, ok := (*p).(ComposerCompactionReader); ok {
		if n, ok := r.CompactionCount(a.ReplyID); ok {
			a.DispatchedCompactionCount = n
		}
	}
	return a, nil
}

// alertSameWindow is the compaction-window rule, evaluated at delivery: the
// lead is still in the window alert e was dispatched in only when both
// snapshots are valid, this daemon instance dispatched it, and the lead's
// resident compaction count is unchanged in either direction. Everything
// else (a compaction, a daemon restart, a parked or closed lead, a legacy
// row, a service without the reader) fails open.
func (d *Daemon) alertSameWindow(e wsalerthistory.Entry) bool {
	if e.DispatchedCompactionCount < 0 || e.DispatchedDaemonEpoch == "" || e.DispatchedDaemonEpoch != d.composer.daemonEpoch() {
		return false
	}
	p := d.composer.svc.Load()
	if p == nil {
		return false
	}
	r, ok := (*p).(ComposerCompactionReader)
	if !ok {
		return false
	}
	n, ok := r.CompactionCount(e.ReplyID)
	return ok && n == e.DispatchedCompactionCount
}

// The bounds of an original request repeated in a command run's notice.
const (
	alertNudgeTitleMax   = 512
	alertNudgeMessageMax = 4096
)

// alertCut is text cut to max bytes on a rune boundary, marked.
func alertCut(text string, max int) string {
	if len(text) <= max {
		return text
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return fmt.Sprintf("%s …[cut at %d of %d bytes]", text[:cut], cut, len(text))
}

// alertCommandNudge frames result, the completion text of the command run of
// call_user alert e, for the lead: a daemon notice naming the alert whose
// command the user ran and, outside the dispatch's compaction window
// (sameWindow false), the original request's title and message, bounded.
func alertCommandNudge(e wsalerthistory.Entry, sameWindow bool, result string) string {
	var b strings.Builder
	b.WriteString("[ws call_user] The user ran the command attached to your call_user alert " + e.AlertID)
	if e.Command != nil && e.Command.Label != "" {
		b.WriteString(" (label: " + e.Command.Label + ")")
	}
	b.WriteString("; its result follows.\n")
	if !sameWindow {
		title, message := strings.TrimSpace(e.Title), strings.TrimSpace(e.Message)
		if title != "" || message != "" {
			b.WriteString("Your original request, repeated because your context may have changed since you sent it:\n")
			if title != "" {
				b.WriteString("title: " + alertCut(title, alertNudgeTitleMax) + "\n")
			}
			if message != "" {
				b.WriteString("message: " + alertCut(message, alertNudgeMessageMax) + "\n")
			}
		}
	}
	b.WriteString("\n")
	b.WriteString(result)
	return b.String()
}

// alertWakeText is the wake text of alert alertID's run that ended inside its
// window: result framed by the alert's nudge, the window evaluated now. An
// alert no longer in history (cleared, retention) still names its id.
func (d *Daemon) alertWakeText(alertID, result string) string {
	e := wsalerthistory.Entry{AlertID: alertID}
	if h := d.alertHistory.Load(); h != nil {
		if found, ok := h.Lookup(alertID); ok {
			e = found
		}
	}
	return alertCommandNudge(e, d.alertSameWindow(e), result)
}

// AlertExecNotice is the completion notice text of exec job execID owned by
// replyID: framed by the call_user nudge when the job is a converted call_user
// command run (its id was published to alert history at conversion), and text
// unchanged otherwise (an ordinary exec job, a standing user command, or a run
// whose RAM-only conversion id did not survive a daemon restart). It reads the
// history's published snapshot and the runner's memory only: it sits on every
// exec completion notice's path.
func (d *Daemon) AlertExecNotice(replyID, execID, text string) string {
	h := d.alertHistory.Load()
	if h == nil {
		return text
	}
	e, ok := h.CommandByExec(execID)
	if !ok || e.ReplyID != replyID {
		return text
	}
	return alertCommandNudge(e, d.alertSameWindow(e), text)
}

// commandAvailable is a RAM-only generation/root check for history/replay.
func (d *Daemon) commandAvailable(e wsalerthistory.Entry) bool {
	p := d.composer.svc.Load()
	if p == nil {
		return false
	}
	gen, err := (*p).Open(e.ReplyID)
	if err != nil || gen != e.OpenGen {
		return false
	}
	root, g, err := (*p).Root(e.ReplyID)
	return err == nil && g == e.OpenGen && root != "" && alertSameRoot(root, e.WorktreeRoot)
}
func (d *Daemon) alertCommandView(e wsalerthistory.Entry) *wsalerthistory.Command {
	if e.Command == nil {
		return nil
	}
	c := *e.Command
	c.Available = d.commandAvailable(e)
	return &c
}

func (d *Daemon) handleAlertRun(w http.ResponseWriter, r *http.Request, id string) {
	h := d.alertHistoryAccess(w, r, true)
	if h == nil {
		return
	}
	if !d.localhostAuthenticated(r) {
		alarmError(w, 401, "localhost authentication required")
		return
	}
	if id == "" || strings.Contains(id, "/") {
		alarmError(w, 400, "non-empty alert ID required")
		return
	}
	var entry wsalerthistory.Entry
	for _, e := range h.Snapshot().Entries {
		if e.AlertID == id {
			entry = e
			break
		}
	}
	if entry.Command == nil {
		alarmError(w, 404, "unknown alert command")
		return
	}
	// Claim even stale pending commands before marking expired, so competing
	// clicks always observe one durable transition winner.
	claimed, err := h.ClaimCommand(id)
	if err != nil {
		if errors.Is(err, wsalerthistory.ErrCommandConflict) {
			writeJSON(w, 409, map[string]any{"alert_id": id, "command": d.alertCommandView(claimed)})
			return
		}
		alarmError(w, 500, "could not claim alert command")
		return
	}
	if !d.commandAvailable(claimed) {
		d.completeAlertCommand(id, wsalerthistory.Command{Status: "expired", Error: "originating lead is closed or reopened"})
		alarmError(w, 410, "alert command expired")
		return
	}
	if _, err = wsusercmd.ValidateWorktreeCwd(claimed.WorktreeRoot, claimed.Command.Cwd); err != nil {
		d.completeAlertCommand(id, wsalerthistory.Command{Status: "expired", Error: err.Error()})
		alarmError(w, 410, "alert command working directory is unavailable")
		return
	}
	p := d.composer.svc.Load()
	// CAS is the durable anti-replay boundary. Use the current server token to
	// enter the ordinary composer path, retaining all its receipt semantics.
	sub, admit := d.composerAdmitSlot(claimed.ReplyID, "ua-"+id, claimed.Command.Line, claimed.OpenGen, false, d.composer.token(), nil, func() (string, string, string, bool) {
		return claimed.Command.Line, claimed.WorktreeRoot, claimed.Command.Cwd, true
	})
	if admit != composerFresh {
		d.completeAlertCommand(id, wsalerthistory.Command{Status: "pending", Error: "command admission unavailable"})
		alarmError(w, 503, "command admission unavailable")
		return
	}
	sub.alertID = id
	d.publishAlertCommand(claimed)
	d.composerAnswer(w, *p, sub, admit, "ua-"+id, claimed.Command.Line, nil)
}

func (d *Daemon) completeAlertCommand(id string, result wsalerthistory.Command) {
	if id == "" {
		return
	}
	h := d.alertHistory.Load()
	if h == nil {
		return
	}
	e, err := h.CompleteCommand(id, result)
	if err != nil {
		d.logAlertHistoryError(err)
		return
	}
	d.publishAlertCommand(e)
}
func (d *Daemon) publishAlertCommand(e wsalerthistory.Entry) {
	c := d.alertCommandView(e)
	s := d.LocalAlertSink()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.pending {
		if s.pending[i].alert.AlertID == e.AlertID {
			if prior := s.pending[i].alert.Command; prior == nil || prior.Revision <= c.Revision {
				s.pending[i].alert.Command = c
			}
		}
	}
	raw, _ := json.Marshal(map[string]any{"alert_id": e.AlertID, "command": c})
	s.publishLocked("user-alert-update", raw)
}
func (d *Daemon) alertCommandRefused(sub *composerSub, err error) {
	if sub.alertID == "" {
		return
	}
	status := "pending"
	if h := d.alertHistory.Load(); h != nil {
		for _, e := range h.Snapshot().Entries {
			if e.AlertID == sub.alertID && !d.commandAvailable(e) {
				status = "expired"
				break
			}
		}
	}
	// No process was admitted: release only this failed composer's replay claim.
	// Store CAS still serializes any explicit retry of the pending command.
	c := &d.composer
	c.mu.Lock()
	key := sub.reply + "\x00" + sub.id
	delete(c.subs, key)
	delete(c.fence, key)
	for i, k := range c.order[sub.reply] {
		if k == key {
			c.order[sub.reply] = append(c.order[sub.reply][:i], c.order[sub.reply][i+1:]...)
			break
		}
	}
	for i, k := range c.fenceQ {
		if k.key == key {
			c.fenceQ = append(c.fenceQ[:i], c.fenceQ[i+1:]...)
			break
		}
	}
	c.mu.Unlock()
	d.completeAlertCommand(sub.alertID, wsalerthistory.Command{Status: status, Error: composerErrorText(err)})
}
func (d *Daemon) alertCommandJob(sub *composerSub, job ComposerJob) {
	if sub.alertID == "" {
		return
	}
	if job.Terminal() {
		status := "failed"
		if job.State == "lost" {
			status = "lost"
		} else if job.State == "exited" && job.ExitCode != nil && *job.ExitCode == 0 {
			status = "succeeded"
		}
		d.completeAlertCommand(sub.alertID, wsalerthistory.Command{Status: status, ExecID: job.ExecID, ExitCode: job.ExitCode, Error: job.Error})
		return
	}
	d.alertCommandConverted(sub.alertID, job.ExecID)
}

// alertCommandConverted publishes before Launch returns; it must never wait
// on the submission lock or its launching goroutine. Repeated same-id calls
// keep the history revision and WAL write budget unchanged, and publish no
// second same-revision update (composerRun repeats the hook's publication).
func (d *Daemon) alertCommandConverted(alertID, execID string) {
	if h := d.alertHistory.Load(); h != nil {
		if e, ok := h.Lookup(alertID); ok && e.Command != nil && e.Command.ExecID == execID {
			return
		}
		e, err := h.UpdateCommandExec(alertID, execID)
		if err != nil {
			if errors.Is(err, wsalerthistory.ErrCommandConflict) {
				return
			}
			d.logAlertHistoryError(err)
		} else {
			d.publishAlertCommand(e)
		}
	}
}
