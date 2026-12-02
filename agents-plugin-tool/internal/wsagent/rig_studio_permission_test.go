package wsagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestRigStudioApprovalContainment(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	rec := Record{Root: root, CompanionRole: companionRoleRigStudio}
	for _, tc := range []struct {
		name, tool, input string
		want              bool
	}{
		{"claude-write", "Write", `{"file_path":"clips-v2/new.clip2.json","content":"outside is only text"}`, true},
		{"claude-read", "Read", `{"file_path":"pack.json"}`, true},
		{"claude-search", "Grep", `{"path":"clips-v2","pattern":"dur"}`, true},
		{"agy-write", "write_to_file", `{"TargetFile":"clips-v2/new.clip2.json"}`, true},
		{"agy-search", "grep_search", `{"SearchPath":"clips-v2"}`, true},
		{"werk-spelling", "fs.write", `{"path":"clips-v2/new.clip2.json"}`, true},
		{"codex", "item/fileChange/requestApproval", `{"paths":["clips-v2/a.clip2.json","pack.json"]}`, true},
		{"multiple-escape", "Write", `{"paths":["pack.json","../escape"]}`, false},
		{"outside", "Edit", `{"file_path":` + quoteStudio(outside) + `}`, false},
		{"sibling", "Write", `{"file_path":` + quoteStudio(root+"-other/a") + `}`, false},
		{"root-itself", "Write", `{"path":"."}`, false},
		{"root-grep", "Grep", `{"path":".","pattern":"dur"}`, true},
		{"root-list", "list_dir", `{"DirectoryPath":` + quoteStudio(root) + `}`, true},
		{"root-glob", "Glob", `{"path":` + quoteStudio(root) + `,"pattern":"clips-v2/*.clip2.json"}`, true},
		{"agy-find", "find_by_name", `{"SearchDirectory":".","Pattern":"*.json"}`, true},
		{"glob-parent", "Glob", `{"path":".","pattern":"../**/*"}`, false},
		{"glob-nested-parent", "Glob", `{"path":"clips-v2","pattern":"x/../../../*"}`, false},
		{"glob-absolute", "Glob", `{"path":".","pattern":` + quoteStudio(filepath.Join(outside, "*")) + `}`, false},
		{"glob-home", "Glob", `{"path":".","pattern":"~/*"}`, false},
		{"glob-missing-pattern", "Glob", `{"path":"."}`, false},
		{"agy-find-includes", "find_by_name", `{"SearchDirectory":".","Pattern":"*","Includes":["../*"]}`, false},
		{"agy-find-bad-pattern", "find_by_name", `{"SearchDirectory":".","Pattern":3}`, false},
		{"missing", "Write", `{}`, false},
		{"tilde", "Write", `{"path":"~/outside"}`, false},
		{"cwd", "Write", `{"path":"pack.json","cwd":"/outside"}`, false},
		{"multi-object", "Write", `{"files":[{"path":"pack.json"},{"path":"../outside"}]}`, false},

		{"malformed", "Write", `{"path":3}`, false},
		{"empty-member", "Write", `{"paths":["pack.json",""]}`, false},
		{"unknown", "future_mutator", `{"path":"pack.json"}`, false},
		{"shell", "Bash", `{"path":"pack.json"}`, false},
		{"exec", "exec_command", `{"path":"pack.json"}`, false},
		{"broad-grant", "item/permissions/requestApproval", `{"permissions":{"fileSystem":{"write":["."]}}}`, false},
		{"grant-root", "item/fileChange/requestApproval", `{"paths":["pack.json"],"grantRoot":"."}`, false},
		{"convention", "mcp__ws__convention_read", `{}`, true},
		{"agy-convention", "mcp_ws_convention_read", `{}`, true},
		{"other-ws", "mcp__ws__fs_write", `{"path":"pack.json"}`, false},
		{"other-server", "mcp__other__convention_read", `{}`, false},
		{"unresolved-item", "item/fileChange/requestApproval", `{"itemId":"x"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := companionApprovalAllows(rec, ApprovalRequest{Tool: tc.tool, Input: json.RawMessage(tc.input)}); got != tc.want {
				t.Fatalf("allow=%v want %v", got, tc.want)
			}
		})
	}
	for _, dest := range []string{outside, filepath.Join(outside, "missing")} {
		link := filepath.Join(root, "escape")
		if err := os.Symlink(dest, link); err != nil {
			t.Skip(err)
		}
		raw, _ := json.Marshal(map[string]string{"path": "escape/file"})
		if companionApprovalAllows(rec, ApprovalRequest{Tool: "Write", Input: raw}) {
			t.Fatal("symlink escape allowed")
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
	if companionApprovalAllows(rec, ApprovalRequest{Tool: "Write", Kind: "execute", Input: json.RawMessage(`{"path":"pack.json"}`)}) {
		t.Fatal("execute kind allowed")
	}
}

func TestRigStudioRejectsRootedAndVolumePaths(t *testing.T) {
	rec := Record{Root: t.TempDir(), CompanionRole: companionRoleRigStudio}
	for _, p := range []string{"/work/gemini/SKILL.md", `\work\gemini\SKILL.md`, `\\server\share\file`, "C:outside", `C:\outside`} {
		for _, tool := range []string{"Read", "Write"} {
			raw := json.RawMessage(`{"file_path":` + quoteStudio(p) + `}`)
			if companionApprovalAllows(rec, ApprovalRequest{Tool: tool, Input: raw}) {
				t.Fatalf("%s %q allowed", tool, p)
			}
		}
	}
}

func quoteStudio(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestRigStudioCapabilityGate(t *testing.T) {
	regs := BuiltinBackendRegistrations()
	r := &Runner{opts: Options{Backends: regs}}
	for _, tc := range []struct{ backend, mode string }{
		{BackendClaude, "default"}, {BackendAgy, "default"},
		{BackendPiRPC, ""}, {BackendWerk, ""}, {BackendCodex, ""}, {"missing", ""},
	} {
		mode, err := r.RigStudioPermissionMode(tc.backend)
		if tc.mode != "" {
			if err != nil || mode != tc.mode {
				t.Fatalf("%s: %s %v", tc.backend, mode, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "claude or agy") {
			t.Fatalf("unsupported %s: %v", tc.backend, err)
		}
	}
	reg := regs[BackendClaude]
	reg.Catalog = PiRPCCatalog()
	regs["not-pi"] = reg
	if _, err := r.RigStudioPermissionMode("not-pi"); err == nil {
		t.Fatal("backend alias bypassed unsupported approval grade")
	}
	for _, backend := range []string{BackendCodex, BackendWerk} {
		regs["renamed-"+backend] = regs[backend]
		if _, err := r.RigStudioPermissionMode("renamed-" + backend); err == nil {
			t.Fatalf("renamed %s bypassed missing native file capability", backend)
		}
	}
	reg = regs[BackendClaude]
	regs["renamed-capable"] = reg
	if mode, err := r.RigStudioPermissionMode("renamed-capable"); err != nil || mode != "default" {
		t.Fatalf("capability gate branches on name: %s %v", mode, err)
	}
}

func TestRigStudioFixedModeOperations(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			c := &conv{rec: Record{Lead: true, Backend: backend, CompanionRole: companionRoleRigStudio}}
			for _, mode := range []string{"default", "acceptEdits", "bypassPermissions", "workspace-write", "danger-full-access", "auto", "accept-edits", "bypass"} {
				if err := c.setNativePermissionMode(mode, true); err == nil {
					t.Fatalf("accepted %s", mode)
				}
			}
			for _, level := range LeadPermissionLevels() {
				if err := c.setPermissionLevel(level, true, true); err == nil {
					t.Fatalf("accepted level %s", level)
				}
			}
		})
	}
}

func TestRigStudioAmbientDynamicOnly(t *testing.T) {
	value := "<ws-studio-context>one</ws-studio-context>"
	reads := 0
	r := &Runner{opts: Options{CompanionStudioContext: func(id string) string { reads++; return value }}}
	c := &conv{r: r, rec: Record{Lead: true, ReplyID: "studio", CompanionRole: companionRoleRigStudio}}
	if got := c.appendAmbient("visible user", false); !strings.Contains(got, value) {
		t.Fatal(got)
	}
	value = "<ws-studio-context>two</ws-studio-context>"
	if got := c.appendAmbient("visible user", false); !strings.Contains(got, value) || strings.Contains(got, ">one<") {
		t.Fatal(got)
	}
	if c.ambient != "" {
		t.Fatal("live context entered cached/persisted ambient")
	}
	for _, role := range []string{"", companionRoleBody, companionRoleWork} {
		c.rec.CompanionRole = role
		if got := c.appendAmbient("visible user", false); got != "visible user" {
			t.Fatal(got)
		}
	}
	if reads != 2 {
		t.Fatalf("context read %d times", reads)
	}
}

func TestRigStudioWriteCompletionBoundary(t *testing.T) {
	finished := json.RawMessage(`{"seq":1,"endedAt":4,"toolNames":["Write"]}`)
	read := json.RawMessage(`{"seq":2,"endedAt":8,"toolNames":["Read"]}`)
	for _, tc := range []struct {
		name string
		ev   Event
		want bool
	}{
		{"write", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finished}}}, true},
		{"tokens", Event{Live: &wslive.Event{Text: "token"}}, false},
		{"tool-start", Event{Live: &wslive.Event{Batches: []json.RawMessage{finished}}}, false},
		{"turn-end", Event{TurnEnd: true}, false},
		{"replay", Event{Replay: true, ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finished}}}, false},
		{"later-read", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finished, read}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rigStudioWriteCompleted(tc.ev); got != tc.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}
