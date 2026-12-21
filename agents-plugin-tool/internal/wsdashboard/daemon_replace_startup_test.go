package wsdashboard

import (
	"context"
	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type startupBurstAgentHost struct {
	stubAgentHost
	startCalls int
	onStart    func(notify func(replyID, project string))
}

func (h *startupBurstAgentHost) Start(notify func(replyID, project string)) {
	h.startCalls++
	if h.onStart != nil {
		h.onStart(notify)
	}
}

func (h *startupBurstAgentHost) StartForPublication(notify func(replyID, project string), _ <-chan struct{}) {
	h.startCalls++
	if h.onStart != nil {
		h.onStart(notify)
	}
}

type stubAgentHost struct{}

func (stubAgentHost) Handler() http.Handler               { return http.NotFoundHandler() }
func (stubAgentHost) Start(func(replyID, project string)) {}
func (stubAgentHost) InboxChanged(string)                 {}
func (stubAgentHost) Close()                              {}

type slowCredStore struct {
	beforeClose func()
	closed      atomic.Bool
}

func (s *slowCredStore) Credential(context.Context, wscred.Request) (wscred.Credential, error) {
	return wscred.Credential{}, nil
}

func (s *slowCredStore) Apply(wscred.Change) (wscred.ChangeResult, error) {
	return wscred.ChangeResult{}, nil
}

func (s *slowCredStore) Close() {
	if s.beforeClose != nil {
		s.beforeClose()
	}
	s.closed.Store(true)
}

// TestSuccessorLockWaitAndDefaultStartWaitBudgets checks that replacement
// lock-wait and start-wait budgets are sized for busy predecessor shutdowns
// while keeping DefaultLockWait unchanged for proxy/credential drain math.
func TestSuccessorLockWaitAndDefaultStartWaitBudgets(t *testing.T) {
	if DefaultLockWait != 5*time.Second {
		t.Fatalf("DefaultLockWait = %s, want 5s (proxy drain budgets depend on it)", DefaultLockWait)
	}
	if SuccessorLockWait != 180*time.Second {
		t.Fatalf("SuccessorLockWait = %s, want 180s", SuccessorLockWait)
	}
	if DefaultStartWait != 195*time.Second {
		t.Fatalf("DefaultStartWait = %s, want 195s", DefaultStartWait)
	}

	got := appendLockWaitIfMissing([]string{"dashboard", "--port", "0"}, SuccessorLockWait.String())
	want := []string{"dashboard", "--port", "0", "--lock-wait", "3m0s"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("appendLockWaitIfMissing = %v, want %v", got, want)
	}

	custom := appendLockWaitIfMissing([]string{"dashboard", "--lock-wait", "12s"}, SuccessorLockWait.String())
	wantCustom := []string{"dashboard", "--lock-wait", "12s"}
	if !reflect.DeepEqual(custom, wantCustom) {
		t.Fatalf("appendLockWaitIfMissing overrode explicit flag: %v", custom)
	}

	customEq := appendLockWaitIfMissing([]string{"dashboard", "--lock-wait=12s"}, SuccessorLockWait.String())
	wantCustomEq := []string{"dashboard", "--lock-wait=12s"}
	if !reflect.DeepEqual(customEq, wantCustomEq) {
		t.Fatalf("appendLockWaitIfMissing overrode explicit =flag: %v", customEq)
	}
}

// TestDaemonCloseRunsIndependentTeardownInParallelBeforeUnlock verifies that
// independent pre-unlock teardown steps run concurrently and complete before
// Close releases the singleton lock.
func TestDaemonCloseRunsIndependentTeardownInParallelBeforeUnlock(t *testing.T) {
	dir := t.TempDir()

	credsEntered, unlockEntered, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	creds := &slowCredStore{beforeClose: func() { close(credsEntered); <-release }}
	var log syncBuffer
	var beforeUnlockDone atomic.Bool
	d, err := StartDaemon(DaemonOptions{
		Dir: dir, Port: 0, Version: "1.0.0", Log: &log, credentialSource: creds,
		BeforeUnlock: func() { close(unlockEntered); <-release; beforeUnlockDone.Store(true) },
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "Close joined", done) })
	go func() { defer close(done); d.Close() }()
	wstestutil.WaitSignal(t, "credential close entered", credsEntered)
	wstestutil.WaitSignal(t, "BeforeUnlock entered concurrently", unlockEntered)
	unblock()
	wstestutil.WaitSignal(t, "Close completed", done)
	if !creds.closed.Load() || !beforeUnlockDone.Load() {
		t.Fatalf("teardown incomplete: creds=%v BeforeUnlock=%v", creds.closed.Load(), beforeUnlockDone.Load())
	}
	var shutdown string
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.HasPrefix(line, "dashboard: shutdown ") {
			shutdown = line
			break
		}
	}
	for _, field := range []string{"teardown_agents_holders_ms=", "dev_assets_ms=", "web_ms=", "foreign_schedule_ms=", "agents_ms=", "holders_ms="} {
		if !strings.Contains(shutdown, field) {
			t.Errorf("shutdown summary %q lacks %s", shutdown, field)
		}
	}
}

// TestDaemonStartupSuppressesPerConvRereadLiveStorm verifies that bulk startup
// notifications during StartForPublication do not trigger per-conversation
// agentChanged / RereadLive wakes before Serve & poll's initial Index.Refresh,
// while post-startup notifications continue to fire normally.
func TestDaemonStartupSuppressesPerConvRereadLiveStorm(t *testing.T) {
	dir := t.TempDir()
	var savedNotify func(replyID, project string)
	agents := &startupBurstAgentHost{
		onStart: func(notify func(replyID, project string)) {
			savedNotify = notify
			for i := range 25 {
				notify("abcdef012345678"+string(rune('0'+i%10)), dir)
			}
		},
	}

	d, err := StartDaemon(DaemonOptions{
		Dir:      dir,
		Port:     0,
		Version:  "1.0.0",
		Agents:   agents,
		Sessions: emptySessionSource{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if got := d.stats.WakeAgent.Load(); got != 0 {
		t.Fatalf("WakeAgent during StartForPublication = %d, want 0", got)
	}
	if savedNotify == nil {
		t.Fatal("StartForPublication did not receive notify callback")
	}
	savedNotify("abcdef0123456789", dir)
	if got := d.stats.WakeAgent.Load(); got != 1 {
		t.Fatalf("WakeAgent after startup = %d, want 1", got)
	}
}

type emptySessionSource struct{}

func (emptySessionSource) ReadSession(Registration) (SessionData, bool, error) {
	return SessionData{}, false, nil
}

// TestWaitForSuccessorHonorsExplicitShortTimeout verifies waitForSuccessor
// succeeds when a successor daemon publishes its endpoint and respects a short
// StartWait when no successor arrives.
func TestWaitForSuccessorHonorsExplicitShortTimeout(t *testing.T) {
	dir := t.TempDir()
	opts := EnsureOptions{
		Dir:               dir,
		Version:           "1.0.0",
		StartWait:         150 * time.Millisecond,
		SuccessorProgress: zeroSuccessorProgress,
		PollInterval:      10 * time.Millisecond,
	}
	start := time.Now()
	if waitForSuccessor(context.Background(), testClient(), opts, "old-token", false, io.Discard, false) {
		t.Fatal("waitForSuccessor succeeded with no daemon")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("waitForSuccessor with 150ms StartWait took %s", elapsed)
	}

	// Now start a real daemon after a short delay and verify waitForSuccessor sees it.
	opts.StartWait = 3 * time.Second
	started := make(chan *Daemon, 1)
	go func() {
		time.Sleep(50 * time.Millisecond)
		d, err := StartDaemon(DaemonOptions{Dir: dir, Port: 0, Version: "1.0.0"})
		if err == nil {
			started <- d
		} else {
			started <- nil
		}
	}()
	if !waitForSuccessor(context.Background(), testClient(), opts, "old-token", false, io.Discard, false) {
		t.Fatal("waitForSuccessor did not observe newly started successor")
	}
	if d := <-started; d != nil {
		d.Close()
	}
}

type publicationFailureAgent struct {
	stubAgentHost
	stopped atomic.Bool
}

func (h *publicationFailureAgent) Close() { h.stopped.Store(true) }

func TestPublicationFailureRunsBeforeUnlockAfterAgentsStop(t *testing.T) {
	dir := t.TempDir()
	agents := &publicationFailureAgent{}
	lock := flock.New(filepath.Join(dir, lockFileName))
	defer lock.Close()
	calls := 0
	var virtualGroups *railVirtualGroupsStore
	d, err := StartDaemon(DaemonOptions{
		Dir: dir, Port: 0, Version: "1.0.0", Log: io.Discard, Agents: agents,
		OnMetaReady: func(d *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			virtualGroups = d.virtualGroups
			// Create the publication obstacle after startup owns its singleton;
			// platform-independent rename-over-directory failure.
			if err := os.Mkdir(filepath.Join(dir, endpointFileName), 0700); err != nil {
				t.Fatal(err)
			}
		},
		BeforeUnlock: func() {
			calls++
			if !agents.stopped.Load() {
				t.Error("pre-unlock cleanup preceded producer stop")
			}
			acquired, err := lock.TryLock()
			if err != nil {
				t.Error(err)
			}
			if acquired {
				t.Error("singleton released before cleanup")
				_ = lock.Unlock()
			}
		},
	})
	if d != nil || err == nil || !strings.Contains(err.Error(), "write endpoint file") {
		t.Fatalf("daemon=%v error=%v", d, err)
	}
	if calls != 1 {
		t.Fatalf("pre-unlock cleanup calls=%d", calls)
	}
	if virtualGroups == nil {
		t.Fatal("startup did not open virtual groups store")
	}
	virtualGroups.mu.Lock()
	closed, db := virtualGroups.closed, virtualGroups.db
	virtualGroups.mu.Unlock()
	if !closed || db != nil {
		t.Fatalf("rollback left virtual groups store open: closed=%v dbOpen=%v", closed, db != nil)
	}
	reopened := openRailVirtualGroupsStore(dir)
	defer func() {
		if err := reopened.close(); err != nil {
			t.Errorf("close reopened virtual groups store: %v", err)
		}
	}()
	if snap := reopened.current(); snap.Err != nil {
		t.Fatalf("virtual groups store still held exclusively after rollback: %v", snap.Err)
	}
	acquired, err := lock.TryLock()
	if err != nil || !acquired {
		t.Fatalf("singleton not released after cleanup: %v %v", acquired, err)
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
}

// Drive the same phase clock used by waitForSuccessor without scheduler delays.
func TestSuccessorDelayedShutdownAndStartupBudget(t *testing.T) {
	now := time.Unix(0, 0)
	startup := DefaultStartWait
	t.Run("delayed drain and startup succeed", func(t *testing.T) {
		b := newSuccessorWaitBudget(now, startup, true)
		handoff := now.Add(SuccessorLockWait * 4 / 5)
		if got := b.observe(handoff, true); got != "" {
			t.Fatal(got)
		}
		ready := handoff.Add(startup * 4 / 5)
		if ready.Sub(now) <= startup {
			t.Fatal("fixture must exceed old combined timer")
		}
		if got := b.observe(ready, true); got != "" {
			t.Fatal(got)
		}
		if !b.deadline.Equal(handoff.Add(startup)) {
			t.Fatal("startup deadline extended by repeat observation")
		}
	})
	t.Run("stalled predecessor", func(t *testing.T) {
		b := newSuccessorWaitBudget(now, startup, true)
		if got := b.observe(now.Add(SuccessorLockWait), false); !strings.Contains(got, "handoff timeout") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("stalled successor", func(t *testing.T) {
		b := newSuccessorWaitBudget(now, startup, true)
		handoff := now.Add(SuccessorLockWait * 4 / 5)
		if got := b.observe(handoff, true); got != "" {
			t.Fatal(got)
		}
		if got := b.observe(handoff.Add(startup), true); !strings.Contains(got, "startup timeout") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("cold start", func(t *testing.T) {
		b := newSuccessorWaitBudget(now, startup, false)
		if !b.deadline.Equal(now.Add(startup)) {
			t.Fatal("cold start received drain allowance")
		}
	})
}

func TestWaitForSuccessorDelayedShutdownAndStartup(t *testing.T) {
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Unix(0, 0)
	handoff := SuccessorLockWait * 4 / 5
	type observation struct {
		at  time.Duration
		ep  Endpoint
		err error
	}
	for _, tc := range []struct {
		name         string
		observations []observation
		want         bool
		reason       string
	}{
		{"delayed drain plus delayed startup", []observation{{0, Endpoint{Token: "old"}, nil}, {handoff, Endpoint{}, os.ErrNotExist}, {handoff + DefaultStartWait*4/5, d.endpoint, nil}}, true, ""},
		{"stalled drain", []observation{{0, Endpoint{Token: "old"}, nil}, {SuccessorLockWait, Endpoint{Token: "old"}, nil}}, false, "handoff timeout"},
		{"stalled startup", []observation{{handoff, Endpoint{}, os.ErrNotExist}, {handoff + DefaultStartWait, Endpoint{}, os.ErrNotExist}}, false, "startup timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ticks := make(chan time.Time, len(tc.observations))
			for range tc.observations {
				ticks <- now
			}
			i := 0
			arms := 0
			var log strings.Builder
			got := waitForSuccessorObserved(context.Background(), testClient(), EnsureOptions{Version: "1.0.0"}, "old", true, &log,
				newSuccessorWaitBudget(now, DefaultStartWait, true), ticks, nil, func(wait time.Duration) {
					arms++
					if wait != DefaultStartWait {
						t.Fatalf("rearmed budget=%s", wait)
					}
				},
				func() (Endpoint, error, time.Time) {
					if i >= len(tc.observations) {
						t.Fatal("wait consumed all fixture events")
					}
					event := tc.observations[i]
					i++
					return event.ep, event.err, now.Add(event.at)
				})
			wantArms := 1
			if tc.reason == "handoff timeout" {
				wantArms = 0
			}
			if arms != wantArms {
				t.Fatalf("rearm count=%d want=%d", arms, wantArms)
			}
			if got != tc.want || !strings.Contains(log.String(), tc.reason) {
				t.Fatalf("result=%v log=%s", got, log.String())
			}
		})
	}
}

// A phase deadline wakes the loop even if the next poll is indefinitely held.
// These channels model the timer independently of polling without elapsed-time assertions.
func TestWaitForSuccessorDeadlinePrecedesLongPoll(t *testing.T) {
	for _, draining := range []bool{false, true} {
		now := time.Unix(0, 0)
		expired := make(chan time.Time, 1)
		expired <- now
		reads := 0
		var log strings.Builder
		got := waitForSuccessorObserved(context.Background(), testClient(), EnsureOptions{}, "old", false, &log,
			newSuccessorWaitBudget(now, time.Second, draining), nil, expired, func(time.Duration) { t.Fatal("unexpected rearm") },
			func() (Endpoint, error, time.Time) { reads++; return Endpoint{Token: "old"}, nil, now })
		if got || reads != 1 || !strings.Contains(log.String(), "timeout") {
			t.Fatalf("result=%v reads=%d log=%s", got, reads, log.String())
		}
	}
}

func TestWaitForSuccessorShortBudgetWithLongPoll(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	opts := EnsureOptions{Dir: t.TempDir(), StartWait: time.Millisecond, PollInterval: time.Hour, SuccessorProgress: zeroSuccessorProgress}
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "wait joined", done) })
	go func() {
		defer close(done)
		if waitForSuccessor(ctx, testClient(), opts, "old", false, io.Discard, false) {
			t.Error("unexpected healthy successor")
		}
	}()
	// The long poll cannot complete this wait: only the independent phase timer can.
	wstestutil.WaitSignal(t, "startup deadline before next poll", done)
}
