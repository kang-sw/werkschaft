package wsagent

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// lockSummaryWriter is the hosted equivalent of terminal connection/slot
// fencing. The registration lock serializes against handoff and terminal
// login, and the session's own summary lock (lockSummaryOwner) pins this
// actual conversation generation through mutation/candidate freeze. Another
// session's lock is never taken, so one session's stalled ring I/O does not
// block another's snapshot publish.
func (c *conv) lockSummaryWriter() (func(), bool) {
	rec := c.record()
	if !rec.Lead || c.isForeign() {
		return nil, false
	}
	unlock, row, ok := c.lockRowRead()
	if !ok {
		return nil, false
	}
	release, owned := c.r.lockSummaryOwner(rec.ReplyID, c)
	if !owned {
		unlock()
		return nil, false
	}
	want := rec.summaryHost()
	if row == nil || !want.matches(*row) {
		c.ownerProof.Store(nil)
		release()
		unlock()
		return nil, false
	}
	c.ownerProof.Store(&want)
	return func() { release(); unlock() }, true
}

// hostedOwnerProof is the hosted row identity lockSummaryWriter last proved
// under the registration lock.
type hostedOwnerProof struct {
	hostPID        int
	backend        string
	sharedHolderID string
}

func (rec *Record) summaryHost() hostedOwnerProof {
	return hostedOwnerProof{hostPID: rec.HostPID, backend: rec.Backend, sharedHolderID: rec.SharedHolderID()}
}

func (p hostedOwnerProof) matches(row wsdashboard.Registration) bool {
	return row.Hosted && row.HostPID == p.hostPID && row.Harness == p.backend &&
		row.SharedHolderID == p.sharedHolderID && (p.sharedHolderID == "" || !row.HostStopped && row.EndedAt == "")
}

// lockSummaryWriterRAM is lockSummaryWriter for a publish that only reaches
// the daemon's live slot (a native subagent row): it pins this conversation
// generation as the session's summary owner without the registration file,
// on the row identity the last file-fenced write proved. Every file write
// still takes lockSummaryWriter, which re-validates the row and drops a
// proof that no longer holds; a terminal login is also seen by checkRow and
// the heartbeat (isForeign). With no proof yet, or one that no longer names
// this record's process, it falls back to lockSummaryWriter once.
//
// A terminal can take the row before the loop consumes the last queued
// event. Probe the process and, for shared hosts, its specific child before
// locking and again after any wait behind another writer. Exit ends the
// proof without a file read. The window from the final probe to publication
// remains because terminal login does not take the summary lock.
func (c *conv) lockSummaryWriterRAM() (func(), bool) {
	rec := c.record()
	if !rec.Lead || c.isForeign() {
		return nil, false
	}
	want := rec.summaryHost()
	if c.hostGone(want) {
		return nil, false
	}
	var release func()
	var owned bool
	if proof := c.ownerProof.Load(); proof == nil || proof.hostPID <= 0 || *proof != want {
		release, owned = c.lockSummaryWriter()
	} else {
		release, owned = c.r.lockSummaryOwner(rec.ReplyID, c)
	}
	if !owned {
		return nil, false
	}
	if c.hostGone(want) {
		release()
		return nil, false
	}
	return release, true
}

// The stream observes exit before the loop drains queued events. Reading
// its exit signal neither consumes an event nor asks the holder for status.
func (p *streamProcess) sharedChildRunning(id string) bool {
	if p.holder == nil || p.holder.id != id {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// hostGone invalidates the proof on process exit or virtual child change.
// A sibling can keep the OS process alive across multiple child generations.
func (c *conv) hostGone(want hostedOwnerProof) bool {
	running := want.hostPID <= 0 || c.r.opts.Alive(want.hostPID)
	if running && (want.sharedHolderID != "" || want.hostPID <= 0) {
		c.mu.Lock()
		// Once releaseHolder clears both IDs a stopped child must not
		// regain a proof through the PID-less (durable process) fallback.
		running = !c.closed && c.proc != nil && c.rec.summaryHost() == want
		if running && want.sharedHolderID != "" {
			child, ok := c.proc.(interface{ sharedChildRunning(string) bool })
			running = ok && child.sharedChildRunning(want.sharedHolderID)
		}
		c.mu.Unlock()
	}
	if !running {
		if proof := c.ownerProof.Load(); proof != nil && *proof == want {
			c.ownerProof.CompareAndSwap(proof, nil)
		}
	}
	return !running
}

// lockSummaryOwner pins replyID's summary owner to want: it takes the
// session's summary lock and checks, under the brief map guard, that want
// is still the owner. On success the summary lock stays held until unlock,
// so no newer generation (setSummaryOwner) takes over meanwhile.
//
// The caller holds replyID's registration lock first (lock order: row flock
// -> summary lock -> slot owner lock -> leaf mutexes). Every other holder
// of the summary lock either holds that flock too or holds the summary
// lock only briefly (setSummaryOwner), so a flock holder never waits here
// behind ring I/O.
func (r *Runner) lockSummaryOwner(replyID string, want *conv) (unlock func(), ok bool) {
	l := r.summaryLock(replyID)
	l.Lock()
	if r.summaryOwner(replyID) != want {
		l.Unlock()
		return nil, false
	}
	return l.Unlock, true
}

func (c *conv) summaryStart(ev Event) {
	if c.rec.Lead && c.r.durableProcess(c.rec.Backend) && ev.TurnID != "" {
		c.live.summarySource = "durable/" + ev.TurnID
		return
	}
	if !c.rec.Lead || !c.r.lifecycle(c.rec.Backend).TerminalSummaries || c.live.summarySource != "" || c.summaryGap || ev.Seq == 0 || c.rec.HolderID == "" {
		return
	}
	c.live.summarySource = fmt.Sprintf("%s/%d", c.rec.HolderID, ev.Seq)
}

func (c *conv) summaryProjection(ev Event, quiet bool) {
	if c.rec.Lead && c.r.durableProcess(c.rec.Backend) {
		if c.turn && ev.TurnID != "" && c.live.summarySource == "durable/"+ev.TurnID &&
			wslive.ValidateReasoningSummary(ev.ReasoningSummary) == nil {
			c.apply(wslive.Event{Kind: wslive.KindAgent, ReasoningSummary: ev.ReasoningSummary}, quiet)
		}
		return
	}
	if !c.rec.Lead || !c.r.lifecycle(c.rec.Backend).TerminalSummaries || !c.turn || c.summaryGap || c.live.summarySource == "" || ev.Seq == 0 || ev.ReasoningSummary == nil {
		return
	}
	// No reset/start/end, accounting, or other authority is copied from UI.
	c.apply(wslive.Event{Kind: wslive.KindAgent, ReasoningSummary: ev.ReasoningSummary}, quiet)
}

func (w *liveWriter) withOwner(write func() error) error {
	if w.owner != nil {
		release, ok := w.owner()
		if !ok {
			return fmt.Errorf("hosted live writer ownership changed")
		}
		defer release()
	}
	if owner, ok := w.currentSlot().(wsdashboard.LiveSlotOwner); ok {
		release, owned := owner.LockOwner()
		if !owned {
			return fmt.Errorf("hosted live snapshot slot ownership changed")
		}
		defer release()
	}
	return write()
}

func (w *liveWriter) summaryStore() *wslive.SummaryCommits {
	return wslive.SummaryStore(wslive.RingDir(w.dir))
}

// applySummary freezes a real natural-turn record while the real holder and
// session owner still hold it. It returns ordinary non-summary ring entries;
// retrying a candidate never repeats those tools, replies, or lifecycle counts.
func (w *liveWriter) applySummary(ev wslive.Event) (wslive.Result, error) {
	if w.owner == nil || w.summarySource == "" {
		return wslive.Result{}, fmt.Errorf("summary has no observed hosted turn owner")
	}
	var res wslive.Result
	err := w.withOwner(func() error {
		if ev.Kind != wslive.KindTurnEnd || w.st.Snapshot(w.now().UnixMilli()).Lead.ReasoningSummary == nil {
			if err := w.summaryStore().Available(); err != nil {
				return err
			}
		}
		var err error
		res, err = w.st.Apply(ev, w.now().UnixMilli())
		if err != nil {
			return err
		}
		wslive.PrepareSummaryRing(res.Ring)
		ordinary := res.Ring[:0]
		for _, entry := range res.Ring {
			if entry.SummaryHistory == nil {
				ordinary = append(ordinary, entry)
				continue
			}
			if !w.summaryNaturalEnd {
				continue
			} // A wrapped/idle recovery is not a native settlement.
			entry.SummaryHistory.Commit = wslive.SummaryCommit(w.st.ReplyID(), entry.SummaryHistory.Commit+"/"+w.summarySource)
			if err := w.summaryStore().Register(entry); err != nil {
				return err
			}
		}
		res.Ring = ordinary
		return nil
	})
	return res, err
}

func (w *liveWriter) retrySummaries() {
	n, err := w.summaryStore().Try(wslive.RingDir(w.dir))
	if err != nil {
		fmt.Fprintf(w.log, "agent %s: summary ring retry: %v\n", w.st.ReplyID(), err)
	}
	if n > 0 && w.wake != nil {
		w.wake()
	}
}

// flushSummaries runs on graceful shutdown / slot close and forces a full
// Retry (not Try) so a previously failed pending summary turn is flushed
// best-effort before shutdown.
func (w *liveWriter) flushSummaries() {
	n, err := w.summaryStore().Retry(wslive.RingDir(w.dir))
	if err != nil {
		fmt.Fprintf(w.log, "agent %s: summary ring shutdown retry: %v\n", w.st.ReplyID(), err)
	}
	if n > 0 && w.wake != nil {
		w.wake()
	}
}
