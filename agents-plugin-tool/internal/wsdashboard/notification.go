package wsdashboard

import (
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// ChangeHost optionally accepts hosted store invalidations without HTTP.
// handled is false when the host cannot serve this state directory.
type ChangeHost interface {
	NotifySessionChange(stateDir string, body NudgeBody) (port int, handled bool)
}

// NotifySessionChange schedules the same targeted lane used by HTTP nudges.
// Index.Nudge validates the registration and project as the HTTP route does;
// notification is not authorization to mutate a store. Unknown sessions
// still wake mail waits.
func (d *Daemon) NotifySessionChange(stateDir string, body NudgeBody) (int, bool) {
	if stateDir == "" || d.dir == "" || filepath.Clean(stateDir) != filepath.Clean(d.dir) {
		return 0, false
	}
	select {
	case <-d.stop:
		return 0, false
	default:
	}
	d.archive.notifyArchive(body.ReplyID)
	d.invalidateInboxNames(body.ReplyID)
	d.invalidateSnapshot(body.ReplyID)
	d.invalidateObservedFingerprint(body.ReplyID)
	if d.mailWake != nil {
		d.mailWake.Nudge()
	}
	d.foreign.mailChanged()
	d.directorNotifyBrainRing(body.ReplyID)
	if d.index == nil || !d.index.Nudge(body.ReplyID, body.Project) {
		return 0, true
	}
	return d.endpoint.Port, true
}

// Expire evidence before Index.Nudge schedules any reader. A malformed or
// unknown reply ID must not flush unrelated sessions' validation windows.
func (d *Daemon) invalidateObservedFingerprint(replyID string) {
	if d.snapshots != nil && d.dir != "" && ValidReplyID(replyID) {
		d.snapshots.invalidateObserved(SessionDir(d.dir, replyID))
	}
}

// invalidateInboxNames expires wsinbox's cached-polling listings before a nudge
// wakes readers so external ws-mcp inbox writes and drains are observed on the
// woken read rather than waiting for the 5 s fallback window.
func (d *Daemon) invalidateInboxNames(replyID string) {
	if d.dir != "" && ValidReplyID(replyID) {
		inbox := wsinbox.Dir(SessionDir(d.dir, replyID))
		wsinbox.InvalidateNames(inbox, wsinbox.DrainedDir(inbox), wsinbox.ClaimDir(inbox))
		return
	}
	wsinbox.InvalidateNames()
}
