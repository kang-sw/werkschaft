package wsagent

import (
	"encoding/json"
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

// childInitLine is a worker system/init reporting mode and tools.
func childInitLine(mode string, tools ...string) []byte {
	raw, err := json.Marshal(map[string]any{"type": "system", "subtype": "init", "tools": tools, "permissionMode": mode, "session_id": "held-session"})
	if err != nil {
		panic(err)
	}
	return raw
}

// childInitFatal maps one worker init (replayed when replayInit) and returns
// its refusal, if any.
func childInitFatal(m *claudeMapper, line []byte, replayInit bool) error {
	for _, ev := range m.mapClaudeLine(line, nopReplies{}, false, replayInit) {
		if ev.Fatal != nil {
			return ev.Fatal
		}
	}
	return nil
}

// heldManualWorkerSpec is the attach spec of a held worker: ApprovalStrategy
// stays Manual whatever the held process was launched with.
func heldManualWorkerSpec(t *testing.T) StartSpec {
	t.Helper()
	spec := claudeSpec(t, `{"backend":"claude","tools":["Read"],"ws_tools":["tickets.query"]}`)
	spec.WSMCP = &MCPCommand{Command: "ws-mcp"}
	return spec
}

// A replayed auto init proves the held process runs native auto, so the
// same process's later live auto inits are admitted without changing the
// spec's strategy.
func TestClaudeChildNativeAutoReplayedAutoAdmitsLiveAuto(t *testing.T) {
	t.Parallel()
	m := newClaudeMapper(heldManualWorkerSpec(t))
	if err := childInitFatal(m, childInitLine("auto", "Read"), true); err != nil {
		t.Fatalf("replayed auto init: %v", err)
	}
	if !m.replayObservedAuto {
		t.Fatal("passing replayed auto init not recorded")
	}
	for i := 0; i < 2; i++ {
		if err := childInitFatal(m, childInitLine("auto", "Read"), false); err != nil {
			t.Fatalf("live auto init %d after replayed auto: %v", i, err)
		}
	}
	if m.spec.ApprovalStrategy == ApprovalStrategyNativeAuto || m.spec.HeldNativeAuto {
		t.Fatalf("observation changed the spec: %+v", m.spec)
	}
}

// A record-bound held native-auto holder admits its live auto init with no
// prior replay (the ring evicted every init), and still refuses a dontAsk
// init that contradicts the binding.
func TestClaudeChildNativeAutoHeldBindingAdmitsLiveAuto(t *testing.T) {
	t.Parallel()
	spec := heldManualWorkerSpec(t)
	spec.HeldNativeAuto = true
	m := newClaudeMapper(spec)
	if err := childInitFatal(m, childInitLine("auto", "Read"), false); err != nil {
		t.Fatalf("held binding refused live auto init: %v", err)
	}
	if m.replayObservedAuto {
		t.Fatal("live init recorded a replay observation")
	}
	if err := childInitFatal(m, childInitLine("auto", "Read"), true); err != nil {
		t.Fatalf("held binding refused replayed auto init: %v", err)
	}
	m = newClaudeMapper(spec)
	if err := childInitFatal(m, childInitLine("dontAsk", "Read"), false); err == nil || !strings.Contains(err.Error(), "permission mode") {
		t.Fatalf("held binding accepted dontAsk init: %v", err)
	}
}

// A fresh Manual worker never admits a live auto init, even after its own
// live auto init set observedAutoWorker.
func TestClaudeChildNativeAutoFreshManualRefusesLiveAuto(t *testing.T) {
	t.Parallel()
	m := newClaudeMapper(heldManualWorkerSpec(t))
	for i := 0; i < 2; i++ {
		err := childInitFatal(m, childInitLine("auto", "Read"), false)
		if err == nil || !strings.Contains(err.Error(), "permission mode") {
			t.Fatalf("live auto init %d on a fresh manual worker: %v", i, err)
		}
		if !m.observedAutoWorker || m.replayObservedAuto {
			t.Fatalf("live init %d: observedAutoWorker=%v replayObservedAuto=%v", i, m.observedAutoWorker, m.replayObservedAuto)
		}
	}
}

// A held Manual worker's replayed dontAsk init keeps passing and grants no
// auto admission to a later live init.
func TestClaudeChildNativeAutoReplayedDontAskKeepsLiveAutoRefused(t *testing.T) {
	t.Parallel()
	m := newClaudeMapper(heldManualWorkerSpec(t))
	if err := childInitFatal(m, childInitLine("dontAsk", "Read"), true); err != nil {
		t.Fatalf("replayed dontAsk init: %v", err)
	}
	if m.replayObservedAuto {
		t.Fatal("replayed dontAsk init recorded auto")
	}
	if err := childInitFatal(m, childInitLine("dontAsk", "Read"), false); err != nil {
		t.Fatalf("live dontAsk init: %v", err)
	}
	if err := childInitFatal(m, childInitLine("auto", "Read"), false); err == nil || !strings.Contains(err.Error(), "permission mode") {
		t.Fatalf("live auto init after replayed dontAsk: %v", err)
	}
}

// Admitting auto on a held process relaxes only the mode: extra and retired
// ws tools on its live init stay refused.
func TestClaudeChildNativeAutoLiveInitNonModeChecksStrict(t *testing.T) {
	t.Parallel()
	for _, binding := range []string{"held", "replayed"} {
		for _, tool := range []string{"Write", "mcp__other__search", "mcp__ws__exec_probe"} {
			t.Run(binding+"/"+tool, func(t *testing.T) {
				spec := heldManualWorkerSpec(t)
				spec.HeldNativeAuto = binding == "held"
				m := newClaudeMapper(spec)
				if binding == "replayed" {
					if err := childInitFatal(m, childInitLine("auto", "Read"), true); err != nil {
						t.Fatal(err)
					}
				}
				err := childInitFatal(m, childInitLine("auto", "Read", tool), false)
				if want := "launch refused: claude reports tools outside the profile: " + tool; err == nil || err.Error() != want {
					t.Fatalf("live init = %v, want %s", err, want)
				}
				if err := childInitFatal(m, childInitLine("auto", "Read"), false); err != nil {
					t.Fatalf("refused tool revoked the held binding's mode: %v", err)
				}
			})
		}
	}
}

// A replayed auto init that fails its own check proves nothing.
func TestClaudeChildNativeAutoFailedReplayInitGrantsNothing(t *testing.T) {
	t.Parallel()
	m := newClaudeMapper(heldManualWorkerSpec(t))
	if err := childInitFatal(m, childInitLine("auto", "Read", "Write"), true); err == nil {
		t.Fatal("replayed auto init with an extra tool passed")
	}
	if m.replayObservedAuto {
		t.Fatal("refused replayed init recorded auto")
	}
	if err := childInitFatal(m, childInitLine("auto", "Read"), false); err == nil || !strings.Contains(err.Error(), "permission mode") {
		t.Fatalf("live auto init after refused replay: %v", err)
	}
}

// A held native-auto worker reattached after its init left the ring has no
// observed auto mode yet, but its classifier prompts still surface.
func TestClaudeChildNativeAutoHeldBindingSurfacesControlRequest(t *testing.T) {
	t.Parallel()
	spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
	spec.HeldNativeAuto = true
	m := newClaudeMapper(spec)
	replies := &recordedReplies{}
	evs := m.mapClaudeLine([]byte(childAutoControlFixture), replies, false, false)
	if len(evs) != 1 || evs[0].Approval == nil || evs[0].Approval.DecisionReasonType != "classifier" {
		t.Fatalf("held binding request: %+v", evs)
	}
	evs = m.mapClaudeLine([]byte(`{"type":"control_cancel_request","request_id":"classifier-1"}`), replies, false, false)
	if len(evs) != 1 || evs[0].ApprovalDone != "classifier-1" || len(m.approvals) != 0 {
		t.Fatalf("held binding cancel: %+v", evs)
	}

	manual := newClaudeMapper(claudeSpec(t, `{"backend":"claude","tools":["Read"]}`))
	if evs := manual.mapClaudeLine([]byte(childAutoControlFixture), &recordedReplies{}, false, false); len(evs) != 0 {
		t.Fatalf("manual worker without binding surfaced a request: %+v", evs)
	}
}
