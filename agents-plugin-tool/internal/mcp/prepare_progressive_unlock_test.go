package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func prepareIntegrationBlocks(t *testing.T, resp response) []contentBlock {
	t.Helper()
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	return doContentBlocks(resp.Result.(map[string]any)["content"])
}

func requirePrepareRefusal(t *testing.T, resp response, token string) {
	t.Helper()
	if !responseIsError(resp) || !resp.prepareRefusal || !strings.Contains(doResponseText(resp), token) {
		t.Fatalf("want %s refusal: %+v\n%s", token, resp, doResponseText(resp))
	}
}

func TestPrepareProgressiveUnlockFileIdentity(t *testing.T) {
	for _, transport := range []string{"direct", "call", "literal-do", "runtime-do"} {
		t.Run(transport, func(t *testing.T) {
			r := prepareGateRig(t, PrepareModeEnforce, true)
			r.s.conversation, r.s.execCutover = "file-identity", wsagent.BackendWerk
			approvals, records := 0, 0
			r.s.fileWrites = &FileWriteSession{Root: r.s.root, Cwd: r.s.root, Authority: wsfs.AuthorityWorkdirWrite,
				Approve: func(context.Context, FileWriteCall) error { approvals++; return nil },
				Record:  func(context.Context, FileWriteCall) error { records++; return nil },
			}
			bindPrepareTestScratch(t, r.s, r.key)
			mustWrite(t, r.s.root, "seed", "old")
			for _, name := range []string{"fs.write", "fs.edit"} {
				args := map[string]any{"path": "new", "content": "blocked"}
				if name == "fs.edit" {
					args = map[string]any{"path": "seed", "edits": []any{map[string]any{"oldText": "old", "newText": "changed"}}}
				}
				var resp response
				switch transport {
				case "direct":
					resp = prepareGateCall(r.s, r.key, name, args)
				case "call":
					resp = prepareGateCall(r.s, r.key, "call", map[string]any{"tool": name, "arguments": args})
				case "literal-do":
					resp = runDo(t, r.s, r.key, fmt.Sprintf("return ws.%s(%s);", name, mustMarshalJSON(t, args)))
				case "runtime-do":
					// Preflight sees the unlocked outer identity; runtime must use
					// the explicit, still locked caller before stripping its key.
					outer, err := r.s.sessions.mint(r.s.root, roleLead, "")
					if err != nil {
						t.Fatal(err)
					}
					if _, err := r.s.sessions.updatePrepareLedger(outer, func(l *PrepareLedger) error {
						l.EnforceConfirmed, l.UnlockedTools = true, []string{name}
						return nil
					}); err != nil {
						t.Fatal(err)
					}
					args["session_key"] = r.key
					resp = runDo(t, r.s, outer, fmt.Sprintf("const args=%s; return ws.%s(args);", mustMarshalJSON(t, args), name))
				}
				requirePrepareRefusal(t, resp, "prepare_locked: "+name)
				if transport == "literal-do" && !strings.Contains(doResponseText(resp), "trace (0 calls,") {
					t.Fatal(doResponseText(resp))
				}
				if transport == "runtime-do" && !strings.Contains(doResponseText(resp), "trace (1 calls,") {
					t.Fatal(doResponseText(resp))
				}
			}
			if approvals != 0 || records != 0 {
				t.Fatalf("blocked file hooks: approvals=%d records=%d", approvals, records)
			}
			if _, err := os.Stat(filepath.Join(r.s.root, "new")); !os.IsNotExist(err) {
				t.Fatalf("blocked write created file: %v", err)
			}
			if data, err := os.ReadFile(filepath.Join(r.s.root, "seed")); err != nil || string(data) != "old" {
				t.Fatalf("blocked edit: %q %v", data, err)
			}
			assertPrepareNoTodos(t, r)

			r.selector(prepareReplies(`{"intent_status":"ALLOW","rule_ids":[],"step_bundle_ids":[],"unlock_tools":["fs.write","fs.edit"],"situational_note":""}`))
			got := r.call(t, map[string]any{"intent": "write and edit files"})
			expectPrepareIDs(t, "file unlocks", got.UnlockedTools, "fs.write", "fs.edit")
			for name, args := range map[string]map[string]any{
				"fs.write": {"path": "new", "content": "allowed"},
				"fs.edit":  {"path": "seed", "edits": []any{map[string]any{"oldText": "old", "newText": "changed"}}},
			} {
				args["session_key"] = r.key
				resp := r.s.callTool(context.Background(), doRequest(json.RawMessage("1"), name, args, map[string]any{mcpframe.ToolCallIDMeta: "file-" + name}))
				if responseIsError(resp) {
					t.Fatal(doResponseText(resp))
				}
			}
			if approvals != 2 || records != 2 {
				t.Fatalf("unlocked file hooks: approvals=%d records=%d", approvals, records)
			}
			for path, want := range map[string]string{"new": "allowed", "seed": "changed"} {
				if data, err := os.ReadFile(filepath.Join(r.s.root, path)); err != nil || string(data) != want {
					t.Fatalf("%s = %q, %v", path, data, err)
				}
			}
		})
	}
}

func TestPrepareProgressiveUnlockParsedJSONWarnings(t *testing.T) {
	for _, mode := range []string{PrepareModeWarn, PrepareModeEnforce} {
		t.Run(mode, func(t *testing.T) {
			r := prepareGateRig(t, PrepareModeOff, false)
			args := func() map[string]any { return map[string]any{"key": "workflow.lang", "format": "json"} }
			baseline := prepareIntegrationBlocks(t, prepareGateCall(r.s, r.key, "config.get", args()))[0].Text
			var want any
			if err := json.Unmarshal([]byte(baseline), &want); err != nil {
				t.Fatal(err)
			}
			setPrepareMode(t, r.s, r.key, mode, wsconfig.ScopeGlobal)
			// The fixture's resolver write bypasses config.set dispatch, which
			// normally invalidates the memo after a configuration change.
			r.s.prepareMode(r.key)
			for _, transport := range []string{"direct", "call", "do"} {
				t.Run(transport, func(t *testing.T) {
					var resp response
					switch transport {
					case "direct":
						resp = prepareGateCall(r.s, r.key, "config.get", args())
					case "call":
						resp = prepareGateCall(r.s, r.key, "call", map[string]any{"tool": "config.get", "arguments": args()})
					case "do":
						resp = runDo(t, r.s, r.key, `const a=ws.config.get({key:"workflow.lang",format:"json"}); const b=ws.config.get({key:"workflow.lang",format:"json"}); return [a,b];`)
					}
					blocks := prepareIntegrationBlocks(t, resp)
					if len(blocks) != 2 || blocks[1].Type != "text" || strings.Count(blocks[1].Text, "prepare_warning:") != 1 {
						t.Fatalf("warning blocks: %+v", blocks)
					}
					valueText, _, _ := strings.Cut(blocks[0].Text, "\n\n--- trace (")
					var value any
					if err := json.Unmarshal([]byte(valueText), &value); err != nil {
						t.Fatalf("invalid value JSON: %v: %s", err, valueText)
					}
					expected := want
					if transport == "do" {
						expected = []any{want, want}
					} else if blocks[0].Text != baseline {
						t.Fatalf("handler JSON changed: %s -> %s", baseline, blocks[0].Text)
					}
					if !reflect.DeepEqual(value, expected) {
						t.Fatalf("successful value=%#v want=%#v", value, expected)
					}
				})
			}
		})
	}
}

func TestPrepareProgressiveUnlockUnreadableStorage(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	dirs, err := r.s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot, err := canonicalSessionDirsRoot(dirs)
	if err != nil {
		t.Fatal(err)
	}
	r.s.sessions.records = boundLineageRecords(t, cacheRoot)
	// Keep identity in the ordinary cache, then close the underlying SQL
	// handle. This exercises a real read failure distinct from corrupt JSON.
	if _, found := r.s.lookupSession(r.key); !found {
		t.Fatal("missing cached identity")
	}
	if err := r.s.sessions.withPrepareLedgerDB(r.key, func(db *sessionDB) error { return db.db.Close() }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.s.sessions.loadPrepareLedger(r.key); err == nil {
		t.Fatal("ledger fixture remained readable")
	}
	resp := prepareGateCall(r.s, r.key, "todo.add", map[string]any{"key": "blocked", "title": "never"})
	requirePrepareRefusal(t, resp, "prepare_ledger_unavailable:")
	text := doResponseText(resp)
	for _, hidden := range []string{"prepare_locked:", r.key, "sql:", "database is closed"} {
		if strings.Contains(text, hidden) {
			t.Fatalf("storage refusal leaked %q: %s", hidden, text)
		}
	}
	if r.s.live.existing(r.key) != nil {
		t.Fatal("unreadable ledger call registered dashboard state")
	}
	if resp := prepareGateCall(r.s, r.key, "runtime.read", map[string]any{"format": "json"}); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
}
