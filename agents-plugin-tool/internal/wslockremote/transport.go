package wslockremote

import "context"

// Opener opens a transfer channel without consuming another operation's replies.
type Opener interface {
	Open(ctx context.Context, kind string, argv []string, path string) (*Channel, error)
}

// ControlOpener opens a transfer channel from a ControlOpen envelope
// (for example tar_pull carrying Excludes or Includes).
type ControlOpener interface {
	OpenControl(ctx context.Context, req Control) (*Channel, error)
}

// OpenOptions sizes a transfer channel before its ControlOpen is sent, so
// frames delivered by readLoop ahead of the asynchronous ControlOpened reply
// never exceed the channel's bounds. Zero values keep DefaultWindow.
type OpenOptions struct {
	// RecvWindow raises this side's receive allowance (tar_pull receiver).
	RecvWindow int
	// SendWindow raises this side's send-credit cap (tar_push sender); the
	// peer's FrameCredit grant supplies the extra credit itself.
	SendWindow int
	// Stats registers a buffered ControlTransferStats slot for the channel.
	Stats bool
}

// Opened is a negotiated transfer channel. Reply is the peer's ControlOpened
// envelope. Stats is nil unless OpenOptions.Stats was set; it receives at most
// one sample. Release unregisters the stats slot and is idempotent; late
// ControlTransferStats frames are still claimed and dropped by Route.
type Opened struct {
	Channel *Channel
	Reply   Control
	Stats   <-chan TransferStats
	release func()
}

// Release unregisters the stats slot; safe on nil and repeated calls.
func (o *Opened) Release() {
	if o != nil && o.release != nil {
		o.release()
		o.release = nil
	}
}

// ReplyOpener opens a transfer channel and returns the negotiated reply.
// Openers without it are legacy: callers fall back to Open/OpenControl with
// an uncompressed stream and DefaultWindow.
type ReplyOpener interface {
	OpenControlWithReply(ctx context.Context, req Control, opts OpenOptions) (*Opened, error)
}

// ControlTransport carries control framing and transfer channels. The owner
// remains the sole reader of Conn.Controls and routes opened replies to Route;
// drivers must not start a competing control reader.
type ControlTransport interface {
	Opener
	SendControl(Control) error
}

// SendControl shares the existing mux with Open's transfer channels.
func (r *OpenRouter) SendControl(m Control) error { return r.conn.SendControl(m) }

var (
	_ ControlTransport = (*OpenRouter)(nil)
	_ ControlOpener    = (*OpenRouter)(nil)
	_ ReplyOpener      = (*OpenRouter)(nil)
)
