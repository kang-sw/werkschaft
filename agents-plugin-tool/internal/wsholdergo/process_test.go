package wsholdergo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type launchTransaction struct {
	fail                       string
	steps                      []string
	created, assigned, resumed bool
	waits, handles             int
}

func (t *launchTransaction) step(s string) error {
	t.steps = append(t.steps, s)
	if t.fail == s {
		return errors.New("injected " + s)
	}
	return nil
}
func (t *launchTransaction) CreateJob() error {
	if err := t.step("job"); err != nil {
		return err
	}
	t.handles++
	return nil
}
func (t *launchTransaction) CreateSuspended() error {
	if err := t.step("create_suspended_restricted_handles"); err != nil {
		return err
	}
	t.created = true
	t.handles += 2
	return nil
}
func (t *launchTransaction) Assign() error {
	if t.resumed {
		panic("assign after resume")
	}
	if err := t.step("assign"); err != nil {
		return err
	}
	t.assigned = true
	return nil
}
func (t *launchTransaction) Resume() error {
	if !t.assigned {
		panic("resume without Job")
	}
	if err := t.step("resume"); err != nil {
		return err
	}
	t.resumed = true
	return nil
}
func (t *launchTransaction) ReleaseThread() { t.steps = append(t.steps, "close_thread"); t.handles-- }
func (t *launchTransaction) Abort() {
	t.steps = append(t.steps, "abort")
	if t.created {
		t.waits++
	}
	t.handles = 0
}
func TestSuspendedOwnershipTransactionUnwind(t *testing.T) {
	for _, stage := range []string{"job", "create_suspended_restricted_handles", "assign", "resume", ""} {
		t.Run(stage, func(t *testing.T) {
			v := &launchTransaction{fail: stage}
			err := ownSuspended(v)
			if stage != "" {
				if err == nil || v.handles != 0 || v.resumed {
					t.Fatalf("failed transaction=%+v err=%v", v, err)
				}
				want := 0
				if v.created {
					want = 1
				}
				if v.waits != want {
					t.Fatal("partially created child was not waited exactly once")
				}
			} else {
				want := []string{"job", "create_suspended_restricted_handles", "assign", "resume", "close_thread"}
				if err != nil || !reflect.DeepEqual(v.steps, want) || v.handles != 2 {
					t.Fatalf("transaction=%+v err=%v", v, err)
				}
			}
		})
	}
}

type droppedJobNotification struct {
	counts   []uint32
	waits    int
	queryErr error
}

func (j *droppedJobNotification) ActiveProcesses() (uint32, error) {
	if j.queryErr != nil {
		return 0, j.queryErr
	}
	n := j.counts[0]
	if len(j.counts) > 1 {
		j.counts = j.counts[1:]
	}
	return n, nil
}
func (j *droppedJobNotification) WaitHint(d time.Duration) error {
	j.waits++
	if d <= 0 || d > 100*time.Millisecond {
		return errors.New("unbounded Job kernel wait")
	}
	return nil
}
func TestJobCompletionReconcilesDroppedNotification(t *testing.T) {
	// WaitHint deliberately delivers no ACTIVE_PROCESS_ZERO event. Authoritative
	// Job accounting still completes; no real timer or observation window runs.
	j := &droppedJobNotification{counts: []uint32{2, 1, 0}}
	if err := waitJobEmpty(j); err != nil || j.waits != 2 {
		t.Fatalf("job=%+v err=%v", j, err)
	}
	j = &droppedJobNotification{queryErr: errors.New("query failed")}
	if err := waitJobEmpty(j); err == nil {
		t.Fatal("failed accounting query treated as completion")
	}
}

// TestHolderChild is an ordinary test in the parent and a deterministic pipe
// fixture only when explicitly invoked with the private argument marker.
func TestHolderChild(t *testing.T) {
	i := -1
	for n, arg := range os.Args {
		if arg == "--wsholder-child" {
			i = n
			break
		}
	}
	if i < 0 {
		return
	}
	if i+1 >= len(os.Args) {
		os.Exit(2)
	}
	switch os.Args[i+1] {
	case "echo":
		io.Copy(os.Stdout, os.Stdin)
		os.Stderr.Write([]byte("stderr-final\n"))
	case "emit":
		os.Stdout.Write([]byte{0, 0xff, '\n'})
		os.Stderr.Write([]byte("err\n"))
	case "wait":
		fmt.Fprintln(os.Stdout, "ready")
		io.Copy(io.Discard, os.Stdin)
	case "environment":
		env := os.Environ()
		sort.Strings(env)
		fmt.Fprint(os.Stdout, strings.Join(env, "\n"))
	case "descendant":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(3)
		}
		cmd := exec.Command(exe, "-test.run=^TestHolderChild$", "--", "--wsholder-child", "wait")
		cmd.Env = []string{}
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if cmd.Start() != nil {
			os.Exit(4)
		}
		fmt.Fprintf(os.Stdout, "descendant:%d\n", cmd.Process.Pid)
	default:
		os.Exit(5)
	}
	os.Exit(0)
}
func nativeSpec(t *testing.T, id, kind, mode string) SpawnSpec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Pipe fixtures never write to cwd. Use the package directory so a live
	// sibling cannot pin a per-child TempDir before service cleanup runs.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return SpawnSpec{ChildID: id, Kind: kind, Cwd: cwd, Argv: []string{exe, "-test.run=^TestHolderChild$", "--", "--wsholder-child", mode}, Env: []string{}}
}
func nativeContext(t *testing.T) context.Context {
	t.Helper()
	// One fixture includes 64 actual image launches. Bound the complete caller
	// session with a CI-aware helper budget, not a per-process timing assertion.
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	t.Cleanup(cancel)
	return ctx
}

type eventLog struct {
	mu     sync.Mutex
	events map[string][]Event
	done   chan struct{}
}

func collect(t *testing.T, c *Client) *eventLog {
	t.Helper()
	log := &eventLog{events: make(map[string][]Event), done: make(chan struct{})}
	go func() {
		defer close(log.done)
		for e := range c.Events() {
			log.mu.Lock()
			log.events[e.ChildID] = append(log.events[e.ChildID], e)
			log.mu.Unlock()
		}
	}()
	t.Cleanup(func() { c.Close(); wstestutil.WaitSignal(t, "event collector joined", log.done) })
	return log
}
func (l *eventLog) snapshot(id string) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Event(nil), l.events[id]...)
}
func (l *eventLog) waitExit(t *testing.T, id string) []Event {
	t.Helper()
	var events []Event
	wstestutil.Wait(t, "ordered exit event", func() (bool, string) {
		events = l.snapshot(id)
		for _, e := range events {
			if e.Op == "exit" {
				return true, fmt.Sprint(events)
			}
		}
		return false, fmt.Sprint(events)
	})
	return events
}

func TestNativeMultiplexedChildrenAndExecBurst(t *testing.T) {
	s := testService(t, Options{})
	a, b := testClient(t, s), testClient(t, s)
	logs := []*eventLog{collect(t, a), collect(t, b)}
	clients := []*Client{a, b}
	ctx := nativeContext(t)
	for i, kind := range []string{"lead", "worker"} {
		id, err := clients[i].Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		spec := nativeSpec(t, id, kind, "echo")
		v, err := clients[i].Spawn(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = clients[i].Stdin(ctx, id, v.AttachmentEpoch, []byte("hello\nlast"), true); err != nil {
			t.Fatal(err)
		}
		events := logs[i].waitExit(t, id)
		var stdout, stderr []byte
		var exitSeq uint64
		for _, e := range events {
			if e.Op == "output" {
				if exitSeq > 0 {
					t.Fatal("output after exit")
				}
				if e.Stream == "stdout" {
					stdout = append(stdout, e.Data...)
				} else {
					stderr = append(stderr, e.Data...)
				}
			}
			if e.Op == "exit" {
				exitSeq = e.Seq
				if e.Totals.Combined != uint64(len("hello\nlaststderr-final\n")) {
					t.Fatalf("totals=%+v", e.Totals)
				}
			}
		}
		if string(stdout) != "hello\nlast" || string(stderr) != "stderr-final\n" {
			t.Fatalf("stdout=%q stderr=%q", stdout, stderr)
		}
	}
	// One service, two independent connections and 64 short OS children. Event
	// collectors run independently of caller replies; no Python/listener helper.
	ids := make([]string, 64)
	for i := range ids {
		c := clients[i%2]
		id, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
		if _, err = c.Spawn(ctx, nativeSpec(t, id, "exec", "emit")); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range ids {
		events := logs[i%2].waitExit(t, id)
		var stdout, stderr []byte
		var count int
		for _, e := range events {
			switch e.Op {
			case "output":
				if e.Stream == "stdout" {
					if e.StreamOffset != uint64(len(stdout)) {
						t.Fatal("stdout offset")
					}
					stdout = append(stdout, e.Data...)
				} else {
					if e.StreamOffset != uint64(len(stderr)) {
						t.Fatal("stderr offset")
					}
					stderr = append(stderr, e.Data...)
				}
			case "exit":
				count++
				if *e.Totals != (Totals{Stdout: 3, Stderr: 4, Combined: 7}) {
					t.Fatal("exit totals")
				}
			}
		}
		if !bytes.Equal(stdout, []byte{0, 0xff, '\n'}) || string(stderr) != "err\n" || count != 1 {
			t.Fatalf("child %s output=%q stderr=%q exit=%d", id, stdout, stderr, count)
		}
	}
}

func TestNativeExplicitEnvironmentAndChildPATH(t *testing.T) {
	t.Setenv("HOLDER_PRIVATE_STALE_ENV", "must-not-inherit")
	s := testService(t, Options{})
	c := testClient(t, s)
	log := collect(t, c)
	ctx := testContext(t)
	for _, env := range [][]string{{}, {"ONLY=value"}} {
		id, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		spec := nativeSpec(t, id, "exec", "environment")
		spec.Env = env
		if _, err = c.Spawn(ctx, spec); err != nil {
			t.Fatal(err)
		}
		events := log.waitExit(t, id)
		var output []byte
		for _, e := range events {
			if e.Op == "output" {
				output = append(output, e.Data...)
			}
		}
		if strings.Contains(string(output), "HOLDER_PRIVATE_STALE_ENV") {
			t.Fatal("service environment leaked")
		}
		if len(env) == 0 && len(output) != 0 {
			t.Fatalf("empty env inherited %q", output)
		}
		if len(env) > 0 && string(output) != "ONLY=value" {
			t.Fatalf("explicit env=%q", output)
		}
	}
	// Resolve a bare argv[0] from a child-supplied PATH, independently of the
	// service PATH. Use a symlink to the real fixture executable on this host.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := "explicit-holder-fixture"
	if filepath.Ext(exe) == ".exe" {
		name += ".exe"
	}
	if err = os.Symlink(exe, filepath.Join(dir, name)); err != nil {
		t.Skipf("host cannot create fixture symlink: %v", err)
	}
	spec := nativeSpec(t, "unused", "exec", "emit")
	spec.Argv[0] = name
	spec.Env = []string{"PATH=" + dir}
	resolved, err := executableFor(spec)
	if err != nil || resolved != filepath.Join(dir, name) {
		t.Fatalf("resolve=%q %v", resolved, err)
	}
	spec.Env = []string{}
	if _, err = executableFor(spec); err == nil {
		t.Fatal("empty child env used service PATH")
	}
}

func TestNativeTargetedStopAndRootExitDescendantCleanup(t *testing.T) {
	if runNativeStopGuardian(t) {
		return
	}
	s := testService(t, Options{})
	c := testClient(t, s)
	log := collect(t, c)
	ctx := testContext(t)
	ids := make([]string, 2)
	epochs := make([]uint64, 2)
	for i := range ids {
		id, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
		v, err := c.Spawn(ctx, nativeSpec(t, id, "worker", "wait"))
		if err != nil {
			t.Fatal(err)
		}
		epochs[i] = v.AttachmentEpoch
	}
	if err := c.Stop(ctx, ids[0], epochs[0]); err != nil {
		t.Fatal(err)
	}
	log.waitExit(t, ids[0])
	if v, err := c.Status(ctx, ids[1]); err != nil || v.State != "running" {
		t.Fatalf("sibling was stopped: %+v %v", v, err)
	}
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Spawn(ctx, nativeSpec(t, id, "exec", "descendant")); err != nil {
		t.Fatal(err)
	}
	var descendant int
	wstestutil.Wait(t, "descendant PID announced", func() (bool, string) {
		for _, e := range log.snapshot(id) {
			if e.Op == "output" {
				_, _ = fmt.Sscanf(string(e.Data), "descendant:%d", &descendant)
			}
		}
		return descendant > 0, fmt.Sprint(log.snapshot(id))
	})
	reapNativeDescendant(t, descendant)
	events := log.waitExit(t, id)
	var output []byte
	for _, e := range events {
		if e.Op == "output" {
			output = append(output, e.Data...)
		}
	}
	if !strings.Contains(string(output), "descendant:") {
		t.Fatalf("descendant not started: %q", output)
	}
	if v := waitState(t, s, id, "exited"); v.Exit.Reason == "output_drain_cutoff" || v.Exit.Reason == "tree_cleanup_failed" {
		t.Fatalf("tree cleanup=%+v", v.Exit)
	}
}

func TestLostSpawnReplyReattachAndPendingDedup(t *testing.T) {
	p := newProcess()
	entered, release := make(chan struct{}), make(chan struct{})
	var starts atomic.Int32
	var once sync.Once
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) {
		starts.Add(1)
		close(entered)
		<-release
		return p, nil
	})})
	a := testClient(t, s)
	ctx := testContext(t)
	id, err := a.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := fakeSpec(t, id)
	first := make(chan struct{})
	var firstErr error
	go func() { _, firstErr = a.Spawn(ctx, spec); close(first) }()
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	wstestutil.WaitSignal(t, "spawn admitted before lost reply", entered)
	a.Close()
	wstestutil.WaitSignal(t, "lost reply returned", first)
	var typed *Error
	if !errors.As(firstErr, &typed) || !typed.Uncertain {
		t.Fatalf("spawn outcome=%v", firstErr)
	}
	b := testClient(t, s)
	second := make(chan struct{})
	var result Status
	var secondErr error
	go func() { result, secondErr = b.Spawn(ctx, spec); close(second) }()
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "dedup launch reply", second)
	if secondErr != nil || starts.Load() != 1 || result.State != "running" {
		t.Fatalf("status=%+v starts=%d err=%v", result, starts.Load(), secondErr)
	}
	if _, err = b.Attach(ctx, id, 0); err != nil {
		t.Fatal(err)
	}
}
