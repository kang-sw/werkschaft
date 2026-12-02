package wsholdergo

func validateSize(rows, cols int) error {
	// COORD on Windows is signed 16-bit; keep one portable wire bound.
	if rows < 1 || rows > 32767 || cols < 1 || cols > 32767 {
		return bad("rows and cols must be 1..32767")
	}
	return nil
}

func (s *Service) resize(conn *serverConn, id string, epoch uint64, rows, cols int) error {
	if !holderKind(s.endpoint.Kind).isPTY() {
		return refusal("unsupported_operation", "Core does not support resize")
	}
	if err := validateSize(rows, cols); err != nil {
		return err
	}
	s.mu.Lock()
	c, err := s.writableLocked(conn, id, epoch)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	p, state := c.proc, c.state
	s.mu.Unlock()
	if state != "running" {
		return refusal("not_running", "PTY child is not running")
	}
	resizer, ok := p.(ProcessResizer)
	if !ok {
		return refusal("unsupported_operation", "process does not support resize")
	}
	return resizer.Resize(rows, cols)
}
