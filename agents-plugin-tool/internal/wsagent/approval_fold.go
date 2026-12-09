package wsagent

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

const DefaultRootEscalationTimeout = 90 * time.Second

type EscalationKind string

const (
	EscalationPendingOperation EscalationKind = "pending_operation"
	EscalationDeniedOperation  EscalationKind = "denied_operation"
	EscalationNoticeOnly       EscalationKind = "notice_only"
)

type EscalationTerminalReason string

const (
	EscalationAnswered        EscalationTerminalReason = "answered"
	EscalationTimeout         EscalationTerminalReason = "timeout"
	EscalationChildExit       EscalationTerminalReason = "child_exit"
	EscalationRootExit        EscalationTerminalReason = "root_exit"
	EscalationCanceled        EscalationTerminalReason = "canceled"
	EscalationStaleGeneration EscalationTerminalReason = "stale_generation"
	EscalationDaemonLoss      EscalationTerminalReason = "daemon_loss"
)

var (
	ErrEscalationUnauthorized    = errors.New("escalation answer unauthorized")
	ErrEscalationNotFound        = errors.New("escalation not found")
	ErrEscalationExpired         = errors.New("escalation expired")
	ErrEscalationClosed          = errors.New("escalation broker closed")
	ErrEscalationInvalid         = errors.New("invalid escalation")
	ErrEscalationDuplicate       = errors.New("duplicate escalation")
	ErrEscalationStaleGeneration = errors.New("stale escalation generation")
)

type EscalationTimer interface{ Stop() bool }
type EscalationClock interface {
	Now() time.Time
	AfterFunc(time.Duration, func()) EscalationTimer
}
type escalationWallClock struct{}

func (escalationWallClock) Now() time.Time { return time.Now() }
func (escalationWallClock) AfterFunc(d time.Duration, fn func()) EscalationTimer {
	return time.AfterFunc(d, fn)
}

type EscalationRetryer interface {
	Retry(ApprovalRequest, string) error
}
type EscalationSubmission struct {
	Kind                                        EscalationKind
	Request                                     ApprovalRequest
	ChildConvID, RootConvID, SourceLabel, Nonce string
	Generation                                  uint64
	Notice                                      *wslive.PermissionDenial
	Retryer                                     EscalationRetryer
	Settle                                      func(bool, string, EscalationTerminalReason)
}
type EscalationOutcome struct {
	Request ApprovalRequest
	Allow   bool
	Reason  EscalationTerminalReason
}
type escalationEntry struct {
	sub      EscalationSubmission
	deadline time.Time
	seq      uint64
	timer    EscalationTimer
}

// RootEscalationBroker holds only live operations; no approval survives Close.
type RootEscalationBroker struct {
	mu           sync.Mutex
	clock        EscalationClock
	timeout      time.Duration
	onChange     func(string)
	onNotice     func(string, *wslive.PermissionDenial)
	entries      map[string]*escalationEntry
	latestGen    map[string]uint64
	seq          uint64
	closed       bool
	stoppedRoots map[string]bool
}

func NewRootEscalationBroker(clock EscalationClock, timeout time.Duration, onChange func(string), onNotice func(string, *wslive.PermissionDenial)) *RootEscalationBroker {
	if clock == nil {
		clock = escalationWallClock{}
	}
	if timeout <= 0 {
		timeout = DefaultRootEscalationTimeout
	}
	return &RootEscalationBroker{clock: clock, timeout: timeout, onChange: onChange, onNotice: onNotice, entries: make(map[string]*escalationEntry), latestGen: make(map[string]uint64), stoppedRoots: make(map[string]bool)}
}
func copyEscalationRequest(req ApprovalRequest) ApprovalRequest {
	req.Input = append(req.Input[:0:0], req.Input...)
	return req
}
func (b *RootEscalationBroker) changed(root string) {
	if b.onChange != nil {
		b.onChange(root)
	}
}
func (b *RootEscalationBroker) Submit(sub EscalationSubmission) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrEscalationClosed
	}
	b.mu.Unlock()
	if sub.Kind == EscalationNoticeOnly {
		if sub.Notice != nil && b.onNotice != nil {
			notice := *sub.Notice
			b.onNotice(sub.RootConvID, &notice)
		}
		return nil
	}
	if (sub.Kind != EscalationPendingOperation && sub.Kind != EscalationDeniedOperation) || sub.Request.ID == "" || sub.ChildConvID == "" || sub.RootConvID == "" || sub.ChildConvID == sub.RootConvID || sub.Generation == 0 || sub.Settle == nil || (sub.Kind == EscalationDeniedOperation && sub.Retryer == nil) {
		return ErrEscalationInvalid
	}
	if sub.Nonce == "" {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		sub.Nonce = hex.EncodeToString(nonce[:])
	}
	sub.Request = copyEscalationRequest(sub.Request)
	deadline := b.clock.Now().Add(b.timeout)
	sub.Request.DeadlineAt = deadline.UnixMilli()
	sub.Request.EscalationKind = sub.Kind
	sub.Request.SourceConvID = sub.ChildConvID
	sub.Request.SourceLabel = sub.SourceLabel
	sub.Request.Nonce = sub.Nonce
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrEscalationClosed
	}
	if b.stoppedRoots[sub.RootConvID] {
		b.mu.Unlock()
		return ErrEscalationNotFound
	}
	if sub.Generation < b.latestGen[sub.ChildConvID] {
		b.mu.Unlock()
		return ErrEscalationStaleGeneration
	}
	if _, ok := b.entries[sub.Request.ID]; ok {
		b.mu.Unlock()
		return ErrEscalationDuplicate
	}
	b.latestGen[sub.ChildConvID] = sub.Generation
	b.seq++
	entry := &escalationEntry{sub: sub, deadline: deadline, seq: b.seq}
	b.entries[sub.Request.ID] = entry
	b.mu.Unlock()
	// Injected clocks may fire immediately or reenter the broker.
	timer := b.clock.AfterFunc(b.timeout, func() { b.expire(sub.Request.ID, entry) })
	b.mu.Lock()
	active := b.entries[sub.Request.ID] == entry
	if active {
		entry.timer = timer
	}
	b.mu.Unlock()
	if !active {
		timer.Stop()
	}
	b.changed(sub.RootConvID)
	return nil
}

// Once removed under mu, an entry is immutable: timer assignment only occurs
// while that same entry is active. Resolve stops its timer before removal;
// all user settlement and notification callbacks run outside mu.
func (b *RootEscalationBroker) finish(e *escalationEntry, allow bool, message string, reason EscalationTerminalReason) error {
	if e.timer != nil {
		e.timer.Stop()
	}
	var err error
	if allow && e.sub.Kind == EscalationDeniedOperation {
		err = e.sub.Retryer.Retry(copyEscalationRequest(e.sub.Request), message)
	} else {
		e.sub.Settle(allow, message, reason)
	}
	b.changed(e.sub.RootConvID)
	return err
}
func (b *RootEscalationBroker) expire(id string, expected *escalationEntry) {
	b.mu.Lock()
	if b.entries[id] != expected {
		b.mu.Unlock()
		return
	}
	delete(b.entries, id)
	b.mu.Unlock()
	b.finish(expected, false, "", EscalationTimeout)
}
func (b *RootEscalationBroker) Resolve(rootConvID, requestID, nonce string, allow bool, message string) (EscalationOutcome, error) {
	b.mu.Lock()
	e := b.entries[requestID]
	if e == nil || b.stoppedRoots[rootConvID] {
		b.mu.Unlock()
		return EscalationOutcome{}, ErrEscalationNotFound
	}
	if rootConvID != e.sub.RootConvID || nonce == "" || subtle.ConstantTimeCompare([]byte(nonce), []byte(e.sub.Nonce)) != 1 {
		b.mu.Unlock()
		return EscalationOutcome{}, ErrEscalationUnauthorized
	}
	expired := !b.clock.Now().Before(e.deadline)
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	delete(b.entries, requestID)
	b.mu.Unlock()
	out := EscalationOutcome{Request: copyEscalationRequest(e.sub.Request), Allow: allow, Reason: EscalationAnswered}
	if expired {
		out.Allow = false
		out.Reason = EscalationTimeout
		b.finish(e, false, "", EscalationTimeout)
		return out, ErrEscalationExpired
	}
	return out, b.finish(e, allow, message, EscalationAnswered)
}
func (b *RootEscalationBroker) removeMatching(match func(*escalationEntry) bool, reason EscalationTerminalReason) {
	b.mu.Lock()
	entries := b.takeMatching(match)
	b.mu.Unlock()
	for _, e := range entries {
		b.finish(e, false, "", reason)
	}
}

// takeMatching is called with mu held; ordering makes bulk callbacks deterministic.
func (b *RootEscalationBroker) takeMatching(match func(*escalationEntry) bool) []*escalationEntry {
	var entries []*escalationEntry
	for id, e := range b.entries {
		if match(e) {
			entries = append(entries, e)
			delete(b.entries, id)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].seq < entries[j].seq })
	return entries
}
func (b *RootEscalationBroker) OnChildExit(child string) {
	b.mu.Lock()
	delete(b.latestGen, child)
	entries := b.takeMatching(func(e *escalationEntry) bool { return e.sub.ChildConvID == child })
	b.mu.Unlock()
	for _, e := range entries {
		b.finish(e, false, "", EscalationChildExit)
	}
}
func (b *RootEscalationBroker) OnRootExit(root string) {
	// Fence admission and drain atomically; callbacks never run under mu.
	b.mu.Lock()
	b.stoppedRoots[root] = true
	entries := b.takeMatching(func(e *escalationEntry) bool { return e.sub.RootConvID == root })
	b.mu.Unlock()
	for _, e := range entries {
		b.finish(e, false, "", EscalationRootExit)
	}
}

// rootUnavailable retires only the submission whose child observed a missing
// root. That observation may predate a fresh root process, so it cannot fence
// root admission or retire other submissions. The root actor owns that fence.
func (b *RootEscalationBroker) rootUnavailable(child, id string) {
	b.removeMatching(func(e *escalationEntry) bool { return e.sub.ChildConvID == child && e.sub.Request.ID == id }, EscalationRootExit)
}
func (b *RootEscalationBroker) Cancel(child, id string) {
	b.removeMatching(func(e *escalationEntry) bool { return e.sub.ChildConvID == child && e.sub.Request.ID == id }, EscalationCanceled)
}
func (b *RootEscalationBroker) CancelChild(child string) {
	b.removeMatching(func(e *escalationEntry) bool { return e.sub.ChildConvID == child }, EscalationCanceled)
}
func (b *RootEscalationBroker) SetChildGeneration(child string, gen uint64) {
	b.mu.Lock()
	// Never let a delayed generation update reopen an older process.
	if b.closed || gen < b.latestGen[child] {
		b.mu.Unlock()
		return
	}
	b.latestGen[child] = gen
	entries := b.takeMatching(func(e *escalationEntry) bool { return e.sub.ChildConvID == child && e.sub.Generation != gen })
	b.mu.Unlock()
	for _, e := range entries {
		b.finish(e, false, "", EscalationStaleGeneration)
	}
}
func (b *RootEscalationBroker) Close() {
	b.mu.Lock()
	b.closed = true
	clear(b.latestGen)
	clear(b.stoppedRoots)
	entries := b.takeMatching(func(*escalationEntry) bool { return true })
	b.mu.Unlock()
	for _, e := range entries {
		b.finish(e, false, "", EscalationDaemonLoss)
	}
}
func (b *RootEscalationBroker) Has(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.entries[id] != nil
}
func (b *RootEscalationBroker) pending(match func(*escalationEntry) bool) []ApprovalRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	var entries []*escalationEntry
	for _, e := range b.entries {
		if match(e) {
			entries = append(entries, e)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		a, c := entries[i], entries[j]
		if a.sub.Request.StartedAt != c.sub.Request.StartedAt {
			return a.sub.Request.StartedAt < c.sub.Request.StartedAt
		}
		return a.seq < c.seq
	})
	out := make([]ApprovalRequest, 0, len(entries))
	for _, e := range entries {
		out = append(out, copyEscalationRequest(e.sub.Request))
	}
	return out
}
func (b *RootEscalationBroker) PendingForRoot(root string) []ApprovalRequest {
	return b.pending(func(e *escalationEntry) bool { return e.sub.RootConvID == root })
}
func (b *RootEscalationBroker) PendingForChild(child string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	count := 0
	for _, e := range b.entries {
		if e.sub.ChildConvID == child {
			count++
		}
	}
	return count
}

// rootStarted reopens admission only when a fresh process has been installed.
func (b *RootEscalationBroker) rootStarted(root string) {
	b.mu.Lock()
	delete(b.stoppedRoots, root)
	b.mu.Unlock()
}

// forgetRoot releases the fence when the resident lifecycle ends. Stale child
// observations can only retire their own submission, never answer as root.
func (b *RootEscalationBroker) forgetRoot(root string) {
	b.mu.Lock()
	delete(b.stoppedRoots, root)
	b.mu.Unlock()
}
