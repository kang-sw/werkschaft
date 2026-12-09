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
)
