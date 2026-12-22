package acpshard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

const (
	defaultMaxHostStdinLines = 1024
	defaultMaxHostStdinBytes = 4 << 20
	defaultMaxHostLineBytes  = 16 << 20
	defaultMaxDiagLineBytes  = 16 << 10
	defaultMaxDiagBytes      = 1 << 20
	defaultReadLineBufBytes  = 64 << 10
	hostDrainFlushGrace      = 50 * time.Millisecond
	hostTermGrace            = 500 * time.Millisecond
	hostOutputDrainCutoff    = 2 * time.Second
)

// New constructs a ShardStarter that multiplexes ACP virtual children over a
// single lazily-started native process anchored in neutralDir.
func New(native wsholdergo.Starter, neutralDir string, diagnostics io.Writer) wsholdergo.ShardStarter {
	return &Host{
		native:     native,
		neutralDir: neutralDir,
		diag:       newDiagWriter(diagnostics, defaultMaxDiagBytes),
		children:   make(map[string]*virtualProcess),
	}
}

// Host owns the single physical shard process and serializes router updates
// under a narrow in-memory mutex without holding locks across I/O.
type Host struct {
	tenantPanic tenantPanicBoundary
	native      wsholdergo.Starter
	neutralDir  string
	diag        *diagWriter

	closeMu sync.Mutex
	mu      sync.Mutex

	router   router
	children map[string]*virtualProcess

	drain func()

	starting   bool
	startDone  chan struct{}
	proc       wsholdergo.Process
	hostPID    int
	argvDigest [32]byte
	envDigest  [32]byte

	stdinQueue [][]byte
	stdinBytes int
	stdinWake  chan struct{}
	// onStdinWait is an optional test hook, captured under mu and called unlocked.
	onStdinWait     func()
	stdinSpace      chan struct{}
	stdinDrainClose bool
	stdinAbort      bool

	hostStopping       chan struct{}
	hostStoppingClosed bool
	hostWaited         chan struct{}
	stdinDone          chan struct{}
	ioDone             chan struct{}

	hostExited    bool
	hostClosing   bool
	hostFailed    bool
	hostClosed    bool
	closed        bool
	failNoted     bool
	failReason    string
	failDiagMsg   string
	drainOnce     sync.Once
	signalOnce    sync.Once
	pendingFinish []finishEntry
	hostExit      wsholdergo.ExitStatus
}

type finishEntry struct {
	proc *virtualProcess
	exit wsholdergo.ExitStatus
}

type failActions struct {
	needed        bool
	diagMsg       string
	proc          wsholdergo.Process
	drain         func()
	closing       bool
	hostExited    bool
	hostWaited    <-chan struct{}
	pendingFinish []finishEntry
}

// SetDrain registers the callback invoked on unexpected host failure before
// virtual children are failed.
func (h *Host) SetDrain(drain func()) {
	h.mu.Lock()
	h.drain = drain
	h.mu.Unlock()
}

// Start validates spec against shard constraints, lazily starts the single
// shared physical process on first call, and returns a virtual Process.
func (h *Host) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (process wsholdergo.Process, err error) {
	var ownedStart chan struct{}
	defer func() { h.finishStart(ownedStart) }()
	defer h.recoverTenantError(&err)
	lock := tenantLock{mu: &h.mu}
	defer lock.release()

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if h.native == nil {
		return nil, errors.New("acpshard: native starter is required")
	}
	if spec.ChildID == "" {
		return nil, errors.New("acpshard: child id is required")
	}
	// Derive the child's deterministic MCP alias from the incoming
	// session identity BEFORE normalizeHostSpec builds its host-only
	// copy (which drops Session). The alias is seeded onto childState
	// under mu at both Start paths below; router-internal ensureChild
	// calls never set it.
	mcpAlias := mcpAliasForChild(spec.ChildID, spec.Session)
	hostSpec, argvDigest, envDigest, err := normalizeHostSpec(spec, h.neutralDir)
	if err != nil {
		return nil, err
	}

	for {
		lock.Lock()
		if h.closed || h.hostClosing || h.hostExited || h.hostFailed {
			lock.Unlock()
			return nil, errors.New("acpshard: shard host is closed")
		}
		if h.children[spec.ChildID] != nil {
			lock.Unlock()
			return nil, fmt.Errorf("acpshard: child %q is already active", spec.ChildID)
		}
		if h.starting {
			startDone := h.startDone
			lock.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-startDone:
			}
			continue
		}
		if h.proc != nil {
			if argvDigest != h.argvDigest {
				lock.Unlock()
				return nil, errors.New("acpshard: argv differs from shard host")
			}
			if envDigest != h.envDigest {
				lock.Unlock()
				return nil, errors.New("acpshard: env differs from shard host")
			}
			vp := newVirtualProcess(h, spec.ChildID, h.hostPID)
			h.children[spec.ChildID] = vp
			h.router.ensureChild(spec.ChildID).mcpAlias = mcpAlias
			lock.Unlock()
			return vp, nil
		}

		h.starting = true
		ownedStart = make(chan struct{})
		h.startDone = ownedStart
		lock.Unlock()

		proc, startErr := h.native.Start(ctx, hostSpec)
		hostSpec.Env = nil
		hostSpec.Argv = nil

		lock.Lock()
		if startErr != nil {
			lock.Unlock()
			return nil, startErr
		}
		if (h.closed || h.hostClosing || h.hostFailed) && !h.tenantPanic.hosted() {
			lock.Unlock()
			cleanupAbortedHostProcess(proc)
			return nil, errors.New("acpshard: shard host closed during start")
		}

		h.proc = proc
		h.argvDigest = argvDigest
		h.envDigest = envDigest
		h.stdinWake = make(chan struct{}, 1)
		h.stdinSpace = make(chan struct{})
		h.hostStopping = make(chan struct{})
		h.hostWaited = make(chan struct{})
		h.stdinDone = make(chan struct{})
		h.ioDone = make(chan struct{})

		stdoutDone := make(chan struct{})
		stderrDone := make(chan struct{})

		// Own the process and its barriers before native metadata, while
		// preserving normal publication before the pumps start. On panic the
		// deferred launch gives CloseHost those same workers to join.
		pumpsStarted := false
		defer func() {
			if !pumpsStarted {
				h.startPumps(proc, stdoutDone, stderrDone)
			}
		}()
		lock.Unlock()
		pid := proc.PID()
		lock.Lock()
		h.hostPID = pid
		if h.closed || h.hostClosing || h.hostFailed {
			return nil, errors.New("acpshard: shard host closed during start")
		}
		vp := newVirtualProcess(h, spec.ChildID, h.hostPID)
		h.children[spec.ChildID] = vp
		h.router.ensureChild(spec.ChildID).mcpAlias = mcpAlias
		h.startPumps(proc, stdoutDone, stderrDone)
		pumpsStarted = true
		lock.Unlock()
		return vp, nil
	}
}

// CloseHost shuts down the shared physical process if started, joins its I/O
// and process tree, and tolerates repeated calls when Process.Close fails.
func (h *Host) CloseHost() (err error) {
	defer h.recoverTenantError(&err)
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	h.closeMu.Lock()
	defer h.closeMu.Unlock()

	for {
		lock.Lock()
		h.closed = true
		if h.startDone != nil {
			sd := h.startDone
			lock.Unlock()
			<-sd
			continue
		}
		proc := h.proc
		if proc == nil || h.hostClosed {
			lock.Unlock()
			return nil
		}
		exited := h.hostExited
		failed := h.hostFailed
		if !h.hostClosing {
			h.hostClosing = true
			h.stdinDrainClose = true
			if !h.hostStoppingClosed && h.hostStopping != nil {
				h.hostStoppingClosed = true
				close(h.hostStopping)
			}
			h.wakeStdinLocked()
			h.broadcastStdinSpaceLocked()
		}
		hostWaited := h.hostWaited
		ioDone := h.ioDone
		stdinDone := h.stdinDone
		lock.Unlock()

		if h.tenantPanic.failed.Load() {
			if err := proc.SignalTree("KILL"); err != nil {
				return err
			}
		} else if !exited {
			if !failed {
				_ = waitDrainOrExit(stdinDone, hostWaited, hostDrainFlushGrace)
			}
			select {
			case <-hostWaited:
			default:
				if err := proc.SignalTree("TERM"); err != nil {
					_ = proc.Stdin().Close()
					if killErr := proc.SignalTree("KILL"); killErr != nil {
						return killErr
					}
				} else if !waitChanWithTimer(hostWaited, hostTermGrace) {
					_ = proc.Stdin().Close()
					if killErr := proc.SignalTree("KILL"); killErr != nil {
						return killErr
					}
				}
			}
		}

		if h.tenantPanic.failed.Load() {
			// Retry any pipe close that panicked in a pump before joining it.
			_ = proc.Stdin().Close()
			_ = proc.Stdout().Close()
			_ = proc.Stderr().Close()
		}
		<-ioDone
		if h.tenantPanic.waitFailed.Load() {
			_ = proc.Wait()
			h.tenantPanic.waitFailed.Store(false)
		}
		if err := proc.Close(); err != nil {
			return err
		}
		lock.Lock()
		h.hostClosed = true
		lock.Unlock()
		return nil
	}
}

func waitDrainOrExit(stdinDone, hostWaited <-chan struct{}, grace time.Duration) bool {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-stdinDone:
		return true
	case <-hostWaited:
		return true
	case <-timer.C:
		return false
	}
}

func waitChanWithTimer(ch <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	}
}

func cleanupAbortedHostProcess(proc wsholdergo.Process) {
	if proc == nil {
		return
	}
	_ = proc.SignalTree("KILL")
	_ = proc.Stdin().Close()
	_ = proc.Stdout().Close()
	_ = proc.Stderr().Close()
	_ = proc.Wait()
	_ = proc.Close()
}

type childWriteKind uint8

const (
	childWriteNotif childWriteKind = iota
	childWriteReq
	childWriteResp
	childWriteImmediateErr
)

type childWritePlan struct {
	kind     childWriteKind
	isInit   bool
	permKey  string
	nonIDLen int
}

func prepareChildLine(line []byte) (childWritePlan, error) {
	trimmed := bytes.TrimRight(line, "\r\n")
	rawMap, method, compactID, hasID, err := parseRPCMessage(trimmed)
	if err != nil {
		return childWritePlan{}, err
	}

	switch {
	case method != "" && hasID:
		rawMap["id"] = json.RawMessage(`""`)
		baseLine, err := marshalLine(rawMap)
		if err != nil {
			return childWritePlan{}, err
		}
		nonIDLen := len(baseLine) - 2
		// Shortest mux ID is `"mux-1"` (7 bytes) plus trailing '\n'.
		if nonIDLen+len(`"mux-1"`)+1 > defaultMaxHostStdinBytes {
			return childWritePlan{}, errInputLineTooLarge
		}
		return childWritePlan{
			kind:     childWriteReq,
			isInit:   method == methodInitialize,
			nonIDLen: nonIDLen,
		}, nil
	case method != "":
		if method == methodSessionNew || method == methodSessionResume {
			return childWritePlan{kind: childWriteImmediateErr}, nil
		}
		if len(trimmed)+1 > defaultMaxHostStdinBytes {
			return childWritePlan{}, errInputLineTooLarge
		}
		return childWritePlan{
			kind:     childWriteNotif,
			nonIDLen: len(trimmed),
		}, nil
	case hasID:
		if !hasResponsePayload(rawMap) {
			return childWritePlan{kind: childWriteImmediateErr}, nil
		}
		rawMap["id"] = json.RawMessage(`""`)
		baseLine, err := marshalLine(rawMap)
		if err != nil {
			return childWritePlan{}, err
		}
		return childWritePlan{
			kind:     childWriteResp,
			permKey:  string(compactID),
			nonIDLen: len(baseLine) - 2,
		}, nil
	default:
		return childWritePlan{kind: childWriteImmediateErr}, nil
	}
}

func (h *Host) neededHostStdinLocked(childID string, plan childWritePlan) (int, int, error) {
	switch plan.kind {
	case childWriteImmediateErr:
		return 0, 0, nil
	case childWriteNotif:
		frameBytes := plan.nonIDLen + 1
		if frameBytes > defaultMaxHostStdinBytes {
			return 0, 0, errInputLineTooLarge
		}
		return 1, frameBytes, nil
	case childWriteReq:
		if plan.isInit && h.router.initState != initNone {
			return 0, 0, nil
		}
		quotedMuxID := strconv.Quote("mux-" + strconv.FormatUint(h.router.seq+1, 10))
		frameBytes := plan.nonIDLen + len(quotedMuxID) + 1
		if frameBytes > defaultMaxHostStdinBytes {
			return 0, 0, errInputLineTooLarge
		}
		return 1, frameBytes, nil
	case childWriteResp:
		perm := h.router.perms[plan.permKey]
		if perm == nil || perm.child != childID {
			return 0, 0, nil
		}
		frameBytes := plan.nonIDLen + len(perm.hostRawID) + 1
		if frameBytes > defaultMaxHostStdinBytes {
			return 0, 0, errInputLineTooLarge
		}
		return 1, frameBytes, nil
	default:
		return 0, 0, nil
	}
}

func (h *Host) routeChildLine(p *virtualProcess, line []byte, stdinClosedCh <-chan struct{}) error {
	if p == nil {
		return io.ErrClosedPipe
	}
	if len(line) > defaultMaxChildLineBytes {
		return errInputLineTooLarge
	}
	if stdinClosedCh != nil {
		select {
		case <-stdinClosedCh:
			return io.ErrClosedPipe
		default:
		}
	}
	h.mu.Lock()
	if p.exited.Load() || h.hostExited || h.hostClosing || h.closed || h.hostFailed || h.stdinAbort {
		h.mu.Unlock()
		return io.ErrClosedPipe
	}
	h.mu.Unlock()

	plan, err := prepareChildLine(line)
	if err != nil {
		return err
	}

	for {
		if stdinClosedCh != nil {
			select {
			case <-stdinClosedCh:
				return io.ErrClosedPipe
			default:
			}
		}
		h.mu.Lock()
		if p.exited.Load() || h.hostExited || h.hostClosing || h.closed || h.hostFailed || h.stdinAbort {
			h.mu.Unlock()
			return io.ErrClosedPipe
		}
		neededLines, neededBytes, err := h.neededHostStdinLocked(p.id, plan)
		if err != nil {
			h.mu.Unlock()
			return err
		}
		if neededLines == 0 || (len(h.stdinQueue)+neededLines <= defaultMaxHostStdinLines && h.stdinBytes+neededBytes <= defaultMaxHostStdinBytes) {
			routes, routeErr := h.router.fromChild(p.id, line)
			if routeErr != nil {
				h.mu.Unlock()
				return routeErr
			}
			ok := h.applyRoutesLocked(routes)
			failAct := h.takeFailActionsLocked()
			h.mu.Unlock()
			if failAct.needed {
				h.execFailActions(failAct)
			}
			if !ok {
				return io.ErrClosedPipe
			}
			return nil
		}
		space := h.stdinSpace
		stopping := h.hostStopping
		onWait := h.onStdinWait
		h.mu.Unlock()

		if onWait != nil {
			onWait()
		}
		select {
		case <-space:
		case <-stdinClosedCh:
			return io.ErrClosedPipe
		case <-stopping:
			return io.ErrClosedPipe
		case <-p.done:
			return io.ErrClosedPipe
		}
	}
}

func (h *Host) stopChild(p *virtualProcess, exit wsholdergo.ExitStatus) {
	h.mu.Lock()
	h.stopChildLocked(p, exit)
	failAct := h.takeFailActionsLocked()
	h.mu.Unlock()
	if failAct.needed {
		h.execFailActions(failAct)
	}
}

func (h *Host) stopChildLocked(p *virtualProcess, exit wsholdergo.ExitStatus) {
	if p == nil || p.exited.Load() || h.children[p.id] != p {
		return
	}
	routes := h.router.stop(p.id)
	if !h.hostExited && !h.hostClosing && !h.closed && !h.hostFailed {
		h.applyRoutesLocked(routes)
	}
	delete(h.children, p.id)
	if h.hostFailed {
		h.pendingFinish = append(h.pendingFinish, finishEntry{proc: p, exit: exit})
		return
	}
	p.finishLocked(exit)
}

func (h *Host) applyRoutesLocked(routes []route) bool {
	var queuedHost bool
	for _, rt := range routes {
		if rt.child == "" {
			frameLen := len(rt.line) + 1
			if len(h.stdinQueue) >= defaultMaxHostStdinLines || h.stdinBytes+frameLen > defaultMaxHostStdinBytes {
				h.failLocked("host_stdin_overflow", "acpshard: host stdin queue overflowed on critical route")
				return false
			}
			frame := make([]byte, frameLen)
			copy(frame, rt.line)
			frame[len(rt.line)] = '\n'
			h.stdinQueue = append(h.stdinQueue, frame)
			h.stdinBytes += frameLen
			queuedHost = true
			continue
		}
		target := h.children[rt.child]
		if target == nil || target.exited.Load() {
			continue
		}
		if !target.stdout.enqueue(rt.line) {
			h.stopChildLocked(target, wsholdergo.ExitStatus{Code: -1, Reason: "output_overflow"})
			if h.hostFailed {
				return false
			}
		}
	}
	if queuedHost {
		h.wakeStdinLocked()
	}
	return true
}

func (h *Host) failLocked(reason, diagMsg string) {
	if !h.hostFailed {
		h.hostFailed = true
		h.failReason = reason
		h.failDiagMsg = diagMsg
	}
	h.stdinAbort = true
	h.stdinQueue = nil
	h.stdinBytes = 0
	if !h.hostStoppingClosed && h.hostStopping != nil {
		h.hostStoppingClosed = true
		close(h.hostStopping)
	}
	h.broadcastStdinSpaceLocked()
	h.wakeStdinLocked()
}

func (h *Host) takeFailActionsLocked() failActions {
	if !h.hostFailed {
		return failActions{}
	}
	act := failActions{
		needed:     true,
		proc:       h.proc,
		drain:      h.drain,
		closing:    h.hostClosing,
		hostExited: h.hostExited,
		hostWaited: h.hostWaited,
	}
	if !h.failNoted {
		h.failNoted = true
		act.diagMsg = h.failDiagMsg
	}
	if len(h.pendingFinish) > 0 {
		act.pendingFinish = h.pendingFinish
		h.pendingFinish = nil
	}
	return act
}

func (h *Host) triggerDrain(drain func()) {
	// sync.Once releases its own mutex before this recovery runs. Core may
	// start CloseHost immediately, so even the drain's lock must be unwound.
	defer h.recoverTenant()
	if drain != nil {
		h.drainOnce.Do(drain)
	}
}

func (h *Host) execFailActions(act failActions) {
	defer h.recoverTenant()
	defer func() {
		for _, pf := range act.pendingFinish {
			pf.proc.finishLocked(pf.exit)
		}
	}()
	if !act.needed {
		return
	}
	if act.diagMsg != "" {
		h.tenantCall(func() { h.diag.writeNote(act.diagMsg) })
	}
	if !act.closing && act.drain != nil {
		h.triggerDrain(act.drain)
	}
	for _, pf := range act.pendingFinish {
		pf.proc.finishLocked(pf.exit)
	}
	if !act.hostExited && act.proc != nil {
		h.signalOnce.Do(func() {
			_ = act.proc.Stdin().Close()
			if err := act.proc.SignalTree("TERM"); err != nil {
				_ = act.proc.SignalTree("KILL")
				return
			}
			if act.hostWaited != nil {
				select {
				case <-act.hostWaited:
					return
				default:
				}
				go func(proc wsholdergo.Process, waited <-chan struct{}) {
					defer h.recoverTenant()
					timer := time.NewTimer(hostTermGrace)
					defer timer.Stop()
					select {
					case <-waited:
					case <-timer.C:
						_ = proc.SignalTree("KILL")
					}
				}(act.proc, act.hostWaited)
			}
		})
	}
}

func (h *Host) failHost(reason, diagMsg string) {
	h.mu.Lock()
	h.failLocked(reason, diagMsg)
	act := h.takeFailActionsLocked()
	h.mu.Unlock()
	h.execFailActions(act)
}

func (h *Host) wakeStdinLocked() {
	if h.stdinWake == nil {
		return
	}
	select {
	case h.stdinWake <- struct{}{}:
	default:
	}
}

func (h *Host) broadcastStdinSpaceLocked() {
	if h.stdinSpace == nil {
		return
	}
	close(h.stdinSpace)
	h.stdinSpace = make(chan struct{})
}

func (h *Host) runStdinWriter(proc wsholdergo.Process) {
	defer close(h.stdinDone)
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	stdin := proc.Stdin()
	for {
		lock.Lock()
		if h.stdinAbort {
			h.stdinQueue = nil
			h.stdinBytes = 0
			h.broadcastStdinSpaceLocked()
			lock.Unlock()
			_ = stdin.Close()
			return
		}
		if len(h.stdinQueue) == 0 {
			if h.stdinDrainClose || h.hostExited {
				lock.Unlock()
				_ = stdin.Close()
				return
			}
			wake := h.stdinWake
			lock.Unlock()
			<-wake
			continue
		}
		frame := h.stdinQueue[0]
		h.stdinQueue[0] = nil
		h.stdinQueue = h.stdinQueue[1:]
		if len(h.stdinQueue) == 0 {
			h.stdinQueue = nil
		}
		h.stdinBytes -= len(frame)
		h.broadcastStdinSpaceLocked()
		lock.Unlock()

		if err := writeFull(stdin, frame); err != nil {
			_ = stdin.Close()
			h.failHost("host_stdin_failed", "acpshard: physical host stdin write failed")
			return
		}
	}
}

func (h *Host) runStdoutReader(proc wsholdergo.Process, done chan struct{}) {
	defer close(done)
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	readBoundedLines(
		proc.Stdout(),
		defaultMaxHostLineBytes,
		func(line []byte) {
			if len(line) == 0 {
				return
			}
			lock.Lock()
			if h.hostClosing || h.closed || h.hostFailed {
				lock.Unlock()
				return
			}
			routes, err := h.router.fromHost(line)
			if err != nil {
				lock.Unlock()
				h.diag.writeNote("acpshard: dropped invalid json-rpc line from host")
				return
			}
			_ = h.applyRoutesLocked(routes)
			failAct := h.takeFailActionsLocked()
			lock.Unlock()
			if failAct.needed {
				h.execFailActions(failAct)
			}
		},
		func() {
			h.failHost("host_stdout_truncated", "acpshard: host stdout line exceeded size limit")
		},
	)
}

func (h *Host) runStderrReader(proc wsholdergo.Process, done chan struct{}) {
	defer close(done)
	defer h.recoverTenant()
	readBoundedLines(
		proc.Stderr(),
		defaultMaxDiagLineBytes,
		func(line []byte) {
			h.diag.writeSanitizedLine(line)
		},
		func() {
			h.diag.writeNote("acpshard: host stderr line truncated")
		},
	)
}

func (h *Host) waitHost(proc wsholdergo.Process, stdoutDone, stderrDone chan struct{}) {
	defer close(h.ioDone)
	defer h.finishPanicWait()
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	exit := wsholdergo.ExitStatus{Code: -1, Reason: "tenant_panic"}
	waited := h.tenantCall(func() { exit = normalizeHostExit(proc.Wait()) })
	h.tenantPanic.waitFailed.Store(!waited)

	lock.Lock()
	if h.hostFailed {
		if exit.Code == 0 {
			exit.Code = -1
		}
		if exit.Reason == "" || exit.Reason == "host_exited" {
			exit.Reason = h.failReason
		}
	}
	h.hostExited = waited
	h.hostExit = exit
	h.stdinAbort = true
	h.stdinQueue = nil
	h.stdinBytes = 0
	if !h.hostStoppingClosed && h.hostStopping != nil {
		h.hostStoppingClosed = true
		close(h.hostStopping)
	}
	h.broadcastStdinSpaceLocked()
	h.wakeStdinLocked()
	drain := h.drain
	closing := h.hostClosing
	lock.Unlock()

	close(h.hostWaited)

	// Notify Service.EnterDrain before failing virtual children so active == 0
	// retires the crashed shard immediately instead of lingering for IdleGrace.
	if !closing && drain != nil {
		h.triggerDrain(drain)
	}

	h.tenantCall(func() { _ = proc.SignalTree("KILL") })
	h.tenantCall(func() { _ = proc.Stdin().Close() })
	if finisher, ok := proc.(wsholdergo.ProcessOutputFinisher); ok {
		h.tenantCall(finisher.FinishOutput)
	}

	readers := make(chan struct{})
	go func() {
		defer h.recoverTenant()
		<-stdoutDone
		<-stderrDone
		close(readers)
	}()

	cutoff := time.NewTimer(hostOutputDrainCutoff)
	select {
	case <-readers:
		cutoff.Stop()
	case <-cutoff.C:
		h.tenantCall(func() { _ = proc.Stdout().Close() })
		h.tenantCall(func() { _ = proc.Stderr().Close() })
		<-readers
	}

	<-h.stdinDone

	lock.Lock()
	var toFinish []finishEntry
	for id, child := range h.children {
		h.router.stop(id)
		delete(h.children, id)
		toFinish = append(toFinish, finishEntry{proc: child, exit: exit})
	}
	if len(h.pendingFinish) > 0 {
		toFinish = append(toFinish, h.pendingFinish...)
		h.pendingFinish = nil
	}
	lock.Unlock()

	for _, entry := range toFinish {
		entry.proc.finishLocked(entry.exit)
	}
}

func normalizeHostExit(exit wsholdergo.ExitStatus) wsholdergo.ExitStatus {
	if exit.Code == 0 && exit.Signal == "" && exit.Reason == "" {
		exit.Reason = "host_exited"
	}
	return exit
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func resetLineAccum(accum []byte) []byte {
	if cap(accum) > defaultReadLineBufBytes {
		return nil
	}
	return accum[:0]
}

func readBoundedLines(r io.Reader, maxLine int, onLine func([]byte), onOversize func()) {
	br := bufio.NewReaderSize(r, defaultReadLineBufBytes)
	var accum []byte
	discarding := false

	for {
		frag, err := br.ReadSlice('\n')
		if err == nil {
			if discarding {
				discarding = false
				accum = resetLineAccum(accum)
				if onOversize != nil {
					onOversize()
				}
				continue
			}
			if len(accum)+len(frag) > maxLine {
				accum = resetLineAccum(accum)
				if onOversize != nil {
					onOversize()
				}
			} else if len(accum) == 0 {
				onLine(bytes.TrimRight(frag, "\r\n"))
			} else {
				accum = append(accum, frag...)
				onLine(bytes.TrimRight(accum, "\r\n"))
				accum = resetLineAccum(accum)
			}
			continue
		}

		if errors.Is(err, bufio.ErrBufferFull) {
			if discarding {
				continue
			}
			if len(accum)+len(frag) > maxLine {
				accum = resetLineAccum(accum)
				discarding = true
				continue
			}
			accum = append(accum, frag...)
			continue
		}

		if discarding {
			if onOversize != nil {
				onOversize()
			}
			return
		}
		if len(accum) > 0 || len(frag) > 0 {
			if len(accum)+len(frag) <= maxLine {
				accum = append(accum, frag...)
				trimmed := bytes.TrimRight(accum, "\r\n")
				if len(trimmed) > 0 {
					onLine(trimmed)
				}
			} else if onOversize != nil {
				onOversize()
			}
		}
		return
	}
}

func normalizeHostSpec(spec wsholdergo.SpawnSpec, neutralDir string) (wsholdergo.SpawnSpec, [32]byte, [32]byte, error) {
	var zero [32]byte
	if neutralDir == "" || !filepath.IsAbs(neutralDir) || strings.ContainsRune(neutralDir, 0) {
		return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: neutral directory must be an absolute path")
	}
	cleanDir := filepath.Clean(neutralDir)

	if spec.HTTP2Capture != nil {
		return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: http2_capture trace is not supported on shared shard host")
	}
	if spec.Mode != "" && spec.Mode != "pipe" {
		return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: shard host supports pipe mode only")
	}
	if spec.Kind == "exec" || spec.Coalesce {
		return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: exec/coalesce kind is not supported on shared shard host")
	}
	if len(spec.Argv) == 0 || spec.Argv[0] == "" {
		return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: argv must name an executable")
	}
	cleanArgv := make([]string, len(spec.Argv))
	for i, arg := range spec.Argv {
		if strings.ContainsRune(arg, 0) {
			return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: argv contains NUL")
		}
		if arg == "--process-per-session" || strings.HasPrefix(arg, "--process-per-session=") {
			return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: --process-per-session is not supported on shared shard host")
		}
		cleanArgv[i] = arg
	}

	if spec.Env == nil {
		return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: explicit env is required")
	}
	cleanEnv := make([]string, 0, len(spec.Env))
	seen := make(map[string]bool, len(spec.Env))
	for _, entry := range spec.Env {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || key == "" || strings.ContainsRune(entry, 0) {
			return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: env must contain KEY=value entries")
		}
		if isScrubbedHostEnvKey(key) {
			continue
		}
		if strings.EqualFold(key, "GODEBUG") && hasHTTP2DebugSetting(val) {
			return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: GODEBUG http2debug trace is not supported on shared shard host")
		}
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		if seen[key] {
			return wsholdergo.SpawnSpec{}, zero, zero, errors.New("acpshard: duplicate environment key")
		}
		seen[key] = true
		cleanEnv = append(cleanEnv, key+"="+val)
	}
	slices.Sort(cleanEnv)

	hostSpec := wsholdergo.SpawnSpec{
		Kind:      "worker",
		Mode:      "pipe",
		Argv:      cleanArgv,
		Cwd:       cleanDir,
		Env:       cleanEnv,
		RingBytes: spec.RingBytes,
	}
	return hostSpec, hashStrings(cleanArgv), hashStrings(cleanEnv), nil
}

func isScrubbedHostEnvKey(key string) bool {
	if strings.EqualFold(key, "PWD") {
		return true
	}
	if len(key) >= len("WS_HOSTED_SESSION") && strings.EqualFold(key[:len("WS_HOSTED_SESSION")], "WS_HOSTED_SESSION") {
		return true
	}
	return false
}

func hasHTTP2DebugSetting(val string) bool {
	for _, part := range strings.Split(val, ",") {
		part = strings.TrimSpace(part)
		if strings.EqualFold(part, "http2debug") || (len(part) > len("http2debug=") && strings.EqualFold(part[:len("http2debug=")], "http2debug=")) {
			return true
		}
	}
	return false
}

func hashStrings(items []string) [32]byte {
	h := sha256.New()
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(items)))
	h.Write(lenBuf[:])
	for _, s := range items {
		binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(s)))
		h.Write(lenBuf[:])
		h.Write([]byte(s))
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

type diagWriter struct {
	mu        sync.Mutex
	w         io.Writer
	limit     int
	written   int
	truncated bool
}

func newDiagWriter(w io.Writer, limit int) *diagWriter {
	return &diagWriter{w: w, limit: limit}
}

func (d *diagWriter) writeNote(msg string) {
	if d == nil || d.w == nil {
		return
	}
	d.writeBytes([]byte(msg + "\n"))
}

func (d *diagWriter) writeSanitizedLine(line []byte) {
	if d == nil || d.w == nil {
		return
	}
	redacted := redactTokens(line)
	frame := make([]byte, len(redacted)+1)
	copy(frame, redacted)
	frame[len(redacted)] = '\n'
	d.writeBytes(frame)
}

func (d *diagWriter) writeBytes(b []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.w == nil || d.truncated {
		return
	}
	if d.written+len(b) > d.limit {
		const marker = "... [acpshard diagnostics truncated]\n"
		if rem := d.limit - d.written; rem > 0 {
			if rem > len(b) {
				rem = len(b)
			}
			_, _ = d.w.Write(b[:rem])
		}
		_, _ = d.w.Write([]byte(marker))
		d.written = d.limit
		d.truncated = true
		return
	}
	_, _ = d.w.Write(b)
	d.written += len(b)
}

func redactTokens(line []byte) []byte {
	if len(line) == 0 {
		return nil
	}
	out := make([]byte, 0, len(line))
	i := 0
	for i < len(line) {
		if prefixEnd, tokenEnd, ok := matchAuthSchemeToken(line, i); ok {
			out = append(out, line[i:prefixEnd]...)
			out = append(out, "[REDACTED]"...)
			i = tokenEnd
			continue
		}
		if n := matchPrefixFold(line[i:], "ws_hosted_session"); n > 0 {
			eq := bytes.IndexByte(line[i+n:], '=')
			if eq >= 0 && isEnvIdent(line[i+n:i+n+eq]) {
				prefixEnd := i + n + eq + 1
				out = append(out, line[i:prefixEnd]...)
				end := skipTokenValue(line, prefixEnd)
				out = append(out, "[REDACTED]"...)
				i = end
				continue
			}
		}
		if n := matchPrefixFold(line[i:], "x-ws-token"); n > 0 {
			rest := line[i+n:]
			if len(rest) > 0 && (rest[0] == ':' || rest[0] == '=') {
				out = append(out, line[i:i+n+1]...)
				pos := i + n + 1
				for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
					out = append(out, line[pos])
					pos++
				}
				end := skipTokenValue(line, pos)
				out = append(out, "[REDACTED]"...)
				i = end
				continue
			}
		}
		out = append(out, line[i])
		i++
	}
	return out
}

func matchAuthSchemeToken(line []byte, i int) (prefixEnd, tokenEnd int, ok bool) {
	for _, scheme := range []string{"bearer", "basic"} {
		n := matchPrefixFold(line[i:], scheme)
		if n > 0 && i+n < len(line) && (line[i+n] == ' ' || line[i+n] == '\t') {
			pos := i + n
			for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
				pos++
			}
			return pos, skipTokenValue(line, pos), true
		}
	}
	return 0, 0, false
}

func matchPrefixFold(b []byte, lowerPrefix string) int {
	if len(b) < len(lowerPrefix) {
		return 0
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return 0
		}
	}
	return len(lowerPrefix)
}

func isEnvIdent(b []byte) bool {
	for _, c := range b {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func skipTokenValue(b []byte, start int) int {
	i := start
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n', '"', '\'', ',', ';', ')', ']', '}':
			return i
		}
		i++
	}
	return i
}
