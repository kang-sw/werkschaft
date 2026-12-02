package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Real native PTY backend and authenticated transport. The service outlives
// dashboard/hub replacements in the same test, just as the detached image does.
// Synthetic executable identity avoids compiling a dashboard per consumer test;
// cmd/ws-mcp tests exercise production ensure with the actual executable.
func newTermGoHub(t *testing.T, legacyDir string, ringBytes int, transports ...*termPTYTransport) *holderhub.Hub {
	t.Helper()
	cache := filepath.Dir(legacyDir)
	hash := strings.Repeat("a", 64)
	recordPath := filepath.Join(cache, "holders-go", "pty", "pty-v1-"+hash+".json")
	if _, err := os.Stat(recordPath); os.IsNotExist(err) {
		ready, done := make(chan struct{}), make(chan struct{})
		svc, err := core.NewService(core.Options{Endpoint: core.Endpoint{ID: strings.Repeat("b", 32), Kind: "pty", ProtocolVersion: 1, BinaryHash: hash, Token: strings.Repeat("c", 64)}, Hooks: core.Hooks{WrapConn: func(c net.Conn) net.Conn {
			for _, tap := range transports {
				tap.mu.Lock()
				tap.conns = append(tap.conns, c)
				tap.mu.Unlock()
			}
			return c
		}, Ready: func(context.Context, core.Endpoint) error { close(ready); return nil }}})
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		go func() { defer close(done); _ = svc.Serve(ctx, ln) }()
		t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "native PTY service joined", done) })
		wstestutil.WaitSignal(t, "native PTY service ready", ready)
		_, portText, _ := net.SplitHostPort(svc.Endpoint().Address)
		port, _ := strconv.Atoi(portText)
		safe := false
		record := core.Record{Schema: 1, ID: svc.Endpoint().ID, PID: os.Getpid(), Port: port, Token: svc.Endpoint().Token, Kind: "pty", ProtocolVersion: 1, BinaryHash: hash, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &safe}
		raw, _ := json.Marshal(record)
		if err := os.MkdirAll(filepath.Dir(recordPath), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(recordPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := core.NewManager(core.EnsureOptions{Kind: "pty", CacheDir: cache, Executable: core.ExecutableIdentity{Path: exe, Hash: hash}})
	if err != nil {
		t.Fatal(err)
	}
	legacy := wsholder.New(wsholder.Options{Dir: legacyDir})
	hub := holderhub.New(holderhub.Options{Legacy: legacy, PTY: mgr})
	t.Cleanup(hub.Close)
	if ringBytes != 0 {
		t.Fatal("tiny ring fixtures must explicitly use the frozen legacy host")
	}
	return hub
}

// frozenLegacyTerminalHost is test-only compatibility for historical Python
// launch/reap fixtures. Production consumers always use holderhub's dispatch.
type frozenLegacyTerminalHost struct{ *wsholder.Manager }

func (h frozenLegacyTerminalHost) Spawn(id string, s wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	c := h.Client(id)
	if c == nil {
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}
	return c.Spawn(s)
}
func (h frozenLegacyTerminalHost) Input(id string, b []byte, eof bool) error {
	c := h.Client(id)
	if c == nil {
		return wsholder.ErrDetached
	}
	return c.Input(b, eof)
}
func (h frozenLegacyTerminalHost) ReplayFrom(id string, n uint64) error {
	c := h.Client(id)
	if c == nil {
		return wsholder.ErrDetached
	}
	_, _, err := c.Replay(n)
	return err
}
func (h frozenLegacyTerminalHost) Resize(id string, r, c int) error {
	conn := h.Client(id)
	if conn == nil {
		return wsholder.ErrDetached
	}
	return conn.Resize(r, c)
}

func startFrozenLegacyTermFixture(t *testing.T, dir, python string, ringBytes int) *termFixture {
	t.Helper()
	manager := frozenLegacyTerminalHost{wsholder.New(wsholder.Options{Dir: dir, Python: python, RingBytes: ringBytes})}
	f := startPageFixture(t, withHolders(manager), func(o *DaemonOptions) { o.terminalShell = termTestShell })
	return &termFixture{pageFixture: f, manager: manager}
}

// Close only authenticated transports; the service and every child stay alive.
type termPTYTransport struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (tap *termPTYTransport) disconnect() {
	tap.mu.Lock()
	defer tap.mu.Unlock()
	for _, c := range tap.conns {
		_ = c.Close()
	}
	tap.conns = nil
}

// Historical process bytes remain independent of the current Go launch path.
func frozenLegacyPiOrphan(t *testing.T, dir, python string) string {
	t.Helper()
	const id = "hfrozenpi"
	script, err := filepath.Abs("../wsholder/testdata/holder-pre-audit.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, script, "--dir", filepath.Join(dir, id), "--id", id, "--session", `{"kind":"pi-login","attempt":"frozen-orphan"}`)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); wstestutil.WaitSignal(t, "historical login holder joined", done) })
	wstestutil.Wait(t, "historical login descriptor", func() (bool, string) {
		_, err := wsholder.ReadDescriptor(filepath.Join(dir, id))
		return err == nil, fmt.Sprint(err)
	})
	legacy := wsholder.New(wsholder.Options{Dir: dir})
	defer legacy.Close()
	legacy.Scan()
	shell := terminalNativeShell(t)
	if _, err = (frozenLegacyTerminalHost{legacy}).Spawn(id, wsholder.SpawnSpec{Argv: shell.Argv, Env: shell.Env, Mode: "pty", Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	return id
}
