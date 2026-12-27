package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
)

type computerUseTestHost struct {
	refusal  string
	calls    int
	codeMode bool
	// target and profile record the last dispatched resolution.
	target, profile string
	result          wscomputeruse.Result
	err             error
}

func (h *computerUseTestHost) ComputerUseAccessRefusal(string) string { return h.refusal }
func (h *computerUseTestHost) RunComputerUseTarget(_ context.Context, _ string, target, expectedProfile string, _ []string, codeMode bool) (wscomputeruse.Result, error) {
	h.calls++
	h.codeMode = codeMode
	h.target, h.profile = target, expectedProfile
	return h.result, h.err
}

func computerUseTestServer(t *testing.T, listed bool) (*Server, string, *computerUseTestHost, *testRecordReader) {
	t.Helper()
	s, key := newParallelDoTestServer(t)
	host := &computerUseTestHost{result: wscomputeruse.Result{Text: "done\n[exit 0]"}}
	reader := newTestRecordReader(wsagent.Record{ReplyID: "lead-computer", Lead: true, Backend: wsagent.BackendClaude, ComputerUseAccess: listed})
	s.computerUse, s.computerUseListed = host, listed
	s.conversation, s.recordReader = "lead-computer", reader
	return s, key, host, reader
}

func TestComputerUseDiscoveryLiveGateDirectAndDo(t *testing.T) {
	t.Parallel()
	for _, snapshot := range []bool{false, true} {
		t.Run(map[bool]string{false: "start-off", true: "start-on"}[snapshot], func(t *testing.T) {
			s, key, host, reader := computerUseTestServer(t, snapshot)
			ordinaryToolInventory(t, s)
			if got := listToolNames(t, s)[computerUseTool]; got != snapshot {
				t.Fatalf("listed=%v snapshot=%v", got, snapshot)
			}
			rec, _ := reader.RecordByReplyID(s.conversation)
			for _, on := range []bool{true, false, true} {
				rec.ComputerUseAccess = on
				reader.Set(rec)
				for _, inner := range []bool{false, true} {
					before := host.calls
					var resp response
					if inner {
						resp = runDo(t, s, key, `return ws.computer_use({args:["--help"]});`)
					} else {
						resp = invokeCompanionTestToolRaw(t, s, computerUseTool, map[string]any{"args": []string{"--help"}, "session_key": key})
					}
					if on {
						if responseIsError(resp) || resp.Error != nil || host.calls != before+1 || host.codeMode != inner {
							t.Fatalf("on inner=%v calls=%d: %+v", inner, host.calls, resp)
						}
					} else if !responseIsError(resp) && resp.Error == nil || host.calls != before {
						t.Fatalf("off inner=%v calls=%d: %+v", inner, host.calls, resp)
					}
				}
				_, surface := s.codeModeCapabilityKeys(key, sessionEntry{scope: roleLead}, true)
				if surface.ComputerUseLive != on {
					t.Fatalf("stale code-mode surface: %+v", surface)
				}
			}
			if !snapshot && s.computerUseToolsListed() {
				t.Fatal("live ON rewrote launch snapshot")
			}
		})
	}
}

func TestComputerUseRefusesChildrenUnboundAndReadOnly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		rec     wsagent.Record
		refusal string
		unbound bool
	}{
		{name: "child", rec: wsagent.Record{Lead: true, Parent: &wsagent.ParentRef{ReplyID: "parent"}}},
		{name: "worker", rec: wsagent.Record{}},
		{name: "closed", rec: wsagent.Record{Lead: true, ClosedAt: "closed"}},
		{name: "unbound", rec: wsagent.Record{Lead: true}, unbound: true},
		{name: "external-claude-read-only", rec: wsagent.Record{Lead: true, Backend: wsagent.BackendClaude}, refusal: "computer_use: unavailable under read-only permission level"},
	} {
		// Every gate holds for the local grant and for a remote-only grant.
		for _, remote := range []bool{false, true} {
			name := tc.name + map[bool]string{false: "/local", true: "/remote-only"}[remote]
			t.Run(name, func(t *testing.T) {
				tc := tc
				s, key, host, reader := computerUseTestServer(t, true)
				tc.rec.ReplyID = s.conversation
				tc.rec.ComputerUseAccess = !remote
				if remote {
					tc.rec.ComputerUseRemoteAccess, tc.rec.ComputerUseRemoteProfile = true, "win-desk"
				}
				reader.Set(tc.rec)
				host.refusal = tc.refusal
				if tc.unbound {
					s.conversation = ""
				}
				if tc.refusal != "" && s.readOnlyAuthority() {
					t.Fatal("fixture must exercise the external-lead authority gap")
				}
				direct := func(args map[string]any) response {
					args["args"], args["session_key"] = []string{"--help"}, key
					return invokeCompanionTestToolRaw(t, s, computerUseTool, args)
				}
				for _, resp := range []response{
					direct(map[string]any{}),
					direct(map[string]any{"target": map[bool]string{false: "local", true: "remote"}[remote]}),
					runDo(t, s, key, `return ws.computer_use({args:["--help"]});`),
					runDo(t, s, key, `return ws.computer_use({target:"`+map[bool]string{false: "local", true: "remote"}[remote]+`", args:["--help"]});`),
				} {
					if resp.Error == nil && !responseIsError(resp) {
						t.Fatalf("admitted %+v", resp)
					}
					if tc.refusal != "" && !strings.Contains(doResponseText(resp), "read-only") {
						t.Fatalf("missing permission level: %+v", resp)
					}
				}
				if host.calls != 0 {
					t.Fatalf("spawned %d calls", host.calls)
				}
				if got, _ := reader.RecordByReplyID(tc.rec.ReplyID); got.ComputerUseAccess != !remote || got.ComputerUseRemoteAccess != remote {
					t.Fatal("refusal must preserve independent toggles")
				}
			})
		}
	}
}

func TestComputerUsePartialErrorAndImages(t *testing.T) {
	t.Parallel()
	s, _, host, _ := computerUseTestServer(t, true)
	host.result = wscomputeruse.Result{Text: "ok qinfo\nerr E_CANCELED\n[exit 1]", Images: []wscomputeruse.Image{{MIME: "image/png", Data: []byte("png")}}}
	host.err = errors.New("cancelled: Computer Use access was turned off")
	resp := s.handleComputerUse(context.Background(), json.RawMessage("1"), map[string]any{"args": []any{"local", "qinfo"}}, false)
	raw, _ := json.Marshal(resp.Result)
	if !responseIsError(resp) || !strings.Contains(string(raw), "ok qinfo") || !strings.Contains(string(raw), "turned off") || !strings.Contains(string(raw), `"type":"image"`) {
		t.Fatal(string(raw))
	}
}

func TestComputerUseTrustedSnapshotAndCatalog(t *testing.T) {
	t.Parallel()
	var hello wsdashboard.ProxyHello
	if err := json.Unmarshal([]byte(`{"computer_use_access":true}`), &hello); err != nil {
		t.Fatal(err)
	}
	if hello.ComputerUseAccess {
		t.Fatal("wire hello forged snapshot")
	}
	s, key, _, _ := computerUseTestServer(t, true)
	if !s.isDirectTool(s.connectionDescriptor(), computerUseTool) {
		t.Fatal("direct projection missing")
	}
	if !isLeadOnlyTool(computerUseTool) {
		t.Fatal("tool must reject scoped child keys")
	}
	for _, scope := range []toolRole{roleLeaf, roleDelegate} {
		child, err := s.sessions.mint(s.root, scope, key)
		if err != nil {
			t.Fatal(err)
		}
		resp := invokeCompanionTestToolRaw(t, s, computerUseTool, map[string]any{"args": []string{"--help"}, "session_key": child})
		if resp.Error == nil && !responseIsError(resp) {
			t.Fatal("child key admitted")
		}
	}
	for _, name := range []string{wsconfigComputerUsePath, wsconfigComputerUseMirror} {
		entry, ok := resolveConfigEntryForKey(name)
		if !ok || !entry.GlobalOnly() {
			t.Fatalf("missing global key %s", name)
		}
	}
}

const wsconfigComputerUsePath = "computer_use.gotto_hando_path"
const wsconfigComputerUseMirror = "computer_use.gotto_hando_mirror_url"

type realComputerUseHost struct {
	mgr                     *wscomputeruse.Manager
	bin, work, state, cache string
}

func (h *realComputerUseHost) ComputerUseAccessRefusal(string) string { return "" }
func (h *realComputerUseHost) RunComputerUseTarget(ctx context.Context, conv, _, _ string, args []string, codeMode bool) (wscomputeruse.Result, error) {
	return h.mgr.Run(ctx, wscomputeruse.Request{
		ConversationID: conv,
		Args:           args,
		CodeMode:       codeMode,
		BinaryPath:     h.bin,
		WorkDir:        h.work,
		StateRoot:      h.state,
		CacheRoot:      h.cache,
	})
}

func buildFakeGottoHando(t *testing.T, argsLog string) string {
	t.Helper()
	dir := t.TempDir()
	src := `package main
import (
	"fmt"
	"os"
	"strings"
)
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("gotto-hando 0.2.1")
		return
	}
	if logPath := os.Getenv("FAKE_HANDO_ARGS"); logPath != "" {
		_ = os.WriteFile(logPath, []byte(strings.Join(os.Args[1:], "\n")), 0o600)
	}
	fmt.Println("qinfo ok")
}
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fakehando\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "gotto-hando")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake gotto-hando: %v\n%s", err, out)
	}
	t.Setenv("FAKE_HANDO_ARGS", argsLog)
	return bin
}

func TestDoComputerUseClampsDefaultTimeoutAndRefusesLowBudget(t *testing.T) {
	argsLog := filepath.Join(t.TempDir(), "args.txt")
	bin := buildFakeGottoHando(t, argsLog)
	stateRoot, cacheRoot := t.TempDir(), t.TempDir()

	t.Run("default-soft-deadline-clamps-300s", func(t *testing.T) {
		s, key, _, reader := computerUseTestServer(t, true)
		reader.Set(wsagent.Record{ReplyID: s.conversation, Lead: true, Backend: wsagent.BackendClaude, ComputerUseAccess: true})
		s.computerUse = &realComputerUseHost{mgr: wscomputeruse.NewManager(), bin: bin, work: s.root, state: stateRoot, cache: cacheRoot}

		resp := runDo(t, s, key, `return ws.computer_use({args:["local", "qinfo"]});`)
		if resp.Error != nil || responseIsError(resp) {
			t.Fatalf("unexpected error: %+v", resp)
		}
		text := doResponseText(resp)
		if !strings.Contains(text, "timeout clamped to") || !strings.Contains(text, "remaining ws/do budget") {
			t.Fatalf("expected budget clamp notice, got: %s", text)
		}
		rawArgs, err := os.ReadFile(argsLog)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
		var timeoutVal string
		for i := 0; i+1 < len(lines); i++ {
			if lines[i] == "--timeout" {
				timeoutVal = lines[i+1]
			}
		}
		if timeoutVal == "" {
			t.Fatalf("missing --timeout in spawned args: %v", lines)
		}
		d, err := time.ParseDuration(timeoutVal)
		if err != nil || d <= 0 || d > 95*time.Second {
			t.Fatalf("expected clamped timeout <= 95s, got %q (%v)", timeoutVal, err)
		}
	})

	t.Run("low-budget-refuses-before-spawning", func(t *testing.T) {
		_ = os.Remove(argsLog)
		s, key, _, reader := computerUseTestServer(t, true)
		reader.Set(wsagent.Record{ReplyID: s.conversation, Lead: true, Backend: wsagent.BackendClaude, ComputerUseAccess: true})
		s.computerUse = &realComputerUseHost{mgr: wscomputeruse.NewManager(), bin: bin, work: s.root, state: stateRoot, cache: cacheRoot}
		s.doLimits = wsdo.Limits{SoftDeadline: 19 * time.Second}

		resp := runDo(t, s, key, `return ws.computer_use({args:["local", "qinfo"]});`)
		if resp.Error == nil && !responseIsError(resp) {
			t.Fatalf("expected refusal when remaining ws/do budget < 5s after 15s reserve, got: %+v", resp)
		}
		if !strings.Contains(doResponseText(resp), "below 5s after 15s cleanup reserve") {
			t.Fatalf("unexpected refusal text: %s", doResponseText(resp))
		}
		if _, err := os.Stat(argsLog); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected binary not to spawn on budget refusal, stat err=%v", err)
		}
	})
}
