package wslockview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertWatchPending(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
		t.Fatal("unchanged snapshot closed watch")
	default:
	}
}

func TestWatchTrackWakeAndClose(t *testing.T) {
	p, f := fixture(t)
	_, watch := p.Watch()
	f.attempts = []wslock.Attempt{{ID: "one", Phase: "waiting", Liveness: wslock.Alive, Position: 1}}
	p.Track("one", execjob.LockMeta{Lane: "build", ExecID: "exec_one"})
	wstestutil.WaitSignal(t, "Track revision", watch)
	s, watch := p.Watch()
	if s.Revision == 0 || s.Queued != 1 || s.Live != 1 {
		t.Fatal(s)
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	assertWatchPending(t, watch)
	if err := p.Wake(WakeMeta{Domain: "one", Lane: "build", Notice: "changed"}); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "Wake revision", watch)
	_, watch = p.Watch()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "Close wakes subscribers", watch)
	if _, watch = p.Watch(); watch != nil {
		t.Fatal("closed projector must return nil, never an already-closed channel")
	}
}

func TestCachedStatusAndWatchDoNotRefresh(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{{ID: "one", Phase: "waiting", Position: 2}}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	before, _ := p.Watch()
	// Invalidating the held root makes a real refresh fail on every platform.
	// Cached methods must still answer and must not set lastErr.
	if err := p.directory.Close(); err != nil {
		t.Fatal(err)
	}
	if state, pos := p.CachedStatus("BUILD", "one"); state != "queued" || pos != 2 {
		t.Fatal(state, pos)
	}
	if s, _ := p.Watch(); s != before || p.lastErr != nil {
		t.Fatal(s, p.lastErr)
	}
	_, _ = p.Status("build", "one")
	if p.lastErr == nil {
		t.Fatal("Status failed to inspect root")
	}
	s, err := p.State()
	if err == nil || len(s.Lanes) != 1 {
		t.Fatal(s, err)
	}
	// Cleanup owns Close; avoid closing the deliberately invalidated handle twice.
	dir, err := os.Open(p.root)
	if err != nil {
		t.Fatal(err)
	}
	p.directory = dir
}

func TestCachedEnqueuedAtReadsMemoryOnly(t *testing.T) {
	p, _ := fixture(t)
	p.mu.Lock()
	p.wakes["woke"] = WakeMeta{Details: Details{EnqueuedAt: 500}}
	p.wakes["bare"] = WakeMeta{}
	p.own["woke"] = execjob.LockMeta{StartedAt: 100}
	p.own["bare"] = execjob.LockMeta{StartedAt: 200}
	listings := p.rootListings
	p.mu.Unlock()
	// The wake payload's clock wins; a launch clock is the fallback, as details() reports.
	for domain, want := range map[string]int64{"woke": 500, "bare": 200, "absent": 0} {
		if got := p.CachedEnqueuedAt(domain); got != want || got != p.details(domain).EnqueuedAt {
			t.Fatal(domain, got, want)
		}
	}
	if p.rootListings != listings || p.lastErr != nil {
		t.Fatal("cached read touched the lock root", p.rootListings, p.lastErr)
	}
}

func TestSeenAtTracksCurrentPhaseOnly(t *testing.T) {
	p, f := fixture(t)
	now := int64(1000)
	p.now = func() time.Time { return time.UnixMilli(now) }
	f.attempts = []wslock.Attempt{{ID: "one", Phase: "waiting"}}
	s, err := p.State()
	if err != nil || s.Lanes[0].Waiters[0].SeenAt != now {
		t.Fatal(s, err)
	}
	rev := s.Revision
	now = 2000
	s, err = p.State()
	if err != nil || s.Revision != rev || s.Lanes[0].Waiters[0].SeenAt != 1000 {
		t.Fatal(s, err)
	}
	f.attempts[0].Phase = "held"
	s, err = p.State()
	if err != nil || s.Lanes[0].Holders[0].SeenAt != now {
		t.Fatal(s, err)
	}
	f.attempts = nil
	if err = p.Refresh(); err != nil {
		t.Fatal(err)
	}
	now = 3000
	f.attempts = []wslock.Attempt{{ID: "one", Phase: "waiting"}}
	s, err = p.State()
	if err != nil || s.Lanes[0].Waiters[0].SeenAt != now {
		t.Fatal(s, err)
	}
}

func TestFenceUnknownAttempt(t *testing.T) {
	p, _ := fixture(t)
	for _, lane := range []string{"build", "missing", "../bad"} {
		if err := p.Fence(context.Background(), lane, uuid.NewString()); !errors.Is(err, ErrUnknownAttempt) {
			t.Fatal(lane, err)
		}
	}
}

func realViewDomain(t *testing.T) wslock.Domain {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDomainFixture$")
	cmd.Env = append(os.Environ(), "WSLOCKVIEW_FIXTURE=1")
	// Caller-owned pipes: the Unix domain waiter may reap concurrently, so
	// exec-owned StdoutPipe/StdinPipe ends would race Wait's pipe closing.
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		t.Fatal(err)
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	d, err := wslock.StartDomain(cmd, uuid.NewString())
	// The start attempt duplicated the child ends into the supervisor;
	// drop the parent copies on every path so EOF is driven only by the
	// held parent ends (stdinW/stdoutR).
	_ = stdinR.Close()
	_ = stdoutW.Close()
	if err != nil {
		_ = stdinW.Close()
		_ = stdoutR.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	var line string
	var readErr error
	joined := false
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = stdinW.Close()
		if runtime.GOOS == "windows" {
			// Windows retains caller-owned Wait (exactly once); on Unix the
			// domain waiter is the sole reaper and must not be raced.
			_ = cmd.Wait()
		}
		_ = stdoutR.Close()
		if !joined {
			<-done
			joined = true
		}
		_ = d.Close()
	})
	go func() { line, readErr = bufio.NewReader(stdoutR).ReadString('\n'); close(done) }()
	wstestutil.WaitSignal(t, "domain ready", done)
	joined = true
	if readErr != nil || line != "ready\n" {
		t.Fatal(line, readErr)
	}
	return d
}

func TestFenceLiveHolderLetsWaiterAcquire(t *testing.T) {
	d1, d2 := realViewDomain(t), realViewDomain(t)
	root := t.TempDir()
	held, err := wslock.New(filepath.Join(root, "build"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	lease, err := held.Acquire(context.Background(), d1)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	waiting := make(chan struct{})
	var once sync.Once
	waiter, err := wslock.New(filepath.Join(root, "build"), wslock.Options{Event: func(e wslock.Event) {
		if e.Kind == "waiting" {
			once.Do(func() { close(waiting) })
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer waiter.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var second *wslock.Lease
	var acquireErr error
	go func() { second, acquireErr = waiter.Acquire(ctx, d2); close(done) }()
	defer func() {
		cancel()
		wstestutil.WaitSignal(t, "waiter joined", done)
		if second != nil {
			_ = d2.Fence(context.Background())
			_ = second.Release()
		}
	}()
	wstestutil.WaitSignal(t, "waiter published", waiting)
	p, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Fence(context.Background(), "build", d1.Identity().Domain); err != nil {
		t.Fatal(err)
	}
	if empty, err := d1.Empty(); err != nil || !empty {
		t.Fatal(empty, err)
	}
	wstestutil.WaitSignal(t, "waiter acquired after explicit fence", done)
	if acquireErr != nil {
		t.Fatal(acquireErr)
	}
}

func TestWatchAllSnapshotPathsAndRemoteCount(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{{ID: "one", Phase: "waiting", Position: 1, Liveness: wslock.Alive}}
	p.Track("one", execjob.LockMeta{Lane: "build", ExecID: "exec_one"})
	for _, op := range []struct {
		name string
		call func()
	}{
		{"Track", func() { p.Track("one", execjob.LockMeta{Lane: "build", ExecID: "exec_one"}) }},
		{"Wake", func() {
			if err := p.Wake(WakeMeta{Domain: "one", Lane: "build"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"Refresh", func() {
			if err := p.Refresh(); err != nil {
				t.Fatal(err)
			}
		}},
		{"State", func() {
			if _, err := p.State(); err != nil {
				t.Fatal(err)
			}
		}},
		{"Status", func() { p.Status("build", "one") }},
		{"Fence", func() {
			if err := p.Fence(context.Background(), "build", "one"); err != nil {
				t.Fatal(err)
			}
		}},
		{"Untrack", func() { p.Untrack("one") }},
	} {
		t.Run(op.name, func(t *testing.T) {
			before, watch := p.Watch()
			f.attempts[0].Position++
			op.call()
			wstestutil.WaitSignal(t, op.name+" revision", watch)
			after, _ := p.Watch()
			if after.Revision <= before.Revision {
				t.Fatal(before, after)
			}
		})
	}
	_, watch := p.Watch()
	p.Track("remote", execjob.LockMeta{Lane: "heavy", Profile: "build", ExecID: "exec_remote"})
	wstestutil.WaitSignal(t, "remote tracked", watch)
	if s, _ := p.Watch(); s.Remote != 1 || s.Queued != 1 {
		t.Fatal(s)
	}
}

func TestCachedStateNoFileIOAndDeepCopy(t *testing.T) {
	root := t.TempDir()
	l, err := wslock.New(filepath.Join(root, "build"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	p, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err = p.Refresh(); err != nil {
		t.Fatal(err)
	}
	listings, lanes := p.CountFileIO()
	for i := 0; i < 10; i++ {
		if _, err := p.CachedState(); err != nil {
			t.Fatal(err)
		}
	}
	afterListings, afterLanes := p.CountFileIO()
	if listings != afterListings || lanes != afterLanes {
		t.Fatalf("cached state touched files: listings %d -> %d lanes %+v -> %+v", listings, afterListings, lanes, afterLanes)
	}
	newState := func(rev uint64) State {
		return State{
			Revision: rev,
			Lanes: []Lane{{
				Name: "build",
				Holders: []Attempt{{
					Attempt: wslock.Attempt{ID: "one", Slots: []int{1}},
					Details: Details{SyncDirs: []string{"src"}, FetchPaths: []string{"out"}},
					Remote:  json.RawMessage(`{}`),
				}},
				Waiters: []Attempt{{
					Attempt: wslock.Attempt{ID: "one", Slots: []int{1}},
					Details: Details{SyncDirs: []string{"src"}, FetchPaths: []string{"out"}},
					Remote:  json.RawMessage(`{}`),
				}},
			}},
			Remote: []RemoteProfile{{
				Profile: "builder",
				Lanes:   json.RawMessage(`{}`),
				Attempts: []RemoteAttempt{{
					Domain:  "remote",
					Slots:   []int{2},
					Holder:  json.RawMessage(`{}`),
					Details: Details{SyncDirs: []string{"src"}, FetchPaths: []string{"out"}},
				}},
			}},
		}
	}
	rev := p.state.Revision
	p.state = newState(rev)
	want := newState(rev)
	wantJSON, err := json.Marshal(p.state)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.CachedState()
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotJSON, wantJSON) || !reflect.DeepEqual(got, want) {
		t.Fatalf("cached state mismatch: got %s want %s", gotJSON, wantJSON)
	}
	for _, items := range [][]Attempt{got.Lanes[0].Holders, got.Lanes[0].Waiters} {
		items[0].Slots[0] = 99
		items[0].SyncDirs[0] = "changed"
		items[0].FetchPaths[0] = "changed"
		items[0].Remote[0] = '['
	}
	got.Lanes[0].Holders = nil
	got.Lanes[0].Waiters = nil
	got.Lanes = nil
	got.Remote[0].Lanes[0] = '['
	got.Remote[0].Attempts[0].Slots[0] = 99
	got.Remote[0].Attempts[0].Holder[0] = '['
	got.Remote[0].Attempts[0].SyncDirs[0] = "changed"
	got.Remote[0].Attempts[0].FetchPaths[0] = "changed"
	got.Remote[0].Attempts = nil
	got.Remote = nil
	afterJSON, err := json.Marshal(p.state)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterJSON, wantJSON) || !reflect.DeepEqual(p.state, want) {
		t.Fatalf("cached state aliases projector memory: got %s want %s", afterJSON, wantJSON)
	}
	sentinel := errors.New("last refresh failed")
	p.lastErr = sentinel
	if _, err := p.CachedState(); !errors.Is(err, sentinel) {
		t.Fatal("lost last error", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = p.CachedState()
	closedJSON, merr := json.Marshal(got)
	if merr != nil {
		t.Fatal(merr)
	}
	if !errors.Is(err, sentinel) || !bytes.Equal(closedJSON, wantJSON) || !reflect.DeepEqual(got, want) {
		t.Fatal("closed state/error changed", got, err)
	}
	p.lastErr = nil
	if _, err := p.CachedState(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("closed projector has no error", err)
	}
}
