package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	if !strings.Contains(rec.CompanionSystemPrompt, `ws/convention.read(name: "ws-companion-anim-clip")`) || !strings.Contains(rec.CompanionSystemPrompt, "expose:false") || !strings.Contains(rec.CompanionSystemPrompt, "ws/do") || !strings.Contains(rec.CompanionSystemPrompt, "studio.file_delete must be called directly") {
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
	if err != nil || replacement.ReplyID != s.ReplyID {
		t.Fatalf("crash repair %+v %v", replacement, err)
	}
	if !f.agents.IsConversationOpen(s.ReplyID) {
		t.Fatal("repaired session closed")
	}
}

func TestCompanionStudioRuntimeUnsupportedHarness(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	for _, backend := range []string{wsagent.BackendPiRPC} {
		f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) {
			return companionLaunchSpec{Backend: backend}, true
		}
		if _, err := f.rt.StudioSession("pack", t.TempDir()); err == nil || !strings.Contains(err.Error(), "claude, agy, codex, or werk") {
			t.Fatalf("unsupported %s launch: %v", backend, err)
		}
	}
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendAgy, wsagent.BackendCodex, wsagent.BackendWerk} {
		f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) {
			return companionLaunchSpec{Backend: backend, Model: "synthetic-model"}, true
		}
		s, err := f.rt.StudioSession("pack", t.TempDir())
		if err != nil {
			t.Fatalf("supported %s launch failed: %v", backend, err)
		}
		if _, err := f.agents.CloseConversation(s.ReplyID); err != nil {
			t.Fatalf("close %s studio session: %v", backend, err)
		}
	}
	f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) { return companionLaunchSpec{}, false }
	if _, err := f.rt.StudioSession("pack", t.TempDir()); err == nil || !strings.Contains(err.Error(), "claude, agy, codex, or werk") {
		t.Fatalf("no harness: %v", err)
	}
	if sessions := f.agents.CompanionSessions(mcp.CompanionRoleRigStudio); len(sessions) != 0 {
		t.Fatalf("refused launch left sessions: %+v", sessions)
	}
	for _, want := range []string{"fs.read", "fs.list", "fs.grep", "fs.edit", "fs.write"} {
		if !strings.Contains(companionStudioPrompt, want) {
			t.Fatalf("companionStudioPrompt missing %s", want)
		}
	}
}

func TestCompanionStudioRuntimeClosedMarkersConsumed(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	root := t.TempDir()
	s, err := f.rt.StudioSession("pack", root)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		f.rt.OnCompanionClose(mcp.CompanionRoleRigStudio, s.ReplyID, s.SessionKey, "crash")
		next, err := f.rt.StudioSession("pack", root)
		if err != nil || next.ReplyID != s.ReplyID {
			t.Fatalf("replacement %d: %+v %v", i, next, err)
		}
		f.rt.mu.Lock()
		pending := len(f.rt.studioClosed)
		f.rt.mu.Unlock()
		if pending != 0 {
			t.Fatalf("replacement retained %d consumed closure markers", pending)
		}
		s = next
	}
	// An explicit close is absent from CompanionSessions on the next POST,
	// so its callback must release the marker immediately.
	f.rt.OnCompanionClose(mcp.CompanionRoleRigStudio, s.ReplyID, s.SessionKey, "crash")
	if _, err := f.agents.CloseConversation(s.ReplyID); err != nil {
		t.Fatal(err)
	}
	f.rt.mu.Lock()
	defer f.rt.mu.Unlock()
	if len(f.rt.studioClosed) != 0 {
		t.Fatalf("explicit close retained markers: %v", f.rt.studioClosed)
	}
}

func TestCompanionStudioWriteAndTurnHooksCoalesceDrain(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	rt := newCompanionRuntime("", "", nil, nil, io.Discard)
	entered := make(chan struct{})
	release := make(chan struct{})
	closeRelease := sync.OnceFunc(func() { close(release) })
	t.Cleanup(rt.Close)
	t.Cleanup(closeRelease)
	var calls, finished atomic.Int32
	rt.studioNotify = func(string) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		finished.Add(1)
		return nil
	}
	rt.OnCompanionActivity(mcp.CompanionRoleRigStudio, "studio", "key")
	if calls.Load() != 0 {
		t.Fatal("live activity scanned files")
	}
	rt.OnCompanionFilesWritten(mcp.CompanionRoleRigStudio, "studio", "key")
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("async scan did not start")
	}
	for i := 0; i < 100; i++ {
		rt.OnCompanionFilesWritten(mcp.CompanionRoleRigStudio, "studio", "key")
	}
	rt.OnCompanionTurnEnd(mcp.CompanionRoleRigStudio, "studio", "key", "idle", "")
	closed := make(chan struct{})
	var finishedAtClose int32
	go func() { rt.Close(); finishedAtClose = finished.Load(); close(closed) }()
	// Close marks the runtime closed before it drains. Seeing that mark while
	// the first scan is provably parked on release puts Close at its drain
	// boundary, so an early return here is a real failure to wait.
	wstestutil.Wait(t, "Close to reach its drain", func() (bool, string) {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return rt.closedRuntime, "runtime not marked closed"
	})
	select {
	case <-closed:
		t.Fatal("Close returned while a scan was parked")
	default:
	}
	closeRelease()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("Close failed to drain")
	}
	if finishedAtClose != 2 {
		t.Fatalf("Close returned after %d of 2 scans finished", finishedAtClose)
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

func TestCompanionStudioPromptNavigation(t *testing.T) {
	if regexp.MustCompile(`\b26[0-9]{4}-[a-z]|\b[0-9a-f]{7,40}\b`).MatchString(companionStudioPrompt) {
		t.Fatal("repository ticket or commit leaked into prompt")
	}
	for _, action := range []string{"clip.focus", "bone.select", "tab.open", "sm.focus", "export.open"} {
		if !strings.Contains(companionStudioPrompt, `<ws:act name="studio.`+action+`">`) {
			t.Errorf("missing directive %s", action)
		}
	}
	for _, id := range []string{
		"lead_thinking", "lead_tool", "lead_replying", "lead_idle", "approval", "error", "turn_done",
		"subagent_spawn", "subagent_return", "unread_mail", "other_done", "scroll", "hover", "window_mode",
		"morning", "afternoon", "evening", "night",
		"voice_on", "voice_transcribing", "voice_off", "typing_on", "typing_off",
		"brain_working", "brain_waiting_subagent", "brain_bg_job", "brain_idle",
		"alert_fired", "alert_dismissed", "alarm_state", "messenger_open", "messenger_close", "messenger_read",
		"route_change", "focus_change", "session_compacted", "session_streaming", "mail_sent", "daemon_reloaded",
		"message_send", "brain_state", "session_switch", "clip_mark",
	} {
		if !strings.Contains(companionStudioPrompt, id) {
			t.Errorf("missing canonical preset %s", id)
		}
	}
	for _, leak := range []string{"ai-docs/", "agents-plugin-tool/", "agents-plugin-wsflow/", "261203-", "ask.open", "session.replying"} {
		if strings.Contains(companionStudioPrompt, leak) {
			t.Errorf("shipped prompt leak: %s", leak)
		}
	}
	for _, want := range []string{
		"ws/studio.inspect", "ws/studio.materialize", "clip_key", "state_machine: true",
		"inherited_clips_v2", "state_machine_source", "reference.js", "ws/studio.preview", "ws/studio.capture",
	} {
		if !strings.Contains(companionStudioPrompt, want) {
			t.Errorf("sparse materialize workflow missing %q", want)
		}
	}
}

func TestCompanionStudioRefreshPreservesSelectedHarnessAndHistory(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	root := t.TempDir()
	// Simulate a persisted switched Studio: refresh must use its backend rather
	// than pickLaunchSpec's default.
	st, err := f.agents.CreateLead(wsagent.BackendCodex, root, wsagent.LeadOptions{CompanionRole: mcp.CompanionRoleRigStudio})
	if err != nil {
		t.Fatal(err)
	}
	companionStartProcess(t, f, st.ID)
	brainChat(t, f, st.ID, "keep studio history", 2)
	before := brainRecords(t, f, st.ID)
	f.rt.OnCompanionClose(mcp.CompanionRoleRigStudio, st.ID, "", "crash")
	session, err := f.rt.StudioSession("pack", root)
	if err != nil || session.ReplyID != st.ID {
		t.Fatalf("refresh: %+v %v", session, err)
	}
	rec, _ := f.agents.CompanionRecord(st.ID)
	mode, _ := f.agents.RigStudioPermissionMode(wsagent.BackendCodex)
	if rec.Backend != wsagent.BackendCodex || rec.PermissionMode != mode {
		t.Fatalf("refresh record: %+v", rec)
	}
	assertCompanionHistoryRetained(t, before, brainRecords(t, f, st.ID))
}
