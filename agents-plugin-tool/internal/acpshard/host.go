package acpshard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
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
	defaultMaxHostStdinLines  = 1024
	defaultMaxHostStdinBytes  = 4 << 20
	defaultMaxHostLineBytes   = 16 << 20
	defaultMaxDiagLineBytes   = 16 << 10
	defaultMaxDiagBytes       = 1 << 20
	hostDrainFlushGrace       = 50 * time.Millisecond
	hostTermGrace             = 500 * time.Millisecond
	hostOutputDrainCutoff     = 2 * time.Second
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
	native     wsholdergo.Starter
	neutralDir string
	diag       *diagWriter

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

	stdinQueue      [][]byte
	stdinBytes      int
	stdinWake       chan struct{}
	stdinSpace      chan struct{}
	stdinDrainClose bool
	stdinAbort      bool

	hostStopping chan struct{}
	hostWaited   chan struct{}
	stdinDone    chan struct{}
	ioDone       chan struct{}

	hostExited  bool
	hostClosing bool
	hostClosed  bool
	closed      bool
	hostExit    wsholdergo.ExitStatus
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
func (h *Host) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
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
	hostSpec, argvDigest, envDigest, err := normalizeHostSpec(spec, h.neutralDir)
	if err != nil {
		return nil, err
	}

	for {
		h.mu.Lock()
		if h.closed || h.hostClosing || h.hostExited {
			h.mu.Unlock()
			return nil, errors.New("acpshard: shard host is closed")
		}
		if h.children[spec.ChildID] != nil {
			h.mu.Unlock()
			return nil, fmt.Errorf("acpshard: child %q is already active", spec.ChildID)
		}
		if h.starting {
			startDone := h.startDone
			h.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-startDone:
			}
			continue
		}
		if h.proc != nil {
			if argvDigest != h.argvDigest {
				h.mu.Unlock()
				return nil, errors.New("acpshard: argv differs from shard host")
			}
			if envDigest != h.envDigest {
				h.mu.Unlock()
				return nil, errors.New("acpshard: env differs from shard host")
			}
			vp := newVirtualProcess(h, spec.ChildID, h.hostPID)
			h.children[spec.ChildID] = vp
			h.router.ensureChild(spec.ChildID)
			h.mu.Unlock()
			return vp, nil
		}

		h.starting = true
		startDone := make(chan struct{})
		h.startDone = startDone
		h.mu.Unlock()

		proc, startErr := h.native.Start(ctx, hostSpec)
		hostSpec.Env = nil
		hostSpec.Argv = nil

		h.mu.Lock()
		h.starting = false
		h.startDone = nil
		close(startDone)
		if startErr != nil {
			h.mu.Unlock()
			return nil, startErr
		}
		if h.closed || h.hostClosing {
			h.mu.Unlock()
			cleanupAbortedHostProcess(proc)
			return nil, errors.New("acpshard: shard host closed during start")
		}

		h.proc = proc
		h.hostPID = proc.PID()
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

		vp := newVirtualProcess(h, spec.ChildID, h.hostPID)
		h.children[spec.ChildID] = vp
		h.router.ensureChild(spec.ChildID)

		go h.runStdinWriter(proc)
		go h.runStdoutReader(proc, stdoutDone)
		go h.runStderrReader(proc, stderrDone)
		go h.waitHost(proc, stdoutDone, stderrDone)
		h.mu.Unlock()
		return vp, nil
	}
}

// CloseHost shuts down the shared physical process if started, joins its I/O
// and process tree, and tolerates repeated calls when Process.Close fails.
func (h *Host) CloseHost() error {
	h.closeMu.Lock()
	defer h.closeMu.Unlock()

	for {
		h.mu.Lock()
		h.closed = true
		if h.startDone != nil {
			sd := h.startDone
			h.mu.Unlock()
			<-sd
			continue
		}
		proc := h.proc
		if proc == nil || h.hostClosed {
			h.mu.Unlock()
			return nil
		}
		exited := h.hostExited
		if !h.hostClosing {
			h.hostClosing = true
			h.stdinDrainClose = true
			h.wakeStdinLocked()
			h.broadcastStdinSpaceLocked()
		}
		hostWaited := h.hostWaited
		ioDone := h.ioDone
		stdinDone := h.stdinDone
		h.mu.Unlock()

		if !exited {
			_ = waitDrainOrExit(stdinDone, hostWaited, hostDrainFlushGrace)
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

		<-ioDone
		if err := proc.Close(); err != nil {
			return err
		}
		h.mu.Lock()
		h.hostClosed = true
		h.mu.Unlock()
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

func (h *Host) routeChildLine(p *virtualProcess, line []byte, stdinClosedCh <-chan struct{}) error {
	if len(line) > defaultMaxChildLineBytes {
		return errInputLineTooLarge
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
		if p.exited.Load() || h.hostExited || h.hostClosing || h.closed {
			h.mu.Unlock()
			return io.ErrClosedPipe
		}
		if len(h.stdinQueue) < defaultMaxHostStdinLines && h.stdinBytes+len(line)+1 <= defaultMaxHostStdinBytes {
			routes, err := h.router.fromChild(p.id, line)
			if err != nil {
				h.mu.Unlock()
				return err
			}
			h.applyRoutesLocked(routes)
			h.mu.Unlock()
			return nil
		}
		space := h.stdinSpace
		stopping := h.hostStopping
		h.mu.Unlock()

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
	h.mu.Unlock()
}

func (h *Host) stopChildLocked(p *virtualProcess, exit wsholdergo.ExitStatus) {
	if p == nil || p.exited.Load() {
		return
	}
	routes := h.router.stop(p.id)
	if !h.hostExited && !h.hostClosing && !h.closed {
		h.applyRoutesLocked(routes)
	}
	delete(h.children, p.id)
	p.finishLocked(exit)
}

func (h *Host) applyRoutesLocked(routes []route) {
	var queuedHost bool
	for _, rt := range routes {
		if rt.child == "" {
			frame := make([]byte, len(rt.line)+1)
			copy(frame, rt.line)
			frame[len(rt.line)] = '\n'
			h.stdinQueue = append(h.stdinQueue, frame)
			h.stdinBytes += len(frame)
			queuedHost = true
			continue
		}
		target := h.children[rt.child]
		if target == nil || target.exited.Load() {
			continue
		}
		if !target.stdout.enqueue(rt.line) {
			h.stopChildLocked(target, wsholdergo.ExitStatus{Code: -1, Reason: "output_overflow"})
		}
	}
	if queuedHost {
		h.wakeStdinLocked()
	}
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
	stdin := proc.Stdin()
	for {
		h.mu.Lock()
		if h.stdinAbort {
			h.stdinQueue = nil
			h.stdinBytes = 0
			h.broadcastStdinSpaceLocked()
			h.mu.Unlock()
			_ = stdin.Close()
			return
		}
		if len(h.stdinQueue) == 0 {
			if h.stdinDrainClose || h.hostExited {
				h.mu.Unlock()
				_ = stdin.Close()
				return
			}
			wake := h.stdinWake
			h.mu.Unlock()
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
		h.mu.Unlock()

		if err := writeFull(stdin, frame); err != nil {
			h.diag.writeNote("acpshard: physical host stdin write failed")
			_ = stdin.Close()
			h.mu.Lock()
			h.stdinAbort = true
			h.stdinQueue = nil
			h.stdinBytes = 0
			h.broadcastStdinSpaceLocked()
			h.mu.Unlock()
			return
		}
	}
}

func (h *Host) runStdoutReader(proc wsholdergo.Process, done chan struct{}) {
	defer close(done)
	readBoundedLines(
		proc.Stdout(),
		defaultMaxHostLineBytes,
		func(line []byte) {
			if len(line) == 0 {
				return
			}
			h.mu.Lock()
			if h.hostClosing || h.closed {
				h.mu.Unlock()
				return
			}
			routes, err := h.router.fromHost(line)
			if err != nil {
				h.mu.Unlock()
				h.diag.writeNote("acpshard: dropped invalid json-rpc line from host")
				return
			}
			h.applyRoutesLocked(routes)
			h.mu.Unlock()
		},
		func() {
			h.diag.writeNote("acpshard: host stdout line exceeded size limit")
		},
	)
}

func (h *Host) runStderrReader(proc wsholdergo.Process, done chan struct{}) {
	defer close(done)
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
	exit := normalizeHostExit(proc.Wait())

	h.mu.Lock()
	h.hostExited = true
	h.hostExit = exit
	h.stdinAbort = true
	h.stdinQueue = nil
	h.stdinBytes = 0
	if h.hostStopping != nil {
		close(h.hostStopping)
	}
	h.broadcastStdinSpaceLocked()
	h.wakeStdinLocked()
	drain := h.drain
	closing := h.hostClosing
	h.mu.Unlock()

	close(h.hostWaited)

	// Notify Service.EnterDrain before failing virtual children so active == 0
	// retires the crashed shard immediately instead of lingering for IdleGrace.
	if !closing && drain != nil {
		drain()
	}

	_ = proc.SignalTree("KILL")
	_ = proc.Stdin().Close()
	if finisher, ok := proc.(wsholdergo.ProcessOutputFinisher); ok {
		finisher.FinishOutput()
	}

	readers := make(chan struct{})
	go func() {
		<-stdoutDone
		<-stderrDone
		close(readers)
	}()

	cutoff := time.NewTimer(hostOutputDrainCutoff)
	select {
	case <-readers:
		cutoff.Stop()
	case <-cutoff.C:
		_ = proc.Stdout().Close()
		_ = proc.Stderr().Close()
		<-readers
	}

	<-h.stdinDone

	h.mu.Lock()
	for id, child := range h.children {
		h.router.stop(id)
		delete(h.children, id)
		child.finishLocked(exit)
	}
	close(h.ioDone)
	h.mu.Unlock()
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

func readBoundedLines(r io.Reader, maxLine int, onLine func([]byte), onOversize func()) {
	br := bufio.NewReaderSize(r, 64<<10)
	var accum []byte
	discarding := false

	for {
		frag, err := br.ReadSlice('\n')
		if err == nil {
			if discarding {
				discarding = false
				accum = accum[:0]
				if onOversize != nil {
					onOversize()
				}
				continue
			}
			if len(accum) == 0 {
				onLine(bytes.TrimRight(frag, "\r\n"))
			} else if len(accum)+len(frag) > maxLine {
				accum = accum[:0]
				if onOversize != nil {
					onOversize()
				}
			} else {
				accum = append(accum, frag...)
				onLine(bytes.TrimRight(accum, "\r\n"))
				accum = accum[:0]
			}
			continue
		}

		if errors.Is(err, bufio.ErrBufferFull) {
			if discarding {
				continue
			}
			if len(accum)+len(frag) > maxLine {
				accum = accum[:0]
				discarding = true
				continue
			}
			accum = append(accum, frag...)
			continue
		}

		if !discarding && (len(accum) > 0 || len(frag) > 0) {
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
		if n := matchPrefixFold(line[i:], "bearer "); n > 0 {
			out = append(out, line[i:i+n]...)
			i += n
			end := skipTokenValue(line, i)
			out = append(out, "[REDACTED]"...)
			i = end
			continue
		}
		if n := matchPrefixFold(line[i:], "basic "); n > 0 {
			out = append(out, line[i:i+n]...)
			i += n
			end := skipTokenValue(line, i)
			out = append(out, "[REDACTED]"...)
			i = end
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
