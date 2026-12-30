package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// A lead conversation's process runs under a session holder
// (internal/wsholder), so it outlives the daemon: the holder owns the child
// and keeps its output in a ring, and each daemon attaches and replays.
// One holder serves one process; a stop, a settings change, or an exit ends
// the holder with it, and the next start launches a new one.

// HolderHost is the session holder manager as the runner uses it
// (ManagerHost over *wsholder.Manager).
type HolderHost interface {
	// AddSink adds a receiver of every attached holder's events; the runner
	// adds itself before the first scan.
	AddSink(sink wsholder.Sink)
	// Scan attaches to every holder not attached yet.
	Scan()
	List() wsholder.Listing
	// LaunchWith starts a holder that records spec.Session in its
	// descriptor and returns its id.
	LaunchWith(spec wsholder.LaunchSpec) (string, error)
	Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error)
	Input(id string, data []byte, eof bool) error
	Status(id string) (wsholder.AttachInfo, error)
	// Stop ends holder id and its child, and returns once both are gone.
	Stop(id string) error
}

// ManagerHost is *wsholder.Manager as a HolderHost.
type ManagerHost struct{ *wsholder.Manager }

func (h ManagerHost) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	c := h.Client(id)
	if c == nil {
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}
	return c.Spawn(spec)
}

func (h ManagerHost) Input(id string, data []byte, eof bool) error {
	c := h.Client(id)
	if c == nil {
		return wsholder.ErrDetached
	}
	return c.Input(data, eof)
}

func (h ManagerHost) Status(id string) (wsholder.AttachInfo, error) {
	c := h.Client(id)
	if c == nil {
		return wsholder.AttachInfo{}, wsholder.ErrDetached
	}
	return c.Status()
}

// HolderStopRequester is the optional HolderHost operation that asks holder
// id to end its child and exit, returning once the holder took the request
// rather than once both are gone (ManagerHost; wsholder.Client.Stop). The
// holder then ends its child on its own (TERM, its stop grace, KILL). A
// daemon shutdown uses it so it does not wait out each child's exit; a host
// without it is asked through Stop.
type HolderStopRequester interface {
	RequestStop(id string) error
}

// RequestStop asks an attached holder to stop without waiting for it to go.
func (h ManagerHost) RequestStop(id string) error {
	c := h.Client(id)
	if c == nil {
		return wsholder.ErrDetached
	}
	return c.Stop()
}

// requestHolderStop asks holder id to stop, without waiting when the host
// can (HolderStopRequester).
func (r *Runner) requestHolderStop(id string) error {
	hosts := r.opts.Holders
	if hosts == nil {
		return errors.New("no session holder host")
	}
	if q, ok := hosts.(HolderStopRequester); ok {
		return q.RequestStop(id)
	}
	return hosts.Stop(id)
}

// holderKindLead is the kind a lead conversation's holder records in its
// descriptor.
const holderKindLead = "lead"

// Retained name check: the holder kind an older daemon wrote into a still-running
// holder's descriptor (TestWorkerHolderOwnership).
const holderKindPiWorker = "pi-worker"
const holderKindAgentWorker = "agent-worker"

// Hosted lead and worker holders retain output for rejoin and can grow
// while the daemon is behind. Terminal holders keep the manager's default.
const (
	leadRingBytes        = 32 << 20
	leadRingCeilingBytes = 1 << 30
)

// holderSession is the descriptor a lead conversation's holder records.
type holderSession struct {
	Kind    string `json:"kind"`
	Backend string `json:"backend,omitempty"`
	ReplyID string `json:"reply_id"`
	Cwd     string `json:"cwd,omitempty"`
	Label   string `json:"label,omitempty"`
	// ParentReplyID is the spawning session's reply id (Record.Parent), so
	// the dashboard's holder listing can nest a worker under its lead. Not
	// part of ownership matching; an older descriptor lacks it.
	ParentReplyID string `json:"parent_reply_id,omitempty"`
	// Capability is the hash of the worker record's association nonce
	// or, for an older record, the hash of its saved token.
	Capability string `json:"capability,omitempty"`
}

// holderTable routes the holders' events to the processes they belong to.
type holderTable struct {
	mu       sync.Mutex
	procs    map[string]*holderChild
	rejected map[string]bool
	// A retained dead binding fences orphan sweeps but still needs retirement.
	// Only foreign or released leads deny that explicit stop as well.
	rejectedLeads map[string]bool
}

func (t *holderTable) add(id string, h *holderChild) {
	t.mu.Lock()
	if t.procs == nil {
		t.procs = map[string]*holderChild{}
	}
	t.procs[id] = h
	t.mu.Unlock()
}

func (t *holderTable) remove(id string, h *holderChild) {
	t.mu.Lock()
	if t.procs[id] == h {
		delete(t.procs, id)
	}
	t.mu.Unlock()
}

// HolderEvent is the runner's wsholder.Sink: an event of a holder that
// serves a conversation goes to its process; any other holder's is not the
// runner's.
func (t *holderTable) HolderEvent(id string, ev wsholder.Event) {
	t.mu.Lock()
	h := t.procs[id]
	if h != nil && h.admissionEvents != nil {
		// Count before unlocking so removal fences even a callback that
		// has looked up the old binding but has yet to enter event.
		h.admissionEvents.Add(1)
		defer h.admissionEvents.Done()
	}
	t.mu.Unlock()
	if h != nil {
		h.event(ev)
	}
}

// shardHostIdentityReader is an optional local view of the physical process
// serving a virtual child. A PID alone cannot identify a tenant across drains.
type shardHostIdentityReader interface {
	ShardHostIdentity(id string) (coreGenID, tenantIncarnationID string, physicalPID int, ok bool)
}

// holderChild is a lead process's child under a session holder: the
// streamProcess's transport and the receiver of the holder's records.
type holderChild struct {
	host    HolderHost
	table   *holderTable
	session holderSession
	// id is the holder. Set before start, the process attaches to that
	// running holder instead of spawning (a daemon restart); start fills it
	// for a spawn.
	id string
	// skipTo is the last record sequence the runner applied under an
	// earlier daemon: records up to it are replay.
	skipTo uint64
	// idleSeq is immutable during replay. Only loss through this boundary
	// is harmless, even when the previous daemon applied later records.
	idleSeq uint64
	// turnSeq is the open worker turn's boundary in this holder's sequence
	// at attach, trusted only while turnBound. steersPending records whether
	// that attach still awaited an answer to a journaled steer. All three are
	// immutable during replay, unlike the record they were copied from.
	turnSeq       uint64
	turnBound     bool
	steersPending bool
	// codexWorkerTurnID is the open worker turn's Codex id at attach, "" when
	// the record proved none. A turn start seen during replay never fills it.
	codexWorkerTurnID string
	// ringSkip is the launch's wsholder.LaunchSpec.RingSkip: output lines
	// the backend's mapper drops, kept out of the ring.
	ringSkip string
	// ringPulse is the launch's wsholder.LaunchSpec.RingPulse: a content-free
	// replacement emitted at a bounded rate for skipped output.
	ringPulse string
	// http2Capture is the spawn's wsholder.SpawnSpec.HTTP2Capture.
	http2Capture *wsholder.HTTP2Capture
	// spawned, when set, records a new holder and child PID as soon as the
	// spawn succeeds, before the backend's handshake (open) completes, so a
	// daemon replaced during that window finds the process in the record
	// instead of sweeping it as an orphan (LeadSpec.Spawned for workers).
	spawned func(id string, pid int)
	// shardEnabled records whether the opt-in multiplexer setting is
	// enabled for this launch.
	shardEnabled  bool
	shardVersions *shardVersionCache
	shardLog      io.Writer
	shardProfiles *shardProfiles
	// credGen starts at the runner's sample. A backend that queues shard
	// admission can resample after waiting, leaving the original sample
	// on the conversation for conservative auth refresh detection.
	credGen     uint64
	slotCredGen func(harness, slot string) uint64
	// shardKey, when non-nil, routes start through wsholder.ShardHost.LaunchShard
	// instead of LaunchWith.
	shardKey      *wsholder.ShardKey
	shardStartErr func() error
	// Only while a shard spawn is pending. Guarded by table.mu when listed.
	admissionEvents *sync.WaitGroup

	// Attached replay waits for record/descriptor ownership classification. The
	// holder's replay reply precedes ring events, so Scan can finish while
	// the event reader waits here with bounded socket backpressure. Audit and
	// control messages can precede that reply and must never wait here.
	attachReady chan struct{}
	attachOnce  sync.Once

	proc *streamProcess
	base string
	pid  int

	// The fields below are the event goroutine's, but for target, which
	// replayUntil sets under mu.
	mu        sync.Mutex
	partial   []byte
	last      uint64
	replaying bool
	target    uint64
	targetSet bool
	// wrapped is set by replayUntil when the holder's ring has dropped
	// records, whether while no daemon was attached or before the earlier
	// daemon let go.
	wrapped bool
	// first is the first buffered sequence replayUntil was told, 0 until
	// then. wrapBeforeTurn qualifies wrapped (Event.lossBeforeTurn).
	first          uint64
	wrapBeforeTurn bool
	stopErr        error
	// killed records this daemon's kill request under mu, before Stop runs.
	killed bool
}

func (h *holderChild) resumeFrom(rec Record) {
	h.id, h.skipTo = rec.HolderID, rec.HolderSeq
	if rec.HolderIdleSeq > 0 && rec.HolderIdleSends == rec.Sends {
		h.idleSeq = rec.HolderIdleSeq
	}
	h.turnSeq = rec.TurnStartSeq
	h.turnBound = !rec.Lead && rec.Parent != nil && rec.TurnOpen &&
		rec.HolderID != "" && rec.TurnStartHolderID == rec.HolderID
	h.steersPending = len(rec.Steered) != 0
	h.codexWorkerTurnID = rec.codexWorkerTurnID()
}

// lossBeforeTurn reports whether a loss that ends just before record next
// leaves the open turn whole. A pending steer has no turn identity, so its
// answer may be any lost record the earlier daemon had not applied.
func (h *holderChild) lossBeforeTurn(next uint64) bool {
	return h.turnBound && next <= h.turnSeq+1 && (!h.steersPending || next <= h.skipTo+1)
}

// start makes h the child of p: it attaches to the holder h.id names, or
// launches a holder and spawns cmd under it.
func (h *holderChild) start(p *streamProcess, cmd *exec.Cmd) error {
	h.proc, h.base = p, filepath.Base(cmd.Path)
	p.child, p.holder = h, h
	if h.id != "" {
		h.replaying = true
		p.startAudit(h.id)
		h.auditAttach()
		h.table.add(h.id, h)
		h.auditAttach()
		return nil
	}
	raw, err := json.Marshal(h.session)
	if err != nil {
		return err
	}
	launchSpec := wsholder.LaunchSpec{
		Session:          raw,
		RingBytes:        leadRingBytes,
		RingCeilingBytes: leadRingCeilingBytes,
		RingSkip:         h.ringSkip,
		RingPulse:        h.ringPulse,
	}
	var sh wsholder.ShardHost
	shard := false
	if host, ok := h.host.(wsholder.ShardHost); ok && h.shardKey != nil {
		sh, shard = host, true
	}
	return h.startFresh(sh, shard, launchSpec, cmd)
}

// shardAdmissionRetryable reports whether a failed fresh start may bind this
// process to a fresh reservation. Only a definite pre-admission refusal, a
// pre-spawn cancellation, or an authoritative pre-spawn reservation expiry is
// retryable; ambiguous mutation outcomes and shutdown fences never are. An
// unknown holder is never retryable, even joined with a draining refusal.
func shardAdmissionRetryable(err error, reserved bool) bool {
	if err == nil || errors.Is(err, wsholder.ErrStopping) || errors.Is(err, wsholder.ErrExitAckPending) ||
		errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, errRunnerStopping) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var draining *wsholdergo.ErrHolderDraining
	if errors.As(err, &draining) {
		return true
	}
	var wire *wsholdergo.Error
	if !errors.As(err, &wire) {
		return false
	}
	if wire.PreAdmission && !wire.Uncertain && wire.Code == "draining" {
		return true
	}
	// A Spawn result_expired is the physical owner's authenticated proof that
	// a never-admitted reservation is gone. Replacement still re-enters tenant
	// admission with a new public identity; other uncertain outcomes stop.
	return reserved && !wire.PreAdmission && wire.Code == "result_expired"
}

// A sign-in can drain a reserved shard before Spawn admits the child, and an
// unspawned reservation can expire. Only a confirmed pre-spawn refusal,
// cancellation or authoritative expiry lets us bind this process to a fresh
// reservation on tenant admission. The non-shard path shares the loop but
// passes reserved=false to the classifier (reserved && shard below), so only
// shard starts retry an authoritative expiry; credential generation is
// resampled only for shard keys.
func (h *holderChild) startFresh(sh wsholder.ShardHost, shard bool, spec wsholder.LaunchSpec, cmd *exec.Cmd) error {
	const maxAttempts = 3
	var key wsholder.ShardKey
	if shard {
		key = *h.shardKey
	}
	h.admissionEvents = new(sync.WaitGroup)
	defer func() {
		h.shardStartErr = nil
		h.table.mu.Lock()
		h.admissionEvents = nil
		h.table.mu.Unlock()
	}()
	for attempt := 1; ; attempt++ {
		// Resample after the slot gate and on each retry, without raising
		// the conversation's original sample used for auth refresh.
		if shard && h.slotCredGen != nil {
			key.CredGen = max(key.CredGen, h.slotCredGen(key.Harness, key.Slot))
		}
		if h.shardStartErr != nil {
			if err := h.shardStartErr(); err != nil {
				return err
			}
		}
		var id string
		var launchErr error
		if shard {
			id, launchErr = sh.LaunchShard(spec, key)
		} else {
			id, launchErr = h.host.LaunchWith(spec)
		}
		reserved := launchErr == nil
		err := launchErr
		if err != nil {
			err = fmt.Errorf("start a session holder: %w", err)
		} else {
			err = h.spawn(id, cmd)
		}
		if !shardAdmissionRetryable(err, reserved && shard) {
			return err
		}
		// spawn removed the binding. Drain callbacks and the capture's
		// asynchronous adapter flush before reusing the process.
		h.admissionEvents.Wait()
		h.proc.closeAudit()
		h.proc.waitForAudit()
		h.proc.audit = nil
		h.id = ""
		if attempt >= maxAttempts {
			return err
		}
	}
}

func (h *holderChild) spawn(id string, cmd *exec.Cmd) error {
	h.id = id
	h.proc.startAudit(id)
	// Listed before the spawn, so no record of the child is missed.
	h.auditAttach()
	h.table.add(id, h)
	h.auditAttach()
	env := map[string]string{}
	for _, kv := range cmd.Env {
		if name, value, ok := strings.Cut(kv, "="); ok && name != "" {
			env[name] = value
		}
	}
	var st wsholder.ChildStatus
	var err error
	if h.shardStartErr != nil {
		err = h.shardStartErr()
	}
	if err == nil {
		st, err = h.host.Spawn(id, wsholder.SpawnSpec{Argv: append([]string{cmd.Path}, cmd.Args[1:]...), Cwd: cmd.Dir, Env: env, Mode: "pipe", HTTP2Capture: h.http2Capture})
	}
	if err != nil {
		h.table.remove(id, h)
		if stopErr := h.host.Stop(id); h.admissionEvents != nil &&
			(errors.Is(stopErr, wsholder.ErrStopping) || errors.Is(stopErr, wsholder.ErrExitAckPending)) {
			err = errors.Join(err, stopErr)
		}
		return fmt.Errorf("start %s: %w", h.base, err)
	}
	h.pid = st.PID
	if h.spawned != nil {
		h.spawned(id, st.PID)
	}
	return nil
}

// auditAttachHost is a holder host that reports a holder connection's
// negotiated audit channel (wsholder.Manager.AuditAttach).
type auditAttachHost interface {
	AuditAttach(id string) (wsholder.Event, bool)
}

// auditAttach hands capture the audit attach of the holder's current
// connection: the client delivered it when it attached, before this
// process was listed to receive it (a launch attaches before it returns; a
// rejoin may be listed after the scan). start reads it before and after the
// listing, so an attach in between is not missed; capture ignores a repeat
// of the same connection.
func (h *holderChild) auditAttach() {
	a, ok := h.host.(auditAttachHost)
	if !ok || h.proc.audit == nil {
		return
	}
	if ev, ok := a.AuditAttach(h.id); ok {
		h.proc.audit.holderEvent(ev)
	}
}

func (h *holderChild) name() string { return h.base }

func (h *holderChild) write(line []byte) error {
	if h.session.Kind == holderKindLead && (h.attachPending() || h.table.isRejected(h.id)) {
		return wsholder.ErrDetached
	}
	return h.host.Input(h.id, line, false)
}

// HolderCaptureNoter is the optional HolderHost operation that adds a line
// to a holder's frame capture (ManagerHost; wsholder.Client.CaptureNote).
type HolderCaptureNoter interface {
	CaptureNote(id, text string) (bool, error)
}

func (h ManagerHost) CaptureNote(id, text string) (bool, error) {
	c := h.Client(id)
	if c == nil {
		return false, wsholder.ErrDetached
	}
	return c.CaptureNote(text)
}

// noteCapture adds text to the holder's frame capture. The holder writes it
// only when its child was spawned with a capture; a holder that predates
// the operation answers unknown_op, which is no error here.
func (h *holderChild) noteCapture(text string) error {
	noter, ok := h.host.(HolderCaptureNoter)
	if !ok {
		return nil
	}
	_, err := noter.CaptureNote(h.id, text)
	var opErr *wsholder.OpError
	if errors.As(err, &opErr) && opErr.Code == "unknown_op" {
		return nil
	}
	return err
}

// kill may run on the holder's reader goroutine, which a stop's answer
// arrives on, so it does not wait.
func (h *holderChild) kill() {
	if h.session.Kind == holderKindLead && (h.attachPending() || h.table.isRejected(h.id)) {
		return
	}
	h.mu.Lock()
	h.killed = true
	h.mu.Unlock()
	go func(id string) { _ = h.host.Stop(id) }(h.id)
}

func inventoryHasHolder(inventory wsholder.Listing, id string) bool {
	return slices.ContainsFunc(inventory.Holders, func(info wsholder.Info) bool { return info.ID == id })
}

// exitAckPending reports a stop whose child exited while the holder still owes
// the exit acknowledgement. An error joined with any other failure does not
// count: errors.Unwrap never enters a join, so the other failure stays visible.
func exitAckPending(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if err == wsholder.ErrExitAckPending {
			return true
		}
	}
	return false
}

// A shard can disappear from the index between a listing and Stop.
// ErrUnknownHolderIncomplete wraps ErrUnknownHolder, so preserve it before
// applying the legacy rule that an unknown holder is already gone.
func stopHolder(host HolderHost, id string) error {
	err := host.Stop(id)
	if err == nil {
		return nil
	}
	shard := shardStartup.covers(id)
	if shard && errors.Is(err, wsholder.ErrUnknownHolderIncomplete) {
		return err
	}
	if !errors.Is(err, wsholder.ErrUnknownHolder) {
		return err
	}
	if shard {
		inventory := holderInventory(host, id)
		if inventory.Incomplete {
			return wsholder.ErrUnknownHolderIncomplete
		}
		if inventoryHasHolder(inventory, id) {
			return err
		}
	}
	return nil
}

// recordStopError retains an unconfirmed disposal error so releaseHolder keeps
// the holder fence instead of clearing the record as if disposal succeeded.
func (h *holderChild) recordStopError(err error) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.stopErr = err
	h.mu.Unlock()
}

// shardSessionInfo identifies the exact shard vchild binding for the
// degeneration ladder. ok is false for a dedicated (non-sharded) process.
func (p *streamProcess) shardSessionInfo() (id string, host HolderHost, key *wsholder.ShardKey, ok bool) {
	if p == nil || p.holder == nil || p.holder.shardKey == nil {
		return "", nil, nil, false
	}
	h := p.holder
	return h.id, h.host, h.shardKey, h.id != ""
}

// stop closes the child's input, waits closeGrace for it to exit on its
// own, then ends the holder, which terminates and finally kills the child.
// An input the holder refuses (it is gone, as after kill, or detached)
// never reaches the child, so no exit of its own can follow: the holder is
// ended at once rather than after a grace nothing can use.
func (h *holderChild) stop(exited <-chan struct{}) {
	if h.session.Kind == holderKindLead && (h.attachPending() || h.table.isRejected(h.id)) {
		h.recordStopError(wsholder.ErrUnknownHolderIncomplete)
		return
	}
	select {
	case <-exited:
	default:
		if err := h.host.Input(h.id, nil, true); err == nil {
			select {
			case <-exited:
			case <-time.After(closeGrace):
			}
		}
	}
	if err := stopHolder(h.host, h.id); err != nil {
		h.mu.Lock()
		h.stopErr = err
		h.mu.Unlock()
	}
}

func (h *holderChild) release() { h.table.remove(h.id, h) }

// event takes one holder event, on the holder's reader goroutine.
//
// Each branch advances last (seen) only after the record's feed, deliver or
// finish returned: a runner's replayUntil on another goroutine then cannot
// see the target reached, end the replay and deliver ReplayDone ahead of
// the record it covers. seen takes h.mu and never runs under feedMu.
func (h *holderChild) event(ev wsholder.Event) {
	if h.attachReady != nil && h.session.Kind == holderKindLead {
		switch ev.Event {
		case wsholder.EventAudit, wsholder.EventAuditFence, wsholder.EventAuditAttached, wsholder.EventAuditDetached:
			// Legacy readers deliver audit messages before reading the Replay
			// reply. Gate their bounded consumer, never this callback.
			if a := h.proc.audit; a != nil {
				a.holderEvent(ev)
			}
			return
		case "output", "gap", "exit":
			// Only ring records wait for ownership and advance replay.
		default:
			return
		}
	}
	if h.attachReady != nil {
		select {
		case <-h.attachReady:
		case <-h.proc.closing:
			return
		}
	}
	switch ev.Event {
	case wsholder.EventAudit, wsholder.EventAuditFence, wsholder.EventAuditAttached, wsholder.EventAuditDetached:
		// The audit channel (audit_capture.go): never a record of the ring.
		if a := h.proc.audit; a != nil {
			a.holderEvent(ev)
		}
		return
	case "output":
		switch ev.Stream {
		case "stderr":
			_, _ = h.proc.stderr.Write(ev.Data)
		case "stdout":
			h.partial = append(h.partial, ev.Data...)
			if len(h.partial) > maxLineBytes {
				h.partial = nil
				h.kill()
				h.proc.deliver(Event{Fatal: fmt.Errorf("reading %s output: a line exceeds %d bytes", h.base, maxLineBytes)})
			} else if !ev.Partial {
				line := bytes.TrimRight(h.partial, "\r\n")
				h.partial = nil
				h.proc.feed(line, ev.Seq, ev.Seq <= h.skipTo)
			}
		}
		h.seen(ev.Seq)
	case "gap":
		// The records From..To-1 left the ring before they reached this
		// daemon: a line in progress lost its middle and is no line.
		h.partial = nil
		if h.idleSeq == 0 || ev.To > h.idleSeq+1 {
			h.proc.deliver(Event{ReplayGap: true, lossBeforeTurn: h.lossBeforeTurn(ev.To)})
		}
		if ev.To > 1 {
			h.seen(ev.To - 1)
		}
	case "exit":
		var err error
		switch {
		case ev.Signal != nil && *ev.Signal != 0:
			err = fmt.Errorf("signal %d", *ev.Signal)
		case ev.ExitCode != nil && *ev.ExitCode != 0:
			err = fmt.Errorf("exit status %d", *ev.ExitCode)
		case ev.Reason != "":
			err = fmt.Errorf("holder exited (%s)", ev.Reason)
		}
		h.proc.finish(err)
		// Exit stays terminal: last advances after finish, and no check
		// follows, so an exit-target replay delivers no ReplayDone; a later
		// replayUntil only ends the replay, as deliver skips a finished stream.
		h.seen(ev.Seq)
		return
	}
	h.checkReplayed()
}

func (h *holderChild) seen(seq uint64) {
	h.mu.Lock()
	if seq > h.last {
		h.last = seq
	}
	h.mu.Unlock()
}

// buffered reports whether the record predates completion of the rejoin.
// A buffered record can be new to the runner and still lack an observation time.
func (h *holderChild) buffered(seq uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.targetSet {
		return seq <= h.target
	}
	return h.replaying
}

// replayUntil tells an attached process the first and the last record
// sequence the holder held when the daemon attached: once the last has been
// delivered the process sends ReplayDone, marked ReplayLost when the ring
// lost records after the last proven idle boundary. Without one even
// a wrap while attached can lose a turn start that skipTo cannot restore.
func (h *holderChild) replayUntil(first, target uint64) {
	h.mu.Lock()
	h.target, h.targetSet = target, true
	// The hub consumes replay_done. An entirely evicted ring has no
	// events to advance last, but its missing prefix reaches the target.
	if first > 1 && first-1 > h.last {
		h.last = first - 1
	}
	h.first, h.wrapped, h.wrapBeforeTurn = first, first > h.idleSeq+1, h.lossBeforeTurn(first)
	h.mu.Unlock()
	h.checkReplayed()
}

func (h *holderChild) checkReplayed() {
	h.mu.Lock()
	done := h.replaying && h.targetSet && h.last >= h.target
	if done {
		h.replaying = false
	}
	wrapped, beforeTurn := h.wrapped, h.wrapped && h.wrapBeforeTurn
	h.mu.Unlock()
	if done {
		h.proc.deliver(Event{ReplayDone: true, ReplayLost: wrapped, lossBeforeTurn: beforeTurn})
	}
}

// HolderInfo is the holder a process runs under and its child's PID (0 for
// an attached process, whose PID the record already holds); ok is false for
// the daemon's own child.
func (p *streamProcess) HolderInfo() (id string, pid int, ok bool) {
	if p.holder == nil {
		return "", 0, false
	}
	return p.holder.id, p.holder.pid, true
}

// HolderKilled reports whether this daemon requested the holder's stop via kill.
func (p *streamProcess) HolderKilled() bool {
	if p.holder == nil {
		return false
	}
	p.holder.mu.Lock()
	defer p.holder.mu.Unlock()
	return p.holder.killed
}

// ReplayUntil is holderChild.replayUntil for a process under a holder.
func (p *streamProcess) ReplayUntil(first, target uint64) {
	if p.holder != nil {
		p.holder.replayUntil(first, target)
	}
}

// replayFirst is the first sequence the holder still buffered at the rejoin,
// 0 while unknown.
func (p *streamProcess) replayFirst() uint64 {
	if p.holder == nil {
		return 0
	}
	p.holder.mu.Lock()
	defer p.holder.mu.Unlock()
	return p.holder.first
}

// StopError is why the holder could not be ended by Close, nil when it
// ended (or the process is the daemon's own child).
func (p *streamProcess) StopError() error {
	return p.holder.stopError()
}

// A failed handshake returns no process, but StartSpec still names the
// exact child the backend tried to stop.
func (h *holderChild) stopError() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopErr
}

// holderProcess is what the runner reads from a process under a holder;
// claudeProcess and piProcess have it through their streamProcess.
type holderProcess interface {
	HolderInfo() (id string, pid int, ok bool)
	HolderKilled() bool
	ReplayUntil(first, target uint64)
	StopError() error
	Detach() bool
}

// reject fences the orphan sweep for a holder this runner must leave alone,
// including a mismatched holder or one retained by a closed dead binding.
func (t *holderTable) reject(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.rejected == nil {
		t.rejected = map[string]bool{}
	}
	t.rejected[id] = true
}

func (t *holderTable) isRejected(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rejected[id]
}

func (t *holderTable) rejectLead(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.rejected == nil {
		t.rejected = map[string]bool{}
	}
	if t.rejectedLeads == nil {
		t.rejectedLeads = map[string]bool{}
	}
	t.rejected[id], t.rejectedLeads[id] = true, true
}

func (t *holderTable) isLeadRejected(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rejectedLeads[id]
}

func (h *holderChild) attachPending() bool {
	if h.attachReady != nil {
		select {
		case <-h.attachReady:
		default:
			return true
		}
	}
	return false
}

// allowHolderReplay opens the transport only after ownership classification.
func (p *streamProcess) allowHolderReplay() {
	if h := p.holder; h != nil && h.attachReady != nil {
		h.attachOnce.Do(func() {
			close(h.attachReady)
			if h.session.Kind == holderKindLead {
				h.auditAttach()
			}
		})
	}
}
