package execjob

import "encoding/json"

const (
	RemoteCleanupAcked        = "acked"
	RemoteCleanupNeverStarted = "never_started"
)

// RemoteCleanupProven requires a terminal remote row and an explicit proof.
// Unknown values, legacy rows and running jobs remain fail-closed.
func (r HostedJobRow) RemoteCleanupProven() bool {
	return r.Terminal() && r.LockProfile != "" && r.LockDomain != "" &&
		(r.RemoteCleanupState == RemoteCleanupAcked || r.RemoteCleanupState == RemoteCleanupNeverStarted)
}

// RecordRemoteCleanup consumes a terminal controller wake. Running rows carry
// proof into their existing terminal write; late acknowledgements update the
// terminal row once. It never interprets payload output as containment proof.
func (h *Hosted) RecordRemoteCleanup(profile, lane, domain string, remote json.RawMessage) error {
	var proof struct {
		Acknowledged bool   `json:"cleanup_acknowledged"`
		State        string `json:"cleanup_state"`
	}
	if json.Unmarshal(remote, &proof) != nil {
		return nil
	}
	state := ""
	if proof.Acknowledged {
		state = RemoteCleanupAcked
	} else if proof.State == RemoteCleanupNeverStarted {
		state = RemoteCleanupNeverStarted
	}
	if state == "" {
		return nil
	}
	h.remoteCleanupMu.Lock()
	defer h.remoteCleanupMu.Unlock()
	h.mu.Lock()
	for _, j := range h.jobs {
		if profile == "" || j.row.LockDomain != domain || j.row.LockLane != lane || j.row.LockProfile != profile {
			continue
		}
		// Acked is the stronger proof; a retry must never downgrade it.
		if j.row.RemoteCleanupState == RemoteCleanupAcked {
			state = RemoteCleanupAcked
		}
		if j.row.RemoteCleanupState == state {
			terminal := j.row.Terminal()
			h.mu.Unlock()
			// An unchanged acknowledgement is I/O-free unless its write failed.
			j.saveMu.Lock()
			failed := j.saveErr != nil
			j.saveMu.Unlock()
			if terminal && failed {
				h.mu.Lock()
				row, rev := h.snapLocked(j)
				h.mu.Unlock()
				if err := h.save(j, row, rev); err != nil {
					return err
				}
				h.runningChanged()
				return nil
			}
			return nil
		}
		previous := j.row.RemoteCleanupState
		j.row.RemoteCleanupState = state
		terminal := j.row.Terminal()
		j.remoteCleanupPending = terminal
		row, rev := h.snapLocked(j)
		h.mu.Unlock()
		if terminal {
			if err := h.save(j, row, rev); err != nil {
				h.mu.Lock()
				j.row.RemoteCleanupState = previous
				j.remoteCleanupPending = false
				h.mu.Unlock()
				return err
			}
		}
		h.mu.Lock()
		j.remoteCleanupPending = false
		h.mu.Unlock()
		h.runningChanged()
		return nil
	}
	h.mu.Unlock()
	return nil
}

// syncRemoteCleanupProofs pins proof for precisely the retained terminal rows.
// The projector's bounded transient wake cache is not durable authority.
func (h *Hosted) syncRemoteCleanupProofs() {
	if sink, ok := h.opts.Locks.(interface{ SetRemoteCleanupProofs([]HostedJobRow) }); ok {
		h.mu.Lock()
		rows := make([]HostedJobRow, 0)
		for _, j := range h.jobs {
			if !j.remoteCleanupPending && j.row.RemoteCleanupProven() {
				rows = append(rows, j.row)
			}
		}
		h.mu.Unlock()
		sink.SetRemoteCleanupProofs(rows)
	}
}
