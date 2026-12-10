package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fakeBackend records each start and hands out fakeProcs a test drives.
type fakeBackend struct {
	mu       sync.Mutex
	starts   []StartSpec
	procs    []*fakeProc
	startErr error
	// noModel makes SetModel unsupported, like an effort change.
	noModel bool
	// exe is the executable Executable reports (ChoiceLister); empty is
	// "fake".
	exe string
	// startGate, when set, holds every Start until released (gateStarts).
	startGate *gate
	// failSends is how many of the next sends fail, as a write to a closed
	// pipe does; negative fails every send.
	failSends int
	// steers makes its processes take a child's report mid-turn
	// (reportSteerer).
	steers bool
	// sendGate, when set, holds every Send until released (gateSends).
	sendGate *gate
}

// gateSends holds every Send until the gate is released.
func (b *fakeBackend) gateSends(t *testing.T) *gate {
	g := newGate(t, func() {
		b.mu.Lock()
		b.sendGate = nil
		b.mu.Unlock()
	})
	b.mu.Lock()
	b.sendGate = g
	b.mu.Unlock()
	return g
}

// takeSendFailure reports whether the next send fails (failSends).
func (b *fakeBackend) takeSendFailure() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failSends > 0 {
		b.failSends--
		return true
	}
	return b.failSends < 0
}

func (b *fakeBackend) setFailSends(n int) {
	b.mu.Lock()
	b.failSends = n
	b.mu.Unlock()
}

// gate holds the calls of a fake until released, announcing each on
// entered; release also disarms it, so later calls pass.
type gate struct {
	entered chan struct{}
	ch      chan struct{}
	once    sync.Once
	disarm  func()
}

func newGate(t *testing.T, disarm func()) *gate {
	g := &gate{entered: make(chan struct{}, 16), ch: make(chan struct{}), disarm: disarm}
	t.Cleanup(g.release)
	return g
}

func (g *gate) wait() {
	g.entered <- struct{}{}
	<-g.ch
}

// awaitEntered waits until a held call began.
func (g *gate) awaitEntered(t *testing.T) {
	t.Helper()
	wstestutil.WaitSignal(t, "held call began", g.entered)
}

func (g *gate) release() {
	g.once.Do(func() {
		g.disarm()
		close(g.ch)
	})
}

// gateStarts holds every Start until the gate is released.
func (b *fakeBackend) gateStarts(t *testing.T) *gate {
	g := newGate(t, func() {
		b.mu.Lock()
		b.startGate = nil
		b.mu.Unlock()
	})
	b.mu.Lock()
	b.startGate = g
	b.mu.Unlock()
	return g
}

func (b *fakeBackend) Executable() string {
	if b.exe == "" {
		return "fake"
	}
	return b.exe
}

func (b *fakeBackend) Choices(context.Context) ([]ModelChoice, []string, error) {
	return []ModelChoice{{ID: b.Executable() + "-model"}}, []string{"low", "high"}, nil
}

func (b *fakeBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	g := b.startGate
	b.mu.Unlock()
	if g != nil {
		g.wait()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.startErr != nil {
		return nil, b.startErr
	}
	p := &fakeProc{backend: b, events: make(chan Event, 64), sent: make(chan string, 16), noModel: b.noModel}
	b.starts = append(b.starts, spec)
	b.procs = append(b.procs, p)
	if b.steers {
		return fakeSteerProc{p}, nil
	}
	return p, nil
}

func (b *fakeBackend) startCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.starts)
}

func (b *fakeBackend) start(i int) StartSpec {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.starts[i]
}

func (b *fakeBackend) proc(i int) *fakeProc {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.procs[i]
}

// waitProc waits for the i-th process to start (a send starts it in the
// conversation's loop, after the send returned) and returns it.
func (b *fakeBackend) waitProc(t *testing.T, i int) *fakeProc {
	t.Helper()
	eventually(t, fmt.Sprintf("process %d to start", i), func() bool { return b.startCount() > i })
	return b.proc(i)
}

type fakeProc struct {
	backend *fakeBackend
	events  chan Event
	sent    chan string
	noModel bool

	mu         sync.Mutex
	closed     bool
	interrupts int
	models     []string
	once       sync.Once
	// closeGate, when set, holds Close until released (gateClose).
	closeGate *gate
	// steers are the texts a fakeSteerProc was steered, and cleared counts
	// its ClearSteered calls. steerFail, when set, refuses each steer whose
	// text it matches (failSteers).
	steers    []string
	cleared   int
	steerFail func(text string) bool
	// interruptErr, when set, is every Interrupt's answer (failInterrupts).
	interruptErr error
}

// failInterrupts makes every later Interrupt fail with err.
func (p *fakeProc) failInterrupts(err error) {
	p.mu.Lock()
	p.interruptErr = err
	p.mu.Unlock()
}

// fakeSteerProc is a fakeProc that takes a child's report mid-turn
// (reportSteerer); the test answers each steer (SteerAnswer, UserTaken).
type fakeSteerProc struct{ *fakeProc }

func (p fakeSteerProc) Steer(text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.steerFail != nil && p.steerFail(text) {
		return errors.New("steer refused")
	}
	p.steers = append(p.steers, text)
	return nil
}

// failSteers makes the process refuse every later steer whose text match
// reports.
func (p *fakeProc) failSteers(match func(text string) bool) {
	p.mu.Lock()
	p.steerFail = match
	p.mu.Unlock()
}

func (p fakeSteerProc) ClearSteered() error {
	p.mu.Lock()
	p.cleared++
	p.mu.Unlock()
	return nil
}

// steered is what the process was steered, and how often it was asked to
// drop its queued steers.
func (p *fakeProc) steered() ([]string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.steers...), p.cleared
}

// gateClose holds the process's Close until the gate is released.
func (p *fakeProc) gateClose(t *testing.T) *gate {
	g := newGate(t, func() {
		p.mu.Lock()
		p.closeGate = nil
		p.mu.Unlock()
	})
	p.mu.Lock()
	p.closeGate = g
	p.mu.Unlock()
	return g
}

func (p *fakeProc) Events() <-chan Event { return p.events }

func (p *fakeProc) Send(text string) error {
	if p.backend != nil {
		p.backend.mu.Lock()
		g := p.backend.sendGate
		p.backend.mu.Unlock()
		if g != nil {
			g.wait()
		}
	}
	if p.backend != nil && p.backend.takeSendFailure() {
		return errors.New("write |1: broken pipe")
	}
	p.sent <- text
	return nil
}

func (p *fakeProc) Interrupt() error {
	p.mu.Lock()
	p.interrupts++
	err := p.interruptErr
	p.mu.Unlock()
	return err
}

func (p *fakeProc) SetModel(model string) error {
	if p.noModel {
		return ErrUnsupported
	}
	p.mu.Lock()
	p.models = append(p.models, model)
	p.mu.Unlock()
	return nil
}

func (p *fakeProc) SetEffort(string) error { return ErrUnsupported }

func (p *fakeProc) Close() error {
	p.mu.Lock()
	g := p.closeGate
	p.mu.Unlock()
	if g != nil {
		g.wait()
	}
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		close(p.events)
	})
	return nil
}

func (p *fakeProc) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

// exit ends the process from its side, as a crash would.
func (p *fakeProc) exit() { p.once.Do(func() { close(p.events) }) }

// reply sends a reply and ends the turn.
func (p *fakeProc) reply(text string) {
	p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
	p.events <- Event{TurnEnd: true}
}

func (p *fakeProc) nextSent(t *testing.T) string {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case s := <-p.sent:
		return s
	case <-timer.C:
		t.Fatalf("no turn was sent")
		return ""
	}
}

// fakeKeys mints root-bound keys and records successful Ensure calls.
type fakeKeys struct {
	mu      sync.Mutex
	n       int
	roots   map[string]string
	ensured []string
	// policyParents records the parent key of each MintChild key.
	policyParents map[string]string
	// mintGates hold the Mint calls for a root until released (gateMint).
	mintGates map[string]*gate
}

// gateMint holds Mint for root until the gate is released.
func (k *fakeKeys) gateMint(t *testing.T, root string) *gate {
	g := newGate(t, func() {
		k.mu.Lock()
		delete(k.mintGates, root)
		k.mu.Unlock()
	})
	k.mu.Lock()
	if k.mintGates == nil {
		k.mintGates = map[string]*gate{}
	}
	k.mintGates[root] = g
	k.mu.Unlock()
	return g
}

func (k *fakeKeys) Mint(root string) (string, error) {
	k.mu.Lock()
	g := k.mintGates[root]
	k.mu.Unlock()
	if g != nil {
		g.wait()
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.n++
	key := fmt.Sprintf("fake-agent-key-%d-%d", time.Now().UnixNano(), k.n)
	if k.roots == nil {
		k.roots = map[string]string{}
	}
	k.roots[key] = root
	return key, nil
}

// MintChild mints like Mint and records the key it inherits config from.
func (k *fakeKeys) MintChild(root, parentKey string) (string, error) {
	key, err := k.Mint(root)
	if err != nil {
		return "", err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.policyParents == nil {
		k.policyParents = map[string]string{}
	}
	k.policyParents[key] = parentKey
	return key, nil
}

func (k *fakeKeys) Ensure(root, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key == "" {
		return errors.New("empty key")
	}
	if stored, ok := k.roots[key]; ok && stored != root {
		return fmt.Errorf("session key record is not this conversation's (root %s)", stored)
	}
	if k.roots == nil {
		k.roots = map[string]string{}
	}
	k.roots[key] = root
	k.ensured = append(k.ensured, key)
	return nil
}

// harness is a runner over a temporary daemon directory, a working root
// with its own profiles, and a fake claude backend.
type harness struct {
	t       *testing.T
	dir     string
	root    string
	config  Options
	backend *fakeBackend
	keys    *fakeKeys
	runner  *Runner
	// endpoint, when set, is the runner's SetEndpoint at each start.
	endpoint string
}

// suiteBackend is the backend the runner suite's profiles name and the fake
// is registered under; TestRunnerSuiteOnPi runs the suite again with pi.
// A profile written with "backend":"@other" names the backend left
// unregistered. Tests that change this default run serially; parallel tests
// read it after serial tests and their cleanup finish.
var suiteBackend = BackendClaude

func otherBackend() string {
	if suiteBackend == BackendClaude {
		return BackendCodex
	}
	return BackendClaude
}

func newHarness(t *testing.T, profiles map[string]string) *harness {
	t.Helper()
	h := &harness{t: t, dir: t.TempDir(), root: t.TempDir(), backend: &fakeBackend{}, keys: &fakeKeys{}}
	values := map[string]string{}
	for name, raw := range profiles {
		raw = strings.ReplaceAll(raw, `"backend":"claude"`, `"backend":"`+suiteBackend+`"`)
		raw = strings.ReplaceAll(raw, `"backend":"@other"`, `"backend":"`+otherBackend()+`"`)
		values[ProfilePrefix+name] = raw
	}
	writeStructured(t, filepath.Join(h.root, ".ws-workflow", "config.json"), values)
	if err := os.WriteFile(filepath.Join(h.root, "agent.md"), []byte("Answer questions about this project."), 0o644); err != nil {
		t.Fatal(err)
	}
	// Freeze delivery timestamps, but keep registration freshness relative to
	// the real clock used by the dashboard and live-adapter assertions.
	now := time.Now()
	h.config = Options{
		Now:      func() time.Time { return now },
		Dir:      h.dir,
		Backends: map[string]BackendRegistration{suiteBackend: {Backend: h.backend, Permission: builtinPermission(suiteBackend), Lifecycle: builtinLifecycle(suiteBackend), WorkerCapable: true, WorkerProfile: AgentWorkerProfile(suiteBackend), WorkerHTTPMCP: suiteBackend == BackendClaude}, otherBackend(): {}},
		Keys:     h.keys,
		Config:   testConfig(t),
		WSMCP: func(root string) (MCPCommand, error) {
			return MCPCommand{Command: "/bin/ws-mcp", Args: []string{"serve", "--stdio", "--root", root}}, nil
		},
		heartbeat: 50 * time.Millisecond,
	}
	h.start()
	return h
}

// start starts a fresh runner over the same directory, as a daemon
// (re)start does.
func (h *harness) start() {
	h.runner = NewRunner(h.config)
	if h.endpoint != "" {
		h.runner.SetEndpoint(h.endpoint)
	}
	h.runner.Start(nil)
	h.t.Cleanup(h.runner.Close)
}

func (h *harness) create(profile string) State {
	h.t.Helper()
	st, err := h.runner.Create(profile, h.root)
	if err != nil {
		h.t.Fatalf("Create(%s): %v", profile, err)
	}
	return st
}

func (h *harness) state(id string) State {
	h.t.Helper()
	st, err := h.runner.Get(id)
	if err != nil {
		h.t.Fatalf("Get: %v", err)
	}
	return st
}

// eventually polls cond until it holds or fifteen seconds pass. The longer
// bound keeps coordination tests from timing out under a loaded CI runner.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	// Preserve the recovery fixture's local budget; loaded CI gets 45s.
	wstestutil.WaitFor(t, 15*time.Second, what, func() (bool, string) {
		return cond(), what + " not yet observed"
	})
}

// readEventually returns read's first success within a few seconds and
// fails the test with its last error after that. On Windows a read that
// meets the runner's replace of the file in flight fails (a sharing
// violation); the next attempt does not meet it.
func readEventually[T any](t *testing.T, what string, read func() (T, error)) T {
	t.Helper()
	var result T
	wstestutil.Wait(t, what, func() (bool, string) {
		v, err := read()
		if err != nil {
			return false, err.Error()
		}
		result = v
		return true, "read succeeded"
	})
	return result
}

// nopReplies drops a mapper's answers and lines.
type nopReplies struct{}

func (nopReplies) answer(string, controlAnswer) {}
func (nopReplies) send(any)                     {}
