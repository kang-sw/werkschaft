package main

import (
	"io"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the daemon's real options without opening a listener or a harness.
func TestWhiteboardSidecarRunnerWiring(t *testing.T) {
	for _, key := range []string{"HOME", "USERPROFILE", "WS_CACHE_HOME", "WS_CONFIG_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	dir := t.TempDir()
	boards := mcp.NewWhiteboardStores(dir, nil)
	defer func() {
		if err := boards.Close(); err != nil {
			t.Error(err)
		}
	}()
	holders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	defer holders.Close()
	runner := newAgentRunner(dir, io.Discard, nil, nil, nil, wsagent.ManagerHost{Manager: holders}, boards, nil, nil)
	runner.Start(nil)
	defer runner.Close()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := runner.WaitStartupLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := runner.CreateLead(wsagent.BackendClaude, t.TempDir(), wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := runner.RecordByReplyID(st.ID)
	if !ok || rec.WSKey == "" || st.WhiteboardSidecar || st.Process {
		t.Fatal("expected fresh processless lead")
	}
	release, err := boards.ReserveWhiteboardSidecarChange(rec.WSKey)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := runner.SetWhiteboardSidecar(st.ID, true); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("runner bypassed shared admission: %v", err)
	}
	release()
	enabled, err := runner.SetWhiteboardSidecar(st.ID, true)
	if err != nil || !enabled.WhiteboardSidecar || enabled.Process {
		t.Fatalf("processless opt-in failed: %v", err)
	}
	render := withConversation(hostedRender(runner.BackendRegistrations()[rec.Backend], boards, runner), rec.WSKey)
	if render.Conversation != st.ID || render.Records != runner || render.Boards != boards {
		t.Fatal("hosted prompt detached from active runner and board")
	}
}
