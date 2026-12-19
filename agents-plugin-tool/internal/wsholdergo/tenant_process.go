package wsholdergo

import (
	"context"
	"errors"
	"io"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// The wrapper exists only for virtual tenant processes. Optional interfaces
// have inert fallbacks when absent; native Core/PTY/standalone processes are
// never wrapped.
type tenantProcess struct {
	raw   Process
	guard *tenantPanicGuard
}

func (s *tenantStarter) Start(ctx context.Context, spec SpawnSpec) (Process, error) {
	if s.guard.isFailed() {
		return nil, tenantAdapterError()
	}
	type result struct {
		p   Process
		err error
	}
	r := tenantValue(s.guard, result{err: tenantAdapterError()}, func() result {
		p, err := s.raw.Start(ctx, spec)
		if err != nil {
			return result{err: &Error{Code: "process", Message: "tenant adapter launch failed"}}
		}
		return result{p: p}
	})
	if r.err != nil {
		return nil, r.err
	}
	if r.p == nil {
		s.guard.fail()
		return nil, tenantAdapterError()
	}
	// Even if the tenant failed concurrently with Start, keep this admitted
	// process owned until its waiter, streams and host cleanup have joined.
	return &tenantProcess{raw: r.p, guard: s.guard}, nil
}

func (p *tenantProcess) PID() int {
	return tenantValue(p.guard, 0, p.raw.PID)
}
func (p *tenantProcess) Stdin() io.WriteCloser {
	raw := tenantValue[io.WriteCloser](p.guard, nil, p.raw.Stdin)
	return &tenantInput{raw: raw, guard: p.guard}
}
func (p *tenantProcess) Stdout() io.ReadCloser {
	raw := tenantValue[io.ReadCloser](p.guard, nil, p.raw.Stdout)
	return &tenantOutput{raw: raw, guard: p.guard}
}
func (p *tenantProcess) Stderr() io.ReadCloser {
	raw := tenantValue[io.ReadCloser](p.guard, nil, p.raw.Stderr)
	return &tenantOutput{raw: raw, guard: p.guard}
}
func (p *tenantProcess) Wait() ExitStatus {
	exit := tenantValue(p.guard, ExitStatus{Code: -1, Reason: "tenant_panic"}, p.raw.Wait)
	if p.guard.isFailed() {
		// A failed adapter's exit diagnostics are untrusted, including a
		// recovered panic value embedded by adapter-local cleanup.
		return ExitStatus{Code: -1, Reason: "tenant_panic"}
	}
	return exit
}
func (p *tenantProcess) SignalTree(signal string) error {
	return tenantOperation(p.guard, func() error { return p.raw.SignalTree(signal) })
}
func (p *tenantProcess) StopShardSession() error {
	stopper, ok := p.raw.(ShardSessionStopper)
	if !ok {
		return refusal("unsupported_operation", "tenant cannot confirm shard session disposal")
	}
	// Preserve only the close deadline signal across the adapter boundary.
	// Keep error inspection inside the panic guard and redact other errors.
	return tenantValue(p.guard, tenantAdapterError(), func() error {
		err := stopper.StopShardSession()
		if errors.Is(err, wsholder.ErrShardCloseExpired) {
			return wsholder.ErrShardCloseExpired
		}
		if err != nil {
			return &Error{Code: "process", Message: "tenant adapter operation failed"}
		}
		return nil
	})
}
func (p *tenantProcess) Close() error {
	err := tenantOperation(p.guard, p.raw.Close)
	if err != nil && p.guard.isFailed() {
		// Readers, input and the single waiter have already joined when the
		// runtime calls Close. A successful whole-host join then discharges
		// real tree ownership even if virtual Close itself is broken.
		p.guard.starter.mu.Lock()
		closed := p.guard.starter.closed
		p.guard.starter.mu.Unlock()
		if closed {
			return nil
		}
	}
	return err
}
func (p *tenantProcess) Resize(rows, cols int) error {
	if r, ok := p.raw.(ProcessResizer); ok {
		return tenantOperation(p.guard, func() error { return r.Resize(rows, cols) })
	}
	return refusal("unsupported_operation", "tenant does not support resize")
}
func (p *tenantProcess) FinishOutput() {
	if f, ok := p.raw.(ProcessOutputFinisher); ok {
		tenantValue(p.guard, false, func() bool { f.FinishOutput(); return true })
	}
}
func (p *tenantProcess) CleanupReady() <-chan struct{} {
	ready := tenantValue[<-chan struct{}](p.guard, nil, func() <-chan struct{} {
		if n, ok := p.raw.(CleanupNotifier); ok {
			return n.CleanupReady()
		}
		return nil
	})
	if !p.guard.isFailed() {
		return ready
	}
	// The panic cleanup loop retries real CloseHost on the injected clock.
	// Its successful join releases broken virtual Close without polling or
	// relying on an optional notifier that may have panicked too.
	return p.guard.starter.done
}
func (p *tenantProcess) PayloadPIDs() <-chan int {
	out := make(chan int, 1)
	raw := tenantValue[<-chan int](p.guard, nil, func() <-chan int {
		if n, ok := p.raw.(PayloadPIDNotifier); ok {
			return n.PayloadPIDs()
		}
		return nil
	})
	if raw == nil {
		close(out)
		return out
	}
	go func() {
		defer close(out)
		for {
			select {
			case pid, ok := <-raw:
				if !ok {
					return
				}
				if pid > 0 {
					out <- pid
					return
				}
			case <-p.guard.fault:
				return
			}
		}
	}()
	return out
}

type tenantInput struct {
	raw   io.WriteCloser
	guard *tenantPanicGuard
}

func (w *tenantInput) Write(b []byte) (int, error) {
	type result struct {
		n   int
		err error
	}
	r := tenantValue(w.guard, result{err: tenantAdapterError()}, func() result {
		if w.raw == nil {
			return result{err: io.ErrClosedPipe}
		}
		n, err := w.raw.Write(b)
		if err != nil {
			err = io.ErrClosedPipe
		}
		return result{n, err}
	})
	return r.n, r.err
}
func (w *tenantInput) Close() error {
	return tenantOperation(w.guard, func() error {
		if w.raw == nil {
			return nil
		}
		return w.raw.Close()
	})
}

type tenantOutput struct {
	raw   io.ReadCloser
	guard *tenantPanicGuard
}

func (r *tenantOutput) Read(b []byte) (int, error) {
	type result struct {
		n   int
		err error
	}
	v := tenantValue(r.guard, result{err: io.EOF}, func() result {
		if r.raw == nil {
			return result{err: io.EOF}
		}
		n, err := r.raw.Read(b)
		if err != nil {
			err = io.EOF
		}
		return result{n, err}
	})
	return v.n, v.err
}
func (r *tenantOutput) Close() error {
	return tenantOperation(r.guard, func() error {
		if r.raw == nil {
			return nil
		}
		return r.raw.Close()
	})
}
