package wsagent

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// ReconcileClosedRegistration repairs a close that committed its record before
// its registration write completed. The startup index supplies the row it
// already read; healthy and unrelated rows cause no additional file touches.
func (r *Runner) ReconcileClosedRegistration(reg wsdashboard.Registration) wsdashboard.Registration {
	r.mu.Lock()
	rec, closed := r.closedRecordLocked(reg.ReplyID)
	r.mu.Unlock()
	if !closed || !closedRegistrationNeedsEnd(rec, reg) {
		return reg
	}
	// A terminal login or reopen may have won since the startup read. Follow
	// their lock order (registration, then runner) and decide from the row
	// read under the ownership lock, never from the supplied snapshot alone.
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, reg.ReplyID)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: reconcile closed registration: %v\n", reg.ReplyID, err)
		return reg
	}
	defer unlock()
	current, err := wsdashboard.ReadRegistration(r.opts.Dir, reg.ReplyID)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: reconcile closed registration read: %v\n", reg.ReplyID, err)
		return reg
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	latest, stillClosed := r.closedRecordLocked(reg.ReplyID)
	if r.closing || !stillClosed || latest.OpenGen != rec.OpenGen || latest.ClosedAt != rec.ClosedAt ||
		latest.HandedOffAt != rec.HandedOffAt || !closedRegistrationNeedsEnd(latest, current) {
		return current
	}
	// Keep the existing row's heartbeat, identity, process-exit evidence and
	// listing flags. Closure recovery never regenerates a whole row from rec.
	current.EndedAt = latest.ClosedAt
	if latest.RetiredNonRecoverable {
		current.RetiredNonRecoverable = true
		current.RedirectTo = latest.RedirectTo
	}
	if err := wsdashboard.WriteRegistration(r.opts.Dir, current); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: reconcile closed registration write: %v\n", reg.ReplyID, err)
		current.EndedAt = ""
	}
	return current
}

func closedRegistrationNeedsEnd(rec Record, reg wsdashboard.Registration) bool {
	return rec.ClosedAt != "" && reg.EndedAt == "" && !isForeignRow(reg, nil) &&
		reg.ReplyID == rec.ReplyID && reg.Project == rec.Root && reg.Harness == rec.Backend
}
