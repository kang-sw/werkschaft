package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// curlTestWait is a sync window no other runner timer uses.
const curlTestWait = 37 * time.Second

// curlTestTimers is Options.Timer: a timer fires only when a test says so.
type curlTestTimers struct {
	mu   sync.Mutex
	live map[time.Duration]map[chan time.Time]struct{}
}

func (f *curlTestTimers) start(d time.Duration) (<-chan time.Time, func()) {
	c := make(chan time.Time, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.live == nil {
		f.live = map[time.Duration]map[chan time.Time]struct{}{}
	}
	if f.live[d] == nil {
		f.live[d] = map[chan time.Time]struct{}{}
	}
	f.live[d][c] = struct{}{}
	return c, func() {
		f.mu.Lock()
		delete(f.live[d], c)
		f.mu.Unlock()
	}
}

func (f *curlTestTimers) armed(d time.Duration) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.live[d])
}

// awaitArmed waits until n timers of d run.
func (f *curlTestTimers) awaitArmed(t *testing.T, d time.Duration, n int) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("%d timer(s) of %s", n, d), func() (bool, string) {
		have := f.armed(d)
		return have == n, fmt.Sprintf("%d armed", have)
	})
}

// fire waits for a running timer of d, then ends every one.
func (f *curlTestTimers) fire(t *testing.T, d time.Duration) {
	t.Helper()
	wstestutil.Wait(t, "timer of "+d.String(), func() (bool, string) { return f.armed(d) > 0, "none armed" })
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.live[d] {
		delete(f.live[d], c)
		c <- time.Now()
	}
}

type curlTestEnd struct {
	res   wsdashboard.CurlResponse
	audit wsdashboard.CurlAudit
	err   error
}

// curlTestTransfer is a transfer the test ends through finish. A cancellation
// ends it as the real transport does, after unwind when that is set.
type curlTestTransfer struct {
	entered  chan struct{}
	canceled chan struct{} // closed when Run saw its context end
	finish   chan curlTestEnd
	audited  chan CurlJobResult
	unwind   chan struct{}
	// late replaces the outcome of a canceled transfer: it had succeeded.
	late *curlTestEnd

	prepared, runs atomic.Int32
	revoked        atomic.Pointer[error]
}

func newCurlTestTransfer() *curlTestTransfer {
	return &curlTestTransfer{entered: make(chan struct{}), canceled: make(chan struct{}), finish: make(chan curlTestEnd, 1), audited: make(chan CurlJobResult, 4)}
}

func (x *curlTestTransfer) revoke(err error) { x.revoked.Store(&err) }

func (x *curlTestTransfer) run(ctx context.Context) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
	x.runs.Add(1)
	close(x.entered)
	select {
	case end := <-x.finish:
		return end.res, end.audit, end.err
	case <-ctx.Done():
	}
	close(x.canceled)
	if x.unwind != nil {
		<-x.unwind
	}
	if x.late != nil {
		return x.late.res, x.late.audit, x.late.err
	}
	return wsdashboard.CurlResponse{Headers: map[string]string{}}, wsdashboard.CurlAudit{}, fmt.Errorf("HTTP request ended: %w", ctx.Err())
}

func (x *curlTestTransfer) request(owner string, gen uint64, wait time.Duration) CurlJobRequest {
	return CurlJobRequest{
		Owner: owner, OpenGen: gen, Wait: wait,
		Request: wsdashboard.CurlRequest{URL: "http://example.test/path?token=query-secret", Body: "request-secret"},
		Prepare: func(wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error) {
			x.prepared.Add(1)
			return wsdashboard.CurlTransfer{
				Check: func() error {
					if err := x.revoked.Load(); err != nil {
						return *err
					}
					return nil
				},
				Run: x.run,
			}, nil
		},
		Audit: func(res CurlJobResult, _ wsdashboard.CurlAudit) { x.audited <- res },
	}
}

func (x *curlTestTransfer) awaitAudit(t *testing.T) CurlJobResult {
	t.Helper()
	return receiveResearch(t, "completion audit", x.audited)
}

func (x *curlTestTransfer) requireNoAudit(t *testing.T, why string) {
	t.Helper()
	select {
	case res := <-x.audited:
		t.Fatalf("%s: audited %+v", why, res)
	default:
	}
}

type curlTestReply struct {
	res CurlJobResult
	err error
}

// startCurlTestCall runs one tool call's RunCurlJob beside the test.
func startCurlTestCall(r *Runner, ctx context.Context, req CurlJobRequest) <-chan curlTestReply {
	out := make(chan curlTestReply, 1)
	go func() {
		res, err := r.RunCurlJob(ctx, req)
		out <- curlTestReply{res, err}
	}()
	return out
}

// startCurlTestJob detaches x at once and waits until its request is sent.
func startCurlTestJob(t *testing.T, r *Runner, owner string, gen uint64, x *curlTestTransfer) string {
	t.Helper()
	res, err := r.RunCurlJob(context.Background(), x.request(owner, gen, 0))
	if err != nil || res.State != CurlJobRunning || res.JobID == "" {
		t.Fatalf("detached start = %+v, %v", res, err)
	}
	wstestutil.WaitSignal(t, "detached request sent", x.entered)
	return res.JobID
}

func curlTestJob(t *testing.T, r *Runner, id string) *curlJob {
	t.Helper()
	r.curlJobs.mu.Lock()
	defer r.curlJobs.mu.Unlock()
	j := r.curlJobs.jobs[id]
	if j == nil {
		t.Fatalf("job %s is not held", id)
	}
	return j
}

func requireCurlJobLost(t *testing.T, r *Runner, owner string, gen uint64, id string) {
	t.Helper()
	if res, err := r.CurlResult(owner, gen, id); err != ErrCurlJobLost || res.State != "" || res.JobID != "" {
		t.Fatalf("result of a lost job = %+v, %v", res, err)
	}
	if meta, err := r.CurlStop(owner, gen, id); err != ErrCurlJobLost || meta != (CurlJobMetadata{}) {
		t.Fatalf("stop of a lost job = %+v, %v", meta, err)
	}
	jobs, err := r.CurlList(owner, gen)
	if err != nil || slices.ContainsFunc(jobs, func(m CurlJobMetadata) bool { return m.JobID == id }) {
		t.Fatalf("list with a lost job = %+v, %v", jobs, err)
	}
}

func requireCurlJobState(t *testing.T, r *Runner, owner string, gen uint64, id, state string) CurlJobResult {
	t.Helper()
	res, err := r.CurlResult(owner, gen, id)
	if err != nil || res.State != state || res.JobID != id {
		t.Fatalf("result = %+v, %v, want %s", res, err, state)
	}
	return res
}

func curlOK(body string) curlTestEnd {
	return curlTestEnd{res: wsdashboard.CurlResponse{Status: 200, StatusText: "OK", Headers: map[string]string{"X-Test": "1"}, Body: body, Bytes: int64(len(body)), DurationMS: 7}}
}

// curlJobFixture is the registry over an unstarted runner: its conversations
// have an inbox and no process, so a notice is admitted and stays queued.
type curlJobFixture struct {
	t      *testing.T
	r      *Runner
	clock  *testClock
	timers *curlTestTimers
}

func newCurlJobFixture(t *testing.T, owners ...string) *curlJobFixture {
	t.Helper()
	f := &curlJobFixture{t: t, r: curlTestRunner(t), clock: newTestClock(), timers: &curlTestTimers{}}
	f.r.opts.Now, f.r.opts.Timer = f.clock.Now, f.timers.start
	for _, id := range owners {
		c := curlTestConv(t, f.r, Record{ReplyID: id, Lead: true}, "")
		c.inbox = wsinbox.Dir(c.dir)
		c.live = newLiveWriter(c.dir, "key-"+id, c.rec.Backend, f.clock.Now, io.Discard)
	}
	t.Cleanup(func() {
		f.r.cancelCurlJobsForShutdown()
		f.r.finishCurlJobs()
	})
	return f
}

func (f *curlJobFixture) start(owner string) (string, *curlTestTransfer) {
	f.t.Helper()
	x := newCurlTestTransfer()
	return startCurlTestJob(f.t, f.r, owner, 0, x), x
}

// settled runs one detached job to end and waits until its notice settled.
func (f *curlJobFixture) settled(owner string, end curlTestEnd) string {
	f.t.Helper()
	id, x := f.start(owner)
	j := curlTestJob(f.t, f.r, id)
	x.finish <- end
	wstestutil.WaitSignal(f.t, "notice settled", j.released)
	return id
}

// notices are the texts admitted for job id.
func (f *curlJobFixture) notices(owner, id string) []string {
	f.t.Helper()
	held, err := wsinbox.Held(f.r.resident(owner).inbox)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, rec := range held {
		if entry := rec.Entry; entry.EventID == wsinbox.ExecEventPrefix+id+":exit" {
			out = append(out, strings.Join(entry.Parts, "\n"))
		}
	}
	return out
}

func (f *curlJobFixture) list(owner string) []string {
	f.t.Helper()
	jobs, err := f.r.CurlList(owner, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	ids := make([]string, 0, len(jobs))
	for _, m := range jobs {
		ids = append(ids, m.JobID)
	}
	return ids
}

// refused requires that a call is turned away before its request is sent.
func (f *curlJobFixture) refused(owner string, wait time.Duration, text string) {
	f.t.Helper()
	x := newCurlTestTransfer()
	res, err := f.r.RunCurlJob(context.Background(), x.request(owner, 0, wait))
	if err == nil || !strings.Contains(err.Error(), text) || res.State != "" || res.JobID != "" {
		f.t.Fatalf("excess call = %+v, %v, want a refusal with %q", res, err, text)
	}
	if n := x.runs.Load(); n != 0 {
		f.t.Fatalf("refused call sent %d requests", n)
	}
	x.requireNoAudit(f.t, "refused call")
}

func TestCurlJobActiveCapsCountSynchronousWaits(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a", "b", "c", "d", "e")
	inline := newCurlTestTransfer()
	call := startCurlTestCall(f.r, context.Background(), inline.request("a", 0, curlTestWait))
	wstestutil.WaitSignal(t, "inline request sent", inline.entered)
	firstID, first := f.start("a")
	// Both kinds of excess call meet the limit, and only for this owner.
	f.refused("a", 0, "concurrency limit")
	f.refused("a", curlTestWait, "concurrency limit")
	var running []*curlTestTransfer
	for _, owner := range []string{"b", "b", "c", "c", "d", "d"} {
		_, x := f.start(owner)
		running = append(running, x)
	}
	f.refused("e", 0, "concurrency limit")
	f.refused("e", curlTestWait, "concurrency limit")
	if n := len(f.list("a")); n != 1 {
		t.Fatalf("an unpublished inline job is listed: %d jobs", n)
	}
	// Any one end frees one place, for the owner and globally.
	inline.finish <- curlOK("inline")
	if reply := receiveResearch(t, "inline result", call); reply.err != nil || reply.res.State != CurlJobCompleted || reply.res.Body != "inline" {
		t.Fatalf("inline reply = %+v", reply)
	}
	_, e := f.start("e")
	f.refused("a", 0, "concurrency limit")
	j := curlTestJob(t, f.r, firstID)
	first.finish <- curlOK("first")
	wstestutil.WaitSignal(t, "first job settled", j.released)
	f.start("a")
	f.refused("a", 0, "concurrency limit")
	for _, x := range append(running, e) {
		if x.runs.Load() != 1 {
			t.Fatal("a running job was evicted or sent twice")
		}
	}
}

func TestCurlJobInlineCompletionLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a")
	x := newCurlTestTransfer()
	call := startCurlTestCall(f.r, context.Background(), x.request("a", 0, curlTestWait))
	wstestutil.WaitSignal(t, "request sent", x.entered)
	x.finish <- curlOK("hello")
	reply := receiveResearch(t, "inline result", call)
	if reply.err != nil || reply.res.State != CurlJobCompleted || reply.res.JobID != "" || reply.res.Status != 200 || reply.res.Body != "hello" || reply.res.Headers["X-Test"] != "1" {
		t.Fatalf("inline reply = %+v", reply)
	}
	audit := x.awaitAudit(t)
	x.requireNoAudit(t, "one completion")
	requireCurlJobLost(t, f.r, "a", 0, audit.JobID)
	if held, err := wsinbox.Held(f.r.resident("a").inbox); err != nil || len(held) != 0 {
		t.Fatalf("inline completion queued a notice: %v, %v", held, err)
	}
	if n := f.r.ExecLiveCounts()["a"]; n != 0 {
		t.Fatalf("live count after an inline completion = %d", n)
	}
}

func TestCurlJobDetachesAtOnceOrAfterTheWindow(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"async", "window"} {
		t.Run(mode, func(t *testing.T) {
			f := newCurlJobFixture(t, "a")
			x := newCurlTestTransfer()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			wait := time.Duration(0)
			if mode == "window" {
				wait = curlTestWait
			}
			call := startCurlTestCall(f.r, ctx, x.request("a", 0, wait))
			wstestutil.WaitSignal(t, "request sent", x.entered)
			if mode == "window" {
				if n := f.r.ExecLiveCounts()["a"]; n != 0 {
					t.Fatalf("a job its call still waits on is counted as detached: %d", n)
				}
				f.clock.advance(curlTestWait)
				f.timers.fire(t, curlTestWait)
			}
			reply := receiveResearch(t, "detached reply", call)
			if reply.err != nil || reply.res.State != CurlJobRunning || reply.res.JobID == "" || reply.res.Headers == nil || reply.res.DurationMS != wait.Milliseconds() {
				t.Fatalf("detached reply = %+v", reply)
			}
			id := reply.res.JobID
			// The hold is visible by the time the caller has its ID.
			if n := f.r.ExecLiveCounts()["a"]; n != 1 {
				t.Fatalf("live count at detachment = %d", n)
			}
			// The ended call no longer reaches the request.
			cancel()
			j := curlTestJob(t, f.r, id)
			if err := j.ctx.Err(); err != nil {
				t.Fatalf("the call's end reached the detached request: %v", err)
			}
			f.clock.advance(3 * time.Second)
			if res := requireCurlJobState(t, f.r, "a", 0, id, CurlJobRunning); res.DurationMS != (wait + 3*time.Second).Milliseconds() {
				t.Fatalf("running duration = %d", res.DurationMS)
			}
			x.finish <- curlOK("late")
			wstestutil.WaitSignal(t, "notice settled", j.released)
			if res := requireCurlJobState(t, f.r, "a", 0, id, CurlJobCompleted); res.Body != "late" || res.Headers["X-Test"] != "1" {
				t.Fatalf("retained response = %+v", res)
			}
			if n := len(f.notices("a", id)); n != 1 {
				t.Fatalf("completion notices = %d", n)
			}
			if n := f.r.ExecLiveCounts()["a"]; n != 0 {
				t.Fatalf("live count after the notice = %d", n)
			}
			x.awaitAudit(t)
			x.requireNoAudit(t, "one completion")
		})
	}
}

func TestCurlJobCallCanceledBeforeDetachStopsTheRequest(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a")
	x := newCurlTestTransfer()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	call := startCurlTestCall(f.r, ctx, x.request("a", 0, curlTestWait))
	wstestutil.WaitSignal(t, "request sent", x.entered)
	cancel()
	if reply := receiveResearch(t, "canceled reply", call); !errors.Is(reply.err, context.Canceled) || reply.res.State != CurlJobStopped || reply.res.JobID != "" {
		t.Fatalf("canceled reply = %+v", reply)
	}
	wstestutil.WaitSignal(t, "request canceled", x.canceled)
	if res := x.awaitAudit(t); res.State != CurlJobStopped {
		t.Fatalf("audited state = %s", res.State)
	}
	// Nothing is sent for a call that had already ended.
	unsent := newCurlTestTransfer()
	if _, err := f.r.RunCurlJob(ctx, unsent.request("a", 0, 0)); !errors.Is(err, context.Canceled) {
		t.Fatalf("ended call = %v", err)
	}
	if unsent.prepared.Load() != 0 || unsent.runs.Load() != 0 {
		t.Fatal("an ended call prepared or sent a request")
	}
}

func TestCurlJobTerminalStates(t *testing.T) {
	t.Parallel()
	unavailable := curlOK("try later")
	unavailable.res.Status, unavailable.res.StatusText = 503, "Service Unavailable"
	for name, tc := range map[string]struct {
		end    curlTestEnd
		state  string
		status int
	}{
		"HTTP success":     {curlOK("ok"), CurlJobCompleted, 200},
		"HTTP error":       {unavailable, CurlJobCompleted, 503},
		"transport error":  {curlTestEnd{err: errors.New("HTTP request failed")}, CurlJobFailed, 0},
		"request deadline": {curlTestEnd{err: fmt.Errorf("HTTP request timed out: %w", context.DeadlineExceeded)}, CurlJobTimedOut, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCurlJobFixture(t, "a")
			inline := newCurlTestTransfer()
			call := startCurlTestCall(f.r, context.Background(), inline.request("a", 0, curlTestWait))
			inline.finish <- tc.end
			reply := receiveResearch(t, "inline reply", call)
			if reply.res.State != tc.state || reply.res.Status != tc.status || (reply.err != nil) != (tc.end.err != nil) {
				t.Fatalf("inline reply = %+v", reply)
			}
			if tc.end.err != nil && (!errors.Is(reply.err, tc.end.err) || reply.res.Error == "") {
				t.Fatalf("inline error = %q, %v", reply.res.Error, reply.err)
			}
			id, x := f.start("a")
			j := curlTestJob(t, f.r, id)
			x.finish <- tc.end
			wstestutil.WaitSignal(t, "notice settled", j.released)
			res := requireCurlJobState(t, f.r, "a", 0, id, tc.state)
			if res.Status != tc.status || res.Body != tc.end.res.Body || (res.Error != "") != (tc.end.err != nil) {
				t.Fatalf("retained result = %+v", res)
			}
			jobs, err := f.r.CurlList("a", 0)
			want := CurlJobMetadata{JobID: id, State: tc.state, Status: tc.status, Bytes: tc.end.res.Bytes, DurationMS: tc.end.res.DurationMS}
			if err != nil || len(jobs) != 1 || jobs[0] != want {
				t.Fatalf("list = %+v, %v, want %+v", jobs, err, want)
			}
			// Stopping an ended job rewrites nothing.
			if meta, err := f.r.CurlStop("a", 0, id); err != nil || meta != want {
				t.Fatalf("stop of an ended job = %+v, %v", meta, err)
			}
			requireCurlJobState(t, f.r, "a", 0, id, tc.state)
			for _, audited := range []*curlTestTransfer{inline, x} {
				if res := audited.awaitAudit(t); res.State != tc.state || res.Status != tc.status || res.Bytes != tc.end.res.Bytes || res.DurationMS != tc.end.res.DurationMS {
					t.Fatalf("audit = %+v", res)
				}
				audited.requireNoAudit(t, "one completion")
			}
		})
	}
}

func TestCurlRegistryIsolatesConversations(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a", "b")
	running, x := f.start("a")
	done := f.settled("a", curlOK("private"))
	for _, id := range []string{running, done, "curl_unknown", ""} {
		requireCurlJobLost(t, f.r, "b", 0, id)
		// Another open generation of the same conversation is foreign too.
		requireCurlJobLost(t, f.r, "a", 1, id)
	}
	inline := newCurlTestTransfer()
	call := startCurlTestCall(f.r, context.Background(), inline.request("b", 0, curlTestWait))
	wstestutil.WaitSignal(t, "inline request sent", inline.entered)
	f.r.curlJobs.mu.Lock()
	var unpublished string
	for id, j := range f.r.curlJobs.jobs {
		if j.owner == "b" {
			unpublished = id
		}
	}
	f.r.curlJobs.mu.Unlock()
	if unpublished == "" {
		t.Fatal("the inline job is not registered")
	}
	requireCurlJobLost(t, f.r, "b", 0, unpublished)
	inline.finish <- curlOK("")
	if reply := receiveResearch(t, "inline reply", call); reply.err != nil {
		t.Fatal(reply.err)
	}
	// None of the refused stops reached the request.
	if err := curlTestJob(t, f.r, running).ctx.Err(); err != nil || x.runs.Load() != 1 {
		t.Fatalf("foreign stop reached the job: %v", err)
	}
	requireCurlJobState(t, f.r, "a", 0, running, CurlJobRunning)
	requireCurlJobState(t, f.r, "a", 0, done, CurlJobCompleted)
	if got := f.list("a"); !slices.Equal(got, []string{running, done}) {
		t.Fatalf("list = %v", got)
	}
}

func TestCurlRegistryEvictsOldestEntries(t *testing.T) {
	t.Parallel()
	owners := []string{"a", "b", "c", "d", "e", "f"}
	f := newCurlJobFixture(t, owners...)
	live, x := f.start("a")
	var ids []string
	for i := range curlOwnerRetainedCap + 1 {
		ids = append(ids, f.settled("a", curlOK(fmt.Sprint(i))))
	}
	requireCurlJobLost(t, f.r, "a", 0, ids[0])
	if got, want := f.list("a"), append([]string{live}, ids[1:]...); !slices.Equal(got, want) {
		t.Fatalf("retained = %v, want %v", got, want)
	}
	// 8 + 3*8 results fill the global limit; the next owner's evicts the
	// oldest of all, whoever holds it.
	for _, owner := range owners[1:4] {
		for range curlOwnerRetainedCap {
			f.settled(owner, curlOK(""))
		}
	}
	requireCurlJobState(t, f.r, "a", 0, ids[1], CurlJobCompleted)
	f.settled("e", curlOK(""))
	requireCurlJobLost(t, f.r, "a", 0, ids[1])
	requireCurlJobState(t, f.r, "a", 0, ids[2], CurlJobCompleted)
	f.r.curlJobs.mu.Lock()
	n := len(f.r.curlJobs.retained)
	f.r.curlJobs.mu.Unlock()
	if n != curlGlobalRetainedCap {
		t.Fatalf("retained globally = %d", n)
	}
	// Pressure never ends a running request.
	if x.runs.Load() != 1 || curlTestJob(t, f.r, live).ctx.Err() != nil {
		t.Fatal("eviction ended a running request")
	}
}

func curlHeaderResult(bytes int) curlTestEnd {
	return curlTestEnd{res: wsdashboard.CurlResponse{Status: 200, Headers: map[string]string{"X-Large": strings.Repeat("h", bytes)}}}
}

func TestCurlRegistryEvictsByRetainedBytes(t *testing.T) {
	t.Parallel()
	owners := []string{"a", "b", "c", "d", "e"}
	f := newCurlJobFixture(t, owners...)
	// Only headers are large, so they must count.
	first := f.settled("a", curlHeaderResult(6<<20))
	second := f.settled("a", curlHeaderResult(6<<20))
	third := f.settled("a", curlHeaderResult(6<<20))
	requireCurlJobLost(t, f.r, "a", 0, first)
	if res := requireCurlJobState(t, f.r, "a", 0, third, CurlJobCompleted); len(res.Headers["X-Large"]) != 6<<20 {
		t.Fatalf("retained header was cut to %d bytes", len(res.Headers["X-Large"]))
	}
	// A result over the whole budget is lost itself, and evicts no other.
	oversized := f.settled("a", curlHeaderResult(curlOwnerRetainedBytes))
	requireCurlJobLost(t, f.r, "a", 0, oversized)
	if n := len(f.notices("a", oversized)); n != 1 {
		t.Fatalf("notices for the oversized result = %d", n)
	}
	if got := f.list("a"); !slices.Equal(got, []string{second, third}) {
		t.Fatalf("retained beside the oversized result = %v", got)
	}
	// 12 MiB of a, then 3*15 leave 7 MiB: the next 15 evict a's results.
	var large []string
	for _, owner := range owners[1:4] {
		large = append(large, f.settled(owner, curlHeaderResult(15<<20)))
	}
	if got := f.list("a"); len(got) != 2 {
		t.Fatalf("evicted below the global budget: %v", got)
	}
	f.settled("e", curlHeaderResult(15<<20))
	requireCurlJobLost(t, f.r, "a", 0, second)
	requireCurlJobLost(t, f.r, "a", 0, third)
	requireCurlJobState(t, f.r, "b", 0, large[0], CurlJobCompleted)
	f.r.curlJobs.mu.Lock()
	var held int
	for _, j := range f.r.curlJobs.retained {
		held += len(j.encoded)
	}
	f.r.curlJobs.mu.Unlock()
	if held > curlGlobalRetainedBytes {
		t.Fatalf("retained bytes = %d", held)
	}
}

func TestCurlJobRetentionEndsAtItsDeadline(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a")
	id := f.settled("a", curlOK("kept"))
	j := curlTestJob(t, f.r, id)
	f.clock.advance(curlResultTTL - time.Nanosecond)
	requireCurlJobState(t, f.r, "a", 0, id, CurlJobCompleted)
	// Neither that read nor a late timer extends it.
	f.clock.advance(time.Nanosecond)
	requireCurlJobLost(t, f.r, "a", 0, id)
	f.timers.fire(t, curlResultTTL)
	wstestutil.WaitSignal(t, "expired result freed", j.gone)
	f.r.curlJobs.mu.Lock()
	jobs, retained, encoded := len(f.r.curlJobs.jobs), len(f.r.curlJobs.retained), j.encoded
	f.r.curlJobs.mu.Unlock()
	if jobs != 0 || retained != 0 || encoded != nil {
		t.Fatalf("after expiry: jobs=%d retained=%d encoded=%d", jobs, retained, len(encoded))
	}
}

func TestCurlJobReportsMetadataOnly(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a")
	end := curlTestEnd{
		res: wsdashboard.CurlResponse{Status: 201, Headers: map[string]string{"Set-Cookie": "header-secret"}, Body: "body-secret",
			Hint: "hint-secret", OutputPath: "out/file.bin", Bytes: 11, DurationMS: 42},
		audit: wsdashboard.CurlAudit{Method: "POST", Host: "example.test", Path: "/path", ReqBytes: 3, RespBytes: 11},
	}
	id, x := f.start("a")
	j := curlTestJob(t, f.r, id)
	x.finish <- end
	wstestutil.WaitSignal(t, "notice settled", j.released)
	audit := x.awaitAudit(t)
	if audit.JobID != id || audit.Status != 201 || audit.Bytes != 11 || audit.DurationMS != 42 || audit.State != CurlJobCompleted {
		t.Fatalf("audit = %+v", audit)
	}
	failed, y := f.start("a")
	k := curlTestJob(t, f.r, failed)
	y.finish <- curlTestEnd{err: errors.New(strings.Repeat("é", 2000))}
	wstestutil.WaitSignal(t, "failure notice settled", k.released)
	auditText, err := json.Marshal(audit)
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{string(auditText)}
	for _, job := range []string{id, failed} {
		notices := f.notices("a", job)
		if len(notices) != 1 || len(notices[0]) > 1024 {
			t.Fatalf("notices of %s = %q", job, notices)
		}
		texts = append(texts, notices[0])
		start, stop := strings.Index(notices[0], "{"), strings.LastIndex(notices[0], "}")
		if start < 0 || stop < start {
			t.Fatalf("notice has no metadata: %q", notices[0])
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(notices[0][start:stop+1]), &fields); err != nil {
			t.Fatal(err)
		}
		for key := range fields {
			if !slices.Contains([]string{"curl_job_id", "state", "status", "bytes", "duration_ms", "output_path", "error"}, key) {
				t.Fatalf("notice carries %q", key)
			}
		}
		if fields["curl_job_id"] != job {
			t.Fatalf("notice names %v", fields["curl_job_id"])
		}
		if job == id && (fields["status"] != 201.0 || fields["bytes"] != 11.0 || fields["duration_ms"] != 42.0 || fields["output_path"] != "out/file.bin") {
			t.Fatalf("notice metadata = %v", fields)
		}
	}
	for _, text := range texts {
		if strings.Contains(text, "secret") {
			t.Fatalf("a secret left the response: %q", text)
		}
	}
	// The owner still reads the whole response.
	if res := requireCurlJobState(t, f.r, "a", 0, id, CurlJobCompleted); res.Body != "body-secret" || res.Headers["Set-Cookie"] != "header-secret" {
		t.Fatalf("retained response = %+v", res)
	}
}

func TestCurlJobStopReportsTheRealEnd(t *testing.T) {
	t.Parallel()
	published := curlOK("")
	published.res.OutputPath = "out/file.bin"
	for name, tc := range map[string]struct {
		late  *curlTestEnd
		state string
	}{
		"canceled":            {nil, CurlJobStopped},
		"response came first": {&published, CurlJobCompleted},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCurlJobFixture(t, "a")
			x := newCurlTestTransfer()
			x.late = tc.late
			id := startCurlTestJob(t, f.r, "a", 0, x)
			j := curlTestJob(t, f.r, id)
			meta, err := f.r.CurlStop("a", 0, id)
			if err != nil || meta.JobID != id || meta.State != tc.state {
				t.Fatalf("stop = %+v, %v", meta, err)
			}
			wstestutil.WaitSignal(t, "stopped job released", j.released)
			res := requireCurlJobState(t, f.r, "a", 0, id, tc.state)
			if tc.late != nil && res.OutputPath != "out/file.bin" {
				t.Fatalf("published file is not reported: %+v", res)
			}
			if again, err := f.r.CurlStop("a", 0, id); err != nil || again != meta {
				t.Fatalf("second stop = %+v, %v, want %+v", again, err, meta)
			}
			if audit := x.awaitAudit(t); audit.State != tc.state {
				t.Fatalf("audit = %+v", audit)
			}
			x.requireNoAudit(t, "one completion")
			if n := f.r.ExecLiveCounts()["a"]; n != 0 {
				t.Fatalf("live count after stop = %d", n)
			}
			if n := len(f.notices("a", id)); n != 1 {
				t.Fatalf("notices after two stops = %d", n)
			}
		})
	}
}

// A transfer that does not unwind in time is still running: stop says so, and
// its end is reported by the ordinary notice.
func TestCurlJobStopOfASlowUnwindOwesTheNotice(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a")
	x := newCurlTestTransfer()
	x.unwind = make(chan struct{})
	release := sync.OnceFunc(func() { close(x.unwind) })
	t.Cleanup(release)
	id := startCurlTestJob(t, f.r, "a", 0, x)
	j := curlTestJob(t, f.r, id)
	type stopped struct {
		meta CurlJobMetadata
		err  error
	}
	reply := make(chan stopped, 1)
	go func() {
		meta, err := f.r.CurlStop("a", 0, id)
		reply <- stopped{meta, err}
	}()
	wstestutil.WaitSignal(t, "request canceled", x.canceled)
	f.timers.fire(t, curlStopWait)
	if got := receiveResearch(t, "stop reply", reply); got.err != nil || got.meta.State != CurlJobRunning {
		t.Fatalf("stop of a slow unwind = %+v", got)
	}
	if n := f.r.ExecLiveCounts()["a"]; n != 1 {
		t.Fatalf("live count while unwinding = %d", n)
	}
	// Its place stays taken until the request really ended.
	f.start("a")
	f.refused("a", 0, "concurrency limit")
	release()
	wstestutil.WaitSignal(t, "notice settled", j.released)
	requireCurlJobState(t, f.r, "a", 0, id, CurlJobStopped)
	if n := len(f.notices("a", id)); n != 1 {
		t.Fatalf("notices after a slow unwind = %d", n)
	}
}

// Whichever of a stop and a completion wins, every reader agrees on one end.
func TestCurlJobStopRacesCompletion(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a")
	for range 40 {
		id, x := f.start("a")
		j := curlTestJob(t, f.r, id)
		begin := make(chan struct{})
		metas := make(chan CurlJobMetadata, 2)
		for range 2 {
			go func() {
				<-begin
				meta, err := f.r.CurlStop("a", 0, id)
				if err != nil {
					t.Error(err)
				}
				metas <- meta
			}()
		}
		close(begin)
		x.finish <- curlOK("raced")
		a, b := receiveResearch(t, "first stop", metas), receiveResearch(t, "second stop", metas)
		wstestutil.WaitSignal(t, "raced job released", j.released)
		if a != b || (a.State != CurlJobStopped && a.State != CurlJobCompleted) {
			t.Fatalf("stops disagree: %+v and %+v", a, b)
		}
		requireCurlJobState(t, f.r, "a", 0, id, a.State)
		if audit := x.awaitAudit(t); audit.State != a.State {
			t.Fatalf("audit = %s, stop = %s", audit.State, a.State)
		}
		x.requireNoAudit(t, "one completion")
		if n := len(f.notices("a", id)); n != 1 {
			t.Fatalf("notices = %d", n)
		}
	}
}

func TestCurlJobRevocationEndsTheTransfer(t *testing.T) {
	t.Parallel()
	refusal := errors.New("HTTP access is no longer authorized")
	t.Run("on the wire", func(t *testing.T) {
		f := newCurlJobFixture(t, "a")
		id, x := f.start("a")
		j := curlTestJob(t, f.r, id)
		// A passing check leaves the request alone.
		f.timers.fire(t, curlCheckEvery)
		f.timers.awaitArmed(t, curlCheckEvery, 1)
		if err := j.ctx.Err(); err != nil {
			t.Fatalf("a passing check ended the request: %v", err)
		}
		x.revoke(refusal)
		f.timers.fire(t, curlCheckEvery)
		wstestutil.WaitSignal(t, "revoked request canceled", x.canceled)
		wstestutil.WaitSignal(t, "notice settled", j.released)
		if res := requireCurlJobState(t, f.r, "a", 0, id, CurlJobFailed); !strings.Contains(res.Error, refusal.Error()) {
			t.Fatalf("revoked result = %+v", res)
		}
		if n := len(f.notices("a", id)); n != 1 {
			t.Fatalf("notices = %d", n)
		}
	})
	t.Run("before the response is handed over", func(t *testing.T) {
		f := newCurlJobFixture(t, "a")
		id, x := f.start("a")
		j := curlTestJob(t, f.r, id)
		x.revoke(refusal)
		end := curlOK("body-secret")
		end.res.Headers["Set-Cookie"], end.res.Hint = "header-secret", "hint-secret"
		x.finish <- end
		wstestutil.WaitSignal(t, "notice settled", j.released)
		res := requireCurlJobState(t, f.r, "a", 0, id, CurlJobFailed)
		raw, err := json.Marshal(res)
		if err != nil || strings.Contains(string(raw), "secret") || res.Status != 200 {
			t.Fatalf("revoked result = %s, %v", raw, err)
		}
	})
}

func TestCurlRegistryFencesRefuseUntilLifted(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a", "b")
	done := f.settled("a", curlOK("kept"))
	fences := f.r.fenceExec([]string{"a"})
	f.refused("a", 0, "stopping")
	f.start("b")
	f.r.rollbackExec(fences, "a")
	id, x := f.start("a")
	// Tree fences count: each operation lifts only its own, once.
	live, first := f.r.fenceCurlJobsTree([]string{"a", "a", ""})
	if len(live) != 1 || live["a"] != 1 {
		t.Fatalf("jobs open at the tree fence = %v", live)
	}
	_, second := f.r.fenceCurlJobsTree([]string{"a"})
	first()
	first()
	f.refused("a", 0, "stopping")
	second()
	f.start("a")
	// A refused operation changed neither running nor retained jobs.
	if x.runs.Load() != 1 || curlTestJob(t, f.r, id).ctx.Err() != nil {
		t.Fatal("a fence ended a running request")
	}
	requireCurlJobState(t, f.r, "a", 0, done, CurlJobCompleted)
}
