package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type computerUseTestHost struct {
	refusal  string
	calls    int
	codeMode bool
	result   wscomputeruse.Result
	err      error
}

func (h *computerUseTestHost) ComputerUseAccessRefusal(string) string { return h.refusal }
func (h *computerUseTestHost) RunComputerUse(_ context.Context, _ string, _ []string, codeMode bool) (wscomputeruse.Result, error) {
	h.calls++
	h.codeMode = codeMode
	return h.result, h.err
}

func computerUseTestServer(t *testing.T, listed bool) (*Server, string, *computerUseTestHost, *testRecordReader) {
	t.Helper()
	s, key := doTestServer(t)
	host := &computerUseTestHost{result: wscomputeruse.Result{Text: "done\n[exit 0]"}}
	reader := newTestRecordReader(wsagent.Record{ReplyID: "lead-computer", Lead: true, Backend: wsagent.BackendClaude, ComputerUseAccess: listed})
	s.computerUse, s.computerUseListed = host, listed
	s.conversation, s.recordReader = "lead-computer", reader
	return s, key, host, reader
}

func TestComputerUseDiscoveryLiveGateDirectAndDo(t *testing.T) {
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
		t.Run(tc.name, func(t *testing.T) {
			s, key, host, reader := computerUseTestServer(t, true)
			tc.rec.ReplyID = s.conversation
			tc.rec.ComputerUseAccess = true
			reader.Set(tc.rec)
			host.refusal = tc.refusal
			if tc.unbound {
				s.conversation = ""
			}
			if tc.refusal != "" && s.readOnlyAuthority() {
				t.Fatal("fixture must exercise the external-lead authority gap")
			}
			for _, resp := range []response{invokeCompanionTestToolRaw(t, s, computerUseTool, map[string]any{"args": []string{"--help"}, "session_key": key}), runDo(t, s, key, `return ws.computer_use({args:["--help"]});`)} {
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
			if !tc.rec.ComputerUseAccess {
				t.Fatal("refusal must preserve independent toggle")
			}
		})
	}
}

func TestComputerUsePartialErrorAndImages(t *testing.T) {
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
