package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"
)

type localDrawerConn struct{ out chan []byte }

// LocalDirectTransport trusts only callers of the localhost socket adapter.
// All state is ephemeral; the bridge outbox remains the durable authority.
type LocalDirectTransport struct {
	mu          sync.Mutex
	conns       map[string]*localDrawerConn
	owners      map[string]map[string]bool
	pending     map[uint64]string
	frames      chan TransportEvent
	stop        chan struct{}
	writers     sync.WaitGroup
	closeOnce   sync.Once
	closed      bool
	connectedAt time.Time
	generation  uint64
}

func NewLocalDirectTransport() *LocalDirectTransport {
	return &LocalDirectTransport{conns: map[string]*localDrawerConn{}, owners: map[string]map[string]bool{}, pending: map[uint64]string{}, frames: make(chan TransportEvent, 1024), stop: make(chan struct{}), connectedAt: time.Now()}
}

func (t *LocalDirectTransport) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return ErrClosed
	}
	return nil
}
func (t *LocalDirectTransport) Frames() <-chan TransportEvent { return t.frames }
func (t *LocalDirectTransport) Status() TransportStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	state := ConnConnected
	if t.closed {
		state = ConnDisconnected
	}
	return TransportStatus{State: state, ConnectedAt: t.connectedAt}
}
func (t *LocalDirectTransport) Health(ctx context.Context) (TransportHealth, error) {
	if err := ctx.Err(); err != nil {
		return TransportHealth{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return TransportHealth{}, ErrClosed
	}
	return TransportHealth{HealthOK: true, AuthOK: true, Protocol: "local_only"}, nil
}

func (t *LocalDirectTransport) Close() error {
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		close(t.stop)
		for id := range t.conns {
			t.detach(id)
		}
		t.mu.Unlock()
		t.writers.Wait()
		close(t.frames)
	})
	return nil
}

// detach removes ownership with the socket, allowing another persisted drawer
// to adopt a conversation after all of its prior owners have gone away.
func (t *LocalDirectTransport) detach(id string) {
	if conn := t.conns[id]; conn != nil {
		close(conn.out)
		delete(t.conns, id)
	}
	for conv, owners := range t.owners {
		delete(owners, id)
		if len(owners) == 0 {
			delete(t.owners, conv)
		}
	}
}

func (t *LocalDirectTransport) Attach(connID string) (<-chan []byte, func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	conn := &localDrawerConn{out: make(chan []byte, 128)}
	if t.closed || connID == "" {
		close(conn.out)
		return conn.out, func() {}
	}
	t.detach(connID)
	t.conns[connID] = conn
	t.generation++
	return conn.out, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.conns[connID] == conn {
			t.detach(connID)
		}
	}
}

// attachmentGeneration lets replay observe an attach even if another wake
// reaches the bridge before NotifyLocalAttached.
func (t *LocalDirectTransport) attachmentGeneration() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

func (t *LocalDirectTransport) ConnectedCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.conns)
}

func (t *LocalDirectTransport) sendRaw(id string, raw []byte) {
	conn := t.conns[id]
	if conn == nil {
		return
	}
	select {
	case conn.out <- append([]byte(nil), raw...):
	default:
		t.detach(id)
	}
}

func (t *LocalDirectTransport) BroadcastRaw(raw []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id := range t.conns {
		t.sendRaw(id, raw)
	}
}

func (t *LocalDirectTransport) Send(ctx context.Context, env TransportEnvelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sendLocked(env)
}

// sendGeneration admits replay only while the drain's attachment snapshot is current.
func (t *LocalDirectTransport) sendGeneration(ctx context.Context, env TransportEnvelope, generation uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.generation != generation {
		return fmt.Errorf("wsremote: local attachment changed during replay")
	}
	return t.sendLocked(env)
}

func (t *LocalDirectTransport) sendLocked(env TransportEnvelope) error {
	if t.closed {
		return ErrClosed
	}
	if env.Kind != "" && env.Kind != TransportSendEnvelope {
		return fmt.Errorf("wsremote: local transport only sends envelopes")
	}
	if len(t.conns) == 0 {
		return fmt.Errorf("wsremote: no local connection")
	}
	if env.Seq > 0 {
		for _, conn := range t.conns {
			if len(conn.out) == cap(conn.out) {
				return fmt.Errorf("wsremote: local replay waiting for delivery ACK")
			}
		}
	}
	for id := range t.conns {
		t.sendRaw(id, []byte(env.Ciphertext))
	}
	if len(t.conns) == 0 {
		return fmt.Errorf("wsremote: no local connection accepted the envelope")
	}
	if env.Seq > 0 && env.ConvID != "" {
		t.pending[env.Seq] = env.ConvID
	}
	return nil
}

func (t *LocalDirectTransport) own(conv, id string) {
	if t.owners[conv] == nil {
		t.owners[conv] = map[string]bool{}
	}
	t.owners[conv][id] = true
}

func (t *LocalDirectTransport) SubmitClientFrame(ctx context.Context, connID string, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var f struct {
		Type    string `json:"type"`
		ConvID  string `json:"conv_id"`
		EventID string `json:"event_id"`
		UpToSeq uint64 `json:"up_to_seq"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("wsremote: invalid local JSON frame: %w", err)
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return ErrClosed
	}
	if t.conns[connID] == nil {
		t.mu.Unlock()
		return fmt.Errorf("wsremote: local connection is not attached")
	}
	var events []TransportEvent
	switch f.Type {
	case "ping":
		t.sendRaw(connID, []byte(`{"type":"pong"}`))
	case "message", "claim":
		if f.Type == "claim" && f.ConvID == "" {
			t.mu.Unlock()
			return fmt.Errorf("wsremote: conv_id is required")
		}
		if f.ConvID != "" {
			t.own(f.ConvID, connID)
		}
		if f.Type == "message" {
			events = append(events, TransportEvent{Kind: TransportEventEnvelope, SlotID: LocalDrawerClientID, EnvelopeID: f.EventID, Ciphertext: string(raw), ConvID: f.ConvID, LocalConnID: connID, TrustedLocal: true})
		}
	case "ack":
		if f.ConvID == "" || f.UpToSeq == 0 {
			t.mu.Unlock()
			return fmt.Errorf("wsremote: local ack requires conv_id and positive up_to_seq")
		}
		owners := t.owners[f.ConvID]
		if len(owners) > 0 && !owners[connID] {
			t.mu.Unlock()
			return fmt.Errorf("wsremote: local connection does not own conversation")
		}
		t.own(f.ConvID, connID)
		var seqs []uint64
		for seq, conv := range t.pending {
			if conv == f.ConvID && seq <= f.UpToSeq {
				seqs = append(seqs, seq)
			}
		}
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		for _, seq := range seqs {
			delete(t.pending, seq)
			events = append(events, TransportEvent{Kind: TransportEventLocalAck, SlotID: LocalDrawerClientID, ConvID: f.ConvID, LocalConnID: connID, Seq: seq, UpToSeq: f.UpToSeq, TrustedLocal: true})
		}
		if len(seqs) == 0 {
			// After a restart or reconnect a persisted drawer may ACK before Send
			// replays the row. Seq=0 is a conversation-scoped watermark: the bridge
			// MUST filter durable outbox rows by ConvID and Seq <= UpToSeq before
			// AckOutbox; it must never apply this as a global cumulative ACK.
			events = append(events, TransportEvent{Kind: TransportEventLocalAck, SlotID: LocalDrawerClientID, ConvID: f.ConvID, LocalConnID: connID, UpToSeq: f.UpToSeq, TrustedLocal: true})
		}
	default:
		t.mu.Unlock()
		return fmt.Errorf("wsremote: unsupported local frame type %q", f.Type)
	}
	// Close marks the transport closed under mu before waiting for writers;
	// sends can then wait for capacity without holding the registry mutex.
	t.writers.Add(1)
	t.mu.Unlock()
	defer t.writers.Done()
	for _, event := range events {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.stop:
			return ErrClosed
		case t.frames <- event:
		}
	}
	return nil
}

var _ RemoteTransport = (*LocalDirectTransport)(nil)
