// curl_job.go runs ws/curl transfers for conversations: an RPC waits a bounded
// window for one, which then detaches and ends with a completion notice.
// Nothing here is persisted, and a transfer is never sent twice.
//
// Lock order: curlJobState.mu is a leaf. Nothing blocking, no callback, and no
// other lock runs under it, so any path (a conversation's loop included) may
// take it. Only stopCurlJobs, CurlStop and finishCurlJobs wait for a job, and
// none of them may run in a conversation's loop.
package wsagent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

const (
	curlOwnerActiveCap  = 2
	curlGlobalActiveCap = 8
	// A job stays open until its notice is settled. These caps bound the
	// notices a broken inbox or a terminal handoff can leave waiting.
	curlOwnerOpenCap  = 8
	curlGlobalOpenCap = 64

	curlOwnerRetainedCap    = 8
	curlGlobalRetainedCap   = 32
	curlOwnerRetainedBytes  = 16 << 20
	curlGlobalRetainedBytes = 64 << 20
	// curlJobOverhead charges the bookkeeping beside the encoded result.
	curlJobOverhead = 512

	curlResultTTL      = 5 * time.Minute
	curlMaxWait        = 5 * time.Minute
	curlCheckEvery     = time.Second
	curlNoticeRetryMin = 2 * time.Second
	curlNoticeRetryMax = time.Minute
	curlStopWait       = 10 * time.Second
)

// The states of a curl job.
const (
	// CurlJobPending answers a request that waits for an approval. No job
	// exists and nothing was sent.
	CurlJobPending   = "pending"
	CurlJobRunning   = "running"
	CurlJobCompleted = "completed"
	CurlJobFailed    = "failed"
	CurlJobTimedOut  = "timed_out"
	CurlJobStopped   = "stopped"
)

// ErrCurlJobLost answers every ID the conversation cannot read, whatever the
// reason, so it never reveals another conversation's job.
var ErrCurlJobLost = errors.New("curl job is lost: its ID is unknown here, or its result expired, was evicted, or ended with a daemon restart. The request was not sent again; it may already have reached the server")

// curlCancel is why the runner ended a transfer or withheld its response, and
// the state that gives it. text is the runner's own, so notices and audits may
// quote it; revoked is the transfer's refusal, which only the result carries.
type curlCancel struct {
	state, text string
	revoked     error
}

func (e *curlCancel) Error() string {
	if e.revoked != nil {
		return e.text + ": " + e.revoked.Error()
	}
	return e.text
}

func (e *curlCancel) Unwrap() error {
	if e.revoked != nil {
		return e.revoked
	}
	return context.Canceled
}

var (
	errCurlStopped  = &curlCancel{state: CurlJobStopped, text: "the HTTP request was stopped"}
	errCurlCall     = &curlCancel{state: CurlJobStopped, text: "the HTTP request was stopped because its tool call ended"}
	errCurlShutdown = &curlCancel{state: CurlJobFailed, text: "the daemon shut down during the HTTP request; it was not sent again and may already have reached the server"}
	errCurlFinished = &curlCancel{state: CurlJobStopped, text: "the HTTP request ended"}
)

// curlJobState owns the in-memory jobs. open and retained are hard-bounded by
// the caps above, so scanning them costs less than keeping counters in step.
type curlJobState struct {
	mu   sync.Mutex
	seq  uint64
	jobs map[string]*curlJob // readable by ID: running, or terminal and retained
	// open holds each job from admission until its notice settled (at once
	// for one that never detached).
	open     map[*curlJob]struct{}
	retained []*curlJob // terminal results, oldest first
	fenced   map[string]bool
	// preflights counts, by conversation, the requests that read their files
	// before admission. They take the same slots as running jobs.
	preflights map[string]int
	treeFenced map[string]int
	closed     bool
	quit       chan struct{} // closed with closed
	wg         sync.WaitGroup
}

type curlJob struct {
	id, owner string
	gen, seq  uint64
	started   time.Time
	ctx       context.Context
	cancel    context.CancelCauseFunc
	done      chan struct{} // the transfer settled and was audited
	released  chan struct{} // left open; no later notice
	wake      chan struct{} // closed with suppressed
	gone      chan struct{} // closed once the retained result is dropped

	// Under curlJobState.mu.
	detached   bool // the caller got the ID, so a notice is owed
	terminal   bool
	suppressed bool // a tree stop or a close withdrew the notice
	dropped    bool // the owner's open generation is over
	meta       CurlJobMetadata
	encoded    []byte // the retained result, charged as it is held
	expires    time.Time

	// The outcome of a job that never detached; read after done.
	result CurlJobResult
	err    error
}

func (j *curlJob) runningResult(now time.Time) CurlJobResult {
	return CurlJobResult{
		CurlResponse: wsdashboard.CurlResponse{Headers: map[string]string{}, DurationMS: now.Sub(j.started).Milliseconds()},
		State:        CurlJobRunning, JobID: j.id,
	}
}

func (j *curlJob) metadataLocked(now time.Time) CurlJobMetadata {
	if j.terminal {
		return j.meta
	}
	return CurlJobMetadata{JobID: j.id, State: CurlJobRunning, DurationMS: now.Sub(j.started).Milliseconds()}
}

// RunCurlJob sends one request for a conversation and waits up to req.Wait.
// A request still running then detaches: the result has state running and the
// job ID, and a completion notice follows. A zero wait always detaches.
//
// An error with an empty State means nothing was admitted: nothing was sent,
// and req.Audit never runs. With any State, req.Audit runs exactly once at
// settlement, which may follow the return when ctx ended first. ctx bounds only
// the wait; its end before detachment stops the request, afterwards nothing.
// State pending means the request needs an approval first: no job exists.
func (r *Runner) RunCurlJob(ctx context.Context, req CurlJobRequest) (CurlJobResult, error) {
	if req.Owner == "" || req.Prepare == nil {
		return CurlJobResult{}, badRequest("curl requires an owning conversation and a prepared transfer")
	}
	if err := ctx.Err(); err != nil {
		return CurlJobResult{}, err
	}
	session, err := r.curlJobSession(req.Owner, req.OpenGen)
	if err != nil {
		return CurlJobResult{}, err
	}
	var asked wsdashboard.CurlAudit
	if ask := session.RequestApproval; ask != nil {
		session.RequestApproval = func(a wsdashboard.CurlApproval) (wsdashboard.CurlApprovalResult, error) {
			asked = curlApprovalAudit(a.Facts)
			return ask(a)
		}
	}
	transfer, err := req.Prepare(session, req.Request)
	if err != nil {
		return CurlJobResult{}, err
	}
	if transfer.Check == nil || transfer.Run == nil {
		return CurlJobResult{}, errors.New("curl transfer is unavailable")
	}
	// The call may have ended while it prepared: then nothing is sent.
	if err := ctx.Err(); err != nil {
		return CurlJobResult{}, err
	}
	release := func() {}
	if transfer.Preflight != nil {
		var pending string
		pending, release, err = r.preflightCurl(ctx, req.Owner, transfer.Preflight)
		if err != nil {
			return CurlJobResult{}, err
		}
		if pending != "" {
			res := CurlJobResult{CurlResponse: wsdashboard.CurlResponse{Headers: map[string]string{}}, State: CurlJobPending, ApprovalID: pending}
			if req.Audit != nil {
				req.Audit(CurlJobResult{State: CurlJobPending, ApprovalID: pending}, asked)
			}
			return res, nil
		}
	}
	wait := min(max(req.Wait, 0), curlMaxWait)
	j, err := r.admitCurlJob(req.Owner, req.OpenGen, wait == 0, transfer.Preflight != nil)
	if err != nil {
		release()
		return CurlJobResult{}, err
	}
	if wait == 0 {
		// The hold must be visible before the caller's turn can end.
		r.notifyWebResearchChanged()
		go r.transferCurlJob(j, transfer, req.Audit, release)
		return j.runningResult(j.started), nil
	}
	go r.transferCurlJob(j, transfer, req.Audit, release)
	window, stopWindow := r.opts.Timer(wait)
	defer stopWindow()
	for {
		select {
		case <-j.done:
			return j.result, j.err
		case <-window:
			if r.detachCurlJob(j) {
				r.notifyWebResearchChanged()
				return j.runningResult(r.opts.Now()), nil
			}
			// It settled, or its conversation may no longer be given the
			// job: done follows.
			window = nil
		case <-ctx.Done():
			select {
			case <-j.done:
				return j.result, j.err
			default:
			}
			j.cancel(errCurlCall)
			return CurlJobResult{CurlResponse: wsdashboard.CurlResponse{Headers: map[string]string{}}, State: CurlJobStopped, Error: errCurlCall.text}, ctx.Err()
		}
	}
}

// refusalLocked says why owner may start no request now.
func (s *curlJobState) refusalLocked(owner string) error {
	if err := s.fenceRefusalLocked(owner); err != nil {
		return err
	}
	var active, ownerActive, ownerOpen int
	for j := range s.open {
		if !j.terminal {
			active++
		}
		if j.owner == owner {
			ownerOpen++
			if !j.terminal {
				ownerActive++
			}
		}
	}
	for id, n := range s.preflights {
		active += n
		if id == owner {
			ownerActive += n
		}
	}
	switch {
	case ownerActive >= curlOwnerActiveCap:
		return badRequest("curl concurrency limit reached: this session already has %d requests running; wait for one or stop it with ws/curl.stop", curlOwnerActiveCap)
	case active >= curlGlobalActiveCap:
		return badRequest("curl concurrency limit reached: all sessions together already have %d requests running; retry shortly", curlGlobalActiveCap)
	case ownerOpen >= curlOwnerOpenCap || len(s.open) >= curlGlobalOpenCap:
		return badRequest("too many finished HTTP requests still wait to be reported; retry once their notices are delivered")
	}
	return nil
}

// reserveCurlPreflight takes a request slot for a preflight, so prepared files
// in memory stay within the caps for running requests.
func (r *Runner) reserveCurlPreflight(owner string) error {
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refusalLocked(owner); err != nil {
		return err
	}
	if s.preflights == nil {
		s.preflights = map[string]int{}
	}
	s.preflights[owner]++
	return nil
}

func (r *Runner) dropCurlPreflight(owner string) {
	r.curlJobs.mu.Lock()
	defer r.curlJobs.mu.Unlock()
	r.curlJobs.dropPreflightLocked(owner)
}

func (s *curlJobState) dropPreflightLocked(owner string) {
	if s.preflights[owner]--; s.preflights[owner] <= 0 {
		delete(s.preflights, owner)
	}
}

// curlFenceRefusal refuses owner while a close or a stop fences it.
func (r *Runner) curlFenceRefusal(owner string) error {
	r.curlJobs.mu.Lock()
	defer r.curlJobs.mu.Unlock()
	return r.curlJobs.fenceRefusalLocked(owner)
}

func (s *curlJobState) fenceRefusalLocked(owner string) error {
	if s.closed {
		return badRequest("curl is unavailable while the daemon is closing")
	}
	if s.fenced[owner] || s.treeFenced[owner] > 0 {
		return badRequest("the session is stopping, so it starts no HTTP request; retry once it is open again")
	}
	return nil
}

// admitCurlJob registers a job. preflighted takes over the slot its preflight
// held, also when it refuses the job.
func (r *Runner) admitCurlJob(owner string, gen uint64, detached, preflighted bool) (*curlJob, error) {
	now := r.opts.Now()
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	if preflighted {
		s.dropPreflightLocked(owner)
	}
	if err := s.refusalLocked(owner); err != nil {
		return nil, err
	}
	if s.jobs == nil {
		s.jobs, s.open = map[string]*curlJob{}, map[*curlJob]struct{}{}
		s.quit = make(chan struct{})
	}
	s.seq++
	// Independent of the RPC: only the runner ends a job.
	ctx, cancel := context.WithCancelCause(context.Background())
	j := &curlJob{
		id: "curl_" + newReportID(), owner: owner, gen: gen, seq: s.seq, started: now, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), released: make(chan struct{}), wake: make(chan struct{}), gone: make(chan struct{}),
		detached: detached,
	}
	s.jobs[j.id] = j
	s.open[j] = struct{}{}
	s.wg.Add(1)
	return j, nil
}

// detachCurlJob gives the job to its conversation, unless it already settled,
// a stop or close withdrew it, or the conversation may not use curl now; the
// waiting call then reports the end itself. An ended j.ctx is no obstacle: the
// transfer may still unwind, and its last check or audit may be slow, longer
// than the call agreed to wait.
func (r *Runner) detachCurlJob(j *curlJob) bool {
	owner, refusal := r.curlAuthority(j.owner)
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	if refusal != "" || owner.rec.OpenGen != j.gen || j.terminal || j.suppressed {
		return false
	}
	j.detached = true
	return true
}

// transferCurlJob sends the request and settles the job. The transfer, with
// the request inputs it holds, and the audit callback die with this goroutine;
// waiting out the notice and the retention is another one's work. release ends
// a consumed approval after the last check that relies on it.
func (r *Runner) transferCurlJob(j *curlJob, transfer wsdashboard.CurlTransfer, audit func(CurlJobResult, wsdashboard.CurlAudit), release func()) {
	defer r.curlJobs.wg.Done()
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		r.watchCurlAuthority(j, transfer.Check)
	}()
	out, sent, err := transfer.Run(j.ctx)
	cause := context.Cause(j.ctx)
	j.cancel(errCurlFinished)
	<-watched
	var revoked error
	if err == nil {
		revoked = transfer.Check()
	}
	res, err := curlOutcome(out, err, cause, revoked)
	if audit != nil {
		// Metadata only, so no callback can record what a server returned.
		report := res
		report.JobID, report.Headers, report.Body, report.Hint = j.id, nil, "", ""
		report.Error = curlMetadataError(err)
		audit(report, sent)
		if err == nil && revoked == nil {
			// The audit may take long. It told how the transfer ended; a
			// revocation meanwhile still withholds the response.
			if revoked = transfer.Check(); revoked != nil {
				res, err = curlOutcome(out, nil, cause, revoked)
			}
		}
	}
	release()
	r.settleCurlJob(j, res, err)
}

// watchCurlAuthority ends a transfer whose session, authority or slot was
// revoked, also while it blocks on the network.
func (r *Runner) watchCurlAuthority(j *curlJob, check func() error) {
	for {
		tick, stop := r.opts.Timer(curlCheckEvery)
		select {
		case <-j.ctx.Done():
			stop()
			return
		case <-tick:
			if err := check(); err != nil {
				j.cancel(&curlCancel{state: CurlJobFailed, text: "the HTTP request was ended because its authorization changed", revoked: err})
				return
			}
		}
	}
}

// curlOutcome classifies an ended transfer. The transfer's own success wins
// over a cancellation that lost the race: a published file is reported as
// completed, never as stopped. Only a successful transfer whose authorization
// held throughout hands over what the server sent, an HTTP error included.
func curlOutcome(out wsdashboard.CurlResponse, err, cause, revoked error) (CurlJobResult, error) {
	var why *curlCancel
	canceled := errors.As(cause, &why)
	if canceled && revoked == nil {
		// Access that came back since does not undo the revocation.
		revoked = why.revoked
	}
	res := CurlJobResult{CurlResponse: out, State: CurlJobCompleted}
	if err == nil && revoked == nil {
		return res, nil
	}
	res.Headers, res.Body, res.Hint = map[string]string{}, "", ""
	switch {
	case err == nil && out.OutputPath != "":
		return res, nil
	case err == nil:
		// The request took effect, so say so.
		res.State = CurlJobFailed
		err = &curlCancel{state: CurlJobFailed, revoked: revoked,
			text: fmt.Sprintf("the server answered with HTTP status %d, but the response is withheld because the request's authorization changed", out.Status)}
	case errors.Is(err, context.DeadlineExceeded):
		res.State = CurlJobTimedOut
	case canceled && errors.Is(err, context.Canceled):
		res.State, err = why.state, why
	default:
		res.State = CurlJobFailed
	}
	res.Error = err.Error()
	return res, err
}

// curlMetadataError is the reason notices and audits give. It never quotes the
// transfer's own error, which only the result carries.
func curlMetadataError(err error) string {
	var why *curlCancel
	switch {
	case err == nil:
		return ""
	case errors.As(err, &why):
		return why.text
	case errors.Is(err, context.DeadlineExceeded):
		return "the HTTP request timed out"
	default:
		return "the HTTP request failed"
	}
}

func (r *Runner) settleCurlJob(j *curlJob, res CurlJobResult, err error) {
	s := &r.curlJobs
	s.mu.Lock()
	if !j.detached {
		j.terminal, j.result, j.err = true, res, err
		delete(s.jobs, j.id)
		delete(s.open, j)
		s.mu.Unlock()
		close(j.done)
		close(j.released)
		return
	}
	s.mu.Unlock()
	// Detachment is final, so the rest needs no second look at it. The
	// encoded form is what is retained: its length is the memory it takes.
	res.JobID = j.id
	encoded, encodeErr := json.Marshal(res)
	if encodeErr != nil {
		fmt.Fprintf(r.opts.Log, "%s: retain result: %v\n", j.id, encodeErr)
	}
	notice := curlNoticeText(res, curlMetadataError(err))
	now := r.opts.Now()
	s.mu.Lock()
	j.terminal = true
	j.meta = CurlJobMetadata{JobID: j.id, State: res.State, Status: res.Status, Bytes: res.Bytes, DurationMS: res.DurationMS}
	if j.dropped || encodeErr != nil {
		s.evictLocked(j)
	} else {
		j.encoded = encoded
		s.retainLocked(j, now)
	}
	s.wg.Add(1)
	s.mu.Unlock()
	close(j.done)
	go r.reportCurlJob(j, notice)
}

// reportCurlJob delivers the notice, releases the conversation's hold, then
// keeps the result for its lifetime.
func (r *Runner) reportCurlJob(j *curlJob, notice string) {
	s := &r.curlJobs
	defer s.wg.Done()
	open := r.deliverCurlNotice(j, notice)
	expires := r.opts.Now().Add(curlResultTTL)
	s.mu.Lock()
	delete(s.open, j)
	if open {
		j.expires = expires
	} else {
		s.evictLocked(j)
	}
	s.mu.Unlock()
	// The notice is in the inbox now, so the conversation stays awake for
	// it; only then may the hold go.
	r.notifyWebResearchChanged()
	close(j.released)
	expired, stop := r.opts.Timer(curlResultTTL)
	defer stop()
	select {
	case <-expired:
		s.mu.Lock()
		s.evictLocked(j)
		s.mu.Unlock()
	case <-j.gone:
	case <-s.quit:
	}
}

// deliverCurlNotice admits the notice once, retrying while the session cannot
// take it. It reports whether the conversation that owns the job still exists.
// A shutdown ends the retries with one last attempt.
func (r *Runner) deliverCurlNotice(j *curlJob, notice string) bool {
	s := &r.curlJobs
	delay, last := curlNoticeRetryMin, false
	for {
		s.mu.Lock()
		dropped, suppressed := j.dropped, j.suppressed
		s.mu.Unlock()
		if dropped || suppressed {
			return !dropped
		}
		out, err := r.AdmitCompletion(j.owner, j.gen, wsinbox.ExecEventPrefix+j.id+":exit", notice)
		switch {
		case err != nil:
			fmt.Fprintf(r.opts.Log, "%s: completion notice: %v\n", j.id, err)
		case out == CompletionAccepted, out == CompletionDuplicate:
			return true
		case out == CompletionSuppressed:
			return false
		}
		if last {
			fmt.Fprintf(r.opts.Log, "%s: completion notice dropped: the daemon is closing\n", j.id)
			return false
		}
		retry, stop := r.opts.Timer(delay)
		select {
		case <-retry:
		case <-j.wake:
		case <-s.quit:
			last = true
		}
		stop()
		delay = min(delay*2, curlNoticeRetryMax)
	}
}

// curlNoticeText is metadata only: a response can carry new credentials, and
// the inbox is persisted.
func curlNoticeText(res CurlJobResult, reason string) string {
	raw, _ := json.Marshal(struct {
		CurlJobMetadata
		OutputPath string `json:"output_path,omitempty"`
		Error      string `json:"error,omitempty"`
	}{CurlJobMetadata{JobID: res.JobID, State: res.State, Status: res.Status, Bytes: res.Bytes, DurationMS: res.DurationMS}, res.OutputPath, reason})
	return "[ws curl] " + string(raw) + "\nRead the response soon with ws/curl.result; it is kept in memory for a few minutes only."
}

// retainLocked makes room in the affected scope and keeps j's result. One that
// exceeds a whole budget is dropped, never cut.
func (s *curlJobState) retainLocked(j *curlJob, now time.Time) {
	size := j.retainedSize()
	if size > curlOwnerRetainedBytes {
		s.evictLocked(j)
		return
	}
	for _, old := range slices.Clone(s.retained) {
		if old.expiredLocked(now) {
			s.evictLocked(old)
		}
	}
	s.makeRoomLocked(j.owner, curlOwnerRetainedCap, curlOwnerRetainedBytes-size)
	s.makeRoomLocked("", curlGlobalRetainedCap, curlGlobalRetainedBytes-size)
	s.retained = append(s.retained, j)
}

// makeRoomLocked evicts the oldest results of owner (any owner when "") until
// one more entry fits under entries, and the rest hold at most room bytes.
func (s *curlJobState) makeRoomLocked(owner string, entries int, room int64) {
	var scope []*curlJob
	var held int64
	for _, j := range s.retained {
		if owner == "" || j.owner == owner {
			scope = append(scope, j)
			held += j.retainedSize()
		}
	}
	for len(scope) >= entries || held > room {
		held -= scope[0].retainedSize()
		s.evictLocked(scope[0])
		scope = scope[1:]
	}
}

func (j *curlJob) retainedSize() int64 { return int64(len(j.encoded)) + curlJobOverhead }

// expiredLocked also answers between the deadline and its timer.
func (j *curlJob) expiredLocked(now time.Time) bool {
	return !j.expires.IsZero() && !now.Before(j.expires)
}

// evictLocked forgets a terminal job's result; its ID reads as lost. It is
// idempotent.
func (s *curlJobState) evictLocked(j *curlJob) {
	if s.jobs[j.id] != j {
		return
	}
	delete(s.jobs, j.id)
	s.retained = slices.DeleteFunc(s.retained, func(k *curlJob) bool { return k == j })
	j.encoded = nil
	close(j.gone)
}

// findLocked resolves an ID its own conversation was given.
func (s *curlJobState) findLocked(owner string, gen uint64, id string, now time.Time) (*curlJob, error) {
	j := s.jobs[id]
	if j == nil || !j.detached || j.owner != owner || j.gen != gen || j.dropped || j.expiredLocked(now) {
		return nil, ErrCurlJobLost
	}
	return j, nil
}

// CurlResult returns a running envelope, or the retained response with its
// terminal state. owner and gen come from the authenticated binding. Reading
// does not extend the retention.
func (r *Runner) CurlResult(owner string, gen uint64, id string) (CurlJobResult, error) {
	now := r.opts.Now()
	s := &r.curlJobs
	s.mu.Lock()
	j, err := s.findLocked(owner, gen, id, now)
	if err != nil {
		s.mu.Unlock()
		return CurlJobResult{}, err
	}
	terminal, encoded := j.terminal, j.encoded
	s.mu.Unlock()
	if !terminal {
		return j.runningResult(now), nil
	}
	var res CurlJobResult
	if err := json.Unmarshal(encoded, &res); err != nil {
		return CurlJobResult{}, fmt.Errorf("read curl result: %w", err)
	}
	return res, nil
}

// CurlList returns the conversation's running and retained jobs, oldest first.
func (r *Runner) CurlList(owner string, gen uint64) ([]CurlJobMetadata, error) {
	now := r.opts.Now()
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	var jobs []*curlJob
	for id := range s.jobs {
		if j, err := s.findLocked(owner, gen, id, now); err == nil {
			jobs = append(jobs, j)
		}
	}
	slices.SortFunc(jobs, func(a, b *curlJob) int { return cmp.Compare(a.seq, b.seq) })
	out := make([]CurlJobMetadata, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.metadataLocked(now))
	}
	return out, nil
}

// CurlStop cancels a running job and returns its resulting state: completed
// when the transfer (a published file included) ended first, running when it
// still unwinds after curlStopWait. The job's one notice follows either way:
// it is what ends the conversation's hold and starts the result's lifetime. A
// terminal job is returned unchanged.
func (r *Runner) CurlStop(owner string, gen uint64, id string) (CurlJobMetadata, error) {
	s := &r.curlJobs
	s.mu.Lock()
	j, err := s.findLocked(owner, gen, id, r.opts.Now())
	if err != nil || j.terminal {
		defer s.mu.Unlock()
		if err != nil {
			return CurlJobMetadata{}, err
		}
		return j.meta, nil
	}
	j.cancel(errCurlStopped)
	s.mu.Unlock()
	late, stop := r.opts.Timer(curlStopWait)
	defer stop()
	select {
	case <-j.done:
	case <-late:
	}
	now := r.opts.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	return j.metadataLocked(now), nil
}

// addCurlJobCounts adds the detached jobs to both owner views, which must be
// the copies mergeWebResearchCounts returned.
func (r *Runner) addCurlJobCounts(next, nextAgent map[string]int) {
	for id, n := range r.curlJobOwners(true) {
		next[id] += n
		nextAgent[id] += n
	}
}

// inDaemonRunningOwners counts the jobs this process itself runs for each
// conversation, web research and curl, including the ones an RPC still waits on,
// and its waiting approval requests.
func (r *Runner) inDaemonRunningOwners() map[string]int {
	counts := r.webResearchRunningOwners()
	for id, n := range r.curlJobOwners(false) {
		counts[id] += n
	}
	r.addApprovalCounts(counts)
	return counts
}

// curlJobOwners counts the open jobs by conversation: every one, or only the
// detached ones, which hold their conversation awake.
func (r *Runner) curlJobOwners(detachedOnly bool) map[string]int {
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[string]int{}
	for j := range s.open {
		if j.detached || !detachedOnly {
			counts[j.owner]++
		}
	}
	if !detachedOnly {
		for id, n := range s.preflights {
			counts[id] += n
		}
	}
	return counts
}

func (s *curlJobState) suppressLocked(j *curlJob) {
	if !j.suppressed {
		j.suppressed = true
		close(j.wake)
	}
	j.cancel(errCurlStopped)
}

// stopCurlJobs cancels owner's requests, withdraws the notices not delivered
// yet, and returns once no notice can follow. Results stay readable while the
// conversation stays open. Its approval requests end the same way.
func (r *Runner) stopCurlJobs(owner string) {
	r.stopApprovals(owner)
	s := &r.curlJobs
	s.mu.Lock()
	var jobs []*curlJob
	for j := range s.open {
		if j.owner == owner {
			s.suppressLocked(j)
			jobs = append(jobs, j)
		}
	}
	s.mu.Unlock()
	for _, j := range jobs {
		<-j.released
	}
}

// dropCurlJobs ends everything of owner admitted before open generation gen,
// which its close just started. It never waits, so the closing loop may call it.
// The approvals owner asked for end too, and those it was asked for move on.
func (r *Runner) dropCurlJobs(owner string, gen uint64) {
	r.withdrawApprovals(owner, gen)
	r.approverLost(owner, gen, "", nil)
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	for j := range s.open {
		if j.owner == owner && j.gen < gen {
			j.dropped = true
			s.suppressLocked(j)
		}
	}
	for _, j := range slices.Clone(s.retained) {
		if j.owner == owner && j.gen < gen {
			s.evictLocked(j)
		}
	}
}

// fenceCurlJobs refuses new requests of ids until unfenceCurlJobs. fenceExec
// writes it together with the web research fence, whose bookkeeping decides
// which operation lifts both.
func (r *Runner) fenceCurlJobs(ids []string) {
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fenced == nil {
		s.fenced = map[string]bool{}
	}
	for _, id := range ids {
		s.fenced[id] = true
	}
}

func (r *Runner) unfenceCurlJobs(id string) {
	s := &r.curlJobs
	s.mu.Lock()
	delete(s.fenced, id)
	s.mu.Unlock()
}

// fenceCurlJobsTree is the reversible tree-stop fence, counted per operation
// and apart from the close fence. It returns the jobs open at the fence.
func (r *Runner) fenceCurlJobsTree(ids []string) (map[string]int, func()) {
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.treeFenced == nil {
		s.treeFenced = map[string]int{}
	}
	fenced := map[string]bool{}
	for _, id := range ids {
		if id != "" && !fenced[id] {
			fenced[id] = true
			s.treeFenced[id]++
		}
	}
	live := map[string]int{}
	for j := range s.open {
		if fenced[j.owner] {
			live[j.owner]++
		}
	}
	return live, sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for id := range fenced {
			if s.treeFenced[id]--; s.treeFenced[id] <= 0 {
				delete(s.treeFenced, id)
			}
		}
	})
}

// cancelCurlJobsForShutdown refuses new requests and fails the running ones.
// It returns at once: finishCurlJobs waits for their notices.
func (r *Runner) cancelCurlJobsForShutdown() {
	s := &r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.quit != nil {
		close(s.quit)
	}
	for j := range s.open {
		j.cancel(errCurlShutdown)
	}
}

// finishCurlJobs returns once every canceled request unwound (its staged file
// removed) and its notice was offered, then frees the retained results. Close
// calls it after cancelCurlJobsForShutdown, while conversations still accept
// notices.
func (r *Runner) finishCurlJobs() {
	s := &r.curlJobs
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range slices.Clone(s.retained) {
		s.evictLocked(j)
	}
}
