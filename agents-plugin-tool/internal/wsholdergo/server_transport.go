package wsholdergo

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"net"
	"sync"
	"time"
)

type subscription struct {
	tenant               *tenantConnection
	conn                 *serverConn
	child                *child
	epoch, cursor, fence uint64
	replayDone, ready    bool
	payloadPIDPending    bool
	cpuAdvisoryPending   bool
	detached             bool
}
type outbound struct {
	data    []byte
	value   any // immutable snapshot, encoded by the writer outside Service.mu
	after   func()
	tenant  *tenantConnection
	cost    int
	replyID uint64
	failure *Error // bounded delivery error; never infer pre-admission from queue pressure
	output  bool   // selected from a subscription, not a charged control queue
}
type queuedInput struct {
	request
	slot bool
}

type serverConn struct {
	s            *Service
	conn         net.Conn
	closed       bool // guarded by Service.mu
	hasWriter    bool // guarded by Service.mu
	flushHold    bool // guarded by Service.mu; shard writer flush closeHold
	control      []outbound
	controlBytes int
	writingBytes int
	subs         map[string]*subscription
	inflight     map[uint64]bool
	order        []string
	turn         int
	wake         chan struct{}
	done         chan struct{}
	stop         chan struct{}
	closeOnce    sync.Once
	workers      sync.WaitGroup
	slots        chan struct{}

	inputBytes                int
	tenantCalls               map[uint64]*tenantCall
	tenantConnections         map[*tenantConnectionDomain]*tenantConnection
	tenantOrder               []*tenantConnection
	controlTurn, controlBurst int
	tenantRefusals            int
	tenantControlCount        int
	space                     chan struct{}
	outputBlocked             bool

	inputQueues    map[string][]queuedInput // guarded by Service.mu; includes the active head
	beforeDispatch func(request)            // test seam, installed before run
}

func newServerConn(s *Service, c net.Conn) *serverConn {
	return &serverConn{s: s, conn: c, subs: make(map[string]*subscription), inflight: make(map[uint64]bool), wake: make(chan struct{}, 1), done: make(chan struct{}), stop: make(chan struct{}), slots: make(chan struct{}, s.opts.Limits.PendingCalls)}
}
func (c *serverConn) holdFlushLocked() {
	if c.flushHold || c.closed || !c.hasWriter || !c.s.isShard() {
		return
	}
	c.flushHold = true
	c.s.closeHolds++
}
func (c *serverConn) releaseFlushHoldLocked() {
	if !c.flushHold {
		return
	}
	c.flushHold = false
	c.s.closeHolds--
	c.s.closeRetiredLocked()
}
func (c *serverConn) hasUnreadySubLocked() bool {
	for _, sub := range c.subs {
		if !sub.ready {
			return true
		}
	}
	return false
}
func (c *serverConn) notifyLocked() {
	c.holdFlushLocked()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
func (s *Service) notifyChildLocked(c *child) {
	if c.attachment != nil {
		c.attachment.conn.notifyLocked()
	}
}
func (c *serverConn) close() {
	c.closeOnce.Do(func() {
		c.s.mu.Lock()
		c.closed = true
		c.hasWriter = false
		var callbacks []func()
		for _, v := range c.control {
			if v.after != nil {
				callbacks = append(callbacks, v.after)
			}
		}
		if c.flushHold {
			c.flushHold = false
			callbacks = append(callbacks, c.s.releaseCloseHold)
		}
		for _, t := range c.tenantConnections {
			for _, v := range t.control {
				t.bytes -= v.cost
				if v.after != nil {
					callbacks = append(callbacks, v.after)
				}
			}
			t.control = nil
		}
		for id, queue := range c.inputQueues {
			for _, r := range queue[1:] {
				c.replyDoneLocked(r.RequestID)
				c.requestDoneLocked(r.RequestID)
				if r.slot {
					<-c.slots
				}
			}
			for i := 1; i < len(queue); i++ {
				queue[i] = queuedInput{}
			}
			c.inputQueues[id] = queue[:1]
		}
		c.control = nil
		c.controlBytes = 0
		c.tenantControlCount = 0
		for id := range c.tenantCalls {
			c.replyDoneLocked(id)
		}
		for _, sub := range c.subs {
			if sub.child.attachment == sub {
				sub.child.attachment = nil
			}
			if sub.tenant != nil {
				sub.tenant.subscriptions--
				delete(sub.tenant.subscriptionSet, sub)
				sub.tenant.pruneLocked()
			}
		}
		for _, t := range c.tenantConnections {
			t.pruneLocked()
		}
		c.subs = nil
		c.order = nil
		close(c.stop)
		c.s.mu.Unlock()
		c.conn.Close()
		for _, f := range callbacks {
			f()
		}
	})
}

// replyValue defers response's result marshaling until the writer has unlocked.
type replyValue struct {
	id    uint64
	value any
	err   error
}

func (v outbound) encode() ([]byte, error) {
	if v.data != nil {
		return v.data, nil
	}
	value := v.value
	if r, ok := value.(replyValue); ok {
		value = response(r.id, r.value, r.err)
	}
	return encodeFrame(value)
}

func (c *serverConn) enqueueLocked(v any, after func()) bool {
	return c.enqueueOutboundLocked(outbound{value: v, after: after})
}
func (c *serverConn) enqueueOutboundLocked(v outbound) bool {
	v.cost = len(v.data)
	if v.tenant != nil && v.data == nil {
		v.cost = retainedFrameBytes(v.value)
	}
	overfull := c.inputBytes+c.controlBytes+c.writingBytes+v.cost > c.s.opts.Limits.ConnectionBytes || len(c.control)+c.tenantControlCount >= c.s.opts.Limits.PendingCalls
	if v.tenant != nil {
		_, _, limit := v.tenant.domain.limits()
		overfull = overfull || v.tenant.bytes+v.cost > limit
	}
	if c.closed || overfull {
		// Callbacks acquire the shared lock, so invoke them after unlocking.
		// Do not retain a rejected snapshot while waiting for refusal space.
		c.workers.Add(1)
		go func(id uint64, after func(), tenant bool, failure *Error) {
			defer c.workers.Done()
			if tenant && id != 0 {
				c.sendTenantError(id, failure, after)
				return
			}
			if after != nil {
				after()
			}
			if !tenant {
				c.close()
			}
		}(v.replyID, v.after, v.tenant != nil, v.failure)
		return false
	}
	if v.tenant != nil {
		c.tenantControlCount++
		v.tenant.control = append(v.tenant.control, v)
		v.tenant.bytes += v.cost
	} else {
		c.control = append(c.control, v)
	}
	c.controlBytes += v.cost
	c.notifyLocked()
	return true
}
func (c *serverConn) replyAfter(id uint64, after func()) func() {
	return func() {
		c.s.mu.Lock()
		c.replyDoneLocked(id)
		c.s.mu.Unlock()
		if after != nil {
			after()
		}
	}
}
func (c *serverConn) send(id uint64, v any, err error, after func()) {
	done := c.replyAfter(id, after)
	failure := replyDeliveryError(err)
	b, encodeErr := encodeFrame(response(id, v, err))
	if encodeErr != nil {
		b, _ = encodeFrame(response(id, nil, failure))
	}
	c.s.mu.Lock()
	if c.closed {
		c.s.mu.Unlock()
		done()
		return
	}
	var tenant *tenantConnection
	if call := c.tenantCalls[id]; call != nil {
		tenant = call.connection
	}
	c.enqueueOutboundLocked(outbound{data: b, replyID: id, after: done, tenant: tenant, failure: failure})
	c.s.mu.Unlock()
}
func (c *serverConn) enqueueReplyLocked(id uint64, v any, err error, after func()) {
	var tenant *tenantConnection
	if call := c.tenantCalls[id]; call != nil {
		tenant = call.connection
	}
	c.enqueueOutboundLocked(outbound{value: replyValue{id, v, err}, replyID: id, after: c.replyAfter(id, after), tenant: tenant, failure: replyDeliveryError(err)})
}
func (s *Service) detachLocked(ch *child, reason string) {
	old := ch.attachment
	if old == nil {
		return
	}
	ch.attachment = nil
	if old.tenant != nil && reason != "retired" {
		// Keep one bounded notification in the old subscription slot. Control
		// pressure must not erase a real ownership change either.
		old.detached, old.ready = true, true
		old.conn.notifyLocked()
		return
	}
	old.conn.removeSubscriptionLocked(old)
	if reason != "retired" {
		old.conn.enqueueLocked(Event{Op: "detached", ChildID: ch.id, AttachmentEpoch: old.epoch}, nil)
	}
}
func (s *Service) attachLocked(conn *serverConn, ch *child, from uint64) *subscription {
	if conn.closed {
		return nil
	}
	var tenant *tenantConnection
	if s.logicalTenant {
		var err error
		tenant, err = s.connectionDomainLocked().connectionLocked(conn)
		if err != nil {
			return nil
		}
		tenant.subscriptions++ // pin before replacing this connection's old subscription
	}
	s.detachLocked(ch, "replaced")
	if old := conn.subs[ch.id]; old != nil && old.detached {
		conn.removeSubscriptionLocked(old)
	}
	ch.audit = nil
	ch.auditBytes = 0
	ch.epoch++
	s.ordinal++
	ch.attachedAt = s.ordinal
	s.updateEvictionLocked(ch)
	if from == 0 {
		from = ch.ring.first()
	}
	sub := &subscription{tenant: tenant, conn: conn, child: ch, epoch: ch.epoch, cursor: from, fence: ch.ring.next, cpuAdvisoryPending: ch.cpuAdvisory != nil}
	if tenant != nil {
		tenant.subscriptionSet[sub] = true
	}
	ch.attachment = sub
	conn.subs[ch.id] = sub
	conn.order = append(conn.order, ch.id)
	return sub
}
func (c *serverConn) activate(sub *subscription) func() {
	return func() {
		c.s.mu.Lock()
		if !c.closed && sub.child.attachment == sub {
			sub.ready = true
			c.notifyLocked()
		}
		c.s.mu.Unlock()
	}
}
func (c *serverConn) attach(id uint64, req request, replay bool) {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	s = s.childServiceLocked(req.ChildID)
	if c.closed {
		c.enqueueReplyLocked(id, nil, uncertain("disconnected", "connection closed", req.ChildID), nil)
		return
	}
	ch, err := s.lookupLocked(req.ChildID)
	if err != nil {
		c.enqueueReplyLocked(id, nil, err, nil)
		return
	}
	if ch.state == "reserved" {
		c.enqueueReplyLocked(id, nil, refusal("not_started", "child is only reserved"), nil)
		return
	}
	var sub *subscription
	if replay {
		ch, err = s.writableLocked(c, req.ChildID, req.AttachmentEpoch)
		if err != nil {
			c.enqueueReplyLocked(id, nil, err, nil)
			return
		}
		sub = ch.attachment
		sub.cursor = req.FromSeq
		if sub.cursor == 0 {
			sub.cursor = ch.ring.first()
		}
		sub.fence = ch.ring.next
		sub.replayDone = false
		sub.cpuAdvisoryPending = ch.cpuAdvisory != nil
		sub.ready = false
	} else {
		// The orphan check and the claim share this Service.mu critical section,
		// so a concurrent attach from another connection either precedes the
		// check (and is refused here untouched) or replaces this claim later.
		// This connection's own attachment is not foreign: replacing it steals
		// nothing, and it settles an uncertain earlier orphan-only claim.
		if req.OrphanOnly && ch.attachment != nil && ch.attachment.conn != c {
			c.enqueueReplyLocked(id, nil, refusal("detached", "child is attached to another connection"), nil)
			return
		}
		sub = s.attachLocked(c, ch, req.FromSeq)
		if sub == nil {
			c.enqueueReplyLocked(id, nil, refusal("capacity", "tenant connection limit reached"), nil)
			return
		}
	}
	f := Fence{Status: s.statusLocked(ch), FirstSeq: ch.ring.first(), NextSeq: ch.ring.next, AttachmentEpoch: ch.epoch}
	c.enqueueReplyLocked(id, f, nil, c.activate(sub))
}

// nextLocked gives controls priority, round robin across Core and tenants.
// With tenant traffic, every eight controls allow one output turn, preventing
// a chatty tenant from starving sibling output. Replay uses per-child cursors
// rather than per-record goroutines or a frame queue.
func (c *serverConn) nextLocked() (outbound, bool) {
	if len(c.tenantConnections) == 0 || c.controlBurst < 8 {
		if v, ok := c.popControlLocked(); ok {
			c.controlBurst = min(8, c.controlBurst+1)
			return v, true
		}
	}
	if v, ok := c.nextOutputLocked(); ok {
		c.controlBurst = 0
		return v, true
	}
	if v, ok := c.popControlLocked(); ok {
		c.controlBurst = min(8, c.controlBurst+1)
		return v, true
	}
	return outbound{}, false
}
func (c *serverConn) nextOutputLocked() (outbound, bool) {
	for n := 0; n < len(c.order); n++ {
		if c.turn >= len(c.order) {
			c.turn = 0
		}
		id := c.order[c.turn]
		c.turn++
		sub := c.subs[id]
		if sub == nil || !sub.ready {
			continue
		}
		ch := sub.child
		var event Event
		switch {
		case sub.detached:
			event = Event{Op: "detached"}
		case sub.payloadPIDPending:
			event = Event{Op: "payload_pid", PayloadPID: ch.payloadPID}
		case sub.cpuAdvisoryPending:
			event = Event{Op: "cpu_advisory", CPUAdvisory: ch.cpuAdvisory}
		case len(ch.audit) > 0:
			event = ch.audit[0]
		case !sub.replayDone && sub.cursor >= sub.fence:
			event = Event{Op: "replay_done", FromSeq: sub.fence, ToSeq: sub.fence}
		case sub.cursor < ch.ring.first():
			to := ch.ring.first()
			if !sub.replayDone && to > sub.fence {
				to = sub.fence
			}
			event = Event{Op: "gap", FromSeq: sub.cursor, ToSeq: to}
		default:
			var ok bool
			event, ok = ch.ring.at(sub.cursor)
			if !ok {
				continue
			}
		}
		event.ChildID = ch.id
		event.AttachmentEpoch = sub.epoch
		v := outbound{tenant: sub.tenant, value: event, output: true}
		if sub.tenant != nil {
			v.cost = retainedFrameBytes(event)
			if !c.outputFitsLocked(sub.tenant, v.cost) {
				c.outputBlocked = true
				continue
			}
		}
		if v.tenant != nil {
			v.tenant.bytes += v.cost
		}
		// Commit delivery state only after capacity is secured. Busy tenants
		// keep their exact cursor/flags while the bounded scan serves siblings.
		switch {
		case sub.detached:
			c.removeSubscriptionLocked(sub)
		case sub.payloadPIDPending:
			sub.payloadPIDPending = false
		case sub.cpuAdvisoryPending:
			sub.cpuAdvisoryPending = false
		case len(ch.audit) > 0:
			ch.audit[0] = Event{}
			ch.audit = ch.audit[1:]
			ch.auditBytes -= auditCost(event)
		case event.Op == "replay_done":
			sub.replayDone = true
		case event.Op == "gap":
			sub.cursor = event.ToSeq
		default:
			sub.cursor++
		}
		// Coalescing stops before the immutable snapshot leaves Service.mu.
		if event.Op == "output" {
			ch.sentThrough = max(ch.sentThrough, event.Seq)
		}
		return v, true
	}
	return outbound{}, false
}
func (c *serverConn) writer() {
	defer c.close()
	c.s.mu.Lock()
	if !c.closed {
		c.hasWriter = true
	}
	c.s.mu.Unlock()
	for {
		c.s.mu.Lock()
		if c.closed {
			c.s.mu.Unlock()
			return
		}
		v, ok := c.nextLocked()
		if ok {
			c.holdFlushLocked()
			if !v.output {
				c.controlBytes -= v.cost
			}
			c.writingBytes = v.cost
		} else if c.flushHold && !c.hasUnreadySubLocked() {
			c.releaseFlushHoldLocked()
		}
		c.s.mu.Unlock()
		if !ok {
			select {
			case <-c.wake:
				continue
			case <-c.stop:
				return
			}
		}
		data, err := v.encode()
		v.value = nil // the encoded frame replaces the deferred snapshot
		encodeFailed := err != nil
		c.s.mu.Lock()
		// Keep the conservative reservation through encode, write and callback.
		// A custom encoder may exceed its snapshot estimate: reject that reply
		// without expanding accounting beyond the admitted budget.
		overfull := false
		if v.tenant != nil {
			overfull = len(data) > v.cost
		} else {
			v.cost = len(data)
			c.writingBytes = v.cost
			overfull = c.inputBytes+c.controlBytes+c.writingBytes > c.s.opts.Limits.ConnectionBytes
		}
		closed := c.closed
		c.s.mu.Unlock()
		if err == nil && !overfull && !closed {
			c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			err = writeFull(c.conn, data)
		}
		c.s.mu.Lock()
		// The writer must continue draining: waiting here for fallback space
		// would wait on its own queue. Retain only a bounded error and callback.
		fallback := !closed && (encodeFailed || overfull) && v.replyID != 0
		if fallback {
			c.workers.Add(1)
			go func(id uint64, failure *Error, after func()) {
				defer c.workers.Done()
				c.sendTenantError(id, failure, after)
			}(v.replyID, v.failure, v.after)
		}
		c.s.mu.Unlock()
		if !fallback && v.after != nil {
			v.after()
		}
		data = nil
		v.data = nil
		c.s.mu.Lock()
		c.writingBytes = 0
		if v.tenant != nil {
			v.tenant.bytes -= v.cost
			v.tenant.pruneLocked()
		}
		c.notifySpaceLocked()
		c.s.mu.Unlock()
		if fallback || encodeFailed {
			continue
		}
		if closed || err != nil || overfull && v.tenant == nil {
			return
		}
	}
}
func (c *serverConn) run() {
	defer func() {
		c.close()
		c.workers.Wait()
		c.s.mu.Lock()
		delete(c.s.connections, c)
		c.s.mu.Unlock()
		close(c.done)
	}()
	e := c.s.Endpoint()
	c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	features := []string{"ring_skip", "ring_pulse", "http2_capture", "coalesce", "capture_note", "request_stop", "started_at", "stopped_at", "audit", FeatureAttachOrphanOnly}
	if holderKind(e.Kind).isPTY() {
		features = []string{"pty_spawn", "resize", "request_stop", "started_at", "stopped_at", FeatureAttachOrphanOnly}
	} else if holderKind(e.Kind).isShard() {
		features = append(features, "drain", FeatureShardSessionStop)
	} else if holderKind(e.Kind) == holderCore && c.s.opts.ShardAdapters != nil {
		features = append(features, FeatureMultiTenantShards, FeatureShardSessionStop)
	}
	b, _ := encodeFrame(hello{Features: features, Hello: "ws-holder-go", ProtocolVersion: ProtocolVersion, Kind: e.Kind, ID: e.ID, BinaryHash: e.BinaryHash})
	if writeFull(c.conn, b) != nil {
		return
	}
	r := bufio.NewReaderSize(c.conn, 32<<10)
	var auth request
	if readFrame(r, &auth) != nil {
		return
	}
	if auth.Op != "auth" || auth.RequestID == 0 || auth.ProtocolVersion != ProtocolVersion || subtle.ConstantTimeCompare([]byte(auth.Authorization), []byte("Bearer "+e.Token)) != 1 {
		b, _ = encodeFrame(response(auth.RequestID, nil, refusal("authentication", "authentication failed")))
		writeFull(c.conn, b)
		return
	}
	b, _ = encodeFrame(response(auth.RequestID, map[string]any{"authenticated": true}, nil))
	if writeFull(c.conn, b) != nil {
		return
	}
	c.conn.SetReadDeadline(time.Time{})
	writerDone := make(chan struct{})
	c.s.mu.Lock()
	c.hasWriter = true
	c.s.mu.Unlock()
	go func() { c.writer(); close(writerDone) }()
	defer func() { c.close(); <-writerDone }()
	for {
		var req request
		if readFrame(r, &req) != nil {
			return
		}
		requestBytes := retainedFrameBytes(req)
		c.s.mu.Lock()
		var admissionErr error
		if req.RequestID == 0 {
			admissionErr = refusal("request_id", "request ID must be positive")
		} else if c.inflight[req.RequestID] {
			admissionErr = refusal("request_id", "request ID is already pending")
		} else if len(c.inflight) >= c.s.opts.Limits.PendingCalls {
			admissionErr = refusal("capacity", "pending call limit reached")
		}
		if admissionErr != nil {
			c.enqueueLocked(replyValue{req.RequestID, nil, admissionErr}, nil)
			c.s.mu.Unlock()
			continue
		}
		if err := c.admitRequestLocked(req, requestBytes); err != nil {
			c.s.mu.Unlock()
			c.sendTenantError(req.RequestID, err, nil)
			continue
		}
		c.inflight[req.RequestID] = true
		c.s.mu.Unlock()
		c.s.mu.Lock()
		tenantCall := c.tenantCalls[req.RequestID] != nil
		c.s.mu.Unlock()
		// Tenant attachments start the same per-child FIFO as input. This
		// preserves reader ordering without blocking a sibling child/tenant.
		if (req.Op == "attach" || req.Op == "replay") && c.queueInputRequest(req, false, tenantCall) {
			continue
		}
		if tenantCall && req.Op != "spawn" && req.Op != "stop" && req.Op != "capture_note" && req.Op != "resize" && req.Op != "stdin" && req.Op != "signal" && req.Op != "shard_launch" {
			c.workers.Add(1)
			go func(r request) { defer c.workers.Done(); c.dispatchRequest(r) }(req)
			continue
		}
		switch req.Op {
		case "spawn", "stop", "shutdown", "capture_note", "resize", "stdin", "signal", "shard_launch":
			select {
			case c.slots <- struct{}{}:
			default:
				c.send(req.RequestID, nil, refusal("capacity", "pending call limit reached"), nil)
				c.s.mu.Lock()
				c.requestDoneLocked(req.RequestID)
				c.s.mu.Unlock()
				continue
			}
			// The draining fence and reply hold are installed by the connection
			// reader before later reserve/spawn frames can be admitted.
			if req.Op == "shutdown" {
				if _, err := shutdownGrace(req.ShutdownOptions); err != nil {
					<-c.slots
					c.send(req.RequestID, nil, err, nil)
					continue
				}
				c.s.mu.Lock()
				c.s.closeHolds++
				c.s.fenceShutdownLocked()
				c.s.mu.Unlock()
			}
			if req.Op == "stdin" || req.Op == "signal" {
				c.queueInputRequest(req, true, true)
				continue
			}
			// Both tenant and standalone disposal bypass blocked stdin.
			// The target service still validates attachment ownership.
			if req.Op == "stop" && !req.ShardSession && c.queueInputRequest(req, true, false) {
				continue
			}
			c.workers.Add(1)
			go func(req request) { defer c.workers.Done(); defer func() { <-c.slots }(); c.dispatchRequest(req) }(req)
		default:
			c.dispatchRequest(req)
		}
	}
}

// queueInputRequest is called only by the reader. Input starts a FIFO;
// Core attachment/liveness changes join only an existing FIFO; tenant attach
// also starts one to preserve ordering across asynchronous dispatch. Slot ownership travels
// with each entry because inline attach/replay reserve only an inflight ID.
// Keep the active head in the FIFO so admission cannot start a second drain.
// Both queue entries and drain goroutines are bounded by PendingCalls.
func (c *serverConn) queueInputRequest(r request, slot, create bool) bool {
	c.s.mu.Lock()
	if c.inputQueues == nil {
		c.inputQueues = make(map[string][]queuedInput)
	}
	start := len(c.inputQueues[r.ChildID]) == 0
	if start && !create {
		c.s.mu.Unlock()
		return false
	}
	c.inputQueues[r.ChildID] = append(c.inputQueues[r.ChildID], queuedInput{r, slot})
	c.s.mu.Unlock()
	if start {
		c.workers.Add(1)
		go c.drainInputRequests(r.ChildID)
	}
	return true
}

func (c *serverConn) drainInputRequests(id string) {
	defer c.workers.Done()
	for {
		c.s.mu.Lock()
		queue := c.inputQueues[id]
		if c.closed {
			// These requests never reached dispatch and have no after callbacks.
			for _, r := range queue {
				c.replyDoneLocked(r.RequestID)
				c.requestDoneLocked(r.RequestID)
				if r.slot {
					<-c.slots
				}
			}
			delete(c.inputQueues, id)
			c.s.mu.Unlock()
			return
		}
		r := queue[0]
		c.s.mu.Unlock()
		c.dispatch(r.request)
		requestID := r.RequestID
		if r.slot {
			<-c.slots
		}
		c.s.mu.Lock()
		queue = c.inputQueues[id]
		queue[0] = queuedInput{}
		r = queuedInput{}
		c.requestDoneLocked(requestID)
		queue = queue[1:]
		if len(queue) == 0 {
			delete(c.inputQueues, id)
			c.s.mu.Unlock()
			return
		}
		c.inputQueues[id] = queue
		c.s.mu.Unlock()
	}
}

func (c *serverConn) dispatch(r request) {
	if c.beforeDispatch != nil {
		c.beforeDispatch(r)
	}
	if c.dispatchShard(r) {
		return
	}
	s := c.s
	switch r.Op {
	case "spawn", "stdin", "resize", "signal", "stop", "capture_note", "status", "ack":
		id := r.ChildID
		if r.Op == "spawn" && r.Spec != nil {
			id = r.Spec.ChildID
		}
		s.mu.Lock()
		s = s.childServiceLocked(id)
		s.mu.Unlock()
	}
	switch r.Op {
	case "reserve":
		id, err := s.reserve()
		c.send(r.RequestID, map[string]string{"child_id": id}, err, nil)
	case "spawn":
		if r.Spec == nil {
			c.send(r.RequestID, nil, bad("spawn spec is required"), nil)
			return
		}
		v, err := s.spawn(context.Background(), c, *r.Spec)
		s.mu.Lock()
		var after func()
		owner := c.s.childServiceLocked(r.Spec.ChildID)
		if ch := owner.children[r.Spec.ChildID]; ch != nil && ch.attachment != nil && ch.attachment.conn == c {
			after = c.activate(ch.attachment)
		}
		c.enqueueReplyLocked(r.RequestID, v, err, after)
		s.mu.Unlock()
	case "attach", "replay":
		c.attach(r.RequestID, r, r.Op == "replay")
	case "stdin":
		n, err := s.stdin(c, r.ChildID, r.AttachmentEpoch, r.Data, r.EOF)
		c.send(r.RequestID, map[string]int{"accepted_bytes": n}, err, nil)
	case "resize":
		err := s.resize(c, r.ChildID, r.AttachmentEpoch, r.Rows, r.Cols)
		c.send(r.RequestID, struct{}{}, err, nil)
	case "signal":
		err := s.signal(c, r.ChildID, r.AttachmentEpoch, r.Signal)
		c.send(r.RequestID, struct{}{}, err, nil)
	case "stop":
		var err error
		if r.ShardSession {
			if r.RequestOnly {
				err = bad("shard session stop requires disposal confirmation")
			} else {
				err = s.stopShardSession(c, r.ChildID, r.AttachmentEpoch)
			}
		} else if r.RequestOnly {
			err = s.requestStop(c, r.ChildID, r.AttachmentEpoch)
		} else {
			err = s.stop(c, r.ChildID, r.AttachmentEpoch)
		}
		c.send(r.RequestID, struct{}{}, err, nil)
	case "capture_note":
		captured, err := s.captureNote(r.ChildID, r.Text)
		c.send(r.RequestID, map[string]bool{"captured": captured}, err, nil)
	case "status":
		v, err := s.status(r.ChildID)
		c.send(r.RequestID, v, err, nil)
	case "list":
		v, err := s.list(r.ListOptions)
		c.send(r.RequestID, v, err, nil)
	case "ack":
		err := s.ack(r.ChildID)
		c.send(r.RequestID, struct{}{}, err, nil)
	case "drain":
		if !s.isShard() {
			c.send(r.RequestID, nil, refusal("unsupported_operation", "holder does not support drain"), nil)
			return
		}
		s.mu.Lock()
		s.closeHolds++
		s.mu.Unlock()
		s.EnterDrain()
		c.send(r.RequestID, struct{}{}, nil, s.releaseCloseHold)
	case "shutdown":
		v, err := s.Shutdown(context.Background(), r.ShutdownOptions)
		c.send(r.RequestID, v, err, s.releaseCloseHold)
	default:
		c.send(r.RequestID, nil, refusal("unsupported_operation", "unknown operation"), nil)
	}
}

// DecodeEvent is useful to frozen v1 adapters without exposing transport state.
func DecodeEvent(b []byte) (Event, error) { var e Event; err := json.Unmarshal(b, &e); return e, err }
