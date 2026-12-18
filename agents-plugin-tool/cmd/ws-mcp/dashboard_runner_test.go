package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func startDaemonRunnerForTest(t *testing.T, dir string, hooks companionRunnerHooks, holders *wsholder.Manager, boards *mcp.WhiteboardStores) *wsagent.Runner {
	t.Helper()
	runner := newAgentRunnerWithHooks(dir, io.Discard, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, hooks, wsagent.ManagerHost{Manager: holders}, boards, nil, nil, nil, nil, nil)
	runner.Start(nil)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := runner.WaitStartupLoaded(ctx); err != nil {
		runner.Close()
		t.Fatal(err)
	}
	return runner
}

func TestRailClosePreviewCachedSessionLabelProductionWiring(t *testing.T) {
	for _, key := range []string{"HOME", "USERPROFILE", "WS_CACHE_HOME", "WS_CONFIG_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Port: 0, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)

	readers := &daemonReaders{}
	hooks := readers.runnerHooks(nil, companionRunnerHooks{})
	if hooks.cachedSessionLabel == nil {
		t.Fatal("runner hooks lost cached session label callback")
	}
	if got := hooks.cachedSessionLabel("lead"); got != "" {
		t.Fatalf("unbound cached label = %q, want empty", got)
	}
	readers.live.Store(daemon)

	dir := t.TempDir()
	boards := mcp.NewWhiteboardStores(dir, nil)
	t.Cleanup(func() { _ = boards.Close() })
	holders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	t.Cleanup(holders.Close)

	runner := startDaemonRunnerForTest(t, dir, hooks, holders, boards)
	t.Cleanup(runner.Close)
	runner.SetLeadLabelInitializer(daemon.InitializeLeadLabel, nil)
	root, err := runner.CreateLead(wsagent.BackendClaude, t.TempDir(), wsagent.LeadOptions{Label: "record-root"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := daemon.InitializeLeadLabel(root.ID, "cached-root", map[string]struct{}{}); err != nil {
		t.Fatal(err)
	}
	if got := hooks.cachedSessionLabel(root.ID); got != "cached-root" {
		t.Fatalf("production hook cached label = %q, want cached-root", got)
	}
	if got := railClosePreviewLabel(t, runner, root.ID); got != "cached-root" {
		t.Fatalf("preview target label = %q, want daemon cached label over Record.Label", got)
	}

	legacyDir := t.TempDir()
	legacyBoards := mcp.NewWhiteboardStores(legacyDir, nil)
	t.Cleanup(func() { _ = legacyBoards.Close() })
	legacyHolders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	t.Cleanup(legacyHolders.Close)
	legacy := startDaemonRunnerForTest(t, legacyDir, companionRunnerHooks{}, legacyHolders, legacyBoards)
	t.Cleanup(legacy.Close)
	legacyLead, err := legacy.CreateLead(wsagent.BackendClaude, t.TempDir(), wsagent.LeadOptions{Label: "legacy-record"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := daemon.InitializeLeadLabel(legacyLead.ID, "legacy-cached", map[string]struct{}{}); err != nil {
		t.Fatal(err)
	}
	if got := railClosePreviewLabel(t, legacy, legacyLead.ID); got != "legacy-record" {
		t.Fatalf("legacy nil cached hook preview label = %q, want Record.Label fallback", got)
	}
}

func railClosePreviewLabel(t *testing.T, runner *wsagent.Runner, id string) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8123/agents/"+id+"/close-preview", bytes.NewReader([]byte("{}")))
	req = req.WithContext(ctx)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Host = "127.0.0.1:8123"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1:8123")
	rec := httptest.NewRecorder()
	runner.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("close-preview status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var preview struct {
		Complete bool `json:"complete"`
		Target   struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"target"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode close-preview: %v: %s", err, rec.Body.String())
	}
	if !preview.Complete || preview.Target.ID != id || preview.Target.Label == "" {
		t.Fatalf("preview = %+v, want complete target %s with label", preview, id)
	}
	return preview.Target.Label
}
