package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func rawCorrelatedToolCall(t *testing.T, s *Server, name, callID string, arguments map[string]any) (string, bool) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"name": name, "arguments": arguments, "_meta": map[string]string{mcpframe.ToolCallIDMeta: callID}})
	if err != nil {
		t.Fatal(err)
	}
	response := s.callTool(context.Background(), request{ID: json.RawMessage("21"), Method: "tools/call", Params: body})
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return toolText(t, string(raw)), toolIsError(t, string(raw))
}

func TestFileWriteToolsRequireTrustedWriteAuthority(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, conversation, backend string
		authority                   wsagent.PermissionLevel
		recorder, want              bool
	}{
		{"workdir", "bound", wsagent.BackendWerk, wsagent.PermissionWorkdirWrite, true, true},
		{"full", "bound", wsagent.BackendWerk, wsagent.PermissionFull, true, true},
		{"read-only", "bound", wsagent.BackendWerk, wsagent.PermissionReadOnly, true, false},
		{"no authority", "bound", wsagent.BackendWerk, "", true, false},
		{"no recorder", "bound", wsagent.BackendWerk, wsagent.PermissionFull, false, true},
		{"codex", "bound", wsagent.BackendCodex, wsagent.PermissionFull, true, true},
		{"unbound", "", wsagent.BackendWerk, wsagent.PermissionFull, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			binding := &FileWriteSession{Root: root, Authority: wsfs.Authority(tc.authority)}
			if tc.recorder {
				binding.Record = func(_ context.Context, call FileWriteCall) error {
					want, err := filepath.EvalSymlinks(root)
					if err != nil || call.ID != "fixture-call" || call.Tool != "fs.write" ||
						call.Intent.Target != filepath.Join(want, "test.txt") ||
						call.Intent.Prior != nil || call.Intent.Outcome() != "not applied" {
						t.Errorf("intent before write = %+v, %v", call, err)
					}
					return nil
				}
			}
			s := NewServerWithOptions(ServerOptions{
				Root: root, Version: "test", Env: []string{}, Harness: wsagent.BackendWerk,
				Conversation: tc.conversation, ExecCutover: tc.backend, FileWrites: binding,
			})
			for _, tool := range []string{"fs.edit", "fs.write"} {
				name := s.connectionDescriptor().aliases.advertised(tool)
				if listed := slices.Contains(listedNames(s), name); listed != tc.want {
					t.Errorf("%s listed = %v, want %v", tool, listed, tc.want)
				}
			}
			text, failed := rawCorrelatedToolCall(t, s, "fs.write", "fixture-call", map[string]any{"path": "test.txt", "content": "new"})
			if failed == tc.want {
				t.Fatalf("fs.write = %v, %s", failed, text)
			}
			content, err := os.ReadFile(filepath.Join(root, "test.txt"))
			if tc.want && (err != nil || string(content) != "new") || !tc.want && !os.IsNotExist(err) {
				t.Fatalf("target = %q, %v", content, err)
			}
		})
	}
}

func TestFileWriteToolsResolveWorkingDirectoryAndRefuseUnrecordedCalls(t *testing.T) {
	t.Parallel()

	root, outside := t.TempDir(), t.TempDir()
	cwd := filepath.Join(root, "sub")
	if err := os.Mkdir(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, cwd, "edit.txt", "old\n")
	binding := &FileWriteSession{Root: root, Cwd: cwd, Authority: wsfs.AuthorityWorkdirWrite}
	var recordIDs []string
	binding.Record = func(_ context.Context, call FileWriteCall) error {
		recordIDs = append(recordIDs, call.ID)
		if call.ID != "okay" || call.Tool != "fs.edit" {
			return errors.New("no pending call")
		}
		if call.Intent.Prior == nil || call.Intent.Outcome() != "not applied" {
			t.Errorf("edit intent = %+v", call)
		}
		return nil
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: binding})
	edit := map[string]any{"path": "edit.txt", "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}
	// The binding's cwd (root/sub) is split from its root, so the keyless
	// authenticated connection's relative edit is refused pre-handler:
	// no Record call and no mutation, whatever the call id.
	for _, id := range []string{"", "unknown", "okay"} {
		if text, failed := rawCorrelatedToolCall(t, s, "fs.edit", id, edit); !failed || !strings.Contains(text, "session root: "+root) || !strings.Contains(text, "cwd: "+cwd) || !strings.Contains(text, "explicit absolute path") {
			t.Fatalf("split relative edit with call %q: %v, %s", id, failed, text)
		}
	}
	if len(recordIDs) != 0 {
		t.Fatalf("relative edits invoked recorder with IDs %v", recordIDs)
	}
	if data, err := os.ReadFile(filepath.Join(cwd, "edit.txt")); err != nil || string(data) != "old\n" {
		t.Fatalf("refused edit target = %q, %v", data, err)
	}
	absoluteEdit := map[string]any{"path": filepath.Join(cwd, "edit.txt"), "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}
	if text, failed := rawCorrelatedToolCall(t, s, "fs.edit", "", absoluteEdit); !failed || !strings.Contains(text, "active model call identity is required") {
		t.Fatalf("absolute edit without call ID = %v, %s", failed, text)
	}
	if len(recordIDs) != 0 {
		t.Fatalf("missing-ID edit invoked recorder with IDs %v", recordIDs)
	}
	if data, err := os.ReadFile(filepath.Join(cwd, "edit.txt")); err != nil || string(data) != "old\n" {
		t.Fatalf("missing-ID edit target = %q, %v", data, err)
	}
	if text, failed := rawCorrelatedToolCall(t, s, "fs.edit", "unknown", absoluteEdit); !failed || !strings.Contains(text, "no pending call") {
		t.Fatalf("absolute edit with unknown call ID = %v, %s", failed, text)
	}
	if !slices.Equal(recordIDs, []string{"unknown"}) {
		t.Fatalf("unknown-ID edit recorder IDs = %v, want [unknown]", recordIDs)
	}
	if data, err := os.ReadFile(filepath.Join(cwd, "edit.txt")); err != nil || string(data) != "old\n" {
		t.Fatalf("unknown-ID edit target = %q, %v", data, err)
	}
	if text, failed := rawCorrelatedToolCall(t, s, "fs.edit", "okay", absoluteEdit); failed || !strings.Contains(text, "-old") || !strings.Contains(text, "+new") {
		t.Fatalf("recorded edit = %v, %s", failed, text)
	}
	if !slices.Equal(recordIDs, []string{"unknown", "okay"}) {
		t.Fatalf("recorded edit recorder IDs = %v, want [unknown okay]", recordIDs)
	}
	if data, err := os.ReadFile(filepath.Join(cwd, "edit.txt")); err != nil || string(data) != "new\n" {
		t.Fatalf("edited target = %q, %v", data, err)
	}
	target := filepath.Join(outside, "escaped")
	if text, failed := rawCorrelatedToolCall(t, s, "fs.write", "okay", map[string]any{"path": target, "content": "forbidden"}); !failed || !strings.Contains(text, "outside the session's worktree") {
		t.Fatalf("write outside = %v, %s", failed, text)
	}
}

func TestScopedFileToolsLeaveExternalHardLinkUnchanged(t *testing.T) {
	isolateFSProviderEnv(t)
	t.Setenv(wsstate.EnvCacheHome, t.TempDir())
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"fs.write", map[string]any{"path": "file.txt", "content": "new"}},
		{"fs.edit", map[string]any{"path": "file.txt", "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}},
	} {
		for _, timing := range []string{"existing link", "linked during intent"} {
			t.Run(tc.tool+"/"+timing, func(t *testing.T) {
				root := t.TempDir()
				outside := t.TempDir()
				mustWrite(t, root, "file.txt", "old")
				target := filepath.Join(root, "file.txt")
				alias := filepath.Join(outside, "alias.txt")
				binding := &FileWriteSession{Root: root, Authority: wsfs.AuthorityWorkdirWrite}
				binding.Record = func(context.Context, FileWriteCall) error {
					if timing == "linked during intent" {
						return os.Link(target, alias)
					}
					return nil
				}
				if timing == "existing link" {
					if err := os.Link(target, alias); err != nil {
						t.Fatal(err)
					}
				}
				s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: binding})
				if text, failed := rawCorrelatedToolCall(t, s, tc.tool, "fixture-call", tc.args); failed {
					t.Fatalf("%s = %v, %s", tc.tool, failed, text)
				}
				if data, err := os.ReadFile(target); err != nil || string(data) != "new" {
					t.Errorf("target = %q, %v", data, err)
				}
				if data, err := os.ReadFile(alias); err != nil || string(data) != "old" {
					t.Errorf("external alias = %q, %v", data, err)
				}
			})
		}
	}
}

func TestBoundFileToolsObservePermissionChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	level := wsfs.AuthorityFull
	files := &FileWriteSession{
		Root: root, Cwd: root, Authority: wsfs.AuthorityFull,
		CurrentAuthority: func() wsfs.Authority { return level },
		Record:           func(context.Context, FileWriteCall) error { return nil },
	}
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Env: []string{},
		Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: files,
		CallerBinding: boundCallers{backends: map[string]string{"bound": wsagent.BackendWerk}},
	})
	if !s.fsReadTools() || !s.fileWriteTools() {
		t.Fatal("full authority did not admit daemon reads and writes")
	}
	level = wsfs.AuthorityWorkdirWrite
	if s.fileWriteTools() {
		t.Fatal("a connection admitted at full still uses that permission after a downgrade")
	}
	level = wsfs.AuthorityReadOnly
	if !s.fsReadTools() || s.fileWriteTools() || !s.refuseBoundReadOnlyExec("exec.run") {
		t.Fatal("the bound connection did not become read-only")
	}
	if text, failed := rawCorrelatedToolCall(t, s, "fs.write", "fixture-call", map[string]any{"path": "test.txt", "content": "new"}); !failed {
		t.Fatalf("the old connection accepted a direct write: %s", text)
	}
	if _, err := os.Stat(filepath.Join(root, "test.txt")); !os.IsNotExist(err) {
		t.Fatalf("read-only call touched the target: %v", err)
	}
	level = ""
	if s.fsReadTools() || s.fileWriteTools() {
		t.Fatal("revoked connection still admits filesystem tools")
	}

	// An immutable read-only worker (LiveAuthority == false) is not blocked by
	// the lead read-only no-exec gate; its launches go through the read-only
	// allowlist instead.
	worker := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Env: []string{},
		Conversation: "worker", ExecCutover: wsagent.BackendWerk,
		FileWrites: &FileWriteSession{
			Root: root, Cwd: root, Authority: wsfs.AuthorityReadOnly,
			CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly },
		},
		CallerBinding: boundCallers{backends: map[string]string{"worker": wsagent.BackendWerk}},
	})
	if worker.refuseBoundReadOnlyExec("exec.run") || worker.refuseBoundReadOnlyExec("exec.shell") {
		t.Fatal("an immutable read-only worker was blocked by the lead no-exec gate")
	}
}

func TestModelFileToolsKeepDaemonStateReadOnly(t *testing.T) {
	fx := newFSFixture(t, wsagent.BackendWerk)
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	session := wsdashboard.SessionDir(dir, fx.s.conversation)
	ctx := context.Background()
	db, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	row := wsmeta.DurableAgentRecord{ReplyID: fx.s.conversation, Backend: wsagent.BackendWerk, JSON: json.RawMessage(`{"operator":false}`)}
	if err := db.PutDurableAgentRecord(ctx, row); err != nil {
		t.Fatal(err)
	}
	fx.s.callerBinding = boundCallers{backends: map[string]string{fx.s.conversation: wsagent.BackendWerk}}
	fx.s.fileWrites = &FileWriteSession{Authority: wsfs.AuthorityReadOnly}
	var admitted []string
	f := NewServerWithOptions(ServerOptions{
		Root: fx.root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk,
		FileWrites: &FileWriteSession{Root: fx.root, Authority: wsfs.AuthorityFull,
			Record: func(_ context.Context, call FileWriteCall) error {
				admitted = append(admitted, call.ID)
				return nil
			}},
	})
	const prior = `{"operator":false}`
	const readOnly = "daemon state is read-only"
	refuseWrite := func(path string) {
		t.Helper()
		if text, failed := rawCorrelatedToolCall(t, f, "fs.write", "write", map[string]any{"path": path, "content": `{"operator":true}`}); !failed || !strings.Contains(text, readOnly) {
			t.Fatalf("write %s = %v, %s", path, failed, text)
		}
	}
	dbPath := filepath.Join(dir, wsmeta.DBName)
	refuseWrite(dbPath)
	absentSidecars := 0
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		path := dbPath + suffix
		_, statErr := os.Stat(path)
		refuseWrite(path)
		if errors.Is(statErr, os.ErrNotExist) {
			absentSidecars++
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("creation of %s was not refused: %v", path, err)
			}
		} else if statErr != nil {
			t.Fatal(statErr)
		}
	}
	if absentSidecars == 0 {
		t.Fatal("expected an absent SQLite sidecar")
	}
	agentRecord := filepath.Join(session, wsdashboard.AgentRecordFileName)
	// The daemon can open this spelling on a case-insensitive volume.
	permissionRecord := filepath.Join(session, strings.ToUpper(wsdashboard.SessionPermissionFileName))
	systemPrompt := filepath.Join(session, wsdashboard.SessionSystemPromptFileName)
	inbox := wsinbox.Dir(session)
	inboxName, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"fixture input"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	inboxEntry := filepath.Join(inbox, inboxName)
	for _, path := range []string{
		agentRecord,
		permissionRecord,
		systemPrompt,
		filepath.Join(inbox, "entry.json"),
		filepath.Join(dir, "another-daemon-state.json"),
	} {
		mustWrite(t, filepath.Dir(path), filepath.Base(path), prior)
		if text, failed := fx.call("fs.read", map[string]any{"path": path}); !failed || !strings.Contains(text, errFSCacheProtected.Error()) || strings.Contains(text, prior) {
			t.Fatalf("protected session-state read = %v, %s", failed, text)
		}
		refuseWrite(path)
		edit := map[string]any{"path": path, "edits": []map[string]string{{"oldText": "false", "newText": "true"}}}
		if text, failed := rawCorrelatedToolCall(t, f, "fs.edit", "edit", edit); !failed || !strings.Contains(text, readOnly) {
			t.Fatalf("session-state edit = %v, %s", failed, text)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != prior {
			t.Fatalf("trusted state = %s, %v", got, err)
		}
	}
	for i, path := range []string{dbPath, agentRecord, permissionRecord, systemPrompt, inboxEntry} {
		alias := filepath.Join(fx.root, fmt.Sprintf("alias-%d", i))
		if err := os.Link(path, alias); err != nil {
			t.Fatal(err)
		}
		refuseWrite(alias)
		if path == inboxEntry {
			held, err := wsinbox.Held(inbox)
			if err != nil {
				t.Fatal(err)
			}
			if claimed, err := wsinbox.ClaimInputs(inbox, held); err != nil || len(claimed) != 1 {
				t.Fatalf("claim fixture input: %v, %v", claimed, err)
			}
			refuseWrite(alias)
		}
	}
	out := filepath.Join(fx.root, "project-workflow.md")
	mustWrite(t, fx.root, filepath.Base(out), "old")
	if text, failed := rawCorrelatedToolCall(t, f, "fs.write", "outside", map[string]any{"path": out, "content": "generated"}); failed {
		t.Fatalf("project workflow write: %s", text)
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "generated" {
		t.Fatalf("project workflow file = %s, %v", got, err)
	}
	if !slices.Equal(admitted, []string{"outside"}) {
		t.Fatalf("admitted model writes = %v", admitted)
	}
	if got, err := db.DurableAgentRecords(ctx); err != nil || len(got) != 1 || got[0].ReplyID != row.ReplyID || got[0].Backend != row.Backend || string(got[0].JSON) != string(row.JSON) {
		t.Fatalf("durable records = %+v, %v", got, err)
	}
}

func TestModelFileToolsFailClosedWithoutDaemonStateDirectory(t *testing.T) {
	root := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, err := wsdashboard.Dir(""); err == nil {
		t.Fatal("test must leave the daemon directory unresolvable")
	}
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk,
		FileWrites: &FileWriteSession{Root: root, Authority: wsfs.AuthorityFull,
			Record: func(context.Context, FileWriteCall) error {
				t.Error("an unverifiable model write reached mutation admission")
				return nil
			}},
	})
	path := filepath.Join(root, "new-file")
	if text, failed := rawCorrelatedToolCall(t, s, "fs.write", "write", map[string]any{"path": path, "content": "new"}); !failed || !strings.Contains(text, "resolve daemon state directory") {
		t.Fatalf("write with an unresolvable daemon directory = %v, %s", failed, text)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("creation of the target was not refused: %v", err)
	}
}

func TestModelFileWriteHoldsPostureThroughPrepareAndApply(t *testing.T) {
	t.Parallel()

	for _, phase := range []string{"prepare", "apply"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "test.txt")
			var guard sync.RWMutex
			level := wsfs.AuthorityFull
			race := make(chan struct{})
			transitioning := make(chan struct{})
			downgraded := make(chan struct{})
			go func() {
				<-race
				close(transitioning)
				guard.Lock()
				level = wsfs.AuthorityWorkdirWrite
				guard.Unlock()
				close(downgraded)
			}()
			assertHeld := func() {
				if guard.TryLock() {
					guard.Unlock()
					t.Error("the file mutation did not hold the posture guard")
				}
			}
			var once sync.Once
			at := func(here string) {
				assertHeld()
				if here == phase {
					once.Do(func() {
						close(race)
						<-transitioning
					})
				}
			}
			binding := &FileWriteSession{
				Root: root, Authority: wsfs.AuthorityFull, LiveAuthority: true,
				HoldAuthority: func() func() {
					guard.RLock()
					return func() {
						if data, err := os.ReadFile(target); err != nil || string(data) != "admitted" {
							t.Errorf("file write after releasing the posture guard = %q, %v", data, err)
						}
						guard.RUnlock()
					}
				},
				CurrentAuthority: func() wsfs.Authority {
					at("prepare")
					return level
				},
				Record: func(_ context.Context, call FileWriteCall) error {
					at("apply")
					if call.Authority != wsfs.AuthorityFull || call.Intent.Outcome() != "not applied" {
						t.Errorf("intent before apply = %+v", call)
					}
					return nil
				},
			}
			s := &Server{fileWrites: binding}
			args := map[string]any{"path": target, "content": "admitted"}
			meta := map[string]any{mcpframe.ToolCallIDMeta: "mutation"}
			res := s.callFSWrite(context.Background(), json.RawMessage("21"), "fs.write", args, meta, dispatchOptions{})
			<-downgraded
			if got, _ := json.Marshal(res); !strings.Contains(string(got), "created") {
				t.Fatalf("write admitted before downgrade = %s", got)
			}
		})
	}
}

func TestModelFileWriteRechecksPostureAfterOperatorGrant(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		after wsfs.Authority
	}{
		{"scoped approval", wsfs.AuthorityWorkdirWrite},
		{"read-only after approval", wsfs.AuthorityReadOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "test.txt")
			var guard sync.RWMutex
			level := wsfs.AuthorityWorkdirWrite
			approved, recorded := false, false
			binding := &FileWriteSession{
				Root: root, Authority: wsfs.AuthorityFull, LiveAuthority: true,
				HoldAuthority: func() func() {
					guard.RLock()
					return guard.RUnlock
				},
				CurrentAuthority: func() wsfs.Authority { return level },
				Approve: func(_ context.Context, call FileWriteCall) error {
					if !guard.TryLock() {
						t.Fatal("operator approval was awaited under the posture guard")
					}
					defer guard.Unlock()
					if call.Authority != wsfs.AuthorityWorkdirWrite {
						t.Errorf("approval authority = %s", call.Authority)
					}
					approved = true
					level = tc.after
					return nil
				},
				Record: func(_ context.Context, call FileWriteCall) error {
					recorded = true
					if !approved || call.Authority != wsfs.AuthorityWorkdirWrite {
						t.Errorf("recorded without scoped approval: %+v", call)
					}
					return nil
				},
			}
			s := &Server{fileWrites: binding}
			args := map[string]any{"path": target, "content": "admitted"}
			meta := map[string]any{mcpframe.ToolCallIDMeta: "mutation"}
			res := s.callFSWrite(context.Background(), json.RawMessage("21"), "fs.write", args, meta, dispatchOptions{})
			data, err := os.ReadFile(target)
			wantWrite := tc.after == wsfs.AuthorityWorkdirWrite
			if !approved || recorded != wantWrite || (wantWrite && (err != nil || string(data) != "admitted")) ||
				(!wantWrite && !errors.Is(err, os.ErrNotExist)) {
				t.Fatalf("file after operator grant = %q, %v (approved %v, recorded %v, response %+v)", data, err, approved, recorded, res)
			}
		})
	}
}

func TestFSEditJSONPassthrough(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, root, "file", "old")
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk,
		FileWrites: &FileWriteSession{Root: root, Authority: wsfs.AuthorityFull, Record: func(context.Context, FileWriteCall) error { return nil }},
	})
	text, failed := rawCorrelatedToolCall(t, s, "fs.edit", "edit-json", map[string]any{"path": "file", "format": "json", "edits": []map[string]string{{"oldText": "old", "newText": "new"}}})
	var got struct {
		Path         string
		Changed      bool
		Replacements int
		SHA256       string
		Diff         string
	}
	if failed || json.Unmarshal([]byte(text), &got) != nil || got.Path != "file" || !got.Changed || got.Replacements != 1 || len(got.SHA256) != 64 || !strings.Contains(got.Diff, "+new") {
		t.Fatalf("%v %s", failed, text)
	}
}

func TestExternalLeadWriteHoldsPerCallAuthorityThroughApply(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	target := filepath.Join(root, "lead.txt")
	var admission sync.RWMutex
	level := wsfs.AuthorityWorkdirWrite
	lower := make(chan struct{})
	attempted := make(chan struct{})
	lowered := make(chan struct{})
	go func() {
		<-lower
		close(attempted)
		admission.Lock()
		level = wsfs.AuthorityReadOnly
		admission.Unlock()
		close(lowered)
	}()
	var once sync.Once
	t.Cleanup(func() {
		once.Do(func() { close(lower) })
		wstestutil.WaitSignal(t, "lowering completed before cleanup", lowered)
	})
	binding := &FileWriteSession{Root: root, Cwd: root}
	binding.PerCallAuthority = func(hold bool) (wsfs.Authority, func()) {
		admission.RLock()
		current := level
		if !hold {
			admission.RUnlock()
			return current, func() {}
		}
		var unlockOnce sync.Once
		unlock := func() { unlockOnce.Do(admission.RUnlock) }
		t.Cleanup(unlock)
		once.Do(func() { close(lower) })
		wstestutil.WaitSignal(t, "lowering issued during admitted write", attempted)
		if admission.TryLock() {
			admission.Unlock()
			t.Error("admitted write did not hold the lowering boundary")
		}
		return current, func() {
			if data, err := os.ReadFile(target); err != nil || string(data) != "admitted" {
				t.Errorf("write released before applying: %q, %v", data, err)
			}
			unlock()
		}
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Harness: wsagent.BackendClaude, CallerBinding: stubCallerBinding{backend: wsagent.BackendClaude}, Conversation: "lead", FileWrites: binding})
	if !s.fileWriteTools() {
		t.Fatal("external lead without a recorder cannot list writes")
	}
	text, failed := rawCorrelatedToolCall(t, s, "fs.write", "", map[string]any{"path": target, "content": "admitted"})
	wstestutil.WaitSignal(t, "lowering acknowledged after write", lowered)
	if failed {
		t.Fatalf("admitted external write: %s", text)
	}
	if s.fileWriteTools() {
		t.Fatal("lowered lead still lists writes")
	}
	if text, failed := rawCorrelatedToolCall(t, s, "fs.write", "", map[string]any{"path": target, "content": "denied"}); !failed {
		t.Fatalf("lowered lead wrote: %s", text)
	}
}

func TestScratchFileWriteSurfaceAndBoundaries(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	s := newCallTestServer(t.TempDir())
	defer s.Close()
	s.conversation, s.execCutover = "child", "codex"
	scratch := wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "scratchtest", ReplyID: "own"}
	s.fileWrites = &FileWriteSession{Root: s.root, Authority: wsfs.AuthorityReadOnly, Scratch: scratch}
	wsstate.ForgetScratchOccupancy("scratchtest")
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy("scratchtest") })
	key, err := s.sessions.mint(s.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fs.write", "fs.edit"} {
		assertDocVisibility(t, s, key, name, true)
		if !slices.Contains(listedNames(s), s.connectionDescriptor().aliases.advertised(name)) {
			t.Fatal("not listed", name)
		}
	}
	call := func(name, path string, inner bool, wantFail bool) {
		t.Helper()
		args := map[string]any{"path": path, "session_key": key}
		if name == "fs.write" {
			args["content"] = "abcd"
		} else {
			args["edits"] = []map[string]string{{"oldText": "abcd", "newText": "a"}}
		}
		var raw string
		if inner {
			encoded, _ := json.Marshal(args)
			raw = callToolOnce(t, s, 1, "do", map[string]any{"session_key": key, "code": "return await ws." + name + "(" + string(encoded) + ");"})
		} else {
			raw = callToolOnce(t, s, 1, name, args)
		}
		if failed := callResponseIsError(t, raw); failed != wantFail {
			t.Fatalf("%s inner=%v fail=%v want=%v: %s", path, inner, failed, wantFail, raw)
		}
	}
	for _, inner := range []bool{false, true} {
		own := filepath.Join(scratch.ChildDir(), fmt.Sprintf("file%v", inner))
		call("fs.write", own, inner, false)
		call("fs.edit", own, inner, false)
		for _, path := range []string{filepath.Join(s.root, "forbidden"), filepath.Join(scratch.SessionDir(), "x"), filepath.Join(scratch.SessionDir(), "agents", "other", "x"), filepath.Join(scratch.ChildDir(), "..", "escape")} {
			call("fs.write", path, inner, true)
			call("fs.edit", path, inner, true)
		}
	}
	if n, _ := wsstate.ScratchOccupancy("scratchtest"); n != 2 {
		t.Fatalf("occupancy=%d", n)
	}
	wsstate.SetScratchOccupancy("scratchtest", wsstate.ScratchWarnBytes)
	call("fs.write", filepath.Join(scratch.ChildDir(), "threshold"), false, false)
	if n, _ := wsstate.ScratchOccupancy("scratchtest"); n <= wsstate.ScratchWarnBytes {
		t.Fatal(n)
	}
	t.Run("links", func(t *testing.T) {
		link := filepath.Join(scratch.ChildDir(), "link")
		if err := os.Symlink(s.root, link); err != nil {
			t.Skip(err)
		}
		call("fs.write", filepath.Join(link, "escaped"), false, true)
		if err := os.RemoveAll(scratch.ChildDir()); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(s.root, scratch.ChildDir()); err != nil {
			t.Fatal(err)
		}
		call("fs.write", filepath.Join(scratch.ChildDir(), "escaped"), false, true)
		if _, err := os.Stat(filepath.Join(s.root, "escaped")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	})
}

func TestScratchFileWriteLowering(t *testing.T) {
	setupMailboxTestEnv(t)
	level := wsfs.AuthorityWorkdirWrite
	scratch := wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "loweringtest", ReplyID: "own"}
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy("loweringtest") })
	root := t.TempDir()
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "child", ExecCutover: wsagent.BackendWerk, FileWrites: &FileWriteSession{Root: root, Authority: level, LiveAuthority: true, CurrentAuthority: func() wsfs.Authority { return level }, Scratch: scratch}})
	defer s.Close()
	write := func(path string, wantFail bool) {
		t.Helper()
		text, failed := rawCorrelatedToolCall(t, s, "fs.write", "write", map[string]any{"path": path, "content": "x"})
		if failed != wantFail {
			t.Fatalf("%s: %v %s", path, failed, text)
		}
	}
	write(filepath.Join(scratch.SessionDir(), "a"), false)
	write(filepath.Join(root, "worktree"), false)
	for _, path := range []string{filepath.Join(scratch.CacheRoot, "scratch", "other", "x"), filepath.Join(scratch.CacheRoot, "proj", "x"), filepath.Join(t.TempDir(), "outside")} {
		write(path, true)
	}
	level = wsfs.AuthorityReadOnly
	write(filepath.Join(scratch.SessionDir(), "b"), true)
	write(filepath.Join(scratch.ChildDir(), "c"), false)
}

func TestScratchFileWriteNarrowedSurface(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	t.Setenv(envAllowedTools, "doc,do,fs.read")
	s := newCallTestServer(t.TempDir())
	defer s.Close()
	s.conversation, s.execCutover = "child", "codex"
	s.fileWrites = &FileWriteSession{Root: s.root, Authority: wsfs.AuthorityReadOnly, Scratch: wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "narrowtest", ReplyID: "own"}}
	key, err := s.sessions.mint(s.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fs.write", "fs.edit"} {
		assertDocVisibility(t, s, key, name, false)
		if slices.Contains(listedNames(s), s.connectionDescriptor().aliases.advertised(name)) {
			t.Fatal("listed", name)
		}
		raw := callToolOnce(t, s, 1, name, map[string]any{"path": filepath.Join(s.fileWrites.Scratch.ChildDir(), "file"), "content": "x", "session_key": key})
		if !callResponseIsError(t, raw) {
			t.Fatal(raw)
		}
	}
	s.conversation = ""
	if s.fileWriteTools() {
		t.Fatal("unhosted scratch admitted")
	}
}

func TestScratchNoReadOnlyLeadWrites(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	s := newCallTestServer(t.TempDir())
	defer s.Close()
	s.conversation, s.execCutover = "lead", "codex"
	b := wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "excludedlead", ReplyID: "own", NoReadOnlyWrites: true}
	s.fileWrites = &FileWriteSession{Root: s.root, Authority: wsfs.AuthorityReadOnly, Scratch: b}
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy("excludedlead") })
	key, err := s.sessions.mint(s.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fs.write", "fs.edit"} {
		assertDocVisibility(t, s, key, name, false)
		if slices.Contains(listedNames(s), s.connectionDescriptor().aliases.advertised(name)) {
			t.Fatal("listed", name)
		}
		for _, inner := range []bool{false, true} {
			args := map[string]any{"path": filepath.Join(b.ChildDir(), "file"), "content": "x", "session_key": key}
			if name == "fs.edit" {
				delete(args, "content")
				args["edits"] = []map[string]string{{"oldText": "x", "newText": "y"}}
			}
			var raw string
			if inner {
				encoded, _ := json.Marshal(args)
				raw = callToolOnce(t, s, 1, "do", map[string]any{"session_key": key, "code": "return await ws." + name + "(" + string(encoded) + ");"})
			} else {
				raw = callToolOnce(t, s, 1, name, args)
			}
			if !callResponseIsError(t, raw) {
				t.Fatal(raw)
			}
		}
	}
	s.fileWrites.Authority = wsfs.AuthorityWorkdirWrite
	t.Setenv(wsagent.EnvPermissionLevel, "workdir-write")
	text, failed := rawCorrelatedToolCall(t, s, "fs.write", "write", map[string]any{"path": filepath.Join(b.SessionDir(), "allowed"), "content": "x"})
	if failed {
		t.Fatal(text)
	}
}

// modelFileCacheFixture is a bound Full-authority file-write connection whose
// per-connection WS_CACHE_HOME differs from both the process WS_CACHE_HOME
// (isolated per fixture from TestMain's shared cache) and the isolated
// HOME-derived cache.
type modelFileCacheFixture struct {
	s       *Server
	key     string
	root    string
	conn    string // canonical per-connection cache root
	scratch wsfs.ScratchBinding
}

func newModelFileCacheFixture(t *testing.T, level wsfs.Authority) *modelFileCacheFixture {
	t.Helper()
	home := wstestutil.CanonicalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	conn := wstestutil.CanonicalTempDir(t)
	// Isolate the process WS_CACHE_HOME from TestMain's shared cache and from
	// the connection's.
	process := wstestutil.CanonicalTempDir(t)
	t.Setenv(wsstate.EnvCacheHome, process)
	root := wstestutil.CanonicalTempDir(t)
	initGit(t, root)
	scratch := wsfs.ScratchBinding{CacheRoot: conn, RootReplyID: "modelfilecache", ReplyID: "own"}
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy("modelfilecache") })
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Conversation: "child", ExecCutover: wsagent.BackendWerk,
		Env: parallelTestEnv(t, "WS_CACHE_HOME="+conn, "HOME="+home, "USERPROFILE="+home),
		FileWrites: &FileWriteSession{Root: root, Cwd: root, Authority: level, Scratch: scratch,
			LiveAuthority: true, CurrentAuthority: func() wsfs.Authority { return level },
			Record: func(context.Context, FileWriteCall) error { return nil }},
	})
	t.Cleanup(s.Close)
	if got, err := wsstate.CacheRoot(s.stateOptions()); err != nil || got != conn {
		t.Fatalf("connection cache root = %q, %v; want %q", got, err, conn)
	}
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	return &modelFileCacheFixture{s: s, key: key, root: root, conn: conn, scratch: scratch}
}

// modelFileProtected is the refusal every protected-cache denial must carry,
// so an unrelated refusal (boundary, approval, setup) cannot satisfy a case.
const modelFileProtected = "daemon state is read-only"

// modelFileSeed creates path with prior content and returns it.
func modelFileSeed(t *testing.T, path string) string {
	t.Helper()
	const prior = "prior daemon-owned bytes\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(prior), 0o644); err != nil {
		t.Fatal(err)
	}
	return prior
}

// refuses drives fs.write and fs.edit against path and fails with the real
// on-disk bytes when either tool is admitted.
func (f *modelFileCacheFixture) refuses(t *testing.T, path string) {
	t.Helper()
	prior := modelFileSeed(t, path)
	read := func() string {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	text, failed := rawCorrelatedToolCall(t, f.s, "fs.write", "w", map[string]any{"path": path, "content": "MODEL OVERWRITE\n", "session_key": f.key})
	if !failed || !strings.Contains(text, modelFileProtected) || read() != prior {
		t.Errorf("fs.write %s: refused=%v, on-disk bytes=%q (prior %q), response=%s", path, failed, read(), prior, text)
	}
	// Reseed so an admitted fs.write cannot make fs.edit fail for a stale oldText.
	modelFileSeed(t, path)
	text, failed = rawCorrelatedToolCall(t, f.s, "fs.edit", "e", map[string]any{"path": path, "edits": []map[string]string{{"oldText": "prior", "newText": "MODEL EDIT"}}, "session_key": f.key})
	if !failed || !strings.Contains(text, modelFileProtected) || read() != prior {
		t.Errorf("fs.edit %s: refused=%v, on-disk bytes=%q (prior %q), response=%s", path, failed, read(), prior, text)
	}
}

// TestModelFileCacheRootWriteMatrix pins the model write boundary over the
// per-connection cache root: the daemon state, every other cache subtree and
// other sessions' scratch are refused for fs.write/fs.edit, while the caller's
// own scratch and path.write keep working.
func TestModelFileCacheRootWriteMatrix(t *testing.T) {
	f := newModelFileCacheFixture(t, wsfs.AuthorityFull)
	process, err := wsstate.CacheRoot(wsstate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if process == f.conn {
		t.Fatal("process and connection cache roots must differ")
	}
	connDash, err := wsdashboard.Dir(f.conn)
	if err != nil {
		t.Fatal(err)
	}
	// Control (green before and after): the process-default dashboard dir.
	t.Run("control process dashboard", func(t *testing.T) {
		dash, err := wsdashboard.Dir("")
		if err != nil {
			t.Fatal(err)
		}
		f.refuses(t, filepath.Join(dash, "model-file-matrix.json"))
	})
	// Pre-fix gap 1: <connection cache>/dashboard writable.
	t.Run("connection dashboard", func(t *testing.T) {
		f.refuses(t, filepath.Join(connDash, "model-file-matrix.json"))
		f.refuses(t, filepath.Join(connDash, "sessions", "x", "agent.json"))
	})
	// Pre-fix gap 2: non-dashboard cache subtrees.
	t.Run("connection proj", func(t *testing.T) {
		f.refuses(t, filepath.Join(f.conn, "proj", "key", "report-paths", "x.md"))
		f.refuses(t, filepath.Join(f.conn, "proj", "key", "shared", "docs", "x.md"))
	})
	t.Run("connection other cache subtree", func(t *testing.T) {
		f.refuses(t, filepath.Join(f.conn, "index", "meta.json"))
	})
	// The connection HOME names a third cache, distinct from the connection's
	// WS_CACHE_HOME and the process one.
	t.Run("connection HOME-derived cache", func(t *testing.T) {
		derived := filepath.Join(f.s.getenv("HOME"), ".cache", wsstate.DefaultCacheDirName)
		if derived == f.conn || derived == process {
			t.Fatalf("HOME-derived cache %q must differ from %q and %q", derived, f.conn, process)
		}
		f.refuses(t, filepath.Join(derived, "proj", "key", "x.md"))
		f.refuses(t, filepath.Join(derived, "dashboard", "model-file-matrix.json"))
	})
	t.Run("process non-dashboard cache", func(t *testing.T) {
		f.refuses(t, filepath.Join(process, "proj", "key", "x.md"))
	})
	t.Run("other session scratch", func(t *testing.T) {
		f.refuses(t, filepath.Join(f.conn, "scratch", "othersession", "x.md"))
	})
	// A Full session owns its whole SessionDir (including agents/other), so the
	// sibling denial is asserted for a read-only child, whose only scratch
	// root is ChildDir.
	t.Run("read-only child cannot write sibling scratch", func(t *testing.T) {
		g := newModelFileCacheFixture(t, wsfs.AuthorityReadOnly)
		g.refuses(t, filepath.Join(g.scratch.SessionDir(), "x.md"))
		g.refuses(t, filepath.Join(g.scratch.SessionDir(), "agents", "other", "x.md"))
		own := filepath.Join(g.scratch.ChildDir(), "own.md")
		if text, failed := rawCorrelatedToolCall(t, g.s, "fs.write", "own", map[string]any{"path": own, "content": "ok\n", "session_key": g.key}); failed {
			t.Fatalf("read-only child own scratch write: %s", text)
		}
	})
	t.Run("symlink into protected cache", func(t *testing.T) {
		target := filepath.Join(f.conn, "proj", "key", "linked.md")
		modelFileSeed(t, target)
		for name, link := range map[string]string{
			"worktree": filepath.Join(f.root, "link-proj"),
			"scratch":  filepath.Join(f.scratch.SessionDir(), "link-proj"),
		} {
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Dir(target), link); err != nil {
				t.Skip(err)
			}
			path := filepath.Join(link, "linked.md")
			// fs.write and fs.edit through the link must both be refused.
			t.Run(name, func(t *testing.T) { f.refuses(t, path) })
		}
	})
	// A Full write mutates in place, so an external hard link to cache content
	// is the same protected file: both tools refuse and the content survives.
	t.Run("external hard link to cache proj", func(t *testing.T) {
		target := filepath.Join(f.conn, "proj", "key", "shared", "hardlinked.md")
		prior := modelFileSeed(t, target)
		alias := filepath.Join(wstestutil.CanonicalTempDir(t), "alias.md")
		if err := os.Link(target, alias); err != nil {
			t.Skip(err)
		}
		f.refuses(t, alias)
		for _, p := range []string{target, alias} {
			if got, err := os.ReadFile(p); err != nil || string(got) != prior {
				t.Errorf("%s bytes = %q, %v; want %q", p, got, err, prior)
			}
		}
	})
	t.Run("own scratch is writable", func(t *testing.T) {
		for _, level := range []wsfs.Authority{wsfs.AuthorityFull, wsfs.AuthorityWorkdirWrite} {
			g := newModelFileCacheFixture(t, level)
			path := filepath.Join(g.scratch.SessionDir(), "notes", "own.md")
			if text, failed := rawCorrelatedToolCall(t, g.s, "fs.write", "own", map[string]any{"path": path, "content": "ok\n", "session_key": g.key}); failed {
				t.Fatalf("%v own session scratch write: %s", level, text)
			}
			if text, failed := rawCorrelatedToolCall(t, g.s, "fs.edit", "own", map[string]any{"path": path, "edits": []map[string]string{{"oldText": "ok", "newText": "edited"}}, "session_key": g.key}); failed {
				t.Fatalf("%v own session scratch edit: %s", level, text)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "edited\n" {
				t.Fatalf("%v own scratch bytes = %q, %v", level, got, err)
			}
		}
	})
	t.Run("worktree stays writable", func(t *testing.T) {
		path := filepath.Join(f.root, "ok.txt")
		if text, failed := rawCorrelatedToolCall(t, f.s, "fs.write", "wt", map[string]any{"path": path, "content": "ok\n", "session_key": f.key}); failed {
			t.Fatalf("worktree write: %s", text)
		}
	})
	t.Run("path.write generated path stays writable", func(t *testing.T) {
		resp := callToolOnce(t, f.s, 31, "path.generate", map[string]any{"session_key": f.key, "kind": "review", "stems": []any{"findings"}})
		if toolIsError(t, resp) {
			t.Fatalf("path.generate: %s", resp)
		}
		generated := strings.TrimSpace(toolText(t, resp))
		if !strings.HasPrefix(generated, f.conn+string(os.PathSeparator)) {
			t.Fatalf("generated path %q is not under the connection cache %q", generated, f.conn)
		}
		if resp := callToolOnce(t, f.s, 32, "path.write", map[string]any{"session_key": f.key, "path": generated, "content": "findings\n"}); toolIsError(t, resp) {
			t.Fatalf("path.write: %s", resp)
		}
		if got, err := os.ReadFile(generated); err != nil || string(got) != "findings\n" {
			t.Fatalf("generated bytes = %q, %v", got, err)
		}
		// The generated path is token-gated: fs.write into it stays refused.
		f.refuses(t, generated)
	})
}

// TestUnboundStudioWriteRefusesExplicitDaemonStateDirectory: a Rig Studio
// connection without a durable write binding writes directly inside its pack,
// yet an explicit dashboard state directory placed inside the pack is still
// daemon state. The pack lies outside every cache root, so only the explicit
// state directory can produce the refusal. Nothing is created and the Studio
// host is not notified; an ordinary pack file stays writable.
func TestUnboundStudioWriteRefusesExplicitDaemonStateDirectory(t *testing.T) {
	s, _, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	if s.fileWrites != nil {
		t.Fatal("the Studio fixture must have no durable write binding")
	}
	state := filepath.Join(s.root, "daemon-state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	s.dashboard.dir = func() (string, error) { return state, nil }
	for _, tc := range []struct {
		tool string
		args map[string]any
		path string
	}{
		{"fs.write", map[string]any{"path": "daemon-state/new.json", "content": "x"}, filepath.Join(state, "new.json")},
		{"fs.write", map[string]any{"path": "daemon-state/sub/new.json", "content": "x"}, filepath.Join(state, "sub", "new.json")},
	} {
		text, failed := rigStudioCallTool(t, s, tc.tool, tc.args)
		if !failed || !strings.Contains(text, modelFileProtected) {
			t.Errorf("%s %v = failed %v, %s", tc.tool, tc.args["path"], failed, text)
		}
		if _, err := os.Stat(tc.path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s created %s: %v", tc.tool, tc.path, err)
		}
	}
	if n := studioNotifiedCount(host); n != 0 {
		t.Fatalf("refused writes notified the Studio host %d times", n)
	}
	text, failed := rigStudioCallTool(t, s, "fs.write", map[string]any{"path": "clips-v2/ok.clip2.json", "content": "ok"})
	if failed {
		t.Fatalf("ordinary pack write = %s", text)
	}
	if n := studioNotifiedCount(host); n != 1 {
		t.Fatalf("ordinary pack write notify count = %d, want 1", n)
	}
}
