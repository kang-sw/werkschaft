package execjob

import "time"

// stoppedStateLocked preserves the first stop's cause. h.mu is held.
func stoppedStateLocked(j *hostedJob) string {
	if j.timeoutIntent {
		return HostedTimedOut
	}
	return HostedStopped
}

// restoredTimeoutLocked recovers only a stop-shaped end after a lost intent.
// Core Unix holders carry -1 alongside a signal; Windows tree kills carry
// only code 1, which cannot be distinguished from a natural exit.
func (h *Hosted) restoredTimeoutLocked(j *hostedJob, reason string, code, signal *int) bool {
	return !j.stopping && j.restored && j.row.DeadlineAt != 0 &&
		h.opts.Now().UnixMilli() >= j.row.DeadlineAt &&
		(reason == "stop" || signal != nil && (code == nil || *code == -1))
}

func (h *Hosted) cancelDeadlineLocked(j *hostedJob) {
	if j.cancelDeadline != nil {
		j.cancelDeadline()
		j.cancelDeadline = nil
	}
}

// armDeadlineLocked is called at hand-over and after restored exits settle.
// Both the deadline timer and failed-stop backoff use the injected scheduler.
func (h *Hosted) armDeadlineLocked(j *hostedJob) {
	delay := time.Duration(max(int64(0), j.row.DeadlineAt-h.opts.Now().UnixMilli())) * time.Millisecond
	h.scheduleDeadlineLocked(j, delay)
}

func (h *Hosted) scheduleDeadlineLocked(j *hostedJob, delay time.Duration) {
	h.cancelDeadlineLocked(j)
	j.cancelDeadline = h.opts.DeadlineAfter(delay, func() {
		h.goBackground(func() { h.expireDeadline(j) })
	})
}

// expireDeadline joins another stop in flight. A failed stop leaves the job
// running, so retry with bounded backoff until the holder is confirmed gone.
func (h *Hosted) expireDeadline(j *hostedJob) {
	h.mu.Lock()
	if j.row.Terminal() || h.closed {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	err := h.stop(j, stopByDeadline)
	if err == nil {
		h.deliver(j)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if j.row.Terminal() || h.closed {
		return
	}
	h.logf("deadline stop of %s: %v; retrying", j.row.ID, err)
	if j.deadlineRetry == 0 {
		j.deadlineRetry = h.opts.RetireRetryMin
	} else {
		j.deadlineRetry = min(j.deadlineRetry*2, h.opts.RetireRetryMax)
	}
	h.scheduleDeadlineLocked(j, j.deadlineRetry)
}
