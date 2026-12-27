package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var errCurlTestRevoked = errors.New("HTTP access is no longer authorized")

// curlTestGate blocks a callback of the job until the test opens it.
type curlTestGate struct {
	entered, opened chan struct{}
	enter, open     func()
}

func newCurlTestGate(t *testing.T) *curlTestGate {
	g := &curlTestGate{entered: make(chan struct{}), opened: make(chan struct{})}
	g.enter = sync.OnceFunc(func() { close(g.entered) })
	g.open = sync.OnceFunc(func() { close(g.opened) })
	t.Cleanup(g.open)
	return g
}

func (g *curlTestGate) pass() {
	g.enter()
	<-g.opened
}

func gateCurlCheck(req *CurlJobRequest, g *curlTestGate) {
	prepare := req.Prepare
	req.Prepare = func(s wsdashboard.CurlSession, r wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error) {
		transfer, err := prepare(s, r)
		check := transfer.Check
		transfer.Check = func() error {
			g.pass()
			return check()
		}
		return transfer, err
	}
}

func gateCurlAudit(req *CurlJobRequest, g *curlTestGate) {
	audit := req.Audit
	req.Audit = func(res CurlJobResult, sent wsdashboard.CurlAudit) {
		g.pass()
		audit(res, sent)
	}
}

// deferDelivery makes the inboxes of owners refuse for now.
func (f *curlJobFixture) deferDelivery(owners ...string) (allow func()) {
	for _, id := range owners {
		f.r.fenceMigrationDestination(id)
	}
	return sync.OnceFunc(func() {
		c := &f.r.sessionRedirectCache
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, id := range owners {
			delete(c.destinations, id)
		}
		c.gen++
	})
}

// The stop's reply is no delivery: the hold and the result's lifetime wait for
// the notice like after any other end.
func TestCurlJobStopHoldsUntilItsNoticeIsAccepted(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	job, j, _ := f.start()
	f.endTurnHeld("the download runs")
	allow := f.deferDelivery()
	t.Cleanup(allow)
	meta, err := f.h.runner.CurlStop(f.id, f.gen, job)
	if err != nil || meta.JobID != job || meta.State != CurlJobStopped {
		t.Fatalf("stop = %+v, %v", meta, err)
	}
	f.timers.awaitArmed(t, curlNoticeRetryMin, 1)
	f.requireHeld("notice of a stopped job deferred")
	if n := f.timers.armed(curlResultTTL); n != 0 {
		t.Fatalf("the lifetime started before delivery: %d timer(s)", n)
	}
	if again, err := f.h.runner.CurlStop(f.id, f.gen, job); err != nil || again != meta {
		t.Fatalf("second stop = %+v, %v, want %+v", again, err, meta)
	}
	allow()
	f.timers.fire(t, curlNoticeRetryMin)
	f.requireWoken(f.proc, job)
	wstestutil.WaitSignal(t, "hold released", j.released)
	f.timers.awaitArmed(t, curlResultTTL, 1)
	if _, err := f.h.runner.CurlStop(f.id, f.gen, job); err != nil {
		t.Fatal(err)
	}
	if live, accepted := f.h.runner.execLive(f.id), f.acceptedNotices(job); live != 0 || accepted != 1 {
		t.Fatalf("after delivery: live=%d notices=%d", live, accepted)
	}
}

// The wait stays bounded when the transfer ended but its last check or its
// audit does not return.
func TestCurlJobDetachesDuringASlowSettlement(t *testing.T) {
	t.Parallel()
	for name, gate := range map[string]func(*CurlJobRequest, *curlTestGate){"check": gateCurlCheck, "audit": gateCurlAudit} {
		t.Run(name, func(t *testing.T) {
			f := newCurlJobFixture(t, "a")
			x, g := newCurlTestTransfer(), newCurlTestGate(t)
			req := x.request("a", 0, curlTestWait)
			gate(&req, g)
			call := startCurlTestCall(f.r, context.Background(), req)
			x.finish <- curlOK("late")
			wstestutil.WaitSignal(t, "settlement blocked", g.entered)
			f.timers.fire(t, curlTestWait)
			reply := receiveResearch(t, "detached reply", call)
			if reply.err != nil || reply.res.State != CurlJobRunning || reply.res.JobID == "" {
				t.Fatalf("reply during settlement = %+v", reply)
			}
			id := reply.res.JobID
			if n := f.r.ExecLiveCounts()["a"]; n != 1 {
				t.Fatalf("live count at detachment = %d", n)
			}
			j := curlTestJob(t, f.r, id)
			g.open()
			wstestutil.WaitSignal(t, "notice settled", j.released)
			if res := requireCurlJobState(t, f.r, "a", 0, id, CurlJobCompleted); res.Body != "late" {
				t.Fatalf("retained result = %+v", res)
			}
			if n := len(f.notices("a", id)); n != 1 {
				t.Fatalf("notices = %d", n)
			}
			if audit := x.awaitAudit(t); audit.JobID != id || audit.State != CurlJobCompleted {
				t.Fatalf("audit = %+v", audit)
			}
			x.requireNoAudit(t, "one completion")
		})
	}
}

// A conversation that lost its access during the audit is given neither the
// job nor the response; the waiting call reports the end.
func TestCurlJobRevokedDuringSettlementIsNotDetached(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a")
	x, g := newCurlTestTransfer(), newCurlTestGate(t)
	req := x.request("a", 0, curlTestWait)
	gateCurlAudit(&req, g)
	call := startCurlTestCall(f.r, context.Background(), req)
	x.finish <- curlOK("payload-secret")
	wstestutil.WaitSignal(t, "audit blocked", g.entered)
	f.r.resident("a").curlTestEdit(func(rec *Record) { rec.CompanionRole = "revoked" })
	x.revoke(errCurlTestRevoked)
	f.timers.fire(t, curlTestWait)
	g.open()
	reply := receiveResearch(t, "inline reply", call)
	if !errors.Is(reply.err, errCurlTestRevoked) || reply.res.State != CurlJobFailed || reply.res.JobID != "" || reply.res.Status != 200 {
		t.Fatalf("reply = %+v", reply)
	}
	if raw, err := json.Marshal(reply.res); err != nil || strings.Contains(string(raw), "secret") || len(reply.res.Headers) != 0 {
		t.Fatalf("revoked reply = %s, %v", raw, err)
	}
	if id := x.awaitAudit(t).JobID; len(f.notices("a", id)) != 0 {
		t.Fatal("an inline end was also sent as a notice")
	}
}

func TestCurlJobWithholdsWhatTheOwnerMayNotRead(t *testing.T) {
	t.Parallel()
	response := func(status int, path string, err error) curlTestEnd {
		end := curlOK("payload-secret")
		end.res.Status, end.res.OutputPath, end.err = status, path, err
		end.res.Headers["Set-Cookie"], end.res.Hint = "payload-secret", "payload-secret"
		return end
	}
	revoke := func(_ *testing.T, _ *curlJobFixture, _ string, x *curlTestTransfer) { x.revoke(errCurlTestRevoked) }
	// A revocation the watcher saw counts even when access came back.
	flicker := func(t *testing.T, f *curlJobFixture, _ string, x *curlTestTransfer) {
		x.revoke(errCurlTestRevoked)
		f.timers.fire(t, curlCheckEvery)
		wstestutil.WaitSignal(t, "revoked request canceled", x.canceled)
		x.revoked.Store(nil)
	}
	stop := func(t *testing.T, f *curlJobFixture, id string, _ *curlTestTransfer) {
		if _, err := f.r.CurlStop("a", 0, id); err != nil {
			t.Fatal(err)
		}
	}
	peer := errors.New("peer-text")
	for name, tc := range map[string]struct {
		end    curlTestEnd
		act    func(*testing.T, *curlJobFixture, string, *curlTestTransfer)
		late   bool // end is what the canceled transfer returns
		state  string
		intact bool
	}{
		"HTTP error":              {end: response(503, "", nil), state: CurlJobCompleted, intact: true},
		"failed":                  {end: response(200, "", peer), state: CurlJobFailed},
		"timed out":               {end: response(200, "", fmt.Errorf("peer-text: %w", context.DeadlineExceeded)), state: CurlJobTimedOut},
		"stopped":                 {end: response(200, "", fmt.Errorf("peer-text: %w", context.Canceled)), act: stop, late: true, state: CurlJobStopped},
		"published, then revoked": {end: response(201, "out/file.bin", nil), act: revoke, state: CurlJobCompleted},
		"revoked for a moment":    {end: response(200, "", nil), act: flicker, late: true, state: CurlJobFailed},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCurlJobFixture(t, "a")
			x := newCurlTestTransfer()
			release := func() {}
			if tc.late {
				x.late, x.unwind = &tc.end, make(chan struct{})
				release = sync.OnceFunc(func() { close(x.unwind) })
				t.Cleanup(release)
			}
			id := startCurlTestJob(t, f.r, "a", 0, x)
			j := curlTestJob(t, f.r, id)
			if name == "stopped" {
				release() // CurlStop waits for the unwinding
			}
			if tc.act != nil {
				tc.act(t, f, id, x)
			}
			if tc.late {
				release()
			} else {
				x.finish <- tc.end
			}
			wstestutil.WaitSignal(t, "notice settled", j.released)
			res := requireCurlJobState(t, f.r, "a", 0, id, tc.state)
			if res.Status != tc.end.res.Status || res.OutputPath != tc.end.res.OutputPath {
				t.Fatalf("result = %+v", res)
			}
			raw, err := json.Marshal(res)
			if err != nil || strings.Contains(string(raw), "secret") == !tc.intact {
				t.Fatalf("result = %s, %v", raw, err)
			}
			if tc.intact && (res.Body != tc.end.res.Body || res.Hint != tc.end.res.Hint || len(res.Headers) != 2) {
				t.Fatalf("an ordinary response was cut: %s", raw)
			}
			audit, err := json.Marshal(x.awaitAudit(t))
			if err != nil {
				t.Fatal(err)
			}
			notices := f.notices("a", id)
			if len(notices) != 1 {
				t.Fatalf("notices = %q", notices)
			}
			for _, text := range []string{string(audit), notices[0]} {
				if strings.Contains(text, "secret") || strings.Contains(text, "peer-text") || !strings.Contains(text, tc.state) {
					t.Fatalf("metadata = %s", text)
				}
				if tc.state != CurlJobCompleted && !strings.Contains(text, `"error":"`) {
					t.Fatalf("metadata gives no reason: %s", text)
				}
			}
		})
	}
}

func TestCurlJobCallEndedWhilePreparingSendsNothing(t *testing.T) {
	t.Parallel()
	for _, wait := range []time.Duration{0, curlTestWait} {
		t.Run(wait.String(), func(t *testing.T) {
			f := newCurlJobFixture(t, "a")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			x := newCurlTestTransfer()
			req := x.request("a", 0, wait)
			prepare := req.Prepare
			req.Prepare = func(s wsdashboard.CurlSession, r wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error) {
				cancel()
				return prepare(s, r)
			}
			if res, err := f.r.RunCurlJob(ctx, req); !errors.Is(err, context.Canceled) || res.State != "" || res.JobID != "" {
				t.Fatalf("reply = %+v, %v", res, err)
			}
			f.r.curlJobs.mu.Lock()
			admitted := f.r.curlJobs.seq
			f.r.curlJobs.mu.Unlock()
			if admitted != 0 {
				t.Fatal("a call that ended while preparing was admitted")
			}
			x.requireNoAudit(t, "nothing admitted")
		})
	}
}

func TestCurlRegistryShutdownFreesRetainedResults(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a", "b")
	var jobs []*curlJob
	for _, owner := range []string{"a", "b"} {
		jobs = append(jobs, curlTestJob(t, f.r, f.settled(owner, curlOK("kept"))))
	}
	running, _ := f.start("a")
	jobs = append(jobs, curlTestJob(t, f.r, running))
	f.r.cancelCurlJobsForShutdown()
	f.r.finishCurlJobs()
	if n := len(f.notices("a", running)); n != 1 {
		t.Fatalf("notices of the drained job = %d", n)
	}
	s := &f.r.curlJobs
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.jobs) != 0 || len(s.open) != 0 || len(s.retained) != 0 {
		t.Fatalf("after shutdown: jobs=%d open=%d retained=%d", len(s.jobs), len(s.open), len(s.retained))
	}
	for _, j := range jobs {
		if j.encoded != nil {
			t.Fatalf("%s still holds %d bytes", j.id, len(j.encoded))
		}
	}
}

// Undelivered notices keep their jobs open; the caps bound them for one owner
// and for all, and delivery frees the places.
func TestCurlRegistryBoundsUndeliveredNotices(t *testing.T) {
	t.Parallel()
	var owners []string
	for i := range curlGlobalOpenCap / curlOwnerOpenCap {
		owners = append(owners, fmt.Sprintf("owner%d", i))
	}
	f := newCurlJobFixture(t, append(owners, "other")...)
	allow := f.deferDelivery(owners...)
	t.Cleanup(allow)
	var pending []*curlJob
	for i, owner := range owners {
		for range curlOwnerOpenCap {
			id, x := f.start(owner)
			j := curlTestJob(t, f.r, id)
			x.finish <- curlOK("")
			wstestutil.WaitSignal(t, "transfer settled", j.done)
			pending = append(pending, j)
		}
		f.refused(owner, 0, "wait to be reported")
		if i == 0 {
			// The owner's cap is its own.
			f.settled("other", curlOK(""))
		}
	}
	f.refused("other", 0, "wait to be reported")
	f.refused("other", curlTestWait, "wait to be reported")
	if n := f.r.ExecLiveCounts()[owners[0]]; n != curlOwnerOpenCap {
		t.Fatalf("jobs holding their owner = %d", n)
	}
	f.timers.awaitArmed(t, curlNoticeRetryMin, len(pending))
	allow()
	f.timers.fire(t, curlNoticeRetryMin)
	for _, j := range pending {
		wstestutil.WaitSignal(t, "deferred notice settled", j.released)
		if n := len(f.notices(j.owner, j.id)); n != 1 {
			t.Fatalf("notices of %s = %d", j.id, n)
		}
	}
	f.settled(owners[0], curlOK(""))
	f.settled("other", curlOK(""))
}
