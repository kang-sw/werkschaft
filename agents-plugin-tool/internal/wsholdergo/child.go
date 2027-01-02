package wsholdergo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/regexcache"
)

type inputChunk struct {
	data []byte
	eof  bool
}

// shardReservation retains only fields needed to reproduce Spawn admission.
type shardReservation struct {
	ringBytes int
	ringSkip  string
	ringPulse string
}

type child struct {
	startedAt                                     string
	skip                                          *regexp.Regexp // immutable after admission
	beforeSkipMatch                               func()         // test barrier, immutable before readers start
	pulse                                         string
	pulseAt                                       time.Time
	coalesce                                      bool
	sentThrough                                   uint64
	capture                                       *frameCapture
	audit                                         []Event
	auditBytes                                    int
	anchor, index, sent, dropped, carry, runFirst uint64
	id, kind, state                               string
	session                                       json.RawMessage
	shardLaunch                                   *shardReservation // immutable settings, retained for Spawn retries
	digest                                        [32]byte
	metadata, launchBytes                         int
	expires                                       time.Time
	proc                                          Process
	pid, payloadPID                               int
	cpuAdvisory                                   *cpubudget.Advisory // immutable after publication
	pty                                           bool
	epoch                                         uint64
	attachment                                    *subscription
	attachedAt, terminalAt                        uint64
	ring                                          outputRing
	totals                                        Totals
	exit                                          *ExitStatus
	acked                                         bool
	evictionExited                                bool
	inputClosed                                   bool
	input                                         []inputChunk
	inputBytes                                    int
	inputWake                                     chan struct{}
	inputDone                                     chan struct{}
	launched                                      chan struct{}
	done                                          chan struct{}
	stopDone                                      chan struct{}
	stopErr                                       error
	cleanupWake                                   chan struct{}
	cleanupErr                                    error
}

func normalizeSpec(spec SpawnSpec) (SpawnSpec, [32]byte, int, error) {
	return normalizeSpecForKind(spec, holderCore)
}
func normalizeSpecForKind(spec SpawnSpec, kind holderType) (SpawnSpec, [32]byte, int, error) {
	var zero [32]byte
	if kind.isPTY() {
		if spec.Kind != "terminal" && spec.Kind != "pi-login" {
			return spec, zero, 0, bad("unsupported PTY child kind")
		}
		if spec.Mode != modePTY {
			return spec, zero, 0, bad("PTY holder requires pty mode")
		}
		if spec.Rows == 0 {
			spec.Rows = 24
		}
		if spec.Cols == 0 {
			spec.Cols = 80
		}
		if err := validateSize(spec.Rows, spec.Cols); err != nil {
			return spec, zero, 0, err
		}
		if spec.HTTP2Capture != nil || spec.RingSkip != "" || spec.RingPulse != "" || spec.Coalesce {
			return spec, zero, 0, bad("pipe output filters are unsupported for PTY")
		}
	} else {
		if spec.Rows != 0 || spec.Cols != 0 {
			return spec, zero, 0, bad("Core does not support terminal dimensions")
		}
		if spec.Kind != "lead" && spec.Kind != "worker" && spec.Kind != "exec" {
			return spec, zero, 0, bad("unsupported child kind")
		}
		if kind.isShard() && spec.Kind == "exec" {
			return spec, zero, 0, bad("shard holder does not support exec kind")
		}
		if spec.Mode != "" && spec.Mode != "pipe" {
			return spec, zero, 0, bad("Core supports pipe mode only")
		}
		if kind.isShard() && spec.HTTP2Capture != nil {
			return spec, zero, 0, bad("shard holder does not support http2_capture")
		}
	}
	if spec.Coalesce && spec.Kind != "exec" {
		return spec, zero, 0, bad("coalesce requires exec kind")
	}
	if spec.RingSkip != "" {
		if _, err := regexcache.Compile("^(?:" + spec.RingSkip + ")"); err != nil {
			return spec, zero, 0, bad("invalid ring_skip pattern")
		}
	}
	if spec.HTTP2Capture != nil {
		cfg := *spec.HTTP2Capture
		if !filepath.IsAbs(cfg.Path) {
			return spec, zero, 0, bad("http2_capture path must be absolute")
		}
		if cfg.MaxBytes == 0 {
			cfg.MaxBytes = 64 << 20
		}
		if cfg.MaxBytes < 1 {
			return spec, zero, 0, bad("http2_capture max_bytes must be positive")
		}
		spec.HTTP2Capture = &cfg
	}
	if !kind.isPTY() {
		spec.Mode = "pipe"
	}
	if spec.Env == nil {
		return spec, zero, 0, bad("explicit complete env is required")
	}
	spec.Env = append([]string{}, spec.Env...)
	if len(spec.Argv) == 0 || spec.Argv[0] == "" {
		return spec, zero, 0, bad("argv must name an executable")
	}
	if !filepath.IsAbs(spec.Cwd) || strings.ContainsRune(spec.Cwd, 0) {
		return spec, zero, 0, bad("cwd must be absolute")
	}
	spec.Cwd = filepath.Clean(spec.Cwd)
	launchBytes := 0
	for _, arg := range spec.Argv {
		if strings.ContainsRune(arg, 0) {
			return spec, zero, 0, bad("argv contains NUL")
		}
		launchBytes += len(arg) + 1
	}
	seen := make(map[string]bool, len(spec.Env))
	for i, env := range spec.Env {
		key, value, ok := strings.Cut(env, "=")
		if !ok || key == "" || strings.ContainsRune(env, 0) {
			return spec, zero, 0, bad("env must contain KEY=value entries")
		}
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
			spec.Env[i] = key + "=" + value
		}
		if seen[key] {
			return spec, zero, 0, bad("duplicate environment key")
		}
		seen[key] = true
		launchBytes += len(env) + 1
	}
	if launchBytes > 256<<10 {
		return spec, zero, 0, bad("argv/environment exceeds 256 KiB")
	}
	if len(spec.Session) > 16<<10 {
		return spec, zero, 0, bad("session exceeds 16 KiB")
	}
	if len(spec.Session) == 0 {
		spec.Session = json.RawMessage("null")
	}
	var session any
	dec := json.NewDecoder(bytes.NewReader(spec.Session))
	dec.UseNumber()
	if err := dec.Decode(&session); err != nil {
		return spec, zero, 0, bad("session must be JSON")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return spec, zero, 0, bad("session must contain one JSON value")
	}
	spec.Session, _ = json.Marshal(session)
	if len(spec.Input) > MaxInputBytes {
		return spec, zero, 0, bad("initial input exceeds 256 KiB")
	}
	if spec.RingBytes == 0 {
		spec.RingBytes = 32 << 20
		if spec.Kind == "exec" {
			spec.RingBytes = 4 << 20
		}
	}
	if spec.RingBytes < 1 || spec.RingBytes > 1<<30 {
		return spec, zero, 0, bad("ring_bytes must be 1..1073741824")
	}
	spec.Argv = append([]string(nil), spec.Argv...)
	sort.Strings(spec.Env)
	spec.Input = append([]byte(nil), spec.Input...)
	encoded, _ := json.Marshal(spec)
	return spec, sha256.Sum256(encoded), launchBytes, nil
}

// spawn admission happens only after complete validation. Duplicate requests
// compare a normalized digest and join the same launch; they never take over an
// existing attachment or retain another copy of its environment.
func (s *Service) spawn(ctx context.Context, conn *serverConn, raw SpawnSpec) (Status, error) {
	s.mu.Lock()
	if c := s.children[raw.ChildID]; c != nil && c.shardLaunch != nil {
		// Launch owns these settings for the reservation and every retry. The Go
		// path does not use ring_ceiling_bytes or exit_copy to write sidecars.
		o := c.shardLaunch
		raw.Session = c.session
		raw.RingBytes = int64(o.ringBytes)
		raw.RingSkip = o.ringSkip
		raw.RingPulse = o.ringPulse
	}
	s.mu.Unlock()
	spec, digest, launchBytes, err := normalizeSpecForKind(raw, holderKind(s.endpoint.Kind))
	if err != nil {
		return Status{}, err
	}
	var skip *regexp.Regexp
	if spec.RingSkip != "" {
		skip, err = regexcache.Compile("^(?:" + spec.RingSkip + ")")
		if err != nil {
			return Status{}, bad("invalid ring_skip pattern")
		}
	}
	if s.opts.Hooks.BeforeSpawnAdmission != nil {
		s.opts.Hooks.BeforeSpawnAdmission()
	}
	s.mu.Lock()
	if c := s.children[spec.ChildID]; s.state != "accepting" && (c == nil || c.state == "reserved" && (!s.logicalTenant || s.shutdownFence)) {
		s.mu.Unlock()
		return Status{}, refusal("draining", "holder is draining")
	}
	c, err := s.lookupLocked(spec.ChildID)
	if err != nil {
		s.mu.Unlock()
		return Status{}, err
	}
	if c.state != "reserved" {
		if c.digest != digest {
			s.mu.Unlock()
			return Status{}, refusal("id_conflict", "child ID has another normalized spec")
		}
		launched := c.launched
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return Status{}, uncertain("disconnected", ctx.Err().Error(), c.id)
		case <-launched:
		}
		return s.status(c.id)
	}
	if s.state != "accepting" && (!s.logicalTenant || s.shutdownFence) {
		s.mu.Unlock()
		return Status{}, refusal("draining", "holder is draining")
	}
	if !s.opts.Clock.Now().Before(c.expires) {
		s.removeChildLocked(c)
		s.pending--
		s.resetIdleLocked()
		s.scheduleLocked()
		s.mu.Unlock()
		return Status{}, uncertain("result_expired", "reservation expired", spec.ChildID)
	}
	metadata := len(spec.Session) + len(spec.Kind) + len(c.id) + 256
	if c.shardLaunch != nil {
		metadata += len(c.shardLaunch.ringSkip) + len(c.shardLaunch.ringPulse)
	}
	if s.metadata+metadata+launchBytes > s.opts.Limits.MetadataBytes-s.reservationHeadroom {
		s.mu.Unlock()
		return Status{}, refusal("capacity", "aggregate metadata capacity reached")
	}
	if !s.stdinFitsLocked(spec.Kind, 0, len(spec.Input)) {
		s.mu.Unlock()
		return Status{}, refusal("capacity", "stdin capacity reached")
	}
	c.state = "pending"
	c.kind = spec.Kind
	c.pty = spec.Mode == modePTY
	c.session = spec.Session
	c.digest = digest
	c.metadata = metadata
	c.launchBytes = launchBytes
	c.coalesce = spec.Coalesce
	c.skip = skip
	c.pulse = spec.RingPulse
	if spec.HTTP2Capture != nil {
		c.capture = &frameCapture{config: *spec.HTTP2Capture}
	}
	c.ring.limit = spec.RingBytes
	c.launched = make(chan struct{})
	c.done = make(chan struct{})
	c.inputWake = make(chan struct{}, 1)
	c.inputDone = make(chan struct{})
	c.cleanupWake = make(chan struct{}, 1)
	s.metadata += metadata + launchBytes
	if len(spec.Input) > 0 || spec.InputEOF {
		c.input = append(c.input, inputChunk{spec.Input, spec.InputEOF})
		s.addStdinLocked(c, len(spec.Input))
	}
	c.inputClosed = spec.InputEOF
	if conn != nil && !conn.closed {
		s.attachLocked(conn, c, 0)
	} else {
		c.epoch++
	}
	s.resetIdleLocked()
	s.scheduleLocked()
	s.mu.Unlock()
	// The admitted launch outlives the request connection. Cancellation must not
	// make a lost spawn reply look like permission to start a second child.
	go s.launch(c, spec)
	spec = SpawnSpec{}
	raw = SpawnSpec{}
	select {
	case <-ctx.Done():
		return Status{}, uncertain("disconnected", ctx.Err().Error(), c.id)
	case <-c.launched:
	}
	return s.status(c.id)
}
func (s *Service) launch(c *child, spec SpawnSpec) {
	monitorCPU := spec.MonitorCPU && spec.Kind == "exec" && spec.Mode == "pipe"
	p, err := s.opts.Starter.Start(context.Background(), spec)
	spec = SpawnSpec{}
	// Adapter calls must stay outside the shared Core/tenant lifecycle lock:
	// tenant recovery synchronously takes it to quarantine the failing tenant.
	pid := 0
	if err == nil {
		pid = p.PID()
	}
	s.mu.Lock()
	s.metadata -= c.launchBytes
	c.launchBytes = 0
	if err != nil {
		s.pending--
		s.clearInputLocked(c)
		close(c.inputDone)
		close(c.launched)
		// The Starter error is the launch failure's story: record it as the
		// optional Detail of the reason, so a consumer can explain the -1.
		s.finishLocked(c, ExitStatus{Code: -1, Reason: "launch_failed", Detail: err.Error()})
		s.mu.Unlock()
		return
	}
	c.proc = p
	c.pid = pid
	c.state = "running"
	c.startedAt = s.opts.Clock.Now().UTC().Format(time.RFC3339Nano)
	s.pending--
	s.active++
	s.wakeLocked(c)
	s.mu.Unlock()
	cpuMonitor := s.startCPUMonitor(c, p, monitorCPU)
	// Publish launch completion only after the monitor timer is armed. Besides
	// production ordering, this makes fake-clock monitor tests causal.
	s.mu.Lock()
	close(c.launched)
	s.mu.Unlock()
	var payloadDone chan struct{}
	if notifier, ok := p.(PayloadPIDNotifier); ok {
		payloadDone = make(chan struct{})
		pids := notifier.PayloadPIDs()
		go func() {
			defer close(payloadDone)
			for pid := range pids {
				if pid <= 0 {
					continue
				}
				s.mu.Lock()
				c.payloadPID = pid
				if c.attachment != nil {
					c.attachment.payloadPIDPending = true
					s.notifyChildLocked(c)
				}
				s.mu.Unlock()
				return
			}
		}()
	}
	go s.inputLoop(c)
	readers := make(chan struct{})
	go func() {
		done := make(chan struct{})
		go func() { s.readOutput(c, p.Stderr(), "stderr"); close(done) }()
		s.readOutput(c, p.Stdout(), "stdout")
		<-done
		close(readers)
	}()
	// One and only one direct-process waiter, even during Stop/Shutdown.
	exit := p.Wait()
	cpuMonitor.finish()
	// The notifier closes before Wait returns; join its buffered publication
	// so even an instant exit retains the payload PID before becoming terminal.
	if payloadDone != nil {
		<-payloadDone
	}
	// A root exit is not tree completion: descendants can still hold the pipes.
	if err := p.SignalTree("KILL"); err != nil {
		exit.Reason = "tree_cleanup_failed"
	}
	p.Stdin().Close()
	if finisher, ok := p.(ProcessOutputFinisher); ok {
		finisher.FinishOutput()
	}
	cutoff := make(chan struct{})
	timer := s.opts.Clock.AfterFunc(2*time.Second, func() { close(cutoff) })
	select {
	case <-readers:
	case <-cutoff:
		p.Stdout().Close()
		p.Stderr().Close()
		<-readers
		exit.Reason = "output_drain_cutoff"
	}
	timer.Stop()
	// Release queued input and wake the writer before joining it. Stdin.Close
	// interrupts a blocked write; no service lock is held across that operation.
	s.mu.Lock()
	s.clearInputLocked(c)
	c.inputClosed = true
	s.wakeLocked(c)
	s.mu.Unlock()
	<-c.inputDone
	for {
		if err := p.Close(); err == nil {
			break
		} else {
			s.mu.Lock()
			c.cleanupErr = err
			c.state = "cleanup_pending"
			s.notifyChildLocked(c)
			s.mu.Unlock()
		}
		var ready <-chan struct{}
		if notifier, ok := p.(CleanupNotifier); ok {
			ready = notifier.CleanupReady()
		}
		select {
		case <-c.cleanupWake:
		case <-ready:
		}
	}
	if c.capture != nil {
		c.capture.close()
	}
	s.mu.Lock()
	s.active--
	s.finishLocked(c, exit)
	s.mu.Unlock()
}
func (s *Service) finishLocked(c *child, exit ExitStatus) {
	if s.tenantPanic != nil && s.tenantPanic.failed {
		exit = ExitStatus{Code: -1, Reason: "tenant_panic"}
	}
	if c.startedAt == "" {
		c.startedAt = s.opts.Clock.Now().UTC().Format(time.RFC3339Nano)
	}
	exit.StoppedAt = s.opts.Clock.Now().UTC().Format(time.RFC3339Nano)
	c.state = "exited"
	c.exit = &exit
	c.inputClosed = true
	s.ordinal++
	c.terminalAt = s.ordinal
	s.unconsumed++
	totals := c.totals
	e := Event{Op: "exit", ChildID: c.id, Seq: c.ring.next, Totals: &totals, Exit: &exit, CPUAdvisory: c.cpuAdvisory}
	c.ring.next++
	c.ring.terminal = &e
	s.updateEvictionLocked(c)
	close(c.done)
	s.notifyChildLocked(c)
	s.evictTerminalLocked()
	s.resetIdleLocked()
	s.scheduleLocked()
	s.maybeCloseLocked()
}
func (s *Service) appendOutputLocked(c *child, stream string, data []byte, partial bool) {
	offset := c.totals.Stdout
	if stream == "stderr" {
		offset = c.totals.Stderr
		c.totals.Stderr += uint64(len(data))
	} else {
		c.totals.Stdout += uint64(len(data))
	}
	combined := c.totals.Combined
	c.totals.Combined += uint64(len(data))
	// Selection advances the cursor and sentThrough under this lock. Once
	// selected, a record is immutable while encoding and writing outside it.
	merged := false
	if c.coalesce && len(c.ring.records) > 0 {
		last := &c.ring.records[len(c.ring.records)-1]
		if last.event.Seq > c.sentThrough && last.event.Stream == stream && (c.attachment == nil || last.event.Seq >= c.attachment.cursor) && len(last.event.Data)+len(data) <= 64<<10 {
			last.event.Data = append(last.event.Data, data...)
			last.event.Partial = partial
			last.bytes += int64(len(data))
			c.ring.bytes += int64(len(data))
			s.outputBytes += int64(len(data))
			merged = true
		}
	}
	if !merged {
		e := Event{Op: "output", ChildID: c.id, Seq: c.ring.next, Stream: stream, Data: append([]byte(nil), data...), StreamOffset: offset, CombinedOffset: combined, Partial: partial}
		c.ring.next++
		s.ordinal++
		cost := int64(len(data) + 256)
		c.ring.records = append(c.ring.records, ringRecord{e, s.ordinal, cost})
		c.ring.bytes += cost
		s.outputBytes += cost
	}
	s.trimOutputLocked(c)
	s.notifyChildLocked(c)
}
func (s *Service) wakeLocked(c *child) {
	select {
	case c.inputWake <- struct{}{}:
	default:
	}
}
func (s *Service) clearInputLocked(c *child) {
	s.addStdinLocked(c, -c.inputBytes)
	c.input = nil
}

// stdinRoleLocked returns the role bucket counter and cap for a spawn kind.
// Role derives only from the validated, immutable SpawnSpec.Kind.
func (s *Service) stdinRoleLocked(kind string) (*int, int) {
	if kind == "exec" {
		return &s.execStdin, s.opts.Limits.ExecStdinBytes
	}
	return &s.nonExecStdin, s.opts.Limits.NonExecStdinBytes
}

// stdinFitsLocked reports whether n more bytes fit the child, role and
// aggregate stdin caps given the child's currently queued bytes.
func (s *Service) stdinFitsLocked(kind string, queued, n int) bool {
	role, roleCap := s.stdinRoleLocked(kind)
	return queued+n <= s.opts.Limits.ChildStdinBytes && *role+n <= roleCap && s.stdinBytes+n <= s.opts.Limits.StdinBytes
}

// addStdinLocked moves the child, its role bucket and the aggregate together
// (n < 0 releases), so stdinBytes == execStdin + nonExecStdin always holds.
func (s *Service) addStdinLocked(c *child, n int) {
	role, _ := s.stdinRoleLocked(c.kind)
	c.inputBytes += n
	*role += n
	s.stdinBytes += n
}
func (s *Service) inputLoop(c *child) {
	defer close(c.inputDone)
	for {
		s.mu.Lock()
		if len(c.input) == 0 {
			closed := c.inputClosed
			s.mu.Unlock()
			if closed {
				if !c.pty {
					c.proc.Stdin().Close()
				}
				return
			}
			<-c.inputWake
			continue
		}
		chunk := c.input[0]
		c.input[0] = inputChunk{}
		c.input = c.input[1:]
		s.mu.Unlock()
		err := writeFull(c.proc.Stdin(), chunk.data)
		if err == nil && chunk.eof && c.pty {
			err = writeFull(c.proc.Stdin(), terminalEOF())
		}
		s.mu.Lock()
		// Cleanup may already have released the whole queue, including in-flight
		// bytes. Subtract only the still-accounted portion.
		s.addStdinLocked(c, -min(len(chunk.data), c.inputBytes))
		if err != nil || chunk.eof {
			c.inputClosed = true
			s.clearInputLocked(c)
		}
		s.mu.Unlock()
		if err != nil || chunk.eof {
			if !c.pty {
				c.proc.Stdin().Close()
			}
			return
		}
	}
}
func (s *Service) writableLocked(conn *serverConn, id string, epoch uint64) (*child, error) {
	c, err := s.lookupLocked(id)
	if err != nil {
		return nil, err
	}
	if epoch == 0 || c.epoch != epoch || c.attachment == nil || c.attachment.conn != conn {
		return nil, refusal("detached", "attachment epoch was replaced")
	}
	return c, nil
}
func (s *Service) stdin(conn *serverConn, id string, epoch uint64, data []byte, eof bool) (int, error) {
	if len(data) > MaxInputBytes {
		return 0, bad("stdin exceeds 256 KiB")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.writableLocked(conn, id, epoch)
	if err != nil {
		return 0, err
	}
	return s.queueInputLocked(c, data, eof)
}

func (s *Service) queueInputLocked(c *child, data []byte, eof bool) (int, error) {
	if c.inputClosed {
		if eof && len(data) == 0 {
			return 0, nil
		}
		return 0, refusal("input_closed", "child input is closed")
	}
	if !s.stdinFitsLocked(c.kind, c.inputBytes, len(data)) {
		return 0, refusal("capacity", "stdin queue is full")
	}
	if len(data) > 0 || eof {
		c.input = append(c.input, inputChunk{append([]byte(nil), data...), eof})
		s.addStdinLocked(c, len(data))
		if eof {
			c.inputClosed = true
		}
		s.wakeLocked(c)
	}
	return len(data), nil
}
func (s *Service) signal(conn *serverConn, id string, epoch uint64, signal string) error {
	data, err := signalInput(holderKind(s.endpoint.Kind).isPTY(), signal)
	if err != nil {
		return err
	}
	s.mu.Lock()
	c, err := s.writableLocked(conn, id, epoch)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	p := c.proc
	state := c.state
	if state == "exited" {
		s.mu.Unlock()
		return nil
	}
	if p == nil {
		s.mu.Unlock()
		return refusal("pending", "child has not started")
	}
	if len(data) != 0 {
		_, err = s.queueInputLocked(c, data, false)
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	return p.SignalTree(signal)
}
func (s *Service) stop(conn *serverConn, id string, epoch uint64) error {
	s.mu.Lock()
	c, err := s.writableLocked(conn, id, epoch)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.stopChild(context.Background(), c, 5*time.Second)
}
func (s *Service) requestStop(conn *serverConn, id string, epoch uint64) error {
	s.mu.Lock()
	c, err := s.writableLocked(conn, id, epoch)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if c.state == "exited" || c.stopDone != nil {
		s.mu.Unlock()
		return nil
	}
	c.stopDone = make(chan struct{})
	done := c.stopDone
	s.mu.Unlock()
	// Ownership is installed before the acceptance reply; transport cancellation
	// cannot cancel TERM/grace/KILL or permit a competing stop sequence.
	go func() {
		err := s.terminate(context.Background(), c, 5*time.Second)
		s.mu.Lock()
		c.stopErr = err
		close(done)
		c.stopDone = nil
		s.mu.Unlock()
	}()
	return nil
}

func (s *Service) stopChild(ctx context.Context, c *child, grace time.Duration) error {
	s.mu.Lock()
	if c.state == "exited" {
		s.mu.Unlock()
		return nil
	}
	if c.stopDone != nil {
		done := c.stopDone
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
		s.mu.Lock()
		err := c.stopErr
		s.mu.Unlock()
		return err
	}
	c.stopDone = make(chan struct{})
	done := c.stopDone
	s.mu.Unlock()
	err := s.terminate(ctx, c, grace)
	s.mu.Lock()
	c.stopErr = err
	close(done)
	c.stopDone = nil
	s.mu.Unlock()
	return err
}
func (s *Service) terminate(ctx context.Context, c *child, grace time.Duration) error {
	// A pending starter is required to finish within the launch contract; this
	// bounded wait reports remaining without forgetting the admitted launch.
	if !s.waitFor(ctx, c.launched, grace+2*time.Second) {
		return refusal("cleanup_pending", "child launch is still pending")
	}
	s.mu.Lock()
	p := c.proc
	exited := c.state == "exited"
	s.mu.Unlock()
	if exited {
		return nil
	}
	if p == nil {
		return nil
	}
	if grace > 0 {
		if err := p.SignalTree("TERM"); err != nil {
			if e, ok := err.(*Error); !ok || e.Code != "unsupported_signal" {
				return err
			}
		} else if s.waitFor(ctx, c.done, grace) {
			return nil
		}
	}
	if err := p.SignalTree("KILL"); err != nil {
		return err
	}
	s.mu.Lock()
	select {
	case c.cleanupWake <- struct{}{}:
	default:
	}
	s.mu.Unlock()
	if !s.waitFor(ctx, c.done, 2*time.Second) {
		return refusal("cleanup_pending", "owned child has not completed cleanup (cleanup in flight; retry exec.stop or exec.tail — the job ends stopped once the process tree drains)")
	}
	return nil
}
func (s *Service) waitFor(ctx context.Context, done <-chan struct{}, budget time.Duration) bool {
	select {
	case <-done:
		return true
	default:
	}
	expired := make(chan struct{})
	t := s.opts.Clock.AfterFunc(budget, func() { close(expired) })
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	case <-expired:
		return false
	}
}
