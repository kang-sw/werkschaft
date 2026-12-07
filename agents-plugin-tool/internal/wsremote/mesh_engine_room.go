package wsremote

import "errors"

// The gate is immutable and safe to consult while Store.mu is held.
func (e *MeshEngine) roomHostLabel(host string) string {
	if g := e.gate.Load(); g != nil {
		if p, ok := g.peers[host]; ok && p.label != "" {
			return p.label
		}
	}
	return host
}

func (e *MeshEngine) roomAdmission(err error) error {
	var refused *Error
	if errors.As(err, &refused) {
		e.bridge.warn("remote mesh refused a room envelope: " + string(refused.Code))
		return nil
	}
	return err
}
