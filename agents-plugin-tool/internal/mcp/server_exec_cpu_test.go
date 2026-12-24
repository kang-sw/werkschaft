package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Drive holder events at Spawn so the real MCP launch observes a burst that
// ends within its synchronous window, without spending host CPU in the test.
type execCPUHolders struct {
	lifecycleHolders
	hosted  *execjob.Hosted
	monitor bool
}

func (*execCPUHolders) LaunchWith(wsholder.LaunchSpec) (string, error) { return "cpu-holder", nil }
func (*execCPUHolders) Replay(string) error                            { return nil }
func (h *execCPUHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	h.monitor = spec.MonitorCPU
	h.hosted.HolderEvent(id, wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: []byte("needle result\n")})
	zero := 0
	h.hosted.HolderEvent(id, wsholder.Event{Event: "exit", Seq: 2, ExitCode: &zero, CPUAdvisory: &cpubudget.Advisory{CPUTime: 23 * time.Second, Demoted: true}})
	return wsholder.ChildStatus{State: "exited", PID: 123}, nil
}

func TestExecCPUReplyAndRepeatedTail(t *testing.T) {
	for _, tool := range []string{"exec.shell", "exec.run"} {
		for _, async := range []bool{false, true} {
			for _, available := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/async_%v/locked_%v", tool, async, available), func(t *testing.T) {
					useLeadProfile(t)
					isolateFSProviderEnv(t)
					t.Setenv("WS_CACHE_HOME", t.TempDir())
					t.Setenv(wsagent.EnvPermissionLevel, "")
					root := t.TempDir()
					s := NewServer(root, "test")
					key, _ := parseLoginResponse(t, callLogin(t, s, 900013, root, nil))
					holders := &execCPUHolders{}
					store, err := execjob.OpenHostedStore(filepath.Join(t.TempDir(), "jobs.db"))
					if err != nil {
						t.Fatal(err)
					}
					sessions := &execTestSessions{seen: map[string]bool{}}
					hosted, err := execjob.NewHosted(execjob.HostedOptions{Holders: holders, Store: store, Sessions: sessions, ExitDir: t.TempDir()})
					if err != nil {
						store.Close()
						t.Fatal(err)
					}
					defer hosted.Close()
					holders.hosted = hosted
					hosted.Start()
					s.exec, s.conversation = func() *execjob.Hosted { return hosted }, "lead"
					if available {
						s.execCutover = wsagent.BackendWerk
					}
					if got := s.execLockedAdvisoryAvailable(); got != available {
						t.Fatalf("session eligibility=%v want=%v", got, available)
					}
					args := map[string]any{"async": async}
					if tool == "exec.shell" {
						args["cmd"] = "printf 'needle result\\n'"
					} else {
						args["exe"] = os.Args[0]
						args["args"] = []string{"-test.run=^$"}
					}
					text, bad := callExecTool(t, s, key, tool, args)
					if bad {
						t.Fatal(text)
					}
					if !holders.monitor {
						t.Fatal("MCP local launch did not opt into monitoring")
					}
					id := lineValue(t, execIDLine, text)
					view, err := hosted.Get("lead", id)
					if err != nil || view.CPUAdvisory.CPUTime != 23*time.Second || view.ExecLockedAvailable != available || view.LockDomain != "" {
						t.Fatalf("view=%+v err=%v", view, err)
					}
					check := func(text string, want bool) {
						t.Helper()
						if strings.Count(text, "cpu_advisory: ") != 1 || strings.Contains(text, "exec.locked") != want {
							t.Fatalf("advisory count/eligibility: %s", text)
						}
						for _, field := range []string{"lock_state:", "holder_pid:", "lock_notice:", "hint:"} {
							if strings.Contains(text, field) {
								t.Errorf("unlocked response has %s", field)
							}
						}
					}
					check(text, available)
					for _, pattern := range []bool{false, true} {
						for i := 0; i < 2; i++ {
							tailArgs := map[string]any{"exec_id": id}
							if pattern {
								tailArgs["pattern"] = "needle"
							}
							tail, bad := callExecTool(t, s, key, "exec.tail", tailArgs)
							if bad {
								t.Fatal(tail)
							}
							check(tail, available)
							if !strings.Contains(tail, "needle result") {
								t.Fatalf("lost output: %s", tail)
							}
						}
					}
					// Readers use their current tools, while the async notice keeps the
					// owner's launch-time eligibility in the persisted job metadata.
					s.execCutover = ""
					if !available {
						s.execCutover = wsagent.BackendWerk
					}
					tail, bad := callExecTool(t, s, key, "exec.tail", map[string]any{"exec_id": id})
					if bad {
						t.Fatal(tail)
					}
					check(tail, !available)
					if async {
						wstestutil.Wait(t, "async completion notice", func() (bool, string) { n := len(sessions.list()); return n == 1, fmt.Sprint(n) })
						checkNotice := sessions.list()[0]
						if strings.Count(checkNotice, "cpu_advisory: ") != 1 || strings.Contains(checkNotice, "exec.locked") != available {
							t.Fatalf("notice=%s", checkNotice)
						}
					} else if n := len(sessions.list()); n != 0 {
						t.Fatalf("sync launch sent %d async notices", n)
					}
				})
			}
		}
	}
}
