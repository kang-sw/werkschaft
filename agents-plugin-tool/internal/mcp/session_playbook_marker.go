package mcp

import (
	"github.com/kang-sw/devenv/internal/wsagent"
)

// The render playbook marker is forensic metadata outside recordParts stored in
// sessions.db's playbook column (legacy split files carry it in playbook.json
// and are imported on demand by ensureKey). writeParts never touches it, and
// only row deletion or a failed claim removes it.
const playbookMarkerName = "playbook.json"

// playbookMarker is the playbook marker's JSON payload shape.
type playbookMarker struct {
	Playbook string `json:"playbook"`
}

// writePlaybookMarker records the playbook that minted key. It runs
// right after the mint, before the key is handed out.
func (s *sessionStore) writePlaybookMarker(key, playbook string) error {
	return s.writePlaybookColumnMarker("playbook", key, playbook)
}

// playbookMarkerOf returns the playbook that minted key; ok is
// false for an unmarked key or an unreadable marker.
func (s *sessionStore) playbookMarkerOf(key string) (string, bool) {
	return s.readPlaybookColumnMarker("playbook", key)
}

// callerPlaybookStem prefers a runner record, then ordinary render metadata,
// then the existing sub-lead marker.
func (s *Server) callerPlaybookStem(key string, rec wsagent.Record, recFound bool) string {
	if recFound && rec.Playbook != "" {
		return rec.Playbook
	}
	if stem, ok := s.sessions.playbookMarkerOf(key); ok {
		return stem
	}
	stem, _ := s.sessions.subleadPlaybook(key)
	return stem
}

// verifiedPlaybookStem returns the server-verified playbook stem for
// privilege-gating checks (such as review.receipt verdict: "routed_skip").
// Unlike callerPlaybookStem (which also reflects display-only
// ParsePlaybookMeta metadata from raw agent.spawn prompts), it trusts only a
// daemon agent record launched via server-side inline playbook rendering
// (rec.PlaybookVerified) or, when no daemon agent record exists for key, a
// server-minted playbook.render session key (sessions.playbookMarkerOf).
func (s *Server) verifiedPlaybookStem(key string, rec wsagent.Record, recFound bool) string {
	if recFound {
		if rec.PlaybookVerified && rec.Playbook != "" {
			return rec.Playbook
		}
		return ""
	}
	if s.sessions == nil {
		return ""
	}
	if stem, ok := s.sessions.playbookMarkerOf(key); ok {
		return stem
	}
	return ""
}
