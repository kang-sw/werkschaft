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
	"github.com/kang-sw/devenv/internal/wsproctree"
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

func (p *cutoverCoreProcess) Resize(int, int) error { return nil }

type cutoverExitGate struct {
	gate    chan struct{}
	entered chan struct{}
	once    sync.Once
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

// cutoverHolderFixture runs a real in-process holder service (Core, PTY or
// standalone v1 shard), its authenticated record, and an original-owner
// holderhub.Hub with the normal durable-exit-before-Ack path.
type cutoverHolderFixture struct {
	t   *testing.T
	dir string

	kind    string
	harness string
	argv    []string
	session string

	svc        *core.Service
	client     *core.Client
	hub        *holderhub.Hub
	manager    *core.Manager
	record     core.Record
	recordPath string

	mu    sync.Mutex
	procs []*cutoverCoreProcess
	specs []core.SpawnSpec
	gate  *cutoverExitGate
	exits atomic.Int32

	ownerDone  chan struct{}
	shardEvent chan core.Event
	ownerRaw   string
	ownerID    string
	ownerEpoch uint64
	ownerErr   error
}

func startCutoverHolderFixture(t *testing.T, dir string) *cutoverHolderFixture {
	t.Helper()
	return startCutoverRoleFixture(t, dir, "core", "", nil, "")
}

func cutoverRoleEndpoint(kind string) core.Endpoint {
	id, hash := strings.Repeat("1", 32), strings.Repeat("2", 64)
	switch kind {
	case "pty":
		id, hash = strings.Repeat("3", 32), strings.Repeat("4", 64)
	case "shard":
		id, hash = strings.Repeat("5", 32), strings.Repeat("6", 64)
	}
	return core.Endpoint{
		ID: id, Kind: kind, ProtocolVersion: core.ProtocolVersion,
		BinaryHash: hash, Token: strings.Repeat("a", 64),
	}
}

func cutoverMappedID(kind, raw string) string {
	prefix := "gc-"
	switch kind {
	case "pty":
		prefix = "gp-"
	case "shard":
		prefix = "gs-"
	}
	return prefix + strings.ReplaceAll(raw, ":", "-")
}

func startCutoverRoleFixture(t *testing.T, dir, kind, harness string, argv []string, session string) *cutoverHolderFixture {
	t.Helper()
	f := &cutoverHolderFixture{t: t, dir: dir, kind: kind, harness: harness, argv: append([]string(nil), argv...), session: session}
	endpoint := cutoverRoleEndpoint(kind)
	ready, ended := make(chan struct{}), make(chan struct{})
	var recordPath string
	svc, err := core.NewService(core.Options{
		Endpoint: endpoint,
		Starter: core.StartFunc(func(_ context.Context, spec core.SpawnSpec) (core.Process, error) {
			p := newCutoverCoreProcess()
			f.mu.Lock()
			f.procs = append(f.procs, p)
			f.specs = append(f.specs, spec)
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
		Schema: 1, ID: endpoint.ID, PID: os.Getpid(), Port: port, Token: endpoint.Token,
		Kind: kind, ProtocolVersion: core.ProtocolVersion, BinaryHash: endpoint.BinaryHash,
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe,
	}
	recordDir := filepath.Join(dir, "holders-go")
	if kind == "pty" {
		recordDir = filepath.Join(recordDir, "pty")
	} else if kind == "shard" {
		recordDir = filepath.Join(recordDir, "shards")
	}
	if err := os.MkdirAll(recordDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	recordPath = filepath.Join(recordDir, record.Generation()+".json")
	if err := os.WriteFile(recordPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	managerKind := ""
	if kind == "pty" {
		managerKind = "pty"
	}
	manager, err := core.NewManager(core.EnsureOptions{Kind: managerKind, CacheDir: dir, Executable: core.ExecutableIdentity{Path: exe, Hash: endpoint.BinaryHash}})
	if err != nil {
		t.Fatal(err)
	}
	f.manager = manager
	f.record = record
	f.recordPath = recordPath
	t.Cleanup(func() {
		f.close(cancel, ended)
	})
	if kind == "shard" {
		// The standalone v1 shard old owner consumes exit events directly
		// over the authenticated client protocol. Scanning through a new Hub
		// would fence an unowned standalone shard as drain-only.
		f.ownerDone = make(chan struct{})
		f.shardEvent = make(chan core.Event, 1024)
		f.client.SetEventHandler(func(ev core.Event) {
			select {
			case f.shardEvent <- ev:
			default:
			}
		})
		go f.ownerLoop()
		return f
	}
	hubOpts := holderhub.Options{
		Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName)}),
		OnExit: f.onExit,
	}
	if kind == "pty" {
		hubOpts.PTY = manager
	} else {
		hubOpts.Core = manager
	}
	f.hub = holderhub.New(hubOpts)
	f.hub.Scan()
	return f
}

func (f *cutoverHolderFixture) ownerLoop() {
	for {
		select {
		case <-f.ownerDone:
			return
		case ev := <-f.shardEvent:
			if ev.Op == "exit" {
				f.ownerConsumeExit(ev)
			}
		}
	}
}

// ownerConsumeExit is the old owner's normal durable exit-before-Ack path for
// a standalone v1 shard child.
func (f *cutoverHolderFixture) ownerConsumeExit(ev core.Event) {
	f.mu.Lock()
	raw, id := f.ownerRaw, f.ownerID
	f.mu.Unlock()
	if raw == "" || ev.ChildID != raw {
		return
	}
	code := 0
	reason := "exit"
	stopped := time.Now().UTC().Format(time.RFC3339Nano)
	if ev.Exit != nil {
		code = ev.Exit.Code
		if ev.Exit.Reason != "" {
			reason = ev.Exit.Reason
		}
		if ev.Exit.StoppedAt != "" {
			stopped = ev.Exit.StoppedAt
		}
	}
	desc := wsholder.Descriptor{ID: id}
	durable := wsholder.Exit{ExitCode: &code, Reason: reason, StoppedAt: stopped}
	if err := f.onExit(desc, durable); err != nil {
		f.mu.Lock()
		if f.ownerErr == nil {
			f.ownerErr = err
		}
		f.mu.Unlock()
		return
	}
	if err := f.client.Ack(context.Background(), ev.ChildID); err != nil {
		f.mu.Lock()
		if f.ownerErr == nil {
			f.ownerErr = err
		}
		f.mu.Unlock()
	}
}

func (f *cutoverHolderFixture) onExit(desc wsholder.Descriptor, exit wsholder.Exit) error {
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		gate.once.Do(func() { close(gate.entered) })
		<-gate.gate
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
		case <-f.gate.gate:
		default:
			close(f.gate.gate)
		}
	}
	procs := append([]*cutoverCoreProcess(nil), f.procs...)
	f.mu.Unlock()
	for _, p := range procs {
		p.finish()
	}
	if f.ownerDone != nil {
		close(f.ownerDone)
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
		for _, st := range children {
			if pred(st) {
				got = st
				return true, fmt.Sprintf("%+v", children)
			}
		}
		return false, fmt.Sprintf("%+v", children)
	})
	return got
}

func (f *cutoverHolderFixture) waitOwnerEntry(id string) {
	f.t.Helper()
	if f.kind == "shard" {
		wstestutil.Wait(f.t, "old owner tracks "+id, func() (bool, string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.ownerID == id && f.ownerRaw != "" && f.ownerEpoch != 0,
				fmt.Sprintf("raw=%q id=%q epoch=%d", f.ownerRaw, f.ownerID, f.ownerEpoch)
		})
		return
	}
	wstestutil.Wait(f.t, "old owner tracks "+id, func() (bool, string) {
		listing := f.hub.Snapshot()
		for _, holder := range listing.Holders {
			if holder.ID == id {
				return true, fmt.Sprintf("%+v", listing)
			}
		}
		return false, fmt.Sprintf("%+v", listing)
	})
}

func (f *cutoverHolderFixture) spawnSpec() wsholder.SpawnSpec {
	if f.kind == "pty" {
		return wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: f.dir, Mode: "pty", Rows: 24, Cols: 80}
	}
	argv := f.argv
	if len(argv) == 0 {
		argv = []string{"fixture"}
	}
	return wsholder.SpawnSpec{Argv: append([]string(nil), argv...), Cwd: f.dir, Mode: "pipe"}
}

func (f *cutoverHolderFixture) launch(spawn bool) string {
	f.t.Helper()
	switch f.kind {
	case "pty":
		id, err := f.hub.Launch(json.RawMessage(`{"kind":"terminal"}`))
		if err != nil {
			f.t.Fatal(err)
		}
		if spawn {
			if _, err := f.hub.Spawn(id, f.spawnSpec()); err != nil {
				f.t.Fatal(err)
			}
		}
		f.waitOwnerEntry(id)
		return id
	case "shard":
		ctx, cancel := wstestutil.WaitContext(f.t)
		defer cancel()
		launcher, err := core.Dial(ctx, f.svc.Endpoint())
		if err != nil {
			f.t.Fatal(err)
		}
		raw, err := launcher.Reserve(ctx)
		if err != nil {
			_ = launcher.Close()
			f.t.Fatal(err)
		}
		session := f.session
		if session == "" {
			session = `{"kind":"worker"}`
		}
		if spawn {
			spec := f.spawnSpec()
			kind := "worker"
			var meta struct {
				Kind string `json:"kind"`
			}
			if json.Unmarshal([]byte(session), &meta) == nil && meta.Kind == "lead" {
				kind = "lead"
			}
			if _, err := launcher.Spawn(ctx, core.SpawnSpec{ChildID: raw, Kind: kind, Mode: "pipe", Argv: spec.Argv, Cwd: spec.Cwd, Env: []string{}, Session: json.RawMessage(session)}); err != nil {
				_ = launcher.Close()
				f.t.Fatal(err)
			}
		}
		_ = launcher.Close()
		fence, err := f.client.Attach(ctx, raw, 0)
		if err != nil {
			f.t.Fatal(err)
		}
		id := cutoverMappedID("shard", raw)
		f.mu.Lock()
		f.ownerRaw = raw
		f.ownerID = id
		f.ownerEpoch = fence.AttachmentEpoch
		f.mu.Unlock()
		f.waitOwnerEntry(id)
		return id
	default:
		session := f.session
		if session == "" {
			session = `{"kind":"lead"}`
		}
		id, err := f.hub.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(session)})
		if err != nil {
			f.t.Fatal(err)
		}
		if spawn {
			if _, err := f.hub.Spawn(id, f.spawnSpec()); err != nil {
				f.t.Fatal(err)
			}
		}
		f.waitOwnerEntry(id)
		return id
	}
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
		var gate *cutoverExitGate
		if f.kind != "pty" {
			gate = &cutoverExitGate{gate: make(chan struct{}), entered: make(chan struct{})}
			f.mu.Lock()
			f.gate = gate
			f.mu.Unlock()
		}
		id := f.launch(true)
		f.waitChild(func(st core.Status) bool { return st.State == "running" && !st.Acked }, "live child before exit")
		f.finishLatest()
		if gate != nil {
			wstestutil.WaitSignal(f.t, "original owner durable exit callback entered", gate.entered)
		}
		f.waitChild(func(st core.Status) bool { return st.State == "exited" && !st.Acked }, "unacknowledged exit")
		return id
	default:
		f.t.Fatalf("unknown racing kind %q", kind)
		return ""
	}
}

func (f *cutoverHolderFixture) consumeRacing(kind, id string) {
	f.t.Helper()
	prevExits := f.exits.Load()
	switch kind {
	case "reserved":
		if _, err := f.hub.Spawn(id, f.spawnSpec()); err != nil {
			f.t.Fatal(err)
		}
		f.waitChild(func(st core.Status) bool { return st.State == "running" }, "spawned racing reservation")
		f.finishLatest()
	case "live":
		f.finishLatest()
	case "unacked":
		if f.kind != "pty" {
			f.mu.Lock()
			gate := f.gate
			f.mu.Unlock()
			close(gate.gate)
		}
	}
	if f.kind == "pty" {
		if kind != "unacked" {
			f.waitChild(func(st core.Status) bool { return st.State == "exited" && !st.Acked }, "PTY exit awaiting original-owner Ack")
		}
		if err := f.hub.Stop(id); err != nil {
			f.t.Fatal(err)
		}
	}
	f.waitChild(func(st core.Status) bool { return st.State == "exited" && st.Acked }, "original owner durable exit and Ack")
	if f.kind == "pty" {
		if got := f.exits.Load(); got != prevExits {
			f.t.Fatalf("durable exit callbacks = %d, want %d for PTY", got, prevExits)
		}
		return
	}
	wstestutil.Wait(f.t, "durable exit written before Ack", func() (bool, string) {
		return f.exits.Load() == prevExits+1, fmt.Sprint(f.exits.Load())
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

	// Dynamic minor generalization: 0.56 -> 0.57 is a real crossing (not a
	// compatible restart), so the strict read-only preflight runs exactly
	// once before the floor advances, and without opt-in nothing is stopped.
	t.Run("newer minor crossing runs strict preflight and advances floor", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.56\n")
		var preflightCalls, stopCalls int
		hooks := holderCutoverStartHooks{
			preflight: func(ctx context.Context, gotDir string) error {
				preflightCalls++
				if got := readTestMinorFloor(t, dir); got != "0.56\n" {
					t.Errorf("floor advanced before locked recheck: %q", got)
				}
				if _, err := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("endpoint published before locked recheck: %v", err)
				}
				return preflightHolderCutover(ctx, gotDir)
			},
			stopPriorMinorHolders: func(context.Context, string) error {
				stopCalls++
				return errors.New("stop must not run without opt-in")
			},
		}
		d, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.57.0", LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
		if err != nil {
			t.Fatalf("newer-minor crossing: %v", err)
		}
		if preflightCalls != 1 || stopCalls != 0 {
			t.Fatalf("preflight/stop calls = %d/%d, want 1/0 on unconsented crossing", preflightCalls, stopCalls)
		}
		if got := readTestMinorFloor(t, dir); got != "0.57\n" {
			t.Fatalf("floor after newer-minor crossing = %q, want 0.57\\n", got)
		}
		if _, err := os.Stat(filepath.Join(dir, endpointFileName)); err != nil {
			t.Fatalf("endpoint missing after newer-minor crossing: %v", err)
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

func TestHolderCutoverStartStopHookGuards(t *testing.T) {
	for _, tc := range []struct {
		name          string
		floor         string
		version       string
		optIn         bool
		wantPreflight int32
		wantStop      int32
		wantStage     int32
		wantFloor     string
	}{
		{"clean crossing without opt-in never stops", "0.55\n", "0.56.0-dev", false, 1, 0, 0, "0.56\n"},
		{"clean crossing with opt-in stops then stages read-only", "0.55\n", "0.56.0-dev", true, 0, 1, 1, "0.56\n"},
		{"post-crossing with opt-in runs neither", "0.56\n", "0.56.1", true, 0, 0, 0, "0.56\n"},
		{"below-floor candidate with opt-in runs neither", "0.55\n", "0.55.9-dev", true, 0, 0, 0, "0.55\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, tc.floor)
			var preflightCalls, stopCalls, stageCalls atomic.Int32
			hooks := holderCutoverStartHooks{
				preflight: func(ctx context.Context, gotDir string) error {
					preflightCalls.Add(1)
					return preflightHolderCutover(ctx, gotDir)
				},
				stopPriorMinorHolders: func(context.Context, string) error {
					stopCalls.Add(1)
					return nil
				},
				stage: func(ctx context.Context, gotDir string) (holderCutoverStage, error) {
					stageCalls.Add(1)
					return stageHolderCutover(ctx, gotDir)
				},
			}
			d, err := startDaemonWithHooks(DaemonOptions{
				Dir: dir, Home: t.TempDir(), Port: 0, Version: tc.version, LockWait: 200 * time.Millisecond,
				CutoverStopHolders: tc.optIn, Harnesses: testHarnessTraits(),
			}, func(*planUsageStore) {}, hooks)
			if err != nil {
				t.Fatalf("StartDaemon: %v", err)
			}
			if preflightCalls.Load() != tc.wantPreflight || stopCalls.Load() != tc.wantStop || stageCalls.Load() != tc.wantStage {
				t.Fatalf("preflight/stop/stage calls = %d/%d/%d, want %d/%d/%d", preflightCalls.Load(), stopCalls.Load(), stageCalls.Load(), tc.wantPreflight, tc.wantStop, tc.wantStage)
			}
			if got := readTestMinorFloor(t, dir); got != tc.wantFloor {
				t.Fatalf("floor = %q, want %q", got, tc.wantFloor)
			}
			d.Close()
			waitDone(t, d)
		})
	}
}

// TestHolderCutoverStartAfterStopFailuresKeepFloor pins the post-stop
// ladder boundary: a recoverable dead/corrupt remnant appearing after the
// opt-in stop no longer refuses before the floor — with census zero proof
// the floor commits first, the offending artifact is quarantined intact
// post-floor, and the crossing recovers. Without zero proof (a survivor
// remains after force-stop) the same corrupt remnant is never moved, no
// intent is written, and the floor is kept.
func TestHolderCutoverStartAfterStopFailuresKeepFloor(t *testing.T) {
	for _, tc := range []struct {
		name             string
		seed             func(t *testing.T, dir string)
		want             string
		wantOK           bool
		wantRegistration bool
		quarantined      string
		blockCensus      bool
	}{
		{
			// A dead-holder record appearing after the opt-in stop is the
			// recoverable case: it stages, the floor commits, and the
			// registration is reconciled post-floor instead of refusing.
			name: "dead durable record after stop recovers post-floor",
			seed: func(t *testing.T, dir string) {
				holderCutoverWriteSession(t, dir, "alpha",
					holderCutoverRecordJSON(t, "alpha", map[string]any{"host_pid": 77}),
					holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77}))
			},
			wantOK:           true,
			wantRegistration: true,
		},
		{
			// A corrupt hosted-exec store after the stop is a
			// recoverable remnant, not a permanent refusal: stage
			// fails on it, census proves zero survivors, the floor
			// commits, and the corrupt DB moves byte-intact into
			// post-floor quarantine before restage/settlement.
			name: "unreadable hosted exec store after stop recovers post-floor",
			seed: func(t *testing.T, dir string) {
				path := filepath.Join(dir, "exec-jobs.db")
				if err := os.WriteFile(path, []byte("not a sqlite database"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantOK:      true,
			quarantined: "not a sqlite database",
		},
		{
			name: "corrupt hosted exec after stop survives census and keeps floor",
			seed: func(t *testing.T, dir string) {
				path := filepath.Join(dir, "exec-jobs.db")
				if err := os.WriteFile(path, []byte("not a sqlite database"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want:        "synthetic survivors remain after force stop",
			blockCensus: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.55\n")
			hooks := holderCutoverStartHooks{
				stopPriorMinorHolders: func(_ context.Context, gotDir string) error {
					tc.seed(t, gotDir)
					return nil
				},
			}
			if tc.blockCensus {
				survivor := []wsproctree.Survivor{{PID: 424242, Image: "ws-mcp"}}
				hooks.census = func(context.Context, string) ([]wsproctree.Survivor, error) { return survivor, nil }
				hooks.forceStop = func(context.Context, string) ([]wsproctree.Survivor, error) {
					return survivor, errors.New("synthetic survivors remain after force stop")
				}
			}
			d, err := startDaemonWithHooks(DaemonOptions{
				Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
				CutoverStopHolders: true, Agents: &cutoverRecoveryAgentHost{}, Harnesses: testHarnessTraits(),
			}, func(*planUsageStore) {}, hooks)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("after-stop dead record recovery: %v", err)
				}
				if got := readTestMinorFloor(t, dir); got != "0.56\n" {
					t.Fatalf("floor after recovery = %q, want 0.56\n", got)
				}
				if tc.wantRegistration {
					if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 0 || reg["host_stopped"] != true {
						t.Fatalf("registration after recovery = %v, want repaired", reg)
					}
				}
				if tc.quarantined != "" {
					found := false
					err := filepath.WalkDir(filepath.Join(dir, "quarantine"), func(path string, entry os.DirEntry, err error) error {
						if err != nil {
							return err
						}
						if entry.IsDir() {
							return nil
						}
						raw, readErr := os.ReadFile(path)
						if readErr == nil && string(raw) == tc.quarantined {
							found = true
						}
						return nil
					})
					if err != nil || !found {
						t.Fatalf("corrupt hosted store not preserved intact in quarantine: found=%v walkErr=%v", found, err)
					}
				}
				requireIntentAbsent(t, dir)
				if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); statErr != nil {
					t.Fatalf("endpoint missing after recovery: %v", statErr)
				}
				d.Close()
				waitDone(t, d)
				return
			}
			if d != nil {
				d.Close()
			}
			if !errors.Is(err, ErrCutoverRecordsUnresolved) || errors.Is(err, ErrCutoverHoldersActive) {
				t.Fatalf("after-stop failure = %v, want records-unresolved only", err)
			}
			for _, want := range []string{tc.want, "after --cutover-stop-holders was requested"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("after-stop failure = %q, want %q", err, want)
				}
			}
			if strings.Contains(err.Error(), cutoverStopHoldersHint) {
				t.Fatalf("after-stop failure carries the non-opt-in hint: %q", err)
			}
			if got := readTestMinorFloor(t, dir); got != "0.55\n" {
				t.Fatalf("floor after after-stop failure = %q, want 0.55\\n untouched", got)
			}
			requireIntentAbsent(t, dir)
			if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("endpoint published after after-stop failure: %v", statErr)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("metadata store opened after after-stop failure: %v", statErr)
			}
			// No zero proof, no remediation: the corrupt hosted store stays
			// byte-intact at its original path and nothing is quarantined.
			raw, readErr := os.ReadFile(filepath.Join(dir, "exec-jobs.db"))
			if readErr != nil || string(raw) != "not a sqlite database" {
				t.Fatalf("corrupt hosted store after blocked census = %q err=%v, want untouched", raw, readErr)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "quarantine")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("quarantine created without zero proof (stat err %v)", statErr)
			}
		})
	}
}
