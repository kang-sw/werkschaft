package wsfspipe

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

const (
	reasonInputLimit  = "input_limit"
	reasonOpenLimit   = "open_limit"
	reasonOutputLimit = "output_limit"
	reasonTimeout     = "timeout"
	reasonCancelled   = "cancelled"
	reasonHeapLimit   = "heap_limit"
	reasonSpecialFile = "special_file"
)

var errGuardDenied = errors.New("filesystem access refused")
var errInputLimit = errors.New("input_limit")
var errOpenLimit = errors.New("open_limit")
var errSpecialFile = errors.New("special_file")

// invocation owns all resources, including transient Stat and ReadDir handles.
// Callers join their command stages before finish. Guard and Report callbacks
// must return promptly and must not reenter the invocation.
type invocation struct {
	ctx            context.Context
	cancel         context.CancelFunc
	vfs            VFS
	stdout, stderr io.Writer

	callbacks sync.Mutex
	guard     Guard
	report    func(string)

	mu        sync.Mutex
	failed    bool
	finished  bool
	openCount int // includes reservations whose OS open has not returned
	handles   map[*os.File]struct{}

	inputMu  sync.Mutex
	input    int
	dirBytes int // independent metadata budget; does not consume file content

	output       *pipeOutput
	stop, joined chan struct{}
	finishOnce   sync.Once
	result       Result
}

var _ Budget = (*invocation)(nil)

func newInvocation(parent context.Context, opts Options) (*invocation, error) {
	return newInvocationWithWatchdog(parent, opts, heapWatchOptions{})
}

// The options are invocation-local injection points, never mutable global hooks.
func newInvocationWithWatchdog(parent context.Context, opts Options, watch heapWatchOptions) (*invocation, error) {
	if opts.Timeout < 0 || opts.Timeout > MaxTimeout {
		return nil, errors.New("invalid pipeline timeout")
	}
	if opts.Guard == nil || nilGuard(opts.Guard) {
		return nil, errors.New("pipeline guard required")
	}
	dir := opts.Dir
	dir = NativePath(dir)
	// Abs/Join/Clean would erase link/.. before the guard and OS see it.
	if !filepath.IsAbs(dir) || strings.IndexByte(dir, 0) >= 0 {
		return nil, errors.New("pipeline cwd must be absolute")
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	i := &invocation{
		ctx: ctx, cancel: cancel, guard: opts.Guard, report: opts.Report,
		handles: make(map[*os.File]struct{}),
		stop:    make(chan struct{}), joined: make(chan struct{}),
	}
	i.output = &pipeOutput{inv: i}
	i.stdout = outputWriter{output: i.output}
	i.stderr = outputWriter{output: i.output, stderr: true}
	v := &guardedVFS{inv: i, dir: dir}
	i.vfs = v
	f, info, _, err := v.openChecked(dir)
	if err == nil {
		if !info.IsDir() {
			err = errors.New("pipeline cwd must be a directory")
		}
		i.closeHandle(f)
	}
	if err != nil {
		cancel()
		i.closeHandles()
		return nil, err
	}
	now := watch.now
	if now == nil {
		now = time.Now
	}
	w := newHeapWatchdog(watch, now())
	go i.watch(watch, w)
	return i, nil
}

func nilGuard(g Guard) bool {
	v := reflect.ValueOf(g)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}

// Fail latches the first runtime failure. Guard refusals use an empty reason:
// the guard already emitted its own diagnostic while holding callbacks.
func (i *invocation) Fail(reason string) {
	i.mu.Lock()
	first := !i.failed && !i.finished
	if first {
		i.failed = true
	}
	i.mu.Unlock()
	if !first {
		return
	}
	i.cancel()
	if reason != "" && i.report != nil {
		// Budget callers supply codes, never errors containing host data.
		if !ValidReasonCode(reason) {
			reason = "runtime_refused"
		}
		i.callbacks.Lock()
		i.report(reason)
		i.callbacks.Unlock()
	}
}

// ValidReasonCode reports whether reason is a bounded, stable diagnostic code.
// Codes are deliberately ASCII-only so callers never expose arbitrary error
// text through the structured diagnostic channel.
func ValidReasonCode(reason string) bool {
	if len(reason) > 64 || len(reason) == 0 {
		return false
	}
	for _, c := range reason {
		if c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func (i *invocation) observeCancellation() {
	if err := i.ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			i.Fail(reasonTimeout)
		} else {
			i.Fail(reasonCancelled)
		}
	}
}

func (i *invocation) active() error {
	if err := i.ctx.Err(); err != nil {
		i.observeCancellation()
		return err
	}
	i.mu.Lock()
	finished := i.finished
	i.mu.Unlock()
	if finished {
		return os.ErrClosed
	}
	return nil
}

func (i *invocation) reserveHandle() error {
	if err := i.active(); err != nil {
		return err
	}
	i.mu.Lock()
	full := i.openCount >= MaxOpen
	if !full {
		i.openCount++
	}
	i.mu.Unlock()
	if full {
		i.Fail(reasonOpenLimit)
		return errOpenLimit
	}
	return nil
}

func (i *invocation) releaseReservation() {
	i.mu.Lock()
	i.openCount--
	i.mu.Unlock()
}

func (i *invocation) trackHandle(f *os.File) error {
	i.mu.Lock()
	if i.finished || i.ctx.Err() != nil {
		err := i.ctx.Err()
		if err == nil {
			err = os.ErrClosed
		}
		i.mu.Unlock()
		f.Close()
		i.releaseReservation()
		return err
	}
	i.handles[f] = struct{}{}
	i.mu.Unlock()
	return nil
}

// Closing shares the callback lock: CheckOpened may use File.Fd directly,
// whose lifetime must extend through the callback. Slots remain reserved until
// the actual Close returns, including concurrent cancellation cleanup.
func (i *invocation) closeHandle(f *os.File) error {
	i.callbacks.Lock()
	defer i.callbacks.Unlock()
	i.mu.Lock()
	_, tracked := i.handles[f]
	i.mu.Unlock()
	if !tracked {
		return nil
	}
	err := f.Close()
	i.mu.Lock()
	delete(i.handles, f)
	i.openCount--
	i.mu.Unlock()
	return err
}

func (i *invocation) closeHandles() {
	i.callbacks.Lock()
	defer i.callbacks.Unlock()
	i.mu.Lock()
	files := make([]*os.File, 0, len(i.handles))
	for f := range i.handles {
		files = append(files, f)
	}
	i.mu.Unlock()
	for _, f := range files {
		f.Close()
		i.mu.Lock()
		delete(i.handles, f)
		i.openCount--
		i.mu.Unlock()
	}
}

func (i *invocation) finish(status int) Result {
	i.finishOnce.Do(func() {
		close(i.stop)
		<-i.joined
		i.observeCancellation()
		out, errOut, truncated := i.output.snapshot()
		if truncated {
			i.Fail(reasonOutputLimit)
		}
		i.mu.Lock()
		i.finished = true
		failed := i.failed
		i.mu.Unlock()
		i.cancel()
		i.closeHandles()
		if status == 0 && failed {
			status = 1
		}
		i.result = Result{Stdout: out, Stderr: errOut, ExitCode: status, Truncated: truncated}
	})
	return i.result
}
