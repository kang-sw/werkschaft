package wsagent

import (
	"slices"
	"strings"
	"testing"
)

func TestClaudeChildNativeAutoBoundedArgs(t *testing.T) {
	t.Parallel()
	for _, tools := range []string{`["Read","Edit"]`, `[]`} {
		spec := claudeSpec(t, `{"backend":"claude","tools":`+tools+`,"ws_tools":["todo.list","exec.shell"]}`)
		spec.ApprovalStrategy = ApprovalStrategyNativeAuto
		spec.WSMCP = &MCPCommand{Command: "ws-mcp"}
		spec.NativeAutoAllowedTools = []string{"mcp__ws__todo_list"}
		args, err := claudeArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		if mode, _ := flagValue(args, "--permission-mode"); mode != "auto" {
			t.Fatal(args)
		}
		if prompt, _ := flagValue(args, "--permission-prompt-tool"); prompt != "stdio" {
			t.Fatal(args)
		}
		if ceiling, _ := flagValue(args, "--tools"); ceiling != strings.Join(spec.Profile.Tools, ",") {
			t.Fatal(args)
		}
		if !slices.Contains(args, "mcp__ws__todo_list") || slices.Contains(args, "mcp__ws") || slices.Contains(args, "mcp__ws__exec_shell") {
			t.Fatal(args)
		}
		spec.ApprovalStrategy = ApprovalStrategyManual
		args, err = claudeArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		if mode, _ := flagValue(args, "--permission-mode"); mode != "dontAsk" {
			t.Fatal(args)
		}
	}
}

func TestClaudeChildNativeAutoRejectsUnsafeProfiles(t *testing.T) {
	t.Parallel()
	for _, token := range []string{"Bash(git status)", "Bash(*)", "*", "Read Write", "Read\t", "", "Read,Write", "default"} {
		spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
		spec.Profile.Tools = []string{token}
		spec.ApprovalStrategy = ApprovalStrategyNativeAuto
		if claudeProfileToolsAllUnscoped(spec.Profile.Tools) {
			t.Fatalf("accepted %q", token)
		}
		if _, err := claudeArgs(spec); err == nil {
			t.Fatalf("launched %q", token)
		}
	}
	for _, rule := range []string{"", "mcp__ws", "mcp__ws__", "mcp__ws__exec_shell", "mcp__ws__exec_run", "mcp__ws__exec_locked", "mcp__ws__exec_write", "mcp__ws__exec_spawn", "mcp__ws__do(*)"} {
		spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
		spec.ApprovalStrategy = ApprovalStrategyNativeAuto
		spec.WSMCP = &MCPCommand{Command: "ws-mcp"}
		if rule != "" {
			spec.NativeAutoAllowedTools = []string{rule}
		}
		if _, err := claudeArgs(spec); err == nil {
			t.Fatalf("launched unsafe rule %q", rule)
		}
	}
	spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
	spec.ApprovalStrategy = ApprovalStrategyNativeAuto
	spec.WebResearchOnly = true
	if _, err := claudeArgs(spec); err == nil {
		t.Fatal("web helper accepted native auto")
	}
	spec.WebResearchOnly = false
	spec.Profile.Tools = []string{"mcp__ws"}
	if _, err := claudeArgs(spec); err == nil {
		t.Fatal("native tools smuggled bare ws grant")
	}
}

func TestClaudeChildNativeAutoInitMode(t *testing.T) {
	t.Parallel()
	spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
	init := claudeInit{Tools: []string{"Read"}, PermissionMode: "auto"}
	if err := checkClaudeInit(init, spec); err == nil {
		t.Fatal("manual accepted auto")
	}
	spec.ApprovalStrategy = ApprovalStrategyNativeAuto
	if err := checkClaudeInit(init, spec); err != nil {
		t.Fatal(err)
	}
	init.Tools = append(init.Tools, "Write")
	if err := checkClaudeInit(init, spec); err == nil {
		t.Fatal("auto enlarged profile")
	}
	init.Tools = []string{"Read"}
	init.PermissionMode = "dontAsk"
	if err := checkClaudeInit(init, spec); err == nil {
		t.Fatal("auto launch accepted dontAsk")
	}
}

// Classifier can_use_tool and cancellation shapes travel through the same
// control channel for fresh workers and held processes replayed after restart.
const childAutoControlFixture = `{"type":"control_request","request_id":"classifier-1","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"tool-1","input":{"command":"echo check"},"decision_reason_type":"classifier","decision_reason":"requires confirmation"}}`

func TestClaudeChildNativeAutoMapperControls(t *testing.T) {
	t.Parallel()
	for _, replay := range []bool{false, true} {
		spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
		if !replay {
			spec.ApprovalStrategy = ApprovalStrategyNativeAuto
		}
		m := newClaudeMapper(spec)
		replies := &recordedReplies{}
		evs := m.mapClaudeLine([]byte(`{"type":"system","subtype":"init","tools":["Read"],"permissionMode":"auto"}`), replies, false, replay)
		modeSeen := false
		for _, ev := range evs {
			modeSeen = modeSeen || ev.PermissionMode == "auto"
			if ev.Fatal != nil {
				t.Fatal(ev.Fatal)
			}
		}
		if !modeSeen {
			t.Fatal("worker init omitted observed mode")
		}
		if !m.observedAutoWorker || m.spec.ApprovalStrategy != spec.ApprovalStrategy {
			t.Fatal("observation changed strategy")
		}
		sent := len(replies.sent)
		evs = m.mapClaudeLine([]byte(childAutoControlFixture), replies, false, replay)
		if len(evs) != 1 || evs[0].Approval == nil || evs[0].Approval.DecisionReasonType != "classifier" || len(replies.sent) != sent {
			t.Fatalf("request: %+v", evs)
		}
		evs = m.mapClaudeLine([]byte(`{"type":"control_cancel_request","request_id":"classifier-1"}`), replies, false, replay)
		if len(evs) != 1 || evs[0].ApprovalDone != "classifier-1" || len(m.approvals) != 0 {
			t.Fatalf("cancel: %+v", evs)
		}
	}
	spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
	m := newClaudeMapper(spec)
	evs := m.mapLine([]byte(`{"type":"system","subtype":"init","tools":["Read"],"permissionMode":"auto"}`), nopReplies{})
	if len(evs) != 1 || evs[0].Fatal == nil {
		t.Fatal("live manual worker accepted auto init")
	}
	m = newClaudeMapper(spec)
	if evs := m.mapLine([]byte(childAutoControlFixture), nopReplies{}); len(evs) != 0 {
		t.Fatal("manual worker changed control behavior")
	}
}
