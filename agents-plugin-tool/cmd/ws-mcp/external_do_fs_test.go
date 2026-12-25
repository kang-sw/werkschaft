package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const externalDoFSBatch = `const found = ws.fs_glob({pattern:"*.json",format:"json"});
if (found.entries.length !== 1) throw new Error("unexpected glob: " + JSON.stringify(found));
const read = ws.fs_read({path:found.entries[0].path,format:"json"});
if (JSON.parse(read.content).value !== "old") throw new Error("unexpected JSON read");
ws.fs_edit({path:found.entries[0].path,expected_sha256:read.sha256,edits:[{oldText:"old",newText:"new"}]});
ws.fs_write({path:"blob.txt",content:ws.blob("B")});
return "batch-complete";`

const externalDoFSBlob = "`raw` ${notJavaScript} C:\\work\\file\n\\\\server\\share\n"

func externalDoFSScript(backend, code string) string {
	reg := wsagent.BuiltinBackendRegistrations()[backend]
	for _, name := range []string{"glob", "read", "edit", "write"} {
		advertised, _ := wsagent.ApplyToolNameScheme(reg.ToolNameScheme, "fs."+name)
		code = strings.ReplaceAll(code, "ws.fs_"+name, "ws."+advertised)
	}
	return code
}

func seedExternalDoFSBatch(t *testing.T, root string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "seed.json"), []byte("{\"value\":\"old\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertExternalDoFSBatch(t *testing.T, client *externalWorkerMCPClient, backend, key, root string) {
	t.Helper()
	reply := client.callTool("do", map[string]any{
		"session_key": key, "code": externalDoFSScript(backend, externalDoFSBatch), "blobs": map[string]string{"B": externalDoFSBlob},
	})
	if reply.IsError || !strings.Contains(reply.Text, "batch-complete") {
		t.Fatalf("filesystem batch: %+v", reply)
	}
	for name, want := range map[string]string{"seed.json": "{\"value\":\"new\"}\n", "blob.txt": externalDoFSBlob} {
		if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v; want %q", name, data, err, want)
		}
	}
}

func TestExternalWorkerDoFSBatch(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendAgy, wsagent.BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			fx := newExternalGrantFixture(t, backend, false, nil)
			seedExternalDoFSBatch(t, fx.root)
			if _, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
				Tier: backend + ".small", Prompt: "batch filesystem verification", Authority: string(wsagent.PermissionWorkdirWrite),
			}); err != nil {
				t.Fatal(err)
			}
			spec := fx.waitStart()
			hello, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
			if !ok {
				t.Fatal("worker token did not resolve")
			}
			assertExternalWorkerWriteBinding(t, hello)
			client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
			client.initialize()
			assertExternalDoFSBatch(t, client, backend, spec.WSMCP.Env[wsagent.EnvAgentSessionKey], fx.root)
		})
	}
}

func TestExternalLeadDoFSBatchAndLowering(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendAgy, wsagent.BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			fx := newExternalGrantFixture(t, backend, false, nil, true)
			seedExternalDoFSBatch(t, fx.root)
			options := wsagent.LeadOptions{}
			if backend != wsagent.BackendAgy {
				options.PermissionLevel = wsagent.PermissionWorkdirWrite
			}
			lead, err := fx.runner.CreateLead(backend, fx.root, options)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fx.runner.Send(lead.ID, "start"); err != nil {
				t.Fatal(err)
			}
			spec := fx.waitStart()
			wstestutil.Wait(t, "lead process installed", func() (bool, string) {
				state, err := fx.runner.Get(lead.ID)
				return err == nil && state.Process, fmt.Sprintf("state=%+v err=%v", state, err)
			})
			hello, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
			if !ok || hello.FileWrites == nil || hello.FileWrites.PerCallAuthority == nil ||
				hello.FileWrites.CurrentAuthority != nil || hello.FileWrites.Record != nil || hello.FileWrites.Approve != nil {
				t.Fatal("external lead did not retain its per-call-only binding")
			}
			key := hello.Env[wsagent.EnvHostedSessionKey]
			client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
			client.initialize()
			write := func() externalMCPToolReply {
				return client.callTool("do", map[string]any{"session_key": key,
					"code": externalDoFSScript(backend, `ws.fs_write({path:"forbidden.txt",content:ws.blob("B")});`), "blobs": map[string]string{"B": externalDoFSBlob}})
			}
			if backend == wsagent.BackendAgy {
				// Per (6800)=a, an ordinary AGY lead derives workdir-write
				// from LegacyDefault even though AGY has no selectable
				// PermissionLevels; it must not invent a lowering path.
				if hello.FileWrites.AuthorityForCall() != wsfs.AuthorityWorkdirWrite || write().IsError {
					t.Fatal("AGY hosted lead did not retain workdir-write authority")
				}
			} else {
				assertExternalDoFSBatch(t, client, backend, key, fx.root)
				before := client.listTools()
				if _, err := fx.runner.SetPermissionLevel(lead.ID, wsagent.PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
				if hello.FileWrites.AuthorityForCall() != wsfs.AuthorityReadOnly || !write().IsError {
					t.Fatal("lowered hosted lead accepted an inner write")
				}
				after := client.listTools()
				for _, read := range []string{"fs.read", "fs.grep", "fs.list", "fs.glob"} {
					reg := wsagent.BuiltinBackendRegistrations()[backend]
					advertised, _ := wsagent.ApplyToolNameScheme(reg.ToolNameScheme, read)
					if slices.Contains(before, advertised) != slices.Contains(after, advertised) {
						t.Fatalf("lowering changed direct read projection for %s", read)
					}
				}
			}
			if backend == wsagent.BackendAgy {
				if data, err := os.ReadFile(filepath.Join(fx.root, "forbidden.txt")); err != nil || string(data) != externalDoFSBlob {
					t.Fatalf("AGY worktree write target = %q, %v; want blob content", data, err)
				}
			} else if _, err := os.Stat(filepath.Join(fx.root, "forbidden.txt")); !os.IsNotExist(err) {
				t.Fatalf("refused target exists: %v", err)
			}
		})
	}
}

func TestExternalWorkerDoFSLiveGrantsAndLaunchAuthority(t *testing.T) {
	for _, level := range []wsagent.PermissionLevel{wsagent.PermissionWorkdirWrite, wsagent.PermissionReadOnly} {
		t.Run(string(level), func(t *testing.T) {
			fx := newExternalGrantFixture(t, wsagent.BackendClaude, false, nil)
			workerRoot, outside := filepath.Join(fx.root, "worker"), filepath.Join(fx.root, "extra-write")
			for _, path := range []string{workerRoot, outside} {
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			runGit(t, workerRoot, "init")
			spawned, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
				Tier: wsagent.BackendClaude + ".small", Prompt: "live grant verification", Authority: string(level), Worktree: workerRoot,
			})
			if err != nil {
				t.Fatal(err)
			}
			spec := fx.waitStart()
			client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
			client.initialize()
			key := spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
			target := filepath.Join(outside, "granted.txt")
			write := func(content string) externalMCPToolReply {
				return client.callTool("do", map[string]any{"session_key": key, "code": fmt.Sprintf(
					`ws.fs.write({path:%q,content:ws.blob("B")}); return "written";`, filepath.ToSlash(target)), "blobs": map[string]string{"B": content}})
			}
			if reply := write("ungranted"); !reply.IsError {
				t.Fatalf("ungranted inner write: %+v", reply)
			}
			request := wsagent.AgentGrantRequest{
				Address: spawned.Address, ExtraPaths: []wsagent.GrantPath{{Path: outside, Access: wsagent.GrantAccessWrite}},
			}
			if level == wsagent.PermissionReadOnly {
				request.Authority = string(wsagent.PermissionWorkdirWrite)
			}
			grant, err := fx.runner.AgentGrant(context.Background(), fx.parent, request)
			if err != nil {
				t.Fatal(err)
			}
			if level == wsagent.PermissionReadOnly && grant.Native != "pending-idle-restart" {
				t.Fatalf("elevation = %+v", grant)
			}
			reply := write("granted")
			if reply.IsError != (level == wsagent.PermissionReadOnly) {
				t.Fatalf("granted inner write at launch level %s: %+v", level, reply)
			}
			if _, err := fx.runner.AgentRevoke(fx.parent, wsagent.AgentRevokeRequest{Address: spawned.Address, GrantID: grant.Grant.ID}); err != nil {
				t.Fatal(err)
			}
			if reply := write("revoked"); !reply.IsError {
				t.Fatalf("revoked inner write: %+v", reply)
			}
			data, err := os.ReadFile(target)
			if level == wsagent.PermissionReadOnly {
				if !os.IsNotExist(err) {
					t.Fatalf("pending elevation wrote %q: %v", data, err)
				}
			} else if err != nil || string(data) != "granted" {
				t.Fatalf("grant/revoke target = %q, %v", data, err)
			}
			if got := fx.daemon.ProxySessions(); got != 1 {
				t.Fatalf("proxy sessions = %d, want one connection across grant changes", got)
			}
		})
	}
}
