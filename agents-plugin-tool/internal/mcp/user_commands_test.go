package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// userCommandTestHost is the daemon's user commands over the real registry: the
// conversations in leads are open hosted leads, bound to one worktree.
type userCommandTestHost struct {
	reg   *wsusercmd.Registry
	root  string
	leads map[string]bool
}

func (h *userCommandTestHost) Commands(conversation string) ([]wsusercmd.Command, error) {
	return h.reg.List(conversation, h.root), nil
}

func (h *userCommandTestHost) Lead(conversation string) error {
	if !h.leads[conversation] {
		return errors.New("not an open hosted lead")
	}
	return nil
}

func (h *userCommandTestHost) Register(conversation string, in wsusercmd.Input) (wsusercmd.Command, wsusercmd.Outcome, error) {
	return h.reg.Set(conversation, h.root, in)
}

func (h *userCommandTestHost) Unregister(conversation, id string) error {
	return h.reg.Remove(conversation, h.root, id)
}

type userCommandFixture struct {
	t    *testing.T
	s    *Server
	key  string
	root string
	host *userCommandTestHost
}

func newUserCommandFixture(t *testing.T) *userCommandFixture {
	t.Helper()
	useLeadProfile(t)
	root := t.TempDir()
	mustWrite(t, root, "README.md", "x\n")
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	reg, err := wsusercmd.Open(filepath.Join(t.TempDir(), wsusercmd.StoreName), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	host := &userCommandTestHost{reg: reg, root: "/worktree", leads: map[string]bool{"lead": true}}
	s := NewServer(root, "test")
	// Register after reg.Close so LIFO closes the server before its command registry.
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 900003, root, nil))
	s.conversation = "lead"
	s.userCommands = func() UserCommandHost { return host }
	return &userCommandFixture{t: t, s: s, key: key, root: root, host: host}
}

func (f *userCommandFixture) call(name string, args map[string]any) (string, bool) {
	f.t.Helper()
	return callExecTool(f.t, f.s, f.key, name, args)
}

func (f *userCommandFixture) listed(name string) bool {
	raw, _ := json.Marshal(f.s.filteredTools())
	return strings.Contains(string(raw), `"name":"`+name+`"`)
}

func TestUserCommandToolsRegisterReplaceUnregister(t *testing.T) {
	f := newUserCommandFixture(t)
	args := map[string]any{"id": "build", "label": "Build", "description": "compile", "command": "make all"}
	text, isErr := f.call("session.register_user_command", args)
	if isErr || !strings.Contains(text, "id: build") || !strings.Contains(text, "status: registered") {
		t.Fatalf("register = %q, %v", text, isErr)
	}
	revision := regexp.MustCompile(`revision: (\d+)`).FindStringSubmatch(text)
	if revision == nil {
		t.Fatalf("no revision in %q", text)
	}
	// The same definition again: unchanged, same revision.
	again, isErr := f.call("session.register_user_command", args)
	if isErr || !strings.Contains(again, "status: unchanged") || !strings.Contains(again, "revision: "+revision[1]) {
		t.Fatalf("again = %q, %v", again, isErr)
	}
	args["command"] = "make clean all"
	replaced, isErr := f.call("session.register_user_command", args)
	if isErr || !strings.Contains(replaced, "status: replaced") || strings.Contains(replaced, "revision: "+revision[1]) {
		t.Fatalf("replace = %q, %v", replaced, isErr)
	}
	if got, ok := f.host.reg.Get("lead", "/worktree", "build"); !ok || got.Line != "make clean all" {
		t.Fatalf("stored %+v %v", got, ok)
	}
	// Optional prompt and cwd round-trip cleanly.
	withExtras, isErr := f.call("session.register_user_command", map[string]any{
		"id":      "lint",
		"label":   "Lint",
		"command": "make lint",
		"prompt":  "Fix any lint errors in pkg/",
		"cwd":     "pkg",
	})
	if isErr || !strings.Contains(withExtras, "status: registered") {
		t.Fatalf("with prompt+cwd = %q, %v", withExtras, isErr)
	}
	if got, ok := f.host.reg.Get("lead", "/worktree", "lint"); !ok || got.Prompt != "Fix any lint errors in pkg/" || got.Cwd != "pkg" || got.Source != wsusercmd.SourceAgent {
		t.Fatalf("stored with prompt+cwd: %+v %v", got, ok)
	}
	// Invalid cwd syntax is refused cleanly.
	if text, isErr := f.call("session.register_user_command", map[string]any{
		"id":      "badcwd",
		"label":   "Bad",
		"command": "true",
		"cwd":     "a\nb",
	}); !isErr || !strings.Contains(text, "cwd") {
		t.Fatalf("bad cwd = %q, %v", text, isErr)
	}
	jsonText, isErr := f.call("session.register_user_command", map[string]any{"id": "b2", "label": "B2", "command": "true", "format": "json"})
	var parsed struct {
		ID       string `json:"id"`
		Revision int64  `json:"revision"`
		Status   string `json:"status"`
	}
	if isErr || json.Unmarshal([]byte(jsonText), &parsed) != nil || parsed.ID != "b2" || parsed.Revision == 0 || parsed.Status != "registered" {
		t.Fatalf("json = %q, %v", jsonText, isErr)
	}
	if text, isErr := f.call("session.unregister_user_command", map[string]any{"id": "build"}); isErr || !strings.Contains(text, "status: unregistered") {
		t.Fatalf("unregister = %q, %v", text, isErr)
	}
	if text, isErr := f.call("session.unregister_user_command", map[string]any{"id": "build"}); !isErr || !strings.Contains(text, "no such user command") {
		t.Fatalf("second unregister = %q, %v", text, isErr)
	}
}

func TestUserCommandToolsRefuseOverLimitsClearly(t *testing.T) {
	f := newUserCommandFixture(t)
	for i := range wsusercmd.MaxPerScope {
		id := "c" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		if text, isErr := f.call("session.register_user_command", map[string]any{"id": id, "label": id, "command": "true"}); isErr {
			t.Fatalf("command %d: %s", i, text)
		}
	}
	text, isErr := f.call("session.register_user_command", map[string]any{"id": "one-more", "label": "x", "command": "true"})
	if !isErr || !strings.Contains(text, "at most 32 user commands") {
		t.Fatalf("33rd = %q, %v", text, isErr)
	}
	// Replacing at the cap works.
	if text, isErr := f.call("session.register_user_command", map[string]any{"id": "caa", "label": "x", "command": "echo replaced"}); isErr || !strings.Contains(text, "status: replaced") {
		t.Fatalf("replace at the cap = %q, %v", text, isErr)
	}
	for name, args := range map[string]map[string]any{
		"label":       {"id": "a", "label": strings.Repeat("l", 65), "command": "true"},
		"description": {"id": "a", "label": "l", "description": strings.Repeat("d", 257), "command": "true"},
		"command":     {"id": "a", "label": "l", "command": strings.Repeat("c", 4097)},
	} {
		if text, isErr := f.call("session.register_user_command", args); !isErr || !strings.Contains(text, name) || !strings.Contains(text, "at most") {
			t.Fatalf("%s = %q, %v", name, text, isErr)
		}
	}
}

// TestUserCommandToolsAreListedOnlyToAHostedLead: advertised to an authenticated
// open hosted lead using its own binding; refused (and unlisted) for a
// tokenless transport, a non-lead conversation and a daemon without the store;
// a supplied key or reply ID never selects the owner.
func TestUserCommandToolsAreListedOnlyToAHostedLead(t *testing.T) {
	f := newUserCommandFixture(t)
	for _, name := range []string{"session.list_user_commands", "session.register_user_command", "session.unregister_user_command"} {
		if !f.listed(name) {
			t.Fatalf("%s is not listed to a hosted lead", name)
		}
		if !slices.Contains(LeadToolNames("dev"), name) {
			t.Fatalf("the runtime inventory lacks %s", name)
		}
	}
	args := map[string]any{"id": "build", "label": "Build", "command": "make"}
	// A non-lead conversation: unlisted and refused.
	f.s.conversation = "worker"
	if f.listed("session.register_user_command") {
		t.Fatal("listed to a non-lead conversation")
	}
	if text, isErr := f.call("session.register_user_command", args); !isErr || !strings.Contains(text, "open hosted lead") {
		t.Fatalf("non-lead = %q, %v", text, isErr)
	}
	// A tokenless transport (no trusted binding): a lead key alone never names the owner.
	f.s.conversation = ""
	if f.listed("session.unregister_user_command") {
		t.Fatal("listed to a connection with no binding")
	}
	if text, isErr := f.call("session.register_user_command", args); !isErr || !strings.Contains(text, "session token") {
		t.Fatalf("tokenless = %q, %v", text, isErr)
	}
	// An arbitrary caller-supplied reply ID is an undeclared argument.
	f.s.conversation = "lead"
	forged := map[string]any{"id": "build", "label": "Build", "command": "make", "reply_id": "lead", "conversation": "other"}
	if text, isErr := f.call("session.register_user_command", forged); !isErr {
		t.Fatalf("forged owner argument admitted: %q", text)
	}
	if len(f.host.reg.List("lead", "/worktree")) != 0 {
		t.Fatal("a refused call stored a command")
	}
	// A daemon whose store could not open.
	f.s.userCommands = nil
	if f.listed("session.register_user_command") {
		t.Fatal("listed with no store")
	}
	if text, isErr := f.call("session.register_user_command", args); !isErr || !strings.Contains(text, "unavailable") {
		t.Fatalf("no store = %q, %v", text, isErr)
	}
	// An allowlisted profile (a clerk) stays gated even for a lead.
	f.s.userCommands = func() UserCommandHost { return f.host }
	t.Setenv(envAllowedTools, "git.status")
	if text, isErr := f.call("session.register_user_command", args); !isErr || !strings.Contains(text, "tool not available") {
		t.Fatalf("allowlist = %q, %v", text, isErr)
	}
}

// TestUserCommandToolsAreLeadOnlyForKeys: a delegate or leaf key may not call
// them even on a hosted connection.
func TestUserCommandToolsAreLeadOnlyForKeys(t *testing.T) {
	f := newUserCommandFixture(t)
	for _, role := range []toolRole{roleDelegate, roleLeaf} {
		key, err := f.s.sessions.mint(f.root, role, f.key)
		if err != nil {
			t.Fatal(err)
		}
		text, isErr := callExecTool(t, f.s, key, "session.list_user_commands", nil)
		if !isErr {
			t.Fatalf("%s key admitted: %q", role, text)
		}
	}
	if len(f.host.reg.List("lead", "/worktree")) != 0 {
		t.Fatal("a refused call stored a command")
	}
}

func TestUserCommandToolDescriptionsAreShippedText(t *testing.T) {
	t.Parallel()

	for _, tool := range userCommandTools() {
		description, _ := tool["description"].(string)
		assertShippedToolDescription(t, fmt.Sprint(tool["name"]), description)
	}
}

func assertShippedToolDescription(t *testing.T, name, description string) {
	t.Helper()
	for _, leak := range []string{"ws/", "wsflow", "ws:", "agents-plugin", "ai-docs", "ticket", "devenv", "scripts/install-claude-plugin.sh"} {
		if strings.Contains(description, leak) {
			t.Errorf("%s description contains %q", name, leak)
		}
	}
	if regexp.MustCompile(`\b26\d{4}-|\b[0-9a-f]{7,40}\b`).MatchString(description) {
		t.Errorf("%s description cites a ticket stem or commit", name)
	}
}

func TestUserCommandRegisterDescriptionNamesOneShotRoute(t *testing.T) {
	t.Parallel()

	var description string
	for _, tool := range userCommandTools() {
		if tool["name"] == registerUserCommandTool {
			description, _ = tool["description"].(string)
			break
		}
	}
	if !strings.Contains(description, sessionCallUserTool) {
		t.Fatalf("register_user_command description does not name %s: %q", sessionCallUserTool, description)
	}
	if !strings.Contains(description, "persistent") && !strings.Contains(description, "standing") && !strings.Contains(description, "reusable") {
		t.Fatalf("register_user_command description lacks a persistent-only marker: %q", description)
	}
}

func TestUserCommandListAndSchemaBudget(t *testing.T) {
	f := newUserCommandFixture(t)
	for _, tool := range userCommandTools() {
		raw, err := json.Marshal(tool)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s schema bytes: %d", tool["name"], len(raw))
		if len(raw) > 1450 {
			t.Errorf("%s schema exceeds cap: %d", tool["name"], len(raw))
		}
	}
	text, bad := f.call(listUserCommandsTool, map[string]any{"format": "json"})
	if bad || strings.TrimSpace(text) != "[]" {
		t.Fatalf("empty JSON: %q %v", text, bad)
	}
	text, bad = f.call(listUserCommandsTool, nil)
	if bad || text != "(no user commands registered)" {
		t.Fatalf("empty text: %q %v", text, bad)
	}
	_, bad = f.call(registerUserCommandTool, map[string]any{"id": "build", "label": "Build", "command": "make", "prompt": "fix", "cwd": "pkg"})
	if bad {
		t.Fatal("register failed")
	}
	text, bad = f.call(listUserCommandsTool, map[string]any{"format": "json"})
	var commands []wsusercmd.Command
	if bad || json.Unmarshal([]byte(text), &commands) != nil || len(commands) != 1 || commands[0].ID != "build" {
		t.Fatalf("list: %q %v", text, bad)
	}
	text, bad = f.call(listUserCommandsTool, nil)
	for _, want := range []string{"id: build", "source: agent", "label: Build", "line: make", "prompt: fix", "cwd: pkg", "revision:"} {
		if bad || !strings.Contains(text, want) {
			t.Fatalf("text missing %q: %q %v", want, text, bad)
		}
	}
	if _, err := f.host.reg.CreateUser(f.host.root, wsusercmd.Input{ID: "mine", Label: "Mine", Line: "echo mine"}); err != nil {
		t.Fatal(err)
	}
	text, bad = f.call(listUserCommandsTool, map[string]any{"format": "json"})
	if bad || json.Unmarshal([]byte(text), &commands) != nil || len(commands) != 2 || commands[1].Source != wsusercmd.SourceUser {
		t.Fatalf("merged list: %q %v", text, bad)
	}
	for _, conversation := range []string{"worker", ""} {
		f.s.conversation = conversation
		if text, bad := f.call(listUserCommandsTool, nil); !bad {
			t.Fatalf("unauthorized list: %q", text)
		}
	}
}

func TestUserCommandListPayloadBudget(t *testing.T) {
	f := newUserCommandFixture(t)
	for i := 0; i < 8; i++ {
		_, _, err := f.host.Register("lead", wsusercmd.Input{ID: fmt.Sprintf("card%d", i), Label: "Card", Line: strings.Repeat("x", wsusercmd.MaxLine), Prompt: strings.Repeat("p", wsusercmd.MaxPrompt)})
		if err != nil {
			t.Fatal(err)
		}
	}
	all, _ := f.host.Commands("lead")
	raw, _ := json.Marshal(all)
	if len(raw) <= 49152 {
		t.Fatal("fixture must exceed ws/do cap")
	}
	text, bad := f.call(listUserCommandsTool, map[string]any{"format": "json"})
	var result truncatedUserCommands
	if bad || json.Unmarshal([]byte(text), &result) != nil {
		t.Fatalf("invalid response: %v", bad)
	}
	encoded, _ := json.Marshal(result)
	if len(encoded) > userCommandsJSONBudget || !result.Truncated || result.TotalCount != len(all) || result.ReturnedCount != len(result.Commands) || result.ReturnedCount == 0 || result.ReturnedCount >= len(all) {
		t.Fatalf("incorrect bounded result: %d bytes, %d/%d", len(encoded), result.ReturnedCount, result.TotalCount)
	}
	for i, card := range result.Commands {
		if card != all[i] {
			t.Fatalf("card %d changed or reordered", i)
		}
	}
	// Inside ws/do the list keeps its plain array shape past the direct
	// budget (asserted in the script: the outer return keeps its own cap).
	value, ok := doValue(t, runDo(t, f.s, f.key, `const r = ws.session.list_user_commands();
const t = ws.session.list_user_commands({format:"text"});
return {array: Array.isArray(r), count: r.length, last: r[r.length - 1].id, line: r[0].line.length, text: t.length, cut: t.includes("[truncated:")};`)).(map[string]any)
	if !ok || value["array"] != true || value["count"] != float64(len(all)) || value["last"] != all[len(all)-1].ID ||
		value["line"] != float64(len(all[0].Line)) || value["text"] != float64(len(formatUserCommands(all))) || value["cut"] != false {
		t.Fatalf("ws/do list = %v, want the whole %d-command array and text", value, len(all))
	}
	text, bad = f.call(listUserCommandsTool, nil)
	encoded, _ = json.Marshal(text)
	if bad || len(encoded) > userCommandsJSONBudget || !strings.Contains(text, "[truncated:") {
		t.Fatal("text output unbounded")
	}
}

func TestUserCommandListEscapedFirstPreview(t *testing.T) {
	t.Parallel()

	commands := []wsusercmd.Command{{ID: "dense", Line: strings.Repeat("\x01\u754c", 10000)}}
	result, ok := boundedUserCommands(commands).(truncatedUserCommands)
	if !ok || !result.Truncated || result.ReturnedCount != 1 {
		t.Fatal("missing first preview")
	}
	raw, _ := json.Marshal(result)
	if len(raw) > userCommandsJSONBudget || !utf8.ValidString(result.Commands[0].Line) || !strings.HasPrefix(commands[0].Line, result.Commands[0].Line) {
		t.Fatal("invalid preview")
	}
}
