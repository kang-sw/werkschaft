package wsagent

import "errors"

var (
	ErrMeetingLeadBusy = errors.New("meeting lead is busy")
	ErrMeetingLeadGone = errors.New("meeting lead is gone")
)

// DeliverMeetingTranscript starts an ordinary lead turn at idle. Resolve only
// resident state: conv would rehydrate parked children before checking authority.
// Callers must defer this call out of the runner's lifecycle callbacks.
func (r *Runner) DeliverMeetingTranscript(replyID, text string) error {
	c := r.resident(replyID)
	if c == nil {
		return ErrMeetingLeadGone
	}
	err := ErrMeetingLeadGone
	c.do(func() {
		if c.closedMirror.Load() || !c.rec.Lead || c.rec.Parent != nil || c.record().handedOff() {
			return
		}
		err = ErrMeetingLeadBusy
		if r.migrationAdmissionError(replyID) != nil || c.turn || c.compacting || c.compactCommand || c.hasPendingKick() {
			return
		}
		if err = r.checkStoredHarness(c.rec.Backend); err != nil {
			return
		}
		// takeSteer's normal admission owns activity accounting and turn provenance.
		c.takeSteer(text, 0)
		err = nil
	})
	return err
}
