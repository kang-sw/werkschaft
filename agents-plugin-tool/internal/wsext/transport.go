package wsext

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

const (
	maxConcurrentInboundRequests = 32
	notificationQueueSize        = 256
)

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type rpcOutboundRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      uint64 `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcOutboundNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcOutboundResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type pendingReply struct {
	result json.RawMessage
	err    *RPCError
}

type inboundNotification struct {
	method string
	params json.RawMessage
}

// TransportOptions configures a bidirectional NDJSON JSON-RPC 2.0 Transport.
type TransportOptions struct {
	MaxFrameBytes int
	// HandleRequest serves Ext -> Host JSON-RPC requests. Returning (*RPCError)
	// sends that structured error; other errors become -32603 Internal error.
	// Reserved methods (ext/action, host/event) are rejected with -32601 before
	// reaching HandleRequest.
	HandleRequest func(ctx context.Context, method string, params json.RawMessage) (any, error)
	// HandleNotification serves Ext -> Host JSON-RPC notifications in arrival order.
	HandleNotification func(method string, params json.RawMessage)
	// OnActivity is called whenever a frame is sent or received.
	OnActivity func()
	// preRequest, when non-nil, runs synchronously on the read loop before
	// the request goroutine is spawned. It may register the request with an
	// admission gate so later frames observe the registration before this
	// handler runs; the returned context reaches HandleRequest and the
	// returned release func is called exactly once when the handler settles
	// (or immediately when the request is never spawned). It must be quick
	// and non-blocking (a brief lock at most): it runs while inbound frames
	// drain. Unexported because only same-package transports (the plugin
	// runner) wire admission; other callers keep unordered dispatch.
	preRequest func(ctx context.Context, method string, params json.RawMessage) (context.Context, func())
}

// Transport multiplexes ws-ext/v1 JSON-RPC 2.0 NDJSON frames over a stdio pair.
type Transport struct {
	stdin  io.WriteCloser
	stdout io.Reader
	maxLen int
	opts   TransportOptions

	writeGate   chan struct{}
	stdinClosed atomic.Bool
	closeOnce   sync.Once
	closeErr    error

	nextID atomic.Uint64

	pendingMu sync.Mutex
	pending   map[uint64]chan pendingReply
	closed    bool

	notifyCh chan inboundNotification
	reqSem   chan struct{}

	ctx    context.Context
	cancel context.CancelFunc

	done    chan struct{}
	errMu   sync.Mutex
	readErr error
}

// NewTransport starts reading NDJSON frames from stdout and writing to stdin.
func NewTransport(stdin io.WriteCloser, stdout io.Reader, opts TransportOptions) *Transport {
	maxLen := opts.MaxFrameBytes
	if maxLen <= 0 {
		maxLen = MaxFrameBytes
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &Transport{
		stdin:     stdin,
		writeGate: make(chan struct{}, 1),
		stdout:    stdout,
		maxLen:    maxLen,
		opts:      opts,
		pending:   map[uint64]chan pendingReply{},
		notifyCh:  make(chan inboundNotification, notificationQueueSize),
		reqSem:    make(chan struct{}, maxConcurrentInboundRequests),
		ctx:       ctx,
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	go t.notifyLoop()
	go t.readLoop()
	return t
}

// Done closes when the inbound reader loop exits (EOF, framing error, or Close).
func (t *Transport) Done() <-chan struct{} { return t.done }

// Err returns the terminal read error after Done closes (nil on clean EOF).
func (t *Transport) Err() error {
	t.errMu.Lock()
	defer t.errMu.Unlock()
	return t.readErr
}

// CloseStdin closes the adapter's stdin pipe so a conforming adapter exits on EOF.
// Closing does not wait for the writer gate. Process termination remains the
// final unblock for OS pipes whose Close waits for an outstanding Write.
func (t *Transport) CloseStdin() error {
	t.stdinClosed.Store(true)
	t.closeOnce.Do(func() {
		if t.stdin != nil {
			t.closeErr = t.stdin.Close()
		}
	})
	return t.closeErr
}

// Close cancels in-flight handlers and closes stdin.
func (t *Transport) Close() error {
	t.cancel()
	return t.CloseStdin()
}

// Call sends a Host -> Ext JSON-RPC 2.0 request and waits for its reply.
// Reserved protocol stage 2 methods (ext/action, host/event) are refused locally.
func (t *Transport) Call(ctx context.Context, method string, params any, out any) error {
	if IsReservedMethod(method) {
		return fmt.Errorf("%w: %s", ErrReservedMethod, method)
	}
	id := t.nextID.Add(1)
	if params == nil {
		params = struct{}{}
	}
	raw, err := json.Marshal(rpcOutboundRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return fmt.Errorf("encode %s request: %w", method, err)
	}
	if len(raw) > t.maxLen {
		return fmt.Errorf("%w (%d > %d)", ErrFrameTooLarge, len(raw), t.maxLen)
	}

	replyCh := make(chan pendingReply, 1)
	t.pendingMu.Lock()
	if t.closed {
		t.pendingMu.Unlock()
		return ErrTransportClosed
	}
	t.pending[id] = replyCh
	t.pendingMu.Unlock()

	if err := t.writeFrame(ctx, raw); err != nil {
		t.pendingMu.Lock()
		delete(t.pending, id)
		t.pendingMu.Unlock()
		return err
	}
	t.touch()

	select {
	case rep, ok := <-replyCh:
		if !ok {
			if rerr := t.Err(); rerr != nil {
				return fmt.Errorf("%w: %v", ErrTransportClosed, rerr)
			}
			return ErrTransportClosed
		}
		if rep.err != nil {
			return rep.err
		}
		if out != nil && len(rep.result) > 0 && !bytes.Equal(bytes.TrimSpace(rep.result), []byte("null")) {
			if err := json.Unmarshal(rep.result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		t.pendingMu.Lock()
		delete(t.pending, id)
		t.pendingMu.Unlock()
		return ctx.Err()
	case <-t.done:
		t.pendingMu.Lock()
		delete(t.pending, id)
		t.pendingMu.Unlock()
		if rerr := t.Err(); rerr != nil {
			return fmt.Errorf("%w: %v", ErrTransportClosed, rerr)
		}
		return ErrTransportClosed
	}
}

// Notify sends a Host -> Ext JSON-RPC 2.0 notification (no id, no reply).
func (t *Transport) Notify(method string, params any) error {
	if IsReservedMethod(method) {
		return fmt.Errorf("%w: %s", ErrReservedMethod, method)
	}
	raw, err := json.Marshal(rpcOutboundNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return fmt.Errorf("encode %s notification: %w", method, err)
	}
	if len(raw) > t.maxLen {
		return fmt.Errorf("%w (%d > %d)", ErrFrameTooLarge, len(raw), t.maxLen)
	}
	if err := t.writeFrame(t.ctx, raw); err != nil {
		return err
	}
	t.touch()
	return nil
}

func (t *Transport) writeFrame(ctx context.Context, payload []byte) error {
	if len(payload) > t.maxLen {
		return fmt.Errorf("%w (%d > %d)", ErrFrameTooLarge, len(payload), t.maxLen)
	}
	select {
	case t.writeGate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.ctx.Done():
		return ErrTransportClosed
	}
	if err := ctx.Err(); err != nil {
		<-t.writeGate
		return err
	}
	if t.stdinClosed.Load() || t.stdin == nil {
		<-t.writeGate
		return ErrTransportClosed
	}
	buf := make([]byte, len(payload)+1)
	copy(buf, payload)
	buf[len(payload)] = '\n'
	// Only the gate holder starts a writer. A canceled blocked write retains the
	// gate until Close or process termination releases it, bounding live writers.
	done := make(chan error, 1)
	go func() {
		_, err := t.stdin.Write(buf)
		<-t.writeGate
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("write ws-ext frame: %w", err)
		}
		return nil
	case <-ctx.Done():
		t.stdinClosed.Store(true)
		go t.CloseStdin()
		return ctx.Err()
	case <-t.ctx.Done():
		return ErrTransportClosed
	}
}

func (t *Transport) sendResponse(id json.RawMessage, result any, rpcErr *RPCError) {
	if len(id) == 0 {
		return
	}
	resp := rpcOutboundResponse{
		JSONRPC: "2.0",
		ID:      id,
	}
	if rpcErr != nil {
		resp.Error = rpcErr
	} else {
		if result == nil {
			result = struct{}{}
		}
		resp.Result = result
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		raw, _ = json.Marshal(rpcOutboundResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &RPCError{Code: JSONRPCInternalError, Message: "failed to encode response"},
		})
	}
	if len(raw) > t.maxLen {
		raw, _ = json.Marshal(rpcOutboundResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &RPCError{Code: JSONRPCInternalError, Message: "response exceeds 4 MiB frame limit"},
		})
	}
	_ = t.writeFrame(t.ctx, raw)
	t.touch()
}

func (t *Transport) touch() {
	if t.opts.OnActivity != nil {
		t.opts.OnActivity()
	}
}

func (t *Transport) notifyLoop() {
	for n := range t.notifyCh {
		if t.opts.HandleNotification != nil {
			t.opts.HandleNotification(n.method, n.params)
		}
	}
}

func (t *Transport) readLoop() {
	defer func() {
		t.pendingMu.Lock()
		t.closed = true
		for id, ch := range t.pending {
			close(ch)
			delete(t.pending, id)
		}
		t.pendingMu.Unlock()
		close(t.notifyCh)
		close(t.done)
	}()

	reader := bufio.NewReaderSize(t.stdout, 64*1024)
	for {
		line, err := readBoundedNDJSONLine(reader, t.maxLen)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.errMu.Lock()
				t.readErr = err
				t.errMu.Unlock()
			}
			return
		}
		if len(line) == 0 {
			continue
		}
		t.touch()
		if !utf8.Valid(line) {
			t.errMu.Lock()
			t.readErr = errors.New("ws-ext/v1 frame is not valid UTF-8")
			t.errMu.Unlock()
			return
		}
		var env rpcEnvelope
		if err := json.Unmarshal(line, &env); err != nil {
			t.sendResponseAsync(json.RawMessage("null"), nil, &RPCError{
				Code:    JSONRPCParseError,
				Message: "Parse error",
			})
			continue
		}
		if env.JSONRPC != "2.0" {
			if hasNonNullID(env.ID) {
				t.sendResponseAsync(env.ID, nil, &RPCError{
					Code:    JSONRPCInvalidRequest,
					Message: "Invalid Request: jsonrpc must be 2.0",
				})
			}
			continue
		}
		// Response to a Host -> Ext request.
		if env.Method == "" {
			if hasNonNullID(env.ID) {
				var id uint64
				if json.Unmarshal(env.ID, &id) == nil {
					t.pendingMu.Lock()
					ch, ok := t.pending[id]
					if ok {
						delete(t.pending, id)
					}
					t.pendingMu.Unlock()
					if ok {
						ch <- pendingReply{result: env.Result, err: env.Error}
					}
				}
			}
			continue
		}
		// Ext -> Host notification (no id or null id).
		if !hasNonNullID(env.ID) {
			if IsReservedMethod(env.Method) {
				continue
			}
			select {
			case t.notifyCh <- inboundNotification{method: env.Method, params: env.Params}:
			case <-t.ctx.Done():
				return
			}
			continue
		}
		// Ext -> Host request (id present). Always dispatched off readLoop so
		// writing responses never stalls inbound frame draining.
		t.dispatchRequest(env.ID, env.Method, env.Params)
	}
}

func (t *Transport) sendResponseAsync(id json.RawMessage, result any, rpcErr *RPCError) {
	select {
	case t.reqSem <- struct{}{}:
	case <-t.ctx.Done():
		return
	}
	go func() {
		defer func() { <-t.reqSem }()
		t.sendResponse(id, result, rpcErr)
	}()
}

func (t *Transport) dispatchRequest(id json.RawMessage, method string, params json.RawMessage) {
	if IsReservedMethod(method) || t.opts.HandleRequest == nil {
		t.sendResponseAsync(id, nil, &RPCError{
			Code:    JSONRPCMethodNotFound,
			Message: "Method not found",
		})
		return
	}
	// Register admission synchronously on the read loop, before spawning,
	// so a following frame (e.g. sync/cursor_save) cannot observe state as
	// if this request had not arrived yet.
	reqCtx := t.ctx
	var release func()
	if t.opts.preRequest != nil {
		reqCtx, release = t.opts.preRequest(t.ctx, method, params)
		if reqCtx == nil {
			reqCtx = t.ctx
		}
	}
	select {
	case t.reqSem <- struct{}{}:
	case <-t.ctx.Done():
		if release != nil {
			release()
		}
		return
	}
	go func() {
		defer func() { <-t.reqSem }()
		if release != nil {
			defer release()
		}
		res, err := t.opts.HandleRequest(reqCtx, method, params)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				t.sendResponse(id, nil, rpcErr)
				return
			}
			t.sendResponse(id, nil, &RPCError{
				Code:    JSONRPCInternalError,
				Message: err.Error(),
			})
			return
		}
		t.sendResponse(id, res, nil)
	}()
}

func hasNonNullID(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// readBoundedNDJSONLine reads one \n-delimited (or \r\n-delimited) line without
// ever buffering more than maxLen+2 bytes. A payload exceeding maxLen bytes
// (excluding the line terminator) returns ErrFrameTooLarge immediately.
func readBoundedNDJSONLine(r *bufio.Reader, maxLen int) ([]byte, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			// Need more bytes before '\n'; guard total size tightly.
			if len(buf)+len(frag) > maxLen+1 {
				return nil, ErrFrameTooLarge
			}
			buf = append(buf, frag...)
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if len(frag) > 0 {
			buf = append(buf, frag...)
		}
		if errors.Is(err, io.EOF) && len(buf) == 0 {
			return nil, io.EOF
		}
		// Strip trailing \n and optional \r.
		if len(buf) > 0 && buf[len(buf)-1] == '\n' {
			buf = buf[:len(buf)-1]
		}
		if len(buf) > 0 && buf[len(buf)-1] == '\r' {
			buf = buf[:len(buf)-1]
		}
		if len(buf) > maxLen {
			return nil, ErrFrameTooLarge
		}
		return buf, nil
	}
}
