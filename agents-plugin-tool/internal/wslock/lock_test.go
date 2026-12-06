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
	"strings"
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
	deadline := wstestutil.Deadline(t, 30*time.Second)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	t.Cleanup(cancel)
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
	ctx := testContext(t)
	for n := 0; n < 1000; n++ {
		d := newFake(l)
		a, err := l.Acquire(ctx, d)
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
}

func startSupervisor(t *testing.T) *supervisor {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=supervisor")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	d, err := startDomain(cmd, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	s := &supervisor{d, cmd, input, bufio.NewReader(output)}
	t.Cleanup(func() { _ = d.Fence(testContext(t)); _ = input.Close(); _ = cmd.Wait(); _ = d.Close() })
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
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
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
		if err := s.cmd.Wait(); err != nil {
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
	_ = s.cmd.Wait()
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
