package wsholdergo

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Service has no constructor side effects. The caller acquires ownership and
// opens the listener, then Serve runs until cleanup completes. Release the
// external owner lock only after Serve returns. Mutable state is memory-only.
type Service struct {
	mu              *sync.Mutex
	opts            Options
	endpoint        Endpoint
	state           string
	running         bool
	listener        net.Listener
	children        map[string]*child
	outputVictims   childHeap
	terminalVictims childHeap
	exited          int
	connections     map[*serverConn]bool
	allocation      uint64
	ordinal         uint64
	metadata        int
	outputBytes     int64
	stdinBytes      int
	execStdin       int // exec-kind share of stdinBytes
	nonExecStdin    int // non-exec (harness/PTY) share of stdinBytes
	active          int
	pending         int
	unconsumed      int
	idleAt          time.Time
	timer           Timer
	timerGeneration uint64
	done            chan struct{}
	closing         bool
	retired         bool
	hostClosed      bool
	closeHolds      int
	cleanupErr      error
	forcedShutdown  bool
	idleRetirement  bool
	cleanupRetry    time.Duration
	closeAttempt    chan struct{}
	shutdownDone    chan struct{}
	shutdownResult  ShutdownResult
	shutdownRunning bool
	shutdownFence   bool // blocks reserved Spawn during explicit shutdown
	shutdownErr     error
	tenants         map[string]*tenantEntry
	tenantBoots     map[string]*tenantBoot
	tenantBuckets   map[tenantBucketKey]*tenantBucket
	tenantLRU       list.List
	tenantBuilding  list.List
	tenantPins      int
	logicalTenant   bool

	tenantConnections       *tenantConnectionDomain
	tenantLaunchConnections map[tenantBucketKey]*tenantConnectionDomain

	tenantPanic            *tenantPanicGuard
	tenantCooldowns        map[ShardKey]*tenantCooldown
	tenantCooldownOverflow time.Time
	tenantDiagnosticMu     sync.Mutex // serializes only sanitized sink writes, never adapter work

	reservationHeadroom int
}

func NewService(o Options) (*Service, error) {
	return newService(o, nil)
}

func newService(o Options, parent *sync.Mutex) (*Service, error) {
	logicalTenant := parent != nil
	if err := o.Endpoint.validate(false); err != nil {
		return nil, err
	}
	if o.IdleGrace == 0 {
		o.IdleGrace = DefaultIdleGrace
	}
	if o.UnconsumedGrace == 0 {
		o.UnconsumedGrace = max(DefaultUnconsumedGrace, o.IdleGrace)
	}
	if o.IdleGrace < 0 || o.UnconsumedGrace < o.IdleGrace {
		return nil, bad("invalid idle or unconsumed grace")
	}
	o.Limits = applyShardLimits(o.Endpoint.Kind, o.Limits)
	l, err := o.Limits.normalized()
	if err != nil {
		return nil, err
	}
	o.Limits = l
	if err := validateShardStarter(o.Endpoint.Kind, o.Starter); err != nil {
		return nil, err
	}
	if o.Clock == nil {
		o.Clock = wallClock{}
	}
	if o.Starter == nil {
		o.Starter = nativeStarter{}
	}
	if parent == nil {
		parent = &sync.Mutex{}
	}
	s := &Service{mu: parent, terminalVictims: childHeap{terminal: true}, opts: o, endpoint: o.Endpoint, state: "accepting", running: logicalTenant, children: make(map[string]*child), connections: make(map[*serverConn]bool), tenants: make(map[string]*tenantEntry), tenantBoots: make(map[string]*tenantBoot), tenantBuckets: make(map[tenantBucketKey]*tenantBucket), done: make(chan struct{})}
	s.logicalTenant = logicalTenant
	s.bindShardStarter()
	return s, nil
}
func (s *Service) Done() <-chan struct{} { return s.done }
func (s *Service) State() string         { s.mu.Lock(); defer s.mu.Unlock(); return s.state }
func (s *Service) Endpoint() Endpoint    { s.mu.Lock(); defer s.mu.Unlock(); return s.endpoint }

// Serve takes ownership of ln. It refuses non-IPv4-loopback listeners. Ready
// publishes before clients are accepted; bootstrap channel loss after Ready
// must not cancel ctx. Context cancellation requests graceful shutdown once;
// a partial shutdown keeps Serve alive until the last owned child is reaped.
// Once empty, a failed forced retirement closes transports and returns the
// cleanup error while preserving the discovery record.
func (s *Service) Serve(ctx context.Context, ln net.Listener) error {
	if ln == nil {
		return bad("listener is required")
	}
	e := s.opts.Endpoint
	e.Address = ln.Addr().String()
	if err := e.validate(true); err != nil {
		ln.Close()
		return err
	}
	s.mu.Lock()
	if s.running || s.state != "accepting" {
		s.mu.Unlock()
		ln.Close()
		return bad("service already run")
	}
	s.running = true
	s.listener = ln
	s.endpoint = e
	s.mu.Unlock()
	if s.opts.Hooks.Ready != nil {
		if err := s.opts.Hooks.Ready(ctx, e); err != nil {
			s.mu.Lock()
			s.fenceShutdownLocked()
			s.maybeCloseLocked()
			attempt := s.closeAttempt
			s.mu.Unlock()
			<-attempt
			ln.Close()
			s.mu.Lock()
			cleanupErr := s.cleanupErr
			s.mu.Unlock()
			return errors.Join(err, cleanupErr)
		}
	}
	s.mu.Lock()
	s.resetIdleLocked()
	s.scheduleLocked()
	s.mu.Unlock()
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		var backoff time.Duration
		for {
			conn, err := ln.Accept()
			if err != nil {
				select {
				case <-s.done:
					return
				default:
				}
				if !errors.Is(err, net.ErrClosed) && isTransientAcceptError(err) {
					backoff = nextAcceptBackoff(backoff)
					if !waitAcceptBackoff(s.opts.Clock, backoff, s.done) {
						return
					}
					continue
				}
				s.mu.Lock()
				s.fenceShutdownLocked()
				s.mu.Unlock()
				go s.Shutdown(context.Background(), ShutdownOptions{})
				return
			}
			backoff = 0
			if s.opts.Hooks.WrapConn != nil {
				conn = s.opts.Hooks.WrapConn(conn)
			}
			s.mu.Lock()
			if s.state == "closed" || len(s.connections) >= s.opts.Limits.Connections {
				s.mu.Unlock()
				conn.Close()
				continue
			}
			c := newServerConn(s, conn)
			s.connections[c] = true
			s.mu.Unlock()
			go c.run()
		}
	}()
	select {
	case <-ctx.Done():
		s.mu.Lock()
		s.forcedShutdown = true
		s.fenceShutdownLocked()
		s.mu.Unlock()
		s.Shutdown(context.Background(), ShutdownOptions{})
	case <-s.done:
	}
	<-s.done
	<-acceptDone
	// Closing joins every connection reader/writer; no callbacks outlive Serve.
	s.mu.Lock()
	conns := make([]*serverConn, 0, len(s.connections))
	for c := range s.connections {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.close()
		<-c.done
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanupErr
}

func (s *Service) resetIdleLocked() {
	if s.state == "accepting" {
		s.cleanupRetry = 0
	}
	if s.active == 0 && s.pending == 0 && s.tenantPins == 0 && (s.state == "accepting" || s.logicalTenant && s.state == "draining" && s.unconsumed > 0) {
		grace := s.opts.IdleGrace
		if s.unconsumed > 0 {
			grace = s.opts.UnconsumedGrace
		}
		s.idleAt = s.opts.Clock.Now().Add(grace)
	} else {
		s.idleAt = time.Time{}
	}
}
func (s *Service) scheduleLocked() {
	// A final Ack can still arrive during retirement. It must not invalidate
	// the cleanup retry sharing this timer after admission has been fenced.
	if s.state != "accepting" && (!s.logicalTenant || s.state != "draining" || s.closing || s.retired || s.cleanupRetry != 0) {
		return
	}
	if s.drainExhaustedShardLocked() {
		return
	}
	s.timerGeneration++
	gen := s.timerGeneration
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if !s.running {
		return
	}
	deadline := s.idleAt
	for _, c := range s.children {
		if c.state == "reserved" && (deadline.IsZero() || c.expires.Before(deadline)) {
			deadline = c.expires
		}
	}
	if deadline.IsZero() {
		return
	}
	d := deadline.Sub(s.opts.Clock.Now())
	if d < 0 {
		d = 0
	}
	s.timer = s.opts.Clock.AfterFunc(d, func() { s.onTimer(gen) })
}
func (s *Service) onTimer(gen uint64) {
	if s.opts.Hooks.BeforeIdleFence != nil {
		s.opts.Hooks.BeforeIdleFence()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.timerGeneration || (s.state != "accepting" && (!s.logicalTenant || s.state != "draining")) {
		return
	}
	now := s.opts.Clock.Now()
	expired := false
	for _, c := range s.children {
		if c.state == "reserved" && !now.Before(c.expires) {
			s.removeChildLocked(c)
			s.pending--
			expired = true
		}
	}
	if expired && s.active == 0 && s.pending == 0 {
		s.resetIdleLocked()
	}
	if s.state == "draining" {
		s.maybeCloseLocked()
		s.scheduleLocked()
		return
	}
	if s.active == 0 && s.pending == 0 && s.tenantPins == 0 && !s.idleAt.IsZero() && !now.Before(s.idleAt) {
		s.state = "draining"
		s.idleRetirement = true
		s.maybeCloseLocked()
		return
	}
	s.scheduleLocked()
}
func (s *Service) maybeCloseLocked() {
	if s.state != "draining" || s.active != 0 || s.pending != 0 || s.closing || s.tenantPins != 0 || s.tenantRetentionPendingLocked() {
		return
	}
	if s.retired {
		s.closeRetiredLocked()
		return
	}
	s.closing = true
	s.timerGeneration++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.closeAttempt = make(chan struct{})
	attempt := s.closeAttempt
	hostClosed := s.hostClosed
	go func() {
		defer close(attempt)
		err := s.closeShardHost(hostClosed)
		if err == nil {
			s.mu.Lock()
			s.hostClosed = true
			s.mu.Unlock()
			if s.opts.Hooks.Cleanup != nil {
				err = s.opts.Hooks.Cleanup(context.Background(), s.Endpoint())
			}
		}
		s.mu.Lock()
		if err != nil {
			s.closing = false
			s.cleanupErr = err
			if s.forcedShutdown {
				// Owned children are already reaped (maybeCloseLocked fence).
				// Preserve the record on retirement failure, but let a forced
				// process shutdown join transports and report the failure.
				s.closeTransportLocked()
				s.mu.Unlock()
				return
			}
			if s.idleRetirement {
				// Transient record/lock failures must not strand an empty owner.
				// Keep retries off the interactive path and on the injected clock.
				s.timerGeneration++
				gen := s.timerGeneration
				if s.timer != nil {
					s.timer.Stop()
				}
				if s.cleanupRetry == 0 {
					s.cleanupRetry = time.Second
				} else {
					s.cleanupRetry = min(2*s.cleanupRetry, 30*time.Second)
				}
				s.timer = s.opts.Clock.AfterFunc(s.cleanupRetry, func() {
					s.mu.Lock()
					defer s.mu.Unlock()
					if gen == s.timerGeneration {
						s.maybeCloseLocked()
					}
				})
			}
			s.mu.Unlock()
			return
		}
		s.closing = false
		s.retired = true
		s.cleanupErr = nil
		s.cleanupRetry = 0
		s.closeRetiredLocked()
		s.mu.Unlock()
	}()
}
func (s *Service) closeRetiredLocked() {
	if !s.retired || s.closeHolds != 0 || s.state == "closed" {
		return
	}
	s.closeTransportLocked()
}

func (s *Service) closeTransportLocked() {
	if s.state == "closed" {
		return
	}
	s.state = "closed"
	s.timerGeneration++
	if s.timer != nil {
		s.timer.Stop()
	}
	if s.logicalTenant {
		// Tenant subscriptions live on shared Core connections. Release only
		// this tenant's references; closing a connection would kill siblings.
		for _, ch := range s.children {
			s.detachLocked(ch, "retired")
		}
		s.children = nil
		s.outputVictims = childHeap{}
		s.terminalVictims = childHeap{terminal: true}
		s.metadata, s.outputBytes = 0, 0
		s.opts.Starter = nil
		close(s.done)
		return
	}
	ln := s.listener
	conns := make([]*serverConn, 0, len(s.connections))
	for c := range s.connections {
		conns = append(conns, c)
	}
	// Socket close runs outside the lifecycle lock. Done closes after those
	// handles have been interrupted, and Serve joins their goroutines.
	go func() {
		if ln != nil {
			ln.Close()
		}
		for _, c := range conns {
			c.close()
		}
		close(s.done)
	}()
}
func (s *Service) releaseCloseHold() {
	s.mu.Lock()
	s.closeHolds--
	s.closeRetiredLocked()
	s.mu.Unlock()
}

func (s *Service) reserve() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reserveLocked()
}

func (s *Service) reserveLocked() (string, error) {
	if s.state != "accepting" {
		return "", refusal("draining", "holder is draining")
	}
	if s.lifetimeExhaustedLocked() {
		return "", refusal("capacity", "shard lifetime capacity reached")
	}
	if holderKind(s.endpoint.Kind).isPTY() && s.active+s.pending+s.unconsumed >= s.opts.Limits.TerminalEntries {
		return "", refusal("capacity", "unacknowledged PTY result capacity reached")
	}
	if s.active+s.pending >= s.opts.Limits.LiveEntries {
		return "", refusal("capacity", "live/reserved capacity reached")
	}
	if s.allocation == ^uint64(0) {
		return "", refusal("capacity", "allocation counter exhausted")
	}
	s.allocation++
	id := fmt.Sprintf("%s:%d", s.endpoint.ID, s.allocation)
	s.children[id] = &child{id: id, state: "reserved", expires: s.opts.Clock.Now().Add(20 * time.Second), ring: outputRing{next: 1}}
	s.pending++
	s.resetIdleLocked()
	s.scheduleLocked()
	return id, nil
}
func (s *Service) lookupLocked(id string) (*child, error) {
	if c := s.children[id]; c != nil {
		return c, nil
	}
	prefix := s.endpoint.ID + ":"
	if strings.HasPrefix(id, prefix) {
		n, err := strconv.ParseUint(strings.TrimPrefix(id, prefix), 10, 64)
		if err == nil && n > 0 && n <= s.allocation {
			return nil, uncertain("result_expired", "allocated result is no longer retained", id)
		}
	}
	return nil, refusal("not_found", "unknown child")
}
func (s *Service) statusLocked(c *child) Status {
	v := Status{StartedAt: c.startedAt, Acked: c.acked, ChildID: c.id, Kind: c.kind, Session: append([]byte(nil), c.session...), State: c.state, PID: c.pid, PayloadPID: c.payloadPID, CPUAdvisory: c.cpuAdvisory, AttachmentEpoch: c.epoch, InputClosed: c.inputClosed, FirstSeq: c.ring.first(), NextSeq: c.ring.next, Totals: c.totals}
	if c.cpuAdvisory != nil {
		a := *c.cpuAdvisory
		v.CPUAdvisory = &a
	}
	if c.skip != nil {
		v.Audit = 1
	}
	if c.exit != nil {
		e := *c.exit
		v.Exit = &e
	}
	return v
}
func (s *Service) status(id string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.lookupLocked(id)
	if err != nil {
		return Status{}, err
	}
	return s.statusLocked(c), nil
}
func (s *Service) list(o ListOptions) (Inventory, error) {
	if o.Limit == 0 {
		o.Limit = 128
	}
	if o.Limit < 1 || o.Limit > 128 {
		return Inventory{}, bad("list limit must be 1..128")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type listedChild struct {
		id    string
		owner *Service
		child *child
	}
	entries := make([]listedChild, 0, len(s.children))
	for id, child := range s.children {
		if id > o.After {
			entries = append(entries, listedChild{id: id, owner: s, child: child})
		}
	}
	if holderKind(s.endpoint.Kind) == holderCore {
		for _, tenant := range s.tenants {
			if tenant == nil || tenant.service == nil {
				continue
			}
			for id, child := range tenant.service.children {
				if id > o.After {
					entries = append(entries, listedChild{id: id, owner: tenant.service, child: child})
				}
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	r := Inventory{Children: []Status{}, State: s.state}
	bytes := 0
	for i, entry := range entries {
		cost := len(entry.child.session) + 1024
		if i >= o.Limit || bytes+cost > MaxFrameBytes/2 {
			if i > 0 {
				r.Next = entries[i-1].id
			}
			break
		}
		r.Children = append(r.Children, entry.owner.statusLocked(entry.child))
		bytes += cost
	}
	return r, nil
}
func (s *Service) ack(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.lookupLocked(id)
	if err != nil {
		return err
	}
	if c.state != "exited" {
		return refusal("not_exited", "child has not exited")
	}
	if !c.acked {
		c.acked = true
		s.updateEvictionLocked(c)
		s.unconsumed--
		if s.unconsumed == 0 {
			s.resetIdleLocked()
			s.scheduleLocked()
			if s.logicalTenant {
				s.maybeCloseLocked()
			}
		}
	}
	return nil
}
func (s *Service) evictTerminalLocked() {
	for s.exited > s.opts.Limits.TerminalEntries {
		victim := s.terminalVictims.first()
		if victim == nil {
			break
		}
		s.detachLocked(victim, "result_expired")
		s.removeChildLocked(victim)
		s.metadata -= victim.metadata
		s.outputBytes -= victim.ring.bytes
		if !victim.acked {
			s.unconsumed--
		}
	}
}

// Shutdown joins concurrent attempts, fences admission immediately, and never
// reports success while a process/reader/waiter remains. A failed attempt stays
// draining and may be retried. Eventual child cleanup automatically closes it.
func (s *Service) Shutdown(ctx context.Context, o ShutdownOptions) (ShutdownResult, error) {
	grace, err := shutdownGrace(o)
	if err != nil {
		return ShutdownResult{}, err
	}
	s.mu.Lock()
	if s.state == "closed" {
		r := ShutdownResult{ShuttingDown: s.retired, Stopped: []string{}, Remaining: []Remaining{}}
		var err error
		if !s.retired {
			err = &Error{Code: "cleanup_failed", Message: "holder retirement failed"}
		}
		s.mu.Unlock()
		return r, err
	}
	if s.shutdownRunning {
		done := s.shutdownDone
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ShutdownResult{}, uncertain("disconnected", ctx.Err().Error(), "")
		case <-done:
		}
		s.mu.Lock()
		r := s.shutdownResult
		err := s.shutdownErr
		s.mu.Unlock()
		return r, err
	}
	s.fenceShutdownLocked()
	if s.logicalTenant {
		// An explicit retry may retry real host cleanup immediately, but must
		// not reset the unconsumed deadline or cancel its expiry timer.
		if s.cleanupErr != nil && !s.closing {
			s.cleanupRetry = 0
			s.maybeCloseLocked()
		}
	} else {
		s.cleanupRetry = 0
		s.timerGeneration++
		if s.timer != nil {
			s.timer.Stop()
		}
		s.invalidateReservationsLocked()
	}
	tenants := make([]*tenantEntry, 0, len(s.tenants))
	for _, entry := range s.tenants {
		tenants = append(tenants, entry)
	}
	s.shutdownRunning = true
	s.shutdownDone = make(chan struct{})
	done := s.shutdownDone
	children := make([]*child, 0, s.active+s.pending)
	for _, c := range s.children {
		if c.state != "exited" && c.state != "reserved" {
			children = append(children, c)
		}
	}
	s.mu.Unlock()
	go func() {
		type outcome struct {
			id     string
			err    error
			entry  *tenantEntry
			result ShutdownResult
		}
		results := make(chan outcome, len(children)+len(tenants))
		for _, c := range children {
			go func(c *child) { results <- outcome{id: c.id, err: s.stopChild(context.Background(), c, grace)} }(c)
		}
		for _, entry := range tenants {
			go func(entry *tenantEntry) {
				r, err := entry.service.Shutdown(context.Background(), o)
				if r.ShuttingDown && err == nil {
					<-entry.service.Done()
					s.mu.Lock()
					s.forgetTenantLocked(entry)
					s.mu.Unlock()
				}
				results <- outcome{entry: entry, result: r, err: err}
			}(entry)
		}
		r := ShutdownResult{Stopped: []string{}, Remaining: []Remaining{}}
		descendantFailure := false
		for i := 0; i < len(children)+len(tenants); i++ {
			v := <-results
			if v.entry != nil {
				r.Stopped = append(r.Stopped, v.result.Stopped...)
				r.Remaining = append(r.Remaining, v.result.Remaining...)
				descendantFailure = descendantFailure || v.err != nil
			} else if v.err != nil {
				r.Remaining = append(r.Remaining, Remaining{v.id, wireError(v.err).Error()})
			} else {
				r.Stopped = append(r.Stopped, v.id)
			}
		}
		s.mu.Lock()
		empty := s.active == 0 && s.pending == 0 && s.tenantPins == 0 && !s.tenantRetentionPendingLocked()
		// A child can finish between the stop deadline and this snapshot.
		if empty {
			r.Remaining = []Remaining{}
		} else if s.logicalTenant {
			for _, c := range s.children {
				if c.state == "reserved" || c.state == "exited" && !c.acked {
					r.Remaining = append(r.Remaining, Remaining{c.id, "awaiting reservation expiry or result acknowledgement"})
				}
			}
		}
		s.maybeCloseLocked()
		attempt := s.closeAttempt
		s.mu.Unlock()
		if empty && attempt != nil {
			<-attempt
		}
		s.mu.Lock()
		r.ShuttingDown = empty && s.retired
		s.shutdownErr = nil
		if empty && !s.retired || descendantFailure {
			s.shutdownErr = &Error{Code: "cleanup_failed", Message: "holder retirement failed; retry shutdown"}
		}
		sort.Strings(r.Stopped)
		sort.Slice(r.Remaining, func(i, j int) bool { return r.Remaining[i].ChildID < r.Remaining[j].ChildID })
		s.shutdownResult = r
		s.shutdownRunning = false
		close(done)
		s.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return ShutdownResult{}, uncertain("disconnected", ctx.Err().Error(), "")
	case <-done:
	}
	s.mu.Lock()
	r := s.shutdownResult
	err = s.shutdownErr
	s.mu.Unlock()
	return r, err
}

const (
	acceptBackoffInitial = 250 * time.Millisecond
	acceptBackoffMax     = 30 * time.Second
)

func nextAcceptBackoff(prev time.Duration) time.Duration {
	if prev <= 0 {
		return acceptBackoffInitial
	}
	return min(2*prev, acceptBackoffMax)
}

// waitAcceptBackoff waits on a goroutine-local Clock timer so transient listener
// errors back off without disturbing Service.timer or timerGeneration.
func waitAcceptBackoff(clock Clock, delay time.Duration, done <-chan struct{}) bool {
	ready := make(chan struct{})
	timer := clock.AfterFunc(delay, func() { close(ready) })
	select {
	case <-ready:
		select {
		case <-done:
			return false
		default:
			return true
		}
	case <-done:
		timer.Stop()
		return false
	}
}

func wireError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: "process", Message: "process operation failed"}
}
