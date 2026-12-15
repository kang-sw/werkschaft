package holderhub

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The private argument keeps ordinary discovery from entering the PTY child.
func TestHubPTYChild(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != "--hub-pty-child" {
		return
	}
	fmt.Fprintln(os.Stdout, "child-ready")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		text := scanner.Text()
		if text == "exit" {
			fmt.Fprintln(os.Stdout, "child-final")
			os.Exit(0)
		}
		fmt.Fprintln(os.Stdout, "reply:"+text)
	}
	os.Exit(0)
}

type ptyProcess struct {
	*process
	mu         sync.Mutex
	rows, cols int
}

func (p *ptyProcess) Resize(rows, cols int) error {
	p.mu.Lock()
	p.rows, p.cols = rows, cols
	p.mu.Unlock()
	return nil
}

// installPTY shares the hub's real TCP service/discovery infrastructure. A nil
// starter uses the native PTY backend; injected processes expose exact barriers
// for queue, overflow and exit-ordering tests.
func installPTY(t *testing.T, h *Hub, cache string, digit string, starter core.Starter, observers ...core.Observer) (*core.Service, *generation, *core.Manager) {
	t.Helper()
	var observe core.Observer
	if len(observers) > 0 {
		observe = observers[0]
	}
	return installPTYWithOptions(t, h, cache, digit, starter, observe)
}

func installPTYWithOptions(t *testing.T, h *Hub, cache string, digit string, starter core.Starter, observe core.Observer, configure ...func(*core.Options)) (*core.Service, *generation, *core.Manager) {
	return installGenerationWithOptions(t, h, cache, digit, "pty", starter, observe, configure...)
}

func installGenerationWithOptions(t *testing.T, h *Hub, cache, digit, kind string, starter core.Starter, observe core.Observer, configure ...func(*core.Options)) (*core.Service, *generation, *core.Manager) {
	t.Helper()
	ready, ended := make(chan struct{}), make(chan struct{})
	var recordPath string
	endpoint := core.Endpoint{ID: strings.Repeat(digit, 32), Kind: kind, ProtocolVersion: 1, BinaryHash: strings.Repeat(digit, 64), Token: strings.Repeat("a", 64)}
	options := core.Options{Endpoint: endpoint, Starter: starter, Hooks: core.Hooks{
		Ready:   func(context.Context, core.Endpoint) error { close(ready); return nil },
		Cleanup: func(context.Context, core.Endpoint) error { return os.Remove(recordPath) },
	}}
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
	wstestutil.WaitSignal(t, "PTY service ready", ready)
	_, portText, _ := net.SplitHostPort(svc.Endpoint().Address)
	port, _ := strconv.Atoi(portText)
	safe := false
	record := core.Record{Schema: 1, ID: endpoint.ID, PID: 9999, Port: port, Token: endpoint.Token, Kind: kind, ProtocolVersion: 1, BinaryHash: endpoint.BinaryHash, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &safe}
	dir := filepath.Join(cache, "holders-go")
	if kind == "pty" {
		dir = filepath.Join(dir, "pty")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(record)
	recordPath = filepath.Join(dir, record.Generation()+".json")
	if err := os.WriteFile(recordPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manager, err := core.NewManager(core.EnsureOptions{Kind: kind, CacheDir: cache, Observe: observe, Executable: core.ExecutableIdentity{Path: exe, Hash: endpoint.BinaryHash}})
	if err != nil {
		t.Fatal(err)
	}
	h.scanMu.Lock()
	if kind == "pty" {
		h.opts.PTY = manager
	} else {
		h.opts.Core = manager
	}
	h.scanMu.Unlock()
	ctx, stop := callContext(t)
	g, err := h.ensureManager(ctx, manager, kind)
	stop()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h.Close()
		cancel()
		wstestutil.WaitSignal(t, "PTY service joined", ended)
		manager.Close()
	})
	return svc, g, manager
}

func ptyHub(t *testing.T, configure ...func(*core.Options)) (*Hub, *generation, chan *ptyProcess, chan core.SpawnSpec, *atomic.Int32) {
	t.Helper()
	exits := &atomic.Int32{}
	h, _, _, _, _, _ := fixture(t, func(wsholder.Descriptor, wsholder.Exit) error { exits.Add(1); return nil })
	processes := make(chan *ptyProcess, 32)
	specs := make(chan core.SpawnSpec, 32)
	var mu sync.Mutex
	var all []*ptyProcess
	_, g, _ := installPTYWithOptions(t, h, t.TempDir(), "4", core.StartFunc(func(_ context.Context, spec core.SpawnSpec) (core.Process, error) {
		p := &ptyProcess{process: newProcess()}
		mu.Lock()
		all = append(all, p)
		mu.Unlock()
		processes <- p
		specs <- spec
		return p, nil
	}), nil, configure...)
	t.Cleanup(func() {
		mu.Lock()
		for _, p := range all {
			p.unstoppable.Store(false)
			p.finish()
		}
		mu.Unlock()
	})
	return h, g, processes, specs, exits
}

func launchPTY(t *testing.T, h *Hub, kind string) string {
	t.Helper()
	id, err := h.Launch(json.RawMessage(fmt.Sprintf("{%q:%q}", "kind", kind)))
	if err != nil {
		t.Fatal(err)
	}
	if !IsPTYID(id) || IsCoreID(id) || !wsholder.ValidID(id) {
		t.Fatalf("invalid PTY ID: %s", id)
	}
	return id
}
func spawnPTY(t *testing.T, h *Hub, id string) wsholder.ChildStatus {
	t.Helper()
	st, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pty", Rows: 31, Cols: 97, Env: map[string]string{}, Input: []byte("initial")})
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode != "pty" {
		t.Fatalf("PTY status lost mode: %+v", st)
	}
	return st
}

func TestPTYHubRoutingRetentionAndTargetedStop(t *testing.T) {
	h, g, processes, specs, exits := ptyHub(t)
	s := newGatedSink("")
	h.AddSink(s)
	ids := []string{launchPTY(t, h, "terminal"), launchPTY(t, h, "terminal"), launchPTY(t, h, "pi-login")}
	for i, id := range ids {
		spawnPTY(t, h, id)
		p := <-processes
		spec := <-specs
		want := "terminal"
		if i == 2 {
			want = "pi-login"
		}
		if spec.Kind != want || spec.Mode != "pty" || spec.Rows != 31 || spec.Cols != 97 || spec.Coalesce {
			t.Fatalf("PTY spawn translation: %+v", spec)
		}
		waitInput(t, p.process, "initial")
		if err := h.Input(id, []byte("-more"), false); err != nil {
			t.Fatal(err)
		}
		waitInput(t, p.process, "initial-more")
		if err := h.Resize(id, 44+i, 103+i); err != nil {
			t.Fatal(err)
		}
		p.mu.Lock()
		rows, cols := p.rows, p.cols
		p.mu.Unlock()
		if rows != 44+i || cols != 103+i {
			t.Fatal("resize routed to wrong process")
		}
		if _, err := p.write.Write([]byte("output")); err != nil {
			t.Fatal(err)
		}
		s.waitOutput(t, "PTY output routed", id, "output")
		if i == 0 {
			p.finish()
			wstestutil.WaitSignal(t, "PTY exit delivered", entryOf(h, id).exitDelivered)
		}
	}
	for i := 0; i < 2; i++ {
		h.Scan()
		h.List()
	}
	e := entryOf(h, ids[0])
	if e == nil {
		t.Fatal("PTY exit prematurely retired")
	}
	st, err := g.clients[harnessRole].Status(context.Background(), e.raw)
	if err != nil || st.State != "exited" || st.Acked || exits.Load() != 0 {
		t.Fatalf("retained PTY exit: %+v %v durable=%d", st, err, exits.Load())
	}
	if err := h.Stop(ids[0]); err != nil {
		t.Fatal(err)
	}
	if entryOf(h, ids[0]) != nil || exits.Load() != 0 {
		t.Fatal("PTY stop did not reap independently")
	}
	for _, id := range ids[1:] {
		st, err := h.Status(id)
		if err != nil || st.Child.State != "running" {
			t.Fatalf("sibling affected: %+v %v", st, err)
		}
		if err := h.Stop(id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPTYHubDetachedErrorsAndLaunchValidation(t *testing.T) {
	h, g, _, _, _ := ptyHub(t)
	for _, op := range []func() error{
		func() error { return h.Input("gp-absent", nil, false) },
		func() error { return h.Resize("gp-absent", 24, 80) },
		func() error { return h.ReplayFrom("gp-absent", 2) },
		func() error { _, err := h.Spawn("gp-absent", wsholder.SpawnSpec{}); return err },
		func() error { return h.Input("legacy-absent", nil, false) },
		func() error { return h.Resize("legacy-absent", 24, 80) },
		func() error { return h.ReplayFrom("legacy-absent", 2) },
	} {
		if err := op(); !errors.Is(err, wsholder.ErrDetached) {
			t.Fatalf("lost id: %v", err)
		}
	}
	for _, session := range []string{"{}", "null", "{", "{\"kind\":\"lead\"}"} {
		if _, err := h.Launch(json.RawMessage(session)); err == nil {
			t.Fatalf("accepted PTY session %s", session)
		}
	}
	id := launchPTY(t, h, "terminal")
	h.mu.Lock()
	g.clients[harnessRole] = nil // deterministic unavailable transport; automatic reconnect cannot race the assertion.
	h.mu.Unlock()
	for _, op := range []func() error{
		func() error { return h.Input(id, nil, false) },
		func() error { return h.Resize(id, 24, 80) },
		func() error { return h.ReplayFrom(id, 0) },
	} {
		if err := op(); !errors.Is(err, wsholder.ErrDetached) {
			t.Fatalf("lost transport: %v", err)
		}
	}
	h2, _, _, _, _, _ := fixture(t, nil)
	if _, err := h2.Launch(json.RawMessage("{\"kind\":\"terminal\"}")); err == nil {
		t.Fatal("missing PTY manager launched legacy")
	}
}

func TestPTYHubNativeMultipleChildrenAndReplacement(t *testing.T) {
	h, _, _, _, _, _ := fixture(t, nil)
	cache := t.TempDir()
	_, _, manager := installPTY(t, h, cache, "5", nil)
	s := newGatedSink("")
	h.AddSink(s)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{launchPTY(t, h, "terminal"), launchPTY(t, h, "terminal"), launchPTY(t, h, "pi-login")}
	pids := map[string]int{}
	for _, id := range ids {
		st, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{exe, "-test.run=^TestHubPTYChild$", "--", "--hub-pty-child"}, Mode: "pty", Rows: 31, Cols: 97})
		if err != nil || st.Mode != "pty" || st.PID == 0 {
			t.Fatalf("native spawn %+v %v", st, err)
		}
		pids[id] = st.PID
		wstestutil.Wait(t, "native child ready", func() (bool, string) { got := s.output(id); return strings.Contains(got, "child-ready"), got })
		for _, size := range [][2]int{{44, 103}, {25, 81}} {
			if err := h.Resize(id, size[0], size[1]); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.Input(id, ptyLine("ping"), false); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "native child response", func() (bool, string) { got := s.output(id); return strings.Contains(got, "reply:ping"), got })
	}
	h.Close() // ordinary replacement must preserve all child PIDs.
	second := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()}), Core: h.opts.Core, PTY: manager})
	t.Cleanup(second.Close)
	out := newGatedSink("")
	second.AddSink(out)
	second.Scan()
	for _, id := range ids {
		st, err := second.Status(id)
		if err != nil || st.Child.PID != pids[id] {
			t.Fatalf("replacement changed native process: %+v %v", st, err)
		}
		if err := second.Resize(id, 36, 100); err != nil {
			t.Fatal(err)
		}
		if err := second.Input(id, ptyLine("again"), false); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "rejoined native response", func() (bool, string) { got := out.output(id); return strings.Contains(got, "reply:again"), got })
		if err := second.ReplayFrom(id, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := second.Input(ids[0], ptyLine("exit"), false); err != nil {
		t.Fatal(err)
	}
	e := entryOf(second, ids[0])
	wstestutil.WaitSignal(t, "native final output and exit", e.exitDelivered)
	if !strings.Contains(out.output(ids[0]), "child-final") {
		t.Fatal("exit overtook final output")
	}
	if err := second.Stop(ids[0]); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids[1:] {
		st, err := second.Status(id)
		if err != nil || st.Child.State != "running" {
			t.Fatalf("native sibling stopped: %+v %v", st, err)
		}
	}
	result, release := second.StopAllFenced()
	defer release()
	if len(result.Remaining) != 0 {
		t.Fatalf("native full quit: %+v", result)
	}
}

func ptyLine(text string) []byte {
	if runtime.GOOS == "windows" {
		return []byte(text + "\r")
	}
	return []byte(text + "\n")
}

func TestLegacyTransportLossMatchesDetached(t *testing.T) {
	// A frozen legacy v1 handshake is sufficient to exercise the real client's
	// transport-loss identity without starting or staging a Python holder.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprintln(conn, "{\"hello\":\"ws-holder\",\"protocol\":1}")
		reader := bufio.NewReader(conn)
		if _, err := reader.ReadString('\n'); err != nil {
			return
		}
		fmt.Fprintln(conn, "{\"reply\":0,\"ok\":true,\"protocol\":1}")
	}()
	_, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)
	c, _, err := wsholder.Attach(context.Background(), wsholder.Descriptor{ID: "legacy-fixture", Port: port, Token: "fixture"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	wstestutil.WaitSignal(t, "legacy transport closed", c.Done())
	wstestutil.WaitSignal(t, "legacy server joined", ended)
	for _, op := range []func() error{
		func() error { return c.Input(nil, false) },
		func() error { return c.Resize(24, 80) },
		func() error { _, _, err := c.Replay(2); return err },
	} {
		original := op()
		if original == nil {
			t.Fatal("closed legacy transport succeeded")
		}
		mapped := legacyError(c, original)
		if !errors.Is(mapped, wsholder.ErrDetached) || !errors.Is(mapped, original) {
			t.Fatalf("legacy error identity: %v", mapped)
		}
	}
}

func TestPTYHubWarmActionsTouchNoHolderFiles(t *testing.T) {
	h, _, _, _, _, _ := fixture(t, nil)
	var operations atomic.Int64
	processes := make(chan *ptyProcess, 4)
	var all []*ptyProcess
	_, _, manager := installPTY(t, h, t.TempDir(), "8", core.StartFunc(func(_ context.Context, _ core.SpawnSpec) (core.Process, error) {
		p := &ptyProcess{process: newProcess()}
		all = append(all, p)
		processes <- p
		return p, nil
	}), func(core.FileOperation) { operations.Add(1) })
	t.Cleanup(func() {
		for _, p := range all {
			p.finish()
		}
	})
	cold := operations.Swap(0)
	s := newGatedSink("")
	h.AddSink(s)
	for _, kind := range []string{"terminal", "pi-login"} {
		id := launchPTY(t, h, kind)
		spawnPTY(t, h, id)
		p := <-processes
		if err := h.Input(id, []byte("input"), true); err != nil {
			t.Fatal(err)
		}
		if err := h.Resize(id, 40, 100); err != nil {
			t.Fatal(err)
		}
		writeRecord(t, h, id, p, "output")
		s.waitOutput(t, "warm output", id, "output")
		if err := h.ReplayFrom(id, 1); err != nil {
			t.Fatal(err)
		}
		if err := h.Stop(id); err != nil {
			t.Fatal(err)
		}
	}
	if warm := operations.Load(); warm != 0 {
		t.Fatalf("warm holder file operations=%d", warm)
	}
	if len(manager.Index()) != 1 {
		t.Fatal("warm launch created a generation")
	}
	t.Logf("cold manager wrapper operations=%d; warm launch/spawn/input/EOF/resize/output/replay/stop/ack wrappers=0", cold)
}
