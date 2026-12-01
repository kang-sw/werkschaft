package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestCompanionStudioRuntimeLaunchReuseReattachCrash(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	gitRoot := t.TempDir()
	if out, err := exec.Command("git", "init", gitRoot).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	root := filepath.Join(gitRoot, "local-pack")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	var sessions [8]wsdashboard.CompanionStudioSession
	var errs [8]error
	var wg sync.WaitGroup
	for i := range sessions {
		wg.Add(1)
		go func(i int) { defer wg.Done(); sessions[i], errs[i] = f.rt.StudioSession("pack", root) }(i)
	}
	wg.Wait()
	for i, s := range sessions {
		if errs[i] != nil || s.ReplyID == "" || s.ReplyID != sessions[0].ReplyID {
			t.Fatalf("concurrent session %d: %+v %v", i, s, errs[i])
		}
	}
	s := sessions[0]
	rec, ok := f.agents.CompanionRecord(s.ReplyID)
	if !ok || rec.Root != root || rec.Cwd != "" || rec.CompanionRole != mcp.CompanionRoleRigStudio || rec.PermissionMode != "default" {
		t.Fatalf("incorrect plain pack record: %+v", rec)
	}
	if !strings.Contains(rec.CompanionSystemPrompt, `ws/convention.read(name: "ws-companion-anim-clip")`) || !strings.Contains(rec.CompanionSystemPrompt, "expose:false") {
		t.Fatal("authoring prompt contract")
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var restored wsagent.Record
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Root != root || restored.Cwd != "" || restored.CompanionRole != mcp.CompanionRoleRigStudio {
		t.Fatalf("T0 record round trip: %+v", restored)
	}
	reattached := newCompanionRuntime(f.dir, f.root, f.agents, func() *wsdashboard.Daemon { return f.daemon }, io.Discard)
	defer reattached.Close()
	again, err := reattached.StudioSession("pack", root)
	if err != nil || again.ReplyID != s.ReplyID {
		t.Fatalf("reattach %+v %v", again, err)
	}
	reattached.OnCompanionClose(mcp.CompanionRoleRigStudio, s.ReplyID, s.SessionKey, "crash")
	replacement, err := reattached.StudioSession("pack", root)
	if err != nil || replacement.ReplyID == s.ReplyID {
		t.Fatalf("crash replacement %+v %v", replacement, err)
	}
	if f.agents.IsConversationOpen(s.ReplyID) {
		t.Fatal("stale session left open")
	}
}

func TestCompanionStudioRuntimeUnsupportedHarness(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) {
		return companionLaunchSpec{Backend: wsagent.BackendPiRPC}, true
	}
	if _, err := f.rt.StudioSession("pack", t.TempDir()); err == nil || !strings.Contains(err.Error(), "claude, codex, or agy") {
		t.Fatalf("unsupported launch: %v", err)
	}
}

func TestCompanionStudioWriteAndTurnHooksCoalesceDrain(t *testing.T) {
	rt := newCompanionRuntime("", "", nil, nil, io.Discard)
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	rt.studioNotify = func(string) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return nil
	}
	rt.OnCompanionActivity(mcp.CompanionRoleRigStudio, "studio", "key")
	if calls.Load() != 0 {
		t.Fatal("live activity scanned files")
	}
	rt.OnCompanionFilesWritten(mcp.CompanionRoleRigStudio, "studio", "key")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("async scan did not start")
	}
	for i := 0; i < 100; i++ {
		rt.OnCompanionFilesWritten(mcp.CompanionRoleRigStudio, "studio", "key")
	}
	rt.OnCompanionTurnEnd(mcp.CompanionRoleRigStudio, "studio", "key", "idle", "")
	closed := make(chan struct{})
	go func() { rt.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("Close did not drain")
	default:
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close failed to drain")
	}
	if calls.Load() != 2 {
		t.Fatalf("burst ran %d scans", calls.Load())
	}
	rt.OnCompanionTurnEnd(mcp.CompanionRoleRigStudio, "studio", "key", "idle", "")
	if calls.Load() != 2 {
		t.Fatal("closed runtime accepted a scan")
	}
	if _, err := rt.StudioSession("pack", t.TempDir()); err == nil {
		t.Fatal("closed runtime launched")
	}
}
