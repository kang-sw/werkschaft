package wsholdergo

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
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func ptyEndpoint() Endpoint { e := endpoint(); e.Kind = "pty"; return e }
func ptySpec(t *testing.T, id, kind, mode string) SpawnSpec {
	t.Helper()
	s := nativeSpec(t, id, kind, "unused")
	s.Env = ptyFixtureEnvironment()
	s.Argv = []string{s.Argv[0], "-test.run=^TestPTYNativeChild$", "--", "--pty-child", mode}
	s.Mode, s.Rows, s.Cols = "pty", 31, 97
	return s
}

// Explicit private argv selects the child; ordinary suite discovery has no effects.
func TestPTYNativeChild(t *testing.T) {
	mode := ""
	for i, arg := range os.Args {
		if arg == "--pty-child" && i+1 < len(os.Args) {
			mode = os.Args[i+1]
		}
	}
	if mode == "" {
		return
	}
	if ptyChildSpecial(mode) {
		os.Exit(0)
	}
	if mode == "interrupt" {
		interrupts := make(chan os.Signal, 1)
		signal.Notify(interrupts, os.Interrupt)
		fmt.Fprint(os.Stdout, "INT-ready")
		<-interrupts
		fmt.Fprint(os.Stdout, "INT-caught")
		os.Exit(0)
	}
	if mode == "descendant-wait" {
		ptyIgnoreHangup()
		c, err := net.Dial("tcp4", os.Getenv("PTY_DESCENDANT_READY"))
		if err != nil {
			os.Exit(3)
		}
		c.Close()
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	if mode == "descendant" {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			fmt.Fprintf(os.Stdout, "descendant-listen-error:%v", err)
			os.Exit(4)
		}
		exe, _ := os.Executable()
		cmd := exec.Command(exe, "-test.run=^TestPTYNativeChild$", "--", "--pty-child", "descendant-wait")
		cmd.Env = append(os.Environ(), "PTY_DESCENDANT_READY="+ln.Addr().String())
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(os.Stdout, "descendant-start-error:%v", err)
			os.Exit(5)
		}
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(6)
		}
		conn.Close()
		ln.Close()
		fmt.Fprintf(os.Stdout, "descendant:%d\n", cmd.Process.Pid)
		// Terminal stdin belongs to the descendant. A second, independent
		// socket releases the root only after the viewer has observed its PID.
		release, err := net.Dial("tcp4", os.Getenv("PTY_ROOT_RELEASE"))
		if err != nil {
			os.Exit(9)
		}
		var gate [1]byte
		if _, err = io.ReadFull(release, gate[:]); err != nil {
			os.Exit(10)
		}
		release.Close()
		fmt.Fprint(os.Stdout, "root-final")
		os.Exit(0)
	}
	if mode == "emit" {
		fmt.Fprint(os.Stdout, "final-without-newline")
		os.Exit(0)
	}
	rows, cols, err := ptyChildSize()
	if err != nil {
		fmt.Fprintf(os.Stdout, "size-error:%v", err)
		os.Exit(7)
	}
	fmt.Fprintf(os.Stdout, "READY[%d,%d]prompt>", rows, cols)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		line := in.Text()
		switch line {
		case "size":
			rows, cols, err = ptyChildSize()
			if err != nil {
				os.Exit(8)
			}
			fmt.Fprintf(os.Stdout, "SIZE[%d,%d]", rows, cols)
		case "exit":
			fmt.Fprint(os.Stdout, "final-without-newline")
			os.Exit(0)
		default:
			fmt.Fprintf(os.Stdout, "ECHO[%s]", line)
		}
	}
	fmt.Fprint(os.Stdout, "EOF-final")
	os.Exit(0)
}
func ptyText(events []Event) string {
	var b strings.Builder
	for _, e := range events {
		if e.Op == "output" {
			b.Write(e.Data)
		}
	}
	return b.String()
}
func waitPTYText(t *testing.T, log *eventLog, id, want string) {
	t.Helper()
	wstestutil.Wait(t, "PTY output "+want, func() (bool, string) { text := ptyText(log.snapshot(id)); return strings.Contains(text, want), text })
}
func ptySpawn(t *testing.T, c *Client, kind, mode string) Status {
	t.Helper()
	ctx := nativeContext(t)
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	status, err := c.Spawn(ctx, ptySpec(t, id, kind, mode))
	if err != nil {
		t.Fatal(err)
	}
	return status
}
func TestPTYNativeInteractiveReconnectAndIsolation(t *testing.T) {
	s := testService(t, Options{Endpoint: ptyEndpoint()})
	a, b := testClient(t, s), testClient(t, s)
	la, lb := collect(t, a), collect(t, b)
	one, two := ptySpawn(t, a, "terminal", "interactive"), ptySpawn(t, b, "pi-login", "interactive")
	waitPTYText(t, la, one.ChildID, "READY[31,97]prompt>")
	waitPTYText(t, lb, two.ChildID, "READY[31,97]prompt>")
	ctx := nativeContext(t)
	for _, size := range [][2]int{{42, 111}, {27, 83}} {
		if err := a.Resize(ctx, one.ChildID, one.AttachmentEpoch, size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Stdin(ctx, one.ChildID, one.AttachmentEpoch, ptyLine("size"), false); err != nil {
			t.Fatal(err)
		}
		waitPTYText(t, la, one.ChildID, fmt.Sprintf("SIZE[%d,%d]", size[0], size[1]))
	}
	a.Close()
	c := testClient(t, s)
	lc := collect(t, c)
	fence, err := c.Attach(ctx, one.ChildID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fence.Status.PID != one.PID || fence.AttachmentEpoch <= one.AttachmentEpoch {
		t.Fatal("reconnect replaced child or reused epoch")
	}
	code(t, s.resize(nil, one.ChildID, one.AttachmentEpoch, 24, 80), "detached")
	waitPTYText(t, lc, one.ChildID, "READY[31,97]prompt>")
	if _, err = c.Stdin(ctx, one.ChildID, fence.AttachmentEpoch, ptyLine("hello"), false); err != nil {
		t.Fatal(err)
	}
	waitPTYText(t, lc, one.ChildID, "ECHO[hello]")
	if _, err = c.Stdin(ctx, one.ChildID, fence.AttachmentEpoch, ptyLine("exit"), false); err != nil {
		t.Fatal(err)
	}
	events := lc.waitExit(t, one.ChildID)
	if !strings.Contains(ptyText(events), "final-without-newline") {
		t.Fatalf("lost final output: %q", ptyText(events))
	}
	var exitSeq uint64
	for _, e := range events {
		if e.Op == "exit" {
			exitSeq = e.Seq
		}
		if e.Op == "output" && exitSeq != 0 {
			t.Fatal("output after exit")
		}
	}
	v, err := c.Status(ctx, one.ChildID)
	if err != nil || v.Acked || v.State != "exited" {
		t.Fatalf("exit=%+v %v", v, err)
	}
	if v, err = b.Status(ctx, two.ChildID); err != nil || v.State != "running" {
		t.Fatalf("sibling=%+v %v", v, err)
	}
	if err = b.Stop(ctx, two.ChildID, two.AttachmentEpoch); err != nil {
		t.Fatal(err)
	}
	lb.waitExit(t, two.ChildID)
	if err = c.Ack(ctx, one.ChildID); err != nil {
		t.Fatal(err)
	}
}

func TestPTYNativeEOFAndLaunchFailure(t *testing.T) {
	s := testService(t, Options{Endpoint: ptyEndpoint()})
	c := testClient(t, s)
	log := collect(t, c)
	v := ptySpawn(t, c, "terminal", "interactive")
	waitPTYText(t, log, v.ChildID, "prompt>")
	if _, err := c.Stdin(nativeContext(t), v.ChildID, v.AttachmentEpoch, nil, true); err != nil {
		t.Fatal(err)
	}
	if text := ptyText(log.waitExit(t, v.ChildID)); !strings.Contains(text, "EOF-final") {
		t.Fatalf("EOF output=%q", text)
	}
	id, err := c.Reserve(nativeContext(t))
	if err != nil {
		t.Fatal(err)
	}
	spec := ptySpec(t, id, "terminal", "interactive")
	spec.Argv[0] = filepath.Join(t.TempDir(), "absent")
	failed, err := c.Spawn(nativeContext(t), spec)
	if err != nil || failed.Exit == nil || failed.Exit.Reason != "launch_failed" {
		t.Fatalf("launch=%+v %v", failed, err)
	}
	// The starter's refusal is the failure's story: the -1 exit carries it.
	if failed.Exit.Detail == "" {
		t.Fatalf("launch exit without detail: %+v", failed.Exit)
	}
	log.waitExit(t, id)
	sibling := ptySpawn(t, c, "terminal", "emit")
	log.waitExit(t, sibling.ChildID)
}

func TestPTYProtocolValidationAndCapabilities(t *testing.T) {
	s := testService(t, Options{Endpoint: ptyEndpoint()})
	c := testClient(t, s)
	if !c.Supports("pty_spawn") || !c.Supports("resize") || c.Supports("coalesce") {
		t.Fatal("incorrect PTY capabilities")
	}
	core := testService(t, Options{})
	cc := testClient(t, core)
	code(t, cc.Resize(testContext(t), "absent", 1, 24, 80), "unsupported_feature")
	if cc.Supports("pty_spawn") || cc.Supports("resize") {
		t.Fatal("Core advertised PTY")
	}
	spec := ptySpec(t, "unused", "terminal", "emit")
	_, err := cc.Spawn(testContext(t), spec)
	code(t, err, "unsupported_feature")
	old := &Client{endpoint: ptyEndpoint()}
	_, err = old.Spawn(testContext(t), spec)
	code(t, err, "unsupported_feature")
	code(t, old.Resize(testContext(t), "unused", 1, 24, 80), "unsupported_feature")
	for _, mutate := range []func(*SpawnSpec){func(s *SpawnSpec) { s.Kind = "exec" }, func(s *SpawnSpec) { s.Mode = "pipe" }, func(s *SpawnSpec) { s.Rows = -1 }, func(s *SpawnSpec) { s.Cols = 32768 }, func(s *SpawnSpec) { s.Coalesce = true }, func(s *SpawnSpec) { s.Env = nil }} {
		badSpec := spec
		mutate(&badSpec)
		if _, _, _, err := normalizeSpecForKind(badSpec, holderPTY); err == nil {
			t.Fatal("invalid PTY accepted")
		}
		if err := c.call(testContext(t), request{Op: "spawn", Spec: &badSpec}, nil, true); err == nil {
			t.Fatal("server accepted invalid PTY")
		}
	}
	code(t, c.Resize(testContext(t), "unused", 1, 0, 80), "validation")
	code(t, c.call(testContext(t), request{Op: "unknown"}, nil, false), "unsupported_operation")
	// Endpoint/hello kind matching and bearer authentication precede mutations.
	for _, change := range []func(*Endpoint){func(e *Endpoint) { e.Kind = "core" }, func(e *Endpoint) { e.Token = strings.Repeat("a", 64) }} {
		e := s.Endpoint()
		change(&e)
		if wrong, err := Dial(testContext(t), e); err == nil {
			wrong.Close()
			t.Fatal("wrong kind/token authenticated")
		}
	}
	conn, err := net.Dial("tcp4", s.Endpoint().Address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(wstestutil.Deadline(t, 0))
	reader := bufio.NewReader(conn)
	var h hello
	if err = readFrame(reader, &h); err != nil {
		t.Fatal(err)
	}
	auth, _ := encodeFrame(request{Op: "auth", RequestID: 1, ProtocolVersion: 1, Authorization: "Bearer " + s.Endpoint().Token})
	if err = writeFull(conn, auth); err != nil {
		t.Fatal(err)
	}
	var rep reply
	if err = readFrame(reader, &rep); err != nil || !rep.OK {
		t.Fatal("auth", err)
	}
	if err = writeFull(conn, []byte("{\n")); err != nil {
		t.Fatal(err)
	}
	if err = readFrame(reader, &rep); err == nil {
		t.Fatal("malformed stream stayed open")
	}
}

func TestPTYUnackedBackpressureAndBoundedRetirement(t *testing.T) {
	for _, ack := range []bool{false, true} {
		t.Run(fmt.Sprint(ack), func(t *testing.T) {
			clock := newClock()
			p := newProcess()
			s := testService(t, Options{Endpoint: ptyEndpoint(), Clock: clock, IdleGrace: time.Minute, UnconsumedGrace: 24 * time.Hour, Limits: Limits{TerminalEntries: 1}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
			c := testClient(t, s)
			log := collect(t, c)
			ctx := testContext(t)
			id, err := c.Reserve(ctx)
			if err != nil {
				t.Fatal(err)
			}
			spec := ptySpec(t, id, "terminal", "emit")
			if _, err = c.Spawn(ctx, spec); err != nil {
				t.Fatal(err)
			}
			p.finish()
			log.waitExit(t, id)
			_, err = c.Reserve(ctx)
			code(t, err, "capacity")
			clock.Advance(time.Minute)
			if v, err := c.Status(ctx, id); err != nil || v.Acked || v.Exit == nil {
				t.Fatalf("retained=%+v %v", v, err)
			}
			if ack {
				if err = c.Ack(ctx, id); err != nil {
					t.Fatal(err)
				}
				clock.Advance(time.Minute)
			} else {
				clock.Advance(24*time.Hour - time.Minute)
			}
			wstestutil.WaitSignal(t, "bounded PTY retirement", s.Done())
		})
	}
}

func TestPTYSlowViewerCannotBlockSibling(t *testing.T) {
	p, q := newProcess(), newProcess()
	var count int
	s := testService(t, Options{Endpoint: ptyEndpoint(), Limits: Limits{OutputBytes: 128 << 10}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) {
		count++
		if count == 1 {
			return p, nil
		}
		return q, nil
	})})
	slow := testClient(t, s)
	fast := testClient(t, s)
	log := collect(t, fast)
	one := ptySpawn(t, slow, "terminal", "interactive")
	two := ptySpawn(t, fast, "terminal", "interactive")
	// Each synchronous pipe write is accepted by the permanent reader. Keep
	// retained records well above the 32-frame client Events buffer even if all
	// early records are evicted into a single gap before the writer wakes.
	chunk := bytes.Repeat([]byte("x"), 1024)
	for i := 0; i < 200; i++ {
		if _, err := p.outWriter.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.WaitSignal(t, "slow PTY client detached", slow.Done())
	code(t, slow.Err(), "slow_consumer")
	if _, err := q.outWriter.Write([]byte("sibling-prompt>")); err != nil {
		t.Fatal(err)
	}
	waitPTYText(t, log, two.ChildID, "sibling-prompt>")
	p.finish()
	q.finish()
	waitState(t, s, one.ChildID, "exited")
	log.waitExit(t, two.ChildID)
	var replayMu sync.Mutex
	var replayEvents []Event
	replay, err := Dial(testContext(t), s.Endpoint(), ClientOptions{OnEvent: func(e Event) {
		if e.ChildID != one.ChildID {
			return
		}
		replayMu.Lock()
		replayEvents = append(replayEvents, e)
		replayMu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { replay.Close() })
	if _, err := replay.Attach(testContext(t), one.ChildID, 1); err != nil {
		t.Fatal(err)
	}
	var events []Event
	wstestutil.Wait(t, "ordered replay exit event", func() (bool, string) {
		replayMu.Lock()
		defer replayMu.Unlock()
		for _, e := range replayEvents {
			if e.Op == "exit" {
				events = append([]Event(nil), replayEvents...)
				return true, ""
			}
		}
		return false, fmt.Sprintf("events=%d err=%v", len(replayEvents), replay.Err())
	})
	if len(events) == 0 || events[0].Op != "gap" {
		t.Fatalf("missing bounded replay gap: len=%d events=%+v", len(events), events)
	}
}

func cleanupPTY(t *testing.T, root string) {
	t.Helper()
	ctx := integrationContext(t)
	entries, err := Discover(ctx, DiscoveryOptions{CacheDir: root, Kind: "pty"})
	if err != nil {
		t.Error(err)
		return
	}
	for _, e := range entries {
		if !e.Authenticated {
			continue
		}
		c, err := Attach(ctx, e.Record)
		if err != nil {
			t.Error(err)
			continue
		}
		zero := int64(0)
		_, err = c.Shutdown(ctx, ShutdownOptions{GraceMS: &zero})
		c.Close()
		if err != nil {
			t.Error(err)
		}
	}
	dir, _ := discoveryDirForKind(root, holderPTY)
	for _, e := range entries {
		if !e.Authenticated {
			continue
		}
		lock, err := acquireLock(ctx, filepath.Join(dir, e.Record.Generation()+".owner.lock"), true, nil)
		if err != nil {
			t.Error(err)
		} else {
			lock.Close()
		}
	}
}

func TestPTYEnsureProcess(t *testing.T) {
	if os.Getenv("PTY_ENSURE_HELPER") != "1" {
		return
	}
	fmt.Fprintln(os.Stdout, "ready")
	var gate [1]byte
	if _, err := io.ReadFull(os.Stdin, gate[:]); err != nil {
		os.Exit(2)
	}
	c, err := EnsureHolder(integrationContext(t), EnsureOptions{Kind: "pty", CacheDir: os.Getenv("PTY_ENSURE_ROOT"), Executable: ExecutableIdentity{Path: os.Getenv("PTY_ENSURE_EXE"), Hash: os.Getenv("PTY_ENSURE_HASH")}})
	json.NewEncoder(os.Stdout).Encode(answerFor(c, err, 0))
	if c != nil {
		c.Close()
	}
	os.Exit(0)
}
func TestPTYEnsureRacesDiscoveryAndCoreSurvival(t *testing.T) {
	root := t.TempDir()
	identity := holderBinary(t)
	ctx := integrationContext(t)
	t.Cleanup(func() { cleanupCore(t, root); cleanupPTY(t, root) })
	var commands []*exec.Cmd
	var gates []io.WriteCloser
	var readers []*bufio.Reader
	exe, _ := os.Executable()
	for i := 0; i < 4; i++ {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPTYEnsureProcess$")
		cmd.Env = append(os.Environ(), "PTY_ENSURE_HELPER=1", "PTY_ENSURE_ROOT="+root, "PTY_ENSURE_EXE="+identity.Path, "PTY_ENSURE_HASH="+identity.Hash)
		gate, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		commands = append(commands, cmd)
		gates = append(gates, gate)
		readers = append(readers, bufio.NewReader(out))
		if ready, err := readers[i].ReadString('\n'); err != nil || ready != "ready\n" {
			t.Fatalf("launcher gate %q %v", ready, err)
		}
	}
	// All launchers reached the same barrier before any can contend for startup.
	for _, gate := range gates {
		gate.Write([]byte{1})
		gate.Close()
	}
	ids := make(map[string]bool)
	for i, cmd := range commands {
		var a ensureAnswer
		if err := json.NewDecoder(readers[i]).Decode(&a); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil || a.Error != "" {
			t.Fatalf("ensure=%+v %v", a, err)
		}
		ids[a.ID] = true
	}
	if len(ids) != 1 {
		t.Fatalf("multiple PTY services: %v", ids)
	}
	core, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: identity})
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	cl := collect(t, core)
	var coreChildren []Status
	for _, kind := range []string{"lead", "worker", "exec"} {
		id, err := core.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v, err := core.Spawn(ctx, nativeSpec(t, id, kind, "wait"))
		if err != nil {
			t.Fatal(err)
		}
		coreChildren = append(coreChildren, v)
		waitPTYText(t, cl, id, "ready")
	}
	entries, err := Discover(ctx, DiscoveryOptions{CacheDir: root})
	if err != nil || len(entries) != 1 || entries[0].Record.Kind != "core" {
		t.Fatalf("Core census crossed kinds: %+v %v", entries, err)
	}
	entries, err = Discover(ctx, DiscoveryOptions{CacheDir: root, Kind: "pty"})
	if err != nil || len(entries) != 1 || !entries[0].Authenticated {
		t.Fatalf("PTY census=%+v %v", entries, err)
	}
	ptyRecord := entries[0].Record
	pty, err := Attach(ctx, ptyRecord)
	if err != nil {
		t.Fatal(err)
	}
	collect(t, pty)
	id, err := pty.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	badSpec := ptySpec(t, id, "terminal", "emit")
	badSpec.Argv[0] = filepath.Join(root, "absent")
	if v, err := pty.Spawn(ctx, badSpec); err != nil || v.Exit == nil {
		t.Fatalf("failure=%+v %v", v, err)
	}
	// Kill only this test's PTY service. Every Core child remains usable.
	process, err := os.FindProcess(ptyRecord.PID)
	if err != nil {
		t.Fatal(err)
	}
	if err = process.Kill(); err != nil {
		t.Fatal(err)
	}
	process.Release()
	pty.Close()
	for _, v := range coreChildren {
		if got, err := core.Status(ctx, v.ChildID); err != nil || got.State != "running" || got.PID != v.PID {
			t.Fatalf("Core lost after PTY failure: %+v %v", got, err)
		}
		if _, err := core.Stdin(ctx, v.ChildID, v.AttachmentEpoch, []byte("still-alive\n"), false); err != nil {
			t.Fatal(err)
		}
	}
	// Unknown future records remain byte-identical; Core never scans the subtree.
	dir, _ := discoveryDirForKind(root, holderPTY)
	unknown := filepath.Join(dir, "future.json")
	raw := []byte(`{"schema":99,"kind":"future"}`)
	if err = os.WriteFile(unknown, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Discover(ctx, DiscoveryOptions{CacheDir: root, Kind: "pty"}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(unknown); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("unknown record modified")
	}
}

func TestPTYIdleSpawnAdmission(t *testing.T) {
	for _, spawnWins := range []bool{false, true} {
		t.Run(fmt.Sprint(spawnWins), func(t *testing.T) {
			clock := newClock()
			p := newProcess()
			entered, release := make(chan struct{}), make(chan struct{})
			var once, enteredOnce sync.Once
			s := testService(t, Options{Endpoint: ptyEndpoint(), Clock: clock, IdleGrace: time.Minute, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil }), Hooks: Hooks{BeforeIdleFence: func() { enteredOnce.Do(func() { close(entered) }); <-release }}})
			c := testClient(t, s)
			id, err := c.Reserve(testContext(t))
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() { clock.Advance(time.Minute); close(ended) }()
			t.Cleanup(func() { once.Do(func() { close(release) }); wstestutil.WaitSignal(t, "idle callback joined", ended) })
			wstestutil.WaitSignal(t, "idle before fence", entered)
			if spawnWins { // Reservation has not been expired by the blocked timer yet.
				// Advance invalidates this expired reservation; use a new one to exercise
				// atomic admission while the old retirement callback is suspended.
				id, err = c.Reserve(testContext(t))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = c.Spawn(testContext(t), ptySpec(t, id, "terminal", "emit")); err != nil {
					t.Fatal(err)
				}
			}
			once.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "idle decision", ended)
			if spawnWins {
				if s.State() != "accepting" {
					t.Fatal("idle fenced admitted PTY")
				}
				p.finish()
				waitState(t, s, id, "exited")
			} else {
				clock.Advance(time.Minute)
				wstestutil.WaitSignal(t, "empty service retired", s.Done())
				if _, err = c.Reserve(testContext(t)); err == nil {
					t.Fatal("admitted after retirement")
				}
			}
		})
	}
}

func TestPTYGenerationsAndNamespaceOwnership(t *testing.T) {
	root := t.TempDir()
	ctx := integrationContext(t)
	first := holderBinary(t)
	bin := filepath.Join(t.TempDir(), "ws-mcp-second")
	if runtimeWindows() {
		bin += ".exe"
	}
	args := []string{"build", "-ldflags=-X main.sourceCommit=pty-second-build", "-o", bin}
	if holderIntegrationRace {
		args = append(args, "-race")
	}
	args = append(args, "./cmd/ws-mcp")
	build := exec.CommandContext(integrationContext(t), "go", args...)
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("second executable: %v\n%s", err, out)
	}
	second, err := HashExecutable(bin, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.Hash == second.Hash {
		t.Fatal("distinct executable builds have identical hashes")
	}
	t.Logf("real executable generations: %s %s", first.Hash, second.Hash)
	t.Cleanup(func() { cleanupPTY(t, root) })
	c1, err := EnsureHolder(ctx, EnsureOptions{Kind: "pty", CacheDir: root, Executable: first})
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	l1 := collect(t, c1)
	one := ptySpawn(t, c1, "terminal", "interactive")
	waitPTYText(t, l1, one.ChildID, "prompt>")
	c2, err := EnsureHolder(ctx, EnsureOptions{Kind: "pty", CacheDir: root, Executable: second})
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	l2 := collect(t, c2)
	two := ptySpawn(t, c2, "pi-login", "emit")
	l2.waitExit(t, two.ChildID)
	if got, err := c1.Status(ctx, one.ChildID); err != nil || got.State != "running" || got.PID != one.PID {
		t.Fatalf("older child=%+v %v", got, err)
	}
	if _, err := c1.Stdin(ctx, one.ChildID, one.AttachmentEpoch, ptyLine("old-still-alive"), false); err != nil {
		t.Fatal(err)
	}
	waitPTYText(t, l1, one.ChildID, "ECHO[old-still-alive]")
	records, err := Discover(ctx, DiscoveryOptions{Kind: "pty", CacheDir: root})
	if err != nil || len(records) != 2 {
		t.Fatalf("coexisting records=%+v %v", records, err)
	}
	coreRecords, err := Discover(ctx, DiscoveryOptions{CacheDir: root})
	if err != nil || len(coreRecords) != 0 {
		t.Fatal("Core saw PTY subtree", err)
	}
	dir, _ := discoveryDirForKind(root, holderPTY)
	core := recordFixture(t)
	raw := mustJSON(t, core)
	path := filepath.Join(dir, core.Generation()+".json")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	records, err = Discover(ctx, DiscoveryOptions{Kind: "pty", CacheDir: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.Record.Kind == "core" && (r.Supported || r.Authenticated) {
			t.Fatal("PTY adopted a Core record")
		}
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("cross-kind record changed")
	}
	id := ExecutableIdentity{Hash: core.BinaryHash}
	if id.Generation() != core.Generation() || id.Generation("core") != core.Generation() {
		t.Fatal("Core generation bytes changed")
	}
}

func TestPTYNativeInterruptAndJoinedWorkers(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { cleanupPTY(t, root) })
	c, err := EnsureHolder(integrationContext(t), EnsureOptions{Kind: "pty", CacheDir: root, Executable: holderBinary(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	log := collect(t, c)
	v := ptySpawn(t, c, "terminal", "interrupt")
	waitPTYText(t, log, v.ChildID, "INT-ready")
	if err := c.Signal(nativeContext(t), v.ChildID, v.AttachmentEpoch, "INT"); err != nil {
		t.Fatal(err)
	}
	events := log.waitExit(t, v.ChildID)
	if !strings.Contains(ptyText(events), "INT-caught") {
		t.Fatalf("Ctrl+C was not delivered: %q", ptyText(events))
	}
	if err := c.Signal(nativeContext(t), v.ChildID, v.AttachmentEpoch, "INT"); err != nil {
		t.Fatalf("signal after exit must remain idempotent: %v", err)
	}
}
