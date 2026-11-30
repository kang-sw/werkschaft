package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestMemoToolsVisibilityApprovalAndCRUD(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()

	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:  filepath.Join(t.TempDir(), "dashboard"),
		Port: 0,
		LAN:  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()

	s := NewServerWithOptions(ServerOptions{
		Root:      root,
		Version:   "test",
		Companion: daemon,
	})
	defer s.Close()
	s.descriptor = connectionDescriptor{callFallback: true}

	dcHost := &fakeDaemonControlHost{confirmResp: wsdashboard.DaemonConfirmResult{Approved: false, Code: "denied", Reason: "denied"}}
	s.daemonControl = dcHost

	leadKey := mintCompanionTestKey(t, s, root, "")
	leadEntry, _ := s.lookupSession(leadKey)
	bodyKey := mintCompanionTestKey(t, s, root, CompanionRoleBody)
	bodyEntry, _ := s.lookupSession(bodyKey)
	workKey := mintCompanionTestKey(t, s, root, CompanionRoleWork)
	workEntry, _ := s.lookupSession(workKey)
	delegateKey, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	delegateEntry, _ := s.lookupSession(delegateKey)

	memoNames := []string{memoListTool, memoAddTool, memoEditTool, memoDeleteTool}

	// 1. Visibility & access control: exposed ONLY to companion-work (Brain).
	workDisc := discoveryToolNames(s.callDiscoveryTools(workKey, workEntry, true))
	leadDisc := discoveryToolNames(s.callDiscoveryTools(leadKey, leadEntry, true))
	bodyDisc := discoveryToolNames(s.callDiscoveryTools(bodyKey, bodyEntry, true))
	delegateDisc := discoveryToolNames(s.callDiscoveryTools(delegateKey, delegateEntry, true))

	// Check raw tools/list via filteredToolsFor with an unmarked hosted entry.
	var unmarkedListed bool
	for _, def := range s.filteredToolsFor(leadEntry, true) {
		if name, _ := def["name"].(string); isCompanionMemoTool(name) {
			unmarkedListed = true
		}
	}
	if unmarkedListed {
		t.Fatal("unmarked lead tools/list exposed memo.*")
	}
	var workListed int
	for _, def := range s.filteredToolsFor(workEntry, true) {
		if name, _ := def["name"].(string); isCompanionMemoTool(name) {
			workListed++
		}
	}
	if workListed != len(memoNames) {
		t.Fatalf("companion-work tools/list exposed %d memo.* tools, want %d", workListed, len(memoNames))
	}

	for _, name := range memoNames {
		if !workDisc[name] {
			t.Fatalf("companion-work discovery missing %q", name)
		}
		if !companionWorkAllowsWithoutApproval(name, nil) {
			t.Fatalf("companionWorkAllowsWithoutApproval(%q) = false, want true", name)
		}
		if !isLeadOnlyTool(name) {
			t.Fatalf("isLeadOnlyTool(%q) = false, want true", name)
		}
		if !noAgentHiddenTool(name) {
			t.Fatalf("noAgentHiddenTool(%q) = false, want true", name)
		}
		if leadDisc[name] || bodyDisc[name] || delegateDisc[name] {
			t.Fatalf("memo tool %q leaked (lead=%v body=%v delegate=%v)", name, leadDisc[name], bodyDisc[name], delegateDisc[name])
		}
		for label, key := range map[string]string{
			"lead":     leadKey,
			"body":     bodyKey,
			"delegate": delegateKey,
			"keyless":  "",
		} {
			args := map[string]any{}
			if key != "" {
				args["session_key"] = key
			}
			if resp := invokeCompanionTestToolRaw(t, s, name, args); resp.Error == nil {
				t.Fatalf("%s reached %q: %+v", label, name, resp)
			}
		}
	}

	// 2. End-to-end CRUD on companion-work (with 0 approval confirmations triggered).
	beforeConfirm := dcHost.confirmCalls
	if txt, isErr := invokeCompanionTestTool(t, s, memoListTool, map[string]any{"session_key": workKey}); isErr || !strings.Contains(txt, "memos: 0") {
		t.Fatalf("initial memo.list = (%q, isErr=%v)", txt, isErr)
	}
	if txt, isErr := invokeCompanionTestTool(t, s, memoAddTool, map[string]any{"session_key": workKey, "text": "Buy coffee beans"}); isErr || !strings.Contains(txt, "added memo") {
		t.Fatalf("memo.add = (%q, isErr=%v)", txt, isErr)
	}
	memos := daemon.GlobalMemos()
	if len(memos) != 1 || memos[0].Text != "Buy coffee beans" {
		t.Fatalf("daemon.GlobalMemos = %+v", memos)
	}
	memoID := memos[0].ID

	if txt, isErr := invokeCompanionTestTool(t, s, memoEditTool, map[string]any{"session_key": workKey, "id": memoID, "text": "Buy decaf coffee", "format": "json"}); isErr || !strings.Contains(txt, `"Buy decaf coffee"`) {
		t.Fatalf("memo.edit json = (%q, isErr=%v)", txt, isErr)
	}
	if txt, isErr := invokeCompanionTestTool(t, s, memoListTool, map[string]any{"session_key": workKey}); isErr || !strings.Contains(txt, "Buy decaf coffee") {
		t.Fatalf("memo.list after edit = (%q, isErr=%v)", txt, isErr)
	}
	if txt, isErr := invokeCompanionTestTool(t, s, memoDeleteTool, map[string]any{"session_key": workKey, "id": memoID}); isErr || !strings.Contains(txt, "deleted memo "+memoID) {
		t.Fatalf("memo.delete = (%q, isErr=%v)", txt, isErr)
	}
	if got := daemon.GlobalMemoCount(); got != 0 {
		t.Fatalf("GlobalMemoCount after delete = %d, want 0", got)
	}
	if dcHost.confirmCalls != beforeConfirm {
		t.Fatalf("memo.* tools unexpectedly triggered confirmation (%d -> %d)", beforeConfirm, dcHost.confirmCalls)
	}

	// Validation error returns clean tool error.
	if _, isErr := invokeCompanionTestTool(t, s, memoAddTool, map[string]any{"session_key": workKey, "text": "   "}); !isErr {
		t.Fatal("blank memo.add should return tool error")
	}
	if _, isErr := invokeCompanionTestTool(t, s, memoEditTool, map[string]any{"session_key": workKey, "id": "missing", "text": "x"}); !isErr {
		t.Fatal("missing memo.edit should return tool error")
	}
}
