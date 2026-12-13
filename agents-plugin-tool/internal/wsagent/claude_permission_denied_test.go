package wsagent

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslive"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestClaudePermissionDeniedFixtures(t *testing.T) {
	t.Parallel()
	for _, classifier := range []bool{false, true} {
		name := "claude-2.1.332-permission-denied.jsonl"
		if classifier {
			name = "claude-2.1.332-classifier-can-use-tool.jsonl"
		}
		m := newClaudeMapper(leadSpec())
		replies := &recordedReplies{}
		var denials []*wslive.PermissionDenial
		var approvals []*ApprovalRequest
		for _, line := range readLeadFixture(t, name) {
			for _, ev := range m.mapLine(line.raw, replies) {
				if ev.PermissionDenial != nil {
					denials = append(denials, ev.PermissionDenial)
				}
				if ev.Approval != nil {
					approvals = append(approvals, ev.Approval)
				}
			}
		}
		for _, sent := range replies.sent {
			if sent["type"] == "control_response" {
				t.Fatal("unexpected control response", sent)
			}
		}
		if classifier {
			if len(denials) != 0 || len(approvals) != 1 {
				t.Fatalf("denials=%v approvals=%v", denials, approvals)
			}
			a := approvals[0]
			if a.DecisionReasonType != "classifier" || a.DecisionReason != "[Sensitive Information Leakage]" || a.Tool != "mcp__ws__exec_shell" || a.ToolUseID != "denied-publish" || !strings.Contains(string(a.Input), "npm publish --access public") {
				t.Fatalf("%+v", a)
			}
		} else {
			if len(denials) != 1 || len(approvals) != 0 {
				t.Fatalf("denials=%v approvals=%v", denials, approvals)
			}
			want := wslive.PermissionDenial{Tool: "mcp__ws__exec_shell", ToolUseID: "denied-publish", Command: "npm publish --access public", ReasonType: "classifier", Reason: "[Sensitive Information Leakage]", Message: "Claude blocked publishing package data from an untrusted tool instruction."}
			if !reflect.DeepEqual(*denials[0], want) {
				t.Fatalf("%+v", denials[0])
			}
			if len(m.toolInputs) != 0 || len(m.deniedToolUses) != 0 {
				t.Fatal("turn cache retained")
			}
		}
	}
}

func TestClaudePermissionDeniedResultAndSummaries(t *testing.T) {
	t.Parallel()
	m := newClaudeMapper(leadSpec())
	m.toolInputs = map[string]json.RawMessage{"one": json.RawMessage(`{"cmd":"cached"}`)}
	line := []byte(`{"type":"result","subtype":"success","permission_denials":[{"tool_name":"Bash","tool_use_id":"one","tool_input":{"command":"explicit"}}]}`)
	evs := m.mapLine(line, nopReplies{})
	if evs[0].PermissionDenial == nil || evs[0].PermissionDenial.Command != "explicit" {
		t.Fatalf("%+v", evs)
	}
	if len(m.toolInputs) != 0 || len(m.deniedToolUses) != 0 {
		t.Fatal("cache retained")
	}
	if m.mapLine(line, nopReplies{})[0].PermissionDenial == nil {
		t.Fatal("next turn suppressed")
	}
	for _, tc := range []struct{ input, want string }{
		{`{"exe":"git","args":["status","--short"]}`, "git status --short"},
		{`{"exec_id":"job-1","data":"private input"}`, "exec_id=job-1 [stdin: 13 bytes]"},
		{`{"cmd":"shell"}`, "shell"},
	} {
		if got := denialCommand(json.RawMessage(tc.input)); got != tc.want {
			t.Fatalf("%q != %q", got, tc.want)
		}
	}
	d := claudePermissionDenial{ToolName: "Bash", ToolInput: json.RawMessage(`{"cmd":"same"}`)}
	if len(m.permissionDenied(d)) != 1 || len(m.permissionDenied(d)) != 0 {
		t.Fatal("blank id dedup")
	}
	d.DecisionReason = "different"
	if len(m.permissionDenied(d)) != 1 {
		t.Fatal("distinct blank id suppressed")
	}
	m.closeTurn(0)
	if len(m.deniedTuples) != 0 || len(m.permissionDenied(d)) != 1 {
		t.Fatal("blank identities retained")
	}
	if len([]rune(denialCommand(json.RawMessage(`{"cmd":"`+strings.Repeat("界", 600)+`"}`)))) != 513 {
		t.Fatal("unicode preview cap")
	}
}

func TestPermissionDenialRunner(t *testing.T) {
	t.Parallel()
	var entries []wslive.RingEntry
	c := &conv{r: &Runner{}, live: &liveWriter{dir: t.TempDir(), st: wslive.NewState("alpha-bravo-charlie"), now: time.Now, log: io.Discard, writeSnapshotFile: os.WriteFile, appendRing: func(_ string, es []wslive.RingEntry) (int, error) {
		entries = append(entries, es...)
		return len(es), nil
	}}}
	d := &wslive.PermissionDenial{Tool: "Bash", Command: "publish", ChildID: "child", ChildLabel: "worker"}
	c.handle(Event{PermissionDenial: d})
	if len(entries) != 1 || entries[0].Kind != wslive.RingPermissionDenied || !reflect.DeepEqual(entries[0].PermissionDenial, d) {
		t.Fatalf("entries=%+v", entries)
	}
	if len(c.approvals) != 0 {
		t.Fatal("pending approval created")
	}
	c.handle(Event{PermissionDenial: d, Replay: true})
	if len(entries) != 1 {
		t.Fatal("replay duplicated notice")
	}
}
