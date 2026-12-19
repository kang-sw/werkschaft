package wslock

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeDomain struct {
	identity Identity
	empty    bool
}

func (d *fakeDomain) Identity() Identity { return d.identity }
func (d *fakeDomain) Probe() Liveness {
	if d.empty {
		return Dead
	}
	return Alive
}
func (d *fakeDomain) Empty() (bool, error)        { return d.empty, nil }
func (d *fakeDomain) Fence(context.Context) error { d.empty = true; return nil }
func (d *fakeDomain) Close() error                { return nil }

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, _ := wstestutil.WaitContext(t)
	return ctx
}
func testLock(t *testing.T, dir string, options Options) *Lock {
	t.Helper()
	l, err := New(dir, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	return l
}
func newFake(l *Lock) *fakeDomain {
	return &fakeDomain{identity: Identity{PID: os.Getpid(), Start: 1, Boot: l.boot, Namespace: l.namespace, Domain: uuid.NewString()}}
}

func TestFilenameAndSuspicion(t *testing.T) {
	e := entry{boot: "boot-id", ticket: 1<<63 + 9, id: uuid.NewString(), generation: 1<<63 + 7, phase: "future"}
	parsed, err := parseEntry(e.filename())
	if err != nil || parsed.ticket != e.ticket || parsed.generation != e.generation || parsed.phase != "future" {
		t.Fatalf("%+v %v", parsed, err)
	}
	for _, name := range []string{"v2_boot_1_id_1_held", "v1_boot_-1_id_1_held", "junk"} {
		if _, err := parseEntry(name); !errors.Is(err, ErrProtocol) {
			t.Errorf("accepted %q: %v", name, err)
		}
	}
	var s suspicion
	for n := 0; n < 4; n++ {
		if got := s.sample(time.Duration(n)*time.Second, 42, 3*time.Second); got != (n == 3) {
			t.Fatalf("sample %d: %v", n, got)
		}
	}
	if s.sample(30*time.Second, 42, 3*time.Second) {
		t.Fatal("pause retained suspicion")
	}
	if s.sample(31*time.Second, 43, 3*time.Second) {
		t.Fatal("heartbeat retained suspicion")
	}
}

func TestFlatDirectory1000Acquisitions(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	before := l.CountFileIO()
	peak := 0
	for n := 0; n < 1000; n++ {
		d := newFake(l)
		ctx, cancel := context.WithDeadline(context.Background(), wstestutil.WaitDeadline(t))
		a, err := l.Acquire(ctx, d)
		cancel()
		if err != nil {
			t.Fatal(n, err)
		}
		names, err := os.ReadDir(l.dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(names) > peak {
			peak = len(names)
		}
		if len(names) > 2 {
			t.Fatalf("entry growth after acquisition %d: %d", n, len(names))
		}
		if err := a.Release(); !errors.Is(err, ErrDomainNotEmpty) {
			t.Fatal("release accepted live domain", err)
		}
		d.empty = true
		if err := a.Release(); err != nil {
			t.Fatal(err)
		}
	}
	names, err := os.ReadDir(l.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0].Name() != ".tmp" {
		t.Fatalf("remaining entries: %v", names)
	}
	temps, err := os.ReadDir(filepath.Join(l.dir, ".tmp"))
	if err != nil || len(temps) != 0 {
		t.Fatalf("temporary leak: %v %v", temps, err)
	}
	after := l.CountFileIO()
	if after.Opens-before.Opens != 3000 || after.Reads != before.Reads || after.Renames-before.Renames != 3000 {
		t.Fatalf("unexpected protocol I/O: before=%+v after=%+v", before, after)
	}
	t.Logf("1000 acquisitions: peak entries=%d (1 active + .tmp), final entries=%d; CountFileIO before=%+v after=%+v delta=%d per-acquisition=%.2f", peak, len(names), before, after, after.Total()-before.Total(), float64(after.Total()-before.Total())/1000)
	t.Log("CountFileIO counts protocol wrapper calls, including held-handle closes; platform-internal syscalls (including directory enumeration and process identity) and test-observer reads are excluded. No prior implementation baseline or scanner latency claim.")
}

func TestVersionNamespaceAndForeignBoot(t *testing.T) {
	for _, kind := range []string{"version", "namespace", "foreign-boot", "unknown-phase"} {
		t.Run(kind, func(t *testing.T) {
			l := testLock(t, t.TempDir(), Options{})
			e := entry{boot: l.boot, ticket: 1, id: uuid.NewString(), generation: 1, phase: "waiting"}
			r := record{Version: 1, Identity: Identity{PID: os.Getpid(), Start: 1, Boot: l.boot, Namespace: l.namespace + 1, Domain: e.id}}
			switch kind {
			case "version":
				e.phase = "held"
			case "foreign-boot":
				e.boot = "foreign-boot"
			case "unknown-phase":
				e.phase = "future"
			}
			name := e.filename()
			if kind == "version" {
				name = strings.Replace(name, "v1_", "v9_", 1)
			}
			data, _ := json.Marshal(r)
			if err := os.WriteFile(filepath.Join(l.dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
			entries, err := l.list()
			if kind == "version" {
				if !errors.Is(err, ErrProtocol) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if kind == "foreign-boot" {
				if len(entries) != 0 {
					t.Fatal(entries)
				}
				return
			}
			if kind == "unknown-phase" && (len(entries) != 1 || entries[0].phase != "future") {
				t.Fatal(entries)
			}
			_, err = l.loadPeer(entries[0])
			if !errors.Is(err, ErrNamespace) {
				t.Fatal(err)
			}
		})
	}
}

type supervisor struct {
	domain Domain
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Reader
	waiter *ownedWaiter
}

// waitOwnedDomain joins the single cmd.Wait owner for a supervisor started
// through StartDomain/StartDomainWithOptions. On Unix the domain owns the
// waiter (see domain.go): join it through the waitSupervisor accessor
// asserted directly here, and never fall back to cmd.Wait (a second Wait
// fails with ECHILD). On Windows the caller retains cmd.Wait ownership and
// must call it exactly once, so the join is cmd.Wait. Ordinary children
// started with cmd.Start keep their caller-owned Wait and must not use this
// helper.
func waitOwnedDomain(d Domain, cmd *exec.Cmd) error {
	if runtime.GOOS != "windows" {
		w, ok := d.(interface{ waitSupervisor() error })
		if !ok {
			return fmt.Errorf("wslock: Unix owned domain %T lacks the waitSupervisor accessor; refusing caller cmd.Wait fallback", d)
		}
		return w.waitSupervisor()
	}
	return cmd.Wait()
}

// ownedWaiter is the single shared join for one owned-domain command:
// success, failure, and cleanup paths all call wait, and the underlying
// join runs exactly once, so Windows never double-Waits and Unix joins are
// idempotent through the domain waiter.
type ownedWaiter struct {
	domain Domain
	cmd    *exec.Cmd
	once   sync.Once
	err    error
}

func newOwnedWaiter(d Domain, cmd *exec.Cmd) *ownedWaiter {
	return &ownedWaiter{domain: d, cmd: cmd}
}

func (w *ownedWaiter) wait() error {
	w.once.Do(func() { w.err = waitOwnedDomain(w.domain, w.cmd) })
	return w.err
}

// wait joins the single cmd.Wait owner for this supervisor fixture through
// the shared ownedWaiter, so a test that already waited and the cleanup
// that follows join the same once-only wait.
func (s *supervisor) wait() error {
	if s.waiter == nil {
		s.waiter = newOwnedWaiter(s.domain, s.cmd)
	}
	return s.waiter.wait()
}

// ownedDomainPipes carries the parent ends of a supervisor's stdio pipes.
// On Unix the ends are caller-owned os.Pipe files: the domain waiter may
// call cmd.Wait concurrently with the test, and Wait closes exec-owned
// StdoutPipe/StdinPipe endpoints, racing reads/writes. On Windows the
// caller owns cmd.Wait, so exec-owned pipes keep their existing behavior.
type ownedDomainPipes struct {
	input  io.WriteCloser
	output io.ReadCloser
	// closeChildCopies closes the parent's copies of the child ends after a
	// successful start, so EOF follows child exit. No-op for exec pipes.
	closeChildCopies func()
}

// attachOwnedDomainPipes routes cmd.Stdout (and cmd.Stdin when wantStdin)
// through pipes per ownedDomainPipes. Call closeChildCopies after a
// successful StartDomain, and close input/output after the waiter joins.
func attachOwnedDomainPipes(cmd *exec.Cmd, wantStdin bool) (*ownedDomainPipes, error) {
	p := &ownedDomainPipes{}
	if runtime.GOOS != "windows" {
		var childEnds []*os.File
		fail := func(err error) (*ownedDomainPipes, error) {
			for _, f := range childEnds {
				_ = f.Close()
			}
			if p.input != nil {
				_ = p.input.Close()
			}
			if p.output != nil {
				_ = p.output.Close()
			}
			return nil, err
		}
		if wantStdin {
			readEnd, writeEnd, err := os.Pipe()
			if err != nil {
				return fail(err)
			}
			cmd.Stdin = readEnd
			p.input = writeEnd
			childEnds = append(childEnds, readEnd)
		}
		readEnd, writeEnd, err := os.Pipe()
		if err != nil {
			return fail(err)
		}
		cmd.Stdout = writeEnd
		p.output = readEnd
		childEnds = append(childEnds, writeEnd)
		p.closeChildCopies = func() {
			for _, f := range childEnds {
				_ = f.Close()
			}
			childEnds = nil
		}
		return p, nil
	}
	p.closeChildCopies = func() {}
	if wantStdin {
		input, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		p.input = input
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		if p.input != nil {
			_ = p.input.Close()
		}
		return nil, err
	}
	p.output = output
	return p, nil
}

func (p *ownedDomainPipes) closeAfterFailedStart() {
	p.closeChildCopies()
	if p.input != nil {
		_ = p.input.Close()
	}
	if p.output != nil {
		_ = p.output.Close()
	}
}

func startSupervisor(t *testing.T) *supervisor {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=supervisor")
	pipes, err := attachOwnedDomainPipes(cmd, true)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	d, err := startDomain(cmd, uuid.NewString())
	if err != nil {
		pipes.closeAfterFailedStart()
		t.Fatal(err)
	}
	pipes.closeChildCopies()
	s := &supervisor{domain: d, cmd: cmd, input: pipes.input, output: bufio.NewReader(pipes.output)}
	t.Cleanup(func() {
		_ = d.Fence(testContext(t))
		_ = pipes.input.Close()
		_ = s.wait()
		_ = pipes.output.Close()
		_ = d.Close()
	})
	if line := s.line(t); line != "READY" {
		t.Fatal(line)
	}
	return s
}
func (s *supervisor) line(t *testing.T) string {
	t.Helper()
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() { line, err := s.output.ReadString('\n'); ch <- result{strings.TrimSpace(line), err} }()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.line
	case <-timer.C:
		_ = s.domain.Fence(context.Background())
		t.Fatal("supervisor event timeout")
		return ""
	}
}
func (s *supervisor) send(t *testing.T, line string) {
	t.Helper()
	if _, err := fmt.Fprintln(s.input, line); err != nil {
		t.Fatal(err)
	}
}

func TestProcessFixture(t *testing.T) {
	switch os.Getenv("WSLOCK_FIXTURE") {
	case "gate-supervisor":
		runGatedFixture()
	case "supervisor":
		if err := initializeSupervisor(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		fmt.Println("READY")
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			fields := strings.SplitN(scanner.Text(), " ", 2)
			switch fields[0] {
			case "RUN":
				f, err := os.OpenFile(fields[1], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					fmt.Println("OVERLAP")
					os.Exit(3)
				}
				_ = f.Close()
				fmt.Println("ENTER")
				if !scanner.Scan() {
					os.Exit(4)
				}
				if err := os.Remove(fields[1]); err != nil {
					os.Exit(5)
				}
				os.Exit(0)
			case "EXIT":
				os.Exit(0)
			}
		}
		os.Exit(0)
	case "contender":
		dir := os.Getenv("WSLOCK_DIR")
		s := startSupervisor(t)
		l, err := New(dir, Options{Event: func(e Event) {
			if e.Kind == "waiting" {
				fmt.Println("WAITING")
			}
		}})
		if err != nil {
			t.Fatal(err)
		}
		a, err := l.Acquire(testContext(t), s.domain)
		if err != nil {
			t.Fatal(err)
		}
		s.send(t, "RUN "+filepath.Join(dir, ".tmp", "critical-sentinel"))
		if line := s.line(t); line != "ENTER" {
			t.Fatal(line)
		}
		fmt.Println("ENTER")
		input := bufio.NewScanner(os.Stdin)
		if !input.Scan() {
			t.Fatal("missing release")
		}
		s.send(t, "RELEASE")
		if err := s.wait(); err != nil {
			t.Fatal(err)
		}
		// Reap descendants and await job accounting rundown before dropping
		// ownership, even when the supervisor exited gracefully.
		if err := s.domain.Fence(testContext(t)); err != nil {
			t.Fatal(err)
		}
		if err := a.Release(); err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		fmt.Println("DONE")
		os.Exit(0)
	}
}

func TestMultiProcessContention(t *testing.T) {
	dir := t.TempDir()
	type worker struct {
		cmd   *exec.Cmd
		input io.WriteCloser
		lines *bufio.Scanner
	}
	workers := make([]worker, 4)
	for n := range workers {
		cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
		cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=contender", "WSLOCK_DIR="+dir)
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		workers[n] = worker{cmd, in, bufio.NewScanner(out)}
		t.Cleanup(func() { _ = in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	}
	type event struct {
		n    int
		line string
	}
	events := make(chan event, 64)
	for n, w := range workers {
		go func(n int, w worker) {
			for w.lines.Scan() {
				events <- event{n, w.lines.Text()}
			}
			events <- event{n, "EOF"}
		}(n, w)
	}
	waiting, done := 0, 0
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	for done < len(workers) {
		select {
		case e := <-events:
			switch e.line {
			case "WAITING":
				waiting++
			case "ENTER":
				if _, err := fmt.Fprintln(workers[e.n].input, "RELEASE"); err != nil {
					t.Fatal(err)
				}
			case "DONE":
				done++
			case "EOF":
			default:
				if strings.Contains(e.line, "FAIL") || e.line == "OVERLAP" {
					t.Fatal(e.line)
				}
			}
		case <-timer.C:
			t.Fatalf("contention stalled: waiting=%d done=%d", waiting, done)
		}
	}
	for _, w := range workers {
		if err := w.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d real contenders completed; critical sentinel reported zero overlaps", done)
}

func TestAliveSuspectedHolderRequiresManualFence(t *testing.T) {
	s := startSupervisor(t)
	holder := testLock(t, t.TempDir(), Options{Heartbeat: time.Hour})
	a, err := holder.Acquire(testContext(t), s.domain)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Duration(0)
	suspected := 0
	observer := testLock(t, holder.dir, Options{Now: func() time.Duration { return now }, SuspectAfter: 3 * time.Second, Event: func(e Event) {
		if e.Kind == "SuspectedAlive" {
			suspected++
		}
	}})
	for n := 0; n < 5; n++ {
		now = time.Duration(n) * time.Second
		_, _, err := observer.inspect(testContext(t), a.entry)
		if err != nil {
			t.Fatal(err)
		}
	}
	if suspected == 0 || s.domain.Probe() != Alive {
		t.Fatal("alive supervisor killed or suspicion missing", suspected, s.domain.Probe())
	}
	before := observer.CountFileIO()
	for n := 0; n < 5; n++ {
		now += time.Second
		if _, _, err := observer.inspect(testContext(t), a.entry); err != nil {
			t.Fatal(err)
		}
	}
	after := observer.CountFileIO()
	if after.Opens != before.Opens {
		t.Fatalf("known peer reopened: before=%+v after=%+v", before, after)
	}
	t.Logf("5 known-peer inspections: opens=%d stats=%d", after.Opens-before.Opens, after.Stats-before.Stats)
	if err := observer.Fence(testContext(t), a.entry.id); err != nil {
		t.Fatal(err)
	}
	_ = s.wait()
	if err := a.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownPhaseRemainsActive(t *testing.T) {
	s := startSupervisor(t)
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	blocked := false
	l := testLock(t, t.TempDir(), Options{Event: func(e Event) {
		if e.Kind == "Blocked" {
			blocked = true
			cancel()
		}
	}})
	id := s.domain.Identity()
	e := entry{boot: l.boot, ticket: 1, id: id.Domain, generation: 1, phase: "future"}
	data, err := json.Marshal(record{Version: 1, Identity: id})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(l.dir, e.filename()), data, 0600); err != nil {
		t.Fatal(err)
	}
	own := newFake(l)
	if _, err = l.Acquire(ctx, own); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !blocked || s.domain.Probe() != Alive {
		t.Fatal("unknown phase was bypassed or killed", blocked, s.domain.Probe())
	}
}

type churnWaitDomain struct {
	*fakeDomain
	proof      func() error
	emptyProof func() (bool, error)
	calls      int
}

func (d *churnWaitDomain) Probe() Liveness             { return Dead }
func (d *churnWaitDomain) Fence(context.Context) error { d.calls++; return d.proof() }

func (d *churnWaitDomain) Empty() (bool, error) {
	if d.emptyProof != nil {
		return d.emptyProof()
	}
	return d.fakeDomain.Empty()
}

// churnDeadlineContext expires synchronously at a protocol boundary.
type churnDeadlineContext struct {
	context.Context
	cancel  context.CancelFunc
	expired bool
}

func (c *churnDeadlineContext) Err() error {
	if c.expired {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}
func (c *churnDeadlineContext) expire() {
	if !c.expired {
		c.expired = true
		c.cancel()
	}
}

func churnWaitPeer(t *testing.T, l *Lock, id, phase string, capacity int, proof func() error) *churnWaitDomain {
	t.Helper()
	d := &churnWaitDomain{fakeDomain: newFake(l), proof: proof}
	if id != "" {
		d.identity.Domain = id
	}
	e := entry{boot: l.boot, ticket: 1, id: d.identity.Domain, generation: 1, phase: phase}
	data, err := json.Marshal(record{Version: 1, Identity: d.identity, Capacity: capacity, Slots: []int{0}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(l.dir, e.filename()), data, 0600); err != nil {
		t.Fatal(err)
	}
	l.peers[e.id] = &peer{identity: d.identity, domain: d}
	return d
}

func churnErrors(err error) []*ProofChurnError {
	if e, ok := err.(*ProofChurnError); ok {
		return []*ProofChurnError{e}
	}
	var result []*ProofChurnError
	if e, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range e.Unwrap() {
			result = append(result, churnErrors(child)...)
		}
	} else if e, ok := err.(interface{ Unwrap() error }); ok {
		result = append(result, churnErrors(e.Unwrap())...)
	}
	return result
}
func churnCanceledCleanly(err error) bool {
	if err == context.Canceled {
		return true
	}
	e, ok := err.(interface{ Unwrap() []error })
	if !ok || len(e.Unwrap()) == 0 {
		return false
	}
	for _, child := range e.Unwrap() {
		if !churnCanceledCleanly(child) {
			return false
		}
	}
	return true
}

func TestAcquirePeerChurnCooldown(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var now time.Duration
	var starts []time.Duration
	var latest *ProofChurnError
	l := testLock(t, t.TempDir(), Options{Poll: time.Millisecond, Now: func() time.Duration { return now }})
	p := churnWaitPeer(t, l, "", "held", 0, func() error {
		starts = append(starts, now)
		now += 7 * time.Millisecond // Proof duration must precede the cooldown.
		latest = &ProofChurnError{Attempts: len(starts)}
		return fmt.Errorf("wrapped: %w", latest)
	})
	bounded, expire := context.WithCancel(ctx)
	defer expire()
	deadline := &churnDeadlineContext{Context: bounded, cancel: expire}
	blocked := 0
	l.options.Event = func(e Event) {
		if e.Kind != "Blocked" {
			return
		}
		blocked++
		// Sample just before and exactly at each expected retry boundary.
		delay := min(time.Millisecond<<uint(len(starts)), time.Second)
		if blocked%2 == 1 {
			now += delay - time.Nanosecond
		} else {
			now += time.Nanosecond
		}
		if len(starts) == 12 {
			deadline.expire()
		}
	}
	lease, err := l.Acquire(deadline, newFake(l))
	if lease != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lease=%v err=%v", lease, err)
	}
	if p.calls != 12 {
		t.Fatalf("proof calls=%d", p.calls)
	}
	for i := 1; i < len(starts); i++ {
		want := 7*time.Millisecond + min(time.Millisecond<<uint(i), time.Second)
		if starts[i]-starts[i-1] != want {
			t.Fatalf("retry %d gap=%v want=%v", i, starts[i]-starts[i-1], want)
		}
	}
	if got := churnErrors(err); len(got) != 1 || got[0] != latest {
		t.Fatalf("diagnostics=%v latest=%p", got, latest)
	}
}

func TestAcquirePeerChurnOccupancy(t *testing.T) {
	for _, tc := range []struct {
		name, phase, action    string
		capacity, peerCapacity int
		exclusive, emptyChurn  bool
	}{
		{"held-cancel", "held", "cancel", 1, 1, false, false},
		{"queue-cancel", "waiting", "cancel", 1, 1, false, false},
		{"legacy-peer-cancel", "held", "cancel", 2, 0, false, false},
		{"exclusive-cancel", "held", "cancel", 2, 2, true, false},
		{"empty-churn-cancel", "held", "cancel", 1, 1, false, true},
		{"external-reap", "held", "reap", 1, 1, false, false},
		{"retry-recovers", "held", "retry", 1, 1, false, false},
		{"free-slot", "held", "free", 2, 2, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			now := time.Duration(0)
			l := testLock(t, t.TempDir(), Options{Poll: time.Millisecond, Now: func() time.Duration { return now }})
			churn := &ProofChurnError{Attempts: 4}
			recoverProof := false
			p := churnWaitPeer(t, l, "", tc.phase, tc.peerCapacity, func() error {
				if recoverProof || tc.emptyChurn {
					return nil
				}
				return churn
			})
			p.empty = true
			if tc.emptyChurn {
				p.emptyProof = func() (bool, error) { return false, churn }
			}
			before, err := l.list()
			if err != nil || len(before) != 1 {
				t.Fatalf("initial entries=%v err=%v", before, err)
			}
			if tc.emptyChurn {
				suspected, removed, inspectErr := l.inspect(ctx, before[0])
				var peerChurn *ProofChurnError
				if removed || suspected || !errors.Is(inspectErr, ErrDomainNotEmpty) || !errors.As(inspectErr, &peerChurn) || peerChurn != churn {
					t.Fatalf("removed=%v suspected=%v err=%v", removed, suspected, inspectErr)
				}
				p.calls = 0
			}
			blocks := 0
			l.options.Event = func(e Event) {
				if e.Kind != "Blocked" {
					return
				}
				blocks++
				switch tc.action {
				case "cancel":
					cancel()
				case "reap":
					// Another observer removes the record during the cooldown.
					if err := l.cleanup(p.identity.Domain); err != nil {
						t.Error(err)
						cancel()
					}
				case "retry":
					recoverProof = true
					now += 2 * time.Millisecond
				}
			}
			a, err := l.AcquireWithOptions(ctx, newFake(l), AcquireOptions{Capacity: tc.capacity, Exclusive: tc.exclusive})
			if tc.action == "cancel" {
				var peerChurn *ProofChurnError
				if a != nil || !churnCanceledCleanly(err) || errors.As(err, &peerChurn) || blocks != 1 {
					t.Fatalf("lease=%v err=%v blocks=%d", a, err, blocks)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if a == nil {
					t.Fatal("missing lease")
				}
				t.Cleanup(func() {
					if err := a.domain.Fence(context.Background()); err != nil {
						t.Error(err)
					}
					if err := a.Release(); err != nil {
						t.Error(err)
					}
				})
				if tc.action != "free" && blocks != 1 {
					t.Fatalf("blocked polls=%d want=1", blocks)
				}
				if tc.action == "free" && (a.Slot != 1 || blocks != 0) {
					t.Fatalf("slot=%d blocks=%d", a.Slot, blocks)
				}
			}
			entries, listErr := l.list()
			if listErr != nil {
				t.Fatal(listErr)
			}
			found := false
			for _, e := range entries {
				if e.id == p.identity.Domain {
					found = true
					if e != before[0] {
						t.Fatalf("peer changed: got=%v want=%v", e, before[0])
					}
				}
			}
			if want := tc.action == "cancel" || tc.action == "free"; found != want {
				t.Fatalf("peer present=%v want=%v entries=%v", found, want, entries)
			}
			want := 1
			if tc.action == "retry" {
				want = 2
			}

			if p.calls != want {
				t.Fatalf("proof calls=%d want=%d", p.calls, want)
			}
		})
	}
}

func TestAcquirePeerChurnInspectErrors(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(fmt.Sprint(wrapped), func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			l := testLock(t, t.TempDir(), Options{})
			want := error(ErrAccessDenied)
			if wrapped {
				want = fmt.Errorf("wrapped: %w", want)
			}
			churnWaitPeer(t, l, "", "held", 0, func() error { return want })
			if a, err := l.Acquire(ctx, newFake(l)); a != nil || !errors.Is(err, want) {
				t.Fatalf("lease=%v err=%v", a, err)
			}
		})
	}
}
func TestReapIfDeadPeerChurnUnchanged(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	l := testLock(t, t.TempDir(), Options{})
	want := &ProofChurnError{Attempts: 4}
	p := churnWaitPeer(t, l, "", "held", 0, func() error { return fmt.Errorf("wrapped: %w", want) })
	reaped, err := l.ReapIfDead(ctx, p.identity.Domain)
	if reaped || !errors.Is(err, want) || p.calls != 1 {
		t.Fatalf("reaped=%v err=%v calls=%d", reaped, err, p.calls)
	}
	entries, listErr := l.list()
	if listErr != nil || len(entries) != 1 {
		t.Fatalf("entries=%v err=%v", entries, listErr)
	}
}

func TestAcquirePeerChurnDeadlineActiveLatestOrdered(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	bounded, expire := context.WithCancel(ctx)
	defer expire()
	deadline := &churnDeadlineContext{Context: bounded, cancel: expire}
	now := time.Duration(0)
	l := testLock(t, t.TempDir(), Options{Poll: time.Millisecond, Now: func() time.Duration { return now }})
	var latest [4]*ProofChurnError
	var peers [4]*churnWaitDomain
	for _, i := range []int{3, 2, 1, 0} {
		i := i
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		peers[i] = churnWaitPeer(t, l, id, "held", 0, func() error {
			latest[i] = &ProofChurnError{Attempts: peers[i].calls}
			return latest[i]
		})
	}
	blocks := 0
	l.options.Event = func(e Event) {
		if e.Kind != "Blocked" {
			return
		}
		blocks++
		if blocks == 1 {
			// Recover one peer and remove another before the deadline scan.
			peers[2].proof = func() error { return nil }
			peers[2].empty = true
			if err := l.cleanup(peers[3].identity.Domain); err != nil {
				t.Error(err)
				cancel()
			}
			now += 2 * time.Millisecond
		} else {
			deadline.expire()
		}
	}
	a, err := l.Acquire(deadline, newFake(l))
	got := churnErrors(err)
	if a != nil || !errors.Is(err, context.DeadlineExceeded) || len(got) != 2 {
		t.Fatalf("lease=%v err=%v diagnostics=%v", a, err, got)
	}
	if got[0] != latest[0] || got[1] != latest[1] || got[0].Attempts != 2 || got[1].Attempts != 2 {
		t.Fatalf("wrong latest/order: %v", got)
	}
}

func TestAcquirePeerChurnLostQueueGateDeadline(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	bounded, expire := context.WithCancel(ctx)
	defer expire()
	deadline := &churnDeadlineContext{Context: bounded, cancel: expire}
	root := t.TempDir()
	dir, err := LaneDir(root, "churn")
	if err != nil {
		t.Fatal(err)
	}
	l := testLock(t, dir, Options{QueuedCancel: true, Poll: time.Millisecond, Now: func() time.Duration { return 0 }})
	want := &ProofChurnError{Attempts: 4}
	churnWaitPeer(t, l, "", "held", 2, func() error { return want })
	queued := false
	l.options.Event = func(e Event) {
		switch e.Kind {
		case "held":
			if err := CancelQueued(root, "churn", e.Attempt); err != nil {
				t.Error(err)
				deadline.expire()
			}
		case "QueueCancelled":
			queued = true
			deadline.expire()
		}
	}
	a, err := l.AcquireWithOptions(deadline, newFake(l), AcquireOptions{Capacity: 2})
	got := churnErrors(err)
	if a != nil || !queued || !errors.Is(err, context.DeadlineExceeded) || len(got) != 1 || got[0] != want {
		t.Fatalf("lease=%v queued=%v err=%v diagnostics=%v", a, queued, err, got)
	}
}
