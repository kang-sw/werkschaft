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
	jobs := h.hud.domains[domain]
	if domain == "" {
		// Preserve legacy empty-domain matching; real lock wakes use the index.
		jobs = h.jobs
	}
	for _, j := range jobs {
		if profile == "" || j.row.LockDomain != domain || j.row.LockLane != lane || j.row.LockProfile != profile {
			continue
		}
		// Acked is the stronger proof; a retry must never downgrade it.
		if j.row.RemoteCleanupState == RemoteCleanupAcked {
			state = RemoteCleanupAcked
		}
		if j.row.RemoteCleanupState == state && (!j.row.Terminal() || !j.remoteCleanupPending) {
			h.mu.Unlock()
			return nil
		}
		j.row.RemoteCleanupState = state
		j.remoteCleanupPending = true
		h.hudProofChangedLocked(j)
		h.hudAppendLocked(h.hudIdentityLocked(j))
		terminal := j.row.Terminal()
		var row HostedJobRow
		var rev uint64
		if terminal {
			row, rev = h.snapLocked(j)
		}
		h.mu.Unlock()
		// Publish the pending row before a wake can populate transient proof.
		h.runningChanged()
		if terminal {
			// save opens the gate only after a successful terminal Put. Keep the
			// candidate on failure so an identical acknowledgement can retry.
			return h.save(j, row, rev)
		}
		return nil
	}
	h.mu.Unlock()
	return nil
}

// syncRemoteCleanupProofs pins commit eligibility for every retained remote row.
// The projector's bounded transient wake cache is not durable authority.
func (h *Hosted) syncRemoteCleanupProofs() {
	sink, ok := h.opts.Locks.(interface{ SetRemoteCleanupProofs([]HostedJobRow) })
	if !ok {
		h.mu.Lock()
		clear(h.hud.proofDirty)
		h.mu.Unlock()
		return
	}
	h.mu.Lock()
	if h.hud.proofSeeded && len(h.hud.proofDirty) == 0 {
		h.mu.Unlock()
		return
	}
	delta, incremental := h.opts.Locks.(RemoteCleanupDeltaSink)
	incremental = incremental && h.hud.proofSeeded
	var rows []HostedJobRow
	var removed []string
	appendRow := func(j *hostedJob) {
		row := j.row
		// Pending Put is never durable proof, even if a controller wake
		// already exposed an acknowledgement in the transient cache.
		if j.remoteCleanupPending {
			row.RemoteCleanupState = ""
		}
		rows = append(rows, row)
	}
	if incremental {
		for domain := range h.hud.proofDirty {
			if j := h.hud.remote[domain]; j != nil {
				appendRow(j)
			} else {
				removed = append(removed, domain)
			}
		}
	} else {
		for _, j := range h.hud.remote {
			appendRow(j)
		}
	}
	clear(h.hud.proofDirty)
	h.hud.proofSeeded = true
	h.mu.Unlock()
	if incremental {
		delta.UpdateRemoteCleanupProofs(rows, removed)
	} else {
		sink.SetRemoteCleanupProofs(rows)
	}
}
