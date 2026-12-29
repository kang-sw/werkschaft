package mcp

import (
	"fmt"
	"io/fs"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// leadCoreManualParts is separate from the canonical includes. In particular,
// prepare's palette and explicit playbook.read must retain every full rule.
func leadCoreManualParts(whiteboardOn, sidecar, trackerOn, peersOn bool) []string {
	parts := []string{"core-invariants", "user-preferences", "core-calling"}
	if whiteboardOn {
		part := "core-whiteboard"
		if sidecar {
			part = "core-whiteboard-execute"
		}
		parts = append(parts, part)
	}
	if trackerOn {
		parts = append(parts, "core-tracker")
	}
	if peersOn {
		parts = append(parts, "core-peers")
	}
	return parts
}

// leadCorePeersEnabled reports whether a top-level lead can reach either
// family named by the core-peers trigger: hosted peers or command cards.
// The FRESH sentinel has no record yet, so it is judged as the top-level lead
// it is about to become.
func (s *Server) leadCorePeersEnabled(key string) bool {
	entry, found := s.lookupSession(key)
	if !found {
		entry = sessionEntry{scope: roleLead}
	}
	snapshot := s.livePrepareEligibilitySnapshot(key, entry, true)
	for _, name := range []string{"session.request_hire", "session.roster", registerUserCommandTool} {
		if s.sessionToolEligibility(snapshot, name).Eligible {
			return true
		}
	}
	return false
}

func (s *Server) renderLeadCoreBody(rsrcRoot fs.FS, key string, topLevelLead bool, knobOpts wsconfig.Options, knobResolver *wsconfig.Resolver) (string, bool, error) {
	fail := func(err error) (string, bool, error) {
		return "", false, fmt.Errorf("workflow_manual: %w", err)
	}
	lookup, err := buildOverrideLookupForOptions(s, key, knobOpts)
	if err != nil {
		return fail(err)
	}
	lang, err := knobResolver.Get(key, wsconfig.ItemWorkflowLang)
	if err != nil {
		return fail(err)
	}
	skeptical, _ := knobResolver.Get(key, wsconfig.ItemWorkflowSkepticalPosture)
	profile := ""
	if topLevelLead {
		profile, err = s.resolvedPlaybookProfile(knobResolver, key)
		if err != nil {
			return fail(err)
		}
	}
	whiteboard, err := s.whiteboardEnabled(knobResolver, key)
	if err != nil {
		return fail(err)
	}
	tracker, err := s.trackerEnabled(knobResolver, key)
	if err != nil {
		return fail(err)
	}
	if !topLevelLead {
		whiteboard, tracker = false, false
	}
	peers := topLevelLead && s.leadCorePeersEnabled(key)
	parts := leadCoreManualParts(whiteboard, s.sidecarLeadPrompt(key), tracker, peers)
	body, _, err := renderPlaybookBodyWithManualParts(s, nil, parts, key, profile, rsrcRoot, workflowManualPlaybookName, "", nil, knobOpts, "", "", lang.Value, lookup, "", true)
	if err != nil {
		return fail(err)
	}
	return body, skeptical.Value != "off", nil
}
