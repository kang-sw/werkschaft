package wsagent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise real external backends and holder validation rather than calling a
// binding helper from the test. Both an already resolved hello and one restored
// by a successor daemon must keep following the permission store.
func TestExternalWorkerMCPGrantsAcrossRejoin(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendCodex, BackendClaude, BackendAgy} {
		for _, level := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite} {
			t.Run(backend+"/"+string(level), func(t *testing.T) {
				h, _ := workerRecoveryHarness(t, backend)
				id, holder := spawnHeldRecoveryWorker(t, h, backend, string(level))
				rec := h.record(id)
				hello, void, ok := h.runner.ResolveMCPToken(rec.MCPToken)
				if !ok || hello.FileWrites == nil {
					t.Fatal("external worker token has no live file/grant binding")
				}
				files := hello.FileWrites
				assertExternalGrantBinding(t, hello, rec, level)
				caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
				if backend == BackendAgy {
					caller = verifiedLeadCaller(leadParent.ReplyID, h.root, BackendAgy, h.opts.Config)
				}
				path, access := t.TempDir(), GrantAccessRead
				commands := []string{"sw_vers"}
				if level == PermissionWorkdirWrite {
					path, access, commands = h.root, GrantAccessWrite, nil
				}
				path, err := filepath.EvalSymlinks(path)
				if err != nil {
					t.Fatal(err)
				}
				grant := func() string {
					t.Helper()
					got, err := h.runner.AgentGrant(context.Background(), caller, AgentGrantRequest{
						Address: AgentAddress(id), ExtraCommands: commands,
						ExtraPaths: []GrantPath{{Path: path, Access: access}},
					})
					if err != nil {
						t.Fatal(err)
					}
					return got.Grant.ID
				}
				check := func(binding *wsfs.FileWriteSession, active bool) {
					t.Helper()
					got := binding.CurrentGrants()
					if active {
						if !slices.Equal(got.ReadRoots, []string{path}) || !slices.Equal(got.Programs, commands) {
							t.Fatalf("live reach=%+v", got)
						}
						if level == PermissionWorkdirWrite && !slices.Equal(got.WriteRoots, []string{path}) {
							t.Fatalf("live write reach=%+v", got)
						}
						if level == PermissionReadOnly && len(got.WriteRoots) != 0 {
							t.Fatalf("read-only worker gained write reach=%+v", got)
						}
					} else if len(got.ReadRoots)+len(got.WriteRoots)+len(got.Programs) != 0 {
						t.Fatalf("inactive reach=%+v", got)
					}
				}
				check(files, false)
				grantID := grant()
				check(files, true)
				if _, err := h.runner.AgentRevoke(caller, AgentRevokeRequest{Address: AgentAddress(id), GrantID: grantID}); err != nil {
					t.Fatal(err)
				}
				check(files, false)
				grantID = grant()
				check(files, true)

				h.runner.Close()
				h.holders.restart()
				h.startAt("http://127.0.0.1:1")
				eventually(t, "external worker validated and rejoined", func() bool {
					c := h.runner.conv(id)
					if c == nil {
						return false
					}
					ready := false
					c.do(func() { ready = c.proc != nil && !c.replaying && c.workerRejoined })
					return ready
				})
				if restored := h.record(id); restored.MCPToken != rec.MCPToken || restored.HolderID != holder {
					t.Fatalf("replacement changed process identity: %+v", restored)
				}
				hello, void, ok = h.runner.ResolveMCPToken(rec.MCPToken)
				if !ok || hello.FileWrites == nil {
					t.Fatal("restored token has no live binding")
				}
				assertExternalGrantBinding(t, hello, rec, level)
				files = hello.FileWrites
				check(files, true)
				if _, err := h.runner.AgentRevoke(caller, AgentRevokeRequest{Address: AgentAddress(id), GrantID: grantID}); err != nil {
					t.Fatal(err)
				}
				check(files, false)
				grant()
				check(files, true)
				if _, err := h.runner.Stop(id); err != nil {
					t.Fatal(err)
				}
				if !isClosed(void) {
					t.Fatal("stopped process retained token authority")
				}
				check(files, false)
				if _, _, ok := h.runner.ResolveMCPToken(rec.MCPToken); ok {
					t.Fatal("stopped process token still resolves")
				}
			})
		}
	}
}

func assertExternalGrantBinding(t *testing.T, hello wsdashboard.ProxyHello, rec Record, level PermissionLevel) {
	t.Helper()
	files := hello.FileWrites
	if files == nil || files.Grants == nil {
		t.Fatal("external binding has no live grant projection")
	}
	if files.Root != rec.Root || files.Cwd != rec.workDir() || files.Authority != wsfs.Authority(level) ||
		files.CurrentAuthority != nil || files.HoldAuthority != nil || files.PerCallAuthority != nil ||
		files.LiveAuthority || files.Approve != nil || files.Record != nil || hello.RecordExecLaunch != nil {
		t.Fatal("external worker lost launch scope/authority or gained durable recording/approval semantics")
	}
	if hello.Env[EnvPermissionLevel] != string(level) || hello.Conversation != rec.ReplyID {
		t.Fatal("external worker lost its immutable launch authority or conversation")
	}
}

// Publish Started inside Backend.Start, as the external backends do during
// their protocol handshake. This catches binding after Start returns.
type externalGrantStartProbe struct {
	*fakeBackend
	runner *Runner
	probe  chan<- error
	fail   bool
}

func (b externalGrantStartProbe) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if spec.MCPSession == nil {
		b.probe <- errors.New("external worker has no MCP session")
	} else {
		spec.MCPSession.Started(nil, 123)
		hello, _, ok := b.runner.ResolveMCPToken(spec.MCPSession.Token)
		if !ok || hello.FileWrites == nil || hello.FileWrites.Grants == nil || hello.FileWrites.Record != nil || hello.RecordExecLaunch != nil ||
			hello.FileWrites.CurrentAuthority != nil {
			b.probe <- fmt.Errorf("token readiness preceded external grant binding: ok=%v files=%+v", ok, hello.FileWrites)
		} else {
			b.probe <- nil
		}
	}
	if b.fail {
		return nil, errors.New("fixture start failure")
	}
	return b.fakeBackend.Start(ctx, spec)
}

func TestExternalWorkerMCPBindingPrecedesReadiness(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint("fail=", fail), func(t *testing.T) {
			h := newHarness(t, map[string]string{"chat": `{"backend":"claude","ws_tools":["tickets.query"]}`})
			h.runner.Close()
			probe := make(chan error, 1)
			reg := h.config.Backends[suiteBackend]
			b := &externalGrantStartProbe{fakeBackend: h.backend, probe: probe, fail: fail}
			reg.Backend, reg.ProcessKind, reg.WorkerHTTPMCP = b, ProcessExternal, true
			h.config.Backends[suiteBackend] = reg
			h.endpoint = "http://127.0.0.1:1"
			h.start()
			b.runner = h.runner
			id := h.create("chat").ID
			if _, err := h.runner.Send(id, "work"); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "backend published its token", func() (bool, string) {
				select {
				case err := <-probe:
					if err != nil {
						t.Fatal(err)
					}
					return true, ""
				default:
					return false, "backend has not reported"
				}
			})
			c := h.runner.conv(id)
			c.do(func() {})
			h.runner.mu.Lock()
			token := h.runner.mcpTokenOf[id]
			h.runner.mu.Unlock()
			if fail && token != "" {
				t.Fatal("failed backend retained its token")
			}
		})
	}
}
