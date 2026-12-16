package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func childListFixture(total, running int) []wsagent.AgentChild {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	children := make([]wsagent.AgentChild, total)
	for i := range children {
		state := wsagent.AgentWaiting
		if i < running {
			state = wsagent.AgentRunning
		} else if i%2 == 0 {
			state = wsagent.AgentClosed
		}
		children[i] = wsagent.AgentChild{
			Address: fmt.Sprintf("id:child-%03d", i), Label: fmt.Sprintf("worker %03d", i),
			State: state, Tier: "pi.small", Authority: wsagent.PermissionReadOnly,
			Model: "m", Effort: "low", Cwd: "/workspace",
			CreatedAt: base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
		}
	}
	return children
}

func TestHostedRestoreBundleCapsInactiveChildren(t *testing.T) {
	t.Parallel()

	children := childListFixture(43, 3)
	// An older waiting child recently settled a turn, so it outranks newer records.
	children[3].Activity = &wsagent.AgentChildActivity{LastActiveAt: "2026-01-02T00:00:00Z"}
	got := renderHostedRestoreBundle("session-key", "restart", sessionRecord{}, children, false)
	_, afterHeading, ok := strings.Cut(got, "<direct-children>\n## Direct Children\n")
	if !ok {
		t.Fatalf("missing <direct-children> section:\n%s", got)
	}
	section, _, ok := strings.Cut(afterHeading, "\n</direct-children>")
	if !ok {
		t.Fatalf("missing </direct-children> closing tag:\n%s", got)
	}
	lines := strings.Split(strings.TrimSpace(section), "\n")
	if len(lines) != 7 || strings.Count(section, "; tier=pi.small; authority=read-only") != 3 || strings.Contains(section, "last=") {
		t.Fatalf("want 3 full rows, 3 names with states and 1 summary, got %q", section)
	}
	if lines[3] != "- id:child-003 (worker 003): waiting" || lines[4] != "- id:child-042 (worker 042): closed" || lines[5] != "- id:child-041 (worker 041): waiting" {
		t.Fatalf("recent child order or format = %q", lines[3:6])
	}
	if lines[6] != "More children (19 closed, 18 waiting). "+fullAgentListHint {
		t.Fatalf("remainder = %q", lines[6])
	}

	compacted := renderHostedRestoreBundle("session-key", "compaction", sessionRecord{}, children, false)
	_, afterCompactionHeading, ok := strings.Cut(compacted, "<direct-children>\n## Direct Children\n")
	if !ok {
		t.Fatalf("compaction missing <direct-children> section:\n%s", compacted)
	}
	compactionSection, _, ok := strings.Cut(afterCompactionHeading, "\n</direct-children>")
	if !ok {
		t.Fatalf("compaction missing </direct-children> closing tag:\n%s", compacted)
	}
	compactionLines := strings.Split(strings.TrimSpace(compactionSection), "\n")
	if len(compactionLines) != 3 || strings.Count(compactionSection, "; tier=pi.small; authority=read-only") != 3 || strings.Contains(compactionSection, "last=") {
		t.Fatalf("compaction want only 3 active rows, got %q", compactionSection)
	}
	for _, unwanted := range []string{"id:child-003", "id:child-042", "id:child-041", "More children", fullAgentListHint} {
		if strings.Contains(compactionSection, unwanted) {
			t.Fatalf("compaction unexpectedly included %q:\n%s", unwanted, compactionSection)
		}
	}
}

func TestAgentListCompactAndFull(t *testing.T) {
	agents := newFakePiAgents()
	agents.agent.children = childListFixture(18, 1)
	agents.agent.children[1].Activity = &wsagent.AgentChildActivity{AwaitingReport: true}
	agents.agent.children[2].Error = "backend failure"
	agents.agent.children[3].State = wsagent.AgentBackground
	agents.agent.children[4].State = wsagent.AgentStarting
	agents.agent.children[5].State = wsagent.AgentIdle
	agents.agent.children[5].Error = "daemon exited"
	agents.agent.children[5].Activity = &wsagent.AgentChildActivity{SettledInterruptError: true, LastActiveAt: "2026-01-02T00:00:00Z"}
	agents.agent.children[6].CreatedAt = ""
	f := agentLeadFixture(t, wsManifests(), agents)
	call := func(args map[string]any) string {
		return callToolWithKey(t, f.server, 2, f.key, "agent.list", args)
	}
	defaultText := call(nil)
	for _, want := range []string{
		"id:child-000  running  pi.small", "id:child-001  waiting  pi.small", "id:child-002  closed  pi.small",
		"id:child-003  background  pi.small", "id:child-004  starting  pi.small",
		"id:child-005 (worker 005)\nid:child-017 (worker 017)", "id:child-009 (worker 009)",
		"More children (2 closed, 1 waiting). Activity time unavailable (1 inactive). " + fullAgentListHint,
	} {
		if !strings.Contains(defaultText, want) {
			t.Errorf("default text lacks %q:\n%s", want, defaultText)
		}
	}
	if strings.Contains(defaultText, "id:child-006") || strings.Contains(defaultText, "daemon exited") || strings.Contains(defaultText, "last report:") || strings.Count(defaultText, "  pi.small  read-only") != 5 {
		t.Errorf("default text contains inactive details or omitted names:\n%s", defaultText)
	}
	if full := call(map[string]any{"full": true}); strings.Count(full, "  pi.small  read-only") != 18 || strings.Contains(full, "last report:") || !strings.Contains(full, "id:child-006  closed  pi.small") || !strings.Contains(full, "error: daemon exited") {
		t.Errorf("full text = %s", full)
	}
	var legacy []wsagent.AgentChild
	legacyText := call(map[string]any{"format": "json"})
	if err := json.Unmarshal([]byte(legacyText), &legacy); err != nil || len(legacy) != 18 || legacy[1].Activity != nil || legacy[17].Address != "id:child-017" || legacy[17].CreatedAt == "" || strings.Contains(legacyText, "last_report") {
		t.Errorf("legacy JSON = %s (%v)", legacyText, err)
	}
	if fullJSON := call(map[string]any{"format": "json", "full": true}); fullJSON != legacyText {
		t.Errorf("full JSON differs from legacy JSON: %s", fullJSON)
	}
	var compact compactAgentList
	compactText := call(map[string]any{"format": "json", "full": false})
	if err := json.Unmarshal([]byte(compactText), &compact); err != nil || len(compact.Active) != 5 || len(compact.RecentInactive) != 10 ||
		!reflect.DeepEqual(compact.Active[0], legacy[0]) || compact.RecentInactive[0].Address != "id:child-005" ||
		compact.OmittedByState[wsagent.AgentClosed] != 2 || compact.OmittedByState[wsagent.AgentWaiting] != 1 || compact.UnknownActivity != 1 {
		t.Errorf("compact JSON = %s (%v)", compactText, err)
	}
}

func TestDoAgentListDefaultsToCompactJSON(t *testing.T) {
	agents := newFakePiAgents()
	agents.agent.children = childListFixture(18, 1)
	f := agentLeadFixture(t, wsManifests(), agents)

	value := doValue(t, runDo(t, f.server, f.key, `return ws.agent_list();`))
	compact, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("ws.agent_list() = %T, want compact summary object: %v", value, value)
	}
	active, ok := compact["active"].([]any)
	if !ok || len(active) != 1 {
		t.Fatalf("active = %v, want one active child", compact["active"])
	}
	recent, ok := compact["recent_inactive"].([]any)
	if !ok || len(recent) != recentInactiveLimit {
		t.Fatalf("recent_inactive = %v, want %d children", compact["recent_inactive"], recentInactiveLimit)
	}
	omitted, ok := compact["omitted_by_state"].(map[string]any)
	if !ok || len(omitted) == 0 || compact["hint"] == nil {
		t.Fatalf("omitted_by_state/hint = %v/%v, want omitted counts and full-list hint", compact["omitted_by_state"], compact["hint"])
	}

	full := doValue(t, runDo(t, f.server, f.key, `return ws.agent_list({full:true});`))
	children, ok := full.([]any)
	if !ok || len(children) != len(agents.agent.children) {
		t.Fatalf("ws.agent_list({full:true}) = %T with %d children, want full array of %d: %v", full, len(children), len(agents.agent.children), full)
	}
}

func TestAgentListActiveExecJobs(t *testing.T) {
	for _, state := range []string{wsagent.AgentIdle, wsagent.AgentWaiting} {
		t.Run(state, func(t *testing.T) {
			agents := newFakePiAgents()
			agents.agent.children = []wsagent.AgentChild{{Address: "id:exec-child", State: state, ActiveExecJobs: 2}}
			f := agentLeadFixture(t, wsManifests(), agents)
			for _, full := range []bool{false, true} {
				text := callToolWithKey(t, f.server, 2, f.key, "agent.list", map[string]any{"full": full, "format": "json"})
				if full {
					var rows []wsagent.AgentChild
					if err := json.Unmarshal([]byte(text), &rows); err != nil || len(rows) != 1 || rows[0].ActiveExecJobs != 2 || rows[0].State != state {
						t.Fatalf("full = %s (%v)", text, err)
					}
				} else {
					var view compactAgentList
					if err := json.Unmarshal([]byte(text), &view); err != nil || len(view.Active) != 1 || len(view.RecentInactive) != 0 || view.Active[0].ActiveExecJobs != 2 {
						t.Fatalf("compact = %s (%v)", text, err)
					}
				}
				text = callToolWithKey(t, f.server, 2, f.key, "agent.list", map[string]any{"full": full})
				if !strings.Contains(text, "active_exec_jobs: 2") {
					t.Fatalf("text = %s", text)
				}
			}
			agents.agent.children[0].ActiveExecJobs = 0
			view := summarizeAgentChildren(agents.agent.children)
			if len(view.Active) != 0 || len(view.RecentInactive) != 1 {
				t.Fatalf("settled = %+v", view)
			}
		})
	}
}

func TestAgentListClosedExecChildStaysInactive(t *testing.T) {
	t.Parallel()

	children := []wsagent.AgentChild{{Address: "id:closed", State: wsagent.AgentClosed, ActiveExecJobs: 1}}
	view := summarizeAgentChildren(children)
	if len(view.Active) != 0 || len(view.RecentInactive) != 1 {
		t.Fatalf("closed child = %+v", view)
	}
}

// A direct child waiting on an active or exec-waiting descendant stays in
// the compact list's active section (text, JSON and the restore bundle)
// without leaking the internal activity carrier.
func TestAgentListKeepsChildrenWithActiveDescendants(t *testing.T) {
	for _, state := range []string{wsagent.AgentIdle, wsagent.AgentWaiting} {
		t.Run(state, func(t *testing.T) {
			children := []wsagent.AgentChild{
				{Address: "id:busy", Label: "busy parent", State: state, Tier: "pi.small", Authority: wsagent.PermissionReadOnly, CreatedAt: "2026-01-01T00:00:00Z",
					Activity: &wsagent.AgentChildActivity{HasActiveDescendant: true, LastActiveAt: "2026-01-01T00:00:00Z"}},
				{Address: "id:quiet", Label: "quiet", State: state, Tier: "pi.small", Authority: wsagent.PermissionReadOnly, CreatedAt: "2026-01-01T00:00:00Z",
					Activity: &wsagent.AgentChildActivity{LastActiveAt: "2026-01-02T00:00:00Z"}},
			}
			agents := newFakePiAgents()
			agents.agent.children = children
			f := agentLeadFixture(t, wsManifests(), agents)
			raw := callToolWithKey(t, f.server, 2, f.key, "agent.list", map[string]any{"full": false, "format": "json"})
			var view compactAgentList
			if err := json.Unmarshal([]byte(raw), &view); err != nil || len(view.Active) != 1 || view.Active[0].Address != "id:busy" ||
				len(view.RecentInactive) != 1 || view.RecentInactive[0].Address != "id:quiet" {
				t.Fatalf("compact JSON = %s (%v)", raw, err)
			}
			if strings.Contains(raw, "activity") || strings.Contains(raw, "has_active_descendant") {
				t.Fatalf("compact JSON leaks the internal activity carrier: %s", raw)
			}
			text := callToolWithKey(t, f.server, 3, f.key, "agent.list", nil)
			if !strings.Contains(text, "id:busy  "+state+"  pi.small") || !strings.Contains(text, "id:quiet (quiet)") {
				t.Fatalf("compact text = %s", text)
			}
			restore := renderRestoreChildren(children)
			if !strings.Contains(restore, "- id:busy (busy parent): "+state+"; tier=pi.small") || !strings.Contains(restore, "- id:quiet (quiet): "+state+"\n") {
				t.Fatalf("restore children = %q", restore)
			}
		})
	}
}
