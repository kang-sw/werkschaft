package pishard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const tenantPrivate = "tenant-private-panic-token"

// A Stringer detects even accidental formatting of the recovered value.
type tenantSecret struct{ formatted atomic.Bool }

func (s *tenantSecret) String() string { s.formatted.Store(true); return tenantPrivate }
func (s *tenantSecret) Error() string  { return s.String() }

type tenantFault struct {
	sites map[string]*atomic.Bool
	value tenantSecret
	fired chan struct{}
	once  sync.Once
	gate  <-chan struct{}
}

func newTenantFault(sites ...string) *tenantFault {
	f := &tenantFault{sites: make(map[string]*atomic.Bool), fired: make(chan struct{})}
	for _, site := range sites {
		f.sites[site] = &atomic.Bool{}
	}
	return f
}
func (f *tenantFault) trip(site string) {
	if used := f.sites[site]; used != nil && used.CompareAndSwap(false, true) {
		f.once.Do(func() { close(f.fired) })
		if f.gate != nil {
			<-f.gate
		}
		panic(&f.value)
	}
}

type tenantInput struct{ fault *tenantFault }

func (s *tenantInput) Write(p []byte) (int, error) { s.fault.trip("stdin.Write"); return len(p), nil }
func (s *tenantInput) Close() error                { s.fault.trip("stdin.Close"); return nil }

type tenantOutput struct {
	io.ReadCloser
	fault *tenantFault
	name  string
}

func (r *tenantOutput) Read(p []byte) (int, error) {
	r.fault.trip(r.name + ".Read")
	return r.ReadCloser.Read(p)
}
func (r *tenantOutput) Close() error { r.fault.trip(r.name + ".Close"); return r.ReadCloser.Close() }

// No native process is started. Signal ends the fake root and its output;
// successful Close requires a real, completed call of this fake's native Wait.
type tenantNative struct {
	fault                                              *tenantFault
	in                                                 tenantInput
	out, errOut                                        tenantOutput
	output, diagnostics                                *io.PipeWriter
	exited                                             chan struct{}
	endOnce                                            sync.Once
	waitEntries, joined, closeEntries, closed, signals atomic.Int32
	prematureClose                                     atomic.Bool
}

func newTenantNative(f *tenantFault) *tenantNative {
	out, output := io.Pipe()
	errOut, diagnostics := io.Pipe()
	return &tenantNative{fault: f, in: tenantInput{f},
		out: tenantOutput{out, f, "stdout"}, errOut: tenantOutput{errOut, f, "stderr"},
		output: output, diagnostics: diagnostics, exited: make(chan struct{})}
}
func (n *tenantNative) end() {
	n.endOnce.Do(func() {
		close(n.exited)
		_ = n.output.Close()
		_ = n.diagnostics.Close()
	})
}
func (n *tenantNative) PID() int              { n.fault.trip("PID"); return 741 }
func (n *tenantNative) Stdin() io.WriteCloser { n.fault.trip("Stdin"); return &n.in }
func (n *tenantNative) Stdout() io.ReadCloser { n.fault.trip("Stdout"); return &n.out }
func (n *tenantNative) Stderr() io.ReadCloser { n.fault.trip("Stderr"); return &n.errOut }
func (n *tenantNative) Wait() wsholdergo.ExitStatus {
	n.waitEntries.Add(1)
	n.fault.trip("Wait")
	<-n.exited
	n.joined.Add(1)
	return wsholdergo.ExitStatus{Code: -1, Reason: "native_exit"}
}
func (n *tenantNative) SignalTree(_ string) error {
	n.signals.Add(1)
	n.fault.trip("SignalTree")
	n.end()
	return nil
}
func (n *tenantNative) Close() error {
	n.closeEntries.Add(1)
	n.fault.trip("Close")
	if n.joined.Load() == 0 {
		n.prematureClose.Store(true)
		return errors.New("native close before join")
	}
	_ = n.out.ReadCloser.Close()
	_ = n.errOut.ReadCloser.Close()
	n.closed.Add(1)
	return nil
}
func (n *tenantNative) FinishOutput() {
	n.fault.trip("FinishOutput")
	_ = n.output.Close()
	_ = n.diagnostics.Close()
}

type tenantDiagnostics struct {
	mu    sync.Mutex
	text  strings.Builder
	fault *tenantFault
}

func (d *tenantDiagnostics) Write(p []byte) (int, error) {
	d.fault.trip("diagnostics.Write")
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.text.Write(p)
}
func (d *tenantDiagnostics) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.text.String()
}

type tenantReports struct {
	mu     sync.Mutex
	stacks []string
	first  chan struct{}
	once   sync.Once
	gate   <-chan struct{}
}

func newTenantReports() *tenantReports { return &tenantReports{first: make(chan struct{})} }
func (r *tenantReports) handler(mu *sync.Mutex) func() {
	return func() {
		// This callback runs synchronously on the originating panic stack.
		// Taking mu proves every adapter critical section has unwound first.
		mu.Lock()
		mu.Unlock()
		stack := string(debug.Stack())
		r.mu.Lock()
		r.stacks = append(r.stacks, stack)
		r.mu.Unlock()
		r.once.Do(func() { close(r.first) })
		if r.gate != nil {
			<-r.gate
		}
	}
}
func (r *tenantReports) check(t *testing.T, f *tenantFault, diag *tenantDiagnostics) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.stacks) == 0 {
		t.Fatal("panic handler was not invoked")
	}
	for _, stack := range r.stacks {
		if !strings.Contains(stack, "(*tenantFault).trip") {
			t.Fatal("handler lost the originating panic stack")
		}
		if strings.Contains(stack, tenantPrivate) {
			t.Fatal("handler stack exposed panic value")
		}
	}
	for site, used := range f.sites {
		if !used.Load() {
			t.Errorf("fault surface %s was not reached", site)
		}
	}
	if len(r.stacks) != len(f.sites) {
		t.Errorf("reports=%d, injected panics=%d", len(r.stacks), len(f.sites))
	}
	if f.value.formatted.Load() || strings.Contains(diag.String(), tenantPrivate) {
		t.Fatal("panic value was formatted or leaked to diagnostics")
	}
}

func tenantAwait[T any](t *testing.T, name string, fn func() T) T {
	t.Helper()
	var result T
	done := make(chan struct{})
	go func() { result = fn(); close(done) }()
	wstestutil.WaitSignal(t, name, done)
	return result
}
func tenantClose(t *testing.T, closeHost func() error) {
	t.Helper()
	// Every configured fault is one-shot. A panic is an unsuccessful attempt,
	// so only a later, genuine native join and Close can establish success.
	for attempt := 0; attempt < 4; attempt++ {
		err := tenantAwait(t, "tenant host cleanup", closeHost)
		if err == nil {
			return
		}
		if !errors.Is(err, errTenantPanic) {
			t.Fatalf("unexpected cleanup error: %v", err)
		}
	}
	t.Fatal("cleanup did not recover from one-shot panic")
}
func tenantJoined(t *testing.T, n *tenantNative) {
	t.Helper()
	if n.joined.Load() == 0 || n.closed.Load() == 0 || n.prematureClose.Load() {
		t.Fatalf("native ownership not settled: joined=%d closed=%d premature=%v", n.joined.Load(), n.closed.Load(), n.prematureClose.Load())
	}
}

func tenantFixture(t *testing.T, f *tenantFault) (*Host, *tenantNative, *tenantReports, *tenantDiagnostics) {
	t.Helper()
	dir := t.TempDir()
	n := newTenantNative(f)
	diag := &tenantDiagnostics{fault: f}
	r := newTenantReports()
	starter := wsholdergo.StartFunc(func(context.Context, wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		f.trip("Start")
		return n, nil
	})
	h := New(starter, dir, diag).(*Host)
	h.SetTenantPanicHandler(r.handler(&h.mu))
	h.SetDrain(func() { h.mu.Lock(); h.mu.Unlock(); f.trip("drain") })
	t.Cleanup(func() {
		// Release fixture resources even if a liveness assertion failed.
		n.end()
		tenantClose(t, h.CloseHost)
		h.SetTenantPanicHandler(nil)
		_ = n.out.ReadCloser.Close()
		_ = n.errOut.ReadCloser.Close()
	})
	return h, n, r, diag
}
func tenantSpec(dir, id string) wsholdergo.SpawnSpec {
	return wsholdergo.SpawnSpec{ChildID: id, Kind: "worker", Mode: "pipe", Cwd: dir,
		Argv: []string{"fake-pi", "--mux"}, Env: []string{"PI_CODING_AGENT_DIR=" + filepath.Join(dir, "slot")}}
}
func tenantStopped(t *testing.T, h *Host) {
	t.Helper()
	wstestutil.Wait(t, "host cleanup admission fence", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.closed, "waiting for CloseHost to own startup or cleanup"
	})
}
func tenantStart(t *testing.T, h *Host, id string) wsholdergo.Process {
	t.Helper()
	p, err := h.Start(context.Background(), tenantSpec(h.neutralDir, id))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Keep the fault matrix compact: getters and pipe methods run in real adapter
// workers; cleanup faults follow a Wait panic so all three pipe closes are due.
func TestTenantNativePanicSurfaces(t *testing.T) {
	for _, tc := range []struct {
		name            string
		sites           []string
		trigger, origin string
	}{
		{"stdin_accessor", []string{"Stdin"}, "none", "(*Host).run"},
		{"stdout_accessor", []string{"Stdout"}, "none", "(*Host).run"},
		{"stderr_accessor", []string{"Stderr"}, "none", "(*Host).run"},
		{"stdin_write", []string{"stdin.Write"}, "write", "writeFrames"},
		{"stdout_read", []string{"stdout.Read"}, "none", "readFrames"},
		{"stderr_read", []string{"stderr.Read"}, "none", "(*Host).run"},
		{"native_wait", []string{"Wait"}, "none", "(*Host).run"},
		{"stdin_close", []string{"Wait", "stdin.Close"}, "none", "(*Host).run"},
		{"stdout_close", []string{"Wait", "stdout.Close"}, "none", "(*Host).run"},
		{"stderr_close", []string{"Wait", "stderr.Close"}, "none", "(*Host).run"},
		{"native_signal", []string{"SignalTree"}, "exit", "(*Host).kill"},
		{"native_close", []string{"Close"}, "close", "cleanupHost"},
		{"drain_callback", []string{"drain"}, "exit", "notifyDrain"},
		{"finish_output", []string{"FinishOutput"}, "exit", "(*Host).run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTenantFault(tc.sites...)
			h, n, r, diag := tenantFixture(t, f)
			p := tenantStart(t, h, "a")
			switch tc.trigger {
			case "write":
				err := tenantAwait(t, "virtual input admission", func() error { _, err := io.WriteString(p.Stdin(), "opaque open"+"\n"); return err })
				if err != nil {
					t.Fatal(err)
				}
			case "exit":
				n.end()
			case "diagnostics":
				err := tenantAwait(t, "native stderr event", func() error {
					_, err := io.WriteString(n.diagnostics, "Authorization: Bearer "+tenantPrivate+"\n")
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				_ = n.diagnostics.Close()
			case "close":
				if err := tenantAwait(t, "first native close panic", h.CloseHost); !errors.Is(err, errTenantPanic) {
					t.Fatalf("panicking Close returned %v", err)
				}
			}
			wstestutil.WaitSignal(t, "originating panic reported", r.first)
			tenantClose(t, h.CloseHost)
			exit := tenantAwait(t, "virtual Wait after panic", p.Wait)
			if exit.Code == 0 || strings.Contains(fmt.Sprint(exit), tenantPrivate) {
				t.Fatalf("unsanitized or successful virtual exit: %+v", exit)
			}
			tenantJoined(t, n)
			if tc.name == "native_wait" && n.waitEntries.Load() != 2 {
				t.Fatalf("native Wait was not retried: %d", n.waitEntries.Load())
			}
			if tc.name == "native_close" && n.closeEntries.Load() != 2 {
				t.Fatalf("native Close was not retried: %d", n.closeEntries.Load())
			}
			if tc.name == "native_signal" && n.signals.Load() < 2 {
				t.Fatalf("native SignalTree was not retried: %d", n.signals.Load())
			}
			r.check(t, f, diag)
			r.mu.Lock()
			found := false
			for _, stack := range r.stacks {
				found = found || strings.Contains(stack, tc.origin)
			}
			r.mu.Unlock()
			if !found {
				t.Fatalf("handler lost production origin %s", tc.origin)
			}
			if _, err := h.Start(context.Background(), tenantSpec(h.neutralDir, "replacement")); err == nil {
				t.Fatal("failed tenant admitted another child")
			}
		})
	}
}

func TestTenantConcurrentCleanupKeepsSiblingLive(t *testing.T) {
	f := newTenantFault("stdout.Read")
	h, n, r, diag := tenantFixture(t, f)
	gate := make(chan struct{})
	var release sync.Once
	r.gate = gate
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	p := tenantStart(t, h, "a")
	wstestutil.WaitSignal(t, "panic callback entered", r.first)

	sibling, siblingNative, _, _ := tenantFixture(t, newTenantFault())
	live := tenantStart(t, sibling, "a")
	closeDone := make(chan struct{})
	var closeErr error
	go func() { closeErr = h.CloseHost(); close(closeDone) }()
	tenantStopped(t, h)
	// CloseHost has acquired ownership, while the originating worker is
	// causally held inside its callback. It cannot have joined that worker.
	select {
	case <-closeDone:
		t.Fatal("cleanup succeeded before panic unwound")
	default:
	}
	if n.closed.Load() != 0 {
		t.Fatal("native close preceded originating worker join")
	}
	_ = tenantStart(t, sibling, "b")
	select {
	case <-live.(*virtualProcess).done:
		t.Fatal("sibling tenant exited")
	default:
	}
	if siblingNative.signals.Load() != 0 {
		t.Fatal("sibling native process was signaled")
	}

	release.Do(func() { close(gate) })
	wstestutil.WaitSignal(t, "concurrent cleanup joined", closeDone)
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	_ = tenantAwait(t, "virtual Wait after concurrent cleanup", p.Wait)
	tenantJoined(t, n)
	r.check(t, f, diag)
	tenantClose(t, sibling.CloseHost)
	tenantJoined(t, siblingNative)
}

func TestTenantStartupPanicOwnership(t *testing.T) {
	for _, site := range []string{"Start", "PID", "returned_process"} {
		t.Run(site, func(t *testing.T) {
			var sites []string
			if site != "returned_process" {
				sites = []string{site}
			}
			f := newTenantFault(sites...)
			gate := make(chan struct{})
			var release sync.Once
			f.gate = gate
			h, n, r, diag := tenantFixture(t, f)
			t.Cleanup(func() { release.Do(func() { close(gate) }) })
			entered := f.fired
			var barrier chan struct{}
			if site == "returned_process" {
				entered = make(chan struct{})
			}
			h.native = wsholdergo.StartFunc(func(context.Context, wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
				h.mu.Lock()
				barrier = h.starting
				h.mu.Unlock()
				if site == "returned_process" {
					close(entered)
					<-gate
				}
				f.trip("Start")
				return n, nil
			})
			startDone := make(chan struct{})
			var process wsholdergo.Process
			var startErr error
			go func() {
				process, startErr = h.Start(context.Background(), tenantSpec(h.neutralDir, "a"))
				close(startDone)
			}()
			wstestutil.WaitSignal(t, "native startup boundary", entered)
			if barrier == nil {
				t.Fatal("native startup has no ownership barrier")
			}
			closeDone := make(chan struct{})
			closeEntered := make(chan struct{})
			var closeErr error
			go func() { close(closeEntered); closeErr = h.CloseHost(); close(closeDone) }()
			wstestutil.WaitSignal(t, "concurrent CloseHost entered", closeEntered)
			// Pi obtains PID while newProcess holds mu. The competing close
			// cannot take that lock until the injected panic unwinds it.
			if site != "PID" {
				tenantStopped(t, h)
			}
			select {
			case <-barrier:
				t.Fatal("startup barrier settled while native operation was blocked")
			default:
			}
			select {
			case <-closeDone:
				t.Fatal("CloseHost missed pending startup ownership")
			default:
			}
			if n.closed.Load() != 0 {
				t.Fatal("native cleanup preceded startup ownership")
			}
			release.Do(func() { close(gate) })
			wstestutil.WaitSignal(t, "startup finished unwinding", startDone)
			wstestutil.WaitSignal(t, "native startup barrier settled", barrier)
			wstestutil.WaitSignal(t, "startup cleanup finished", closeDone)
			if closeErr != nil {
				t.Fatal(closeErr)
			}
			if process != nil || startErr == nil {
				t.Fatal("startup escaped a closed or failed tenant")
			}
			if site != "returned_process" {
				if !errors.Is(startErr, errTenantPanic) {
					t.Fatalf("unsanitized startup error: %v", startErr)
				}
				r.check(t, f, diag)
			}
			if site == "Start" {
				if n.waitEntries.Load() != 0 || n.closeEntries.Load() != 0 {
					t.Fatal("starter panic invented native ownership")
				}
			} else {
				tenantJoined(t, n)
			}
		})
	}
}

func TestTenantRegistrationLifetime(t *testing.T) {
	dir := t.TempDir()
	f := newTenantFault("Start")
	diag := &tenantDiagnostics{fault: f}
	starter := wsholdergo.StartFunc(func(context.Context, wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		f.trip("Start")
		return nil, errors.New("unexpected second native start")
	})
	h := New(starter, dir, diag).(*Host)
	t.Cleanup(func() { tenantClose(t, h.CloseHost) })
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = h.Start(context.Background(), tenantSpec(dir, "standalone"))
	}()
	if recovered != &f.value {
		t.Fatal("pre-registration panic was swallowed or replaced")
	}

	f.sites["Start"].Store(false)
	r := newTenantReports()
	h.SetTenantPanicHandler(r.handler(&h.mu))
	p, err := h.Start(context.Background(), tenantSpec(dir, "hosted"))
	if p != nil || !errors.Is(err, errTenantPanic) {
		t.Fatalf("hosted startup panic returned %v", err)
	}
	r.check(t, f, diag)
	tenantClose(t, h.CloseHost)
	h.SetTenantPanicHandler(nil)
	f.sites["Start"].Store(false)
	if h.tenantCall(func() { f.trip("Start") }) {
		t.Fatal("late panic reported success")
	}
	r.mu.Lock()
	count := len(r.stacks)
	r.mu.Unlock()
	if count != 1 || f.value.formatted.Load() {
		t.Fatal("unregistration retained callback or formatted panic")
	}
}

// Drive the exact callbacks installed by production AfterFunc sites with an
// injected clock. This tests unwind/drain boundaries without wall-clock waits.
type tenantCallbackClock struct {
	elapsed, due time.Duration
	callback     func()
}

func (c *tenantCallbackClock) advance(d time.Duration) {
	c.elapsed += d
	if c.callback != nil && c.elapsed >= c.due {
		fn := c.callback
		c.callback = nil
		fn()
	}
}
func TestTenantTimerCallbackPanics(t *testing.T) {
	for _, name := range []string{"closeExpired", "writeExpired"} {
		t.Run(name, func(t *testing.T) {
			f := newTenantFault("drain")
			h, n, r, diag := tenantFixture(t, f)
			p := tenantStart(t, h, "a")
			clock := tenantCallbackClock{due: time.Second, callback: p.(*virtualProcess).closeExpired}
			if name == "writeExpired" {
				clock.due = 10 * time.Second
				clock.callback = h.writeExpired
			}
			done := make(chan struct{})
			go func() { clock.advance(clock.due); close(done) }()
			wstestutil.WaitSignal(t, "timer panic callback unwound", done)
			wstestutil.WaitSignal(t, "timer drain publication", h.drained)
			tenantClose(t, h.CloseHost)
			wstestutil.WaitSignal(t, "timer workers joined", h.joined)
			exit := tenantAwait(t, "timer virtual Wait", p.Wait)
			if exit.Code == 0 || strings.Contains(exit.Reason, tenantPrivate) {
				t.Fatalf("timer exit: %+v", exit)
			}
			r.check(t, f, diag)
			r.mu.Lock()
			stack := r.stacks[0]
			r.mu.Unlock()
			if !strings.Contains(stack, name) {
				t.Fatal("panic callback lost timer origin")
			}
			tenantJoined(t, n)
		})
	}
}
