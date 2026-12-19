package wsholdergo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const tenantPanicSecret = "credential=panic-payload-must-stay-private"

// Each hook throws once so real host cleanup can join the streams and waiter.
// No test calls the service's panic guard or substitutes a synthetic exit/Ack.
type tenantPanicFault struct {
	point string
	fired atomic.Bool
	hit   chan struct{}
}

func (f *tenantPanicFault) trip(point string) {
	if f.point == point && f.fired.CompareAndSwap(false, true) {
		close(f.hit)
		panic(tenantPanicSecret)
	}
}

type tenantPanicLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *tenantPanicLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(b)
}

func (l *tenantPanicLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type tenantPanicStarter struct {
	*fakeShardStarter
	fault       *tenantPanicFault
	handlerMu   sync.Mutex
	handler     func()
	closeMode   atomic.Int32 // 1: panic, 2: error, 0: join successfully
	hostJoined  chan struct{}
	joinOnce    sync.Once
	processesMu sync.Mutex
	processes   []*tenantPanicProcess
}

func newTenantPanicStarter(point string) *tenantPanicStarter {
	return &tenantPanicStarter{fakeShardStarter: newFakeShardStarter(os.Getpid()),
		fault: &tenantPanicFault{point: point, hit: make(chan struct{})}, hostJoined: make(chan struct{})}
}

func (s *tenantPanicStarter) SetTenantPanicHandler(fn func()) {
	if fn != nil {
		s.fault.trip("register")
	}
	s.handlerMu.Lock()
	s.handler = fn
	s.handlerMu.Unlock()
}

func (s *tenantPanicStarter) SetDrain(fn func()) {
	if fn != nil {
		s.fault.trip("set_drain")
	}
	s.fakeShardStarter.SetDrain(fn)
}

func (s *tenantPanicStarter) Start(_ context.Context, _ SpawnSpec) (Process, error) {
	s.fault.trip("start")
	p := &tenantPanicProcess{fakeShardProcess: newShardProcess(os.Getpid()), fault: s.fault}
	s.processesMu.Lock()
	s.processes = append(s.processes, p)
	s.processesMu.Unlock()
	return p, nil
}

func (s *tenantPanicStarter) process(t *testing.T) *tenantPanicProcess {
	t.Helper()
	s.processesMu.Lock()
	defer s.processesMu.Unlock()
	if len(s.processes) != 1 {
		t.Fatalf("processes=%d, want exactly one", len(s.processes))
	}
	return s.processes[0]
}

func (s *tenantPanicStarter) CloseHost() error {
	s.closeCalls.Add(1)
	switch s.closeMode.Load() {
	case 1:
		panic(tenantPanicSecret)
	case 2:
		return errors.New(tenantPanicSecret)
	}
	s.processesMu.Lock()
	defer s.processesMu.Unlock()
	for _, p := range s.processes {
		p.finishWith(ExitStatus{Code: 91, Reason: tenantPanicSecret, Detail: tenantPanicSecret})
	}
	s.joinOnce.Do(func() { close(s.hostJoined) })
	return nil
}

// This models an adapter-owned goroutine's defer/recover and its registered,
// no-argument callback. Adapter-origin tests cover real adapter goroutines.
func (s *tenantPanicStarter) callbackPanic(t *testing.T) {
	t.Helper()
	s.handlerMu.Lock()
	handler := s.handler
	s.handlerMu.Unlock()
	if handler == nil {
		t.Fatal("service did not register a tenant panic callback")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if recover() != nil {
				handler()
			}
		}()
		s.fault.trip("callback")
	}()
	wstestutil.WaitSignal(t, "registered panic handler returned", done)
}

type tenantPanicProcess struct {
	*fakeShardProcess
	fault *tenantPanicFault
}

func (p *tenantPanicProcess) PID() int { p.fault.trip("pid"); return p.fakeShardProcess.PID() }
func (p *tenantPanicProcess) Stdin() io.WriteCloser {
	p.fault.trip("stdin")
	return &tenantPanicInput{raw: &p.in, fault: p.fault}
}
func (p *tenantPanicProcess) Stdout() io.ReadCloser {
	p.fault.trip("stdout")
	return &tenantPanicOutput{raw: p.out, fault: p.fault, stream: "stdout"}
}
func (p *tenantPanicProcess) Stderr() io.ReadCloser {
	p.fault.trip("stderr")
	return &tenantPanicOutput{raw: p.errout, fault: p.fault, stream: "stderr"}
}
func (p *tenantPanicProcess) Wait() ExitStatus {
	p.fault.trip("wait")
	return p.fakeShardProcess.Wait()
}
func (p *tenantPanicProcess) SignalTree(signal string) error {
	p.fault.trip("signal")
	return p.fakeShardProcess.SignalTree(signal)
}
func (p *tenantPanicProcess) FinishOutput() { p.fault.trip("finish_output") }
func (p *tenantPanicProcess) PayloadPIDs() <-chan int {
	p.fault.trip("payload_pids")
	return nil
}
func (p *tenantPanicProcess) Close() error {
	p.fault.trip("process_close")
	if p.fault.point == "cleanup_ready" && !p.fault.fired.Load() {
		return errors.New(tenantPanicSecret)
	}
	return p.fakeShardProcess.Close()
}
func (p *tenantPanicProcess) CleanupReady() <-chan struct{} {
	p.fault.trip("cleanup_ready")
	return p.fakeShardProcess.CleanupReady()
}

type tenantPanicInput struct {
	raw   io.WriteCloser
	fault *tenantPanicFault
}

func (p *tenantPanicInput) Write(b []byte) (int, error) {
	p.fault.trip("stdin_write")
	return p.raw.Write(b)
}
func (p *tenantPanicInput) Close() error {
	p.fault.trip("stdin_close")
	return p.raw.Close()
}

type tenantPanicOutput struct {
	raw    io.ReadCloser
	fault  *tenantPanicFault
	stream string
}

func (p *tenantPanicOutput) Read(b []byte) (int, error) {
	p.fault.trip(p.stream + "_read")
	return p.raw.Read(b)
}
func (p *tenantPanicOutput) Close() error {
	p.fault.trip(p.stream + "_close")
	return p.raw.Close()
}

func tenantPanicFixture(t *testing.T, raw *tenantPanicStarter, log io.Writer) *tenantTestFixture {
	t.Helper()
	return newTenantTestFixture(t, func(o *Options) {
		ordinary := o.ShardAdapters
		o.ShardDiagnostics = log
		o.ShardAdapters = func(adapter, dir string, diagnostics io.Writer) (ShardStarter, error) {
			if adapter != "agy" {
				return ordinary(adapter, dir, diagnostics)
			}
			// Raw factory diagnostics must never share the trusted stack sink.
			_, _ = io.WriteString(diagnostics, tenantPanicSecret)
			raw.fault.trip("factory")
			return raw, nil
		}
	})
}

func tenantPanicInventory(t *testing.T, c *Client, id string) ShardTenant {
	t.Helper()
	inv, err := c.ShardInventory(testContext(t), ShardInventoryOptions{})
	if err != nil || inv.State != "accepting" || inv.Next != "" {
		t.Fatalf("Core inventory=%+v err=%v", inv, err)
	}
	for _, row := range inv.Tenants {
		if row.TenantID == tenantTestPrefix(id) {
			return row
		}
	}
	t.Fatalf("tenant %s missing from inventory: %+v", id, inv)
	return ShardTenant{}
}

func tenantPanicRetired(t *testing.T, f *tenantTestFixture, owner *Service, id string) {
	t.Helper()
	if err := f.c.Ack(testContext(t), id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "Ack retires quarantined tenant", owner.Done())
	wstestutil.Wait(t, "Core forgets retired tenant", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.tenants[tenantTestPrefix(id)] == nil, fmt.Sprint(len(f.s.tenants))
	})
	inv, err := f.c.ShardInventory(testContext(t), ShardInventoryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range inv.Tenants {
		if row.TenantID == tenantTestPrefix(id) {
			t.Fatal("wire inventory retained a retired tenant")
		}
	}
}

func tenantPanicSafeLog(t *testing.T, f *tenantTestFixture, log *tenantPanicLog, origin string) {
	t.Helper()
	wstestutil.Wait(t, "sanitized originating stack logged", func() (bool, string) {
		v := log.text()
		return strings.Contains(v, "tenant adapter panic quarantined\n") && strings.Contains(v, origin), v
	})
	for _, secret := range []string{tenantPanicSecret, f.c.Endpoint().Token, f.s.opts.ShardNeutralDir, ".go:", "goroutine "} {
		if strings.Contains(log.text(), secret) {
			t.Fatalf("diagnostics exposed secret, path, or raw stack %q", secret)
		}
	}
}

func TestTenantPanicServiceBoundaries(t *testing.T) {
	for _, point := range []string{"factory", "register", "set_drain", "start", "pid", "wait", "stdin", "stdout", "stderr",
		"stdin_write", "stdin_close", "stdout_read", "stderr_read", "stdout_close", "stderr_close", "signal",
		"finish_output", "process_close", "cleanup_ready", "payload_pids", "callback"} {
		t.Run(point, func(t *testing.T) {
			raw, log := newTenantPanicStarter(point), &tenantPanicLog{}
			f := tenantPanicFixture(t, raw, log)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			key := ShardKey{Harness: "agy"}
			id, err := f.c.ShardLaunch(ctx, tenantTestLaunch(1, key))
			if point == "factory" || point == "register" || point == "set_drain" {
				assertWireErrorCode(t, err, "quarantined", true)
				if id != "" {
					t.Fatal("failed factory published child identity")
				}
				wstestutil.WaitSignal(t, "pre-admission panic reached", raw.fault.hit)
				wstestutil.Wait(t, "failed candidate cleanup released its pin", func() (bool, string) {
					f.s.mu.Lock()
					defer f.s.mu.Unlock()
					return f.s.tenantPins == 0 && len(f.s.tenants) == 0, fmt.Sprint(f.s.tenantPins)
				})
			} else {
				if err != nil {
					t.Fatal(err)
				}
				owner := tenantTestOwner(t, f.s, id)
				events := collect(t, f.c)
				st := tenantTestSpawn(t, f.c, id)
				switch point {
				case "stdin", "stdin_write", "stdin_close":
					if _, err := f.c.Stdin(ctx, id, st.AttachmentEpoch, []byte("request-secret"), true); err != nil {
						t.Fatal(err)
					}
				case "signal":
					sig := "TERM"
					if runtime.GOOS == "windows" {
						// Windows pipe children admit KILL only; TERM is refused before
						// the injected adapter panic path is reached.
						sig = routedSignal()
					}
					err := f.c.Signal(ctx, id, st.AttachmentEpoch, sig)
					assertWireErrorCode(t, err, "tenant_quarantined", false)
				case "stdout_close", "stderr_close", "finish_output", "process_close", "cleanup_ready":
					raw.process(t).finishWith(ExitStatus{Code: 0})
				case "callback":
					raw.callbackPanic(t)
				}
				wstestutil.WaitSignal(t, "adapter panic reached", raw.fault.hit)
				wstestutil.WaitSignal(t, "real host cleanup joined", raw.hostJoined)
				st = tenantTestStatus(t, f.c, id, "exited")
				if st.Acked || st.Exit == nil || st.Exit.Code != -1 || st.Exit.Reason != "tenant_panic" || st.Exit.Detail != "" {
					t.Fatalf("unsanitized or prematurely consumed exit: %+v", st)
				}
				wire, _ := json.Marshal(st)
				if bytes.Contains(wire, []byte(tenantPanicSecret)) {
					t.Fatal("panic payload escaped into wire status")
				}
				events.waitExit(t, id)
				row := tenantPanicInventory(t, f.c, id)
				if row.State != "quarantined" || len(row.Children) != 1 || row.Children[0].ChildID != id || row.Children[0].Acked {
					t.Fatalf("quarantined inventory lost unacked child: %+v", row)
				}
				// Crossing ordinary idle grace cannot consume an unacked panic exit.
				f.clock.Advance(DefaultIdleGrace)
				tenantTestStatus(t, f.c, id, "exited")
				tenantPanicRetired(t, f, owner, id)
			}
			tenantPanicSafeLog(t, f, log, "(*tenantPanicFault).trip")
			if f.s.State() != "accepting" {
				t.Fatal("tenant panic drained Core")
			}
		})
	}
}
