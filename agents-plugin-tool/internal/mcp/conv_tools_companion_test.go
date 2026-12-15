package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// fakePeekHost is a ConvHost that also answers the Brain's peeks.
type fakePeekHost struct {
	*fakeConvHost
	target    wsdashboard.ConvPeekTarget
	targetErr error
	board     wsdashboard.ConvBoardResponse
	boardErr  error
	lastBoard wsdashboard.ConvBoardRequest
	lastPeek  string
}

func (f *fakePeekHost) ConvPeekTarget(_ context.Context, sessionID string) (wsdashboard.ConvPeekTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastPeek = sessionID
	return f.target, f.targetErr
}

func (f *fakePeekHost) ConvBoard(_ context.Context, req wsdashboard.ConvBoardRequest) (wsdashboard.ConvBoardResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastBoard = req
	return f.board, f.boardErr
}

// companionPeekServer is companionConvServer on a host answering peeks.
func companionPeekServer(t *testing.T, host *fakePeekHost, rec wsagent.Record, role string) (*Server, string) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	rec.ReplyID = "lead-co"
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Conversation: "lead-co", Conv: host, RecordReader: newTestRecordReader(rec)})
	t.Cleanup(s.Close)
	s.descriptorResolved = true
	s.descriptor = connectionDescriptor{callFallback: true}
	return s, mintCompanionTestKey(t, s, root, role)
}

func TestConvPeekToolsListedForCompanionWorkOnly(t *testing.T) {
	host := &fakePeekHost{fakeConvHost: &fakeConvHost{}, target: wsdashboard.ConvPeekTarget{SessionID: "lead-a", Status: "active"}}
	s, key := companionPeekServer(t, host, wsagent.Record{Lead: true, CompanionRole: CompanionRoleWork}, CompanionRoleWork)
	ordinaryToolInventory(t, s)
	listed := listToolNames(t, s)
	entry, _ := s.lookupSession(key)
	disc := discoveryToolNames(s.callDiscoveryTools(key, entry, true))
	for _, name := range []string{convSessionsTool, convSearchTool, convHistoryTool, convReadTool, convBoardTool, convWorkspaceTool} {
		if !listed[name] || !disc[name] {
			t.Fatalf("companion-work missing %s (tools/list=%v discovery=%v)", name, listed[name], disc[name])
		}
	}
	if listed[convRevealTool] || disc[convRevealTool] {
		t.Fatal("companion-work leaked conv.reveal")
	}
	// Every conv tool the Brain sees fits the byte cap.
	for _, tool := range listedToolSizes(t, s) {
		if !isConvTool(tool.name) {
			continue
		}
		t.Logf("%s: %d B", tool.name, tool.size)
		if tool.size >= toolSchemaByteCap {
			t.Errorf("%s listed schema is %d B, at or over the %d B cap", tool.name, tool.size, toolSchemaByteCap)
		}
	}

	// An opted-in lead keeps its five conv tools but never peeks.
	host.setAccess("lead-op", true)
	lead := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: "lead-op", Conv: host, RecordReader: newTestRecordReader(wsagent.Record{ReplyID: "lead-op", Lead: true}), ConvHistoryAccess: true})
	ordinaryToolInventory(t, lead)
	lead.descriptorResolved = true
	lead.descriptor = connectionDescriptor{callFallback: true}
	listed = listToolNames(t, lead)
	for _, tool := range listedToolSizes(t, lead) {
		if isConvTool(tool.name) && tool.size >= toolSchemaByteCap {
			t.Errorf("opted-in lead: %s listed schema is %d B, at or over the %d B cap", tool.name, tool.size, toolSchemaByteCap)
		}
	}
	for _, name := range allConvToolNames {
		if !listed[name] {
			t.Fatalf("opted-in lead missing %s", name)
		}
	}
	for _, name := range []string{convBoardTool, convWorkspaceTool} {
		if listed[name] {
			t.Fatalf("opted-in lead listed %s", name)
		}
		if txt, isErr := invokeCompanionTestTool(t, lead, name, map[string]any{"session_id": "lead-a"}); !isErr || !strings.Contains(txt, "permission denied") {
			t.Fatalf("%s for an opted-in lead = (%q, isErr=%v), want permission denied", name, txt, isErr)
		}
	}
	if host.lastPeek != "" || host.lastBoard.SessionID != "" {
		t.Fatal("a refused peek reached the host")
	}
}

// TestConvToolSchemasFitCapPerNamespace: every conv.* schema stays under the
// byte cap in both products, since the wsflow namespace renders its own tool
// wording; the Brain's six tools and an opted-in lead's five are measured.
func TestConvToolSchemasFitCapPerNamespace(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			t.Setenv(envNamespace, namespace)
			host := &fakePeekHost{fakeConvHost: &fakeConvHost{}}
			brain, _ := companionPeekServer(t, host, wsagent.Record{Lead: true, CompanionRole: CompanionRoleWork}, CompanionRoleWork)
			host.setAccess("lead-op", true)
			lead := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: "lead-op", Conv: host, RecordReader: newTestRecordReader(wsagent.Record{ReplyID: "lead-op", Lead: true}), ConvHistoryAccess: true})
			ordinaryToolInventory(t, lead)
			lead.descriptorResolved = true
			lead.descriptor = connectionDescriptor{callFallback: true}
			for _, surface := range []struct {
				name string
				srv  *Server
				want int
			}{{"companion-work", brain, 6}, {"opted-in lead", lead, len(allConvToolNames)}} {
				if got := surface.srv.runtimeNamespace(); got != namespace {
					t.Fatalf("%s: runtime namespace = %q, want %q", surface.name, got, namespace)
				}
				measured := 0
				for _, tool := range listedToolSizes(t, surface.srv) {
					if !isConvTool(tool.name) {
						continue
					}
					measured++
					t.Logf("%s %s: %d B", surface.name, tool.name, tool.size)
					if tool.size >= toolSchemaByteCap {
						t.Errorf("%s %s: %s listed schema is %d B, at or over the %d B cap", namespace, surface.name, tool.name, tool.size, toolSchemaByteCap)
					}
				}
				if measured != surface.want {
					t.Fatalf("%s: measured %d conv.* tools, want %d", surface.name, measured, surface.want)
				}
			}
		})
	}
}

func TestConvBoardPeekTextJSONAndPayload(t *testing.T) {
	host := &fakePeekHost{
		fakeConvHost: &fakeConvHost{},
		board: wsdashboard.ConvBoardResponse{
			ConvPeekTarget: wsdashboard.ConvPeekTarget{SessionID: "lead-a", Label: "Auth work", Workspace: "/ws/a", Status: "active", HasBoard: true, OpenAsks: 2},
			OpenAskIDs:     []string{"a1", "a2"},
			Board:          "topic: auth\n  panel: plan",
		},
	}
	s, key := companionPeekServer(t, host, wsagent.Record{Lead: true, CompanionRole: CompanionRoleWork}, CompanionRoleWork)
	txt, isErr := invokeCompanionTestTool(t, s, convBoardTool, map[string]any{"session_key": key, "session_id": " lead-a "})
	if isErr {
		t.Fatalf("conv.board = %q", txt)
	}
	for _, want := range []string{`session: lead-a  [active]  "Auth work"`, "workspace: /ws/a", "open asks: 2 (a1 a2)", "topic: auth\n  panel: plan\n"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("conv.board text lacks %q:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, key) {
		t.Fatal("conv.board text exposed a session key")
	}
	if host.lastBoard.SessionID != "lead-a" || host.lastBoard.Payload != nil {
		t.Fatalf("board request = %+v, want trimmed id and no payload", host.lastBoard)
	}

	payload := map[string]any{"topic": "auth", "depth": float64(1)}
	js, isErr := invokeCompanionTestTool(t, s, convBoardTool, map[string]any{"session_key": key, "session_id": "lead-a", "payload": payload, "format": "json"})
	if isErr {
		t.Fatalf("conv.board json = %q", js)
	}
	var got wsdashboard.ConvBoardResponse
	if err := json.Unmarshal([]byte(js), &got); err != nil || got.Board == "" || len(got.OpenAskIDs) != 2 || !got.HasBoard {
		t.Fatalf("conv.board json = %s (%v)", js, err)
	}
	if p, ok := host.lastBoard.Payload.(map[string]any); !ok || p["topic"] != "auth" {
		t.Fatalf("payload = %#v, want passed through", host.lastBoard.Payload)
	}

	for want, args := range map[string]map[string]any{
		"payload must be an object": {"session_id": "lead-a", "payload": "topic"},
		"session_id is required":    {"session_id": "  "},
	} {
		args["session_key"] = key
		if txt, isErr := invokeCompanionTestTool(t, s, convBoardTool, args); !isErr || !strings.Contains(txt, want) {
			t.Fatalf("conv.board %v = (%q, isErr=%v), want %q", args, txt, isErr, want)
		}
	}

	host.board = wsdashboard.ConvBoardResponse{ConvPeekTarget: wsdashboard.ConvPeekTarget{SessionID: "lead-b", Status: "asleep"}}
	if txt, _ := invokeCompanionTestTool(t, s, convBoardTool, map[string]any{"session_key": key, "session_id": "lead-b"}); !strings.Contains(txt, "no whiteboard") {
		t.Fatalf("boardless session text = %q", txt)
	}
	host.boardErr = errors.New(`session "lead-c" not found`)
	if txt, isErr := invokeCompanionTestTool(t, s, convBoardTool, map[string]any{"session_key": key, "session_id": "lead-c"}); !isErr || !strings.Contains(txt, "not found") {
		t.Fatalf("refused session = (%q, isErr=%v)", txt, isErr)
	}
}

func TestConvWorkspacePeekReadsGitAndTickets(t *testing.T) {
	ws := initGitRepo(t)
	ticketDir := filepath.Join(ws, "ai-docs", "tickets", "ready")
	if err := os.MkdirAll(ticketDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ticketDir, "261129-feat-peek.md"), []byte("---\ntitle: Peek feature\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	host := &fakePeekHost{fakeConvHost: &fakeConvHost{}, target: wsdashboard.ConvPeekTarget{SessionID: "lead-a", Label: "Peek", Workspace: ws, Status: "active", HasBoard: true, OpenAsks: 1}}
	s, key := companionPeekServer(t, host, wsagent.Record{Lead: true, CompanionRole: CompanionRoleWork}, CompanionRoleWork)
	txt, isErr := invokeCompanionTestTool(t, s, convWorkspaceTool, map[string]any{"session_key": key, "session_id": "lead-a", "log_limit": 99})
	if isErr {
		t.Fatalf("conv.workspace = %q", txt)
	}
	for _, want := range []string{"session: lead-a  [active]", "workspace: " + ws, "board: true  open_asks=1", "--- git ---", "--- tickets (ready/todo) ---", "261129-feat-peek  [ready]  Peek feature"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("conv.workspace text lacks %q:\n%s", want, txt)
		}
	}
	if host.lastPeek != "lead-a" {
		t.Fatalf("peek target = %q", host.lastPeek)
	}
	js, isErr := invokeCompanionTestTool(t, s, convWorkspaceTool, map[string]any{"session_key": key, "session_id": "lead-a", "format": "json"})
	var got map[string]any
	if isErr || json.Unmarshal([]byte(js), &got) != nil || got["git"] == nil || got["tickets_total"] != float64(1) {
		t.Fatalf("conv.workspace json = %s", js)
	}

	// A section that cannot be read is named; the peek still answers.
	host.target = wsdashboard.ConvPeekTarget{SessionID: "lead-b", Status: "asleep"}
	if txt, isErr := invokeCompanionTestTool(t, s, convWorkspaceTool, map[string]any{"session_key": key, "session_id": "lead-b"}); isErr || !strings.Contains(txt, "problem: workspace: unknown") {
		t.Fatalf("workspace-less peek = (%q, isErr=%v)", txt, isErr)
	}
	host.target = wsdashboard.ConvPeekTarget{SessionID: "lead-c", Status: "active", Workspace: filepath.Join(ws, "missing")}
	if txt, _ := invokeCompanionTestTool(t, s, convWorkspaceTool, map[string]any{"session_key": key, "session_id": "lead-c"}); !strings.Contains(txt, "not an accessible directory") {
		t.Fatalf("missing workspace peek = %q", txt)
	}
	host.targetErr = errors.New(`session "lead-d" not found`)
	if txt, isErr := invokeCompanionTestTool(t, s, convWorkspaceTool, map[string]any{"session_key": key, "session_id": "lead-d"}); !isErr || !strings.Contains(txt, "not found") {
		t.Fatalf("refused peek = (%q, isErr=%v)", txt, isErr)
	}
}

// A non-git user lead (a plain-folder workspace) is peeked like a git one:
// the peek reports it plain, with no git sections and no problems, and still
// lists its tickets. A workspace without a ticket board has no tickets, not a
// problem, in either kind.
func TestConvWorkspacePeekPlainFolder(t *testing.T) {
	plain := t.TempDir()
	if !convPeekPlainFolder(plain) {
		t.Skip("the temp dir sits inside a git checkout")
	}
	host := &fakePeekHost{fakeConvHost: &fakeConvHost{}, target: wsdashboard.ConvPeekTarget{SessionID: "lead-p", Label: "Notes", Workspace: plain, Status: "active"}}
	s, key := companionPeekServer(t, host, wsagent.Record{Lead: true, CompanionRole: CompanionRoleWork}, CompanionRoleWork)
	peek := func(format string) string {
		t.Helper()
		args := map[string]any{"session_key": key, "session_id": "lead-p"}
		if format != "" {
			args["format"] = format
		}
		txt, isErr := invokeCompanionTestTool(t, s, convWorkspaceTool, args)
		if isErr {
			t.Fatalf("conv.workspace = %q", txt)
		}
		return txt
	}

	txt := peek("")
	if !strings.Contains(txt, "plain folder: not a git repository") || !strings.Contains(txt, "workspace: "+plain) {
		t.Fatalf("plain peek text lacks the plain marker or workspace:\n%s", txt)
	}
	for _, bad := range []string{"problem:", "--- git ---", "--- recent commits ---", "--- tickets"} {
		if strings.Contains(txt, bad) {
			t.Fatalf("plain peek text has %q:\n%s", bad, txt)
		}
	}
	var got map[string]any
	if js := peek("json"); json.Unmarshal([]byte(js), &got) != nil || got["plain"] != true || got["git"] != nil || got["commits"] != nil || got["problems"] != nil {
		t.Fatalf("plain peek json = %s", js)
	}

	ticketDir := filepath.Join(plain, "ai-docs", "tickets", "todo")
	if err := os.MkdirAll(ticketDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ticketDir, "261129-chore-notes.md"), []byte("---\ntitle: Tidy notes\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if txt := peek(""); !strings.Contains(txt, "261129-chore-notes  [todo]  Tidy notes") || !strings.Contains(txt, "plain folder") || strings.Contains(txt, "problem:") {
		t.Fatalf("plain peek with tickets:\n%s", txt)
	}

	// A git project without a board: git sections, no plain marker, no
	// tickets problem.
	repo := initGitRepo(t)
	host.target = wsdashboard.ConvPeekTarget{SessionID: "lead-g", Workspace: repo, Status: "active"}
	txt, _ = invokeCompanionTestTool(t, s, convWorkspaceTool, map[string]any{"session_key": key, "session_id": "lead-g"})
	if !strings.Contains(txt, "--- git ---") || strings.Contains(txt, "plain folder") || strings.Contains(txt, "problem: tickets") {
		t.Fatalf("boardless git peek:\n%s", txt)
	}
}

func TestConvPeekPlainFolderDetection(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	if !convPeekPlainFolder(base) {
		t.Skip("the temp dir sits inside a git checkout")
	}
	repo := filepath.Join(base, "repo")
	sub := filepath.Join(repo, "pkg", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A linked worktree or submodule carries a .git file, not a directory.
	linked := filepath.Join(base, "linked")
	if err := os.MkdirAll(linked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]bool{base: true, repo: false, sub: false, linked: false, filepath.Join(base, "plain") + string(filepath.Separator): true} {
		if got := convPeekPlainFolder(dir); got != want {
			t.Errorf("convPeekPlainFolder(%q) = %v, want %v", dir, got, want)
		}
	}
}

func TestConvReadOmissionDefaults(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name                string
		args                map[string]any
		companion           bool
		wantTools, wantMail bool
	}{
		{"lead default reads in full", map[string]any{}, false, false, false},
		{"companion default prose-first", map[string]any{}, true, true, true},
		{"companion asks for tools", map[string]any{"include_tool_output": true}, true, false, true},
		{"companion asks for mail", map[string]any{"include_mail_content": true}, true, true, false},
		{"lead opts into prose", map[string]any{"include_tool_output": false, "include_mail_content": false}, false, true, true},
		{"null is absent", map[string]any{"include_tool_output": nil}, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools, mail, err := convReadOmissions(tc.args, tc.companion)
			if err != nil || tools != tc.wantTools || mail != tc.wantMail {
				t.Fatalf("convReadOmissions = (%v, %v, %v), want (%v, %v)", tools, mail, err, tc.wantTools, tc.wantMail)
			}
		})
	}
}

func TestConvTextRendersLiveFlagsAndOmissions(t *testing.T) {
	t.Parallel()

	txt := formatConvSessionsText(wsdashboard.ConvSessionsResponse{Sessions: []wsdashboard.ConvSessionItem{
		{SessionID: "s1", Status: "active", Hosted: true, Mailbox: "id:s1", HasBoard: true, OpenAsks: 3, Focused: true},
		{SessionID: "s2", Status: "active"},
	}, Total: 2})
	if line := lineWith(txt, "s1"); !strings.HasSuffix(line, "mailbox=id:s1  board  open_asks=3  focused") {
		t.Fatalf("flagged line = %q", line)
	}
	if line := lineWith(txt, "s2"); strings.Contains(line, "board") || strings.Contains(line, "focused") {
		t.Fatalf("plain line = %q", line)
	}
	read := formatConvReadText(wsdashboard.ConvReadResponse{SessionID: "s1", Mode: "window", OmittedBytes: 512})
	if !strings.Contains(read, "omitted: 512 bytes") {
		t.Fatalf("window read lacks the omission note: %q", read)
	}
	if read := formatConvReadText(wsdashboard.ConvReadResponse{SessionID: "s1", Mode: "window"}); strings.Contains(read, "omitted:") {
		t.Fatalf("full read carries an omission note: %q", read)
	}
}
