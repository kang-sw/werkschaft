package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// drainFixtureProcess is a stoppable in-memory child of a pre-cutover holder.
type drainFixtureProcess struct {
	out, errOut *io.PipeReader
	w, errW     *io.PipeWriter
	done        chan struct{}
	once        sync.Once
}

func newDrainFixtureProcess() *drainFixtureProcess {
	out, w := io.Pipe()
	errOut, errW := io.Pipe()
	return &drainFixtureProcess{out: out, errOut: errOut, w: w, errW: errW, done: make(chan struct{})}
}
func (p *drainFixtureProcess) PID() int                    { return 4321 }
func (p *drainFixtureProcess) Stdin() io.WriteCloser       { return nopWriteCloser{} }
func (p *drainFixtureProcess) Stdout() io.ReadCloser       { return p.out }
func (p *drainFixtureProcess) Stderr() io.ReadCloser       { return p.errOut }
func (p *drainFixtureProcess) Wait() core.ExitStatus       { <-p.done; return core.ExitStatus{Code: 0} }
func (p *drainFixtureProcess) SignalTree(string) error     { p.finish(); return nil }
func (p *drainFixtureProcess) Close() error                { return nil }
func (p *drainFixtureProcess) Resize(rows, cols int) error { return nil }
func (p *drainFixtureProcess) finish() {
	p.once.Do(func() { p.w.Close(); p.errW.Close(); close(p.done) })
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(b []byte) (int, error) { return len(b), nil }
func (nopWriteCloser) Close() error                { return nil }

// startPreCutoverHolder serves a holder whose record sits where a v0.55.6
// daemon published it (<dir>/holders-go[/pty]) and leaves one running child
// whose spawning connection has closed, as after that daemon's replacement.
func startPreCutoverHolder(t *testing.T, dir, kind, digit string) (*core.Service, string) {
	t.Helper()
	var mu sync.Mutex
	var procs []*drainFixtureProcess
	ready, ended := make(chan struct{}), make(chan struct{})
	var recordPath string
	endpoint := core.Endpoint{ID: strings.Repeat(digit, 32), Kind: kind, ProtocolVersion: 1, BinaryHash: strings.Repeat(digit, 64), Token: strings.Repeat("a", 64)}
	svc, err := core.NewService(core.Options{Endpoint: endpoint, Starter: core.StartFunc(func(context.Context, core.SpawnSpec) (core.Process, error) {
		p := newDrainFixtureProcess()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}), Hooks: core.Hooks{
		Ready:   func(context.Context, core.Endpoint) error { close(ready); return nil },
		Cleanup: func(context.Context, core.Endpoint) error { return os.Remove(recordPath) },
	}})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(ended); _ = svc.Serve(ctx, listener) }()
	wstestutil.WaitSignal(t, kind+" pre-cutover holder ready", ready)
	t.Cleanup(func() {
		mu.Lock()
		for _, p := range procs {
			p.finish()
		}
		mu.Unlock()
		cancel()
		wstestutil.WaitSignal(t, kind+" pre-cutover holder joined", ended)
	})
	_, portText, _ := net.SplitHostPort(svc.Endpoint().Address)
	port, _ := strconv.Atoi(portText)
	safe := false
	record := core.Record{Schema: 1, ID: endpoint.ID, PID: 9999, Port: port, Token: endpoint.Token, Kind: kind, ProtocolVersion: 1, BinaryHash: endpoint.BinaryHash, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &safe}
	recordDir := filepath.Join(dir, "holders-go")
	if kind == "pty" {
		recordDir = filepath.Join(recordDir, "pty")
	}
	if err := os.MkdirAll(recordDir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(record)
	recordPath = filepath.Join(recordDir, record.Generation()+".json")
	if err := os.WriteFile(recordPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	callCtx, stop := wstestutil.WaitContext(t)
	defer stop()
	c, err := core.Dial(callCtx, svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	child, err := c.Reserve(callCtx)
	if err != nil {
		t.Fatal(err)
	}
	spec := core.SpawnSpec{ChildID: child, Kind: "worker", Mode: "pipe", Argv: []string{"fixture"}, Cwd: os.TempDir(), Env: []string{}}
	if kind == "pty" {
		spec.Kind, spec.Mode = "terminal", "pty"
	}
	if _, err := c.Spawn(callCtx, spec); err != nil {
		t.Fatal(err)
	}
	prefix := "gc-"
	if kind == "pty" {
		prefix = "gp-"
	}
	return svc, prefix + strings.ReplaceAll(child, ":", "-")
}

// The production hub drains a v0.55.6 <dir>/holders-go[/pty] namespace: it
// lists and stops those children and retires their holders without creating
// any generation (or directory) of its own there or under <dir>/live.
func TestDashboardHoldersDrainPreCutoverNamespace(t *testing.T) {
	dir := t.TempDir()
	coreSvc, coreID := startPreCutoverHolder(t, dir, "core", "4")
	ptySvc, ptyID := startPreCutoverHolder(t, dir, "pty", "5")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hub := newDashboardHolders(dir, io.Discard, &hostedExecLink{}, core.ExecutableIdentity{Path: exe, Hash: strings.Repeat("b", 64)})
	t.Cleanup(hub.Close)
	hub.Scan()
	listing := hub.List()
	seen := map[string]bool{}
	for _, info := range listing.Holders {
		seen[info.ID] = true
	}
	if listing.Incomplete || !seen[coreID] || !seen[ptyID] || !holderhub.IsCoreID(coreID) || !holderhub.IsPTYID(ptyID) {
		t.Fatalf("pre-cutover children not adopted: incomplete=%v holders=%+v", listing.Incomplete, listing.Holders)
	}
	result, release := hub.StopAllFenced()
	release()
	if len(result.Remaining) != 0 {
		t.Fatalf("full stop left pre-cutover survivors: %+v", result.Remaining)
	}
	wstestutil.WaitSignal(t, "core pre-cutover holder retired", coreSvc.Done())
	wstestutil.WaitSignal(t, "pty pre-cutover holder retired", ptySvc.Done())
	if coreSvc.State() != "closed" || ptySvc.State() != "closed" {
		t.Fatalf("pre-cutover holders not retired: core=%s pty=%s", coreSvc.State(), ptySvc.State())
	}
	if _, err := os.Stat(filepath.Join(dir, "live")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("draining created a current namespace without a launch: %v", err)
	}
	for _, kind := range []string{"core", "pty"} {
		records, err := core.Discover(context.Background(), core.DiscoveryOptions{Kind: kind, CacheDir: dir})
		if err != nil || len(records) != 0 {
			t.Fatalf("pre-cutover %s records after retirement: %+v %v", kind, records, err)
		}
	}
}
