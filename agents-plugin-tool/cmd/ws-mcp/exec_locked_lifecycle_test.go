package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The self-exec payload uses stdin and child publication as barriers on every OS.
func TestHostedLockLifecyclePayload(t *testing.T) {
	mode := os.Getenv("HOSTED_LOCK_PAYLOAD")
	if mode == "" {
		return
	}
	if mode == "grandchild" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(81)
		}
		fmt.Println("GRANDCHILD")
		_, _ = listener.Accept()
		os.Exit(82)
	}
	sentinel := os.Getenv("HOSTED_LOCK_SENTINEL")
	if sentinel != "" {
		f, err := os.OpenFile(sentinel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			fmt.Fprintln(os.Stderr, "OVERLAP", err)
			os.Exit(83)
		}
		_ = f.Close()
	}
	if mode == "tree" {
		child := exec.Command(os.Args[0], "-test.run=^TestHostedLockLifecyclePayload$")
		child.Env = append(os.Environ(), "HOSTED_LOCK_PAYLOAD=grandchild")
		output, err := child.StdoutPipe()
		if err != nil {
			os.Exit(84)
		}
		if child.Start() != nil {
			os.Exit(85)
		}
		line, err := bufio.NewReader(output).ReadString('\n')
		if err != nil || line != "GRANDCHILD\n" {
			os.Exit(86)
		}
	}
	fmt.Println("ENTER")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	if sentinel != "" {
		_ = os.Remove(sentinel)
	}
	os.Exit(0)
}

type lockLifecycleFixture struct {
	h                                 *execjob.Hosted
	hub                               *holderhub.Hub
	projection                        *wslockview.Projector
	root, binary, lockBinary, payload string
	environ                           []string
	unfenceable                       atomic.Bool
	lockFinished                      func(execjob.LockFinish)
}

func newLockLifecycleFixture(t *testing.T, unfenceable ...bool) *lockLifecycleFixture {
	t.Helper()
	return newLockLifecycleFixtureWithLockBinary(t, "", unfenceable...)
}

func newLockLifecycleFixtureWithLockBinary(t *testing.T, lockBinary string, unfenceable ...bool) *lockLifecycleFixture {
	t.Helper()
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary := buildDashboardTestBin(t, "")
	if lockBinary == "" {
		lockBinary = binary
	}
	f := &lockLifecycleFixture{root: t.TempDir(), binary: binary, lockBinary: lockBinary, payload: payload, environ: lockTestEnv(t, os.Environ())}
	f.unfenceable.Store(len(unfenceable) > 0 && unfenceable[0])
	f.open(t)
	t.Cleanup(func() {
		f.unfenceable.Store(false)
		result, release := f.hub.StopAllFenced()
		release()
		if len(result.Remaining) != 0 {
			t.Errorf("cleanup survivors: %+v", result)
		}
		f.hub.Close()
		_ = f.h.Close()
	})
	return f
}
func (f *lockLifecycleFixture) open(t *testing.T) {
	t.Helper()
	identity, err := core.HashExecutable(f.binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	link := &hostedExecLink{}
	f.hub = newDashboardHoldersWithCore(f.root, io.Discard, link, core.EnsureOptions{CacheDir: f.root, Executable: identity})
	f.projection, err = wslockview.New(filepath.Join(f.root, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := execjob.OpenHostedStore(filepath.Join(f.root, hostedExecStoreName))
	if err != nil {
		t.Fatal(err)
	}
	f.h, err = execjob.NewHosted(execjob.HostedOptions{Holders: f.hub, Store: store, Sessions: allowSessions{}, ExitDir: filepath.Join(f.root, hostedExecExitsName), LockBinary: f.lockBinary, LockRoot: filepath.Join(f.root, "locks"), LockProfileFile: filepath.Join(f.root, "absent-profile"), Locks: lifecycleProbe{Projector: f.projection, fixture: f}, LockFinished: func(finish execjob.LockFinish) {
		if f.lockFinished != nil {
			f.lockFinished(finish)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	link.hosted.Store(f.h)
	f.h.Start()
}
func (f *lockLifecycleFixture) detach(t *testing.T) {
	t.Helper()
	f.hub.Close()
	if err := f.h.Close(); err != nil {
		t.Fatal(err)
	}
}
func (f *lockLifecycleFixture) request(mode, sentinel, lane string) execjob.HostedLaunch {
	return execjob.HostedLaunch{Owner: "lead", Tool: "exec.locked", Root: f.root, Cwd: f.root,
		Argv: []string{f.payload, "-test.run=^TestHostedLockLifecyclePayload$"}, Environ: append(append([]string(nil), f.environ...), "HOSTED_LOCK_PAYLOAD="+mode, "HOSTED_LOCK_SENTINEL="+sentinel),
		StdinOpen: true, Async: true, Lock: &execjob.LockSpec{Lane: lane}}
}
func (f *lockLifecycleFixture) launch(t *testing.T, mode, sentinel, lane string) execjob.HostedView {
	t.Helper()
	v, err := f.h.Launch(context.Background(), nil, f.request(mode, sentinel, lane))
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func (f *lockLifecycleFixture) state(t *testing.T, id, state string, position int) execjob.HostedView {
	t.Helper()
	var v execjob.HostedView
	wstestutil.Wait(t, "hosted lock "+state, func() (bool, string) {
		var err error
		v, err = f.h.Get("lead", id)
		return err == nil && v.LockState == state && v.QueuePosition == position, fmt.Sprintf("%+v %v", v, err)
	})
	return v
}
func (f *lockLifecycleFixture) entered(t *testing.T, id string) {
	t.Helper()
	wstestutil.Wait(t, "payload entry", func() (bool, string) {
		_, tail, err := f.h.Tail("lead", id, 8192)
		return err == nil && strings.Contains(string(tail.Data), "ENTER"), fmt.Sprintf("%s %v", tail.Data, err)
	})
}
func (f *lockLifecycleFixture) release(t *testing.T, id string) {
	t.Helper()
	if _, err := f.h.Write("lead", id, []byte("release\n"), true); err != nil {
		t.Fatal(err)
	}
	v := f.state(t, id, "done", 0)
	if v.ExitCode == nil || *v.ExitCode != 0 {
		t.Fatalf("payload exit: %+v", v)
	}
}
func (f *lockLifecycleFixture) identity(t *testing.T, v execjob.HostedView) wslock.Identity {
	t.Helper()
	var identity wslock.Identity
	wstestutil.Wait(t, "published domain identity", func() (bool, string) {
		state, err := f.projection.State()
		if err != nil {
			return false, err.Error()
		}
		for _, lane := range state.Lanes {
			for _, attempt := range append(lane.Holders, lane.Waiters...) {
				if attempt.Domain == v.LockDomain {
					identity = attempt.Identity
					return identity.PID > 0, fmt.Sprint(attempt)
				}
			}
		}
		return false, fmt.Sprint(state)
	})
	return identity
}
func (f *lockLifecycleFixture) empty(t *testing.T, identities ...wslock.Identity) {
	t.Helper()
	for _, identity := range identities {
		domain, err := wslock.OpenDomain(identity)
		if err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "empty stopped domain", func() (bool, string) {
			empty, err := domain.Empty()
			return empty && err == nil, fmt.Sprintf("empty=%t err=%v identity=%+v", empty, err, identity)
		})
		_ = domain.Close()
		wstestutil.Wait(t, "released lock lane", func() (bool, string) {
			state, err := f.projection.State()
			if err != nil {
				return false, err.Error()
			}
			for _, lane := range state.Lanes {
				for _, a := range append(lane.Holders, lane.Waiters...) {
					if a.Domain == identity.Domain {
						return false, fmt.Sprint(a)
					}
				}
			}
			return true, fmt.Sprint(state)
		})
	}
}
func (f *lockLifecycleFixture) projected(t *testing.T, held, queued execjob.HostedView) {
	t.Helper()
	state, err := f.projection.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Lanes) != 1 || len(state.Lanes[0].Holders) != 1 || len(state.Lanes[0].Waiters) != 1 {
		t.Fatalf("projection=%+v", state)
	}
	holder, waiter := state.Lanes[0].Holders[0], state.Lanes[0].Waiters[0]
	if holder.Domain != held.LockDomain || holder.ExecID != held.ID || holder.External || waiter.Domain != queued.LockDomain || waiter.ExecID != queued.ID || waiter.External || waiter.Position != 1 {
		t.Fatalf("holder=%+v waiter=%+v", holder, waiter)
	}
}

func TestHostedLockedDaemonReplacement(t *testing.T) {
	f := newLockLifecycleFixture(t)
	sentinel := filepath.Join(f.root, "exclusive")
	first := f.launch(t, "stdin", sentinel, "build")
	f.entered(t, first.ID)
	f.state(t, first.ID, "running", 0)
	second := f.launch(t, "stdin", sentinel, "build")
	f.state(t, second.ID, "queued", 1)
	f.projected(t, first, second)
	if survivors := f.h.LockSurvivors(); len(survivors) != 2 {
		t.Fatalf("live domains missing from survivor census: %+v", survivors)
	}
	firstIdentity, secondIdentity := f.identity(t, first), f.identity(t, second)
	f.detach(t)
	f.open(t)
	f.state(t, first.ID, "running", 0)
	f.state(t, second.ID, "queued", 1)
	f.projected(t, first, second)
	f.release(t, first.ID)
	f.entered(t, second.ID)
	f.state(t, second.ID, "running", 0)
	f.release(t, second.ID)
	f.empty(t, firstIdentity, secondIdentity)
}

func TestHostedLockedUnownedHolderAtStart(t *testing.T) {
	f := newLockLifecycleFixture(t)
	first := f.launch(t, "tree", "", "build")
	f.entered(t, first.ID)
	identity := f.identity(t, first)
	f.detach(t)
	store, err := execjob.OpenHostedStore(filepath.Join(f.root, hostedExecStoreName))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Delete(first.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	f.empty(t, identity)
	next := f.launch(t, "stdin", "", "build")
	f.entered(t, next.ID)
	f.release(t, next.ID)
}

func TestHostedLockedStopAllDomains(t *testing.T) {
	f := newLockLifecycleFixture(t)
	running := f.launch(t, "tree", "", "build")
	f.entered(t, running.ID)
	queued := f.launch(t, "stdin", "", "build")
	f.state(t, queued.ID, "queued", 1)
	parallel := f.launch(t, "tree", "", "other")
	f.entered(t, parallel.ID)
	identities := []wslock.Identity{f.identity(t, running), f.identity(t, queued), f.identity(t, parallel)}
	result, release := f.hub.StopAllFenced()
	release()
	if len(result.Remaining) != 0 {
		t.Fatalf("StopAll survivors=%+v", result)
	}
	f.empty(t, identities...)
}

// Every arrival is observed as a published waiter before the prior holder is
// released. O_EXCL catches overlap in both CLI -> hosted and hosted -> CLI.
func TestHostedLockedStandaloneCLIContention(t *testing.T) {
	f := newLockLifecycleFixture(t)
	sentinel := filepath.Join(f.root, "exclusive")
	first := f.cli(t, sentinel)
	first.entered(t)
	hosted := f.launch(t, "stdin", sentinel, "build")
	f.state(t, hosted.ID, "queued", 1)
	hostedIdentity := f.identity(t, hosted)
	state, err := f.projection.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Lanes) != 1 || len(state.Lanes[0].Holders) != 1 || !state.Lanes[0].Holders[0].External {
		t.Fatalf("CLI projection=%+v", state)
	}
	firstIdentity := state.Lanes[0].Holders[0].Identity
	second := f.cli(t, sentinel)
	var secondIdentity wslock.Identity
	wstestutil.Wait(t, "second CLI queued after hosted", func() (bool, string) {
		state, err := f.projection.State()
		if err != nil {
			return false, err.Error()
		}
		if len(state.Lanes) == 1 && len(state.Lanes[0].Waiters) == 2 {
			a := state.Lanes[0].Waiters[1]
			secondIdentity = a.Identity
			return a.External && a.Position == 2 && secondIdentity.PID > 0, fmt.Sprint(state)
		}
		return false, fmt.Sprint(state)
	})
	first.release(t)
	f.entered(t, hosted.ID)
	f.state(t, hosted.ID, "running", 0)
	wstestutil.Wait(t, "CLI waits behind hosted holder", func() (bool, string) {
		state, err := f.projection.State()
		if err != nil {
			return false, err.Error()
		}
		return len(state.Lanes) == 1 && len(state.Lanes[0].Holders) == 1 && state.Lanes[0].Holders[0].ExecID == hosted.ID && len(state.Lanes[0].Waiters) == 1 && state.Lanes[0].Waiters[0].External && state.Lanes[0].Waiters[0].Position == 1, fmt.Sprint(state)
	})
	f.release(t, hosted.ID)
	second.entered(t)
	second.release(t)
	f.empty(t, firstIdentity, hostedIdentity, secondIdentity)
}

type lifecycleCLI struct {
	input io.WriteCloser
	lines chan string
	done  chan struct{}
	err   error
}

func (f *lockLifecycleFixture) cli(t *testing.T, sentinel string) *lifecycleCLI {
	t.Helper()
	p := &lifecycleCLI{lines: make(chan string, 8), done: make(chan struct{})}
	cmd := exec.Command(f.binary, append([]string{"lock", "--lane", "build", "--lock-root", filepath.Join(f.root, "locks"), "--profile-file", filepath.Join(f.root, "absent-profile"), "--"}, f.request("stdin", sentinel, "build").Argv...)...)
	cmd.Env = f.request("stdin", sentinel, "build").Environ
	var err error
	p.input, err = cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			p.lines <- scanner.Text()
		}
		close(p.lines)
		p.err = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() { _ = p.input.Close(); wstestutil.WaitSignal(t, "CLI cleanup", p.done) })
	return p
}
func (p *lifecycleCLI) entered(t *testing.T) {
	t.Helper()
	wstestutil.Wait(t, "CLI payload entry", func() (bool, string) {
		select {
		case line := <-p.lines:
			return line == "ENTER", line
		default:
			return false, "no entry"
		}
	})
}
func (p *lifecycleCLI) release(t *testing.T) {
	t.Helper()
	if _, err := fmt.Fprintln(p.input, "release"); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "CLI completed", p.done)
	if p.err != nil {
		t.Fatal(p.err)
	}
}

type lifecycleProbe struct {
	*wslockview.Projector
	fixture *lockLifecycleFixture
}

func (p lifecycleProbe) DomainEmpty(lane, domain string) (bool, error) {
	if p.fixture.unfenceable.Load() {
		return false, fmt.Errorf("injected unfenceable domain")
	}
	return p.Projector.DomainEmpty(lane, domain)
}

func TestHostedLockedStopAllReportsDomainSurvivor(t *testing.T) {
	f := newLockLifecycleFixture(t, true)
	job := f.launch(t, "tree", "", "build")
	f.entered(t, job.ID)
	identity := f.identity(t, job)
	result, release := f.hub.StopAllFenced()
	release()
	if len(result.Remaining) != 1 || result.Remaining[0].LockDomain != job.LockDomain || !strings.Contains(result.Remaining[0].Error, "injected unfenceable") {
		t.Fatalf("survivors=%+v", result)
	}
	for _, id := range result.Stopped {
		if id == job.HolderID {
			t.Fatal("incomplete domain reported as stopped")
		}
	}
	f.unfenceable.Store(false)
	f.empty(t, identity)
	// A partial stop retains its accepting generation; the released launch
	// fence permits another job and a second complete full quit.
	next := f.launch(t, "stdin", "", "build")
	f.entered(t, next.ID)
	f.release(t, next.ID)
}

// Compile-time pin: all fixtures exercise the production full-quit interface.
var _ interface {
	StopAllFenced() (wsholder.StopAllResult, func())
} = (*holderhub.Hub)(nil)

const (
	lockGateAddrEnv     = "WS_HOSTED_LOCK_GATE_ADDR"
	lockGateDeadlineEnv = "WS_HOSTED_LOCK_GATE_DEADLINE"
	lockGateReleaseByte = 'R'
)

type lockTimeoutGate struct {
	listener net.Listener
	conn     net.Conn
	released bool
}

func startLockTimeoutGate(t *testing.T) *lockTimeoutGate {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &lockTimeoutGate{listener: listener}
	t.Cleanup(func() {
		if g.conn != nil {
			if !g.released {
				_, _ = g.conn.Write([]byte{lockGateReleaseByte})
			}
			_ = g.conn.Close()
		}
		_ = g.listener.Close()
	})
	return g
}

func (g *lockTimeoutGate) environ(t *testing.T) []string {
	t.Helper()
	return []string{
		lockGateAddrEnv + "=" + g.listener.Addr().String(),
		lockGateDeadlineEnv + "=" + strconv.FormatInt(wstestutil.WaitDeadline(t).UnixNano(), 10),
	}
}

func (g *lockTimeoutGate) accept(t *testing.T) {
	t.Helper()
	if err := g.listener.(*net.TCPListener).SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	conn, err := g.listener.Accept()
	if err != nil {
		t.Fatalf("lock gate accept: %v", err)
	}
	g.conn = conn
	if err := conn.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("lock gate handshake: %v", err)
	}
	if line != "1s\n" {
		t.Fatalf("lock gate timeout=%q want 1s", strings.TrimSpace(line))
	}
}

func (g *lockTimeoutGate) release(t *testing.T) {
	t.Helper()
	if g.conn == nil {
		t.Fatal("lock gate not connected")
	}
	if err := g.conn.SetWriteDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	n, err := g.conn.Write([]byte{lockGateReleaseByte})
	if err != nil || n != 1 {
		t.Fatalf("lock gate release n=%d err=%v", n, err)
	}
	g.released = true
	if err := g.conn.Close(); err != nil {
		t.Fatal(err)
	}
}

// buildLockGateController builds a fixture-private ws-mcp whose controller
// pauses immediately before arming its payload timeout.
func buildLockGateController(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	original, err := filepath.Abs("lock.go")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	needle := "timer = wslockremote.NewTimer(opts.clock, opts.Timeout)"
	if bytes.Count(raw, []byte(needle)) != 1 {
		t.Fatal("lock controller timer fixture not found uniquely")
	}
	ioImport := []byte("\t\"io\"\n")
	if bytes.Count(raw, ioImport) != 1 {
		t.Fatal("lock controller io import not found uniquely")
	}
	raw = bytes.Replace(raw, ioImport, []byte("\t\"io\"\n\t\"net\"\n"), 1)
	gate := `
{
	if gateAddr := os.Getenv("WS_HOSTED_LOCK_GATE_ADDR"); gateAddr != "" {
		gateDeadlineNanos, gateErr := strconv.ParseInt(os.Getenv("WS_HOSTED_LOCK_GATE_DEADLINE"), 10, 64)
		if gateErr == nil && opts.Timeout != time.Second {
			gateErr = fmt.Errorf("lock gate timeout=%s want 1s", opts.Timeout)
		}
		var gateConn net.Conn
		if gateErr == nil {
			dialer := net.Dialer{Deadline: time.Unix(0, gateDeadlineNanos)}
			gateConn, gateErr = dialer.DialContext(ctx, "tcp", gateAddr)
		}
		if gateErr == nil {
			gateErr = gateConn.SetDeadline(time.Unix(0, gateDeadlineNanos))
		}
		if gateErr == nil {
			_, gateErr = fmt.Fprintf(gateConn, "%s\n", opts.Timeout)
		}
		var gateRelease [1]byte
		if gateErr == nil {
			_, gateErr = io.ReadFull(gateConn, gateRelease[:])
		}
		if gateConn != nil {
			_ = gateConn.Close()
		}
		if gateErr == nil && gateRelease[0] != 'R' {
			gateErr = fmt.Errorf("lock gate release=%q", gateRelease)
		}
		if gateErr != nil {
			fmt.Fprintln(os.Stderr, "lock gate:", gateErr)
			// Let the controller fence and join the admitted tree on gate failure.
			cancel(gateErr)
		}
	}
}
` + needle
	modified := bytes.Replace(raw, []byte(needle), []byte(gate), 1)
	dir := t.TempDir()
	replacement := filepath.Join(dir, "lock.go")
	if err := os.WriteFile(replacement, modified, 0600); err != nil {
		t.Fatal(err)
	}
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{original: replacement}})
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "lock-gate-"+wsMCPTestBinName())
	build := exec.Command("go", "build", "-overlay", overlayPath, "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build lock gate controller: %v\n%s", err, out)
	}
	return bin
}

// The real holder runs the native controller; a descendant remains blocked
// until the caller's execution deadline fences the complete containment domain.
func TestHostedLockedTimeoutOutcome(t *testing.T) {
	lockBinary := buildLockGateController(t)
	f := newLockLifecycleFixtureWithLockBinary(t, lockBinary)
	gate := startLockTimeoutGate(t)
	req := f.request("tree", "", "build")
	req.Lock.TimeoutSec = 1
	req.Environ = append(req.Environ, gate.environ(t)...)
	first, err := f.h.Launch(context.Background(), nil, req)
	if err != nil {
		t.Fatal(err)
	}
	gate.accept(t)
	identity := f.identity(t, first)
	f.entered(t, first.ID)
	next := f.launch(t, "stdin", "", "build")
	gate.release(t)
	ended := f.state(t, first.ID, "done", 0)
	if ended.ExitCode == nil || *ended.ExitCode != wslock.TimeoutExitCode || ended.LockOutcome != wslock.OutcomeTimeout || ended.LockTimeoutSec != 1 {
		t.Fatalf("timed out hosted view=%+v", ended)
	}
	f.entered(t, next.ID)
	f.empty(t, identity)
	f.release(t, next.ID)
}

func TestHostedLockedSingleStopFencesTree(t *testing.T) {
	f := newLockLifecycleFixture(t)
	job := f.launch(t, "tree", "", "build")
	f.entered(t, job.ID)
	identity := f.identity(t, job)
	if _, err := f.h.Stop("lead", job.ID); err != nil {
		t.Fatal(err)
	}
	f.empty(t, identity)
}
