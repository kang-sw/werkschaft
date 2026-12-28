package wsremote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"golang.org/x/net/websocket"
)

var relayIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type RelayWSTransportOptions struct {
	RelayURL, HostID, HostToken                           string
	UseProtocolAuth                                       bool
	AfterSeq                                              func() uint64
	OnStateChange                                         func(ConnectionState)
	PingInterval, PongTimeout, InitialBackoff, MaxBackoff time.Duration
	HTTPClient                                            *http.Client
	Logf                                                  func(string, ...any)
}

type RelayWSTransport struct {
	mu              sync.Mutex
	sendMu          sync.Mutex
	opts            RelayWSTransportOptions
	status          TransportStatus
	ws              *websocket.Conn
	frames          chan TransportEvent
	done            chan struct{}
	cancel          context.CancelFunc
	started, closed bool
}

func NewRelayWSTransport(opts RelayWSTransportOptions) (*RelayWSTransport, error) {
	if _, err := ValidateRelayURL(opts.RelayURL); err != nil {
		return nil, err
	}
	if opts.HostID == "" || opts.HostToken == "" {
		return nil, fmt.Errorf("wsremote: host ID and token are required")
	}
	if opts.PingInterval <= 0 {
		opts.PingInterval = 25 * time.Second
	}
	if opts.PingInterval > 30*time.Second {
		opts.PingInterval = 30 * time.Second
	}
	if opts.PongTimeout <= 0 {
		opts.PongTimeout = 15 * time.Second
	}
	if opts.InitialBackoff <= 0 {
		opts.InitialBackoff = 500 * time.Millisecond
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = 30 * time.Second
	}
	if opts.InitialBackoff > opts.MaxBackoff {
		opts.InitialBackoff = opts.MaxBackoff
	}
	opts.HTTPClient = relayHTTPClient(opts.HTTPClient)
	return &RelayWSTransport{opts: opts, status: TransportStatus{State: ConnDisconnected, RelayURL: opts.RelayURL}, frames: make(chan TransportEvent, 1024), done: make(chan struct{})}, nil
}

func (t *RelayWSTransport) notifyState(state ConnectionState) {
	if t.opts.OnStateChange != nil {
		t.opts.OnStateChange(state)
	}
}

func (t *RelayWSTransport) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return ErrClosed
	}
	if t.started {
		t.mu.Unlock()
		return nil
	}
	ctx, t.cancel = context.WithCancel(ctx)
	t.started = true
	t.status.State = ConnConnecting
	t.mu.Unlock()
	t.notifyState(ConnConnecting)
	go t.supervise(ctx)
	return nil
}

func (t *RelayWSTransport) Frames() <-chan TransportEvent { return t.frames }
func (t *RelayWSTransport) Status() TransportStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}
func (t *RelayWSTransport) Health(ctx context.Context) (TransportHealth, error) {
	return CheckRelayHealth(ctx, t.opts.HTTPClient, t.opts.RelayURL, t.opts.HostID, t.opts.HostToken)
}

func (t *RelayWSTransport) Close() error {
	notifyDisconnected := false
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		if t.cancel != nil {
			t.cancel()
		}
		if !t.started {
			t.status.State = ConnDisconnected
			notifyDisconnected = true
			close(t.frames)
			close(t.done)
		}
	}
	done := t.done
	ws := t.ws
	t.mu.Unlock()
	if notifyDisconnected {
		t.notifyState(ConnDisconnected)
	}
	closeRelaySocket(ws)
	<-done
	return nil
}

// x/net/websocket writes a close frame before closing the TCP connection. An
// expired deadline also releases a stalled writer, so shutdown cannot hang on
// an unresponsive peer's close handshake or hold the status mutex during I/O.
func closeRelaySocket(ws *websocket.Conn) {
	if ws != nil {
		_ = ws.SetDeadline(time.Now())
		_ = ws.Close()
	}
}

func (t *RelayWSTransport) emit(ctx context.Context, event TransportEvent) bool {
	select {
	case t.frames <- event:
		return true
	case <-ctx.Done():
		return false
	}
}

func (t *RelayWSTransport) dial(ctx context.Context) (*websocket.Conn, error) {
	base, _ := RelayWSBaseURL(t.opts.RelayURL)
	after := uint64(0)
	if t.opts.AfterSeq != nil {
		after = t.opts.AfterSeq()
	}
	endpoint := base + "/v1/hosts/" + url.PathEscape(t.opts.HostID) + "/ws/host?after_seq=" + strconv.FormatUint(after, 10)
	origin, _ := RelayHTTPBaseURL(t.opts.RelayURL)
	cfg, err := websocket.NewConfig(endpoint, origin)
	if err != nil {
		return nil, err
	}
	cfg.Protocol = []string{wsremoterelay.Protocol}
	if t.opts.UseProtocolAuth {
		cfg.Protocol = append(cfg.Protocol, "ws-auth."+base64.RawURLEncoding.EncodeToString([]byte(t.opts.HostToken)))
	} else {
		cfg.Header.Set("Authorization", "Bearer "+t.opts.HostToken)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return cfg.DialContext(dialCtx)
}

func nextRelayBackoff(current, max time.Duration) time.Duration {
	if current >= max-current {
		return max
	}
	return current * 2
}

func (t *RelayWSTransport) supervise(ctx context.Context) {
	defer func() {
		t.mu.Lock()
		t.closed = true
		t.ws = nil
		t.status.State = ConnDisconnected
		t.mu.Unlock()
		t.notifyState(ConnDisconnected)
		close(t.frames)
		close(t.done)
	}()
	backoff := t.opts.InitialBackoff
	for ctx.Err() == nil {
		t.mu.Lock()
		prev := t.status.State
		t.status.State = ConnConnecting
		t.mu.Unlock()
		if prev != ConnConnecting {
			t.notifyState(ConnConnecting)
		}
		ws, err := t.dial(ctx)
		if err == nil {
			ws.MaxPayloadBytes = wsremoterelay.MaxFrameBytes
			connectedAt := time.Now()
			t.mu.Lock()
			if t.closed || ctx.Err() != nil {
				t.mu.Unlock()
				closeRelaySocket(ws)
				return
			}
			t.ws = ws
			t.status.State, t.status.LastError, t.status.ConnectedAt = ConnConnected, "", connectedAt
			t.mu.Unlock()
			t.notifyState(ConnConnected)
			if t.emit(ctx, TransportEvent{Kind: TransportEventConnected}) {
				err = t.readSession(ctx, ws)
			}
			closeRelaySocket(ws)
			t.mu.Lock()
			t.ws = nil
			t.mu.Unlock()
			if time.Since(connectedAt) >= t.opts.PingInterval {
				backoff = t.opts.InitialBackoff
			}
		}
		if ctx.Err() != nil {
			return
		}
		message := "relay connection ended"
		if err != nil {
			message = err.Error()
		}
		t.mu.Lock()
		t.status.State, t.status.LastError = ConnError, message
		t.mu.Unlock()
		t.notifyState(ConnError)
		if !t.emit(ctx, TransportEvent{Kind: TransportEventDisconnected, ErrorMessage: message}) {
			return
		}
		if t.opts.Logf != nil {
			t.opts.Logf("remote relay disconnected; reconnecting")
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = nextRelayBackoff(backoff, t.opts.MaxBackoff)
	}
}

func (t *RelayWSTransport) write(ctx context.Context, ws *websocket.Conn, raw string) error {
	t.sendMu.Lock()
	defer t.sendMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = ws.SetWriteDeadline(deadline)
	return websocket.Message.Send(ws, raw)
}

func (t *RelayWSTransport) Send(ctx context.Context, env TransportEnvelope) error {
	var frame any
	switch env.Kind {
	case "", TransportSendEnvelope:
		frame = wsremoterelay.Frame{Type: "send", SlotID: env.SlotID, EnvelopeID: env.EnvelopeID, Ciphertext: env.Ciphertext}
	case TransportSendAck:
		// The relay Frame's omitempty drops zero; CF requires an explicit ACK cursor.
		frame = struct {
			Type    string `json:"type"`
			UpToSeq uint64 `json:"up_to_seq"`
		}{"ack", env.UpToSeq}
	default:
		return fmt.Errorf("wsremote: unsupported transport send kind %q", env.Kind)
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	t.mu.Lock()
	ws := t.ws
	closed := t.closed
	t.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if ws == nil {
		return fmt.Errorf("wsremote: relay transport is disconnected")
	}
	err = t.write(ctx, ws, string(raw))
	if err != nil {
		closeRelaySocket(ws)
	}
	return err
}

func (t *RelayWSTransport) readSession(ctx context.Context, ws *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	pongs := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer closeRelaySocket(ws)
		ticker := time.NewTicker(t.opts.PingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			// Drain old, unsolicited pongs before waiting for this heartbeat.
			select {
			case <-pongs:
			default:
			}
			if t.write(ctx, ws, "ping") != nil {
				return
			}
			timer := time.NewTimer(t.opts.PongTimeout)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-pongs:
				timer.Stop()
			case <-timer.C:
				return
			}
		}
	}()
	defer func() { cancel(); closeRelaySocket(ws); <-done }()
	for {
		var raw string
		if err := websocket.Message.Receive(ws, &raw); err != nil {
			return err
		}
		if raw == "pong" {
			select {
			case pongs <- struct{}{}:
			default:
			}
			continue
		}
		if raw == "ping" {
			if err := t.write(ctx, ws, "pong"); err != nil {
				return err
			}
			continue
		}
		var f struct {
			Type        TransportEventKind `json:"type"`
			SlotID      string             `json:"slot_id"`
			EnvelopeID  string             `json:"envelope_id"`
			Ciphertext  string             `json:"ciphertext"`
			CreatedAt   string             `json:"created_at"`
			PairingCode string             `json:"pairing_code"`
			ClientBlob  string             `json:"client_blob"`
			Code        string             `json:"code"`
			Message     string             `json:"message"`
			Seq         uint64             `json:"seq"`
			HeadSeq     uint64             `json:"head_seq"`
			EarliestSeq uint64             `json:"earliest_seq"`
			UpToSeq     uint64             `json:"up_to_seq"`
		}
		if err := json.Unmarshal([]byte(raw), &f); err != nil {
			if !t.emit(ctx, TransportEvent{Kind: TransportEventError, ErrorCode: "invalid_frame", ErrorMessage: "invalid relay JSON frame"}) {
				return ctx.Err()
			}
			continue
		}
		event := TransportEvent{Kind: f.Type, SlotID: f.SlotID, EnvelopeID: f.EnvelopeID, Ciphertext: f.Ciphertext, CreatedAt: f.CreatedAt, PairingCode: f.PairingCode, ClientBlob: f.ClientBlob, ErrorCode: f.Code, ErrorMessage: f.Message, Seq: f.Seq, HeadSeq: f.HeadSeq, EarliestSeq: f.EarliestSeq, UpToSeq: f.UpToSeq}
		if !t.emit(ctx, event) {
			return ctx.Err()
		}
	}
}

var _ RemoteTransport = (*RelayWSTransport)(nil)
