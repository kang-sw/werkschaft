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
		joined:     make(chan struct{}),
	}
}

// Host owns the native tree until CloseHost succeeds. No native I/O or
// holder callbacks run under mu.
type Host struct {
	native     wsholdergo.Starter
	neutralDir string

	mu                        sync.Mutex
	drain                     func()
	drainOnce                 sync.Once
	fenced                    bool
	closed                    bool
	starting                  chan struct{}
	proc                      wsholdergo.Process
	profile                   [32]byte
	children                  map[string]*virtualProcess
	ready                     []*virtualProcess
	wake                      chan struct{}
	stopping, drained, joined chan struct{}
	killDone                  chan struct{}
	killErr                   error
	cleanup                   *closeAttempt
}

func (h *Host) SetDrain(fn func()) {
	h.mu.Lock()
	h.drain = fn
	h.mu.Unlock()
}

func (h *Host) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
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
		h.mu.Lock()
		if h.closed || h.fenced {
			h.mu.Unlock()
			return nil, io.ErrClosedPipe
		}
		if err := ctx.Err(); err != nil {
			h.mu.Unlock()
			return nil, err
		}
		if wait := h.starting; wait != nil {
			h.mu.Unlock()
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
	defer h.mu.Unlock()
	if _, ok := h.children[spec.ChildID]; ok {
		return nil, errors.New("pishard: duplicate child id")
	}
	if h.proc == nil {
		h.starting = make(chan struct{})
		h.mu.Unlock()
		proc, err := h.native.Start(ctx, hostSpec)
		h.mu.Lock()
		close(h.starting)
		h.starting = nil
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
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	for {
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return
		}
		if len(h.ready) == 0 {
			h.mu.Unlock()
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
			h.mu.Unlock()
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
		h.mu.Unlock()
		timer := time.AfterFunc(10*time.Second, func() { h.stop(true) })
		err := encoder.Encode(frame)
		timer.Stop()
		if err != nil {
			h.stop(true)
			return
		}
	}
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
	h.closed = true
	close(h.stopping)
	failed = failed || h.fenced
	h.mu.Unlock()
	h.notifyDrain(failed)
}

func (h *Host) notifyDrain(failed bool) {
	h.drainOnce.Do(func() {
		h.mu.Lock()
		drain := h.drain
		h.mu.Unlock()
		if failed && drain != nil {
			drain()
		}
		close(h.drained)
	})
}

func (h *Host) run(proc wsholdergo.Process) {
	var workers sync.WaitGroup
	workers.Add(4)
	outputDone := make(chan struct{})
	go func() {
		defer workers.Done()
		_ = proc.Wait()
		h.stop(true)
		if f, ok := proc.(wsholdergo.ProcessOutputFinisher); ok {
			f.FinishOutput()
		}
	}()
	go func() {
		defer workers.Done()
		h.writeFrames(proc.Stdin())
	}()
	go func() {
		defer workers.Done()
		defer close(outputDone)
		h.readFrames(proc.Stdout())
	}()
	go func() {
		defer workers.Done()
		_, _ = io.Copy(io.Discard, proc.Stderr())
	}()

	<-h.stopping
	// Signal before closing stdin. On Windows Close can wait for a
	// pending pipe write to return. Keep that wait off virtual exits.
	workers.Add(1)
	go func() {
		defer workers.Done()
		h.killErr = proc.SignalTree("KILL")
		close(h.killDone)
		_ = proc.Stdin().Close()
	}()
	<-h.drained
	cutoff := time.NewTimer(2 * time.Second)
	select {
	case <-outputDone:
		cutoff.Stop()
	case <-cutoff.C:
	}
	h.mu.Lock()
	h.ready = nil
	for _, p := range h.children {
		if p != nil {
			p.finishLocked(wsholdergo.ExitStatus{Code: -1, Reason: "host_exited"})
		}
	}
	h.mu.Unlock()
	_ = proc.Stdout().Close()
	_ = proc.Stderr().Close()
	workers.Wait()
	close(h.joined)
}

type closeAttempt struct {
	done chan struct{}
	err  error
}

// CloseHost bounds even a stuck native close. A timeout leaves exactly one
// cleanup in flight, a returned native error permits another attempt, and
// success retains the completed join for repeated calls.
func (h *Host) CloseHost() error {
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
		if h.killErr != nil {
			h.killErr = proc.SignalTree("KILL")
		}
		if h.killErr != nil {
			a.err = h.killErr
		} else {
			<-h.joined
			a.err = proc.Close()
		}
	}
	h.mu.Lock()
	if a.err != nil {
		h.cleanup = nil
	}
	close(a.done)
	h.mu.Unlock()
}
