package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func whiteboardFolder(_, key string) wswhiteboard.FolderStore {
	dir, _ := wsdashboard.Dir("")
	return wswhiteboard.FolderStore{Dir: whiteboardBoardDir(dir, wsmailbox.ReplyID(key))}
}

// boardOwnerCloseOnce guards Server.Close()+joinDashboardNudges so
// restartTestBoardOwner can close the superseded owner mid-test without
// triggering a double close when t.Cleanup runs.
var boardOwnerCloseOnce sync.Map

func closeTestBoardOwner(t *testing.T, s *Server) {
	t.Helper()
	if s == nil {
		return
	}
	v, _ := boardOwnerCloseOnce.LoadOrStore(s, &sync.Once{})
	v.(*sync.Once).Do(func() {
		s.Close()
		joinDashboardNudges(t, s)
	})
}

func newTestBoardOwner(t *testing.T, root, version string) *Server {
	t.Helper()
	return newTestBoardOwnerWithEnv(t, root, version, nil)
}

// newTestBoardOwnerWithEnv is newTestBoardOwner for a Server whose
// connection environment is env (nil: the process environment). The board
// stores live under env's WS_CACHE_HOME, so a parallel test never shares
// them through the process environment.
func newTestBoardOwnerWithEnv(t *testing.T, root, version string, env []string) *Server {
	t.Helper()
	cacheHome := ""
	if env != nil {
		cacheHome = newProcEnv(env).get("WS_CACHE_HOME")
		if cacheHome == "" {
			t.Fatal("newTestBoardOwnerWithEnv: env carries no WS_CACHE_HOME")
		}
	}
	dashDir, err := wsdashboard.Dir(cacheHome)
	if err != nil {
		t.Fatal(err)
	}
	boards := NewWhiteboardStores(dashDir, nil)
	t.Cleanup(func() {
		if err := boards.Close(); err != nil {
			t.Errorf("close boards: %v", err)
		}
	})
	t.Cleanup(func() { drainMCPBackground(t) })
	s := NewServerWithOptions(ServerOptions{Root: root, Version: version, BoardOwner: true, Boards: boards, Env: env})
	// Register after drainMCPBackground and boards.Close so LIFO closes the server
	// and joins its nudge sender before draining background work and closing stores.
	t.Cleanup(func() {
		closeTestBoardOwner(t, s)
		boardOwnerCloseOnce.Delete(s)
	})
	return s
}

func restartTestBoardOwner(t *testing.T, old *Server, root, version string) *Server {
	t.Helper()
	closeTestBoardOwner(t, old)
	if err := old.sessions.boards.Close(); err != nil {
		t.Fatalf("close boards for restart: %v", err)
	}
	var env []string
	if old.env != nil {
		env = old.env.list
	}
	return newTestBoardOwnerWithEnv(t, root, version, env)
}

// whiteboardFixture is one lead session in a fresh git repository, with the
// shipped rsrc tree so refusals and manual renders read the real playbook.
type whiteboardFixture struct {
	source *DashboardSessionSource
	s      *Server
	key    string
	root   string
	id     int
	// cacheHome and configHome are the fixture's WS_CACHE_HOME and
	// WS_CONFIG_HOME; env is the Server's connection environment that
	// carries them (nil when newWhiteboardFixture set them on the process).
	cacheHome  string
	configHome string
	env        []string
}

func newWhiteboardFixture(t *testing.T) *whiteboardFixture {
	t.Helper()
	useLeadProfile(t)
	t.Setenv("WS_RSRC_ROOT", filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	t.Setenv("WS_SKILLS_ROOT", filepath.Join(t.TempDir(), "missing-skills"))
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	t.Setenv("WS_CONFIG_HOME", configHome)
	f := newWhiteboardFixtureWith(t, nil)
	f.cacheHome, f.configHome = cacheHome, configHome
	return f
}

// newParallelWhiteboardFixture is newWhiteboardFixture for a test under
// t.Parallel(): its cache and config homes reach the Server only through its
// connection environment (ServerOptions.Env), so test code resolves them
// from f.cacheHome / f.configHome or f.s.configOptions(), never os.Getenv.
// WS_RSRC_ROOT and WS_SKILLS_ROOT are left unset: no production path reads
// them (workflow packages resolve through WS_RSRC_DEV_CHECKOUT, which
// TestMain sets). Production paths that still resolve a root from the
// process environment (DashboardSessionSource, wsmailbox.Paths{},
// NewAgentKeyStore, wscred defaults) would see TestMain's shared roots
// instead, so tests reaching them stay sequential on newWhiteboardFixture.
func newParallelWhiteboardFixture(t *testing.T) *whiteboardFixture {
	t.Helper()
	return newParallelWhiteboardFixtureEnv(t)
}

// newParallelWhiteboardFixtureEnv is newParallelWhiteboardFixture with extra
// connection environment entries ("KEY=value").
func newParallelWhiteboardFixtureEnv(t *testing.T, kv ...string) *whiteboardFixture {
	t.Helper()
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	env := parallelTestEnv(t, append([]string{"WS_CACHE_HOME=" + cacheHome, "WS_CONFIG_HOME=" + configHome}, kv...)...)
	f := newWhiteboardFixtureWith(t, env)
	f.cacheHome, f.configHome, f.env = cacheHome, configHome, env
	return f
}

func newWhiteboardFixtureWith(t *testing.T, env []string) *whiteboardFixture {
	t.Helper()
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	s := newTestBoardOwnerWithEnv(t, root, "test", env)
	// The harness the knob's bucket defaults to; tests switch it to model
	// another harness's server.
	s.sessionHarness = "claude"
	key, loginRoot := parseLoginResponse(t, callLogin(t, s, 910000, root, nil))
	t.Cleanup(func() { drainMCPBackground(t) })
	return &whiteboardFixture{s: s, key: key, root: loginRoot, id: 1}
}

func (f *whiteboardFixture) call(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	if _, ok := args["session_key"]; !ok {
		args["session_key"] = f.key
	}
	f.id++
	return callToolOnce(t, f.s, f.id, name, args)
}

func (f *whiteboardFixture) update(t *testing.T, commands string) string {
	t.Helper()
	resp := f.call(t, "whiteboard.update", map[string]any{"commands": commands})
	if isToolError(resp) {
		t.Fatalf("whiteboard.update(%s) failed: %s", commands, toolText(t, resp))
	}
	return toolText(t, resp)
}

// embedDirCommand is the wb:embed-dir command for dir; attribute values are
// never decoded, so the path is written as is.
func embedDirCommand(dir string) string {
	return `<wb:embed-dir path="` + dir + `"/>`
}

// collapseSpace makes prose assertions insensitive to whitespace and wrapping.
func collapseSpace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func (f *whiteboardFixture) dir() string {
	return f.s.sessions.boards.boardsRoot()
}

func (f *whiteboardFixture) replyID() string {
	return wsmailbox.ReplyID(f.key)
}

func (f *whiteboardFixture) pageDir() string {
	return f.s.sessions.boards.boardDirForKey(f.key)
}

func (f *whiteboardFixture) embeds(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), f.replyID()+"-") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

func isToolError(resp string) bool {
	return strings.Contains(resp, `"isError":true`) || strings.Contains(resp, `"error":{`)
}

func resultLine(t *testing.T, text, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}
	t.Fatalf("result has no %q line:\n%s", prefix, text)
	return ""
}

func excludeEntries(t *testing.T, root string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "/ai-docs/whiteboards/\n")
}

func TestWhiteboardQueryEnumParity(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="test"><wb:add class="technical"><wb:title>example</wb:title><wb:why>detail</wb:why></wb:add></wb:topic>`)
	for _, tc := range []struct {
		name, args           string
		directError, doError string
	}{
		{"scalar status", `{"status":"open"}`, "", ""},
		{"all statuses", `{"status":["open","answered","assumed","commented","withdrawn","superseded"]}`, "", ""},
		{"all fields", `{"fields":["options","recommendation","rationale","answer","answered_at","answer_quote","links"]}`, "", ""},
		{"payload wins", `{"payload":{"status":"open","fields":"rationale"},"status":"answered"}`, "", ""},
		// The direct parser accepts one field, but flat Code Mode fields has always been an array.
		{"scalar field", `{"fields":"rationale"}`, "", "fields: expected array"},
		{"status case", `{"status":"OPEN"}`, "payload.status", "status: value does not match schema alternatives"},
		{"status whitespace", `{"status":["open"," answered"]}`, "payload.status[1]", "status: value does not match schema alternatives"},
		{"status empty", `{"status":""}`, "payload.status", "status: value does not match schema alternatives"},
		{"field alias", `{"fields":["options","why"]}`, "payload.fields[1]", "fields: item 1: expected enum"},
		{"field case", `{"fields":["Answer"]}`, "payload.fields[0]", "fields: item 0: expected enum"},
		{"field whitespace", `{"fields":["answer "]}`, "payload.fields[0]", "fields: item 0: expected enum"},
		{"field empty", `{"fields":[""]}`, "payload.fields[0]", "fields: item 0: expected enum"},
		{"empty field list", `{"fields":[]}`, "payload.fields", "payload.fields"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var args map[string]any
			if err := json.Unmarshal([]byte(tc.args), &args); err != nil {
				t.Fatal(err)
			}
			direct := f.call(t, "whiteboard.query", args)
			text := toolText(t, direct)
			if isToolError(direct) != (tc.directError != "") || !strings.Contains(text, tc.directError) {
				t.Fatalf("direct: %s", text)
			}
			resp := runDo(t, f.s, f.key, "return ws.whiteboard.query("+tc.args+");")
			if tc.doError != "" {
				if !responseIsError(resp) || !strings.Contains(doResponseText(resp), tc.doError) {
					t.Fatalf("ws/do: %s", doResponseText(resp))
				}
				return
			}
			if got := doValue(t, resp); got != text || !strings.Contains(text, "example") {
				t.Fatalf("ws/do = %v, direct = %q", got, text)
			}
		})
	}
}

func TestWhiteboardToolsAdvertiseMinimalSchema(t *testing.T) {
	useLeadProfile(t)
	s := NewServer(t.TempDir(), "test")
	ordinaryToolInventory(t, s)
	var resp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, tool := range resp.Result.Tools {
		if tool.Name != "whiteboard.update" && tool.Name != "whiteboard.query" {
			continue
		}
		found++
		props, _ := tool.InputSchema["properties"].(map[string]any)
		var names []string
		for name := range props {
			names = append(names, name)
		}
		sort.Strings(names)
		switch tool.Name {
		case "whiteboard.update":
			if strings.Join(names, ",") != "commands,session_key" {
				t.Fatalf("%s advertises %v, want only session_key and commands", tool.Name, names)
			}
			if commands, _ := props["commands"].(map[string]any); commands["type"] != "string" {
				t.Fatalf("%s commands must be a string: %v", tool.Name, commands)
			}
		case "whiteboard.query":
			if strings.Join(names, ",") != "body,closed,depth,entries,entry,fields,id,ids,kind,last,limit,max_bytes,offset,panel,payload,session_key,since,status,text,topic" {
				t.Fatalf("%s advertises %v, want query filters plus session_key and legacy payload", tool.Name, names)
			}
			if payload, _ := props["payload"].(map[string]any); payload["type"] != "object" || payload["properties"] != nil {
				t.Fatalf("%s payload must be an opaque object: %v", tool.Name, payload)
			}
		}
		if !strings.Contains(tool.Description, "Lead-only") || !strings.Contains(tool.Description, "`whiteboard` playbook") {
			t.Fatalf("%s description must be lead-only and point at the whiteboard playbook: %q", tool.Name, tool.Description)
		}
	}
	if found != 2 {
		t.Fatalf("tools/list advertised %d whiteboard tools, want 2", found)
	}
}

// A description naming a sibling tool must name the runtime namespace, so
// wsflow's tools/list does not point at ws tools it does not serve.
func TestToolDescriptionsNameRuntimeNamespace(t *testing.T) {
	useLeadProfile(t)
	t.Setenv(envNamespace, "wsflow")
	// Pin wsflow: this contract spans wsflow tools (tickets.sage_stamp ->
	// git.commit); a plain TempDir must not fall back to Vanilla hiding.
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	ordinaryToolInventory(t, s)
	var resp struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"whiteboard.update":  "wsflow/playbook.read",
		"whiteboard.query":   "wsflow/playbook.read",
		"tickets.sage_stamp": "wsflow/git.commit",
	}
	for _, tool := range resp.Result.Tools {
		ref, ok := want[tool.Name]
		if !ok {
			continue
		}
		delete(want, tool.Name)
		if !strings.Contains(tool.Description, ref) || strings.Contains(tool.Description, "(ws/") || strings.Contains(tool.Description, " ws/") {
			t.Fatalf("%s description must name %q, not ws/: %q", tool.Name, ref, tool.Description)
		}
	}
	if len(want) != 0 {
		t.Fatalf("tools/list did not advertise %v", want)
	}
}

func TestWhiteboardUpdateWritesNoEmbedSnapshots(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	for i := 0; i < 2; i++ {
		text := f.update(t, ``)
		if strings.Contains(text, "embed:") {
			t.Fatalf("update returned an embed line: %s", text)
		}
	}
	if names := f.embeds(t, f.dir()); len(names) != 0 {
		t.Fatalf("update wrote embed snapshots: %v", names)
	}
}

func TestWhiteboardEmbedDirIsDeprecatedNoop(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	host := t.TempDir()
	f.update(t, ``)
	before, ok := f.s.sessions.readState(f.key, partAll)
	if !ok {
		t.Fatal("read state before deprecated command")
	}
	text := f.update(t, embedDirCommand(host))
	if !strings.Contains(text, "info: wb:embed-dir is deprecated and ignored; embed HTML snapshots are no longer rendered.") || strings.Contains(text, "embed:") {
		t.Fatalf("deprecated command result: %s", text)
	}
	after, ok := f.s.sessions.readState(f.key, partAll)
	if !ok {
		t.Fatal("read state after deprecated command")
	}
	before.Whiteboard.Seq = after.Whiteboard.Seq
	if !reflect.DeepEqual(before.Whiteboard, after.Whiteboard) {
		t.Fatalf("deprecated command stored state: before=%+v after=%+v", before.Whiteboard, after.Whiteboard)
	}
	if entries, err := os.ReadDir(host); err != nil || len(entries) != 0 {
		t.Fatalf("deprecated command wrote host files: %v, %v", entries, err)
	}
}

func TestWhiteboardIgnoresUnwritableExclude(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	exclude := filepath.Join(f.root, ".git", "info", "exclude")
	os.Remove(exclude)
	if err := os.MkdirAll(exclude, 0o755); err != nil {
		t.Fatal(err)
	}
	f.update(t, ``)
	if _, err := os.Stat(filepath.Join(f.root, "ai-docs", "whiteboards")); !os.IsNotExist(err) {
		t.Fatalf("created repository board directory: %v", err)
	}
	if entries, err := os.ReadDir(exclude); err != nil || len(entries) != 0 {
		t.Fatalf("changed git exclude: %v %v", entries, err)
	}
}

func TestWhiteboardRefusalsCarryProblemsAndPlaybookPointer(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	resp := f.call(t, "whiteboard.update", map[string]any{"commands": `<wb:answer id="9" value="a">a</wb:answer>
<wb:topic name="t"><wb:add class="policy" color="red"><wb:title>x</wb:title></wb:add></wb:topic>
<wb:mystery/>`})
	text := toolText(t, resp)
	if !isToolError(resp) {
		t.Fatalf("a bad batch must be refused: %s", text)
	}
	for _, want := range []string{
		"nothing was applied",
		"command 1 <wb:answer> (line 1) (09): not in the store",
		"command 2 <wb:add> (line 2): unknown attribute color",
		"command 3 <wb:mystery> (line 3): unknown command",
		"Syntax and commands: the `whiteboard` playbook (ws/playbook.read).",
	} {
		if !strings.Contains(collapseSpace(text), want) {
			t.Fatalf("update refusal missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "## Command syntax") || strings.Contains(text, "## Commands") || strings.Contains(text, "## Query") {
		t.Fatalf("the update refusal must not repeat playbook sections:\n%s", text)
	}
	assertWhiteboardUncommittedForTest(t, f.pageDir())

	resp = f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"status": "done"}})
	text = toolText(t, resp)
	if !isToolError(resp) || !strings.Contains(text, "payload.status: must be one of") {
		t.Fatalf("query refusal must carry the problem: %s", text)
	}
	if !strings.Contains(text, "## Query") || !strings.Contains(text, "whiteboard.query before asks") || strings.Contains(text, "## Commands") || strings.Contains(text, "## Command syntax") {
		t.Fatalf("query refusal must repeat the Query section and not the Commands section: %s", text)
	}
	// Every problem is listed in one refusal, with the grammar.
	resp = f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"depth": "deep", "fields": []any{"answer", "bogus"}, "extra": 1}})
	text = toolText(t, resp)
	for _, want := range []string{"payload.depth: must be one of topics, items, summary, full", "payload.fields[1]: must be one of", "payload.extra: unknown field", "whiteboard.query before asks"} {
		if !isToolError(resp) || !strings.Contains(text, want) {
			t.Fatalf("query refusal missing %q: %s", want, text)
		}
	}
}

// The retired payload argument goes through the full tools/call path, whose
// central precheck would otherwise refuse it as an undeclared argument with
// no migration hint (handlerOwnedArguments defers it to the handler).
func TestWhiteboardUpdateRefusesTheRetiredPayloadArgument(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	for name, payload := range map[string]any{
		"object": map[string]any{"add": []any{map[string]any{"class": "policy", "topic": "t", "title": "x"}}},
		"empty":  map[string]any{},
		"string": `{"add":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			resp := f.call(t, "whiteboard.update", map[string]any{"payload": payload})
			text := toolText(t, resp)
			if !isToolError(resp) {
				t.Fatalf("a payload argument must be refused: %s", text)
			}
			for _, want := range []string{
				"payload: no longer accepted; whiteboard.update takes commands",
				"nothing was applied",
				"Syntax and commands: the `whiteboard` playbook (ws/playbook.read).",
			} {
				if !strings.Contains(text, want) {
					t.Fatalf("payload refusal missing %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, "unknown argument") {
				t.Fatalf("the refusal must come from the handler, not the precheck: %s", text)
			}
		})
	}
	// Carrying both is still a refusal, and nothing renders.
	resp := f.call(t, "whiteboard.update", map[string]any{"payload": map[string]any{}, "commands": ""})
	if !isToolError(resp) {
		t.Fatalf("payload beside commands must be refused: %s", resp)
	}
	if _, err := os.Stat(f.dir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused payload call must write nothing")
	}
	// An argument the handler does not own is still refused by the precheck.
	if resp := f.call(t, "whiteboard.update", map[string]any{"commands": "", "bogus": 1}); !isToolError(resp) {
		t.Fatalf("an undeclared argument must still be refused: %s", resp)
	}
}

func TestWhiteboardUpdateRefusesNonStringCommands(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	for name, commands := range map[string]any{
		"object": map[string]any{"add": []any{}},
		"array":  []any{"<wb:floor id=\"1\"/>"},
		"number": 7,
		"bool":   true,
	} {
		t.Run(name, func(t *testing.T) {
			resp := f.call(t, "whiteboard.update", map[string]any{"commands": commands})
			text := toolText(t, resp)
			if !isToolError(resp) || !strings.Contains(text, "commands: must be a string of wb: commands") || !strings.Contains(text, "Syntax and commands: the `whiteboard` playbook (ws/playbook.read).") {
				t.Fatalf("a non-string commands must be refused with the playbook pointer: %s", text)
			}
		})
	}
	if _, err := os.Stat(f.dir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused call must write nothing")
	}
}

func TestWhiteboardQueryAndTopicBodyThroughTools(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>settle me</wb:title></wb:add></wb:topic>
<wb:topic name="t"><wb:body>
background body-marker line
</wb:body></wb:topic>`)
	page := f.servedPage(t)
	if body, item := strings.Index(string(page), "body-marker"), strings.Index(string(page), "settle me"); body < 0 || item < 0 || body < item {
		t.Fatalf("a legacy body panel must render after the earlier item in write order (body %d, item %d)", body, item)
	}
	if strings.Contains(string(page), `id="wb-now"`) || strings.Contains(string(page), `class="now`) {
		t.Fatalf("the page must carry no Now slot")
	}
	f.update(t, `<wb:answer id="1" value="ok">(01) ok</wb:answer>`)
	// Once answered, the prior body is retained in lazy topic history.
	history, ok := f.source.ReadTopicHistory(wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}, "", []string{"t"}, "")
	if !ok || len(history) != 1 || !strings.Contains(string(history[0].HTML), "body-marker") {
		t.Fatal("the body must survive in served history after an unrelated update")
	}
	// An id query defaults to depth summary: the settled item's answer only.
	text := toolText(t, f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"id": 1}}))
	if !strings.Contains(text, "topic \"t\" [open]") || !strings.Contains(text, "\n  (01) [answered] [technical] settle me\n    answer: ok\n") || strings.Contains(text, "answer_quote") {
		t.Fatalf("query output:\n%s", text)
	}
	text = toolText(t, f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"id": 1, "depth": "full"}}))
	if !strings.Contains(text, `answer_quote: "(01) ok"`) {
		t.Fatalf("query output at depth full:\n%s", text)
	}
	if strings.Contains(text, "topic body:") {
		t.Fatalf("a query without topic must not print a body:\n%s", text)
	}
	text = toolText(t, f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"topic": "t", "body": true}}))
	if !strings.Contains(text, "topic body:") || !strings.Contains(text, "background body-marker line") || strings.Contains(text, "settle me") || !strings.Contains(text, "omitted:") || !strings.Contains(text, "answered 1") {
		t.Fatalf("query with topic must print the body and the items:\n%s", text)
	}
	text = toolText(t, f.call(t, "whiteboard.query", map[string]any{"topic": "t", "status": "answered", "depth": "items"}))
	if !strings.Contains(text, "settle me") {
		t.Fatalf("explicit status must show settled item:\n%s", text)
	}
	// Discovery exposes metadata and system history, not item detail/body.
	if text := toolText(t, f.call(t, "whiteboard.query", map[string]any{})); !strings.Contains(text, "topic \"t\" [open]") || strings.Contains(text, "topic body:") || strings.Contains(text, "background body-marker") || strings.Contains(text, "  (01) [answered]") {
		t.Fatalf("query with no payload must stay metadata-only:\n%s", text)
	}
	// wb:edit changes the stored body, and the next query shows the change.
	f.update(t, `<wb:topic name="t"><wb:edit><wb:old>body-marker</wb:old><wb:new>edited-marker</wb:new></wb:edit></wb:topic>`)
	text = toolText(t, f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"topic": "t", "body": true}}))
	if !strings.Contains(text, "background edited-marker line") || strings.Contains(text, "body-marker") {
		t.Fatalf("query after wb:edit:\n%s", text)
	}
}

// No update result carries a now_file line, and the retired Now file is no
// longer part of the board's files.
func TestWhiteboardUpdateResultHasNoNowFile(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	text := f.update(t, ``)
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "now_file:") {
			t.Fatalf("update result must carry no now_file line:\n%s", text)
		}
	}
	if retiredEmbedFile.MatchString("abc.now.md") {
		t.Fatalf("the file pattern must not match .now.md")
	}
}

// The stale-topic nudge reaches the update result as an info line, once per
// hour, and never the pages written to disk.
func TestWhiteboardUpdateResultCarriesStaleTopicNudge(t *testing.T) {
	f := newWhiteboardFixture(t)
	var bodies strings.Builder
	for _, name := range []string{"alpha", "beta", "gamma", "delta", "epsilon"} {
		bodies.WriteString(`<wb:topic name="` + name + `"><wb:body>notes on ` + name + "</wb:body></wb:topic>\n")
	}
	const warning = `discussing_without_open_items: "alpha", "beta", "delta", "epsilon", "gamma"`
	if text := f.update(t, bodies.String()); resultLine(t, text, "info: ") != warning {
		t.Fatalf("fresh topics must retain the structural warning without a stale nudge:\n%s", text)
	}
	// Seed an aged board under a fresh key: committed entry timestamps are
	// immutable, and aging only current content no longer makes a topic stale.
	key, err := f.s.sessions.mint(f.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	f.key = key
	old := time.Now().Add(-2 * time.Hour).UTC()
	if err := f.s.sessions.mutateRecord(f.key, partWhiteboard, func(rec *sessionRecord) error {
		_, problems := wswhiteboard.Apply(rec.Whiteboard, bodies.String(), wswhiteboard.Env{Now: old})
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "; "))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	text := f.update(t, ``)
	want := "5 of 5 open topics unchanged for 60+ min (alpha, beta, gamma, delta, epsilon); if merged and awaiting user sign-off, set awaiting-confirmation with a check; close (<wb:close/>) only after user confirmation (or if cancelled/folded/one-off)."
	if got := resultLine(t, text, "info: "); got != want+" "+warning {
		t.Fatalf("info line = %q\nwant        %q", got, want+" "+warning)
	}
	if strings.Contains(f.servedPage(t), "unchanged for") {
		t.Fatal("served page renders the response-only nudge")
	}
	if text := f.update(t, ``); resultLine(t, text, "info: ") != warning {
		t.Fatalf("a second update within the hour must retain only the structural warning:\n%s", text)
	}
}

func TestWhiteboardToolsRefuseSpawnedKeys(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	worker, err := f.s.sessions.mint(f.root, roleLead, f.key)
	if err != nil {
		t.Fatal(err)
	}
	delegate, err := f.s.sessions.mint(f.root, roleDelegate, f.key)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{worker, delegate} {
		for _, tool := range []string{"whiteboard.update", "whiteboard.query"} {
			resp := f.call(t, tool, map[string]any{"session_key": key})
			if !isToolError(resp) || !strings.Contains(resp, "not available to a spawned session") {
				t.Fatalf("%s with a spawned key must be refused: %s", tool, resp)
			}
		}
	}
	// The top-level lead works with the knob at its builtin off.
	f.update(t, ``)
}

// The whiteboard is a top-level-lead channel, so with the knob on a worker
// key's workflow_manual keeps the knob-off text while its lead's manual
// carries the section.
func TestWhiteboardManualVariantsSkipSpawnedKeys(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on"})
	// A worker's key is lead-scoped with a parent; leaf scopes cannot call
	// workflow_manual at all.
	worker, err := f.s.sessions.mint(f.root, roleLead, f.key)
	if err != nil {
		t.Fatal(err)
	}
	if lead := toolText(t, f.call(t, "workflow_manual", map[string]any{"session_key": f.key})); !strings.Contains(lead, "### Whiteboard") || strings.Contains(lead, lineDiscussionNoCounter) {
		t.Fatalf("knob on: the top-level lead's manual must carry the whiteboard variants")
	}
	manual := toolText(t, f.call(t, "workflow_manual", map[string]any{"session_key": worker}))
	if strings.Contains(manual, "### Whiteboard") || !strings.Contains(manual, lineDiscussionNoCounter) {
		t.Fatalf("knob on: a spawned key's manual must keep the knob-off text:\n%s", manual)
	}
}

func TestWhiteboardKnobWriteDefaultsAndCatalog(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	if wsconfig.GlobalOnly(wsconfig.ItemWorkflowWhiteboardEnabled) {
		t.Fatalf("workflow.whiteboard_enabled must resolve through every scope")
	}
	entry := registryEntryByKey(wsconfig.ItemWorkflowWhiteboardEnabled)
	if !entry.HarnessBucketed() || !entry.RequiresLeadAuthority || !entry.RepoScoped() {
		t.Fatalf("whiteboard entry must be harness-bucketed, lead-only, and repo-scoped: %+v", entry)
	}
	if got, want := entry.RepoKey(), "workflow.whiteboard_enabled.<claude|codex|agy|werk|pi-rpc|all>"; got != want {
		t.Fatalf("RepoKey = %q, want %q", got, want)
	}
	// agents.tier is harness-applicable but keeps its own structured writer.
	tier := registryEntryByKey("agents.tier")
	if tier.HarnessBucketed() || tier.RepoKey() != "agents.tier" {
		t.Fatalf("agents.tier must not take the bucket path: bucketed=%v repo key %q", tier.HarnessBucketed(), tier.RepoKey())
	}

	catalog := parseTuningCatalogResponse(t, f.call(t, "config.list", map[string]any{"format": "json"}))
	knob := requireTuningKnob(t, catalog, "workflow.whiteboard_enabled")
	assertFieldEnum(t, knob.ValueFields, "value", []string{"on", "off"})
	assertFieldEnum(t, knob.SelectorFields, "harness", []string{"claude", "codex", "agy", "werk", "pi-rpc", "*"})
	assertFieldEnum(t, knob.SelectorFields, "scope", wsconfig.ScopeSchemaEnum())
	if got := mustMarshalJSON(t, knob.Current); !strings.Contains(got, `"value":"off"`) || !strings.Contains(got, `"scope":"builtin"`) {
		t.Fatalf("catalog current value must be the builtin off: %s", got)
	}
	if !knob.RepoScope || knob.RepoKey != "workflow.whiteboard_enabled.<claude|codex|agy|werk|pi-rpc|all>" {
		t.Fatalf("catalog must offer the repo scope under the bucket keys: %+v", knob)
	}

	// No scope and no harness: global scope, the session's harness bucket.
	resp := toolText(t, f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on"}))
	if !strings.Contains(resp, "workflow.whiteboard_enabled.claude: on [scope:global]") || strings.Contains(resp, "shadowed") {
		t.Fatalf("a scope-less, harness-less write must land in the global claude bucket: %s", resp)
	}
	if v := readStoredOverrideIn(t, f.s.configOptions(), wsconfig.ScopeGlobal, f.root, "workflow.whiteboard_enabled.claude"); v != "on" {
		t.Fatalf("stored global claude bucket = %q", v)
	}
	catalog = parseTuningCatalogResponse(t, f.call(t, "config.list", map[string]any{"format": "json"}))
	if got := mustMarshalJSON(t, requireTuningKnob(t, catalog, "workflow.whiteboard_enabled").Current); !strings.Contains(got, `"value":"on"`) || !strings.Contains(got, `"scope":"global"`) {
		t.Fatalf("catalog current value must reflect the write: %s", got)
	}
	if got := toolText(t, f.call(t, "config.get", map[string]any{"key": "workflow.whiteboard_enabled"})); !strings.Contains(got, "workflow.whiteboard_enabled: on [scope:global]") {
		t.Fatalf("config.get must read the session's harness bucket: %s", got)
	}
	resp = toolText(t, f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "reset": true}))
	if !strings.Contains(resp, "workflow.whiteboard_enabled.claude: reset [scope:global]") || !strings.Contains(resp, "effective workflow.whiteboard_enabled: off [scope:builtin]") {
		t.Fatalf("a scope-less reset must clear the global claude bucket and echo global: %s", resp)
	}
	if v := readStoredOverrideIn(t, f.s.configOptions(), wsconfig.ScopeGlobal, f.root, "workflow.whiteboard_enabled.claude"); v != "" {
		t.Fatalf("reset must remove the global claude bucket, got %q", v)
	}

	// A write naming another harness lands in its bucket and is reported as
	// not applying to this session.
	resp = toolText(t, f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on", "harness": "codex"}))
	if !strings.Contains(resp, "workflow.whiteboard_enabled.codex: on [scope:global]") || !strings.Contains(resp, "shadowed: effective workflow.whiteboard_enabled: off [scope:builtin]") {
		t.Fatalf("a codex-bucket write from a claude session: %s", resp)
	}
	resp = toolText(t, f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on", "harness": "*", "scope": "project"}))
	if !strings.Contains(resp, "workflow.whiteboard_enabled.all: on [scope:project]") {
		t.Fatalf("harness * must store the all bucket: %s", resp)
	}
}

func TestWhiteboardKnobWriteRequiresLeadKeyAtEveryScope(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	delegate, err := f.s.sessions.mint(f.root, roleDelegate, f.key)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range wsconfig.ScopeSchemaEnum() {
		for _, key := range []string{"", delegate} {
			resp := f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on", "scope": scope, "session_key": key})
			if !isToolError(resp) {
				t.Fatalf("scope %s, key %q: a write without a lead session_key must be refused: %s", scope, key, resp)
			}
		}
	}
}

// readStoredOverride reads one scope's stored override for key without the
// layered fallback; "" when absent.
func readStoredOverride(t *testing.T, scope wsconfig.Scope, root, key string) string {
	t.Helper()
	return readStoredOverrideIn(t, wsconfig.Options{}, scope, root, key)
}

// readStoredOverrideIn is readStoredOverride under opts's config and cache
// homes (a parallel fixture's f.s.configOptions()).
func readStoredOverrideIn(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope, root, key string) string {
	t.Helper()
	if scope == wsconfig.ScopeRepo {
		opts.RepoRoot = root
	}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	rv, err := r.Get("", key)
	if err != nil {
		t.Fatal(err)
	}
	if rv.Scope != scope {
		return ""
	}
	return rv.Value
}

func (f *whiteboardFixture) tune(t *testing.T, args map[string]any) {
	t.Helper()
	args["key"] = "workflow.whiteboard_enabled"
	if resp := f.call(t, "config.tune", args); isToolError(resp) {
		t.Fatalf("config.tune(%v): %s", args, resp)
	}
}

func (f *whiteboardFixture) manualHasWhiteboard(t *testing.T, key string) bool {
	t.Helper()
	return strings.Contains(toolText(t, f.call(t, "workflow_manual", map[string]any{"session_key": key})), "### Whiteboard")
}

func TestWhiteboardKnobResolvesPerHarness(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.tune(t, map[string]any{"value": "on", "harness": "claude"})
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a global claude on must render the section in a claude session")
	}
	f.s.sessionHarness = "codex"
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a global claude on must not render the section in a codex session")
	}
	// The all bucket applies when the harness bucket is unset.
	f.tune(t, map[string]any{"value": "on", "harness": "*"})
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("the all bucket must apply to a codex session with no codex value")
	}
	f.tune(t, map[string]any{"value": "off", "harness": "codex"})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("the codex bucket must beat the all bucket")
	}
}

func TestWhiteboardKnobBucketMajorPrecedence(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	// A member's global claude value beats a committed repo all value.
	f.tune(t, map[string]any{"value": "on", "harness": "*", "scope": "repo"})
	f.tune(t, map[string]any{"value": "off", "harness": "claude"})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("global claude off must beat repo all on")
	}
	f.tune(t, map[string]any{"value": "on", "harness": "claude"})
	f.tune(t, map[string]any{"value": "off", "harness": "*", "scope": "repo"})
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("global claude on must beat repo all off")
	}
	// Within one bucket the ordinary scope order holds: repo beats global.
	f.tune(t, map[string]any{"value": "off", "harness": "claude", "scope": "repo"})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("repo claude off must beat global claude on")
	}
	// Resetting a bucket falls back to the next value in order.
	f.tune(t, map[string]any{"reset": true, "harness": "claude", "scope": "repo"})
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("after the repo claude reset, global claude on must apply")
	}
	f.tune(t, map[string]any{"reset": true, "harness": "claude"})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("after the global claude reset, repo all off must apply")
	}
}

func TestWhiteboardKnobLegacyBareKeyReadsAsAll(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	// A value stored before the knob was bucketed sits under the bare key.
	global := wsconfig.NewResolver(f.s.configOptions(), nil, nil, nil)
	if err := global.Set(wsconfig.ItemWorkflowWhiteboardEnabled, "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a legacy global bare on must render the section")
	}
	f.s.sessionHarness = "codex"
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a legacy bare value applies to every harness")
	}
	f.s.sessionHarness = "claude"
	// A repo all off beats the global bare on: .all is tried before the bare key.
	f.tune(t, map[string]any{"value": "off", "harness": "*", "scope": "repo"})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a repo all off must beat a global bare on")
	}
	f.tune(t, map[string]any{"reset": true, "harness": "*", "scope": "repo"})
	f.tune(t, map[string]any{"value": "off", "harness": "claude"})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a claude bucket off must beat a global bare on")
	}
}

func TestWhiteboardKnobSessionScope(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	other, _ := parseLoginResponse(t, callLogin(t, f.s, 920000, f.root, nil))
	f.tune(t, map[string]any{"value": "on", "scope": "session"})
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a session on must render the section for that session")
	}
	if f.manualHasWhiteboard(t, other) {
		t.Fatalf("a session on must not reach another lead session")
	}
	// The playbook variants agree with the manual for the same session.
	read := func(key, name string) string {
		t.Helper()
		return toolText(t, f.call(t, "playbook.read", map[string]any{"name": name, "session_key": key}))
	}
	capture := "key expiry never deletes topics."
	bullet := withNamespace(lineTicketQueueBoard, RuntimeNamespace())
	if !strings.Contains(read(f.key, "lead-workflow-manual"), capture) || !strings.Contains(read(f.key, "lead-ticket"), bullet) {
		t.Fatalf("the manual and lead-ticket must carry the knob-on variants for the session that set it")
	}
	if !strings.Contains(read(f.key, "lead-workflow-manual"), "### Whiteboard") {
		t.Fatalf("playbook.read of the manual must agree with workflow_manual")
	}
	if strings.Contains(read(other, "lead-workflow-manual"), capture) || strings.Contains(read(other, "lead-ticket"), bullet) {
		t.Fatalf("another session must render the knob-off variants")
	}
	// Resetting the session value falls back to the next scope.
	f.tune(t, map[string]any{"value": "on", "harness": "*"})
	f.tune(t, map[string]any{"value": "off", "scope": "session"})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a session off must beat a global all on")
	}
	f.tune(t, map[string]any{"reset": true, "scope": "session"})
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("after the session reset, the global all on must apply")
	}
}

func TestWhiteboardFirstUpdateTurnsSessionKnobOn(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	other, _ := parseLoginResponse(t, callLogin(t, f.s, 920000, f.root, nil))
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("precondition: knob resolves off")
	}
	// A query never flips the knob.
	f.call(t, "whiteboard.query", map[string]any{})
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("whiteboard.query must not turn the knob on")
	}
	f.update(t, `<wb:topic name="t"><wb:add class="policy"><wb:title>q?</wb:title></wb:add></wb:topic>`)
	if v, ok := f.s.sessions.getOverride(f.key, "workflow.whiteboard_enabled.claude"); !ok || v != "on" {
		t.Fatalf("session claude bucket = %q, %v; want on", v, ok)
	}
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("the manual after the first update must carry the whiteboard section")
	}
	if f.manualHasWhiteboard(t, other) {
		t.Fatalf("another session must stay off")
	}
}

func TestWhiteboardUpdateLeavesExplicitSessionOff(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.tune(t, map[string]any{"value": "off", "scope": "session"})
	f.update(t, `<wb:topic name="t"><wb:add class="policy"><wb:title>q?</wb:title></wb:add></wb:topic>`)
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("an explicit session off must stand after a whiteboard update")
	}
	// A session all-bucket off stands even when a global harness bucket also says off.
	g := newParallelWhiteboardFixture(t)
	g.tune(t, map[string]any{"value": "off", "harness": "claude"})
	g.tune(t, map[string]any{"value": "off", "harness": "*", "scope": "session"})
	g.update(t, `<wb:topic name="t"><wb:add class="policy"><wb:title>q?</wb:title></wb:add></wb:topic>`)
	if g.manualHasWhiteboard(t, g.key) {
		t.Fatalf("a session all off must stand after a whiteboard update")
	}
}

func TestWhiteboardUpdateOverridesNonSessionOffAtSessionScope(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.tune(t, map[string]any{"value": "off", "harness": "claude"})
	f.update(t, `<wb:topic name="t"><wb:add class="policy"><wb:title>q?</wb:title></wb:add></wb:topic>`)
	if !f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a global off must be overridden at session scope by the first update")
	}
	if !strings.Contains(toolText(t, f.call(t, "config.list", map[string]any{})), "workflow.whiteboard_enabled") {
		t.Fatalf("config.list still lists the knob")
	}
}

func TestWhiteboardRefusedUpdateDoesNotTurnKnobOn(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	resp := f.call(t, "whiteboard.update", map[string]any{"commands": `<wb:bogus/>`})
	if !isToolError(resp) {
		t.Fatalf("a bogus command must be refused: %s", resp)
	}
	if _, ok := f.s.sessions.getOverride(f.key, "workflow.whiteboard_enabled.claude"); ok {
		t.Fatalf("a refused batch must not write the session knob")
	}
	if f.manualHasWhiteboard(t, f.key) {
		t.Fatalf("a refused batch must not turn the manual section on")
	}
}

func TestWhiteboardKnobRepoScopeReachesFreshBootstrapManual(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.tune(t, map[string]any{"value": "on", "harness": "*", "scope": "repo"})
	if _, err := os.Stat(filepath.Join(f.root, ".ws-workflow", "config.json")); err != nil {
		t.Fatalf("repo write must land in the worktree: %v", err)
	}
	fresh := toolText(t, f.call(t, "workflow_manual", map[string]any{"session_key": freshBootstrapKey, "root": f.root}))
	if !strings.Contains(fresh, "### Whiteboard") {
		t.Fatalf("a repo-scope on must render the section in a FRESH-with-root bootstrap manual")
	}
	// FRESH without a root has no repository to read the repo scope from.
	if bare := toolText(t, f.call(t, "workflow_manual", map[string]any{"session_key": freshBootstrapKey})); strings.Contains(bare, "### Whiteboard") {
		t.Fatalf("a FRESH render without a root must not read the repo scope")
	}
}

func TestWhiteboardWorkflowTextFollowsKnob(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	read := func(name string) string {
		t.Helper()
		return toolText(t, f.call(t, "playbook.read", map[string]any{"name": name}))
	}
	manualOff := read("lead-workflow-manual")
	ticketOff := read("lead-ticket")
	if strings.Contains(manualOff, "### Whiteboard") || strings.Contains(manualOff, "<wb:topic") {
		t.Fatalf("knob off: the manual must carry no whiteboard operational guidance")
	}
	if !strings.Contains(manualOff, lineDiscussionNoCounter) || strings.Contains(ticketOff, "wb:floor") {
		t.Fatalf("knob off: the shipped rules must render unchanged")
	}

	f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on"})
	manualOn := read("lead-workflow-manual")
	for _, want := range []string{
		"### Whiteboard",
		"The whiteboard is your primary channel for what you ask the user.",
		"Use `wb:reply` for short direct answers (~1 paragraph), a topic's `state` panel for durable current state, and other `wb:panel` entries for longer explanations or substantial discussion.",
		"Fixed-format output lines a playbook mandates (for example `Ticket: <path>`) stay in the terminal.",
		// Explanations moved to chat with the Now slot; the mandate and the
		// playbook's each-turn rule must agree on it.
		"While the user is watching the board (the playbook's Each turn rule says when), progress and explanations go on it too and the chat does not repeat what the board holds; otherwise the chat carries them as usual.",

		"- Discussion IDs come from the whiteboard store",
	} {
		if !strings.Contains(collapseSpace(manualOn), want) {
			t.Fatalf("knob on: manual missing %q", want)
		}
	}
	if strings.Contains(manualOn, lineDiscussionNoCounter) || strings.Contains(manualOn, "\n# Whiteboard") {
		t.Fatalf("knob on: the counter rule must be replaced and the playbook title dropped")
	}
	injected := toolText(t, f.call(t, "workflow_manual", map[string]any{}))
	if !strings.Contains(injected, "### Whiteboard") || !strings.Contains(injected, "#### Commands") {
		t.Fatalf("knob on: the workflow_manual tool must carry the whiteboard section too")
	}
	// The shared command syntax renders exactly once, ahead of the tools'
	// sections, and only while a command-language tool is on.
	syntaxHeadings := func(text string) int {
		n := 0
		for _, line := range strings.Split(text, "\n") {
			if strings.HasSuffix(line, "# Command syntax") {
				n++
			}
		}
		return n
	}
	if n := syntaxHeadings(manualOff); n != 0 {
		t.Fatalf("knob off: the manual must carry no command syntax section (%d headings)", n)
	}
	for name, text := range map[string]string{"playbook.read": manualOn, "workflow_manual": injected} {
		if n := syntaxHeadings(text); n != 1 {
			t.Fatalf("knob on, %s: the command syntax section must appear exactly once, found %d", name, n)
		}
		if !strings.Contains(text, "\n### Command syntax\n") || strings.Index(text, "### Command syntax") > strings.Index(text, "### Whiteboard") {
			t.Fatalf("knob on, %s: the syntax section must sit at ### ahead of the whiteboard section", name)
		}
	}
	capture := "key expiry never deletes topics."
	whiteboard := read("whiteboard")
	if !strings.Contains(whiteboard, capture) || !strings.Contains(manualOn, capture) {
		t.Fatalf("knob on: the whiteboard playbook and manual must preserve topic retention:\n%s", manualOn)
	}
	ticketOn := read("lead-ticket")
	if ticketOn == ticketOff || strings.Contains(ticketOn, "<!-- ws:override:") {
		t.Fatal("lead-ticket's whiteboard extension must resolve and change with the knob")
	}
}

func TestWhiteboardPlaybookNamesNoHost(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	text := toolText(t, f.call(t, "playbook.read", map[string]any{"name": "whiteboard"}))
	if strings.TrimSpace(text) == "" {
		t.Fatal("whiteboard playbook is empty")
	}
	lower := strings.ToLower(text)
	for _, host := range []string{"orca", "orca_chat", "scratch_dir", "claude", "codex"} {
		if strings.Contains(lower, host) {
			t.Fatalf("the whiteboard playbook must name no host, found %q", host)
		}
	}
}

// The whiteboard playbook read alone states the whole input format: it ends
// with the shared command syntax section, which is no playbook of its own.
func TestWhiteboardPlaybookReadAppendsCommandSyntax(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	text := toolText(t, f.call(t, "playbook.read", map[string]any{"name": "whiteboard"}))
	if strings.Count(text, "## Command syntax") != 1 {
		t.Fatalf("the whiteboard playbook must end with the command syntax section once:\n%s", text)
	}
	if resp := f.call(t, "playbook.read", map[string]any{"name": "command-syntax"}); !isToolError(resp) && !strings.Contains(toolText(t, resp), "not found") {
		t.Fatalf("the command syntax part must not read as a playbook: %s", toolText(t, resp))
	}
}

// TestConfigGetPromptKeyResolvesHarnessBucketFirst pins config.get for a
// prompt.<point> key: the session harness's bucket wins over .all whatever
// scope holds each, and the result names the scope that answered.
func TestConfigGetPromptKeyResolvesHarnessBucketFirst(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	const key = "prompt.UserPreferenceSection"
	tune := func(harness, scope, value string) {
		t.Helper()
		resp := f.call(t, "config.tune", map[string]any{"key": key, "harness": harness, "scope": scope, "value": value})
		if isToolError(resp) {
			t.Fatalf("config.tune(%s, %s): %s", harness, scope, resp)
		}
	}
	get := func() configGetResult {
		t.Helper()
		resp := f.call(t, "config.get", map[string]any{"key": key, "format": "json"})
		if isToolError(resp) {
			t.Fatalf("config.get: %s", resp)
		}
		var result configGetResult
		if err := json.Unmarshal([]byte(toolText(t, resp)), &result); err != nil {
			t.Fatalf("config.get json: %v\n%s", err, toolText(t, resp))
		}
		return result
	}

	tune("*", "session", "all-text")
	if got := get(); got.Value != "all-text" || got.Scope != "session" {
		t.Fatalf("only .all set: %+v", got)
	}
	// The claude bucket at a broader scope still beats .all at session.
	tune("claude", "global", "claude-text")
	if got := get(); got.Value != "claude-text" || got.Scope != "global" {
		t.Fatalf("claude bucket must win over .all: %+v", got)
	}
	// Another harness's bucket does not apply to this claude session.
	tune("codex", "session", "codex-text")
	if got := get(); got.Value != "claude-text" || got.Scope != "global" {
		t.Fatalf("codex bucket must not apply: %+v", got)
	}
}

// TestConfigListOverridesResolveBucketedKnobForSessionHarness pins the scoped
// overrides view: the bare workflow.whiteboard_enabled row shows the value
// effective for this harness (matching the catalog's current), while the
// per-bucket rows keep showing where the stored values live.
func TestConfigListOverridesResolveBucketedKnobForSessionHarness(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	if resp := f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on"}); isToolError(resp) {
		t.Fatalf("config.tune: %s", resp)
	}
	if resp := f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "off", "harness": "codex", "scope": "project"}); isToolError(resp) {
		t.Fatalf("config.tune codex: %s", resp)
	}
	resp := f.call(t, "config.list", map[string]any{"format": "json"})
	var view struct {
		ResolvedOverrides []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
			Scope string `json:"scope"`
		} `json:"resolved_overrides"`
	}
	if err := json.Unmarshal([]byte(toolText(t, resp)), &view); err != nil {
		t.Fatalf("config.list json: %v", err)
	}
	rows := map[string][2]string{}
	for _, item := range view.ResolvedOverrides {
		rows[item.Key] = [2]string{item.Value, item.Scope}
	}
	if got := rows["workflow.whiteboard_enabled"]; got != [2]string{"on", "global"} {
		t.Fatalf("bare row must show the claude-effective value, got %v", got)
	}
	if got := rows["workflow.whiteboard_enabled.claude"]; got != [2]string{"on", "global"} {
		t.Fatalf("claude bucket row = %v", got)
	}
	if got := rows["workflow.whiteboard_enabled.codex"]; got != [2]string{"off", "project"} {
		t.Fatalf("codex bucket row = %v", got)
	}
}

func TestWhiteboardPolicyCommentHint(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="pick"><wb:add class="policy"><wb:title>Pick</wb:title><wb:option>One</wb:option><wb:option>Two</wb:option></wb:add><wb:state value="waiting" on="owner"/></wb:topic>`)
	hint := `Policy (01) recorded as commented; answer the note, then use <wb:patch id="1" status="open"/> or add a follow-up ask if still waiting on the owner.`
	got := f.update(t, `<wb:answer id="1" value="">A note</wb:answer>`)
	if !strings.Contains(got, "info: ") || !strings.Contains(got, hint) {
		t.Fatal(got)
	}
	got = f.update(t, `<wb:answer id="1" value="">Another note</wb:answer><wb:patch id="1" status="open"/>`)
	if strings.Contains(got, "recorded as commented") {
		t.Fatal(got)
	}
}

func TestWhiteboardQueryDirectRejectsMaxBytesThroughTools(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, staleAskPanel)
	for _, selector := range []string{"panel", "entry"} {
		response := f.call(t, "whiteboard.query", map[string]any{selector: "e1", "max_bytes": 1024})
		if !isToolError(response) || !strings.Contains(toolText(t, response), "max_bytes") {
			t.Fatalf("%s with cap: %s", selector, response)
		}
	}
}

func TestConvBoardPeekSourceByteCap(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>`+strings.Repeat("large title ", 300)+`</wb:title></wb:add></wb:topic>`)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	text, ok, problems, err := src.QueryBoard(wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}, map[string]any{"topic": "t", "depth": "items", "max_bytes": float64(1024)})
	if err != nil || !ok || len(problems) != 0 || len(text) > 1024 || !strings.Contains(text, "truncated:") {
		t.Fatalf("conv.board source: ok=%v problems=%v err=%v bytes=%d text=%s", ok, problems, err, len(text), text)
	}
}

// A wb:patch on a user-held item reports whether the hold survived: a
// non-question edit keeps it, a re-ask or a move off open clears it.
// Patches on unheld items add no hold line.
func TestWhiteboardUpdateHeldPatchInfo(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="t"><wb:add class="policy"><wb:title>Pick</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add><wb:add class="policy"><wb:title>Reword</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add><wb:add class="check"><wb:title>Drop</wb:title></wb:add><wb:add class="check"><wb:title>Free</wb:title></wb:add></wb:topic>`)
	if text := f.update(t, `<wb:patch id="4"><wb:why>context</wb:why></wb:patch>`); strings.Contains(text, "on user hold") {
		t.Fatalf("unheld patch reported a hold:\n%s", text)
	}
	f.holdBoardItems(t, 1, 2, 3)
	text := f.update(t, `<wb:patch id="1"><wb:recommend>b</wb:recommend></wb:patch><wb:patch id="2"><wb:title>Reworded</wb:title></wb:patch><wb:patch id="3" status="withdrawn"/>`)
	want := "patched items on user hold: (01) hold kept (non-question edit); (02) hold cleared (question changed); (03) hold cleared (no longer open)."
	if got := resultLine(t, text, "info: patched items on user hold"); "patched items on user hold"+got != want {
		t.Fatalf("hold line = %q, want %q\n%s", "patched items on user hold"+got, want, text)
	}
	text = f.update(t, `<wb:topic name="t"><wb:panel title="progress">progress</wb:panel></wb:topic><wb:patch id="1"><wb:why>more context</wb:why></wb:patch>`)
	if got := resultLine(t, text, "info: patched items on user hold: "); got != "(01) hold kept (non-question edit)." {
		t.Fatalf("second hold line = %q\n%s", got, text)
	}
	if line := staleAskLine(t, f.update(t, `<wb:topic name="t"><wb:panel title="again">again</wb:panel></wb:topic>`)); strings.Contains(line, "(01)") || !strings.Contains(line, "(02)") {
		t.Fatalf("kept hold leaked into the stale-ask nudge: %s", line)
	}
}
