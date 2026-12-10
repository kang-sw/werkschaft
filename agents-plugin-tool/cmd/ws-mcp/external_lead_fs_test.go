package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExternalLeadFSInitialDiscoveryAndLowering(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			entered, release := make(chan wsagent.StartSpec, 1), make(chan struct{})
			var once sync.Once
			finish := func() { once.Do(func() { close(release) }) }
			fx := newExternalGrantFixture(t, backend, false, func(spec wsagent.StartSpec) {
				entered <- spec
				<-release
			}, true)
			t.Cleanup(finish)
			lead, err := fx.runner.CreateLead(backend, fx.root, wsagent.LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fx.runner.Send(lead.ID, "start"); err != nil {
				t.Fatal(err)
			}
			var spec wsagent.StartSpec
			wstestutil.Wait(t, "external lead MCP handshake", func() (bool, string) {
				select {
				case spec = <-entered:
					return true, ""
				default:
					return false, "Start has not reached the handshake"
				}
			})
			// Start is held at its MCP handshake: c.proc has not been installed.
			hello, void, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
			if !ok || hello.FileWrites == nil {
				t.Fatal("lead has no write binding")
			}
			binding := hello.FileWrites
			if binding.Root != fx.root || binding.Cwd != fx.root || binding.Authority != "" || binding.PerCallAuthority == nil ||
				binding.CurrentAuthority != nil || binding.HoldAuthority != nil || binding.LiveAuthority || binding.Record != nil || binding.Approve != nil || hello.RecordExecLaunch != nil {
				t.Fatalf("external lead binding = %+v", binding)
			}
			client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
			client.initialize()
			tools := client.listTools()
			writable := backend == wsagent.BackendClaude
			for _, tool := range []string{"fs.edit", "fs.write"} {
				if slices.Contains(tools, tool) != writable {
					t.Fatalf("initial %s listing = %v", tool, tools)
				}
			}
			path := filepath.Join(fx.root, "lead-write.txt")
			args := map[string]any{"session_key": hello.Env[wsagent.EnvHostedSessionKey], "path": path, "content": "initial"}
			if reply := client.callTool("fs.write", args); reply.IsError == writable {
				t.Fatalf("initial write: %+v", reply)
			}
			if writable {
				if data, err := os.ReadFile(path); err != nil || string(data) != "initial" {
					t.Fatalf("initial target = %q, %v", data, err)
				}
			} else if binding.AuthorityForCall() != "" {
				t.Fatal("AGY acquired an invented common permission level")
			}
			finish()
			fx.waitStart()
			// Wait until Start has installed c.proc.
			wstestutil.Wait(t, "lead process installed", func() (bool, string) {
				state, err := fx.runner.Get(lead.ID)
				return err == nil && state.Process, fmt.Sprintf("state=%+v err=%v", state, err)
			})
			if writable {
				if _, err := fx.runner.SetPermissionLevel(lead.ID, wsagent.PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
				if binding.AuthorityForCall() != wsfs.AuthorityReadOnly {
					t.Fatal("lowering did not reach the live resolver")
				}
				// A lowered lead keeps fs.write/fs.edit, confined to its own
				// scratch child dir (its read-only scratch WriteRoot).
				for _, tool := range []string{"fs.edit", "fs.write"} {
					if !slices.Contains(client.listTools(), tool) {
						t.Fatalf("lowered lead no longer lists %s", tool)
					}
				}
				if reply := client.callTool("fs.write", args); !reply.IsError {
					t.Fatalf("lowered worktree write succeeded: %+v", reply)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "initial" {
					t.Fatalf("refused lowered write changed target: %q, %v", data, err)
				}
				writeRoot := binding.Scratch.WriteRoot(wsfs.AuthorityReadOnly)
				if writeRoot == "" {
					t.Fatal("lowered lead has no scratch write boundary")
				}
				scratchPath := filepath.Join(writeRoot, "lead-scratch.txt")
				if reply := client.callTool("fs.write", map[string]any{
					"session_key": hello.Env[wsagent.EnvHostedSessionKey],
					"path":        scratchPath,
					"content":     "scratch",
				}); reply.IsError {
					t.Fatalf("lowered lead scratch write refused: %+v", reply)
				}
				if data, err := os.ReadFile(scratchPath); err != nil || string(data) != "scratch" {
					t.Fatalf("scratch target = %q, %v", data, err)
				}
				sessionDir := binding.Scratch.SessionDir()
				if sessionDir == "" {
					t.Fatal("lowered lead has no session scratch dir")
				}
				sibling := filepath.Join(sessionDir, "x.txt")
				if reply := client.callTool("fs.write", map[string]any{
					"session_key": hello.Env[wsagent.EnvHostedSessionKey],
					"path":        sibling,
					"content":     "sibling",
				}); !reply.IsError {
					t.Fatalf("lowered lead wrote outside its scratch child dir: %+v", reply)
				}
				if _, err := os.Stat(sibling); !os.IsNotExist(err) {
					t.Fatalf("refused sibling scratch write left file behind: %v", err)
				}
			}
			if _, err := fx.runner.Stop(lead.ID); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "lead token voided on stop", void)
			if binding.AuthorityForCall() != "" {
				t.Fatal("void token retained file authority")
			}
			code, raw := client.post(fmt.Sprintf(`{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"fs.write","arguments":{"path":%q,"content":"revoked"}}}`, path))
			if code == http.StatusOK {
				t.Fatalf("void token accepted a write: %s", raw)
			}
		})
	}
}
