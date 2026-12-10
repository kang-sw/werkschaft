package wsagent

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestRigStudioApprovalContainment(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	rec := Record{Root: root, CompanionRole: companionRoleRigStudio}
	for _, tc := range []struct {
		name, backend, tool, input string
		want                       bool
	}{
		{"claude-write", BackendClaude, "Write", `{"file_path":"clips-v2/new.clip2.json","content":"outside is only text"}`, true},
		{"claude-read", BackendClaude, "Read", `{"file_path":"pack.json"}`, true},
		{"claude-search", BackendClaude, "Grep", `{"path":"clips-v2","pattern":"dur"}`, true},
		{"agy-write", BackendAgy, "write_to_file", `{"TargetFile":"clips-v2/new.clip2.json"}`, true},
		{"agy-search", BackendAgy, "grep_search", `{"SearchPath":"clips-v2"}`, true},
		{"werk-spelling", BackendWerk, "fs.write", `{"path":"clips-v2/new.clip2.json"}`, true},
		{"codex", BackendCodex, "item/fileChange/requestApproval", `{"paths":["clips-v2/a.clip2.json","pack.json"]}`, true},
		{"multiple-escape", "", "Write", `{"paths":["pack.json","../escape"]}`, false},
		{"outside", "", "Edit", `{"file_path":` + quoteStudio(outside) + `}`, false},
		{"sibling", "", "Write", `{"file_path":` + quoteStudio(root+"-other/a") + `}`, false},
		{"root-itself", "", "Write", `{"path":"."}`, false},
		{"root-grep", "", "Grep", `{"path":".","pattern":"dur"}`, true},
		{"root-list", "", "list_dir", `{"DirectoryPath":` + quoteStudio(root) + `}`, true},
		{"root-glob", "", "Glob", `{"path":` + quoteStudio(root) + `,"pattern":"clips-v2/*.clip2.json"}`, true},
		{"agy-find", BackendAgy, "find_by_name", `{"SearchDirectory":".","Pattern":"*.json"}`, true},
		{"glob-parent", "", "Glob", `{"path":".","pattern":"../**/*"}`, false},
		{"glob-nested-parent", "", "Glob", `{"path":"clips-v2","pattern":"x/../../../*"}`, false},
		{"glob-absolute", "", "Glob", `{"path":".","pattern":` + quoteStudio(filepath.Join(outside, "*")) + `}`, false},
		{"glob-home", "", "Glob", `{"path":".","pattern":"~/*"}`, false},
		{"glob-missing-pattern", "", "Glob", `{"path":"."}`, false},
		{"agy-find-includes", BackendAgy, "find_by_name", `{"SearchDirectory":".","Pattern":"*","Includes":["../*"]}`, false},
		{"agy-find-bad-pattern", BackendAgy, "find_by_name", `{"SearchDirectory":".","Pattern":3}`, false},
		{"missing", "", "Write", `{}`, false},
		{"tilde", "", "Write", `{"path":"~/outside"}`, false},
		{"cwd", "", "Write", `{"path":"pack.json","cwd":"/outside"}`, false},
		{"multi-object", "", "Write", `{"files":[{"path":"pack.json"},{"path":"../outside"}]}`, false},

		{"malformed", "", "Write", `{"path":3}`, false},
		{"empty-member", "", "Write", `{"paths":["pack.json",""]}`, false},
		{"unknown", "", "future_mutator", `{"path":"pack.json"}`, false},
		{"shell", "", "Bash", `{"path":"pack.json"}`, false},
		{"exec", "", "exec_command", `{"path":"pack.json"}`, false},
		{"broad-grant", "", "item/permissions/requestApproval", `{"permissions":{"fileSystem":{"write":["."]}}}`, false},
		{"grant-root", "", "item/fileChange/requestApproval", `{"paths":["pack.json"],"grantRoot":"."}`, false},
		{"convention", BackendClaude, "mcp__ws__convention_read", `{}`, true},
		{"agy-convention", BackendAgy, "mcp_ws_convention_read", `{}`, true},
		{"codex-convention", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"convention.read\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"name":"ws-companion-anim-clip"}}}`, true},
		{"claude-fs-write", BackendClaude, "mcp__ws__fs_write", `{"path":"clips-v2/pack.clip2.json","content":"{}"}`, true},
		{"claude-fs-edit", BackendClaude, "mcp__ws__fs_edit", `{"path":"clips-v2/pack.clip2.json","edits":[{"oldText":"a","newText":"b"}]}`, true},
		{"agy-fs-write", BackendAgy, "mcp_ws_fs_write", `{"path":"clips-v2/pack.clip2.json","content":"{}"}`, true},
		{"agy-fs-read", BackendAgy, "mcp_ws_fs_read", `{"path":"clips-v2/pack.clip2.json"}`, true},
		{"werk-fs-list", BackendWerk, "fs.list", `{"path":"."}`, true},
		{"werk-fs-grep", BackendWerk, "fs.grep", `{"path":".","pattern":"wave"}`, true},
		{"werk-fs-edit", BackendWerk, "fs.edit", `{"path":"clips-v2/pack.clip2.json","edits":[{"oldText":"a","newText":"b"}]}`, true},
		{"werk-fs-write", BackendWerk, "fs.write", `{"path":"clips-v2/pack.clip2.json","content":"{}"}`, true},
		{"codex-fs-write", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"fs.write\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"path":"clips-v2/pack.clip2.json","content":"{}"}}}`, true},
		{"codex-fs-edit", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"fs.edit\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"path":"clips-v2/pack.clip2.json","edits":[{"oldText":"a","newText":"b"}]}}}`, true},
		{"codex-fs-read", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"fs.read\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"path":"clips-v2/pack.clip2.json"}}}`, true},
		{"non-codex-elicitation", BackendAgy, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"fs.write\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"path":"clips-v2/pack.clip2.json","content":"{}"}}}`, false},
		{"fs-write-root", "", "fs.write", `{"path":".","content":"{}"}`, false},
		{"fs-edit-root", "", "mcp__ws__fs_edit", `{"path":".","edits":[{"oldText":"a","newText":"b"}]}`, false},
		{"fs-write-escape", "", "fs.write", `{"path":"../outside.txt","content":"{}"}`, false},
		{"fs-read-escape", "", "mcp_ws_fs_read", `{"path":"../outside.txt"}`, false},
		{"codex-fs-write-escape", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"fs.write\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"path":"../outside.txt","content":"{}"}}}`, false},
		{"codex-fs-write-root", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"fs.write\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"path":".","content":"{}"}}}`, false},
		{"codex-other-ws", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"exec.shell\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"cmd":"ls"}}}`, false},
		{"codex-other-server", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"other","message":"Allow the other MCP server to run tool \"fs.write\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"path":"clips-v2/pack.clip2.json"}}}`, false},
		{"other-ws-exec", "", "mcp__ws__exec_shell", `{"cmd":"ls"}`, false},
		{"other-ws-git", "", "mcp_ws_git_commit", `{"title":"x"}`, false},
		{"other-ws-bare", "", "git.commit", `{"title":"x"}`, false},
		{"other-server", "", "mcp__other__convention_read", `{}`, false},
		{"unresolved-item", "", "item/fileChange/requestApproval", `{"itemId":"x"}`, false},
		{"claude-studio-inspect", BackendClaude, "mcp__ws__studio_inspect", `{}`, true},
		{"agy-studio-unpack", BackendAgy, "mcp_ws_studio_unpack", `{"ref":"std:motion/nod"}`, true},
		{"claude-studio-materialize", BackendClaude, "mcp__ws__studio_materialize", `{"clip_key":"phone_browse"}`, true},
		{"agy-studio-materialize", BackendAgy, "mcp_ws_studio_materialize", `{"state_machine":true}`, true},
		{"werk-studio-materialize", BackendWerk, "studio.materialize", `{"clip_key":"coffee_sip"}`, true},
		{"codex-studio-materialize", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"studio.materialize\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"clip_key":"phone_browse"}}}`, true},
		{"claude-studio-capture", BackendClaude, "mcp__ws__studio_capture", `{"hide_props":true}`, true},
		{"werk-studio-capture", BackendWerk, "studio.capture", `{}`, true},
		{"werk-studio-preview", BackendWerk, "studio.preview", `{"action":"play"}`, true},
		{"codex-studio-std-read", BackendCodex, "mcpServer/elicitation/request", `{"serverName":"ws","message":"Allow the ws MCP server to run tool \"studio.std_read\"?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_params":{"ref":"std:motion/nod"}}}`, true},
		{"studio-unknown", "", "mcp__ws__studio_exec", `{}`, false},
		{"other-ws-whiteboard", "", "mcp__ws__whiteboard_update", `{}`, false},
		{"ws-mailbox", "", "mcp_ws_mailbox_send", `{"to":"x"}`, true},
		{"other-ws-agent", "", "mcp__ws__agent_spawn", `{}`, false},
		{"other-ws-tickets", "", "mcp__ws__tickets_query", `{}`, false},
		// M3: a path-less edits[] entry needs the call's own path to inherit.
		{"edits-own-path", BackendClaude, "MultiEdit", `{"file_path":"clips-v2/a.clip2.json","edits":[{"old_string":"a","new_string":"b"}]}`, true},
		{"edits-pathless", "", "MultiEdit", `{"edits":[{"old_string":"a","new_string":"b"}]}`, false},
		{"edits-all-pathed", "", "multi_replace_file_content", `{"edits":[{"path":"clips-v2/a.clip2.json","old_string":"a"},{"path":"clips-v2/b.clip2.json","old_string":"b"}]}`, true},
		{"edits-mixed-pathless", "", "multi_replace_file_content", `{"edits":[{"path":"clips-v2/a.clip2.json","old_string":"a"},{"old_string":"b"}]}`, false},
		{"edits-nested-escape", "", "multi_replace_file_content", `{"file_path":"clips-v2/a.clip2.json","edits":[{"path":"../x","old_string":"a"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caseRec := rec
			caseRec.Backend = tc.backend
			if got := companionApprovalAllows(caseRec, ApprovalRequest{Tool: tc.tool, Input: json.RawMessage(tc.input)}); got != tc.want {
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
	t.Parallel()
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

func TestRigStudioApprovalAttachmentsContainment(t *testing.T) {
	t.Parallel()
	sessionDir := t.TempDir()
	packRoot := filepath.Join(sessionDir, "pack")
	attachmentsDir := wsinbox.AttachmentsDir(wsinbox.Dir(sessionDir))
	if err := os.MkdirAll(filepath.Join(attachmentsDir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	attachment := filepath.Join(attachmentsDir, "img.png")
	if err := os.WriteFile(attachment, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attachmentsDir, "nested", "other.png"), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.png")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := Record{Root: packRoot, CompanionRole: companionRoleRigStudio}
	read := func(tool, input string, roots ...string) bool {
		return companionApprovalAllowsWithPolicy(PermissionPolicy{}, rec, ApprovalRequest{
			Tool:  tool,
			Input: json.RawMessage(input),
		}, roots...)
	}

	for _, tc := range []struct {
		name, tool, path string
	}{
		{"read-file", "read_file", attachment},
		{"claude-read", "Read", attachment},
		{"nested-canonicalized", "Read", filepath.Clean(filepath.Join(attachmentsDir, "nested", "other.png"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !read(tc.tool, `{"file_path":`+quoteStudio(tc.path)+`}`, attachmentsDir) {
				t.Fatalf("read %s refused for %q", tc.tool, tc.path)
			}
		})
	}
	if !read("Read", `{"paths":["pack.json",`+quoteStudio(attachment)+`]}`, attachmentsDir) {
		t.Fatal("read with pack and attachment paths refused")
	}
	if read("Read", `{"paths":[`+quoteStudio(attachment)+`,`+quoteStudio(outsideFile)+`]}`, attachmentsDir) {
		t.Fatal("read with one outside path allowed")
	}

	for _, tool := range []string{"write_file", "Edit"} {
		if read(tool, `{"file_path":`+quoteStudio(attachment)+`,"content":"overwrite"}`, attachmentsDir) {
			t.Fatalf("write %s to attachment allowed", tool)
		}
	}
	if read("Read", `{"file_path":`+quoteStudio(outsideFile)+`}`, attachmentsDir) {
		t.Fatal("unrelated outside read allowed")
	}
	if read("Read", `{"file_path":`+quoteStudio(attachmentsDir+string(filepath.Separator)+".."+string(filepath.Separator)+"other"+string(filepath.Separator)+"escape.png")+`}`, attachmentsDir) {
		t.Fatal("attachment traversal read allowed")
	}

	outsideSubdir := filepath.Join(outside, "subdir")
	if err := os.MkdirAll(outsideSubdir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideSecret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideChild := filepath.Join(outsideSubdir, "child.txt")
	if err := os.WriteFile(outsideChild, []byte("child"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(attachmentsDir, "link")
	if err := os.Symlink(outsideSubdir, link); err != nil {
		t.Skip(err)
	}
	defer os.Remove(link)
	for _, tc := range []struct {
		name, tool, path string
	}{
		{"symlink-only-directory", "Read", link},
		{"symlink-only-child", "read_file", link + string(filepath.Separator) + "child.txt"},
		{"symlink-parent-existing-leaf", "Read", link + string(filepath.Separator) + ".." + string(filepath.Separator) + "secret.txt"},
		{"symlink-parent-missing-leaf", "read_file", link + string(filepath.Separator) + ".." + string(filepath.Separator) + "nonexistent.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if read(tc.tool, `{"file_path":`+quoteStudio(tc.path)+`}`, attachmentsDir) {
				t.Fatalf("symlink parent traversal read allowed: %q", tc.path)
			}
		})
	}

	missingAttachments := filepath.Join(sessionDir, "future", "attachments")
	missingFile := filepath.Join(missingAttachments, "future.png")
	if !read("Read", `{"file_path":`+quoteStudio(missingFile)+`}`, missingAttachments) {
		t.Fatal("read below a not-yet-created attachment directory refused")
	}
}

func TestCompanionPermissionWiresConversationAttachments(t *testing.T) {
	t.Parallel()
	sessionDir := t.TempDir()
	attachmentsDir := wsinbox.AttachmentsDir(wsinbox.Dir(sessionDir))
	if err := os.MkdirAll(attachmentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	attachment := filepath.Join(attachmentsDir, "img.png")
	if err := os.WriteFile(attachment, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &conv{dir: sessionDir}
	roots := companionApprovalReadRoots(c)
	if len(roots) != 1 || roots[0] != attachmentsDir {
		t.Fatalf("conversation attachment roots = %#v, want [%q]", roots, attachmentsDir)
	}
	rec := Record{Root: filepath.Join(sessionDir, "pack"), CompanionRole: companionRoleRigStudio}
	if !companionApprovalAllowsWithPolicy(PermissionPolicy{}, rec, ApprovalRequest{
		Tool:  "read_file",
		Input: json.RawMessage(`{"file_path":` + quoteStudio(attachment) + `}`),
	}, roots...) {
		t.Fatal("conversation attachment was not passed to Rig Studio approval")
	}
}

type rigStudioApprovalProcess struct {
	*fakeProc
	answers []bool
}

func (p *rigStudioApprovalProcess) AnswerApproval(_ ApprovalRequest, allow bool, _ string) error {
	p.answers = append(p.answers, allow)
	return nil
}

func TestRigStudioSettleCompanionApprovalWiresConversationAttachments(t *testing.T) {
	t.Parallel()
	sessionDir := t.TempDir()
	attachmentsDir := wsinbox.AttachmentsDir(wsinbox.Dir(sessionDir))
	if err := os.MkdirAll(attachmentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	attachment := filepath.Join(attachmentsDir, "img.png")
	if err := os.WriteFile(attachment, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	proc := &rigStudioApprovalProcess{fakeProc: &fakeProc{
		events: make(chan Event),
		sent:   make(chan string, 1),
	}}
	c := &conv{
		r:    &Runner{opts: Options{Backends: BuiltinBackendRegistrations(), Log: io.Discard}},
		dir:  sessionDir,
		proc: proc,
		rec: Record{
			Backend:       BackendClaude,
			ReplyID:       "rig-studio",
			Lead:          true,
			Root:          filepath.Join(sessionDir, "pack"),
			CompanionRole: companionRoleRigStudio,
		},
	}
	for _, tc := range []struct {
		id, path string
		want     bool
	}{
		{"attachment", attachment, true},
		{"outside", outside, false},
	} {
		err := c.settleCompanionApproval(ApprovalRequest{
			ID:    tc.id,
			Tool:  "Read",
			Input: json.RawMessage(`{"file_path":` + quoteStudio(tc.path) + `}`),
		})
		if err != nil {
			t.Fatalf("settle %s: %v", tc.id, err)
		}
	}
	if got := proc.answers; len(got) != 2 || got[0] != true || got[1] != false {
		t.Fatalf("approval answers = %#v, want [true false]", got)
	}
}

func quoteStudio(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestRigStudioCapabilityGate(t *testing.T) {
	t.Parallel()
	regs := BuiltinBackendRegistrations()
	r := &Runner{opts: Options{Backends: regs}}
	for _, tc := range []struct{ backend, mode string }{
		{BackendClaude, "default"}, {BackendAgy, "default"},
		{BackendCodex, "workspace-write"}, {BackendWerk, werkModeWorkspaceWrite},
		{BackendPiRPC, ""}, {"missing", ""},
	} {
		mode, err := r.RigStudioPermissionMode(tc.backend)
		if tc.mode != "" {
			if err != nil || mode != tc.mode {
				t.Fatalf("%s: %s %v", tc.backend, mode, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "claude, agy, codex, or werk") {
			t.Fatalf("unsupported %s: %v", tc.backend, err)
		}
	}
	reg := regs[BackendClaude]
	reg.Catalog = PiRPCCatalog()
	regs["not-pi"] = reg
	if _, err := r.RigStudioPermissionMode("not-pi"); err == nil {
		t.Fatal("backend alias bypassed unsupported approval grade")
	}
	for _, backend := range []string{BackendClaude, BackendAgy, BackendCodex, BackendWerk} {
		reg := regs[backend]
		reg.Catalog = PiRPCCatalog()
		regs["no-approval-"+backend] = reg
		if _, err := r.RigStudioPermissionMode("no-approval-" + backend); err == nil {
			t.Fatalf("no-approval-%s bypassed missing native approval capability", backend)
		}
	}
	reg = regs[BackendClaude]
	regs["renamed-capable"] = reg
	if mode, err := r.RigStudioPermissionMode("renamed-capable"); err != nil || mode != "default" {
		t.Fatalf("capability gate branches on name: %s %v", mode, err)
	}
}

func TestRigStudioCompactIsRecognizedAndPreapproved(t *testing.T) {
	t.Parallel()
	rec := Record{Root: t.TempDir(), CompanionRole: companionRoleRigStudio}
	for _, tool := range []string{"compact", "ws/compact", "mcp__ws__compact", "mcp_ws_compact"} {
		canonical, write, ok := rigStudioWSMCPTool(tool)
		if !ok || write || canonical != "compact" {
			t.Fatalf("rigStudioWSMCPTool(%q) = (%q, %v, %v), want compact, read-only, recognized", tool, canonical, write, ok)
		}
		if !rigStudioApprovalAllows(PermissionPolicy{}, rec, ApprovalRequest{Tool: tool, Input: json.RawMessage(`{}`)}) {
			t.Fatalf("Rig Studio approval rejected preapproved %q", tool)
		}
	}
}

func TestRigStudioFixedModeOperations(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk} {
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
	t.Parallel()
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
	t.Parallel()
	finished := json.RawMessage(`{"seq":1,"endedAt":4,"toolNames":["Write"]}`)
	finishedMCPWrite := json.RawMessage(`{"seq":1,"endedAt":4,"toolNames":["ws/fs.write"]}`)
	finishedWerkEdit := json.RawMessage(`{"seq":1,"endedAt":4,"toolNames":["fs.edit"]}`)
	finishedMaterialize := json.RawMessage(`{"seq":1,"endedAt":4,"toolNames":["ws/studio.materialize"]}`)
	finishedClaudeWrite := json.RawMessage(`{"seq":1,"endedAt":4,"toolNames":["mcp__ws__fs_write"]}`)
	finishedAgyWrite := json.RawMessage(`{"seq":1,"endedAt":4,"toolNames":["mcp_ws_fs_write"]}`)
	read := json.RawMessage(`{"seq":2,"endedAt":8,"toolNames":["Read"]}`)
	readFS := json.RawMessage(`{"seq":2,"endedAt":8,"toolNames":["ws/fs.read"]}`)
	for _, tc := range []struct {
		name string
		ev   Event
		want bool
	}{
		{"write", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finished}}}, true},
		{"codex-fs-write", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finishedMCPWrite}}}, true},
		{"werk-fs-edit", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finishedWerkEdit}}}, true},
		{"materialize", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finishedMaterialize}}}, true},
		{"claude-fs-write", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finishedClaudeWrite}}}, true},
		{"agy-fs-write", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finishedAgyWrite}}}, true},
		{"tokens", Event{Live: &wslive.Event{Text: "token"}}, false},
		{"tool-start", Event{Live: &wslive.Event{Batches: []json.RawMessage{finished}}}, false},
		{"turn-end", Event{TurnEnd: true}, false},
		{"replay", Event{Replay: true, ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finished}}}, false},
		{"later-read", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finished, read}}}, false},
		{"later-fs-read", Event{ToolBoundary: true, Live: &wslive.Event{Batches: []json.RawMessage{finishedMCPWrite, readFS}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rigStudioWriteCompleted(tc.ev); got != tc.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestRigStudioStateAndMutationApproval(t *testing.T) {
	t.Parallel()
	rec := Record{Root: t.TempDir(), CompanionRole: companionRoleRigStudio}
	tools := append([]string(nil), RigStudioPreapprovedTools...)
	tools = append(tools, "studio.file_delete", "studio.file_rename")
	for _, canonical := range tools {
		mutation := canonical == "studio.file_delete" || canonical == "studio.file_rename"
		for _, tool := range []string{canonical, "ws/" + canonical, "wsflow/" + canonical, "mcp__ws__" + strings.ReplaceAll(canonical, ".", "_"), "mcp_wsflow_" + strings.ReplaceAll(canonical, ".", "_")} {
			got, write, ok := rigStudioWSMCPTool(tool)
			if !ok || got != canonical || write != mutation {
				t.Fatalf("%s: canonical=%s write=%v recognized=%v", tool, got, write, ok)
			}
			if allowed := companionApprovalAllows(rec, ApprovalRequest{Tool: tool, Input: json.RawMessage(`{"path":"clips-v2/a.clip2.json","new_path":"clips-v2/b.clip2.json"}`)}); allowed == mutation {
				t.Fatalf("%s: auto-approved=%v", tool, allowed)
			}
		}
		input, _ := json.Marshal(map[string]any{
			"serverName": "ws", "message": "Allow the ws MCP server to run tool \"" + canonical + "\"?",
			"_meta": map[string]any{"codex_approval_kind": "mcp_tool_call", "tool_params": map[string]any{}},
		})
		rec.Backend = BackendCodex
		if allowed := companionApprovalAllows(rec, ApprovalRequest{Tool: "mcpServer/elicitation/request", Input: input}); allowed == mutation {
			t.Fatalf("Codex %s: auto-approved=%v", canonical, allowed)
		}
	}
}

func TestRigStudioCaptureIsPreapprovedReadOnly(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"studio.capture", "studio_capture", "mcp__ws__studio_capture"} {
		canonical, write, ok := rigStudioWSMCPTool(name)
		if !ok || write || canonical != "studio.capture" {
			t.Fatalf("classification %s = %s write=%v known=%v", name, canonical, write, ok)
		}
	}
	found := false
	for _, name := range RigStudioPreapprovedTools {
		if name == "studio.capture" {
			found = true
		}
	}
	if !found {
		t.Fatal("studio.capture is not preapproved")
	}
}

func TestRigStudioViewAttachmentIsPreapprovedReadOnly(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"studio.view_attachment", "studio_view_attachment", "mcp__ws__studio_view_attachment"} {
		canonical, write, ok := rigStudioWSMCPTool(name)
		if !ok || write || canonical != "studio.view_attachment" {
			t.Fatalf("classification %s = %s write=%v known=%v", name, canonical, write, ok)
		}
	}
	found := false
	for _, name := range RigStudioPreapprovedTools {
		if name == "studio.view_attachment" {
			found = true
		}
	}
	if !found {
		t.Fatal("studio.view_attachment is not preapproved")
	}
}

func TestRigStudioMaterializeIsWritePackBoundAndListed(t *testing.T) {
	t.Parallel()
	rec := Record{Root: t.TempDir(), CompanionRole: companionRoleRigStudio}
	for _, tool := range []string{"studio.materialize", "studio_materialize", "ws/studio.materialize", "wsflow/studio.materialize", "mcp__ws__studio_materialize", "mcp_wsflow_studio_materialize"} {
		canonical, write, ok := rigStudioWSMCPTool(tool)
		if !ok || !write || canonical != "studio.materialize" {
			t.Fatalf("rigStudioWSMCPTool(%q) = (%q, %v, %v), want studio.materialize, write, recognized", tool, canonical, write, ok)
		}
		if !rigStudioPackBound(tool) {
			t.Fatalf("rigStudioPackBound(%q) = false", tool)
		}
		if !companionApprovalAllows(rec, ApprovalRequest{Tool: tool, Input: json.RawMessage(`{"clip_key":"phone_browse"}`)}) {
			t.Fatalf("companionApprovalAllows(%q) = false", tool)
		}
	}
	if !slices.Contains(RigStudioToolset, "studio.materialize") {
		t.Fatal("studio.materialize missing from RigStudioToolset")
	}
	if slices.Contains(RigStudioPreapprovedTools, "studio.materialize") {
		t.Fatal("studio.materialize must not be in RigStudioPreapprovedTools")
	}
}
