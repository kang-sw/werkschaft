package wsagent

import "strings"

// acpDeadSessionRPC requires a non-success, non-quota response and a
// session-specific diagnostic. Generic internal/parameter errors, auth, quota
// and cancellation stay turn errors.
func acpDeadSessionRPC(code int, message string) bool {
	message = strings.ToLower(message)
	if code == 0 || code == 401 || code == 429 {
		return false
	}
	return strings.Contains(message, "session not found") ||
		strings.Contains(message, "process serving this session exited unexpectedly") ||
		strings.Contains(message, "failed to read session")
}

// acpDeadSessionError is internal to the running daemon: no wire or record
// shape changes. prompt retains accepted input until the logical turn commits.
type acpDeadSessionError struct {
	message    string
	promptOpen bool
	replayed   bool
	mapper     *acpMapper
	inputs     map[string]string
	inputOrder []string
	recovered  []string
}

func (e *acpDeadSessionError) Error() string { return e.message }

// A dead ACP binding is the ACP form of missing native history.
func (e *acpDeadSessionError) As(target any) bool {
	if p, ok := target.(**missingNativeSessionError); ok {
		*p = &missingNativeSessionError{cause: e}
		return true
	}
	return false
}

// A holder write may fail after its response invalidated the session, but
// before the loop consumes Fatal. Read lazily so promptDropped can remove
// input that the caller has already put back on its queue.
func (e *acpDeadSessionError) acceptedInput() []string {
	if e.mapper == nil {
		return nil
	}
	e.mapper.mu.Lock()
	defer e.mapper.mu.Unlock()
	out := append([]string(nil), e.recovered...)
	for _, id := range e.inputOrder {
		if text := e.inputs[id]; text != "" {
			out = append(out, text)
		}
	}
	return out
}

func deadACPFailure(proc Process) *acpDeadSessionError {
	p, ok := proc.(*acpProcess)
	if !ok {
		return nil
	}
	p.m.mu.Lock()
	defer p.m.mu.Unlock()
	return p.m.deadSession
}
