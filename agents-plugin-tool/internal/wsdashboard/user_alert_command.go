package wsdashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"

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
	return a, nil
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
	if h := d.alertHistory.Load(); h != nil {
		e, err := h.UpdateCommandExec(sub.alertID, job.ExecID)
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
