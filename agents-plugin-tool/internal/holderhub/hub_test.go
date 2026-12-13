package holderhub

import (
	"bytes"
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

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var _ wsagent.HolderHost = (*Hub)(nil)
var _ wsagent.HolderStopRequester = (*Hub)(nil)
var _ wsagent.HolderCaptureNoter = (*Hub)(nil)
var _ execjob.HostedHolders = (*Hub)(nil)
var _ wsdashboard.HolderHost = (*Hub)(nil)

type process struct {
	out, stderr     *io.PipeReader
	write, errWrite *io.PipeWriter
	done            chan struct{}
	once            sync.Once
	unstoppable     atomic.Bool
	input           *recordedInput
}

func newProcess() *process {
	out, w := io.Pipe()
	stderr, ew := io.Pipe()
	return &process{out: out, write: w, stderr: stderr, errWrite: ew, done: make(chan struct{}), input: &recordedInput{}}
}
func (p *process) PID() int              { return 4321 }
func (p *process) Stdin() io.WriteCloser { return p.input }
func (p *process) Stdout() io.ReadCloser { return p.out }
func (p *process) Stderr() io.ReadCloser { return p.stderr }
func (p *process) Wait() core.ExitStatus { <-p.done; return core.ExitStatus{Code: 7} }
func (p *process) finish()               { p.once.Do(func() { p.write.Close(); p.errWrite.Close(); close(p.done) }) }
func (p *process) SignalTree(string) error {
	if p.unstoppable.Load() {
		return errors.New("fixture cannot stop")
	}
	p.finish()
	return nil
}
func (p *process) Close() error { return nil }

type nopInput struct{}

func (nopInput) Write(b []byte) (int, error) { return len(b), nil }
func (nopInput) Close() error                { return nil }

type sink struct {
	mu     sync.Mutex
	events []wsholder.Event
}

func (s *sink) HolderEvent(_ string, e wsholder.Event) {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
}
func fixture(t *testing.T, exit func(wsholder.Descriptor, wsholder.Exit) error, configure ...func(*core.Options)) (*Hub, *core.Service, *core.Client, *generation, chan *process, chan core.SpawnSpec) {
	t.Helper()
	var allMu sync.Mutex
	var all []*process
	processes := make(chan *process, 16)
	specs := make(chan core.SpawnSpec, 16)
	endpoint := core.Endpoint{ID: strings.Repeat("1", 32), Kind: "core", ProtocolVersion: 1, BinaryHash: strings.Repeat("2", 64), Token: strings.Repeat("3", 64)}
	ready, ended := make(chan struct{}), make(chan struct{})
	var recordPath string
	options := core.Options{Endpoint: endpoint, Starter: core.StartFunc(func(_ context.Context, s core.SpawnSpec) (core.Process, error) {
		p := newProcess()
		allMu.Lock()
		all = append(all, p)
		allMu.Unlock()
		processes <- p
		specs <- s
		return p, nil
	}), Hooks: core.Hooks{Ready: func(context.Context, core.Endpoint) error { close(ready); return nil }, Cleanup: func(context.Context, core.Endpoint) error { return os.Remove(recordPath) }}}
	for _, change := range configure {
		change(&options)
	}
	svc, err := core.NewService(options)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = svc.Serve(ctx, listener) }()
	wstestutil.WaitSignal(t, "Core ready", ready)
	client, err := core.Dial(context.Background(), svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	manager, err := core.NewManager(core.EnsureOptions{CacheDir: dir, Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: endpoint.BinaryHash}})
	if err != nil {
		t.Fatal(err)
	}
	h := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(dir, "holders")}), Core: manager, OnExit: exit})
	unsafe := false
	_, portText, _ := net.SplitHostPort(client.Endpoint().Address)
	port, _ := strconv.Atoi(portText)
	record := core.Record{Schema: 1, ID: endpoint.ID, PID: 9999, Port: port, Token: endpoint.Token, Kind: "core", ProtocolVersion: 1, BinaryHash: endpoint.BinaryHash, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe}
	if err := os.MkdirAll(filepath.Join(dir, "holders-go"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(record)
	recordPath = filepath.Join(dir, "holders-go", record.Generation()+".json")
	if err := os.WriteFile(recordPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	g := h.adopt(record, client)
	t.Cleanup(func() {
		h.Close()
		cancel()
		// Finish even processes a test already removed from the notification queue.
		allMu.Lock()
		for _, p := range all {
			p.unstoppable.Store(false)
			p.finish()
		}
		allMu.Unlock()
		wstestutil.WaitSignal(t, "Core joined", ended)
	})
	return h, svc, client, g, processes, specs
}
func reserve(t *testing.T, h *Hub, g *generation, kind string) string {
	t.Helper()
	ctx, cancel := callContext()
	defer cancel()
	session := json.RawMessage(fmt.Sprintf(`{"kind":%q,"reply_id":"fixture"}`, kind))
	setup := h.beginSetup(g.record)
	c, err := h.roleClient(ctx, setup, childRole(g.record.Kind, session))
	h.endSetup(setup)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	e := h.newEntryLocked(g, core.Status{ChildID: raw, State: "reserved", Session: session})
	e.launch = wsholder.LaunchSpec{Session: session}
	h.mu.Unlock()
	return mapped(raw)
}
func spawn(t *testing.T, h *Hub, id string) {
	t.Helper()
	_, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
}
func TestKindMappingEnvironmentAndChildMetrics(t *testing.T) {
	h, _, _, g, processes, specs := fixture(t, nil)
	for _, kind := range []string{"lead", "exec", "agent-worker", "pi-worker", "ws-card"} {
		id := reserve(t, h, g, kind)
		if !wsholder.ValidID(id) {
			t.Fatalf("unsafe id %s", id)
		}
		spawn(t, h, id)
		p := <-processes
		spec := <-specs
		want := kind
		if kind != "lead" && kind != "exec" {
			want = "worker"
		}
		if spec.Kind != want || spec.Cwd == "" || spec.Env == nil || spec.Coalesce != (kind == "exec") {
			t.Fatalf("mapped spec %+v", spec)
		}
		list := h.List()
		found := false
		for _, info := range list.Holders {
			if info.ID == id {
				found = true
				if info.PID != 4321 || info.Child.PID != 4321 || info.RestartSafe {
					t.Fatalf("metrics use holder PID or lost restart safety: %+v", info)
				}
			}
		}
		if !found {
			t.Fatal("child absent")
		}
		p.finish()
		wstestutil.Wait(t, "exit acknowledged", func() (bool, string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.entries[id] == nil, "entry still retained"
		})
	}
	env := normalizeEnvironment([]string{"=C:=C:\\work", "Path=first", "PATH=last", "A="}, true)
	if len(env) != 2 || env[0] != "PATH=last" || env[1] != "A=" {
		t.Fatalf("Windows env %q", env)
	}
	if _, err := h.LaunchWith(wsholder.LaunchSpec{Session: make([]byte, 16<<10+1)}); err == nil {
		t.Fatal("oversize session reserved")
	}
}
func TestExitDurableBeforeAckAndRetry(t *testing.T) {
	var allow atomic.Bool
	var attempts atomic.Int32
	delivered := atomic.Bool{}
	h, _, client, g, processes, _ := fixture(t, func(d wsholder.Descriptor, e wsholder.Exit) error {
		attempts.Add(1)
		if !delivered.Load() {
			return errors.New("sink exit not delivered")
		}
		if d.StartedAt == 0 || e.StoppedAt == "" || *e.ExitCode != 7 {
			return errors.New("missing durable metadata")
		}
		if !allow.Load() {
			return errors.New("fixture durable write failed")
		}
		return nil
	})
	h.AddSink(exitSink{delivered: &delivered})
	id := reserve(t, h, g, "lead")
	spawn(t, h, id)
	p := <-processes
	p.finish()
	wstestutil.Wait(t, "failed persistence observed", func() (bool, string) { return attempts.Load() > 0, "no persistence attempt" })
	h.mu.Lock()
	raw := h.entries[id].raw
	h.mu.Unlock()
	st, err := client.Status(context.Background(), raw)
	if err != nil || st.Acked {
		t.Fatalf("ack preceded durable write: %+v %v", st, err)
	}
	allow.Store(true)
	h.List()
	st, err = client.Status(context.Background(), raw)
	if err != nil || !st.Acked {
		t.Fatalf("exit retry not acknowledged: %+v %v", st, err)
	}
}

// TestLaunchFailureDetailReachesStatusSinkAndDurable: a child whose Starter
// refused ends with launch_failed, and the refusal reaches the consumer as
// the optional Detail: in the Spawn status, in the live exit event, and in
// the durable exit callback.
func TestLaunchFailureDetailReachesStatusSinkAndDurable(t *testing.T) {
	var durableMu sync.Mutex
	var durable []wsholder.Exit
	h, _, _, g, _, _ := fixture(t, func(desc wsholder.Descriptor, exit wsholder.Exit) error {
		durableMu.Lock()
		defer durableMu.Unlock()
		durable = append(durable, exit)
		return nil
	}, func(o *core.Options) {
		o.Starter = core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
			return nil, errors.New("starter refused")
		})
	})
	events := &sink{}
	h.AddSink(events)
	id := reserve(t, h, g, "lead")
	st, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "exited" || st.ExitCode == nil || *st.ExitCode != -1 || st.Reason != "launch_failed" || st.Detail != "starter refused" {
		t.Fatalf("child status = %+v", st)
	}
	wstestutil.Wait(t, "exit event with detail", func() (bool, string) {
		events.mu.Lock()
		defer events.mu.Unlock()
		for _, e := range events.events {
			if e.Event == "exit" {
				return e.Reason == "launch_failed" && e.Detail == "starter refused", fmt.Sprintf("%+v", e)
			}
		}
		return false, "no exit event yet"
	})
	wstestutil.Wait(t, "durable exit with detail", func() (bool, string) {
		durableMu.Lock()
		defer durableMu.Unlock()
		if len(durable) == 0 {
			return false, "no durable exit yet"
		}
		e := durable[len(durable)-1]
		return e.Reason == "launch_failed" && e.Detail == "starter refused" && e.ExitCode != nil && *e.ExitCode == -1, fmt.Sprintf("%+v", e)
	})
}

type exitSink struct{ delivered *atomic.Bool }

func (s exitSink) HolderEvent(_ string, e wsholder.Event) {
	if e.Event == "exit" {
		s.delivered.Store(true)
	}
}
func TestFullQuitPartialKeepsAcceptingAndFencesLaunches(t *testing.T) {
	h, svc, _, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "exec")
	spawn(t, h, id)
	p := <-processes
	p.unstoppable.Store(true)
	result, release := h.StopAllFenced()
	if len(result.Remaining) == 0 || svc.State() != "accepting" {
		t.Fatalf("partial stop drained Core: %+v %s", result, svc.State())
	}
	if _, err := h.LaunchWith(wsholder.LaunchSpec{}); !errors.Is(err, wsholder.ErrStopping) {
		t.Fatalf("launch fence %v", err)
	}
	if _, err := h.Spawn(id, wsholder.SpawnSpec{}); !errors.Is(err, wsholder.ErrStopping) {
		t.Fatalf("spawn fence %v", err)
	}
	release()
	// Reserve and spawn prove that the same generation still admits children.
	next := reserve(t, h, g, "agent-worker")
	spawn(t, h, next)
	p.unstoppable.Store(false)
	p.finish()
	result, release = h.StopAllFenced()
	defer release()
	if len(result.Remaining) > 0 {
		t.Fatalf("complete stop %+v", result)
	}
	wstestutil.Wait(t, "Core closed", func() (bool, string) { return svc.State() == "closed", svc.State() })
}
func TestFullQuitUnackedExitAndUnknownGenerationRemain(t *testing.T) {
	h, svc, _, g, processes, _ := fixture(t, func(wsholder.Descriptor, wsholder.Exit) error { return errors.New("store unavailable") })
	id := reserve(t, h, g, "lead")
	spawn(t, h, id)
	(<-processes).finish()
	h.mu.Lock()
	done := h.entries[id].exitDelivered
	h.mu.Unlock()
	wstestutil.WaitSignal(t, "exit delivered", done)
	result, release := h.StopAllFenced()
	defer release()
	if len(result.Remaining) == 0 || svc.State() != "accepting" {
		t.Fatalf("unacked exit vanished: %+v %s", result, svc.State())
	}
	h.mu.Lock()
	h.generations["unavailable"] = &generation{record: core.Record{PID: 8888}, err: errors.New("authentication failed")}
	h.mu.Unlock()
	if !h.List().Incomplete {
		t.Fatal("unauthenticated census treated as complete")
	}
}
func TestCloseDetachesWithoutStopping(t *testing.T) {
	h, svc, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "lead")
	spawn(t, h, id)
	p := <-processes
	h.mu.Lock()
	raw := h.entries[id].raw
	h.mu.Unlock()
	endpoint := client.Endpoint()
	h.Close()
	c, err := core.Dial(context.Background(), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	st, err := c.Status(context.Background(), raw)
	if err != nil || st.State != "running" || svc.State() != "accepting" {
		t.Fatalf("Close stopped child %+v %v", st, err)
	}
	p.finish()
}

func TestReconnectDeliversFromLastSequenceAndRetriesUnackedExit(t *testing.T) {
	var allow atomic.Bool
	var attempts atomic.Int32
	h, svc, client, g, processes, _ := fixture(t, func(wsholder.Descriptor, wsholder.Exit) error {
		attempts.Add(1)
		if !allow.Load() {
			return errors.New("store unavailable")
		}
		return nil
	})
	observed := &sink{}
	h.AddSink(observed)
	id := reserve(t, h, g, "lead")
	spawn(t, h, id)
	p := <-processes
	if _, err := p.write.Write([]byte("first\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "first record delivered", func() (bool, string) {
		observed.mu.Lock()
		defer observed.mu.Unlock()
		for _, e := range observed.events {
			if e.Event == "output" && string(e.Data) == "first\n" {
				return true, ""
			}
		}
		return false, "first missing"
	})
	client.Close()
	if _, err := p.write.Write([]byte("second\n")); err != nil {
		t.Fatal(err)
	}
	p.finish()
	wstestutil.Wait(t, "reconnect persisted exit", func() (bool, string) { return attempts.Load() > 0, "exit not recovered" })
	h.mu.Lock()
	raw := h.entries[id].raw
	current := g.clients[harnessRole]
	h.mu.Unlock()
	st, err := current.Status(context.Background(), raw)
	if err != nil || st.Acked {
		t.Fatalf("failed durable write acked: %+v %v", st, err)
	}
	allow.Store(true)
	current.Close()
	wstestutil.Wait(t, "reconnect retries already delivered exit", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.entries[id] == nil, "entry still retained"
	})
	observed.mu.Lock()
	defer observed.mu.Unlock()
	counts := map[string]int{}
	exits := 0
	for _, e := range observed.events {
		if e.Event == "output" {
			counts[string(e.Data)]++
		}
		if e.Event == "exit" {
			exits++
		}
	}
	if counts["first\n"] != 1 || counts["second\n"] != 1 || exits != 1 {
		t.Fatalf("duplicate or missing deliveries: %v exits=%d", counts, exits)
	}
	if svc.State() != "accepting" {
		t.Fatalf("reconnect drained generation: %s", svc.State())
	}
}

func TestFinalInventoryChecksEveryPage(t *testing.T) {
	h, _, client, g, processes, specs := fixture(t, nil)
	for i := 0; i < 130; i++ {
		id := reserve(t, h, g, "exec")
		spawn(t, h, id)
		<-specs
		(<-processes).finish()
		wstestutil.Wait(t, "exit acked", func() (bool, string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.entries[id] == nil, "entry still retained"
		})
	}
	ctx, cancel := callContext()
	defer cancel()
	if err := finalInventory(ctx, client); err != nil {
		t.Fatalf("pagination caused false remaining: %v", err)
	}
}

func TestLateInventoryCannotUndoTerminalAck(t *testing.T) {
	exit := &core.ExitStatus{Code: 7}
	e := &entry{exitSeen: true, status: core.Status{State: "exited", Exit: exit, Acked: true, AttachmentEpoch: 3, NextSeq: 8}}
	e.updateStatusLocked(core.Status{State: "running", PID: 4321, AttachmentEpoch: 2, NextSeq: 5})
	if e.status.State != "exited" || !e.status.Acked || e.status.PID != 0 || e.status.Exit != exit || e.status.AttachmentEpoch != 3 || e.status.NextSeq != 8 {
		t.Fatalf("late inventory rolled child backward: %+v", e.status)
	}
}

type recordedInput struct {
	mu     sync.Mutex
	data   []byte
	closed bool
}

func (in *recordedInput) Write(data []byte) (int, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.closed {
		return 0, io.ErrClosedPipe
	}
	in.data = append(in.data, data...)
	return len(data), nil
}
func (in *recordedInput) Close() error { in.mu.Lock(); in.closed = true; in.mu.Unlock(); return nil }

func TestLargeInitialInputStreamsBeforeEOF(t *testing.T) {
	h, _, _, g, processes, specs := fixture(t, nil)
	id := reserve(t, h, g, "exec")
	data := bytes.Repeat([]byte("input"), 150000)
	if _, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}, Input: data, InputEOF: true}); err != nil {
		t.Fatal(err)
	}
	p, initial := <-processes, <-specs
	if len(initial.Input) != core.MaxInputBytes || initial.InputEOF {
		t.Fatal("spawn did not reserve EOF for the final input chunk")
	}
	wstestutil.Wait(t, "all initial input and EOF", func() (bool, string) {
		p.input.mu.Lock()
		defer p.input.mu.Unlock()
		return p.input.closed && bytes.Equal(p.input.data, data), fmt.Sprintf("bytes=%d closed=%v", len(p.input.data), p.input.closed)
	})
	p.finish()
}

func TestDeadDiscoveryDoesNotPoisonCensus(t *testing.T) {
	for _, mode := range []string{"dead", "malformed", "live unauthenticated"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "holders-go")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			r := core.Record{Schema: 1, ID: strings.Repeat("a", 32), BinaryHash: strings.Repeat("b", 64), Token: strings.Repeat("c", 64), Kind: "core", ProtocolVersion: 1, PID: 2147483647, Port: 1, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1}
			if mode == "live unauthenticated" {
				r = liveCoreRecord(t)
				r.Token = strings.Repeat("f", 64)
			}
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "malformed" {
				raw = []byte("{broken")
			}
			if err := os.WriteFile(filepath.Join(dir, r.Generation()+".json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			manager, err := core.NewManager(core.EnsureOptions{CacheDir: root})
			if err != nil {
				t.Fatal(err)
			}
			h := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(root, "holders")}), Core: manager})
			defer h.Close()
			h.Scan()
			if got := h.List().Incomplete; got != (mode != "dead") {
				t.Fatalf("incomplete=%v want %v", got, mode != "dead")
			}
		})
	}
}

// Fixture RPCs are independent of the hub lifecycle.
func callContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func TestCloseCancelsCallContext(t *testing.T) {
	h := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()})})
	ctx, cancel := h.callContext()
	defer cancel()
	scan, stop := h.scanContext(time.Hour)
	defer stop()
	h.Close()
	// Close synchronously cancels the parent; no scheduler or wall-clock wait.
	if ctx.Err() != context.Canceled || scan.Err() != context.Canceled {
		t.Fatalf("call=%v scan=%v", ctx.Err(), scan.Err())
	}
}
