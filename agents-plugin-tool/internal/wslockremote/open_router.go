package wslockremote

import (
	"context"
	"errors"
	"sync"
)

// OpenRouter routes opened replies and transfer statistics; the controller remains the sole
// consumer of Conn.Controls and passes every opened reply to Route.
type OpenRouter struct {
	conn    *Conn
	mu      sync.Mutex
	pending map[uint32]chan Control
	stats   map[uint32]chan TransferStats
}

func NewOpenRouter(c *Conn) *OpenRouter {
	return &OpenRouter{conn: c, pending: make(map[uint32]chan Control), stats: make(map[uint32]chan TransferStats)}
}

func (r *OpenRouter) Route(m Control) bool {
	if m.Type == ControlTransferStats {
		r.mu.Lock()
		defer r.mu.Unlock()
		if slot := r.stats[m.Channel]; slot != nil && m.Stats != nil {
			select {
			case slot <- *m.Stats:
			default:
			}
			delete(r.stats, m.Channel) // At most one sample, even if the consumer drains it.
		}
		return true
	}
	if m.Type != ControlOpened {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ack := r.pending[m.Channel]; ack != nil {
		ack <- m
		delete(r.pending, m.Channel)
	}
	return true
}

func (r *OpenRouter) Open(ctx context.Context, kind string, argv []string, path string) (*Channel, error) {
	return r.OpenControl(ctx, Control{Kind: kind, Argv: argv, Path: path})
}

// OpenControl sends a ControlOpen message on a newly allocated transfer channel
// and waits for the peer's ControlOpened reply or channel reset.
func (r *OpenRouter) OpenControl(ctx context.Context, req Control) (*Channel, error) {
	opened, err := r.OpenControlWithReply(ctx, req, OpenOptions{})
	if err != nil {
		return nil, err
	}
	return opened.Channel, nil
}

// OpenControlWithReply installs channel bounds and the stats slot before the
// peer can respond to ControlOpen with data or credit.
func (r *OpenRouter) OpenControlWithReply(ctx context.Context, req Control, opts OpenOptions) (_ *Opened, err error) {
	id := r.conn.NextChannel()
	if id == 0 {
		return nil, errors.New("transfer channels exhausted")
	}
	ch := r.conn.Channel(id)
	ch.reserveRecvWindow(opts.RecvWindow)
	ch.raiseSendCap(opts.SendWindow)
	var slot chan TransferStats
	if opts.Stats {
		slot = make(chan TransferStats, 1)
	}
	release := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if slot != nil && r.stats[id] == slot {
			delete(r.stats, id)
		}
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	ack := make(chan Control, 1)
	r.mu.Lock()
	r.pending[id] = ack
	if slot != nil {
		r.stats[id] = slot
	}
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.pending, id); r.mu.Unlock() }()
	// A reset has no control envelope. Wait on the channel's condition without
	// reading (and stealing) the transfer's first bytes.
	watch, cancel := context.WithCancel(ctx)
	defer cancel()
	reset := make(chan error, 1)
	resetDone := make(chan struct{})
	go func() { defer close(resetDone); reset <- ch.waitReset(watch) }()
	defer func() { cancel(); <-resetDone }()
	req.Type = ControlOpen
	req.Channel = id
	guarded := req.Kind != "tar_pull" && guardFrom(ctx) != nil
	if guarded {
		r.conn.BindSyncGuard(ctx)
		guardFrom(ctx).open(req.Kind)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if err := r.conn.SendControl(req); err != nil {
		return nil, err
	}
	if guarded {
		defer func() {
			if err != nil && ctx.Err() != nil {
				ch.Reset(ctx.Err().Error())
			}
		}()
	}
	select {
	case m := <-ack:
		if m.Error == "missing" && req.Kind == "tar_pull" {
			return nil, ErrFetchMissing
		}
		if m.Error != "" {
			return nil, errors.New(m.Error)
		}
		return &Opened{Channel: ch, Reply: m, Stats: slot, release: release}, nil
	case err := <-reset:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (ch *Channel) waitReset(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() { ch.mu.Lock(); ch.changed.Broadcast(); ch.mu.Unlock() })
	defer stop()
	ch.mu.Lock()
	defer ch.mu.Unlock()
	for ch.reset == nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-ch.conn.Done():
			ch.mu.Unlock()
			err := ch.conn.Err()
			ch.mu.Lock()
			return err
		default:
		}
		ch.changed.Wait()
	}
	return ch.reset
}
