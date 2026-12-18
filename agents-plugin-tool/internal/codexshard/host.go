package codexshard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

const (
	// Match wsagent.maxLineBytes for thread/read recovery with includeTurns.
	maxHostLine   = 64 << 20
	maxInputBytes = 8 << 20
	maxInputLines = 64
	// Keep space for a full shard of declines and unsubscribes even when
	// client writes have stopped for backpressure.
	controlLines = maxPending + maxChildren
	controlBytes = 1 << 20
)

var errLaunch = errors.New("codexshard: invalid shared app-server launch")

// New returns a lazy, single-generation app-server host. The holder owns
// admission and retirement. A dead generation never starts another process.
func New(native wsholdergo.Starter, neutralDir string, diagnostics io.Writer, version string) wsholdergo.ShardStarter {
	h := &host{
		native: native, dir: neutralDir, diagnostics: diagnostics,
		router: newRouter(version), children: make(map[string]*process),
		written: make(chan struct{}),
	}
	h.inputReady = sync.NewCond(&h.mu)
	h.space = sync.NewCond(&h.mu)
	return h
}

type host struct {
	tenantPanic tenantPanicBoundary
	native      wsholdergo.Starter
	dir         string
	diagnostics io.Writer

	// mu orders router transitions and queue publication together. No
	// physical I/O or holder callbacks run under it.
	mu                          sync.Mutex
	router                      *router
	children                    map[string]*process
	drain                       func()
	starting, failing, cleaning chan struct{}
	stopped                     bool
	proc                        wsholdergo.Process
	pid                         int
	identity                    [32]byte

	input                         frames
	inputReady, space             *sync.Cond
	written, stdoutDone, reported chan struct{}
	pumps                         sync.WaitGroup
	killed                        bool // owned by failure cleanup, then successive CloseHost attempts
}

func (h *host) SetDrain(drain func()) {
	h.mu.Lock()
	h.drain = drain
	h.mu.Unlock()
}

func launchSpec(s wsholdergo.SpawnSpec, dir string) (wsholdergo.SpawnSpec, error) {
	var spec wsholdergo.SpawnSpec
	if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) || s.ChildID == "" || len(s.ChildID) > maxIDBytes ||
		s.HTTP2Capture != nil || s.Coalesce || s.Mode != "" && s.Mode != "pipe" ||
		s.Kind != "" && s.Kind != "worker" && s.Kind != "lead" || s.Env == nil {
		return spec, errLaunch
	}
	// The Windows npm shim may supply a script path before app-server.
	n := len(s.Argv)
	if n < 4 || n > 5 || n == 5 && !filepath.IsAbs(s.Argv[1]) || !slices.Equal(s.Argv[n-3:], []string{"app-server", "-c", "thread_unload_delay_secs=0"}) {
		return spec, errLaunch
	}
	for _, arg := range s.Argv[:n-3] {
		if arg == "" || strings.ContainsRune(arg, 0) || strings.HasPrefix(arg, "-") {
			return spec, errLaunch
		}
	}
	env := make([]string, 0, len(s.Env))
	seen := make(map[string]bool)
	for _, entry := range s.Env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" || strings.ContainsRune(entry, 0) {
			return spec, errLaunch
		}
		upper := strings.ToUpper(key)
		if upper == "WS_MCP_SESSION_TOKEN" || upper == "PWD" || strings.HasPrefix(upper, "WS_HOSTED_SESSION") {
			continue
		}
		if upper == "GODEBUG" && strings.Contains(strings.ToLower(value), "http2debug") ||
			upper == "RUST_LOG" && strings.Contains(strings.ToLower(value), "trace") {
			return spec, errLaunch
		}
		if runtime.GOOS == "windows" {
			key = upper
		}
		if seen[key] {
			return spec, errLaunch
		}
		seen[key] = true
		env = append(env, key+"="+value)
	}
	slices.Sort(env)
	return wsholdergo.SpawnSpec{
		Argv: slices.Clone(s.Argv), Env: env, Cwd: filepath.Clean(dir), Mode: "pipe", Kind: "worker",
	}, nil
}

func (h *host) Start(ctx context.Context, s wsholdergo.SpawnSpec) (process wsholdergo.Process, err error) {
	var ownedStart chan struct{}
	defer func() { h.finishStart(ownedStart) }()
	defer h.recoverTenantError(&err)
	lock := tenantLock{mu: &h.mu}
	defer lock.release()

	spec, err := launchSpec(s, h.dir)
	if err != nil || h.native == nil {
		return nil, errLaunch
	}
	// Neither list admits NUL or empty entries. Retain only the fingerprint.
	id := sha256.Sum256([]byte(strings.Join(spec.Argv, "\x00") + "\x00\x00" + strings.Join(spec.Env, "\x00")))
	lock.Lock()
	for h.starting != nil && !h.stopped {
		ready := h.starting
		lock.Unlock()
		select {
		case <-ready:
		case <-ctx.Done():
		}
		lock.Lock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if h.stopped {
		return nil, io.ErrClosedPipe
	}
	if h.proc == nil {
		ownedStart = make(chan struct{})
		h.starting = ownedStart
		lock.Unlock()
		proc, err := h.native.Start(ctx, spec)
		lock.Lock()
		if err != nil {
			return nil, err
		}
		// Even if CloseHost raced Start it must join this exact process.
		h.proc, h.identity = proc, id
		h.stdoutDone = make(chan struct{})
		h.reported = make(chan struct{})
		h.pumps.Add(4)
		pumpsStarted := false
		defer func() {
			if !pumpsStarted {
				h.startPumps(proc)
			}
		}()
		lock.Unlock()
		pid := proc.PID()
		lock.Lock()
		h.pid = pid
		h.startPumps(proc)
		pumpsStarted = true
		if h.stopped {
			return nil, io.ErrClosedPipe
		}
	}
	if id != h.identity {
		return nil, errors.New("codexshard: launch differs from shared host")
	}
	if h.children[s.ChildID] != nil || len(h.children) >= maxChildren {
		return nil, errCapacity
	}
	p := newProcess(h, s.ChildID)
	h.children[p.id] = p
	h.router.add(p.id)
	return p, nil
}

func (h *host) dispatchLocked(routes []route) {
	for _, r := range routes {
		if r.child == "" {
			if h.stopped {
				continue // No control writes while draining a failed host.
			}
			if !h.input.push(r.line, maxInputLines+controlLines, maxInputBytes+controlBytes) {
				// Losing a control frame would desynchronize router and server.
				h.failLocked("host_stdin_overflow", -1)
				return
			}
			h.inputReady.Signal()
		} else if p := h.children[r.child]; p != nil && !p.stdout.closed {
			if h.stopped && h.router.children[p.id] == nil {
				continue
			}
			if !p.output.push(r.line) {
				if h.stopped {
					// Drop subsequent frames after a gap, but leave exit
					// publication to the failure owner.
					h.router.stop(p.id)
					continue
				}
				p.stopLocked(wsholdergo.ExitStatus{Code: -1, Reason: "output_overflow"})
			} else {
				p.ready.Signal()
			}
		}
	}
}

func (h *host) writeInput(proc wsholdergo.Process) {
	defer h.pumps.Done()
	defer close(h.written)
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	in := proc.Stdin()
	defer func() { lock.release(); _ = in.Close() }()
	for {
		lock.Lock()
		for len(h.input.lines) == 0 && !h.stopped {
			h.inputReady.Wait()
		}
		if len(h.input.lines) == 0 {
			lock.Unlock()
			return
		}
		line := h.input.pop()
		h.space.Broadcast()
		lock.Unlock()
		for len(line) != 0 {
			n, err := in.Write(line)
			if err != nil || n <= 0 {
				lock.Lock()
				h.failLocked("host_stdin_failed", -1)
				lock.Unlock()
				return
			}
			line = line[n:]
		}
	}
}

// Borrow the reader's buffer for ordinary lines. Assemble longer lines only
// for this call so an occasional large reply cannot pin a grown scanner buffer.
func readHostLine(r *bufio.Reader, limit int) ([]byte, bool) {
	var buf bytes.Buffer
	for {
		part, more, err := r.ReadLine()
		if err != nil {
			// A final unterminated line may end exactly on a buffer boundary.
			return buf.Bytes(), err == io.EOF && buf.Len() != 0
		}
		if len(part) > limit-buf.Len() {
			return nil, false
		}
		if !more && buf.Len() == 0 {
			return part, true
		}
		buf.Write(part)
		if !more {
			return buf.Bytes(), true
		}
	}
}

func (h *host) readOutput(proc wsholdergo.Process) {
	defer h.pumps.Done()
	defer close(h.stdoutDone)
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	src := &io.LimitedReader{R: proc.Stdout()}
	reader := bufio.NewReaderSize(src, 64<<10)
	for {
		// Fail an unterminated overrun without waiting for another full
		// fragment. Allow CRLF and count any bytes already read ahead.
		src.N = int64(maxHostLine + 2 - reader.Buffered())
		line, ok := readHostLine(reader, maxHostLine)
		if !ok {
			break
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		lock.Lock()
		// A failed host rejects input immediately, but its router remains
		// available for buffered replies until finishLocked publishes exits.
		if h.router == nil {
			lock.Unlock()
			return
		}
		routes, err := h.router.fromHost(line)
		if err != nil {
			h.failLocked("host_protocol_error", -1)
			lock.Unlock()
			return
		}
		h.dispatchLocked(routes)
		lock.Unlock()
	}
	// EOF without Wait is also fatal. A live root with no output pipe
	// can never finish any outstanding request.
	lock.Lock()
	h.failLocked("host_stdout_closed", -1)
	lock.Unlock()
}

func (h *host) readDiagnostics(proc wsholdergo.Process) {
	defer close(h.reported)
	released := false
	defer func() {
		if !released {
			h.pumps.Done()
		}
	}()
	defer h.recoverTenant()
	// Even an unterminated fragment can contain a token. Drain raw bytes
	// without retaining them and emit at most one metadata line per host.
	n, _ := io.Copy(io.Discard, proc.Stderr())
	// A blocked diagnostics sink must never keep ownership handles open.
	h.pumps.Done()
	released = true
	if n > 0 && h.diagnostics != nil {
		_, _ = io.WriteString(h.diagnostics, "codexshard: shared app-server stderr suppressed\n")
	}
}

func (h *host) wait(proc wsholdergo.Process) {
	defer h.pumps.Done()
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	var exit wsholdergo.ExitStatus
	if !h.tenantCall(func() { exit = proc.Wait() }) {
		h.tenantPanic.waitFailed.Store(true)
		return
	}
	lock.Lock()
	h.failLocked("host_exited", exit.Code)
	lock.Unlock()
}

func (h *host) stopLocked() {
	h.stopped = true
	h.inputReady.Broadcast()
	h.space.Broadcast()
}

// Fence admissions and input immediately. Only the first failure owns
// publication, even if Stop, EOF or CloseHost races the drain callback.
func (h *host) failLocked(reason string, code int) {
	if h.stopped {
		return
	}
	h.stopLocked()
	h.input = frames{}
	if code == 0 {
		code = -1
	}
	h.failing = make(chan struct{})
	drain := h.drain
	go func() {
		defer close(h.failing)
		defer func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.finishLocked(reason, code)
		}()
		defer h.recoverTenant()
		if drain != nil {
			h.tenantCall(drain)
		}
		// Wait and a broken stdin can both precede the last stdout read.
		// Signal descendants now, but keep the reader open for buffered
		// frames. Bound inherited pipes as in the dedicated holder. Neither
		// a blocked stdin write nor diagnostics participates in this wait.
		err := h.tenantError(h.killTree)
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-h.stdoutDone:
		case <-timer.C:
		}
		timer.Stop()
		h.mu.Lock()
		h.finishLocked(reason, code)
		h.mu.Unlock()
		if err == nil {
			_ = h.tenantError(h.closePipes)
		}
	}()
}

func (h *host) finishLocked(reason string, code int) {
	for _, p := range h.children {
		p.finishLocked(wsholdergo.ExitStatus{Reason: reason, Code: code})
	}
	h.router = nil
}

// Kill the entire tree even after root exit. Signal before closing stdin:
// a synchronous pipe close can itself wait for a stalled native write.
func (h *host) killTree() error {
	if err := h.proc.SignalTree("KILL"); err != nil {
		return err
	}
	h.killed = true
	return nil
}

func (h *host) closePipes() error {
	h.mu.Lock()
	h.input = frames{}
	h.mu.Unlock()
	ok := h.tenantCall(func() { _ = h.proc.Stdin().Close() })
	ok = h.tenantCall(func() { _ = h.proc.Stdout().Close() }) && ok
	ok = h.tenantCall(func() { _ = h.proc.Stderr().Close() }) && ok
	if !ok {
		return errTenantPanic
	}
	return nil
}

func (h *host) CloseHost() (err error) {
	defer h.recoverTenantError(&err)
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	lock.Lock()
	for h.cleaning != nil {
		done := h.cleaning
		lock.Unlock()
		<-done
		lock.Lock()
	}
	h.cleaning = make(chan struct{})
	h.stopLocked()
	starting, failing := h.starting, h.failing
	if failing == nil {
		h.finishLocked("host_closed", -1)
	}
	lock.Unlock()
	defer func() {
		lock.Lock()
		close(h.cleaning)
		h.cleaning = nil
		lock.Unlock()
	}()

	if starting != nil {
		<-starting
	}
	if failing != nil {
		<-failing
	}
	if h.proc != nil {
		if err := h.closeProcess(failing == nil); err != nil {
			return err
		}
	}
	if h.reported != nil {
		timer := time.NewTimer(100 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-h.reported:
		case <-timer.C:
			return errors.New("codexshard: diagnostics write pending")
		}
	}
	return nil
}

func (h *host) closeProcess(flush bool) error {
	if !h.killed && flush {
		// Give pending declines and unsubscribes a bounded chance to flush.
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-h.written:
		case <-timer.C:
		}
		timer.Stop()
	}
	closePipes := !h.killed || h.tenantPanic.failed.Load()
	if !h.killed {
		if err := h.killTree(); err != nil {
			return err
		}
	}
	if closePipes {
		if err := h.closePipes(); err != nil {
			return err
		}
	}
	h.pumps.Wait()
	if h.tenantPanic.waitFailed.Load() {
		_ = h.proc.Wait()
		h.tenantPanic.waitFailed.Store(false)
	}
	if err := h.proc.Close(); err != nil {
		return err
	}
	h.proc = nil
	return nil
}
