package acpshard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type syncDiagBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncDiagBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncDiagBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type fakePipe struct {
	mu     sync.Mutex
	wake   chan struct{}
	buf    []byte
	eof    bool
	closed bool
}

func newFakePipe() *fakePipe {
	return &fakePipe{wake: make(chan struct{})}
}

func (p *fakePipe) broadcastLocked() {
	close(p.wake)
	p.wake = make(chan struct{})
}

func (p *fakePipe) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.eof || p.closed {
		return 0, io.ErrClosedPipe
	}
	if len(data) == 0 {
		return 0, nil
	}
	p.buf = append(p.buf, data...)
	p.broadcastLocked()
	return len(data), nil
}

func (p *fakePipe) closeWrite() {
	p.mu.Lock()
	if !p.eof {
		p.eof = true
		p.broadcastLocked()
	}
	p.mu.Unlock()
}

func (p *fakePipe) Close() error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.eof = true
		p.buf = nil
		p.broadcastLocked()
	}
	p.mu.Unlock()
	return nil
}

func (p *fakePipe) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		p.mu.Lock()
		closed := p.closed
		p.mu.Unlock()
		if closed {
			return 0, io.ErrClosedPipe
		}
		return 0, nil
	}
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return 0, io.ErrClosedPipe
		}
		if len(p.buf) > 0 {
			n := copy(dst, p.buf)
			if n == len(p.buf) {
				p.buf = p.buf[:0]
			} else {
				copy(p.buf, p.buf[n:])
				p.buf = p.buf[:len(p.buf)-n]
			}
			p.mu.Unlock()
			return n, nil
		}
		if p.eof {
			p.mu.Unlock()
			return 0, io.EOF
		}
		wake := p.wake
		p.mu.Unlock()
		<-wake
	}
}

type fakeHostStdin struct {
	mu          sync.Mutex
	partial     []byte
	lines       [][]byte
	wake        chan struct{}
	closedCh    chan struct{}
	closed      bool
	blocked     bool
	blockCh     chan struct{}
	inBlockWait int
	writeErr    error
	writeCalls  int
}

func newFakeHostStdin() *fakeHostStdin {
	return &fakeHostStdin{
		wake:     make(chan struct{}),
		closedCh: make(chan struct{}),
	}
}

func (s *fakeHostStdin) broadcastWakeLocked() {
	close(s.wake)
	s.wake = make(chan struct{})
}

func (s *fakeHostStdin) setBlocked(blocked bool) {
	s.mu.Lock()
	if blocked && !s.blocked {
		s.blocked = true
		s.blockCh = make(chan struct{})
	} else if !blocked && s.blocked {
		s.blocked = false
		if s.blockCh != nil {
			close(s.blockCh)
			s.blockCh = nil
		}
	}
	s.mu.Unlock()
}

func (s *fakeHostStdin) setWriteErr(err error) {
	s.mu.Lock()
	s.writeErr = err
	s.mu.Unlock()
}

func (s *fakeHostStdin) waitingInBlock() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inBlockWait > 0
}

func (s *fakeHostStdin) Write(p []byte) (int, error) {
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return 0, io.ErrClosedPipe
		}
		if s.writeErr != nil {
			err := s.writeErr
			s.mu.Unlock()
			return 0, err
		}
		if !s.blocked {
			s.writeCalls++
			s.partial = append(s.partial, p...)
			for {
				idx := bytes.IndexByte(s.partial, '\n')
				if idx < 0 {
					break
				}
				line := bytes.Clone(s.partial[:idx])
				s.partial = s.partial[idx+1:]
				s.lines = append(s.lines, line)
			}
			s.broadcastWakeLocked()
			s.mu.Unlock()
			return len(p), nil
		}
		blockCh := s.blockCh
		closedCh := s.closedCh
		s.inBlockWait++
		s.mu.Unlock()

		select {
		case <-blockCh:
		case <-closedCh:
		}

		s.mu.Lock()
		s.inBlockWait--
		s.mu.Unlock()
	}
}

func (s *fakeHostStdin) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.closedCh)
		if s.blockCh != nil {
			close(s.blockCh)
			s.blockCh = nil
		}
		s.blocked = false
		s.broadcastWakeLocked()
	}
	s.mu.Unlock()
	return nil
}

func (s *fakeHostStdin) readLine(t *testing.T) []byte {
	t.Helper()
	var line []byte
	var closed bool
	wstestutil.Wait(t, "host stdin line", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.lines) > 0 {
			line = s.lines[0]
			s.lines = s.lines[1:]
			return true, "ready"
		}
		if s.closed {
			closed = true
			return true, "closed"
		}
		return false, fmt.Sprintf("queued_lines=0 partial=%d", len(s.partial))
	})
	if closed && line == nil {
		t.Fatal("fakeHostStdin closed before expected line")
	}
	return line
}

type fakeNativeProcess struct {
	pid    int
	stdin  *fakeHostStdin
	stdout *fakePipe
	stderr *fakePipe

	mu         sync.Mutex
	signals    []string
	ignoreTERM bool
	closeErrs  []error
	closeCalls int
	closed     bool
	exited     bool
	exitStatus wsholdergo.ExitStatus
	waitCh     chan struct{}
	waitOnce   sync.Once
}

func newFakeNativeProcess(pid int) *fakeNativeProcess {
	return &fakeNativeProcess{
		pid:    pid,
		stdin:  newFakeHostStdin(),
		stdout: newFakePipe(),
		stderr: newFakePipe(),
		waitCh: make(chan struct{}),
	}
}

func (p *fakeNativeProcess) PID() int              { return p.pid }
func (p *fakeNativeProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *fakeNativeProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *fakeNativeProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *fakeNativeProcess) FinishOutput() {
	p.stdout.closeWrite()
	p.stderr.closeWrite()
}

func (p *fakeNativeProcess) Wait() wsholdergo.ExitStatus {
	<-p.waitCh
	p.mu.Lock()
	exit := p.exitStatus
	p.mu.Unlock()
	return exit
}

func (p *fakeNativeProcess) SignalTree(sig string) error {
	p.mu.Lock()
	p.signals = append(p.signals, sig)
	ignoreTERM := p.ignoreTERM
	p.mu.Unlock()
	if sig == "TERM" && ignoreTERM {
		return nil
	}
	p.finishWith(wsholdergo.ExitStatus{Code: -1, Signal: sig})
	return nil
}

func (p *fakeNativeProcess) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeCalls++
	if len(p.closeErrs) > 0 {
		err := p.closeErrs[0]
		p.closeErrs = p.closeErrs[1:]
		if err != nil {
			return err
		}
	}
	p.closed = true
	return nil
}

func (p *fakeNativeProcess) finishWith(exit wsholdergo.ExitStatus) {
	p.waitOnce.Do(func() {
		p.mu.Lock()
		p.exited = true
		p.exitStatus = exit
		p.mu.Unlock()
		_ = p.stdin.Close()
		p.FinishOutput()
		close(p.waitCh)
	})
}

func (p *fakeNativeProcess) sendStdoutLine(t testing.TB, raw []byte) {
	t.Helper()
	frame := append(bytes.Clone(raw), '\n')
	if _, err := p.stdout.Write(frame); err != nil {
		t.Fatalf("sendStdoutLine failed: %v", err)
	}
}

func (p *fakeNativeProcess) sendStderrLine(t testing.TB, line string) {
	t.Helper()
	if _, err := p.stderr.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("sendStderrLine failed: %v", err)
	}
}

func (p *fakeNativeProcess) recordedSignals() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.signals)
}

func (p *fakeNativeProcess) closeCallCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closeCalls
}

type fakeNativeStarter struct {
	mu         sync.Mutex
	nextPID    int
	specs      []wsholdergo.SpawnSpec
	procs      []*fakeNativeProcess
	startErr   error
	startGate  chan struct{}
	inStart    chan struct{}
	ignoreTERM bool
	closeErrs  []error
}

func newFakeNativeStarter(basePID int) *fakeNativeStarter {
	return &fakeNativeStarter{nextPID: basePID}
}

func (s *fakeNativeStarter) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
	s.mu.Lock()
	gate := s.startGate
	inStart := s.inStart
	s.mu.Unlock()
	if inStart != nil {
		select {
		case inStart <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.startErr != nil {
		err := s.startErr
		s.startErr = nil
		return nil, err
	}
	s.nextPID++
	p := newFakeNativeProcess(s.nextPID)
	p.ignoreTERM = s.ignoreTERM
	p.closeErrs = slices.Clone(s.closeErrs)
	s.specs = append(s.specs, spec)
	s.procs = append(s.procs, p)
	return p, nil
}

func (s *fakeNativeStarter) startCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.procs)
}

func (s *fakeNativeStarter) firstSpec() wsholdergo.SpawnSpec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.specs[0]
}

func (s *fakeNativeStarter) proc(i int) *fakeNativeProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procs[i]
}

type childLineEvent struct {
	line []byte
	eof  bool
	err  error
}

type childLineReader struct {
	ch   chan childLineEvent
	done chan struct{}
}

func newChildLineReader(t testing.TB, r io.ReadCloser) *childLineReader {
	t.Helper()
	lr := &childLineReader{
		ch:   make(chan childLineEvent, 64),
		done: make(chan struct{}),
	}
	go func() {
		defer close(lr.done)
		br := bufio.NewReaderSize(r, 64<<10)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				lr.ch <- childLineEvent{line: bytes.TrimRight(line, "\r\n")}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					lr.ch <- childLineEvent{eof: true}
				} else {
					lr.ch <- childLineEvent{err: err}
				}
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = r.Close()
		wstestutil.WaitSignal(t, "child line reader joined", lr.done)
	})
	return lr
}

func (lr *childLineReader) nextLine(t testing.TB) []byte {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case ev := <-lr.ch:
		if ev.eof || ev.err != nil {
			t.Fatalf("unexpected stdout end (eof=%v err=%v)", ev.eof, ev.err)
		}
		return ev.line
	case <-timer.C:
		t.Fatal("timed out waiting for child stdout line")
		return nil
	}
}

func (lr *childLineReader) expectEOF(t testing.TB) {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case ev := <-lr.ch:
		if !ev.eof {
			t.Fatalf("expected EOF, got line=%q err=%v", ev.line, ev.err)
		}
	case <-timer.C:
		t.Fatal("timed out waiting for child stdout EOF")
	}
}

func writeChildJSON(t *testing.T, vp wsholdergo.Process, msg any) {
	t.Helper()
	line := append(mustMarshalJSON(t, msg), '\n')
	if _, err := vp.Stdin().Write(line); err != nil {
		t.Fatalf("child stdin write failed: %v", err)
	}
}

func openHostVirtualSession(
	t *testing.T,
	host *Host,
	starter *fakeNativeStarter,
	childID, childCwd, initID, newID, sid string,
	needHostInit bool,
) (wsholdergo.Process, *childLineReader) {
	t.Helper()
	vp, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: childID,
		Kind:    "worker",
		Cwd:     childCwd,
		Argv:    []string{"agy", "acp"},
		Env:     []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("host.Start(%s) failed: %v", childID, err)
	}
	hp := starter.proc(0)
	lr := newChildLineReader(t, vp.Stdout())

	writeChildJSON(t, vp, map[string]any{
		"jsonrpc": "2.0",
		"id":      initID,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": 1},
	})
	if needHostInit {
		hostInit := mustUnmarshalMap(t, hp.stdin.readLine(t))
		if hostInit["method"] != "initialize" {
			t.Fatalf("expected initialize on host stdin, got %v", hostInit)
		}
		hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      hostInit["id"],
			"result":  map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"version": "1.5.30"}},
		}))
	}
	initReply := mustUnmarshalMap(t, lr.nextLine(t))
	if fmt.Sprint(initReply["id"]) != fmt.Sprint(initID) {
		t.Fatalf("%s initialize reply id = %v, want %v", childID, initReply["id"], initID)
	}

	writeChildJSON(t, vp, map[string]any{
		"jsonrpc": "2.0",
		"id":      newID,
		"method":  "session/new",
		"params":  map[string]any{"cwd": childCwd, "mcpServers": []any{}},
	})
	hostNew := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if hostNew["method"] != "session/new" {
		t.Fatalf("expected session/new on host stdin, got %v", hostNew)
	}
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      hostNew["id"],
		"result":  map[string]any{"sessionId": sid},
	}))
	newReply := mustUnmarshalMap(t, lr.nextLine(t))
	if fmt.Sprint(newReply["id"]) != fmt.Sprint(newID) {
		t.Fatalf("%s session/new reply id = %v, want %v", childID, newReply["id"], newID)
	}
	return vp, lr
}

func readAllWithDeadline(t testing.TB, r io.Reader) ([]byte, error) {
	t.Helper()
	type readRes struct {
		data []byte
		err  error
	}
	ch := make(chan readRes, 1)
	go func() {
		b, err := io.ReadAll(r)
		ch <- readRes{data: b, err: err}
	}()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.data, res.err
	case <-timer.C:
		t.Fatal("timed out waiting for ReadAll")
		return nil, nil
	}
}

func waitExitWithDeadline(t testing.TB, vp wsholdergo.Process) wsholdergo.ExitStatus {
	t.Helper()
	ch := make(chan wsholdergo.ExitStatus, 1)
	go func() {
		ch <- vp.Wait()
	}()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case st := <-ch:
		return st
	case <-timer.C:
		t.Fatal("timed out waiting for virtual Process.Wait()")
		return wsholdergo.ExitStatus{}
	}
}

func TestMuxHostParallelVirtualStdioAndInitReplay(t *testing.T) {
	starter := newFakeNativeStarter(5000)
	neutralDir := t.TempDir()
	diag := &syncDiagBuffer{}
	host := New(starter, neutralDir, diag).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	// Start c1 and c2 concurrently while native.Start is gated so Start coalesces to 1 OS process.
	starter.mu.Lock()
	starter.startGate = make(chan struct{})
	starter.inStart = make(chan struct{}, 2)
	starter.mu.Unlock()

	type startRes struct {
		vp  wsholdergo.Process
		err error
	}
	res1 := make(chan startRes, 1)
	res2 := make(chan startRes, 1)
	wt1 := t.TempDir()
	wt2 := t.TempDir()
	go func() {
		vp, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
			ChildID: "c1", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin"},
		})
		res1 <- startRes{vp, err}
	}()
	wstestutil.WaitSignal(t, "c1 entered native.Start", starter.inStart)
	go func() {
		vp, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
			ChildID: "c2", Kind: "worker", Cwd: wt2, Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin"},
		})
		res2 <- startRes{vp, err}
	}()
	wstestutil.Wait(t, "c2 queued behind startGate", func() (bool, string) {
		host.mu.Lock()
		defer host.mu.Unlock()
		return host.starting && host.startDone != nil, fmt.Sprintf("starting=%v", host.starting)
	})
	close(starter.startGate)

	r1 := <-res1
	r2 := <-res2
	if r1.err != nil || r2.err != nil {
		t.Fatalf("concurrent Start failed: r1=%v r2=%v", r1.err, r2.err)
	}
	if starter.startCount() != 1 {
		t.Fatalf("native.Start called %d times, want 1", starter.startCount())
	}
	hp := starter.proc(0)
	if r1.vp.PID() != hp.PID() || r2.vp.PID() != hp.PID() {
		t.Fatalf("shared PID mismatch: c1=%d c2=%d host=%d", r1.vp.PID(), r2.vp.PID(), hp.PID())
	}

	lr1 := newChildLineReader(t, r1.vp.Stdout())
	lr2 := newChildLineReader(t, r2.vp.Stdout())

	// Both send initialize with overlapping numeric id 1 -> host sees only ONE initialize.
	writeChildJSON(t, r1.vp, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}})
	hostInit := mustUnmarshalMap(t, hp.stdin.readLine(t))
	writeChildJSON(t, r2.vp, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}})
	// Barrier: ensure c2's initialize reached router before replying.
	wstestutil.Wait(t, "c2 initialize coalesced", func() (bool, string) {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.router.initWaiters) == 2, fmt.Sprintf("waiters=%d", len(host.router.initWaiters))
	})

	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      hostInit["id"],
		"result":  map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"version": "1.5.30"}},
	}))
	if m := mustUnmarshalMap(t, lr1.nextLine(t)); m["id"] != float64(1) {
		t.Fatalf("c1 init id = %v, want 1", m["id"])
	}
	if m := mustUnmarshalMap(t, lr2.nextLine(t)); m["id"] != float64(1) {
		t.Fatalf("c2 init id = %v, want 1", m["id"])
	}

	// Third child c3 starts after initialize is cached -> gets replay with zero host stdin write.
	vp3, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c3", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin"},
	})
	if err != nil {
		t.Fatalf("c3 Start failed: %v", err)
	}
	if vp3.PID() != hp.PID() {
		t.Fatalf("c3 PID = %d, want %d", vp3.PID(), hp.PID())
	}
	lr3 := newChildLineReader(t, vp3.Stdout())
	writeChildJSON(t, vp3, map[string]any{"jsonrpc": "2.0", "id": "init-c3", "method": "initialize"})
	if m := mustUnmarshalMap(t, lr3.nextLine(t)); m["id"] != "init-c3" {
		t.Fatalf("c3 cached init id = %v, want init-c3", m["id"])
	}

	// Open sessions for c1, c2, c3 concurrently with overlapping IDs (id: 10).
	for _, vp := range []wsholdergo.Process{r1.vp, r2.vp, vp3} {
		writeChildJSON(t, vp, map[string]any{"jsonrpc": "2.0", "id": 10, "method": "session/new", "params": map[string]any{"cwd": wt1}})
	}
	for i := 0; i < 3; i++ {
		msg := mustUnmarshalMap(t, hp.stdin.readLine(t))
		if msg["method"] != "session/new" {
			t.Fatalf("expected session/new, got %v", msg)
		}
		hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      msg["id"],
			"result":  map[string]any{"sessionId": fmt.Sprintf("sid-%d", i+1)},
		}))
	}
	sid1 := mustUnmarshalMap(t, lr1.nextLine(t))["result"].(map[string]any)["sessionId"].(string)
	sid2 := mustUnmarshalMap(t, lr2.nextLine(t))["result"].(map[string]any)["sessionId"].(string)
	sid3 := mustUnmarshalMap(t, lr3.nextLine(t))["result"].(map[string]any)["sessionId"].(string)

	// Parallel virtual stdio turns across all 3 children simultaneously.
	children := []struct {
		vp  wsholdergo.Process
		lr  *childLineReader
		sid string
		tag string
	}{
		{r1.vp, lr1, sid1, "turn-1"},
		{r2.vp, lr2, sid2, "turn-2"},
		{vp3, lr3, sid3, "turn-3"},
	}
	errCh := make(chan error, len(children))
	var hostDone sync.WaitGroup
	hostDone.Add(1)
	go func() {
		defer hostDone.Done()
		for i := 0; i < len(children); i++ {
			req := mustUnmarshalMap(t, hp.stdin.readLine(t))
			sid := req["params"].(map[string]any)["sessionId"].(string)
			hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params":  map[string]any{"sessionId": sid, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "text": "msg-" + sid}},
			}))
			hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
				"jsonrpc": "2.0",
				"id":      req["id"],
				"result":  map[string]any{"stopReason": "end_turn", "sessionId": sid},
			}))
		}
	}()

	for _, c := range children {
		c := c
		go func() {
			// Split writes across partial chunks to exercise line reassembly.
			payload := mustMarshalJSON(t, map[string]any{
				"jsonrpc": "2.0",
				"id":      20,
				"method":  "session/prompt",
				"params":  map[string]any{"sessionId": c.sid, "prompt": []any{map[string]any{"type": "text", "text": c.tag}}},
			})
			half := len(payload) / 2
			if _, err := c.vp.Stdin().Write(payload[:half]); err != nil {
				errCh <- err
				return
			}
			if _, err := c.vp.Stdin().Write(append(payload[half:], '\n')); err != nil {
				errCh <- err
				return
			}
			upd := mustUnmarshalMap(t, c.lr.nextLine(t))
			if upd["method"] != "session/update" || upd["params"].(map[string]any)["sessionId"] != c.sid {
				errCh <- fmt.Errorf("%s got wrong update: %v", c.sid, upd)
				return
			}
			rep := mustUnmarshalMap(t, c.lr.nextLine(t))
			if rep["id"] != float64(20) || rep["result"].(map[string]any)["sessionId"] != c.sid {
				errCh <- fmt.Errorf("%s got wrong reply: %v", c.sid, rep)
				return
			}
			errCh <- nil
		}()
	}
	for range children {
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
	}
	hostDone.Wait()

	// Clean EOF closes all 3 children with session/close and shared PID stays valid until last exit.
	for _, c := range children {
		if err := c.vp.Stdin().Close(); err != nil {
			t.Fatalf("close stdin(%s): %v", c.sid, err)
		}
		closeReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
		if closeReq["method"] != methodSessionClose || closeReq["params"].(map[string]any)["sessionId"] != c.sid {
			t.Fatalf("expected session/close for %s, got %v", c.sid, closeReq)
		}
		c.lr.expectEOF(t)
		if st := waitExitWithDeadline(t, c.vp); st.Code != 0 {
			t.Fatalf("%s exit status = %+v, want Code 0", c.sid, st)
		}
	}
	if err := host.CloseHost(); err != nil {
		t.Fatalf("CloseHost failed: %v", err)
	}
}

func TestMuxHostNeutralCwdAndWorktreeRemoval(t *testing.T) {
	starter := newFakeNativeStarter(6000)

	// Invalid neutralDir must be rejected cleanly on Start.
	for _, badDir := range []string{"", "relative/dir"} {
		badHost := New(starter, badDir, nil).(*Host)
		if _, err := badHost.Start(context.Background(), wsholdergo.SpawnSpec{
			ChildID: "c-bad", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{},
		}); err == nil {
			t.Fatalf("expected error for invalid neutralDir %q", badDir)
		}
	}

	neutralDir := t.TempDir()
	wt1 := t.TempDir()
	wt2 := t.TempDir()
	host := New(starter, neutralDir, nil).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	vp1, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c1", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c1 Start failed: %v", err)
	}
	hp := starter.proc(0)
	if got, want := starter.firstSpec().Cwd, filepath.Clean(neutralDir); got != want {
		t.Fatalf("physical host Cwd = %q, want neutralDir %q", got, want)
	}
	lr1 := newChildLineReader(t, vp1.Stdout())

	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	initReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": initReq["id"], "result": map[string]any{"protocolVersion": 1}}))
	_ = lr1.nextLine(t)

	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": wt1}})
	new1 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if new1["params"].(map[string]any)["cwd"] != wt1 {
		t.Fatalf("session/new params.cwd = %v, want %q", new1["params"], wt1)
	}
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": new1["id"], "result": map[string]any{"sessionId": "s1"}}))
	_ = lr1.nextLine(t)

	// Close c1 and remove its worktree directory; shared host and c2 must stay completely unaffected.
	_ = vp1.Stdin().Close()
	_ = hp.stdin.readLine(t) // session/close
	lr1.expectEOF(t)
	_ = waitExitWithDeadline(t, vp1)
	if err := os.RemoveAll(wt1); err != nil {
		t.Fatalf("RemoveAll(wt1) failed: %v", err)
	}

	vp2, lr2 := openHostVirtualSession(t, host, starter, "c2", wt2, "i2", "n2", "s2", false)
	writeChildJSON(t, vp2, map[string]any{"jsonrpc": "2.0", "id": "p2", "method": "session/prompt", "params": map[string]any{"sessionId": "s2", "prompt": []any{}}})
	p2 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": p2["id"], "result": map[string]any{"stopReason": "end_turn"}}))
	if rep := mustUnmarshalMap(t, lr2.nextLine(t)); rep["id"] != "p2" {
		t.Fatalf("c2 reply = %v, want id p2", rep)
	}
}

func TestMuxHostStderrAndEnvIsolation(t *testing.T) {
	starter := newFakeNativeStarter(6100)
	neutralDir := t.TempDir()
	diag := &syncDiagBuffer{}
	host := New(starter, neutralDir, diag).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	wt1 := t.TempDir()
	wt2 := t.TempDir()

	// c1 and c2 carry different PWD and WS_HOSTED_SESSION* keys, which must be scrubbed
	// so both share one physical process and never leak per-lead env to native.Start.
	vp1, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c1",
		Kind:    "worker",
		Cwd:     wt1,
		Argv:    []string{"agy", "acp"},
		Env: []string{
			"Z_KEY=val",
			"PWD=" + wt1,
			"WS_HOSTED_SESSION=1",
			"ws_hosted_session_key=secret-key-1",
			"WS_HOSTED_SESSION_ROW=row-1",
			"A_KEY=1",
		},
	})
	if err != nil {
		t.Fatalf("c1 Start failed: %v", err)
	}
	vp2, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c2",
		Kind:    "worker",
		Cwd:     wt2,
		Argv:    []string{"agy", "acp"},
		Env: []string{
			"A_KEY=1",
			"PWD=" + wt2,
			"WS_HOSTED_SESSION=1",
			"WS_HOSTED_SESSION_KEY=secret-key-2",
			"WS_HOSTED_SESSION_ROW=row-2",
			"Z_KEY=val",
		},
	})
	if err != nil {
		t.Fatalf("c2 Start with scrubbed per-session env failed: %v", err)
	}
	if starter.startCount() != 1 {
		t.Fatalf("expected 1 shared host process, got %d", starter.startCount())
	}
	hostEnv := starter.firstSpec().Env
	if !slices.Equal(hostEnv, []string{"A_KEY=1", "Z_KEY=val"}) {
		t.Fatalf("hostSpec.Env = %v, want scrubbed sorted [A_KEY=1 Z_KEY=val]", hostEnv)
	}

	// Mismatched non-scrubbed env, argv, or forbidden flags are rejected while siblings survive.
	rejectedSpecs := []wsholdergo.SpawnSpec{
		{ChildID: "c-env", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"A_KEY=2", "Z_KEY=val"}},
		{ChildID: "c-argv", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp", "--extra"}, Env: []string{"A_KEY=1", "Z_KEY=val"}},
		{ChildID: "c-pps", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp", "--process-per-session"}, Env: []string{"A_KEY=1"}},
		{ChildID: "c-http2", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"A_KEY=1", "GODEBUG=http2debug=2"}},
		{ChildID: "c-cap", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"A_KEY=1"}, HTTP2Capture: &wsholdergo.HTTP2Capture{}},
		{ChildID: "c-nilenv", Kind: "worker", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: nil},
		{ChildID: "c-pty", Kind: "worker", Mode: "pty", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"A_KEY=1"}},
		{ChildID: "c-exec", Kind: "exec", Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"A_KEY=1"}},
		{ChildID: "c-coal", Kind: "worker", Coalesce: true, Cwd: wt1, Argv: []string{"agy", "acp"}, Env: []string{"A_KEY=1"}},
	}
	for _, spec := range rejectedSpecs {
		if _, err := host.Start(context.Background(), spec); err == nil {
			t.Fatalf("expected Start(%s) to be rejected", spec.ChildID)
		}
	}

	// Shared stderr goes strictly to redacted shard diagnostics, never to virtual child Stderr.
	hp := starter.proc(0)
	hp.sendStderrLine(t, "warn Authorization: Bearer   secret-bearer-token")
	hp.sendStderrLine(t, "env WS_HOSTED_SESSION_KEY=secret-session-key")
	hp.sendStderrLine(t, "hdr X-WS-Token: secret-xws-token")

	wstestutil.Wait(t, "redacted stderr lines delivered to diagnostics", func() (bool, string) {
		s := diag.String()
		ok := strings.Contains(s, "hdr X-WS-Token: [REDACTED]")
		return ok, s
	})
	diagText := diag.String()
	for _, secret := range []string{"secret-bearer-token", "secret-session-key", "secret-xws-token"} {
		if strings.Contains(diagText, secret) {
			t.Fatalf("diagnostics leaked raw secret %q: %s", secret, diagText)
		}
	}
	if strings.Count(diagText, "[REDACTED]") != 3 {
		t.Fatalf("expected 3 redacted markers in diagnostics, got %q", diagText)
	}

	// Close c1 and c2 and verify their virtual Stderr streams yield 0 bytes + io.EOF.
	_ = vp1.Close()
	_ = vp2.Close()
	stderr1, err := readAllWithDeadline(t, vp1.Stderr())
	if err != nil || len(stderr1) != 0 {
		t.Fatalf("c1.Stderr = (%q, %v), want empty EOF", stderr1, err)
	}
	stderr2, err := readAllWithDeadline(t, vp2.Stderr())
	if err != nil || len(stderr2) != 0 {
		t.Fatalf("c2.Stderr = (%q, %v), want empty EOF", stderr2, err)
	}
}

func TestMuxHostProtocolGuardsPermissionOrderRingSkipAndLateNew(t *testing.T) {
	starter := newFakeNativeStarter(6200)
	host := New(starter, t.TempDir(), &syncDiagBuffer{}).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	vp1, lr1 := openHostVirtualSession(t, host, starter, "c1", t.TempDir(), "i1", "n1", "s1", true)
	hp := starter.proc(0)
	vp2, lr2 := openHostVirtualSession(t, host, starter, "c2", t.TempDir(), "i2", "n2", "s2", false)

	// Cross-sid spoof from c1 fails on Stdin.Write and never reaches host stdin.
	if _, err := vp1.Stdin().Write([]byte(`{"jsonrpc":"2.0","id":99,"method":"session/prompt","params":{"sessionId":"s2","prompt":[]}}` + "\n")); err == nil {
		t.Fatal("expected spoofed cross-sid write from c1 to return error")
	}
	writeChildJSON(t, vp2, map[string]any{"jsonrpc": "2.0", "id": "marker", "method": "session/prompt", "params": map[string]any{"sessionId": "s2", "prompt": []any{}}})
	markerReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if markerReq["params"].(map[string]any)["sessionId"] != "s2" {
		t.Fatalf("expected c2 marker prompt immediately with zero spoofed frames, got %v", markerReq)
	}
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": markerReq["id"], "result": map[string]any{"stopReason": "end_turn"}}))
	if rep := mustUnmarshalMap(t, lr2.nextLine(t)); rep["id"] != "marker" {
		t.Fatalf("c2 marker reply = %v", rep)
	}

	// Unsupported host method receives -32601 directly at host layer.
	hp.sendStdoutLine(t, []byte(`{"jsonrpc":"2.0","id":"srv-404","method":"fs/read_text_file","params":{"path":"x"}}`))
	unkReply := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if unkReply["id"] != "srv-404" || unkReply["error"].(map[string]any)["code"] != float64(jsonRPCMethodNotFoundCode) {
		t.Fatalf("unexpected -32601 reply: %v", unkReply)
	}

	// Raw RingSkip byte preservation across host -> virtual Stdout.
	rawThought := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"<raw>&thought"}}}}`
	hp.sendStdoutLine(t, []byte(rawThought))
	gotThought := lr1.nextLine(t)
	if !bytes.Equal(gotThought, []byte(rawThought)) {
		t.Fatalf("RingSkip bytes mutated:\n got: %s\nwant: %s", gotThought, rawThought)
	}
	if !regexp.MustCompile(testAgyRingSkipPattern).Match(gotThought) {
		t.Fatalf("RingSkip regex no longer matches virtual stdout line: %s", gotThought)
	}

	// Permission cancel order before session/close on child EOF.
	hp.sendStdoutLine(t, []byte(`{"jsonrpc":"2.0","id":"hp-1","method":"session/request_permission","params":{"sessionId":"s1"}}`))
	hp.sendStdoutLine(t, []byte(`{"jsonrpc":"2.0","id":"hp-2","method":"session/request_permission","params":{"sessionId":"s1"}}`))
	_ = lr1.nextLine(t)
	_ = lr1.nextLine(t)

	if err := vp1.Stdin().Close(); err != nil {
		t.Fatalf("vp1 Stdin.Close failed: %v", err)
	}
	c1 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	c2 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	c3 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if c1["id"] != "hp-1" || c2["id"] != "hp-2" || c3["method"] != methodSessionClose || c3["params"].(map[string]any)["sessionId"] != "s1" {
		t.Fatalf("unexpected EOF permission/close order: %v, %v, %v", c1, c2, c3)
	}
	lr1.expectEOF(t)
	if st := waitExitWithDeadline(t, vp1); st.Code != 0 {
		t.Fatalf("vp1 exit = %+v, want Code 0", st)
	}

	// Late session/new returning duplicate already-owned sessionId "s2" must NOT close sibling c2,
	// while late session/new returning unowned "s-orphan" MUST emit session/close.
	vp3, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c3", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c3 Start failed: %v", err)
	}
	lr3 := newChildLineReader(t, vp3.Stdout())
	writeChildJSON(t, vp3, map[string]any{"jsonrpc": "2.0", "id": "new3", "method": "session/new", "params": map[string]any{"cwd": "/w3"}})
	lateNewReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if err := vp3.SignalTree("TERM"); err != nil {
		t.Fatalf("vp3 TERM failed: %v", err)
	}
	lr3.expectEOF(t)
	_ = waitExitWithDeadline(t, vp3)

	// Host replies to c3's stopped session/new with sibling's "s2".
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      lateNewReq["id"],
		"result":  map[string]any{"sessionId": "s2"},
	}))
	// Sibling c2 sends a prompt and receives reply with ZERO intervening session/close on host stdin.
	writeChildJSON(t, vp2, map[string]any{"jsonrpc": "2.0", "id": "after-dup", "method": "session/prompt", "params": map[string]any{"sessionId": "s2", "prompt": []any{}}})
	afterDupReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if afterDupReq["method"] != "session/prompt" {
		t.Fatalf("expected c2 session/prompt without session/close, got %v", afterDupReq)
	}
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": afterDupReq["id"], "result": map[string]any{"stopReason": "end_turn"}}))
	if rep := mustUnmarshalMap(t, lr2.nextLine(t)); rep["id"] != "after-dup" {
		t.Fatalf("c2 after-dup reply = %v", rep)
	}

	// Late session/new returning unowned "s-orphan" after child stops emits session/close.
	vp4, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c4", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c4 Start failed: %v", err)
	}
	writeChildJSON(t, vp4, map[string]any{"jsonrpc": "2.0", "id": "new4", "method": "session/new", "params": map[string]any{"cwd": "/w4"}})
	orphanReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	_ = vp4.Close()
	_ = waitExitWithDeadline(t, vp4)
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      orphanReq["id"],
		"result":  map[string]any{"sessionId": "s-orphan"},
	}))
	orphanClose := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if orphanClose["method"] != methodSessionClose || orphanClose["params"].(map[string]any)["sessionId"] != "s-orphan" {
		t.Fatalf("expected session/close for s-orphan, got %v", orphanClose)
	}

	// session/resume round-trip on host.
	vp5, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c5", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c5 Start failed: %v", err)
	}
	lr5 := newChildLineReader(t, vp5.Stdout())
	writeChildJSON(t, vp5, map[string]any{"jsonrpc": "2.0", "id": "res5", "method": "session/resume", "params": map[string]any{"sessionId": "s-resumed"}})
	resReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      resReq["id"],
		"result":  map[string]any{"sessionId": "s-resumed"},
	}))
	if rep := mustUnmarshalMap(t, lr5.nextLine(t)); rep["id"] != "res5" {
		t.Fatalf("c5 resume reply = %v", rep)
	}
	writeChildJSON(t, vp5, map[string]any{"jsonrpc": "2.0", "id": "p5", "method": "session/prompt", "params": map[string]any{"sessionId": "s-resumed", "prompt": []any{}}})
	p5 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": p5["id"], "result": map[string]any{"stopReason": "end_turn"}}))
	if rep := mustUnmarshalMap(t, lr5.nextLine(t)); rep["id"] != "p5" {
		t.Fatalf("c5 prompt reply = %v", rep)
	}
}

func TestMuxHostSiblingSurvivalOnOutputOverflow(t *testing.T) {
	starter := newFakeNativeStarter(6300)
	host := New(starter, t.TempDir(), &syncDiagBuffer{}).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	vp1, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c1", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c1 Start failed: %v", err)
	}
	hp := starter.proc(0)
	lr1 := newChildLineReader(t, vp1.Stdout())
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "i1", "method": "initialize"})
	initReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": initReq["id"], "result": map[string]any{"protocolVersion": 1}}))
	_ = lr1.nextLine(t)
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "n1", "method": "session/new", "params": map[string]any{"cwd": "/w1"}})
	newReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": newReq["id"], "result": map[string]any{"sessionId": "s1"}}))
	_ = lr1.nextLine(t)

	vp2, lr2 := openHostVirtualSession(t, host, starter, "c2", t.TempDir(), "i2", "n2", "s2", false)

	// Stall c1's reader by spawning a child whose stdout we don't drain: start c3 without reading its stdout.
	vp3, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c3", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c3 Start failed: %v", err)
	}
	writeChildJSON(t, vp3, map[string]any{"jsonrpc": "2.0", "id": "i3", "method": "initialize"})
	// Read cached init from vp3 directly once, then stop reading vp3.Stdout() so its queue fills.
	buf := make([]byte, 4096)
	if _, err := vp3.Stdout().Read(buf); err != nil {
		t.Fatalf("c3 init read failed: %v", err)
	}
	writeChildJSON(t, vp3, map[string]any{"jsonrpc": "2.0", "id": "n3", "method": "session/new", "params": map[string]any{"cwd": "/w3"}})
	new3 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": new3["id"], "result": map[string]any{"sessionId": "s3"}}))

	// Push > defaultMaxChildStdoutLines (1024) notifications for s3 without reading vp3.Stdout().
	for i := 0; i < defaultMaxChildStdoutLines+5; i++ {
		hp.sendStdoutLine(t, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s3","update":{"sessionUpdate":"agent_message_chunk"}}}`))
	}

	st3 := waitExitWithDeadline(t, vp3)
	if st3.Reason != "output_overflow" {
		t.Fatalf("c3 exit = %+v, want output_overflow", st3)
	}
	close3 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	if close3["method"] != methodSessionClose || close3["params"].(map[string]any)["sessionId"] != "s3" {
		t.Fatalf("expected session/close for overflowed s3, got %v", close3)
	}

	// Siblings c1 and c2 survive and continue working normally.
	writeChildJSON(t, vp2, map[string]any{"jsonrpc": "2.0", "id": "ok-2", "method": "session/prompt", "params": map[string]any{"sessionId": "s2", "prompt": []any{}}})
	p2 := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": p2["id"], "result": map[string]any{"stopReason": "end_turn"}}))
	if rep := mustUnmarshalMap(t, lr2.nextLine(t)); rep["id"] != "ok-2" {
		t.Fatalf("c2 reply = %v, want id ok-2", rep)
	}
	_ = vp1.Close()
	_ = waitExitWithDeadline(t, vp1)
}

func TestMuxHostCrashReleaseAndImmediateDrain(t *testing.T) {
	starter := newFakeNativeStarter(6400)
	host := New(starter, t.TempDir(), &syncDiagBuffer{}).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	var (
		mu     sync.Mutex
		events []string
	)
	record := func(ev string) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}
	drainCh := make(chan struct{})
	host.SetDrain(func() {
		record("drain")
		close(drainCh)
	})

	vp1, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c1", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c1 Start failed: %v", err)
	}
	hp := starter.proc(0)
	lr1 := newChildLineReader(t, vp1.Stdout())
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "i1", "method": "initialize"})
	initReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": initReq["id"], "result": map[string]any{"protocolVersion": 1}}))
	_ = lr1.nextLine(t)

	vp2, lr2 := openHostVirtualSession(t, host, starter, "c2", t.TempDir(), "i2", "n2", "s2", false)

	wait1 := make(chan wsholdergo.ExitStatus, 1)
	wait2 := make(chan wsholdergo.ExitStatus, 1)
	go func() {
		st := vp1.Wait()
		record("wait:c1")
		wait1 <- st
	}()
	go func() {
		st := vp2.Wait()
		record("wait:c2")
		wait2 <- st
	}()

	// Simulate unexpected physical host crash.
	hp.finishWith(wsholdergo.ExitStatus{Code: 137, Signal: "KILL", Reason: "crashed"})

	wstestutil.WaitSignal(t, "drain callback on host crash", drainCh)
	lr1.expectEOF(t)
	lr2.expectEOF(t)

	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	var st1, st2 wsholdergo.ExitStatus
	select {
	case st1 = <-wait1:
	case <-timer.C:
		t.Fatal("timed out waiting for c1 exit after crash")
	}
	select {
	case st2 = <-wait2:
	case <-timer.C:
		t.Fatal("timed out waiting for c2 exit after crash")
	}
	if st1.Code != 137 || st1.Reason != "crashed" || st2.Code != 137 || st2.Reason != "crashed" {
		t.Fatalf("unexpected crash exit statuses: c1=%+v c2=%+v", st1, st2)
	}

	mu.Lock()
	firstEvent := ""
	if len(events) > 0 {
		firstEvent = events[0]
	}
	mu.Unlock()
	if firstEvent != "drain" {
		t.Fatalf("expected drain before child wait exits, got order %v", events)
	}

	// Post-crash Start and Stdin.Write must fail closed immediately.
	if _, err := vp1.Stdin().Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("post-crash write err = %v, want io.ErrClosedPipe", err)
	}
	if _, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c3", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin"},
	}); err == nil {
		t.Fatal("expected Start after host crash to fail")
	}
	if err := host.CloseHost(); err != nil {
		t.Fatalf("CloseHost after crash failed: %v", err)
	}
}

func TestMuxHostCleanupAndRetry(t *testing.T) {
	t.Run("close_unstarted_and_retry_proc_close_error", func(t *testing.T) {
		starter := newFakeNativeStarter(6500)
		errRetry := errors.New("busy descriptor")
		starter.closeErrs = []error{errRetry, errRetry}

		var drainCalls atomic.Int32
		host := New(starter, t.TempDir(), nil).(*Host)
		host.SetDrain(func() { drainCalls.Add(1) })

		// Unstarted CloseHost is a clean no-op.
		unstarted := New(newFakeNativeStarter(6510), t.TempDir(), nil).(*Host)
		if err := unstarted.CloseHost(); err != nil {
			t.Fatalf("CloseHost on unstarted host failed: %v", err)
		}

		vp, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
			ChildID: "c1", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin"},
		})
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		hp := starter.proc(0)

		// First two CloseHost calls fail in proc.Close() and preserve retryability.
		if err := host.CloseHost(); !errors.Is(err, errRetry) {
			t.Fatalf("first CloseHost err = %v, want %v", err, errRetry)
		}
		if err := host.CloseHost(); !errors.Is(err, errRetry) {
			t.Fatalf("second CloseHost err = %v, want %v", err, errRetry)
		}
		// Third succeeds, fourth is an idempotent no-op.
		if err := host.CloseHost(); err != nil {
			t.Fatalf("third CloseHost failed: %v", err)
		}
		if err := host.CloseHost(); err != nil {
			t.Fatalf("fourth CloseHost failed: %v", err)
		}
		if hp.closeCallCount() != 3 {
			t.Fatalf("proc.Close called %d times, want 3", hp.closeCallCount())
		}
		if drainCalls.Load() != 0 {
			t.Fatalf("clean CloseHost must not trigger crash drain, got %d", drainCalls.Load())
		}
		_ = waitExitWithDeadline(t, vp)
	})

	t.Run("close_during_inflight_start_aborts_and_cleans_up", func(t *testing.T) {
		starter := newFakeNativeStarter(6600)
		starter.startGate = make(chan struct{})
		starter.inStart = make(chan struct{}, 1)
		host := New(starter, t.TempDir(), nil).(*Host)

		startErrCh := make(chan error, 1)
		go func() {
			_, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
				ChildID: "c1", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin"},
			})
			startErrCh <- err
		}()
		wstestutil.WaitSignal(t, "entered native.Start", starter.inStart)

		closeDone := make(chan error, 1)
		go func() {
			closeDone <- host.CloseHost()
		}()
		wstestutil.Wait(t, "CloseHost marked host closed while waiting for Start", func() (bool, string) {
			host.mu.Lock()
			defer host.mu.Unlock()
			return host.closed, fmt.Sprintf("closed=%v", host.closed)
		})

		close(starter.startGate)
		if err := <-startErrCh; err == nil {
			t.Fatal("expected Start during CloseHost to fail")
		}
		if err := <-closeDone; err != nil {
			t.Fatalf("CloseHost failed: %v", err)
		}
		hp := starter.proc(0)
		if hp.closeCallCount() != 1 || !slices.Contains(hp.recordedSignals(), "KILL") {
			t.Fatalf("aborted host process was not killed/closed cleanly: closeCalls=%d signals=%v", hp.closeCallCount(), hp.recordedSignals())
		}
	})
}

func TestMuxHostExactMaxChildLineBytesDoesNotHang(t *testing.T) {
	starter := newFakeNativeStarter(6700)
	host := New(starter, t.TempDir(), &syncDiagBuffer{}).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	vp1, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c1", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c1 Start failed: %v", err)
	}
	hp := starter.proc(0)
	lr1 := newChildLineReader(t, vp1.Stdout())
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "i1", "method": "initialize"})
	initReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": initReq["id"], "result": map[string]any{"protocolVersion": 1}}))
	_ = lr1.nextLine(t)
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "n1", "method": "session/new", "params": map[string]any{"cwd": "/w1"}})
	newReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": newReq["id"], "result": map[string]any{"sessionId": "s1"}}))
	_ = lr1.nextLine(t)

	// Notification of exact defaultMaxChildLineBytes (4 MiB - 1) fits defaultMaxHostStdinBytes with '\n'.
	notifPrefix := `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1","pad":"`
	notifSuffix := `"}}`
	notifPadLen := defaultMaxChildLineBytes - len(notifPrefix) - len(notifSuffix)
	exactNotif := notifPrefix + strings.Repeat("a", notifPadLen) + notifSuffix
	if len(exactNotif) != defaultMaxChildLineBytes {
		t.Fatalf("exactNotif len = %d, want %d", len(exactNotif), defaultMaxChildLineBytes)
	}
	if _, err := vp1.Stdin().Write([]byte(exactNotif + "\n")); err != nil {
		t.Fatalf("exact MaxChildLineBytes notification failed: %v", err)
	}
	gotNotif := hp.stdin.readLine(t)
	if len(gotNotif) != defaultMaxChildLineBytes || string(gotNotif) != exactNotif {
		t.Fatalf("host received notification len=%d, want %d", len(gotNotif), defaultMaxChildLineBytes)
	}

	// Request of exact defaultMaxChildLineBytes with short id:1 would exceed defaultMaxHostStdinBytes
	// once rewritten to "mux-N". Must fail immediately with errInputLineTooLarge without hanging.
	reqPrefix := `{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s1","pad":"`
	reqSuffix := `"}}`
	reqPadLen := defaultMaxChildLineBytes - len(reqPrefix) - len(reqSuffix)
	exactReq := reqPrefix + strings.Repeat("b", reqPadLen) + reqSuffix
	if len(exactReq) != defaultMaxChildLineBytes {
		t.Fatalf("exactReq len = %d, want %d", len(exactReq), defaultMaxChildLineBytes)
	}

	writeDone := make(chan error, 1)
	go func() {
		_, err := vp1.Stdin().Write([]byte(exactReq + "\n"))
		writeDone <- err
	}()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case err := <-writeDone:
		if !errors.Is(err, errInputLineTooLarge) {
			t.Fatalf("exact MaxChildLineBytes request err = %v, want errInputLineTooLarge", err)
		}
	case <-timer.C:
		t.Fatal("exact MaxChildLineBytes input hung instead of returning errInputLineTooLarge")
	}

	// Session stays healthy and processes subsequent normal requests.
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "after-max", "method": "session/prompt", "params": map[string]any{"sessionId": "s1", "prompt": []any{}}})
	p := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": p["id"], "result": map[string]any{"stopReason": "end_turn"}}))
	if rep := mustUnmarshalMap(t, lr1.nextLine(t)); rep["id"] != "after-max" {
		t.Fatalf("post-max reply = %v, want id after-max", rep)
	}
}

func TestMuxHostQueueOverflowUnderBlockedPhysicalPipe(t *testing.T) {
	starter := newFakeNativeStarter(6800)
	diag := &syncDiagBuffer{}
	host := New(starter, t.TempDir(), diag).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	drainCh := make(chan struct{})
	host.SetDrain(func() { close(drainCh) })

	vp1, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c1", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c1 Start failed: %v", err)
	}
	hp := starter.proc(0)
	lr1 := newChildLineReader(t, vp1.Stdout())
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "i1", "method": "initialize"})
	initReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": initReq["id"], "result": map[string]any{"protocolVersion": 1}}))
	_ = lr1.nextLine(t)
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "n1", "method": "session/new", "params": map[string]any{"cwd": "/w1"}})
	newReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": newReq["id"], "result": map[string]any{"sessionId": "s1"}}))
	_ = lr1.nextLine(t)

	vp2, lr2 := openHostVirtualSession(t, host, starter, "c2", t.TempDir(), "i2", "n2", "s2", false)

	// Block the physical host stdin pipe so runStdinWriter stalls inside Write.
	hp.stdin.setBlocked(true)
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": "s1"}})
	wstestutil.Wait(t, "runStdinWriter blocked in physical pipe", func() (bool, string) {
		return hp.stdin.waitingInBlock(), "not yet blocked"
	})

	// Fill host stdinQueue up to defaultMaxHostStdinLines (1024).
	notif := []byte(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}` + "\n")
	for i := 0; i < defaultMaxHostStdinLines; i++ {
		if _, err := vp1.Stdin().Write(notif); err != nil {
			t.Fatalf("fill queue #%d failed: %v", i, err)
		}
	}
	wstestutil.Wait(t, "host stdin queue reached defaultMaxHostStdinLines", func() (bool, string) {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.stdinQueue) == defaultMaxHostStdinLines, fmt.Sprintf("len=%d", len(host.stdinQueue))
	})

	// Next write from c1 blocks on backpressure.
	waitEntered := make(chan struct{})
	var waitOnce sync.Once
	host.mu.Lock()
	host.onStdinWait = func() { waitOnce.Do(func() { close(waitEntered) }) }
	host.mu.Unlock()
	blockedWriteErr := make(chan error, 1)
	go func() {
		_, err := vp1.Stdin().Write(notif)
		blockedWriteErr <- err
	}()
	wstestutil.WaitSignal(t, "c1 blocked waiting for stdinSpace", waitEntered)

	// Closing sibling vp2 stdin emits a critical session/close route while queue is full,
	// triggering failLocked("host_stdin_overflow"), drain, host TERM, and releasing c1 & c2.
	if err := vp2.Stdin().Close(); err != nil {
		t.Fatalf("vp2.Stdin.Close failed: %v", err)
	}

	wstestutil.WaitSignal(t, "drain triggered on host stdin queue overflow", drainCh)
	lr1.expectEOF(t)
	lr2.expectEOF(t)

	wstestutil.Wait(t, "blocked write released by overflow", func() (bool, string) {
		select {
		case err := <-blockedWriteErr:
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("blocked write err = %v, want io.ErrClosedPipe", err)
			}
			return true, "released"
		default:
			return false, "write pending"
		}
	})

	st1 := waitExitWithDeadline(t, vp1)
	st2 := waitExitWithDeadline(t, vp2)
	if st1.Reason != "host_stdin_overflow" {
		t.Fatalf("vp1 exit = %+v, want host_stdin_overflow", st1)
	}
	if st2.Code != 0 {
		// vp2.Close stopped vp2 before hostFailed completed; it still exited cleanly without hanging.
		t.Logf("vp2 exit status: %+v", st2)
	}
	if !strings.Contains(diag.String(), "host stdin queue overflowed on critical route") {
		t.Fatalf("expected overflow diagnostic, got %q", diag.String())
	}
}

func TestMuxHostPhysicalWriteErrorReleasesActiveSessions(t *testing.T) {
	starter := newFakeNativeStarter(6900)
	diag := &syncDiagBuffer{}
	host := New(starter, t.TempDir(), diag).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	drainCh := make(chan struct{})
	host.SetDrain(func() { close(drainCh) })

	vp1, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c1", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin", "AGY_TEST=1"},
	})
	if err != nil {
		t.Fatalf("c1 Start failed: %v", err)
	}
	hp := starter.proc(0)
	lr1 := newChildLineReader(t, vp1.Stdout())
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "i1", "method": "initialize"})
	initReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": initReq["id"], "result": map[string]any{"protocolVersion": 1}}))
	_ = lr1.nextLine(t)
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "n1", "method": "session/new", "params": map[string]any{"cwd": "/w1"}})
	newReq := mustUnmarshalMap(t, hp.stdin.readLine(t))
	hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": newReq["id"], "result": map[string]any{"sessionId": "s1"}}))
	_ = lr1.nextLine(t)

	vp2, lr2 := openHostVirtualSession(t, host, starter, "c2", t.TempDir(), "i2", "n2", "s2", false)

	// Inject a physical pipe write failure.
	hp.stdin.setWriteErr(errors.New("broken physical pipe"))
	writeChildJSON(t, vp1, map[string]any{"jsonrpc": "2.0", "id": "p1", "method": "session/prompt", "params": map[string]any{"sessionId": "s1", "prompt": []any{}}})

	wstestutil.WaitSignal(t, "drain triggered on physical write error", drainCh)
	lr1.expectEOF(t)
	lr2.expectEOF(t)

	st1 := waitExitWithDeadline(t, vp1)
	st2 := waitExitWithDeadline(t, vp2)
	if st1.Reason != "host_stdin_failed" || st2.Reason != "host_stdin_failed" {
		t.Fatalf("expected host_stdin_failed on active sessions, got c1=%+v c2=%+v", st1, st2)
	}
	if !strings.Contains(diag.String(), "physical host stdin write failed") {
		t.Fatalf("expected physical write failure diagnostic, got %q", diag.String())
	}
	if !slices.Contains(hp.recordedSignals(), "TERM") {
		t.Fatalf("expected physical process to receive TERM, got signals=%v", hp.recordedSignals())
	}
	if _, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "c3", Kind: "worker", Cwd: t.TempDir(), Argv: []string{"agy", "acp"}, Env: []string{"PATH=/bin"},
	}); err == nil {
		t.Fatal("expected Start after physical write error to fail")
	}
}

type chunkedReader struct {
	data  []byte
	chunk int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := len(r.data)
	if r.chunk > 0 && n > r.chunk {
		n = r.chunk
	}
	if n > len(p) {
		n = len(p)
	}
	copy(p[:n], r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func TestReadBoundedLinesBufferReleaseAndSemantics(t *testing.T) {
	t.Run("reset_accum_threshold", func(t *testing.T) {
		if got := resetLineAccum(nil); got != nil {
			t.Fatalf("resetLineAccum(nil) = %v, want nil", got)
		}
		small := make([]byte, 128, defaultReadLineBufBytes)
		gotSmall := resetLineAccum(small)
		if len(gotSmall) != 0 || cap(gotSmall) != defaultReadLineBufBytes {
			t.Fatalf("resetLineAccum(small) len=%d cap=%d, want len=0 cap=%d", len(gotSmall), cap(gotSmall), defaultReadLineBufBytes)
		}
		large := make([]byte, 128, defaultReadLineBufBytes+1)
		gotLarge := resetLineAccum(large)
		if gotLarge != nil || cap(gotLarge) != 0 {
			t.Fatalf("resetLineAccum(large) = (len=%d cap=%d), want nil", len(gotLarge), cap(gotLarge))
		}
	})

	t.Run("fragmented_large_oversize_discard_and_small_lines", func(t *testing.T) {
		const maxLine = 256 << 10
		largeLine := strings.Repeat("L", (192<<10)+17)
		oversizeLine := strings.Repeat("O", (300<<10)+11)

		var input bytes.Buffer
		input.WriteString("small-before\r\n")
		input.WriteString(largeLine)
		input.WriteString("\r\n")
		input.WriteString(oversizeLine)
		input.WriteByte('\n')
		input.WriteString("small-after-1\r\n")
		input.WriteString("small-after-2\n")
		input.WriteString("eof-tail\r")

		var lines []string
		oversizes := 0
		readBoundedLines(
			&chunkedReader{data: input.Bytes(), chunk: 20 << 10},
			maxLine,
			func(line []byte) { lines = append(lines, string(line)) },
			func() { oversizes++ },
		)

		if oversizes != 1 {
			t.Fatalf("oversizes = %d, want 1", oversizes)
		}
		want := []string{"small-before", largeLine, "small-after-1", "small-after-2", "eof-tail"}
		if !slices.Equal(lines, want) {
			t.Fatalf("lines count=%d (want %d); mismatch at content", len(lines), len(want))
		}
	})

	t.Run("oversize_final_fragment_and_eof_discard", func(t *testing.T) {
		const maxLine = 70 << 10
		var input bytes.Buffer
		input.WriteString(strings.Repeat("A", 72<<10))
		input.WriteByte('\n')
		input.WriteString("ok-crlf\r\n")
		input.WriteString(strings.Repeat("B", 80<<10))

		var lines []string
		oversizes := 0
		readBoundedLines(
			&chunkedReader{data: input.Bytes(), chunk: 16 << 10},
			maxLine,
			func(line []byte) { lines = append(lines, string(line)) },
			func() { oversizes++ },
		)

		if oversizes != 2 {
			t.Fatalf("oversizes = %d, want 2", oversizes)
		}
		if want := []string{"ok-crlf"}; !slices.Equal(lines, want) {
			t.Fatalf("lines = %v, want %v", lines, want)
		}
	})
}

// TestMuxAliasHostPhysicalWireFirstReusedAndFallback observes the alias on
// the physical host stdin wire for both Host.Start seeding paths: the
// first (process-starting) child and later children reusing the running
// host. The same reply_id under a recycled ChildID keeps the exact pinned
// alias; a distinct reply_id differs; missing, malformed and empty
// reply_id values fall back per ChildID with distinct pinned aliases and
// never the literal "ws".
func TestMuxAliasHostPhysicalWireFirstReusedAndFallback(t *testing.T) {
	starter := newFakeNativeStarter(6000)
	neutralDir := t.TempDir()
	diag := &syncDiagBuffer{}
	host := New(starter, neutralDir, diag).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	startChild := func(childID string, session json.RawMessage) (wsholdergo.Process, *childLineReader) {
		t.Helper()
		vp, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
			ChildID: childID,
			Kind:    "worker",
			Cwd:     t.TempDir(),
			Argv:    []string{"agy", "acp"},
			Env:     []string{"PATH=/bin", "AGY_TEST=1"},
			Session: session,
		})
		if err != nil {
			t.Fatalf("host.Start(%s): %v", childID, err)
		}
		return vp, newChildLineReader(t, vp.Stdout())
	}

	doInit := func(vp wsholdergo.Process, lr *childLineReader, id string, physical bool) {
		t.Helper()
		hp := starter.proc(0)
		writeChildJSON(t, vp, map[string]any{
			"jsonrpc": "2.0", "id": id, "method": "initialize",
			"params": map[string]any{"protocolVersion": 1},
		})
		if physical {
			hostInit := mustUnmarshalMap(t, hp.stdin.readLine(t))
			if hostInit["method"] != "initialize" {
				t.Fatalf("expected initialize on host stdin, got %v", hostInit)
			}
			hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
				"jsonrpc": "2.0", "id": hostInit["id"],
				"result": map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"version": "1.5.30"}},
			}))
		}
		reply := mustUnmarshalMap(t, lr.nextLine(t))
		if fmt.Sprint(reply["id"]) != id {
			t.Fatalf("initialize reply id = %v, want %v", reply["id"], id)
		}
	}

	// doSession sends one session/new or session/resume wire request,
	// asserts the exact mcpServers names on the physical host wire, then
	// answers it and checks the child reply.
	doSession := func(vp wsholdergo.Process, lr *childLineReader, id, method, sid string, wire string, wantNames []string) []byte {
		t.Helper()
		hp := starter.proc(0)
		if _, err := vp.Stdin().Write(append([]byte(wire), '\n')); err != nil {
			t.Fatalf("%s write: %v", method, err)
		}
		line := hp.stdin.readLine(t)
		msg := mustUnmarshalMap(t, line)
		if msg["method"] != method {
			t.Fatalf("expected %s on host stdin, got %v", method, msg)
		}
		assertMCPServerNames(t, line, wantNames)
		hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0", "id": msg["id"],
			"result": map[string]any{"sessionId": sid},
		}))
		reply := mustUnmarshalMap(t, lr.nextLine(t))
		if fmt.Sprint(reply["id"]) != id {
			t.Fatalf("%s reply id = %v, want %v", method, reply["id"], id)
		}
		return line
	}

	pinSession := json.RawMessage(`{"reply_id":"reply-6574-pin","extra":1}`)

	// First child starts the physical host; its wire carries the pinned alias.
	vpFirst, lrFirst := startChild("child-first", pinSession)
	doInit(vpFirst, lrFirst, "i-first", true)
	line := doSession(vpFirst, lrFirst, "n-first", "session/new", "s-first",
		`{"jsonrpc":"2.0","id":"n-first","method":"session/new","params":{"cwd":"/w","mcpServers":[{"name":"ws","url":"http://127.0.0.1/mcp","timeoutMs":9007199254740993,"env":{"K":"v"}},{"name":"user-mcp"},{"name":"ws_deadbeef"}]}}`,
		[]string{testAliasReplyPin, "user-mcp", "ws_deadbeef"})
	if !bytes.Contains(line, []byte("9007199254740993")) {
		t.Fatalf("first-start wire lost numeric precision: %s", line)
	}

	// Recycled incarnation (new ChildID, same reply_id) reuses the running
	// host and must keep the identical alias on the physical wire.
	vpRecycled, lrRecycled := startChild("child-recycled", pinSession)
	doInit(vpRecycled, lrRecycled, "i-recycled", false)
	doSession(vpRecycled, lrRecycled, "n-recycled", "session/new", "s-recycled",
		`{"jsonrpc":"2.0","id":"n-recycled","method":"session/new","params":{"cwd":"/w","mcpServers":[{"name":"ws"}]}}`,
		[]string{testAliasReplyPin})

	// Distinct reply_id on a reused-host child, via session/resume.
	vpAlpha, lrAlpha := startChild("child-alpha", json.RawMessage(`{"reply_id":"reply-alpha"}`))
	doInit(vpAlpha, lrAlpha, "i-alpha", false)
	doSession(vpAlpha, lrAlpha, "r-alpha", "session/resume", "s-alpha",
		`{"jsonrpc":"2.0","id":"r-alpha","method":"session/resume","params":{"sessionId":"s-alpha","cwd":"/w","mcpServers":[{"name":"ws"},{"name":"user-mcp"}]}}`,
		[]string{testAliasReplyAlpha, "user-mcp"})

	// Fallbacks: missing, malformed and empty reply_id each derive a
	// distinct per-ChildID alias (independently pinned hex), never "ws".
	fallbacks := []struct {
		child   string
		want    string
		id, sid string
		session json.RawMessage
	}{
		{"child-fallback-a", "ws_a8102b3f", "n-fb-a", "s-fb-a", nil},
		{"child-fallback-malformed", "ws_2159563e", "n-fb-m", "s-fb-m", json.RawMessage(`{not-json`)},
		{"child-fallback-empty", "ws_6eb4c128", "n-fb-e", "s-fb-e", json.RawMessage(`{"reply_id":""}`)},
	}
	for _, tc := range fallbacks {
		vp, lr := startChild(tc.child, tc.session)
		doInit(vp, lr, "i-"+tc.child, false)
		wire := fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"session/new","params":{"cwd":"/w","mcpServers":[{"name":"ws"}]}}`, tc.id)
		doSession(vp, lr, tc.id, "session/new", tc.sid, wire, []string{tc.want})
	}

	if got := starter.startCount(); got != 1 {
		t.Fatalf("native.Start called %d times, want 1 shared physical host", got)
	}
}

// TestMuxAliasReusedHostResumeKeepsSameAlias pins the reused-host
// resume path: a recycled incarnation (new ChildID, same reply_id) that
// resumes on the still-running physical host sends the identical
// single-hash alias on the wire -- never an alias with an appended
// _<8hex> suffix -- and repeated resumes keep it byte-identical. A
// pre-suffixed mcpServers entry is not a bare "ws" entry, so it passes
// through untouched rather than being stripped or re-derived.
func TestMuxAliasReusedHostResumeKeepsSameAlias(t *testing.T) {
	starter := newFakeNativeStarter(6100)
	neutralDir := t.TempDir()
	diag := &syncDiagBuffer{}
	host := New(starter, neutralDir, diag).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })

	const extraHash = "a9d79d8c"
	suffixedPin := testAliasReplyPin + "_" + extraHash

	startChild := func(childID string, session json.RawMessage) (wsholdergo.Process, *childLineReader) {
		t.Helper()
		vp, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
			ChildID: childID,
			Kind:    "worker",
			Cwd:     t.TempDir(),
			Argv:    []string{"agy", "acp"},
			Env:     []string{"PATH=/bin", "AGY_TEST=1"},
			Session: session,
		})
		if err != nil {
			t.Fatalf("host.Start(%s): %v", childID, err)
		}
		return vp, newChildLineReader(t, vp.Stdout())
	}

	doInit := func(vp wsholdergo.Process, lr *childLineReader, id string, physical bool) {
		t.Helper()
		hp := starter.proc(0)
		writeChildJSON(t, vp, map[string]any{
			"jsonrpc": "2.0", "id": id, "method": "initialize",
			"params": map[string]any{"protocolVersion": 1},
		})
		if physical {
			hostInit := mustUnmarshalMap(t, hp.stdin.readLine(t))
			if hostInit["method"] != "initialize" {
				t.Fatalf("expected initialize on host stdin, got %v", hostInit)
			}
			hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
				"jsonrpc": "2.0", "id": hostInit["id"],
				"result": map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"version": "1.5.30"}},
			}))
		}
		reply := mustUnmarshalMap(t, lr.nextLine(t))
		if fmt.Sprint(reply["id"]) != id {
			t.Fatalf("initialize reply id = %v, want %v", reply["id"], id)
		}
	}

	// doSession sends one session/new or session/resume wire request,
	// asserts the exact mcpServers names on the physical host wire,
	// then answers it and checks the child reply.
	doSession := func(vp wsholdergo.Process, lr *childLineReader, id, method, sid string, wire string, wantNames []string) {
		t.Helper()
		hp := starter.proc(0)
		if _, err := vp.Stdin().Write(append([]byte(wire), '\n')); err != nil {
			t.Fatalf("%s write: %v", method, err)
		}
		line := hp.stdin.readLine(t)
		msg := mustUnmarshalMap(t, line)
		if msg["method"] != method {
			t.Fatalf("expected %s on host stdin, got %v", method, msg)
		}
		assertMCPServerNames(t, line, wantNames)
		hp.sendStdoutLine(t, mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0", "id": msg["id"],
			"result": map[string]any{"sessionId": sid},
		}))
		reply := mustUnmarshalMap(t, lr.nextLine(t))
		if fmt.Sprint(reply["id"]) != id {
			t.Fatalf("%s reply id = %v, want %v", method, reply["id"], id)
		}
	}

	pinSession := json.RawMessage(`{"reply_id":"reply-6574-pin","extra":1}`)

	// First child starts the physical host via session/new. The bare
	// "ws" entry becomes the pinned alias; the already-suffixed entry
	// is not bare "ws" and passes through byte-identical.
	vpFirst, lrFirst := startChild("child-first", pinSession)
	doInit(vpFirst, lrFirst, "i-first", true)
	doSession(vpFirst, lrFirst, "n-first", "session/new", "s-first",
		fmt.Sprintf(`{"jsonrpc":"2.0","id":"n-first","method":"session/new","params":{"cwd":"/w","mcpServers":[{"name":"ws"},{"name":%q},{"name":"user-mcp"}]}}`, suffixedPin),
		[]string{testAliasReplyPin, suffixedPin, "user-mcp"})
	if vpFirst.PID() != starter.proc(0).PID() {
		t.Fatalf("first child PID = %d, want physical host PID %d", vpFirst.PID(), starter.proc(0).PID())
	}

	// Recycled incarnation resumes on the same live physical host: the
	// wire alias is exactly the pinned alias, with no appended suffix.
	vpResumed, lrResumed := startChild("child-resumed-1", pinSession)
	doInit(vpResumed, lrResumed, "i-resumed-1", false)
	doSession(vpResumed, lrResumed, "r-resumed-1", "session/resume", "s-resumed-1",
		`{"jsonrpc":"2.0","id":"r-resumed-1","method":"session/resume","params":{"sessionId":"s-resumed-1","cwd":"/w","mcpServers":[{"name":"ws"},{"name":"user-mcp"}]}}`,
		[]string{testAliasReplyPin, "user-mcp"})
	if vpResumed.PID() != starter.proc(0).PID() {
		t.Fatalf("resumed child PID = %d, want reused physical host PID %d", vpResumed.PID(), starter.proc(0).PID())
	}

	// A second recycled incarnation resumes again on the same host:
	// the alias is still exactly the pinned alias (no suffix
	// accumulation across resumes), and a pre-suffixed entry on the
	// resume wire still passes through untouched.
	vpResumed2, lrResumed2 := startChild("child-resumed-2", pinSession)
	doInit(vpResumed2, lrResumed2, "i-resumed-2", false)
	doSession(vpResumed2, lrResumed2, "r-resumed-2", "session/resume", "s-resumed-2",
		fmt.Sprintf(`{"jsonrpc":"2.0","id":"r-resumed-2","method":"session/resume","params":{"sessionId":"s-resumed-2","cwd":"/w","mcpServers":[{"name":"ws"},{"name":%q}]}}`, suffixedPin),
		[]string{testAliasReplyPin, suffixedPin})
	if vpResumed2.PID() != starter.proc(0).PID() {
		t.Fatalf("second resumed child PID = %d, want reused physical host PID %d", vpResumed2.PID(), starter.proc(0).PID())
	}

	// Control: a distinct reply_id resuming on the same host derives
	// its own alias, so the pinned alias above is not sticky state.
	vpAlpha, lrAlpha := startChild("child-alpha", json.RawMessage(`{"reply_id":"reply-alpha"}`))
	doInit(vpAlpha, lrAlpha, "i-alpha", false)
	doSession(vpAlpha, lrAlpha, "r-alpha", "session/resume", "s-alpha",
		`{"jsonrpc":"2.0","id":"r-alpha","method":"session/resume","params":{"sessionId":"s-alpha","cwd":"/w","mcpServers":[{"name":"ws"}]}}`,
		[]string{testAliasReplyAlpha})

	// The per-ChildID fallback also applies on the resume path.
	vpFallback, lrFallback := startChild("child-fallback-a", nil)
	doInit(vpFallback, lrFallback, "i-fallback-a", false)
	doSession(vpFallback, lrFallback, "r-fallback-a", "session/resume", "s-fallback-a",
		`{"jsonrpc":"2.0","id":"r-fallback-a","method":"session/resume","params":{"sessionId":"s-fallback-a","cwd":"/w","mcpServers":[{"name":"ws"}]}}`,
		[]string{"ws_a8102b3f"})

	if got := starter.startCount(); got != 1 {
		t.Fatalf("native.Start called %d times, want 1 shared physical host", got)
	}
}
