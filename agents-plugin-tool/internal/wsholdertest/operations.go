package wsholdertest

import "github.com/kang-sw/devenv/internal/wsholder"

func (h *Host) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	c := h.Client(id)
	if c == nil {
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}
	return c.Spawn(spec)
}
func (h *Host) Input(id string, b []byte, eof bool) error {
	c := h.Client(id)
	if c == nil {
		return wsholder.ErrDetached
	}
	return c.Input(b, eof)
}
func (h *Host) Status(id string) (wsholder.AttachInfo, error) {
	c := h.Client(id)
	if c == nil {
		return wsholder.AttachInfo{}, wsholder.ErrDetached
	}
	return c.Status()
}
func (h *Host) Replay(id string) error { return h.ReplayFrom(id, 0) }
func (h *Host) ReplayFrom(id string, n uint64) error {
	c := h.Client(id)
	if c == nil {
		return wsholder.ErrDetached
	}
	_, _, err := c.Replay(n)
	return err
}
func (h *Host) Resize(id string, r, c int) error {
	conn := h.Client(id)
	if conn == nil {
		return wsholder.ErrDetached
	}
	return conn.Resize(r, c)
}
func (h *Host) RequestStop(id string) error {
	c := h.Client(id)
	if c == nil {
		return wsholder.ErrDetached
	}
	return c.Stop()
}
func (h *Host) CaptureNote(id, text string) (bool, error) {
	c := h.Client(id)
	if c == nil {
		return false, wsholder.ErrDetached
	}
	return c.CaptureNote(text)
}
