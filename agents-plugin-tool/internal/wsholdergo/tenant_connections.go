package wsholdergo

import (
	"reflect"
	"strings"
)

// All transport accounting shares Service.mu. A domain belongs to one tenant;
// launch domains cover calls made before a factory has produced that tenant.
// Empty launch domains are removed, so caller-selected keys cannot accumulate.
type tenantConnectionDomain struct {
	service     *Service
	launch      *tenantBucketKey
	connections map[*serverConn]*tenantConnection
	pending     int
}
type tenantConnection struct {
	domain                      *tenantConnectionDomain
	conn                        *serverConn
	calls, subscriptions, bytes int
	control                     []outbound
	subscriptionSet             map[*subscription]bool
}
type tenantCall struct {
	connection          *tenantConnection
	input               int
	dispatched, replied bool
}

func (s *Service) connectionDomainLocked() *tenantConnectionDomain {
	if s.tenantConnections == nil {
		s.tenantConnections = &tenantConnectionDomain{service: s, connections: make(map[*serverConn]*tenantConnection)}
	}
	return s.tenantConnections
}

func (c *serverConn) requestDomainLocked(r request) (*tenantConnectionDomain, error) {
	switch r.Op {
	case "spawn", "attach", "replay", "stdin", "resize", "signal", "stop", "capture_note", "status", "ack":
		id := r.ChildID
		if r.Op == "spawn" && r.Spec != nil {
			id = r.Spec.ChildID
		}
		s := c.s.childServiceLocked(id)
		if s.logicalTenant {
			return s.connectionDomainLocked(), nil
		}
	case "shard_launch":
		if r.shardValidation() != nil || r.ShardLaunch == nil || c.s.opts.ShardAdapters == nil {
			return nil, nil
		}
		o := r.ShardLaunch
		boot, _, err := parseTenantInstanceID(o.CandidateInstanceID)
		if err != nil {
			return nil, nil
		}
		if validateTenantKey(o.Harness, o.Slot, &o.Profile) != nil {
			return nil, nil
		}
		key := tenantBucketKey{boot: boot, key: c.s.liftTenantKeyLocked(boot, o.ShardKey)}
		if d := c.s.tenantLaunchConnections[key]; d != nil {
			return d, nil
		}
		if len(c.s.tenantLaunchConnections) >= maxTenantResidents {
			return nil, refusal("capacity", "pending tenant control capacity reached")
		}
		if c.s.tenantLaunchConnections == nil {
			c.s.tenantLaunchConnections = make(map[tenantBucketKey]*tenantConnectionDomain)
		}
		// Own strings independently of the caller's request buffer.
		key.boot = strings.Clone(key.boot)
		key.key.Harness, key.key.Slot, key.key.Profile = strings.Clone(key.key.Harness), strings.Clone(key.key.Slot), strings.Clone(key.key.Profile)
		d := &tenantConnectionDomain{service: c.s, launch: &key, connections: make(map[*serverConn]*tenantConnection)}
		c.s.tenantLaunchConnections[key] = d
		return d, nil
	}
	return nil, nil
}

func (d *tenantConnectionDomain) limits() (int, int, int) {
	if d.launch != nil {
		return 16, 32, 1 << 20
	}
	l := d.service.opts.Limits
	return l.Connections, l.PendingCalls, l.ConnectionBytes
}
func (d *tenantConnectionDomain) pruneLocked() {
	if d.launch != nil && len(d.connections) == 0 {
		delete(d.service.tenantLaunchConnections, *d.launch)
	}
}
func (d *tenantConnectionDomain) connectionLocked(c *serverConn) (*tenantConnection, error) {
	if t := d.connections[c]; t != nil {
		return t, nil
	}
	connections, _, _ := d.limits()
	if len(d.connections) >= connections {
		return nil, refusal("capacity", "tenant connection limit reached")
	}
	t := &tenantConnection{domain: d, conn: c, subscriptionSet: make(map[*subscription]bool)}
	d.connections[c] = t
	if c.tenantConnections == nil {
		c.tenantConnections = make(map[*tenantConnectionDomain]*tenantConnection)
	}
	c.tenantConnections[d] = t
	c.tenantOrder = append(c.tenantOrder, t)
	return t, nil
}
func (t *tenantConnection) pruneLocked() {
	if t.calls != 0 || t.subscriptions != 0 || t.bytes != 0 || len(t.control) != 0 {
		return
	}
	delete(t.domain.connections, t.conn)
	delete(t.conn.tenantConnections, t.domain)
	for i, entry := range t.conn.tenantOrder {
		if entry == t {
			copy(t.conn.tenantOrder[i:], t.conn.tenantOrder[i+1:])
			t.conn.tenantOrder[len(t.conn.tenantOrder)-1] = nil
			t.conn.tenantOrder = t.conn.tenantOrder[:len(t.conn.tenantOrder)-1]
			break
		}
	}
	t.domain.pruneLocked()
}

// admitRequestLocked runs before taking a physical worker slot. Tenant calls
// are bounded across connections, while physical transport caps remain intact.
func (c *serverConn) admitRequestLocked(r request, bytes int) error {
	d, err := c.requestDomainLocked(r)
	if err != nil {
		return err
	}
	if d == nil {
		return nil
	}
	t, err := d.connectionLocked(c)
	if err != nil {
		d.pruneLocked()
		return err
	}
	_, pending, limit := d.limits()
	if d.pending >= pending || t.bytes+bytes > limit {
		t.pruneLocked()
		return refusal("capacity", "tenant pending call or connection byte limit reached")
	}
	if c.inputBytes+c.controlBytes+c.writingBytes+bytes > c.s.opts.Limits.ConnectionBytes {
		t.pruneLocked()
		return refusal("capacity", "connection byte limit reached")
	}
	if c.tenantCalls == nil {
		c.tenantCalls = make(map[uint64]*tenantCall)
	}
	c.tenantCalls[r.RequestID] = &tenantCall{connection: t, input: bytes}
	t.calls++
	d.pending++
	t.bytes += bytes
	c.inputBytes += bytes
	return nil
}
func (c *serverConn) requestDoneLocked(id uint64) {
	if call := c.tenantCalls[id]; call != nil && !call.dispatched {
		call.dispatched = true
		call.connection.bytes -= call.input
		c.inputBytes -= call.input
		call.input = 0
		c.notifySpaceLocked()
		c.finishTenantCallLocked(id, call)
	}
}
func (c *serverConn) finishTenantCallLocked(id uint64, call *tenantCall) {
	if !call.dispatched || !call.replied {
		return
	}
	delete(c.tenantCalls, id)
	delete(c.inflight, id)
	call.connection.calls--
	call.connection.domain.pending--
	call.connection.pruneLocked()
}
func (c *serverConn) replyDoneLocked(id uint64) {
	if call := c.tenantCalls[id]; call != nil {
		call.replied = true
		c.finishTenantCallLocked(id, call)
	} else {
		delete(c.inflight, id)
	}
}
func (c *serverConn) dispatchRequest(r request) {
	id := r.RequestID
	defer func() { r = request{}; c.s.mu.Lock(); c.requestDoneLocked(id); c.s.mu.Unlock() }()
	c.dispatch(r)
}

// replyDeliveryError preserves a proven refusal, but delivery failure after
// dispatch cannot establish that a mutation never committed.
func replyDeliveryError(err error) *Error {
	if e, ok := err.(*Error); ok && e.PreAdmission && !e.Uncertain {
		return refusal(e.Code, "reply unavailable before operation admission")
	}
	return uncertain("outcome_unknown", "reply unavailable; query the same holder to resolve the outcome", "")
}

// Bounded errors use the physical control queue and preserve their admission
// classification. Callers on the writer must delegate this wait so it can drain.
// Ordinary sibling work continues while error capacity is free.
func (c *serverConn) sendTenantError(id uint64, err error, after func()) {
	b, encodeErr := encodeFrame(response(id, nil, err))
	if encodeErr != nil || len(b) > c.s.opts.Limits.ConnectionBytes {
		// No bounded reply can fit. Closing leaves a sent mutation uncertain.
		c.close()
		if after != nil {
			after()
		}
		return
	}
	for {
		c.s.mu.Lock()
		if c.closed {
			c.s.mu.Unlock()
			if after != nil {
				after()
			}
			return
		}
		if c.tenantRefusals < 32 && c.inputBytes+c.controlBytes+c.writingBytes+len(b) <= c.s.opts.Limits.ConnectionBytes && len(c.control)+c.tenantControlCount < c.s.opts.Limits.PendingCalls {
			c.tenantRefusals++
			c.control = append(c.control, outbound{data: b, cost: len(b), after: func() {
				c.s.mu.Lock()
				c.tenantRefusals--
				c.notifySpaceLocked()
				c.s.mu.Unlock()
				if after != nil {
					after()
				}
			}})
			c.controlBytes += len(b)
			c.notifyLocked()
			c.s.mu.Unlock()
			return
		}
		if c.space == nil {
			c.space = make(chan struct{})
		}
		space := c.space
		c.s.mu.Unlock()
		select {
		case <-space:
		case <-c.stop:
		}
	}
}
func (c *serverConn) notifySpaceLocked() {
	if c.outputBlocked {
		c.outputBlocked = false
		c.notifyLocked()
	}
	if c.space != nil {
		close(c.space)
		c.space = nil
	}
}

// Deferred snapshots are charged before they enter a queue. This conservative
// walk covers retained bytes and JSON escaping without invoking MarshalJSON
// under the lifecycle lock. Work stops at the frame ceiling.
func retainedFrameBytes(value any) int {
	return min(MaxFrameBytes, 256+retainedValueBytes(reflect.ValueOf(value), MaxFrameBytes))
}
func retainedValueBytes(v reflect.Value, budget int) int {
	if !v.IsValid() || budget <= 0 {
		return 0
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return 4
		}
		return retainedValueBytes(v.Elem(), budget)
	case reflect.String:
		return min(budget, 6*v.Len()+2)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return min(budget, 2*v.Len()+2)
		}
		fallthrough
	case reflect.Array:
		n := 2
		for i := 0; i < v.Len() && n < budget; i++ {
			n += 32 + retainedValueBytes(v.Index(i), budget-n)
		}
		return min(budget, n)
	case reflect.Struct:
		n := 2
		for i := 0; i < v.NumField() && n < budget; i++ {
			n += 32 + retainedValueBytes(v.Field(i), budget-n)
		}
		return min(budget, n)
	case reflect.Map:
		n := 2
		it := v.MapRange()
		for n < budget && it.Next() {
			n += 32 + retainedValueBytes(it.Key(), budget-n)
			n += retainedValueBytes(it.Value(), budget-n)
		}
		return min(budget, n)
	default:
		return 24
	}
}
func (c *serverConn) outputFitsLocked(t *tenantConnection, cost int) bool {
	_, _, limit := t.domain.limits()
	return t.bytes+cost <= limit &&
		c.inputBytes+c.controlBytes+c.writingBytes+cost <= c.s.opts.Limits.ConnectionBytes
}

func (c *serverConn) removeSubscriptionLocked(sub *subscription) {
	delete(c.subs, sub.child.id)
	for i, id := range c.order {
		if id == sub.child.id {
			copy(c.order[i:], c.order[i+1:])
			c.order[len(c.order)-1] = ""
			c.order = c.order[:len(c.order)-1]
			if i < c.turn {
				c.turn--
			}
			break
		}
	}
	if sub.tenant != nil {
		sub.tenant.subscriptions--
		delete(sub.tenant.subscriptionSet, sub)
		sub.tenant.pruneLocked()
	}
}
func (c *serverConn) popControlLocked() (outbound, bool) {
	// Round robin by the bounded, incrementally maintained connection order.
	for n := 0; n <= len(c.tenantOrder); n++ {
		if c.controlTurn > len(c.tenantOrder) {
			c.controlTurn = 0
		}
		i := c.controlTurn
		c.controlTurn++
		var q *[]outbound
		if i == 0 {
			q = &c.control
		} else {
			q = &c.tenantOrder[i-1].control
		}
		if len(*q) == 0 {
			continue
		}
		if i > 0 {
			c.tenantControlCount--
		}
		v := (*q)[0]
		(*q)[0] = outbound{}
		*q = (*q)[1:]
		// The charge travels with the selected frame through encoding/write.
		return v, true
	}
	return outbound{}, false
}

// Binding precedes child reservation, so a connection/call refusal stays
// pre-admission even when shard_launch selects an existing instance.
func (c *serverConn) bindTenantCallLocked(id uint64, s *Service) error {
	if c == nil {
		return nil
	}
	call := c.tenantCalls[id]
	if call == nil {
		return nil
	}
	d := s.connectionDomainLocked()
	old := call.connection
	if old.domain == d {
		return nil
	}
	t, err := d.connectionLocked(c)
	if err != nil {
		return err
	}
	_, pending, limit := d.limits()
	if d.pending >= pending || t.bytes+call.input > limit {
		t.pruneLocked()
		return refusal("capacity", "tenant pending call or connection byte limit reached")
	}
	old.calls--
	old.domain.pending--
	old.bytes -= call.input
	call.connection = t
	t.calls++
	d.pending++
	t.bytes += call.input
	old.pruneLocked()
	return nil
}
