package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cutoverNopInput struct{}

func (cutoverNopInput) Write(b []byte) (int, error) { return len(b), nil }
func (cutoverNopInput) Close() error                { return nil }

type cutoverCoreProcess struct {
	out    *io.PipeReader
	outW   *io.PipeWriter
	errOut *io.PipeReader
	errW   *io.PipeWriter
	done   chan struct{}
	once   sync.Once
}

func newCutoverCoreProcess() *cutoverCoreProcess {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	return &cutoverCoreProcess{out: outR, outW: outW, errOut: errR, errW: errW, done: make(chan struct{})}
}
func (p *cutoverCoreProcess) PID() int              { return 4242 }
func (p *cutoverCoreProcess) Stdin() io.WriteCloser { return cutoverNopInput{} }
func (p *cutoverCoreProcess) Stdout() io.ReadCloser { return p.out }
func (p *cutoverCoreProcess) Stderr() io.ReadCloser { return p.errOut }
func (p *cutoverCoreProcess) Wait() core.ExitStatus {
	<-p.done
	return core.ExitStatus{Code: 7}
}
func (p *cutoverCoreProcess) SignalTree(string) error { p.finish(); return nil }
func (p *cutoverCoreProcess) Close() error            { return nil }
func (p *cutoverCoreProcess) finish() {
	p.once.Do(func() {
		_ = p.outW.Close()
		_ = p.errW.Close()
		close(p.done)
	})
}

// cutoverHolderFixture runs a real in-process Core holder service, its
// authenticated record, and an original-owner holderhub.Hub with the normal
// durable-exit-before-Ack path.
type cutoverHolderFixture struct {
	t   *testing.T
	dir string

	svc    *core.Service
	client *core.Client
	hub    *holderhub.Hub

	mu       sync.Mutex
	procs    []*cutoverCoreProcess
	gate     chan struct{}
	gateOnce sync.Once
	entered  chan struct{}
	exits    atomic.Int32
}

func startCutoverHolderFixture(t *testing.T, dir string) *cutoverHolderFixture {
	t.Helper()
	f := &cutoverHolderFixture{t: t, dir: dir, entered: make(chan struct{})}
	endpoint := core.Endpoint{
		ID: strings.Repeat("1", 32), Kind: "core", ProtocolVersion: 1,
		BinaryHash: strings.Repeat("2", 64), Token: strings.Repeat("a", 64),
	}
	ready, ended := make(chan struct{}), make(chan struct{})
	var recordPath string
	svc, err := core.NewService(core.Options{
		Endpoint: endpoint,
		Starter: core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
			p := newCutoverCoreProcess()
			f.mu.Lock()
			f.procs = append(f.procs, p)
			f.mu.Unlock()
			return p, nil
		}),
		Hooks: core.Hooks{
			Ready:   func(context.Context, core.Endpoint) error { close(ready); return nil },
			Cleanup: func(context.Context, core.Endpoint) error { return os.Remove(recordPath) },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = svc.Serve(ctx, listener) }()
	wstestutil.WaitSignal(t, "Core holder ready", ready)
	f.svc = svc
	f.client, err = core.Dial(context.Background(), svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(svc.Endpoint().Address)
	port, _ := strconv.Atoi(portText)
	unsafe := false
	record := core.Record{
		Schema: 1, ID: endpoint.ID, PID: 9999, Port: port, Token: endpoint.Token,
		Kind: "core", ProtocolVersion: 1, BinaryHash: endpoint.BinaryHash,
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe,
	}
	if err := os.MkdirAll(filepath.Join(dir, "holders-go"), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	recordPath = filepath.Join(dir, "holders-go", record.Generation()+".json")
	if err := os.WriteFile(recordPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := core.NewManager(core.EnsureOptions{CacheDir: dir, Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: endpoint.BinaryHash}})
	if err != nil {
		t.Fatal(err)
	}
	f.hub = holderhub.New(holderhub.Options{
		Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName)}),
		Core:   manager,
		OnExit: f.onExit,
	})
	t.Cleanup(func() {
		f.close(cancel, ended)
	})
	f.hub.Scan()
	return f
}

func (f *cutoverHolderFixture) onExit(desc wsholder.Descriptor, exit wsholder.Exit) error {
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		f.gateOnce.Do(func() { close(f.entered) })
		<-gate
	}
	dir := filepath.Join(f.dir, "durable-exits")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	code := 0
	if exit.ExitCode != nil {
		code = *exit.ExitCode
	}
	raw, err := json.Marshal(map[string]any{"id": desc.ID, "code": code, "reason": exit.Reason})
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, strings.ReplaceAll(desc.ID, string(os.PathSeparator), "_")+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, strings.ReplaceAll(desc.ID, string(os.PathSeparator), "_")+".json")); err != nil {
		return err
	}
	f.exits.Add(1)
	return nil
}

func (f *cutoverHolderFixture) close(cancel context.CancelFunc, ended <-chan struct{}) {
	f.mu.Lock()
	if f.gate != nil {
		select {
		case <-f.gate:
		default:
			close(f.gate)
		}
	}
	procs := append([]*cutoverCoreProcess(nil), f.procs...)
	f.mu.Unlock()
	for _, p := range procs {
		p.finish()
	}
	if f.hub != nil {
		f.hub.Close()
	}
	if f.client != nil {
		_ = f.client.Close()
	}
	cancel()
	wstestutil.WaitSignal(f.t, "Core holder joined", ended)
}

func (f *cutoverHolderFixture) children() []core.Status {
	f.t.Helper()
	ctx, cancel := wstestutil.WaitContext(f.t)
	defer cancel()
	inv, err := f.client.List(ctx, core.ListOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	return inv.Children
}

func (f *cutoverHolderFixture) waitChild(pred func(core.Status) bool, condition string) core.Status {
	f.t.Helper()
	var got core.Status
	wstestutil.Wait(f.t, condition, func() (bool, string) {
		children := f.children()
		if len(children) == 1 && pred(children[0]) {
			got = children[0]
			return true, fmt.Sprintf("%+v", children)
		}
		return false, fmt.Sprintf("%+v", children)
	})
	return got
}

func (f *cutoverHolderFixture) launch(spawn bool) string {
	f.t.Helper()
	id, err := f.hub.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"lead"}`)})
	if err != nil {
		f.t.Fatal(err)
	}
	if spawn {
		if _, err := f.hub.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.dir, Mode: "pipe"}); err != nil {
			f.t.Fatal(err)
		}
	}
	return id
}

func (f *cutoverHolderFixture) finishLatest() {
	f.t.Helper()
	f.mu.Lock()
	if len(f.procs) == 0 {
		f.mu.Unlock()
		f.t.Fatal("no Core child process started")
	}
	p := f.procs[len(f.procs)-1]
	f.mu.Unlock()
	p.finish()
}

func (f *cutoverHolderFixture) startRacing(kind string) string {
	f.t.Helper()
	switch kind {
	case "reserved":
		id := f.launch(false)
		f.waitChild(func(st core.Status) bool { return st.State == "reserved" && !st.Acked }, "reserved Core child")
		return id
	case "live":
		id := f.launch(true)
		f.waitChild(func(st core.Status) bool { return st.State == "running" && !st.Acked }, "live Core child")
		return id
	case "unacked":
		f.mu.Lock()
		f.gate = make(chan struct{})
		f.mu.Unlock()
		id := f.launch(true)
		f.waitChild(func(st core.Status) bool { return st.State == "running" && !st.Acked }, "live Core child before exit")
		f.finishLatest()
		wstestutil.WaitSignal(f.t, "original owner durable exit callback entered", f.entered)
		f.waitChild(func(st core.Status) bool { return st.State == "exited" && !st.Acked }, "unacknowledged Core exit")
		return id
	default:
		f.t.Fatalf("unknown racing kind %q", kind)
		return ""
	}
}

func (f *cutoverHolderFixture) consumeRacing(kind, id string) {
	f.t.Helper()
	switch kind {
	case "reserved":
		if _, err := f.hub.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.dir, Mode: "pipe"}); err != nil {
			f.t.Fatal(err)
		}
		f.waitChild(func(st core.Status) bool { return st.State == "running" }, "spawned racing reservation")
		f.finishLatest()
	case "live":
		f.finishLatest()
	case "unacked":
		f.mu.Lock()
		gate := f.gate
		f.mu.Unlock()
		close(gate)
	}
	f.waitChild(func(st core.Status) bool { return st.State == "exited" && st.Acked }, "original owner durable exit and Ack")
	wstestutil.Wait(f.t, "durable exit written before Ack", func() (bool, string) {
		return f.exits.Load() == 1, fmt.Sprint(f.exits.Load())
	})
}

func cutoverOldTreeSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if slash := filepath.ToSlash(rel); slash == lockFileName || strings.HasSuffix(slash, ".start.lock") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func cutoverSameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestHolderCutoverStartRealStoreAndFaultRecovery(t *testing.T) {
	t.Run("clean real holder service initializes and compatible restart skips preflight", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		sentinel := filepath.Join(dir, "sessions", "oldreply0001", "transcript.jsonl")
		if err := os.MkdirAll(filepath.Dir(sentinel), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sentinel, []byte("retained transcript\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fixture := startCutoverHolderFixture(t, dir)
		keys := &sessionKeysFixture{bindFn: func(string) error {
			if got := readTestMinorFloor(t, dir); got != "0.56\n" {
				t.Errorf("floor at BindSessions = %q, want 0.56\\n", got)
			}
			if _, err := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("metadata opened before BindSessions: %v", err)
			}
			return nil
		}}
		hooks := holderCutoverStartHooks{preflight: func(ctx context.Context, gotDir string) error {
			if gotDir != dir {
				t.Errorf("preflight dir = %q, want %q", gotDir, dir)
			}
			if got := readTestMinorFloor(t, dir); got != "0.55\n" {
				t.Errorf("floor advanced before locked recheck: %q", got)
			}
			if _, err := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("metadata opened before locked recheck: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("endpoint published before locked recheck: %v", err)
			}
			return preflightHolderCutover(ctx, gotDir)
		}}
		d, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			SessionKeys: keys, Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
		if err != nil {
			t.Fatalf("StartDaemon with real holder service: %v", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after cutover = %q, want 0.56\\n", got)
		}
		if _, err := os.Stat(filepath.Join(dir, "metadata.sqlite")); err != nil {
			t.Fatalf("metadata store missing after cutover: %v", err)
		}
		if raw, err := os.ReadFile(sentinel); err != nil || string(raw) != "retained transcript\n" {
			t.Fatalf("old data changed: %q (%v)", raw, err)
		}
		d.Close()
		waitDone(t, d)
		if children := fixture.children(); len(children) != 0 {
			t.Fatalf("unexpected Core children: %+v", children)
		}

		hooks.preflight = func(context.Context, string) error {
			t.Error("preflight called for compatible 0.56.1 restart")
			return errors.New("preflight must be skipped")
		}
		d2, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.1", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
		if err != nil {
			t.Fatalf("compatible restart with live Core: %v", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after compatible restart = %q, want 0.56\\n", got)
		}
		if got := fixture.children(); len(got) != 0 {
			t.Fatalf("live Core unavailable after compatible restart: %+v", got)
		}
		d2.Close()
		waitDone(t, d2)
	})

	t.Run("malformed and unreadable floor fail closed before preflight", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			setup func(*testing.T, string)
		}{
			{"malformed", func(t *testing.T, dir string) {
				writeTestMinorFloor(t, dir, "not-a-floor\n")
			}},
			{"unreadable", func(t *testing.T, dir string) {
				if err := os.Mkdir(filepath.Join(dir, MinorFloorFile), 0o700); err != nil {
					t.Fatal(err)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				tc.setup(t, dir)
				before := cutoverOldTreeSnapshot(t, dir)
				preflightCalled := false
				hooks := holderCutoverStartHooks{preflight: func(context.Context, string) error {
					preflightCalled = true
					return nil
				}}
				d, err := startDaemonWithHooks(DaemonOptions{
					Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
					Harnesses: testHarnessTraits(),
				}, func(*planUsageStore) {}, hooks)
				if d != nil {
					d.Close()
				}
				if err == nil {
					t.Fatal("crossing admitted with malformed/unreadable floor")
				}
				if preflightCalled {
					t.Fatal("preflight ran before floor validation")
				}
				if after := cutoverOldTreeSnapshot(t, dir); !cutoverSameTree(before, after) {
					t.Fatalf("floor failure changed tree:\nbefore %v\nafter  %v", before, after)
				}
			})
		}
	})

	t.Run("locked recheck failure preserves old floor and recovers forward", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		bad := filepath.Join(dir, "holders-go", "unexpected-dir")
		if err := os.MkdirAll(bad, 0o700); err != nil {
			t.Fatal(err)
		}
		before := cutoverOldTreeSnapshot(t, dir)
		d, err := StartDaemon(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		})
		if d != nil {
			d.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "holder cutover recheck under "+lockFileName) ||
			!strings.Contains(err.Error(), "restart the original owner") {
			t.Fatalf("StartDaemon err = %v, want actionable locked recheck failure", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.55\n" {
			t.Fatalf("floor after failed locked recheck = %q, want 0.55\\n", got)
		}
		if after := cutoverOldTreeSnapshot(t, dir); !cutoverSameTree(before, after) {
			t.Fatalf("locked recheck failure changed tree:\nbefore %v\nafter  %v", before, after)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("locked recheck failure opened metadata store: %v", statErr)
		}
		if err := os.RemoveAll(bad); err != nil {
			t.Fatal(err)
		}
		d2, err := StartDaemon(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		})
		if err != nil {
			t.Fatalf("forward recovery after fixing holder namespace: %v", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after recovery = %q, want 0.56\\n", got)
		}
		d2.Close()
		waitDone(t, d2)
	})

	t.Run("floor verification failure preserves old floor before bind", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		keys := &sessionKeysFixture{}
		hooks := holderCutoverStartHooks{updateFloor: func(string, string, MinorVersion, bool, bool) error { return nil }}
		d, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			SessionKeys: keys, Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
		if d != nil {
			d.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "verify minor floor") {
			t.Fatalf("StartDaemon err = %v, want verify minor floor failure", err)
		}
		if keys.bindCalls.Load() != 0 {
			t.Fatalf("BindSessions called %d times after floor verification failure", keys.bindCalls.Load())
		}
		if got := readTestMinorFloor(t, dir); got != "0.55\n" {
			t.Fatalf("floor after verification failure = %q, want 0.55\\n", got)
		}
		if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("endpoint published after verification failure: %v", statErr)
		}
	})

	t.Run("metadata open failure keeps fence and same-version restart recovers", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		storePath := filepath.Join(dir, "metadata.sqlite")
		if err := os.Chmod(storePath, 0o400); err != nil {
			t.Fatal(err)
		}
		d, err := StartDaemon(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		})
		if d != nil {
			d.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "open metadata store") {
			t.Fatalf("StartDaemon err = %v, want metadata open failure", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after metadata open failure = %q, want durable 0.56\\n", got)
		}
		if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("endpoint published after metadata open failure: %v", statErr)
		}
		if err := os.Chmod(storePath, 0o600); err != nil {
			t.Fatal(err)
		}
		hooks := holderCutoverStartHooks{preflight: func(context.Context, string) error {
			t.Error("preflight called on compatible restart after committed floor")
			return errors.New("preflight must be skipped")
		}}
		d2, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
		if err != nil {
			t.Fatalf("same-version recovery after metadata open failure: %v", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after same-version recovery = %q, want 0.56\\n", got)
		}
		d2.Close()
		waitDone(t, d2)
	})

	t.Run("metadata recovery failure keeps fence", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		if err := os.WriteFile(filepath.Join(dir, railLayoutFileName), []byte("{malformed"), 0o600); err != nil {
			t.Fatal(err)
		}
		d, err := StartDaemon(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		})
		if d != nil {
			d.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "restore archived layout") {
			t.Fatalf("StartDaemon err = %v, want archive layout recovery failure", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after metadata recovery failure = %q, want durable 0.56\\n", got)
		}
		if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("endpoint published after metadata recovery failure: %v", statErr)
		}
	})

	t.Run("newer-compatible restart skips preflight and advances floor", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.56\n")
		hooks := holderCutoverStartHooks{preflight: func(context.Context, string) error {
			t.Error("preflight called on newer-compatible restart")
			return errors.New("preflight must be skipped")
		}}
		d, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.57.0", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
		if err != nil {
			t.Fatalf("newer-compatible restart: %v", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.57\n" {
			t.Fatalf("floor after newer-compatible restart = %q, want 0.57\\n", got)
		}
		d.Close()
		waitDone(t, d)
	})

	t.Run("publication failure keeps fence and same-version restart recovers", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		d, err := StartDaemon(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
			OnMetaReady: func(*Daemon, *wsmeta.Store, *wsmeta.Snapshot) {
				if mkErr := os.Mkdir(filepath.Join(dir, endpointFileName), 0o700); mkErr != nil {
					t.Fatal(mkErr)
				}
			},
		})
		if d != nil {
			d.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "write endpoint file") {
			t.Fatalf("StartDaemon err = %v, want publication failure", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after publication failure = %q, want durable 0.56\\n", got)
		}
		if err := os.Remove(filepath.Join(dir, endpointFileName)); err != nil {
			t.Fatal(err)
		}
		hooks := holderCutoverStartHooks{preflight: func(context.Context, string) error {
			t.Error("preflight called on compatible restart after publication failure")
			return errors.New("preflight must be skipped")
		}}
		d2, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
		if err != nil {
			t.Fatalf("recovery after publication failure: %v", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after publication recovery = %q, want 0.56\\n", got)
		}
		d2.Close()
		waitDone(t, d2)
	})
}
