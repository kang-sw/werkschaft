package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestPrepareCoreRemovedRulesReachable(t *testing.T) {
	r := newPrepareRig(t)
	s, key := r.s, r.key
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	setPrepareConfig(t, s, key, wsconfig.ItemWorkflowWhiteboardEnabled, "on")
	setPrepareConfig(t, s, key, wsconfig.ItemWorkflowTrackerEnabled, "on")
	manual := catalogResponseText(t, s.handleWorkflowManual(nil, map[string]any{"session_key": key}))
	if !strings.Contains(manual, "# Workflow Core") {
		t.Fatal("fixture did not select the core")
	}
	// Unlock via the actual prepare handler before inspecting the canonical
	// playbook through dispatch, rather than bypassing the admission gate.
	r.selector(prepareReplies(`{"intent_status":"ALLOW","rule_ids":[],"step_bundle_ids":[],"unlock_tools":["playbook.read"],"situational_note":""}`))
	r.call(t, map[string]any{"intent": "Inspect the full lead-workflow-manual using playbook.read."})
	canonical := toolText(t, callToolOnce(t, s, 2, "playbook.read", map[string]any{"session_key": key, "name": workflowManualPlaybookName}))
	if strings.Contains(canonical, "# Workflow Core") || !strings.Contains(canonical, "# Workflow Manual") {
		t.Fatal("explicit read must retain the canonical manual")
	}
	// Render the complete canonical manual independently of the palette and
	// its part collector. The finish pass prepends the evidence posture and
	// injects resolved worktree profiles into Git; raw playbook.read omits
	// those root-dependent additions. Use the identical session/root/knobs.
	root, err := s.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	finished, skeptical, err := s.renderManualBody(nil, root, key, true, s.sessionConfigOptions(key), &resolver)
	if err != nil {
		t.Fatal(err)
	}
	finished, err = s.finishManualBody(finished, key, s.root, s.rootIsPlain(s.root), skeptical, nil)
	if err != nil {
		t.Fatal(err)
	}
	finalizedParts := map[string]bool{workflowManualPlaybookName: true, "wsflow-git-and-worktree": true}
	p := mustPreparePalette(t, s, key)
	for _, id := range []string{"ticket-section", "delegate-section", "run-section", "risk-rubric", "review-section", "command-syntax", "alerts-and-peers", whiteboardPlaybookName, trackerPlaybookName} {
		if !p.hasRule(id) {
			t.Fatalf("canonical palette lost rule %s", id)
		}
	}
	// Each removed part/chunk is requested separately so budget truncation
	// cannot hide a missing rule. Every part must match the independently
	// finished canonical manual and the actual wire response. Untransformed
	// procedures must additionally match the raw canonical playbook.read.
	checked := 0
	for _, id := range p.PartOrder {
		part := p.Parts[id]
		if strings.Contains(id, "#") {
			// Separate playbooks are not parts of the canonical manual.
			continue
		}
		if strings.Contains(manual, part.Text) {
			continue
		}
		if !strings.Contains(finished, part.Text) {
			t.Fatalf("palette part %s is not verbatim in the finished canonical manual", id)
		}
		parent := part.ParentID
		if parent == "" {
			parent = id
		}
		if !finalizedParts[parent] && !strings.Contains(canonical, part.Text) {
			t.Fatalf("palette part %s is not verbatim in the canonical read", id)
		}
		reply, err := json.Marshal(PrepareSelectorOutput{IntentStatus: PrepareIntentAllow, RuleIDs: []string{id}, StepBundleIDs: []string{}, UnlockTools: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		r.selector(func(context.Context, int, PrepareAttemptRequest) (string, error) { return string(reply), nil })
		out := r.call(t, map[string]any{"intent": "Read the canonical procedure for " + id + ".", "force_redeliver": true})
		if out.IntentStatus != PrepareIntentAllow || out.Truncated || len(out.RulesVerbatim) != 1 || out.RulesVerbatim[0].ID != id || out.RulesVerbatim[0].Text != part.Text {
			t.Fatalf("prepare failed verbatim delivery of %s", id)
		}
		checked++
	}
	if checked < 7 {
		t.Fatalf("only %d removed parts exercised", checked)
	}
	t.Logf("delivered %d removed canonical parts verbatim through prepare", checked)
}
