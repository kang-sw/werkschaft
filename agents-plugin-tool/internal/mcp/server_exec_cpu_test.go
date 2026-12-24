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

// execLegacyCPUHolders reports the advisory only on exit, as a short burst does.
type execLegacyCPUHolders struct {
	execCPUHolders
	advisory   *cpubudget.Advisory
	beforeExit func()
}

const legacyCPUStdout = "legacy stdout\nexec_key: output text\n"
const legacyCPUStderr = "legacy stderr without trailing newline"

func (h *execLegacyCPUHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	h.monitor = spec.MonitorCPU
	h.hosted.HolderEvent(id, wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: []byte(legacyCPUStdout)})
	h.hosted.HolderEvent(id, wsholder.Event{Event: "output", Seq: 2, Stream: "stderr", Data: []byte(legacyCPUStderr)})
	if h.beforeExit != nil {
		h.beforeExit()
	}
	zero := 0
	h.hosted.HolderEvent(id, wsholder.Event{Event: "exit", Seq: 3, ExitCode: &zero, CPUAdvisory: h.advisory})
	return wsholder.ChildStatus{State: "exited", PID: 123}, nil
}

func TestExecCPULegacyHostedReply(t *testing.T) {
	crossed := &cpubudget.Advisory{CPUTime: 23 * time.Second, Demoted: true}
	for _, tc := range []struct {
		name       string
		advisory   *cpubudget.Advisory
		available  bool
		flipReader bool
		spawn      bool
	}{
		{name: "locked_available", advisory: crossed, available: true},
		{name: "locked_unavailable", advisory: crossed},
		{name: "reader_loses_locked", advisory: crossed, available: true, flipReader: true},
		{name: "reader_gains_locked", advisory: crossed, flipReader: true},
		{name: "below_threshold", available: true},
		{name: "zero_cpu", advisory: &cpubudget.Advisory{Demoted: true}, available: true},
		{name: "negative_cpu", advisory: &cpubudget.Advisory{CPUTime: -time.Second}, available: true},
		{name: "spawn_unchanged", advisory: crossed, available: true, spawn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLeadProfile(t)
			isolateFSProviderEnv(t)
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			t.Setenv(wsagent.EnvPermissionLevel, "")
			root := t.TempDir()
			s := NewServer(root, "test")
			key, _ := parseLoginResponse(t, callLogin(t, s, 900014, root, nil))
			holders := &execLegacyCPUHolders{advisory: tc.advisory}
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
			setAvailable := func(available bool) {
				s.execCutover = ""
				if available {
					s.execCutover = wsagent.BackendWerk
				}
			}
			setAvailable(tc.available)
			if got := s.execLockedAdvisoryAvailable(); got != tc.available {
				t.Fatalf("launch eligibility=%v want=%v", got, tc.available)
			}
			if tc.flipReader {
				holders.beforeExit = func() { setAvailable(!tc.available) }
			}
			tool := "exec.shell"
			args := map[string]any{"command": "printf 'legacy output'"}
			if tc.spawn {
				tool = "exec.spawn"
				args = map[string]any{"cmd": os.Args[0], "args": []string{"-test.run=^$"}}
			}
			text, bad := callExecTool(t, s, key, tool, args)
			if bad {
				t.Fatal(text)
			}
			if holders.monitor != !tc.spawn {
				t.Fatalf("CPU monitoring=%v spawn=%v", holders.monitor, tc.spawn)
			}
			id := lineValue(t, execKeyLine, text)
			view, err := hosted.Get("lead", id)
			if err != nil {
				t.Fatal(err)
			}
			if !view.Legacy || !view.Terminal() || view.LockDomain != "" {
				t.Fatalf("not a completed unlocked legacy job: %+v", view)
			}
			r := hosted.LegacyResponse(view, true)
			// LegacyResponse stamps its read time; compare all other bytes exactly.
			for _, line := range strings.Split(text, "\n") {
				if value, ok := strings.CutPrefix(line, "updated_at: "); ok {
					r.UpdatedAt = value
				}
			}
			want := formatExecResponse(r, true)
			if !tc.spawn && tc.advisory != nil && tc.advisory.CPUTime > 0 {
				readerAvailable := tc.available != tc.flipReader
				advisory := view.HostedJobRow.CPUAdvisoryText(readerAvailable)
				line := "cpu_advisory: " + advisory + "\n"
				if strings.Count(text, "cpu_advisory: ") != 1 || !strings.Contains(text, line) {
					t.Fatalf("missing or duplicate advisory for reader eligibility=%v: %s", readerAvailable, text)
				}
				if strings.Index(text, line) > strings.Index(text, "========== stdout ==========") {
					t.Fatalf("advisory follows output: %s", text)
				}
				text = strings.Replace(text, line, "", 1)
			}
			if text != want {
				t.Fatalf("legacy reply changed beyond advisory:\ngot: %s\nwant: %s", text, want)
			}
			if r.Stdout != legacyCPUStdout || r.Stderr != legacyCPUStderr {
				t.Fatalf("stream content changed: stdout=%q stderr=%q", r.Stdout, r.Stderr)
			}
			for _, field := range []string{"exec_id:", "lock_state:", "holder_pid:", "payload_pid:", "lock_notice:", "hint:"} {
				if strings.Contains(text, field) {
					t.Errorf("legacy unlocked reply has %s", field)
				}
			}
			if n := len(sessions.list()); n != 0 {
				t.Fatalf("sync launch sent %d async notices", n)
			}
		})
	}
}

func TestExecCPULegacyFormatterPreservesGuidanceAndStreams(t *testing.T) {
	r := execjob.Response{
		ExecKey: "legacy-key", Status: "running", PID: 123,
		StdoutBytes: 4, StderrBytes: 3, CombinedBytes: 7,
		Guidance: "read the retained output", Stdout: "out\n", Stderr: "err",
	}
	for _, streams := range []bool{false, true} {
		base := formatExecResponse(r, streams)
		if got := formatExecResponseWithAdvisory(r, streams, ""); got != base {
			t.Fatalf("empty advisory changed reply: %q want %q", got, base)
		}
		got := formatExecResponseWithAdvisory(r, streams, "measured CPU")
		advisory := "cpu_advisory: measured CPU\n"
		if strings.Count(got, advisory) != 1 || strings.Replace(got, advisory, "", 1) != base {
			t.Fatalf("advisory changed legacy metadata, guidance, or streams: %q", got)
		}
		if !strings.Contains(got, "guidance: "+r.Guidance+"\n"+advisory) {
			t.Fatalf("advisory did not follow guidance: %q", got)
		}
	}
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
