package mcp

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// effectivePrepareMode is the common admission/rendering decision. Stored
// configuration stays untouched; all enforce/warn consumers use this result.
func (s *Server) effectivePrepareMode(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		key = s.connectionSessionKey()
	}
	configured := s.prepareMode(key)
	if configured == PrepareModeOff {
		return configured
	}
	entry, found := s.lookupSession(key)
	mode, _ := s.effectivePrepareModeFor(s.livePrepareEligibilitySnapshot(key, entry, found), configured)
	return mode
}

// effectivePrepareModeFor also supplies handlePrepare's model-visible
// degradation diagnostic. Live gate, latch, reset, and render consumers must
// reuse it; pending mints resolve only enforce intent via preparePolicyModeFor.
func (s *Server) effectivePrepareModeFor(snapshot prepareEligibilitySnapshot, configured string) (string, string) {
	if configured == PrepareModeOff {
		return configured, ""
	}
	if diagnostic := s.prepareCapabilityDiagnostic(snapshot); diagnostic != "" {
		return PrepareModeOff, diagnostic
	}
	return s.preparePolicyModeFor(snapshot, configured)
}

// preparePolicyModeFor resolves enforce intent, including for a pending mint
// before the daemon can expose its live read/scratch binding. It grants no
// availability: live admission always uses effectivePrepareModeFor above.
func (s *Server) preparePolicyModeFor(snapshot prepareEligibilitySnapshot, configured string) (string, string) {
	if configured != PrepareModeEnforce && configured != PrepareModeWarn {
		return configured, ""
	}
	reason := ""
	switch {
	case s.prepareExemptConnection(snapshot):
		reason = "exempt_helper"
	case !s.codeModeEnabledForKey(snapshot.key) || !s.resolveCodeMode(snapshot.key):
		reason = "code_mode_off"
	case s.codeModeBypassConnection() || s.codeModeBypassEntry(snapshot.entry):
		reason = "code_mode_bypass"
	case !s.sessionToolEligibility(snapshot, "do").Eligible:
		reason = "do_ineligible"
	case !s.sessionToolPolicyEligibilityForDispatch(snapshot, prepareTool, false).Eligible:
		reason = "prepare_ineligible"
	}
	if reason == "" {
		return configured, ""
	}
	return PrepareModeShadow, fmt.Sprintf("prepare.mode=%s degraded to shadow: %s; legacy tools remain available.", configured, reason)
}

// Single-purpose helpers keep their narrow workflows. Identity markers and
// recorded profiles only exempt them from prepare; they never add eligibility.
func (s *Server) prepareExemptConnection(snapshot prepareEligibilitySnapshot) bool {
	if pending := s.sessions.pendingPrepare; pending != nil && snapshot.key == pending.key {
		return pending.exempt
	}
	if s.routerExplore || snapshot.entry.companionRole != "" || snapshot.ck.Board.SidecarMarked ||
		snapshot.ck.Board.ExplorerMarked || len(snapshot.support) > 0 {
		return true
	}
	if rec, ok, _ := s.callerRecord(snapshot.key); ok {
		if wsagent.PrepareExemptProfile(rec.Profile) || wsagent.PrepareExemptProfile(rec.Playbook) {
			return true
		}
	}
	if snapshot.key != "" {
		if playbook, ok := s.sessions.playbookMarkerOf(snapshot.key); ok {
			return wsagent.PrepareExemptProfile(playbook)
		}
	}
	return false
}
