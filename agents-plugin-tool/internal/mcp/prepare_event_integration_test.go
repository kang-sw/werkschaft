package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestPrepareEventTimeAndActiveNotesCodeModeStateIdentity(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	seedPrepareEventNotes(t, s)
	if s.hostedSessionKey() != "" || s.effectivePrepareMode(key) != PrepareModeEnforce {
		t.Fatal("fixture needs an ordinary effective-enforce connection")
	}
	args := map[string]any{"session_key": key}
	manual := catalogResponseText(t, s.handleWorkflowManual(nil, args))
	parts, err := s.renderWorkflowManualParts(args, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(parts.static, "# Workflow Core") || !strings.Contains(manual, "# Workflow Core") {
		t.Fatal("actual handler did not deliver the active core render")
	}
	state := catalogResponseText(t, s.handleWorkflowState(nil, args))
	start := strings.Index(parts.static, "<tool-catalog ")
	end := strings.Index(parts.static, "</tool-catalog>")
	if start < 0 || end < start {
		t.Fatal("static manual did not contain a literal catalog")
	}
	block := parts.static[start : end+len("</tool-catalog>")]
	if strings.Count(parts.static, block) != 1 || strings.Count(state, block) != 1 || strings.Count(state, "<tool-catalog ") != 1 {
		t.Fatal("manual.static and workflow_state must carry exactly the same catalog once")
	}
	// workflow_manual puts this exact block before Session State;
	// workflow_state puts it after Session State. Exclude only that one block
	// and its insertion separator, preserving every remaining suffix byte.
	withoutCatalog := strings.Replace(state, "\n\n"+block, "", 1)
	at := strings.Index(manual, "## Session State\n")
	if at < 0 || withoutCatalog != manual[at:] {
		t.Fatal("session-state and notes bytes differ after excluding the identical catalog")
	}
	notes := s.sessionNotesBlock(key, s.root).Text
	if !strings.Contains(notes, "fixture.machine") || strings.Contains(notes, "fixture.repo") || strings.Contains(notes, "fixture.clone") || strings.Contains(notes, "fixture.worktree") {
		t.Fatal("actual fixture did not narrow ambient delivery to machine notes")
	}
	if !strings.HasSuffix(withoutCatalog, notes+"\n") {
		t.Fatal("state did not retain the actual machine notes")
	}
}

func TestPrepareEventTimeAndActiveNotesWarnCapable(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,workflow_manual,workflow_state,fs.read"))
	enableCatalogMode(t, s, key)
	seedPrepareEventNotes(t, s)
	args := map[string]any{"session_key": key}
	setPrepareMode(t, s, key, PrepareModeOff, wsconfig.ScopeGlobal)
	catalogResponseText(t, s.handleWorkflowManual(nil, args)) // Spend legacy one-shot notices.
	canonical, err := s.renderWorkflowManualParts(args, true)
	if err != nil {
		t.Fatal(err)
	}
	setPrepareMode(t, s, key, PrepareModeWarn, wsconfig.ScopeGlobal)
	entry, found := s.lookupSession(key)
	snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
	if s.effectivePrepareMode(key) != PrepareModeWarn || !s.sessionToolEligibility(snapshot, "do").Eligible || !s.sessionToolEligibility(snapshot, "prepare").Eligible {
		t.Fatal("warn fixture degraded or lacks preparation capability")
	}
	actual := catalogResponseText(t, s.handleWorkflowManual(nil, args))
	parts, err := s.renderWorkflowManualParts(args, true)
	if err != nil {
		t.Fatal(err)
	}
	// The canonical body is mode-blind. The inner catalog's legacy envelope
	// projection is independently mode-specific, and stays in the real output.
	body, _, hasCatalog := strings.Cut(parts.static, "\n\n<tool-catalog ")
	want, _, canonicalCatalog := strings.Cut(canonical.static, "\n\n<tool-catalog ")
	if !hasCatalog || !canonicalCatalog || body != want || parts.volatile != canonical.volatile || !strings.Contains(actual, body) || strings.Contains(actual, "# Workflow Core") {
		t.Fatal("capable warn changed canonical body or ambient context")
	}
	state := catalogResponseText(t, s.handleWorkflowState(nil, args))
	for _, layer := range []string{"machine", "repo", "clone", "worktree"} {
		if !strings.Contains(actual, "fixture."+layer) || !strings.Contains(state, "fixture."+layer) {
			t.Fatalf("capable warn lost %s notes", layer)
		}
	}
}
