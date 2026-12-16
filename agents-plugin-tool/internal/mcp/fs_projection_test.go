package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestFSProjectionDirectAndInner(t *testing.T) {
	for _, tc := range []struct {
		name, backend                      string
		worker, readOnly, cutover, removed bool
		directReads                        bool
	}{
		{name: "Claude lead", backend: wsagent.BackendClaude},
		{name: "Claude worker", backend: wsagent.BackendClaude, worker: true},
		{name: "Claude FS cutover lead", backend: wsagent.BackendClaude, removed: true, directReads: true},
		{name: "Claude FS cutover worker", backend: wsagent.BackendClaude, worker: true, removed: true, directReads: true},
		{name: "Claude read-only FS cutover", backend: wsagent.BackendClaude, worker: true, readOnly: true, removed: true, directReads: true},
		{name: "Pi FS cutover lead", backend: wsagent.BackendPiRPC, removed: true, directReads: true},
		{name: "Pi FS cutover worker", backend: wsagent.BackendPiRPC, worker: true, removed: true, directReads: true},
		{name: "Codex worker", backend: wsagent.BackendCodex, worker: true},
		{name: "AGY worker", backend: wsagent.BackendAgy, worker: true},
		{name: "Pi worker", backend: wsagent.BackendPiRPC, worker: true},
		{name: "Codex cutover", backend: wsagent.BackendCodex, worker: true, cutover: true, directReads: true},
		{name: "Pi cutover", backend: wsagent.BackendPiRPC, worker: true, cutover: true, directReads: true},
		{name: "Pi read-only without exec cutover", backend: wsagent.BackendPiRPC, worker: true, readOnly: true, removed: true, directReads: true},
		{name: "Pi read-only with exec cutover", backend: wsagent.BackendPiRPC, worker: true, readOnly: true, removed: true, cutover: true, directReads: true},
		{name: "Werk", backend: wsagent.BackendWerk, cutover: true, directReads: true},
		{name: "Claude read-only", backend: wsagent.BackendClaude, worker: true, readOnly: true},
		{name: "Codex read-only", backend: wsagent.BackendCodex, worker: true, readOnly: true},
		{name: "AGY read-only", backend: wsagent.BackendAgy, worker: true, readOnly: true},
	} {
		for _, codeMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/code-mode=%v", tc.name, codeMode), func(t *testing.T) {
				base, key := doTestServer(t)
				if tc.worker {
					var err error
					key, err = NewAgentKeyStore().MintChild(base.root, key)
					if err != nil {
						t.Fatal(err)
					}
					t.Setenv(envAllowedTools, strings.Join(wsagent.AgentWSTools, ","))
					t.Setenv(wsagent.EnvAgentSessionKey, key)
				}
				t.Setenv(envHostedSession, "")
				t.Setenv(envHostedSessionKey, "")
				level := wsfs.AuthorityWorkdirWrite
				if tc.readOnly {
					level = wsfs.AuthorityReadOnly
				}
				t.Setenv(wsagent.EnvPermissionLevel, string(level))
				if codeMode {
					enableCatalogMode(t, base, key)
				} else {
					ordinaryToolInventory(t, base)
				}
				conversation := wsmailbox.ReplyID(key)
				binding := &FileWriteSession{Root: base.root, Cwd: base.root, Authority: level,
					PerCallAuthority: func(bool) (wsfs.Authority, func()) { return level, func() {} }}
				if tc.backend == wsagent.BackendWerk {
					binding.CurrentAuthority = func() wsfs.Authority { return level }
				}
				cutover := ""
				if tc.cutover {
					cutover = tc.backend
				}
				s := NewServerWithOptions(ServerOptions{
					Root: base.root, Version: "test", Env: os.Environ(), Harness: tc.backend,
					Conversation: conversation, ExecCutover: cutover, NativeReadsRemoved: tc.removed,
					FileWrites: binding, CallerBinding: boundCallers{backends: map[string]string{conversation: tc.backend}},
				})
				t.Cleanup(s.Close)
				mustWrite(t, base.root, "sample.txt", "needle\n")
				names := codeModeListedNames(t, s)
				entry, found := s.lookupSession(key)
				ck, sk := s.codeModeCapabilityKeys(key, entry, found)
				inner := discoveryToolNames(s.codeModeVisibleTools(key, entry, found, ck, sk))
				for _, name := range fsReadToolNames {
					if got := names[s.connectionDescriptor().aliases.advertised(name)]; got != tc.directReads {
						t.Errorf("direct %s = %v, want %v", name, got, tc.directReads)
					}
					wantInner := tc.directReads || codeMode
					if inner[s.connectionDescriptor().aliases.advertised(name)] != wantInner {
						t.Errorf("inner %s = %v, want %v", name, inner, wantInner)
					}
					assertDocVisibility(t, s, key, name, wantInner)
				}
				for _, name := range []string{"fs.edit", "fs.write"} {
					if names[s.connectionDescriptor().aliases.advertised(name)] != !tc.readOnly || inner[s.connectionDescriptor().aliases.advertised(name)] != !tc.readOnly {
						t.Errorf("%s: direct=%v inner=%v readOnly=%v", name, names, inner, tc.readOnly)
					}
					assertDocVisibility(t, s, key, name, !tc.readOnly)
					args := map[string]any{"session_key": key, "path": "sample.txt"}
					if name == "fs.write" {
						args["content"] = "permitted"
					} else {
						args["edits"] = []any{map[string]any{"oldText": "needle", "newText": "permitted"}}
					}
					preflight := s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("4"), name, args, nil))
					if responseIsError(preflight) != tc.readOnly {
						t.Fatalf("%s static admission: %s", name, doResponseText(preflight))
					}
				}
				args := map[string]any{"session_key": key, "path": "sample.txt"}
				direct := s.callTool(context.Background(), doRequest(json.RawMessage("2"), "fs.read", args, nil))
				if responseIsError(direct) == tc.directReads {
					t.Fatalf("direct read: %s", doResponseText(direct))
				}
				if !tc.directReads && !strings.Contains(doResponseText(direct), errNoFSReadTools.Error()) {
					t.Fatal(doResponseText(direct))
				}
				read := runDo(t, s, key, `return [ws.fs.read({path:"sample.txt",format:"json"}), ws.fs.grep({path:"sample.txt",pattern:"needle"}), ws.fs.list({path:"."}), ws.fs.glob({pattern:"*.txt"})];`)
				if responseIsError(read) == (tc.directReads || codeMode) {
					t.Fatalf("inner reads: %s", doResponseText(read))
				}
				if tc.readOnly {
					for name, args := range map[string]map[string]any{
						"fs.write": {"path": "sample.txt", "content": "forbidden"},
						"fs.edit":  {"path": "sample.txt", "edits": []any{map[string]any{"oldText": "needle", "newText": "forbidden"}}},
					} {
						args["session_key"] = key
						raw, _ := json.Marshal(args)
						resp := runDo(t, s, key, "ws."+name+"("+string(raw)+");")
						if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "trace (0 calls,") || !strings.Contains(doResponseText(resp), "ChildSafeWSTools") {
							t.Fatalf("static %s: %s", name, doResponseText(resp))
						}
						for _, opts := range []dispatchOptions{{}, {doInner: true}} {
							resp = s.callToolInternal(context.Background(), doRequest(json.RawMessage("3"), name, args, nil), opts)
							if !responseIsError(resp) {
								t.Fatalf("runtime %s: %s", name, doResponseText(resp))
							}
						}
					}
					data, err := os.ReadFile(base.root + "/sample.txt")
					if err != nil || string(data) != "needle\n" {
						t.Fatalf("read-only mutation: %q %v", data, err)
					}
				}
				if codeMode {
					block, _, _ := s.codeModeCatalog(key, entry, found)
					if strings.Contains(block, "namespace fs {") {
						t.Fatal("file reads must stay on-demand in the catalog header", block)
					}
				}
			})
		}
	}
}

func TestFSProjectionLeadLoweringKeepsDirectReads(t *testing.T) {
	for _, removed := range []bool{false, true} {
		t.Run(fmt.Sprintf("removed=%v", removed), func(t *testing.T) {
			s, f := hostedBackendConnection(t, wsagent.BackendClaude, wsagent.BuiltinBackendRegistrations())
			s.nativeReadsRemoved = removed
			enableCatalogMode(t, s, f.hosted)
			level := wsfs.AuthorityWorkdirWrite
			s.fileWrites = &FileWriteSession{Root: f.root, PerCallAuthority: func(bool) (wsfs.Authority, func()) { return level, func() {} }}
			for _, wantWrites := range []bool{true, false} {
				names := codeModeListedNames(t, s)
				for _, name := range fsReadToolNames {
					if names[name] != removed {
						t.Fatalf("permission change altered direct %s: listed=%v removed=%v", name, names[name], removed)
					}
				}
				for _, name := range []string{"fs.edit", "fs.write"} {
					if names[name] != wantWrites {
						t.Fatalf("%s listed=%v want %v", name, names[name], wantWrites)
					}
				}
				level = wsfs.AuthorityReadOnly
			}
		})
	}
}

func TestFSProjectionLaunchFactRequiresConversation(t *testing.T) {
	t.Parallel()

	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Env: []string{}, NativeReadsRemoved: true})
	t.Cleanup(s.Close)
	if s.fsReadTools() || s.nativeReadsRemoved {
		t.Fatal("unbound launch fact granted direct reads")
	}
}
