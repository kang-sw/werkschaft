package execjob

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/textreader"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

type stopCause uint8

const (
	stopByAgent stopCause = iota
	stopByUser
	stopByDeadline
)

// stop ends j's process group through its holder and waits for the end. A
// job whose process was not handed to its holder yet ends at once (Launch
// then never spawns it); one whose hand-over runs is waited for first. An
// error means the holder did not go and the job may still run. cause records
// whether the stop came from the agent, user, or deadline: the first stop to set stopping
// decides it, and the job is marked stopped-by-user only where this stop's
// intent ends it as stopped (endLocked). Only one stop at a time asks the
// holder: one that finds a stop's holder stop in flight joins it and gets its
// outcome, so a failed attempt clears stopping and the intent once and a stop
// after it decides afresh.
func (h *Hosted) stop(j *hostedJob, cause stopCause) error {
	h.mu.Lock()
	if a := j.stopAttempt; a != nil {
		// A stop is already asking the holder: this one joins it, and sees
		// its outcome, rather than asking again.
		h.mu.Unlock()
		<-a.done
		return a.err
	}
	// Terminal holder state is not containment proof. Local locked rows can
	// still own survivors, including after an earlier fence failed.
	terminal := j.row.Terminal()
	if terminal && (j.scriptPath != "" || devPendingLocked(j)) {
		defer h.finishScriptCleanup(h.claimScriptLocked(j))
	}
	if terminal && (j.row.LockDomain == "" || j.row.LockProfile != "") {
		h.mu.Unlock()
		return nil
	}
	a := &stopAttempt{done: make(chan struct{})}
	j.stopAttempt = a
	if terminal {
		h.mu.Unlock()
		return h.finishStopAttempt(j, a, h.fenceStoppedLockHUD(j))
	}
	if !j.stopping {
		j.stopIntent = cause == stopByUser
		j.timeoutIntent = cause == stopByDeadline
	}
	h.captureLockStopLocked(j)
	j.stopping = true
	if j.starting {
		holder := j.row.HolderID
		if holder != "" {
			delete(h.byHolder, holder)
		}
		j.row.State = stoppedStateLocked(j)
		if j.row.StartedAt == 0 {
			j.row.StartedAt = h.opts.Now().UnixMilli()
		}
		// A launch not past LaunchWith pinned the job at its admission
		// (holder == ""); one past it pins on its recorded holder.
		if holder != "" {
			j.holderPinned = true
		}
		defer h.finishScriptCleanup(h.endLocked(j))
		row, rev := h.snapLocked(j)
		h.mu.Unlock()
		h.save(j, row, rev)
		h.runningChanged()
		if holder != "" {
			return h.finishStopAttempt(j, a, errors.Join(h.retireHolder(j, holder), h.fenceStoppedLockHUD(j)))
		}
		return h.finishStopAttempt(j, a, nil)
	}
	h.mu.Unlock()
	err := h.stopHolderOf(j)
	err = errors.Join(err, h.fenceStoppedLockHUD(j))
	return h.finishStopAttempt(j, a, err)
}

// fenceStoppedLockHUD preserves the cleanup action while publishing a changed
// diagnostic even when the terminal state itself did not change.
func (h *Hosted) fenceStoppedLockHUD(j *hostedJob) error {
	h.mu.Lock()
	beforeError, beforeNotice := j.row.Error, j.row.LockNotice
	h.mu.Unlock()
	err := h.fenceStoppedLock(j)
	h.mu.Lock()
	changed := beforeError != j.row.Error || beforeNotice != j.row.LockNotice
	h.mu.Unlock()
	if changed {
		h.hudChanged()
	}
	return err
}

// finishStopAttempt publishes one outcome for holder termination and domain
// proof together, including stops that find the holder row already terminal.
func (h *Hosted) finishStopAttempt(j *hostedJob, a *stopAttempt, err error) error {
	h.mu.Lock()
	var refusal *core.Error
	// Pending cleanup retains stop authority for the later exit event. The
	// fence already ran outside h.mu; its failure stays visible and retryable
	// even after that event makes the row terminal.
	cleanupPending := errors.As(err, &refusal) && refusal.Code == "cleanup_pending"
	if err != nil && !cleanupPending && !j.row.Terminal() {
		// The holder did not go: the job may still run, and nothing marks
		// it as stopped. Cleared here, once, with the attempt, so a stop
		// that follows starts afresh and its own intent stands.
		j.stopping, j.stopIntent, j.timeoutIntent = false, false, false
		j.lockStopOutcome = ""
	}
	a.err = err
	j.stopAttempt = nil
	close(a.done)
	h.mu.Unlock()
	return err
}

// stopHolderOf is the owning stop's holder stop and end: it waits for a
// hand-over in progress, stops j's holder, and ends the job itself when the
// holder went without its exit record. An error means the holder did not go
// (or, for a holder the manager does not know, that an incomplete census
// leaves it unproven that it is gone).
func (h *Hosted) stopHolderOf(j *hostedJob) error {
	h.refreshRemoteCancel(j)
	h.mu.Lock()
	if wait := j.spawned; wait != nil {
		h.mu.Unlock()
		<-wait
		h.mu.Lock()
		if j.row.Terminal() {
			h.mu.Unlock()
			return nil
		}
	}
	holder := j.row.HolderID
	address, token := j.remoteCancelAddress, j.remoteCancelToken
	h.mu.Unlock()
	// The additive controller endpoint owns cancellation through fetch and
	// release. Older held controllers retain their existing stop behavior.
	if address != "" {
		if err := h.cancelRemoteAndWait(j, address, token); err != nil {
			// No completion or heartbeat: the controller/transport is stalled.
			// Escalation remains bounded; the remote census stays unknown.
			h.logf("remote cancellation for %s: %v", j.row.ID, err)
		}
	}
	err := h.opts.Holders.Stop(holder)
	if err != nil && !errors.Is(err, wsholder.ErrUnknownHolder) {
		h.logf("stop job %s: %v", j.row.ID, err)
	}
	h.mu.Lock()
	if j.row.Terminal() {
		h.mu.Unlock()
		return nil
	}
	if err != nil && !errors.Is(err, wsholder.ErrUnknownHolder) {
		// The holder did not go: the job may still run.
		h.mu.Unlock()
		return fmt.Errorf("stop exec job %s: %w", j.row.ID, err)
	}
	if errors.Is(err, wsholder.ErrUnknownHolderIncomplete) {
		// Unknown to the manager is proof of absence only from a census that
		// read every holder: an incomplete one may omit a live holder (an
		// unreadable descriptor), and ending the job here would hide it from
		// the reconciliation that settles it once a scan reads them all. The
		// manager took this answer with its index lookup, so a scan that
		// indexes the holder afterwards cannot turn it into a success. The job
		// stays running; the stop keeps failing until the holder is indexed or
		// a scan completes the census, and can then be retried.
		h.mu.Unlock()
		return fmt.Errorf("stop exec job %s: %w; retry once a scan reads every holder", j.row.ID, err)
	}
	// The holder is gone and its exit record did not arrive first.
	j.row.State = stoppedStateLocked(j)
	defer h.finishScriptCleanup(h.endLocked(j))
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.deliverCompletion(j)
	h.noticeStopped(j)
	h.save(j, row, rev)
	h.runningChanged()
	return nil
}

// Stop stops owner's job id and returns its view after the end.
func (h *Hosted) Stop(owner, id string) (HostedView, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedView{}, err
	}
	if err := h.stop(j, stopByAgent); err != nil {
		return h.view(j, 0), err
	}
	return h.view(j, 0), nil
}

// Write writes data to owner's running job id's stdin, closing it after
// with eof.
func (h *Hosted) Write(owner, id string, data []byte, eof bool) (HostedView, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedView{}, err
	}
	j.writeMu.Lock()
	defer j.writeMu.Unlock()
	h.mu.Lock()
	unknown, holder := j.stdinUnknown, j.row.HolderID
	h.mu.Unlock()
	if unknown {
		// A holder that attached after Start reports its stdin now.
		for _, info := range h.opts.Holders.List().Holders {
			if info.ID == holder {
				h.mu.Lock()
				stdinFromHolderLocked(j, info)
				h.mu.Unlock()
			}
		}
	}
	h.mu.Lock()
	state, running, open, unknown, spawned := j.row.State, !j.row.Terminal(), j.stdinOpen, j.stdinUnknown, j.row.PID != 0
	h.mu.Unlock()
	const openStdinHint = "To feed stdin with exec.write, set stdin_open: true at launch."
	switch {
	case !running:
		return h.view(j, 0), fmt.Errorf("exec job %s has no open stdin: the job is not running (%s). %s", id, state, openStdinHint)
	case !spawned:
		// Its holder runs but the process has not started (an approval
		// may still be pending): the holder's no_child would read as an
		// ended process, so the write waits for the spawn.
		return h.view(j, 0), fmt.Errorf("exec job %s has not started its process yet; retry once it has", id)
	case unknown:
		return h.view(j, 0), fmt.Errorf("exec job %s's stdin state is not known yet: its holder is not attached; retry once it is", id)
	case !open:
		return h.view(j, 0), fmt.Errorf("exec job %s has no open stdin. %s", id, openStdinHint)
	}
	if err := h.opts.Holders.Input(holder, data, eof); err != nil {
		var opErr *wsholder.OpError
		var inErr *wsholder.InputError
		refused := errors.As(err, &opErr)
		accepted := 0
		if errors.As(err, &inErr) {
			accepted = inErr.Accepted
		}
		switch {
		case refused && (opErr.Code == "input_closed" || opErr.Code == "no_child"):
			// The child's stdin is gone (an eof closed it, or the child
			// ended before its exit reached this daemon): no resend helps.
			h.mu.Lock()
			j.stdinOpen = false
			h.mu.Unlock()
			cause := "an earlier eof closed it"
			if opErr.Code == "no_child" {
				cause = "the job's process has ended"
			}
			return h.view(j, 0), fmt.Errorf("exec job %s has no open stdin: %s (the holder took %d of %d bytes)", id, cause, accepted, len(data))
		case refused && opErr.Code == "input_overflow":
			// The child is not reading yet: the eof did not reach it and
			// stdin stays open; a retry resends only what the holder did
			// not take.
			return h.view(j, 0), fmt.Errorf("write to exec job %s: %w; stdin stays open: resend from byte %d of %d", id, err, accepted, len(data))
		case refused:
			return h.view(j, 0), fmt.Errorf("write to exec job %s: %w", id, err)
		case inErr != nil:
			// The connection failed mid-write: the holder may have taken
			// the chunk it was sent.
			return h.view(j, 0), fmt.Errorf("write to exec job %s: %w; check the job before resending from byte %d of %d", id, err, accepted, len(data))
		}
		return h.view(j, 0), fmt.Errorf("write to exec job %s: %w", id, err)
	}
	if eof {
		h.mu.Lock()
		j.stdinOpen = false
		h.mu.Unlock()
	}
	return h.view(j, 0), nil
}

// Get returns owner's job id.
func (h *Hosted) Get(owner, id string) (HostedView, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedView{}, err
	}
	return h.view(j, 0), nil
}

// hostedReadBytes defaults a non-positive read size to HostedPreviewBytes and
// clamps it to ceiling (<= 0: textreader.MaxReadLimit).
func hostedReadBytes(max, ceiling int) int {
	if ceiling <= 0 {
		ceiling = textreader.MaxReadLimit
	}
	if max <= 0 {
		return HostedPreviewBytes
	}
	return min(max, ceiling)
}

// Tail returns the last max bytes of owner's job id's combined output.
func (h *Hosted) Tail(owner, id string, max int) (HostedView, Slice, error) {
	return h.TailWithin(owner, id, max, textreader.MaxReadLimit)
}

// TailWithin is Tail with ceiling (<= 0: textreader.MaxReadLimit) as the
// upper clamp of max; a ws/do inner exec.tail passes its call budget.
func (h *Hosted) TailWithin(owner, id string, max, ceiling int) (HostedView, Slice, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedView{}, Slice{}, err
	}
	return h.view(j, 0), j.out.Tail(StreamCombined, hostedReadBytes(max, ceiling)), nil
}

// ReadSlice reads forward from an absolute byte offset in owner's job id's
// combined output. Evicted bytes clamp the start to the retained window,
// including when only a terminal preview was restored after a restart.
func (h *Hosted) ReadSlice(owner, id string, offset int64, max int) (HostedView, Slice, error) {
	return h.ReadSliceWithin(owner, id, offset, max, textreader.MaxReadLimit)
}

// ReadSliceWithin is ReadSlice with ceiling (<= 0: textreader.MaxReadLimit)
// as the upper clamp of max.
func (h *Hosted) ReadSliceWithin(owner, id string, offset int64, max, ceiling int) (HostedView, Slice, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedView{}, Slice{}, err
	}
	max = hostedReadBytes(max, ceiling)
	return h.view(j, 0), j.out.ReadWithin(StreamCombined, offset, int64(max), int64(max)), nil
}

// Search scans owner's job id's whole retained combined output for re and
// returns the matching lines with their context: the search counterpart of
// Tail's trailing bytes. A negative fromByte starts at the earliest retained
// byte; contextLines clamps to SearchMaxContextLines and maxBytes follows
// Tail's bounds.
func (h *Hosted) Search(owner, id string, re *regexp.Regexp, fromByte int64, contextLines, maxBytes int) (HostedView, SearchResult, error) {
	return h.SearchWithin(owner, id, re, fromByte, contextLines, maxBytes, textreader.MaxReadLimit)
}

// SearchWithin is Search with ceiling (<= 0: textreader.MaxReadLimit) as the
// upper clamp of maxBytes.
func (h *Hosted) SearchWithin(owner, id string, re *regexp.Regexp, fromByte int64, contextLines, maxBytes, ceiling int) (HostedView, SearchResult, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedView{}, SearchResult{}, err
	}
	maxBytes = hostedReadBytes(maxBytes, ceiling)
	return h.view(j, 0), j.out.SearchWithin(StreamCombined, re, fromByte, contextLines, maxBytes, maxBytes), nil
}

// RecoverModelJob reads an associated job from the same owner generation.
// A missing or lost holder leaves the launch's outcome unknown.
func (h *Hosted) RecoverModelJob(owner string, gen uint64, id string) (string, error) {
	view, tail, err := h.Tail(owner, id, HostedPreviewBytes)
	if err != nil {
		return "", err
	}
	if view.Gen != gen || view.State == HostedLost {
		return "", ErrExecNotFound
	}
	var out strings.Builder
	fmt.Fprintf(&out, "exec_id: %s\nstatus: %s\n", view.ID, view.State)
	if view.ExitCode != nil {
		fmt.Fprintf(&out, "exit_code: %d\n", *view.ExitCode)
	}
	if view.Signal != nil {
		fmt.Fprintf(&out, "signal: %d\n", *view.Signal)
	}
	if view.Error != "" {
		fmt.Fprintf(&out, "error: %s\n", view.Error)
	}
	if len(tail.Data) > 0 {
		fmt.Fprintf(&out, "output (bytes %d–%d):\n%s", tail.Start, tail.End, tail.Data)
	}
	return out.String(), nil
}

// Retained returns the whole retained combined output of owner's job id,
// not the preview's last bytes: Start is where the ring's retention begins
// (nonzero once earlier output was evicted).
func (h *Hosted) Retained(owner, id string) (HostedView, Slice, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedView{}, Slice{}, err
	}
	return h.view(j, 0), j.out.Retained(StreamCombined), nil
}

// List returns owner's jobs: the running ones, newest first, then the
// finished ones, last ended first, HostedListMax at most, and how many
// more there were.
func (h *Hosted) List(owner string) ([]HostedView, int) {
	h.mu.Lock()
	var mine []*hostedJob
	for _, j := range h.jobs {
		if j.row.Owner == owner {
			mine = append(mine, j)
		}
	}
	h.mu.Unlock()
	views := make([]HostedView, 0, len(mine))
	for _, j := range mine {
		h.mu.Lock()
		views = append(views, HostedView{HostedJobRow: h.rowLocked(j)})
		h.mu.Unlock()
	}
	sort.Slice(views, func(a, b int) bool {
		ra, rb := views[a].HostedJobRow, views[b].HostedJobRow
		if ra.Terminal() != rb.Terminal() {
			return !ra.Terminal()
		}
		if !ra.Terminal() {
			return ra.StartedAt > rb.StartedAt
		}
		return ra.EndedAt > rb.EndedAt
	})
	more := 0
	if len(views) > HostedListMax {
		more = len(views) - HostedListMax
		views = views[:HostedListMax]
	}
	for i, v := range views {
		v.HostedJobRow = h.shownRow(v.HostedJobRow)
		if v.Terminal() {
			if j := h.job(v.ID); j != nil {
				v.Tails = h.previewTails(j)
			}
		}
		views[i] = h.lockView(v)
	}
	return views, more
}

// LiveCount counts owner's running jobs.
func (h *Hosted) LiveCount(owner string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, j := range h.jobs {
		if j.row.Owner == owner && !j.row.Terminal() {
			n++
		}
	}
	return n
}

// RunningRows returns a copy of every running job's row, whoever owns it
// (the worktree.release check reads their Cwd). It reads memory only and
// leaves the output tails out; a nil h returns none.
func (h *Hosted) RunningRows() []HostedJobRow {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var rows []HostedJobRow
	for _, j := range h.jobs {
		if j.row.Terminal() {
			continue
		}
		row := j.row
		row.Tails = [3][]byte{}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].ID < rows[b].ID })
	return rows
}

func (h *Hosted) job(id string) *hostedJob {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.jobs[id]
}

// Output returns job id's output for a reader of its own (legacy readers).
func (h *Hosted) output(id string) *JobOutput {
	if j := h.job(id); j != nil {
		return j.out
	}
	return nil
}

// owned returns job id when owner owns it.
func (h *Hosted) owned(owner, id string) (*hostedJob, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := strings.TrimSpace(id)
	j := h.jobs[key]
	if j == nil && owner != "" && h.evicted[key].owner == owner {
		return nil, fmt.Errorf("%w: %s (%s)", ErrExecEvicted, id, h.evicted[key].reason)
	}
	if j == nil || owner == "" || j.row.Owner != owner {
		return nil, fmt.Errorf("%w: %s", ErrExecNotFound, id)
	}
	return j, nil
}

func (h *Hosted) view(j *hostedJob, outcome HostedOutcome) HostedView {
	h.mu.Lock()
	v := HostedView{HostedJobRow: h.rowLocked(j), Outcome: outcome}
	h.mu.Unlock()
	v.HostedJobRow = h.shownRow(v.HostedJobRow)
	if v.Terminal() {
		v.Tails = h.previewTails(j)
	}
	return h.lockView(v)
}

func previewCovered(sl Slice) bool {
	return sl.Written == 0 || (sl.End == sl.Written && sl.Evicted <= max(0, sl.Written-HostedPreviewBytes))
}

func previewSlice(s Stream, data []byte, written int64) Slice {
	written = max(written, int64(len(data)))
	start := max(int64(0), written-int64(len(data)))
	return Slice{
		Stream:  s,
		Data:    data,
		Start:   start,
		End:     written,
		Written: written,
		Evicted: start,
	}
}

// previewStreams returns the last HostedPreviewBytes for each requested stream
// without promoting cold chunks into the RAM LRU.
func (h *Hosted) previewStreams(j *hostedJob, streams ...Stream) [3]Slice {
	var out [3]Slice
	if j == nil || j.out == nil {
		for _, s := range streams {
			if s.valid() {
				out[s] = Slice{Stream: s}
			}
		}
		return out
	}
	var missing [3]bool
	needLoad := false
	for _, s := range streams {
		if !s.valid() {
			continue
		}
		sl := j.out.TailResident(s, HostedPreviewBytes)
		out[s] = sl
		if !previewCovered(sl) {
			missing[s] = true
			needLoad = true
		}
	}
	if !needLoad {
		return out
	}
	if lazy, ok := h.opts.Store.(LazyHostedStore); ok && (j.restoredTerminal || j.previewStored.Load()) {
		if tails, err := lazy.LoadTails(j.row.ID); err == nil {
			for s, miss := range missing {
				if miss {
					out[s] = h.rings.maskStored(previewSlice(Stream(s), tails[s], out[s].Written))
				}
			}
			return out
		}
	}
	for s, miss := range missing {
		if miss {
			out[s] = j.out.Tail(Stream(s), HostedPreviewBytes)
		}
	}
	return out
}

func (h *Hosted) previewTail(j *hostedJob, s Stream) Slice {
	return h.previewStreams(j, s)[s]
}

func (h *Hosted) previewTails(j *hostedJob) [3][]byte {
	slices := h.previewStreams(j, StreamCombined, StreamStdout, StreamStderr)
	return [3][]byte{slices[0].Data, slices[1].Data, slices[2].Data}
}

// StopOwner stops every running job of owner, each with its whole process
// group, and returns once they ended. A stop sends no completion notice.
// The error names each job whose holder did not go (it may still run).
func (h *Hosted) StopOwner(owner string) error {
	if h == nil || owner == "" {
		return nil
	}
	h.mu.Lock()
	var jobs []*hostedJob
	for _, j := range h.jobs {
		if j.row.Owner == owner && !j.row.Terminal() {
			jobs = append(jobs, j)
		}
	}
	h.mu.Unlock()
	var errs []error
	for _, j := range jobs {
		if err := h.stop(j, stopByAgent); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// FenceOwner refuses owner's new jobs until UnfenceOwner; a job already
// past admission but not started fails its start.
func (h *Hosted) FenceOwner(owner string) {
	if h == nil || owner == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ownerFences == nil {
		h.ownerFences = map[string]bool{}
	}
	h.ownerFences[owner] = true
}

// UnfenceOwner lets owner own new jobs again.
func (h *Hosted) UnfenceOwner(owner string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.ownerFences, owner)
}

// within reports whether path is root or lies beneath it.
func within(root, path string) bool {
	if path == "" {
		return false
	}
	rel, err := filepath.Rel(root, filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// rootForms are root's spellings a job row may carry: as given and as
// resolvePath sees it (a temp directory under /var is /private/var on
// macOS; a junction is its target on Windows). The candidate side of every
// fence and live-job count, resolved by the same resolver as the job side
// (admittedPlaces) so both compare in one form. A file lookup, on the
// release and acquire paths only.
func rootForms(root string) []string {
	root = filepath.Clean(root)
	forms := []string{root}
	if real, err := resolvePath(root); err == nil && real != root {
		forms = append(forms, real)
	}
	return forms
}

// admittedPlaces are a job's root and working directory as resolvePath
// sees them, always filled when err is nil (equal to the recorded spelling
// where no link intervenes); realCwd is "" only for an empty cwd. A working
// directory reached through a link passed only a lexical containment check,
// so the process may run inside another worktree than either recorded path
// names. Taken once per job, at admission: a fence matches the job in
// either spelling with no file lookup of its own, and the process starts
// in the place admission checked. A path that cannot be resolved is an
// error, and the launch is refused: its spelling is unchecked, and could
// appear as a link into a worktree fenced before the process starts. So is
// a working directory whose resolved place has no ordinary spelling to
// start the process in (checkOrdinarySpelling); the root, never spawned
// in, needs none. One lookup when the two are the same path, two
// otherwise.
func admittedPlaces(root, cwd string) (realRoot, realCwd string, err error) {
	root = filepath.Clean(root)
	if realRoot, err = resolvePath(root); err != nil {
		return "", "", fmt.Errorf("exec: the worktree root %q cannot be resolved, so the launch is refused: %w", root, err)
	}
	switch {
	case cwd == "":
		return realRoot, "", nil
	case filepath.Clean(cwd) == root:
		realCwd = realRoot
	default:
		if realCwd, err = resolvePath(filepath.Clean(cwd)); err != nil {
			return "", "", fmt.Errorf("exec: the working directory %q cannot be resolved, so the launch is refused: %w", cwd, err)
		}
	}
	if err = checkOrdinarySpelling(realCwd); err != nil {
		return "", "", fmt.Errorf("exec: the working directory %q cannot be resolved, so the launch is refused: %w", cwd, err)
	}
	return realRoot, realCwd, nil
}

// restoredPlaces are admittedPlaces for a running row an older daemon
// stored without them: its process already runs, so a path that no longer
// resolves keeps only its recorded spelling ("" here).
func restoredPlaces(root, cwd string) []string {
	var places []string
	if real, err := resolvePath(filepath.Clean(root)); err == nil {
		places = append(places, real)
	}
	if cwd != "" {
		if real, err := resolvePath(filepath.Clean(cwd)); err == nil {
			places = append(places, real)
		}
	}
	return places
}

// placesIn reports whether one of a job's places lies in one of a
// worktree's forms.
func placesIn(forms, places []string) bool {
	for _, form := range forms {
		for _, p := range places {
			if within(form, p) {
				return true
			}
		}
	}
	return false
}

// jobIn reports whether j runs in one of a worktree's forms, by its
// recorded root and working directory or their resolved spellings (from
// admission, or from restore for a row an older daemon wrote).
func jobIn(forms []string, j *hostedJob) bool {
	return placesIn(forms, []string{j.row.Root, j.row.Cwd, j.row.RealRoot, j.row.RealCwd}) || placesIn(forms, j.real)
}

// fencedRootLocked is the fenced worktree j would run in, "" when none,
// and the reason its fence gives. Under mu.
func (h *Hosted) fencedRootLocked(j *hostedJob) (root, reason string) {
	for root, fence := range h.rootFences {
		if jobIn(fence.forms, j) {
			return root, fence.holds.reason()
		}
	}
	return "", ""
}

// LiveIn counts the running jobs whose root or working directory lies in
// worktree root.
func (h *Hosted) LiveIn(root string) int {
	if h == nil {
		return 0
	}
	forms := rootForms(root)
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.liveInLocked(forms)
}

func (h *Hosted) liveInLocked(forms []string) int {
	n := 0
	for _, j := range h.jobs {
		if !j.row.Terminal() && jobIn(forms, j) {
			n++
		}
	}
	return n
}

// FenceRoot reserves worktree root for a release or removal: it refuses
// while a job runs there, and otherwise refuses new jobs there until the
// returned unfence runs. One lock orders it with job admission, so no job
// slips in between the check and the release.
func (h *Hosted) FenceRoot(root string) (unfence func(), err error) {
	return h.FenceRootAs(root, FenceReleasing)
}

// FenceRootAs is FenceRoot whose refusal of a new job names reason
// (FenceReleasing, FenceAcquiring); while fences with different reasons
// overlap, the refusal names the latest one still held.
func (h *Hosted) FenceRootAs(root, reason string) (unfence func(), err error) {
	if h == nil {
		return func() {}, nil
	}
	forms := rootForms(root)
	root = forms[0]
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := h.liveInLocked(forms); n > 0 {
		return nil, fmt.Errorf("%d exec job(s) still run in it; exec.list and exec.stop must be used in each owning conversation; have each owning conversation stop its jobs (for a child-owned job, ask the child), or let them finish, first", n)
	}
	if h.rootFences == nil {
		h.rootFences = map[string]*rootFence{}
	}
	if h.rootFences[root] == nil {
		h.rootFences[root] = &rootFence{forms: forms}
	}
	hold := &fenceHold{reason: reason}
	h.rootFences[root].holds = append(h.rootFences[root].holds, hold)
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if f := h.rootFences[root]; f != nil {
				if f.holds = f.holds.drop(hold); len(f.holds) == 0 {
					delete(h.rootFences, root)
				}
			}
		})
	}, nil
}

// rootFence is one reserved worktree: its spellings and the reservations
// holding it, oldest first.
type rootFence struct {
	forms []string
	holds fenceHolds
}

// fenceHold is one fence on a worktree and why it was taken (the wording
// of the refusal it causes).
type fenceHold struct{ reason string }

// fenceHolds are the fences live on one worktree, oldest first.
type fenceHolds []*fenceHold

// reason is the latest live fence's reason, so a refusal never names a
// fence already lifted.
func (hs fenceHolds) reason() string {
	if len(hs) == 0 {
		return ""
	}
	return hs[len(hs)-1].reason
}

// drop removes hold, keeping the others in order.
func (hs fenceHolds) drop(hold *fenceHold) fenceHolds {
	for i, have := range hs {
		if have == hold {
			return append(hs[:i:i], hs[i+1:]...)
		}
	}
	return hs
}
