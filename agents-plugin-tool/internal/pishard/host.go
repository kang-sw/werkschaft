// Package pishard multiplexes virtual pipes onto one framed SDK process.
package pishard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// New starts a host lazily. Unstructured diagnostics may contain private
// session data, so only explicitly framed virtual stderr reaches a reader.
func New(native wsholdergo.Starter, neutralDir string, _ io.Writer) wsholdergo.ShardStarter {
	return &Host{
		native:     native,
		neutralDir: neutralDir,
		children:   make(map[string]*virtualProcess),
		wake:       make(chan struct{}, 1),
		stopping:   make(chan struct{}),
		drained:    make(chan struct{}),
		killDone:   make(chan struct{}),
		retryKill:  make(chan struct{}, 1),
		joined:     make(chan struct{}),
	}
}

// Host owns the native tree until CloseHost succeeds. No native I/O or
// holder callbacks run under mu.
type Host struct {
	// CloseAfterFunc replaces only the one-second virtual close timer. Set it
	// before Start; like wsholdergo.Clock, callbacks must never run inline.
	// A nil hook uses the wall clock.
	CloseAfterFunc func(time.Duration, func()) wsholdergo.Timer

	tenantPanic tenantPanicBoundary
	native      wsholdergo.Starter
	neutralDir  string

	mu                        sync.Mutex
	drain                     func()
	drainOnce                 sync.Once
	fenced                    bool
	closed                    bool
	starting                  chan struct{}
	proc                      wsholdergo.Process
	profile                   [32]byte
	children                  map[string]*virtualProcess
	live, overdue             int             // Exclude tombstones. Overdue children still own SDK sessions.
	localExits                []chan struct{} // unsent cancellations during drain
	ready                     []*virtualProcess
	wake                      chan struct{}
	stopping, drained, joined chan struct{}
	killDone                  chan struct{}
	retryKill                 chan struct{}
	killMu                    sync.Mutex
	killed                    bool // under killMu
	cleanup                   *closeAttempt
}

func (h *Host) SetDrain(fn func()) {
	h.mu.Lock()
	h.drain = fn
	h.mu.Unlock()
}

func (h *Host) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (process wsholdergo.Process, err error) {
	var ownedStart chan struct{}
	defer func() { h.finishStart(ownedStart) }()
	defer h.recoverTenantError(&err)
	lock := tenantLock{mu: &h.mu}
	defer lock.release()

	if h.native == nil || !validID(spec.ChildID) {
		return nil, errors.New("pishard: missing starter or invalid child id")
	}
	hostSpec, err := physicalSpec(spec, h.neutralDir)
	if err != nil {
		return nil, err
	}
	// NUL is forbidden in argv and env. An empty env key is forbidden too.
	profile := sha256.Sum256([]byte(strings.Join(hostSpec.Argv, "\x00") + "\x00\x00" + strings.Join(hostSpec.Env, "\x00")))
	for {
		lock.Lock()
		if h.closed || h.fenced {
			lock.Unlock()
			return nil, io.ErrClosedPipe
		}
		if err := ctx.Err(); err != nil {
			lock.Unlock()
			return nil, err
		}
		if wait := h.starting; wait != nil {
			lock.Unlock()
			select {
			case <-h.stopping:
				return nil, io.ErrClosedPipe
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		break
	}
	if _, ok := h.children[spec.ChildID]; ok {
		return nil, errors.New("pishard: duplicate child id")
	}
	if h.proc == nil {
		ownedStart = make(chan struct{})
		h.starting = ownedStart
		lock.Unlock()
		proc, err := h.native.Start(ctx, hostSpec)
		lock.Lock()
		if err != nil {
			return nil, err
		}
		h.proc, h.profile = proc, profile
		go h.run(proc)
		if h.closed {
			return nil, io.ErrClosedPipe
		}
	} else if h.profile != profile {
		return nil, errors.New("pishard: argv or environment differs from host")
	}
	p := newProcess(h, spec.ChildID)
	h.children[p.id] = p
	h.live++
	return p, nil
}

// Project only the shared fields. In particular session, input, child
// identity and worktree never become native launch metadata.
func physicalSpec(s wsholdergo.SpawnSpec, dir string) (wsholdergo.SpawnSpec, error) {
	var zero wsholdergo.SpawnSpec
	if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) || s.HTTP2Capture != nil || s.Coalesce || s.Kind == "exec" || (s.Mode != "" && s.Mode != "pipe") {
		return zero, errors.New("pishard: invalid shared pipe configuration")
	}
	if len(s.Argv) == 0 || s.Argv[0] == "" || s.Env == nil {
		return zero, errors.New("pishard: executable and explicit environment required")
	}
	for _, arg := range s.Argv {
		if strings.ContainsRune(arg, 0) {
			return zero, errors.New("pishard: invalid argument")
		}
	}
	var home string
	env := make([]string, 0, len(s.Env))
	seen := make(map[string]bool)
	for _, entry := range s.Env {
		key, value, ok := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
			entry = key + "=" + value
		}
		if !ok || key == "" || strings.ContainsRune(entry, 0) || seen[key] {
			return zero, errors.New("pishard: invalid or duplicate environment key")
		}
		seen[key] = true
		switch {
		case key == "PI_CODING_AGENT_DIR":
			home = value
		case strings.EqualFold(key, "PWD"), strings.EqualFold(key, "OLDPWD"):
		default:
			env = append(env, entry)
		}
	}
	if !filepath.IsAbs(home) {
		return zero, errors.New("pishard: absolute PI_CODING_AGENT_DIR required")
	}
	// Match the host's case-insensitive identity filter on every OS.
	env = wsharnessenv.DropDurableForOS("windows", env)
	env = append(env, "PI_CODING_AGENT_DIR="+home)
	slices.Sort(env)
	return wsholdergo.SpawnSpec{Kind: "worker", Mode: "pipe", Cwd: filepath.Clean(dir), Argv: slices.Clone(s.Argv), Env: env}, nil
}

func (h *Host) scheduleLocked(p *virtualProcess) {
	h.ready = append(h.ready, p)
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Round-robin one line per ready child. Only this goroutine can block in
// the physical pipe, and the watchdog handles an unresponsive shared host.
func (h *Host) writeFrames(w io.Writer) {
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	for {
		lock.Lock()
		if h.closed {
			lock.Unlock()
			return
		}
		if len(h.ready) == 0 {
			lock.Unlock()
			select {
			case <-h.wake:
			case <-h.stopping:
				return
			}
			continue
		}
		p := h.ready[0]
		h.ready[0] = nil
		h.ready = h.ready[1:]
		if len(p.input) == 0 {
			lock.Unlock()
			continue
		}
		frame := p.input[0]
		p.sent = true
		p.input[0] = inputFrame{}
		p.input = p.input[1:]
		if frame.Line != nil {
			p.inputBytes -= len(*frame.Line)
		}
		if len(p.input) > 0 {
			h.ready = append(h.ready, p)
		}
		select {
		case p.space <- struct{}{}:
		default:
		}
		lock.Unlock()
		timer := time.AfterFunc(10*time.Second, h.writeExpired)
		err := func() error {
			defer timer.Stop()
			return encoder.Encode(frame)
		}()
		if err != nil {
			h.stop(true)
			return
		}
	}
}

func (h *Host) writeExpired() {
	defer h.recoverTenant()
	h.stop(true)
}

func (h *Host) route(f outputFrame) bool {
	var line string
	if f.stream != "exit" {
		line = f.line + "\n"
	}
	h.mu.Lock()
	if h.closed || h.fenced {
		h.mu.Unlock()
		<-h.drained
		h.mu.Lock()
	}
	defer h.mu.Unlock()
	p, known := h.children[f.child]
	if p == nil {
		return known
	}
	if f.stream == "exit" {
		p.finishLocked(wsholdergo.ExitStatus{Code: f.code})
		return true
	}
	out := &p.stdout
	if f.stream == "stderr" {
		out = &p.stderr
	}
	if !out.push(line) && !h.closed {
		p.stopLocked(wsholdergo.ExitStatus{Code: -1, Reason: "output_overflow"})
	}
	return true
}

// Fence admissions and local exits together before calling into the holder.
// A racing root Wait, read failure or write failure shares this one drain.
func (h *Host) stop(failed bool) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.stopLocked()
	failed = failed || h.fenced
	h.mu.Unlock()
	h.notifyDrain(failed)
}

func (h *Host) stopLocked() {
	h.closed = true
	close(h.stopping)
}

// The holder calls CloseHost only after every virtual Wait completes.
// When only overdue sessions remain, we must initiate teardown ourselves.
// The first close expiry owns the drain notification, even if we stop here.
func (h *Host) stopIfOverdueLocked() {
	if !h.closed && h.overdue > 0 && h.live == h.overdue {
		h.stopLocked()
	}
}

func (h *Host) notifyDrain(failed bool) {
	owner := false
	// Keep drain publication after panic quarantine, but outside Once: its
	// internal lock must be released before Core's synchronous handler runs.
	defer func() {
		if !owner {
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		close(h.drained)
		for _, done := range h.localExits {
			close(done)
		}
		h.localExits = nil
	}()
	defer h.recoverTenant()
	h.drainOnce.Do(func() {
		owner = true
		h.mu.Lock()
		drain := h.drain
		h.mu.Unlock()
		if failed && drain != nil {
			drain()
		}
	})
}

func (h *Host) run(proc wsholdergo.Process) {
	var workers sync.WaitGroup
	defer func() { workers.Wait(); close(h.joined) }()
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	workers.Add(4)
	outputDone := make(chan struct{})
	waited := make(chan struct{})
	go func() {
		defer workers.Done()
		defer h.recoverTenant()
		if !h.tenantCall(func() { _ = proc.Wait() }) {
			h.tenantPanic.waitFailed.Store(true)
		}
		close(waited)
		h.stop(true)
		if f, ok := proc.(wsholdergo.ProcessOutputFinisher); ok {
			h.tenantCall(f.FinishOutput)
		}
	}()
	go func() {
		defer workers.Done()
		defer h.recoverTenant()
		h.writeFrames(proc.Stdin())
	}()
	go func() {
		defer workers.Done()
		defer h.recoverTenant()
		defer close(outputDone)
		h.readFrames(proc.Stdout())
	}()
	go func() {
		defer workers.Done()
		defer h.recoverTenant()
		_, _ = io.Copy(io.Discard, proc.Stderr())
	}()

	<-h.stopping
	// Signal before closing stdin. On Windows Close can wait for a
	// pending pipe write to return. Keep that wait off virtual exits.
	workers.Add(2)
	go func() {
		defer workers.Done()
		defer h.recoverTenant()
		err := h.tenantError(func() error { return h.kill(proc) })
		close(h.killDone)
		// A failed signal can strand a draining shard with no attached
		// client. Keep one retry loop, also woken by a repeated Stop.
		for delay := time.Second; err != nil; delay = min(2*delay, 30*time.Second) {
			timer := time.NewTimer(delay)
			select {
			case <-waited:
				timer.Stop()
				return
			case <-h.retryKill:
				timer.Stop()
			case <-timer.C:
			}
			err = h.tenantError(func() error { return h.kill(proc) })
		}
	}()
	go func() {
		defer workers.Done()
		defer h.recoverTenant()
		<-h.killDone
		h.tenantCall(func() { _ = proc.Stdin().Close() })
	}()
	<-h.drained
	// A broken pipe or even a successful signal is not proof of exit.
	// Leave the reader running for any final SDK disposal confirmations.
	<-waited
	cutoff := time.NewTimer(2 * time.Second)
	select {
	case <-outputDone:
		cutoff.Stop()
	case <-cutoff.C:
	}
	lock.Lock()
	h.ready = nil
	for _, p := range h.children {
		if p != nil {
			p.finishLocked(wsholdergo.ExitStatus{Code: -1, Reason: "host_exited"})
		}
	}
	lock.Unlock()
	h.tenantCall(func() { _ = proc.Stdout().Close() })
	h.tenantCall(func() { _ = proc.Stderr().Close() })
}

// Serialize automatic and CloseHost retries independently of virtual I/O.
// Signal even after root exit to reach any remaining descendants.
func (h *Host) kill(proc wsholdergo.Process) error {
	h.killMu.Lock()
	defer h.killMu.Unlock()
	if h.killed {
		return nil
	}
	err := proc.SignalTree("KILL")
	h.killed = err == nil
	return err
}

type closeAttempt struct {
	done chan struct{}
	err  error
}

// CloseHost bounds even a stuck native close. A timeout leaves exactly one
// cleanup in flight, a returned native error permits another attempt, and
// success retains the completed join for repeated calls.
func (h *Host) CloseHost() (err error) {
	defer h.recoverTenantError(&err)
	h.stop(false)
	h.mu.Lock()
	a := h.cleanup
	if a == nil {
		a = &closeAttempt{done: make(chan struct{})}
		h.cleanup = a
		go h.cleanupHost(a, h.starting)
	}
	h.mu.Unlock()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-a.done:
		return a.err
	case <-timer.C:
		return errors.New("pishard: host cleanup pending")
	}
}

func (h *Host) cleanupHost(a *closeAttempt, starting <-chan struct{}) {
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if a.err != nil {
			h.cleanup = nil
		}
		close(a.done)
	}()
	defer h.recoverTenantError(&a.err)
	if starting != nil {
		<-starting
	}
	h.mu.Lock()
	proc := h.proc
	h.mu.Unlock()
	if proc != nil {
		<-h.killDone
		// A failed signal may leave Wait blocked. Allow cleanup retries
		// without launching a second waiter or joining a live tree.
		if a.err = h.kill(proc); a.err == nil {
			if h.tenantPanic.failed.Load() {
				// A panicking close may not have interrupted a blocked pump.
				// Retry it here before waiting for that pump's join.
				_ = proc.Stdin().Close()
				_ = proc.Stdout().Close()
				_ = proc.Stderr().Close()
			}
			<-h.joined
			if h.tenantPanic.waitFailed.Load() {
				_ = proc.Wait()
				h.tenantPanic.waitFailed.Store(false)
			}
			a.err = proc.Close()
		}
	}
}
