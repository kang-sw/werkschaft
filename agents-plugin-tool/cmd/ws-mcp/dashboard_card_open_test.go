package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Closing a hosted lead through the daemon's own runner drops the card opens
// that wait for its page.
func TestCardOpenLeadClosedProductionWiring(t *testing.T) {
	for _, key := range []string{"HOME", "USERPROFILE", "WS_CACHE_HOME", "WS_CONFIG_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, wstestutil.CanonicalTempDir(t))
	}
	dir, project := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(project, "notes.md"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	boards := mcp.NewWhiteboardStores(dir, nil)
	t.Cleanup(func() { _ = boards.Close() })
	holders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	t.Cleanup(holders.Close)
	meetings := &meetingHost{}
	meetings.onCardOpenLeadClosed("unbound") // hooks run before the daemon is bound
	runner := newAgentRunnerWithHooks(dir, io.Discard, nil, nil, nil, nil, nil, nil, nil, nil, nil, meetings, companionRunnerHooks{}, wsagent.ManagerHost{Manager: holders}, boards, nil, nil, nil, nil, nil)
	t.Cleanup(runner.Close)
	log := &lockedBuffer{}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Log: log, Agents: runner, Sessions: mcp.NewDashboardSessionSource(nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)
	meetings.live.Store(daemon)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := runner.WaitStartupLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	lead, err := runner.CreateLead(wsagent.BackendClaude, project, wsagent.LeadOptions{Label: "card-open"})
	if err != nil {
		t.Fatal(err)
	}
	var res wsdashboard.CardOpenResult
	wstestutil.Wait(t, "the lead is indexed and its request queued", func() (bool, string) {
		var err error
		res, err = daemon.OpenSessionCard(context.Background(), wsdashboard.CardOpenRequest{ReplyID: lead.ID, Kind: wsdashboard.CardOpenPreview, Path: "notes.md"})
		if err != nil {
			return false, err.Error()
		}
		return true, ""
	})
	if res.Status != wsdashboard.CardOpenQueued || res.Path != "notes.md" {
		t.Fatalf("open = %+v, want notes.md queued", res)
	}
	if _, err := runner.CloseConversation(lead.ID); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "the closed lead's request is discarded", func() (bool, string) {
		got := log.String()
		return strings.Contains(got, "card open "+res.RequestID+" discarded: session closed"), got
	})
	if res, err := daemon.OpenSessionCard(context.Background(), wsdashboard.CardOpenRequest{ReplyID: lead.ID, Kind: wsdashboard.CardOpenPreview, Path: "notes.md"}); err == nil {
		t.Fatalf("a closed lead opened a card: %+v", res)
	}
}
