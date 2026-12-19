package wsholdergo

import (
	"io"
	"runtime"
	"strings"
	"sync"
	"time"
)

const tenantPanicCooldown = 30 * time.Second

type tenantCooldown struct {
	until time.Time
}

// This metadata is independent of both the sharing LRU and resident tenants.
// Full tables fail closed via one bounded overflow deadline, never by evicting
// a still-live fence. Each entry owns just one injected-clock expiry callback.
func (s *Service) quarantineTenantKeyLocked(key ShardKey) {
	until := s.opts.Clock.Now().Add(tenantPanicCooldown)
	if s.tenantCooldowns == nil {
		s.tenantCooldowns = make(map[ShardKey]*tenantCooldown)
	}
	if c := s.tenantCooldowns[key]; c != nil {
		c.until = until
	} else if len(s.tenantCooldowns) < maxTenantResidents {
		c = &tenantCooldown{until: until}
		s.tenantCooldowns[key] = c
		s.expireTenantCooldownLocked(key, c)
	} else {
		s.tenantCooldownOverflow = until
	}
	for el := s.tenantBuilding.Front(); el != nil; el = el.Next() {
		if b := el.Value.(*tenantAdmission); b.key == key {
			b.drained = true
		}
	}
}

func (s *Service) expireTenantCooldownLocked(key ShardKey, c *tenantCooldown) {
	s.opts.Clock.AfterFunc(c.until.Sub(s.opts.Clock.Now()), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.tenantCooldowns[key] != c {
			return
		}
		if s.opts.Clock.Now().Before(c.until) {
			s.expireTenantCooldownLocked(key, c)
			return
		}
		delete(s.tenantCooldowns, key)
	})
}

func (s *Service) tenantKeyCoolingLocked(key ShardKey) bool {
	now := s.opts.Clock.Now()
	return now.Before(s.tenantCooldownOverflow) ||
		s.tenantCooldowns[key] != nil && now.Before(s.tenantCooldowns[key].until)
}

// All mutable guard state is protected by Core.mu. No adapter call holds it.
type tenantPanicGuard struct {
	core    *Service
	key     ShardKey
	tenant  *Service
	starter *tenantStarter
	failed  bool
	fault   chan struct{}
}

// fail is also the adapter's no-argument callback. Capture the originating
// stack before returning from recover; runtime.Stack/debug.Stack include panic
// arguments and filesystem paths and must never be used here.
func (g *tenantPanicGuard) fail() {
	var pcs [48]uintptr
	n := runtime.Callers(2, pcs[:])
	g.core.mu.Lock()
	if g.failed {
		g.core.mu.Unlock()
		return
	}
	g.failed = true
	close(g.fault)
	g.core.quarantineTenantKeyLocked(g.key)
	g.quarantineLocked()
	g.core.mu.Unlock()

	// Cleanup starts before diagnostics: even a broken diagnostics writer must
	// not prevent CloseHost from releasing a virtual Wait or blocked stream.
	go g.cleanup()
	g.logStack(pcs[:n])
}

func (g *tenantPanicGuard) quarantineLocked() {
	t := g.tenant
	if t == nil || t.state == "closed" {
		return
	}
	t.shutdownFence = true
	t.invalidateReservationsLocked()
	t.enterDrainLocked()
	if t.idleAt.IsZero() {
		t.resetIdleLocked()
	}
	t.scheduleLocked()
	t.maybeCloseLocked()
}

func (g *tenantPanicGuard) isFailed() bool {
	g.core.mu.Lock()
	defer g.core.mu.Unlock()
	return g.failed
}

func (s *Service) tenantStateLocked() string {
	if s.tenantPanic != nil && s.tenantPanic.failed {
		return "quarantined"
	}
	return s.state
}

func (g *tenantPanicGuard) cleanup() {
	// CloseHost may initially fail or panic. Retain ownership and retry on the
	// service clock; never turn recovery into a synthetic successful cleanup.
	for delay := time.Second; ; delay = min(2*delay, tenantPanicCooldown) {
		if err := g.starter.CloseHost(); err == nil {
			return
		}
		ready := make(chan struct{})
		g.core.opts.Clock.AfterFunc(delay, func() { close(ready) })
		<-ready
	}
}

func (g *tenantPanicGuard) logStack(pcs []uintptr) {
	defer func() { _ = recover() }() // diagnostics are outside the trust boundary too
	if g.core.opts.ShardDiagnostics == nil {
		return
	}
	var out strings.Builder
	out.WriteString("tenant adapter panic quarantined\n")
	frames := runtime.CallersFrames(pcs)
	for {
		frame, more := frames.Next()
		// Function identifiers alone are safe; never stringify panic values,
		// adapter errors, arguments, frame.File or a full runtime stack.
		if frame.Function != "" {
			out.WriteString(frame.Function)
			out.WriteByte('\n')
		}
		if !more {
			break
		}
	}
	// io.Writer does not promise concurrent safety (e.g. bytes.Buffer).
	// Keep this lock separate from Core.mu and acquire it only after fencing
	// admission and scheduling cleanup, so a stalled sink cannot pin Core.
	g.core.tenantDiagnosticMu.Lock()
	defer g.core.tenantDiagnosticMu.Unlock()
	_, _ = io.WriteString(g.core.opts.ShardDiagnostics, out.String())
}

func tenantValue[T any](g *tenantPanicGuard, fallback T, call func() T) (v T) {
	v = fallback
	defer func() {
		if recover() != nil {
			g.fail()
			v = fallback
		}
	}()
	return call()
}

func tenantAdapterError() error {
	return &Error{Code: "tenant_quarantined", Message: "tenant adapter operation failed"}
}

func tenantOperation(g *tenantPanicGuard, call func() error) error {
	return tenantValue(g, tenantAdapterError(), func() error {
		if err := call(); err != nil {
			if e, ok := err.(*Error); ok && e.Code == "unsupported_signal" {
				return refusal("unsupported_signal", "tenant does not support signal")
			}
			// Adapter error strings can contain request payloads and credentials.
			return &Error{Code: "process", Message: "tenant adapter operation failed"}
		}
		return nil
	})
}

// Host cleanup is coalesced without holding any mutex during adapter work.
// A panic callback can schedule cleanup even from inside CloseHost itself.
type tenantHostClose struct {
	done chan struct{}
	err  error
}

type tenantStarter struct {
	raw    ShardStarter
	guard  *tenantPanicGuard
	mu     sync.Mutex
	close  *tenantHostClose
	closed bool
	done   chan struct{}
}

func (s *tenantStarter) SetDrain(fn func()) {
	if s.raw == nil {
		return
	}
	tenantValue(s.guard, false, func() bool { s.raw.SetDrain(fn); return true })
}

func (s *tenantStarter) CloseHost() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	if a := s.close; a != nil {
		s.mu.Unlock()
		<-a.done
		return a.err
	}
	a := &tenantHostClose{done: make(chan struct{})}
	s.close = a
	s.mu.Unlock()
	a.err = tenantOperation(s.guard, func() error {
		if s.raw == nil {
			return nil
		}
		return s.raw.CloseHost()
	})
	if a.err == nil && s.raw != nil {
		// Unregistration is guarded as well; it cannot undo successful host
		// cleanup, but any panic must still quarantine the tenant.
		tenantValue(s.guard, false, func() bool {
			if r, ok := s.raw.(TenantPanicHandlerSetter); ok {
				r.SetTenantPanicHandler(nil)
			}
			return true
		})
	}
	s.mu.Lock()
	s.closed = a.err == nil
	if s.closed {
		close(s.done)
	}
	s.close = nil
	close(a.done)
	s.mu.Unlock()
	return a.err
}
