package wsholdergo

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"
)

type ClientOptions struct {
	// DialContext is the transport seam; nil uses net.Dialer. Identity and
	// authentication checks still run on an injected connection.
	DialContext func(context.Context, string, string) (net.Conn, error)
	// OnEvent, when non-nil, handles each decoded server event synchronously on
	// the reply/event reader instead of buffering it in the 32-frame Events
	// channel. The callback must be non-blocking and must not invoke Client
	// RPCs, Close, or acquire locks held across RPCs.
	OnEvent func(Event)
}

type clientReply struct {
	reply
	raw json.RawMessage
}

// Client is the frozen v1 adapter. Calls may run concurrently. Without OnEvent
// (or SetEventHandler), events never invoke a callback on the reply reader and
// overflowing the bounded 32-frame Events queue closes the connection and
// requires explicit replay from the last delivered sequence. No mutation is
// automatically retried.
type Client struct {
	features    []string
	endpoint    Endpoint
	conn        net.Conn
	mu          sync.Mutex
	pending     map[uint64]chan clientReply
	next        uint64
	err         error
	write       chan struct{}
	slots       chan struct{}
	events      chan Event
	eventMu     sync.Mutex
	onEvent     func(Event)
	streamOrder uint64
	done        chan struct{}
	readerDone  chan struct{}
	once        sync.Once
}

// dialHandshakeError preserves both the context termination cause and the
// underlying handshake error when a handshake step fails because ctx was
// canceled or expired (for example, the deadline correctly imposed by
// context.AfterFunc surfaces only as an I/O timeout). Errors are returned
// unchanged when ctx is still live, or when err already wraps the context
// cause, so no cause is duplicated and typed errors stay reachable via
// errors.As. Dial applies it once, via defer, to every error returned after
// endpoint validation, so transport failures and protocol refusals alike
// (identity mismatch, binary replacement, authentication refusal) carry
// ctx.Err() whenever it is non-nil at return time.
func dialHandshakeError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	ctxErr := ctx.Err()
	if ctxErr == nil || errors.Is(err, ctxErr) {
		return err
	}
	return errors.Join(ctxErr, err)
}

func Dial(ctx context.Context, e Endpoint, opts ...ClientOptions) (client *Client, err error) {
	if err := e.validate(true); err != nil {
		return nil, err
	}
	// Single error normalization point for everything after endpoint
	// validation: the deferred join runs once on every error return,
	// including protocol refusals produced from valid DATA that arrived
	// concurrently with cancellation/expiry. Validation errors above
	// deliberately bypass it.
	defer func() {
		if err != nil {
			client = nil
			err = dialHandshakeError(ctx, err)
		}
	}()
	var o ClientOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	dial := o.DialContext
	if dial == nil {
		d := &net.Dialer{}
		dial = d.DialContext
	}
	var conn net.Conn
	conn, err = dial(ctx, "tcp4", e.Address)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	if d, yes := ctx.Deadline(); yes && d.Before(deadline) {
		deadline = d
	}
	conn.SetDeadline(deadline)
	// Context cancellation without a deadline also interrupts authentication.
	stopCancel := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stopCancel()
	r := bufio.NewReaderSize(conn, 32<<10)
	var h hello
	if err = readFrame(r, &h); err != nil {
		return nil, err
	}
	if h.Hello != "ws-holder-go" || h.ProtocolVersion != ProtocolVersion || h.ID != e.ID || h.Kind != e.Kind || !validHex(h.BinaryHash, 64) {
		return nil, refusal("identity", "holder hello does not match endpoint")
	}
	if h.BinaryHash != e.BinaryHash {
		return nil, binaryReplacementErrorForKind(e.BinaryHash, h.BinaryHash, holderKind(e.Kind))
	}
	b, _ := encodeFrame(request{Op: "auth", RequestID: 1, Authorization: "Bearer " + e.Token, ProtocolVersion: ProtocolVersion})
	if err = writeFull(conn, b); err != nil {
		return nil, err
	}
	var auth reply
	if err = readFrame(r, &auth); err != nil {
		return nil, err
	}
	if auth.RequestID != 1 || !auth.OK {
		if auth.Error != nil {
			return nil, auth.Error
		}
		return nil, refusal("authentication", "invalid authentication reply")
	}
	if !stopCancel() && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	conn.SetDeadline(time.Time{})
	c := &Client{features: h.Features, endpoint: e, conn: conn, pending: make(map[uint64]chan clientReply), next: 1, write: make(chan struct{}, 1), slots: make(chan struct{}, 128), events: make(chan Event, 32), onEvent: o.OnEvent, done: make(chan struct{}), readerDone: make(chan struct{})}
	ok = true
	go c.read(r)
	return c, nil
}
func (c *Client) Endpoint() Endpoint    { return c.endpoint }
func (c *Client) Events() <-chan Event  { return c.events }
func (c *Client) Done() <-chan struct{} { return c.done }
func (c *Client) Err() error            { c.mu.Lock(); defer c.mu.Unlock(); return c.err }

// SetEventHandler installs (or clears, when nil) a synchronous event dispatcher
// on the reply/event reader, bypassing the 32-frame Events buffer. Any events
// already buffered in Events are delivered to fn in FIFO order before returning.
// fn must be non-blocking and must not invoke Client RPCs, Close, or acquire
// locks held across RPCs.
func (c *Client) SetEventHandler(fn func(Event)) {
	c.eventMu.Lock()
	defer c.eventMu.Unlock()
	c.onEvent = fn
	if fn == nil {
		return
	}
	for {
		select {
		case ev, ok := <-c.events:
			if !ok {
				return
			}
			fn(ev)
		default:
			return
		}
	}
}
func (c *Client) fail(err error) {
	c.once.Do(func() { c.mu.Lock(); c.err = err; close(c.done); c.mu.Unlock(); c.conn.Close() })
}

// Close detaches subscriptions only. It neither closes child stdin nor stops
// children, and waits for its reply/event reader to finish.
func (c *Client) Close() error {
	c.fail(refusal("closed", "client closed"))
	<-c.readerDone
	return nil
}
func (c *Client) read(r *bufio.Reader) {
	defer close(c.readerDone)
	defer close(c.events)
	for {
		var raw json.RawMessage
		if err := readFrame(r, &raw); err != nil {
			c.fail(err)
			return
		}
		var envelope struct {
			RequestID uint64 `json:"request_id"`
			Op        string `json:"op"`
		}
		if json.Unmarshal(raw, &envelope) != nil {
			c.fail(refusal("malformed", "invalid server frame"))
			return
		}
		if envelope.RequestID > 0 {
			var rep reply
			if json.Unmarshal(raw, &rep) != nil {
				c.fail(refusal("malformed", "invalid reply"))
				return
			}
			c.streamOrder++
			rep.streamOrder = c.streamOrder
			c.mu.Lock()
			ch := c.pending[rep.RequestID]
			delete(c.pending, rep.RequestID)
			c.mu.Unlock()
			if ch != nil {
				ch <- clientReply{reply: rep, raw: raw}
			}
			continue
		}
		var event Event
		if json.Unmarshal(raw, &event) != nil {
			c.fail(refusal("malformed", "invalid event"))
			return
		}
		event.StreamOrder = c.streamOrder
		c.eventMu.Lock()
		if fn := c.onEvent; fn != nil {
			fn(event)
			c.eventMu.Unlock()
			continue
		}
		select {
		case c.events <- event:
			c.eventMu.Unlock()
		default:
			c.eventMu.Unlock()
			c.fail(uncertain("slow_consumer", "event queue full; reconnect and replay", event.ChildID))
			return
		}
	}
}
func (c *Client) call(ctx context.Context, req request, result any, mutation bool) error {
	_, err := c.callWithOrder(ctx, req, result, mutation)
	return err
}
func (c *Client) callWithOrder(ctx context.Context, req request, result any, mutation bool) (uint64, error) {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-c.done:
		return 0, c.callFailure(mutation, req.ChildID)
	}
	defer func() { <-c.slots }()
	select {
	case c.write <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-c.done:
		return 0, c.callFailure(mutation, req.ChildID)
	}
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		<-c.write
		return 0, c.callFailure(mutation, req.ChildID)
	}
	c.next++
	req.RequestID = c.next
	ch := make(chan clientReply, 1)
	c.pending[req.RequestID] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, req.RequestID); c.mu.Unlock() }()
	b, err := encodeFrame(req)
	if err != nil {
		<-c.write
		return 0, bad("request exceeds frame limit")
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.conn.SetWriteDeadline(deadline)
	err = writeFull(c.conn, b)
	<-c.write
	if err != nil {
		c.fail(err)
		return 0, c.callFailure(mutation, req.ChildID)
	}
	select {
	case rep := <-ch:
		if isShardControl(req.Op) {
			return c.shardReply(req, rep, result, mutation)
		}
		if !rep.OK {
			if rep.Error == nil {
				return 0, refusal("malformed", "missing reply error")
			}
			return 0, rep.Error
		}
		if result != nil {
			if err := json.Unmarshal(rep.Result, result); err != nil {
				return 0, c.callFailure(mutation, req.ChildID)
			}
		}
		return rep.streamOrder, nil
	case <-ctx.Done():
		if mutation {
			return 0, uncertain("outcome_unknown", ctx.Err().Error(), req.ChildID)
		}
		return 0, ctx.Err()
	case <-c.done:
		// A shutdown reply can be read immediately before server EOF. Prefer its
		// already-buffered reply over the connection's close notification.
		select {
		case rep := <-ch:
			if isShardControl(req.Op) {
				return c.shardReply(req, rep, result, mutation)
			}
			if rep.OK {
				if result != nil {
					if err := json.Unmarshal(rep.Result, result); err != nil {
						return 0, err
					}
				}
				return rep.streamOrder, nil
			}
			if rep.Error != nil {
				return 0, rep.Error
			}
		default:
		}
		return 0, c.callFailure(mutation, req.ChildID)
	}
}
func (c *Client) callFailure(mutation bool, id string) error {
	if mutation {
		return uncertain("outcome_unknown", "connection ended before a definite mutation reply", id)
	}
	err := c.Err()
	if err == nil {
		err = refusal("disconnected", "connection ended")
	}
	return err
}
func (c *Client) Supports(feature string) bool {
	for _, f := range c.features {
		if f == feature {
			return true
		}
	}
	return false
}
func (c *Client) CaptureNote(ctx context.Context, id, text string) (bool, error) {
	if !c.Supports("capture_note") {
		return false, refusal("unsupported_feature", "holder does not support capture_note")
	}
	var v struct {
		Captured bool `json:"captured"`
	}
	err := c.call(ctx, request{Op: "capture_note", ChildID: id, Text: text}, &v, true)
	return v.Captured, err
}
func (c *Client) Reserve(ctx context.Context) (string, error) {
	var v struct {
		ChildID string `json:"child_id"`
	}
	err := c.call(ctx, request{Op: "reserve"}, &v, true)
	return v.ChildID, err
}
func (c *Client) Spawn(ctx context.Context, spec SpawnSpec) (Status, error) {
	// Local validation catches omitted env even before a socket write.
	if spec.Mode == modePTY || holderKind(c.endpoint.Kind).isPTY() {
		if err := c.requirePTY("pty_spawn"); err != nil {
			return Status{}, err
		}
	}
	if _, _, _, err := normalizeSpecForKind(spec, holderKind(c.endpoint.Kind)); err != nil {
		return Status{}, err
	}
	for feature, used := range map[string]bool{"ring_skip": spec.RingSkip != "", "ring_pulse": spec.RingPulse != "", "http2_capture": spec.HTTP2Capture != nil, "coalesce": spec.Coalesce} {
		if used && !c.Supports(feature) {
			return Status{}, refusal("unsupported_feature", "holder does not support "+feature)
		}
	}
	var v Status
	err := c.call(ctx, request{Op: "spawn", ChildID: spec.ChildID, Spec: &spec}, &v, true)
	return v, err
}
func (c *Client) Attach(ctx context.Context, id string, from uint64) (Fence, error) {
	var v Fence
	order, err := c.callWithOrder(ctx, request{Op: "attach", ChildID: id, FromSeq: from}, &v, true)
	v.ReplyOrder = order
	return v, err
}

// FeatureAttachOrphanOnly is the hello feature for atomic orphan-only attach.
const FeatureAttachOrphanOnly = "attach_orphan_only"

// AttachOrphan attaches like Attach, but only while no connection holds the
// child: an attachment held by another live connection stays untouched and the
// call is refused with "detached". This connection's own attachment is
// replaced like Attach. Holders without FeatureAttachOrphanOnly are refused
// locally with "unsupported_feature" and receive no frame.
func (c *Client) AttachOrphan(ctx context.Context, id string, from uint64) (Fence, error) {
	if !c.Supports(FeatureAttachOrphanOnly) {
		return Fence{}, refusal("unsupported_feature", "holder does not support "+FeatureAttachOrphanOnly)
	}
	var v Fence
	order, err := c.callWithOrder(ctx, request{Op: "attach", ChildID: id, FromSeq: from, OrphanOnly: true}, &v, true)
	v.ReplyOrder = order
	return v, err
}
func (c *Client) Replay(ctx context.Context, id string, epoch, from uint64) (Fence, error) {
	var v Fence
	order, err := c.callWithOrder(ctx, request{Op: "replay", ChildID: id, AttachmentEpoch: epoch, FromSeq: from}, &v, false)
	v.ReplyOrder = order
	return v, err
}
func (c *Client) Stdin(ctx context.Context, id string, epoch uint64, data []byte, eof bool) (int, error) {
	if len(data) > MaxInputBytes {
		return 0, bad("stdin exceeds 256 KiB")
	}
	var v struct {
		Accepted int `json:"accepted_bytes"`
	}
	err := c.call(ctx, request{Op: "stdin", ChildID: id, AttachmentEpoch: epoch, Data: data, EOF: eof}, &v, true)
	return v.Accepted, err
}
func (c *Client) Signal(ctx context.Context, id string, epoch uint64, signal string) error {
	return c.call(ctx, request{Op: "signal", ChildID: id, AttachmentEpoch: epoch, Signal: signal}, nil, true)
}
func (c *Client) Stop(ctx context.Context, id string, epoch uint64) error {
	return c.call(ctx, request{Op: "stop", ChildID: id, AttachmentEpoch: epoch}, nil, true)
}

// FeatureShardSessionStop advertises opt-in disposal/expiry evidence. Legacy
// stop requests retain their ordering and termination behavior (T0).
const FeatureShardSessionStop = "shard_session_stop"

// StopShardSession bypasses the stdin FIFO and waits for session disposal.
// Only shard_close_expired proves the virtual close deadline fired. Older
// peers receive no request: ignoring the optional field could otherwise turn
// legacy stop acceptance into false disposal evidence.
func (c *Client) StopShardSession(ctx context.Context, id string, epoch uint64) error {
	kind := holderKind(c.endpoint.Kind)
	tenant := kind == holderCore && c.Supports(FeatureMultiTenantShards)
	if !c.Supports(FeatureShardSessionStop) || (!kind.isShard() && !tenant) {
		return refusal("unsupported_feature", "holder does not support "+FeatureShardSessionStop)
	}
	if tenant && (!validShardChildID(id) || parseQualifiedShardChild(c.endpoint.ID, id)) {
		return refusal("unsupported_operation", "expected a qualified virtual shard child")
	}
	return c.call(ctx, request{Op: "stop", ChildID: id, AttachmentEpoch: epoch, ShardSession: true}, nil, true)
}

// RequestStop waits for acceptance, leaving termination owned by the holder even
// if this connection closes. Older endpoints retain their synchronous Stop.
func (c *Client) RequestStop(ctx context.Context, id string, epoch uint64) error {
	if !c.Supports("request_stop") {
		return c.Stop(ctx, id, epoch)
	}
	return c.call(ctx, request{Op: "stop", ChildID: id, AttachmentEpoch: epoch, RequestOnly: true}, nil, true)
}

func (c *Client) Status(ctx context.Context, id string) (Status, error) {
	var v Status
	err := c.call(ctx, request{Op: "status", ChildID: id}, &v, false)
	return v, err
}
func (c *Client) List(ctx context.Context, o ListOptions) (Inventory, error) {
	var v Inventory
	err := c.call(ctx, request{Op: "list", ListOptions: o}, &v, false)
	return v, err
}
func (c *Client) Ack(ctx context.Context, id string) error {
	return c.call(ctx, request{Op: "ack", ChildID: id}, nil, true)
}
func (c *Client) Shutdown(ctx context.Context, o ShutdownOptions) (ShutdownResult, error) {
	var v ShutdownResult
	err := c.call(ctx, request{Op: "shutdown", ShutdownOptions: o}, &v, true)
	return v, err
}

// Drain transitions a shard holder into reattach-only draining without stopping
// active virtual children. Non-shard or pre-drain endpoints are refused locally
// with unsupported_feature.
func (c *Client) Drain(ctx context.Context) error {
	if !holderKind(c.endpoint.Kind).isShard() || !c.Supports("drain") {
		return refusal("unsupported_feature", "holder does not support shard drain")
	}
	return c.call(ctx, request{Op: "drain"}, nil, true)
}

func (c *Client) requirePTY(feature string) error {
	if !holderKind(c.endpoint.Kind).isPTY() || !c.Supports(feature) {
		return refusal("unsupported_feature", "holder does not support PTY "+feature)
	}
	return nil
}
func (c *Client) Resize(ctx context.Context, id string, epoch uint64, rows, cols int) error {
	if err := c.requirePTY("resize"); err != nil {
		return err
	}
	if err := validateSize(rows, cols); err != nil {
		return err
	}
	return c.call(ctx, request{Op: "resize", ChildID: id, AttachmentEpoch: epoch, Rows: rows, Cols: cols}, nil, true)
}
