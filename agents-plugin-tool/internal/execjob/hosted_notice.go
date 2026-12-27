package execjob

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// releaseNoticeHoldLocked reports whether the observer needs a refresh.
// Even a deferred or failed first attempt ends the hold.
func (h *Hosted) releaseNoticeHoldLocked(j *hostedJob) bool {
	if !j.noticeHold {
		return false
	}
	j.noticeHold = false
	h.adjustOwnerLivenessLocked(j.row.Owner, j.origin, -1)
	return true
}

// deliver runs outside the exit path, whose wake may already have fired.
func (h *Hosted) deliver(j *hostedJob) {
	if h.deliverCompletion(j) {
		h.hudChanged()
	}
}

// deliverCompletion admits a pending completion and reports a released
// notice hold. Exit callers already publish runningChanged after saving.
func (h *Hosted) deliverCompletion(j *hostedJob) bool {
	h.mu.Lock()
	if !h.started || h.closed || j.row.Notice != NoticePending || j.delivering || j.publishing || j.wakeSuppressed {
		h.mu.Unlock()
		return false
	}
	j.delivering = true
	j.deliveringC = make(chan struct{})
	row := h.rowLocked(j)
	h.mu.Unlock()
	text := h.noticeText(row, j)
	out, err := h.opts.Sessions.Notify(row.Owner, row.Gen, "exec:"+row.ID+":exit", text)
	h.mu.Lock()
	h.finishDeliveringLocked(j)
	released := h.releaseNoticeHoldLocked(j)
	switch {
	case err != nil || out == NoticeDeferred:
		if err != nil {
			h.logf("completion notice of %s: %v", row.ID, err)
		}
		if j.wakeSuppressed {
			// A tree stop settled this job while its notice was in
			// flight and nothing was admitted: suppress the wake
			// instead of arming the retry that would re-wake the
			// stopped owner after it unfences. Falls through to the
			// save below so the suppressed state is the stored one.
			j.row.Notice = NoticeSuppressed
		} else {
			h.scheduleRetryLocked()
			h.mu.Unlock()
			return released
		}
	case out == NoticeDropped:
		j.row.Notice = NoticeSuppressed
	default:
		j.row.Notice = NoticeDelivered
	}
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.save(j, row, rev)
	return released
}

// deliverPending tries every pending notice.
func (h *Hosted) deliverPending() {
	h.mu.Lock()
	var pending, stopPending []*hostedJob
	for _, j := range h.jobs {
		if j.row.Notice == NoticePending {
			pending = append(pending, j)
		}
		if j.userStopped && j.stopNotice == StopNoticePending {
			stopPending = append(stopPending, j)
		}
	}
	h.mu.Unlock()
	for _, j := range pending {
		h.deliver(j)
	}
	for _, j := range stopPending {
		h.retryStopNotice(j)
	}
}

func (h *Hosted) scheduleRetryLocked() {
	if h.closed || h.retry != nil {
		return
	}
	h.retry = time.AfterFunc(noticeRetryEvery, func() {
		h.mu.Lock()
		h.retry = nil
		h.mu.Unlock()
		h.deliverPending()
	})
}

// noticeText is a completion notice: what ended how, and its output tail.
func (h *Hosted) noticeText(row HostedJobRow, j *hostedJob) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[ws exec] %s %s", row.ID, h.shownEnd(row))
	if row.StartedAt > 0 && row.EndedAt >= row.StartedAt {
		fmt.Fprintf(&b, " after %s", (time.Duration(row.EndedAt-row.StartedAt) * time.Millisecond).Round(100*time.Millisecond))
	}
	b.WriteString(".\n")
	if advisory := row.CPUAdvisoryText(row.ExecLockedAvailable); advisory != "" {
		fmt.Fprintf(&b, "cpu_advisory: %s\n", advisory)
	}
	if cmd := h.shownCommand(row); cmd != "" {
		fmt.Fprintf(&b, "command: %s\n", cmd)
	}
	if row.LockNotice != "" {
		fmt.Fprintf(&b, "lock_notice: %s\n", row.LockNotice)
	}
	// race_cancelled: (winner) or race_failed: (all-fail) summary lines.
	// raceDisp is written once under h.mu at the terminal transition, which
	// deliverCompletion's h.mu section orders before this read.
	b.WriteString(j.raceDisp.Extra)
	h.writeOutputTail(&b, j)
	fmt.Fprintf(&b, "Read more with exec.tail (exec_id %s).", row.ID)
	return b.String()
}

// writeOutputTail writes j's last HostedPreviewBytes of combined output,
// or says there is none.
func (h *Hosted) writeOutputTail(b *strings.Builder, j *hostedJob) {
	tail := h.previewTail(j, StreamCombined)
	if len(tail.Data) > 0 {
		text, _ := DecodeText(tail.Data)
		if tail.Start > 0 {
			fmt.Fprintf(b, "output (last %d of %d bytes):\n", len(tail.Data), tail.Written)
		} else {
			b.WriteString("output:\n")
		}
		b.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
			b.WriteString("\n")
		}
	} else {
		b.WriteString("no output.\n")
	}
}

// endText says how a finished job ended.
func endText(row HostedJobRow) string {
	switch row.State {
	case HostedRunning:
		return "is running"
	case HostedTimedOut:
		return "timed out after timeout_sec=" + TimeoutSeconds(row.Timeout())
	case HostedStopped:
		return "was stopped"
	case HostedFailed:
		return "failed to start: " + row.Error
	case HostedLost:
		return "was lost: " + row.Error
	}
	switch {
	case row.ExitCode != nil:
		return "exited with code " + strconv.Itoa(*row.ExitCode)
	case row.Signal != nil:
		return "was ended by signal " + strconv.Itoa(*row.Signal)
	}
	return "ended"
}

// displayCommand is the command as a person reads it, with any live credential
// in it. What leaves the daemon goes through shownCommand.
func displayCommand(row HostedJobRow) string {
	if row.Command != "" {
		return row.Command
	}
	return strings.Join(row.Argv, " ")
}
