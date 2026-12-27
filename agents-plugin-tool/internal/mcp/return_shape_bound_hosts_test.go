package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func returnShapeBoundStudioHandlers(t *testing.T, samples *returnShapeSamples) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	base := NewServer(root, "test")
	t.Cleanup(base.Close)
	key := mintCompanionTestKey(t, base, root, CompanionRoleRigStudio)
	host := &fakeStudioHost{
		materializeFn: func(string, string, bool) (wsdashboard.CompanionStudioMaterializeResult, error) {
			return populatedReturnShapeValue(wsdashboard.CompanionStudioMaterializeResult{}).(wsdashboard.CompanionStudioMaterializeResult), nil
		},
		inspectFn: func(string) (wsdashboard.CompanionStudioInspect, error) {
			return populatedReturnShapeValue(wsdashboard.CompanionStudioInspect{}).(wsdashboard.CompanionStudioInspect), nil
		},
		previewFn: func(context.Context, string, wsdashboard.CompanionStudioPreviewCommand) (wsdashboard.CompanionStudioPreviewResult, error) {
			return populatedReturnShapeValue(wsdashboard.CompanionStudioPreviewResult{}).(wsdashboard.CompanionStudioPreviewResult), nil
		},
		captureResult: populatedReturnShapeValue(wsdashboard.CompanionStudioCaptureResult{}).(wsdashboard.CompanionStudioCaptureResult),
	}
	server := hostedStudioServer(t, root, key, wsagent.BackendClaude, host)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"studio.std_list", map[string]any{}},
		{"studio.unpack", map[string]any{"ref": "std:motion/nod", "target_key": "mine"}},
		{"studio.materialize", map[string]any{"clip_key": "nod"}},
		{"studio.inspect", map[string]any{}},
		{"studio.preview", map[string]any{"action": "seek", "time_sec": 1.5}},
		{"studio.capture", map[string]any{}},
	} {
		tc.args["format"] = "json"
		samples.response(tc.name, server.callStudio(context.Background(), json.RawMessage("1"), tc.name, tc.args))
	}
}

func returnShapeBoundCompanionHandlers(t *testing.T, samples *returnShapeSamples) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	host := &testCompanionHost{actFn: func(context.Context, string, wsdashboard.CompanionActRequest) (wsdashboard.CompanionActResult, error) {
		return populatedReturnShapeValue(wsdashboard.CompanionActResult{}).(wsdashboard.CompanionActResult), nil
	}}
	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	server.companion = host
	id := json.RawMessage("1")
	body := sessionEntry{root: root, companionRole: CompanionRoleBody}
	brain := sessionEntry{root: root, companionRole: CompanionRoleWork}
	for _, tc := range []struct {
		name   string
		caller sessionEntry
		args   map[string]any
	}{
		{"companion.act", body, map[string]any{"speech": "hello", "delay_ms": float64(1)}},
		{"companion.remember_soul", brain, map[string]any{"content": "Prefer short summaries", "tags": []any{"style"}}},
		{"companion.remember_episode", brain, map[string]any{"summary": "contract implemented", "tags": []any{"test"}}},
		{"companion.recall_memory", brain, map[string]any{"query": "summaries", "scope": "all"}},
		{"companion.phone_pickup", body, map[string]any{}},
		{"companion.phone_read", body, map[string]any{}},
		{"companion.phone_send", body, map[string]any{}},
		{"companion.phone_putdown", body, map[string]any{}},
		{"companion.delegate_work", body, map[string]any{}},
	} {
		tc.args["format"] = "json"
		samples.response(tc.name, server.handleCompanionTool(context.Background(), id, tc.name, tc.args, "contract-owner", tc.caller, true))
	}
	samples.response("delegation.report", server.handleDelegationReport(id, map[string]any{"format": "json"}, "contract-owner", brain, true))
}

func returnShapeBoundDaemonHandlers(t *testing.T, samples *returnShapeSamples) {
	server, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	rec, _ := f.records.RecordByReplyID(server.conversation)
	rec.DashboardControlAccess = true
	f.records.Set(rec)
	server.dashboardControlEffective = true
	host := newFakeGuideHost()
	host.resp = populatedReturnShapeValue(wsdashboard.DaemonCurlResponse{}).(wsdashboard.DaemonCurlResponse)
	host.domResp = populatedReturnShapeValue(wsdashboard.DaemonDOMSnapshot{}).(wsdashboard.DaemonDOMSnapshot)
	host.uiResp = populatedReturnShapeValue(wsdashboard.DaemonUIResponse{}).(wsdashboard.DaemonUIResponse)
	host.shotResp = populatedReturnShapeValue(wsdashboard.DaemonScreenshotResponse{}).(wsdashboard.DaemonScreenshotResponse)
	host.permResp = populatedReturnShapeValue(wsdashboard.DaemonPermissionResult{}).(wsdashboard.DaemonPermissionResult)
	host.highlightResp = populatedReturnShapeValue(wsdashboard.DaemonHighlightResponse{}).(wsdashboard.DaemonHighlightResponse)
	host.monitorResp = populatedReturnShapeValue(wsdashboard.DaemonMonitorStatus{}).(wsdashboard.DaemonMonitorStatus)
	server.daemonControl = host
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"daemon.curl", map[string]any{"method": "GET", "path": "/health"}},
		{"daemon.dom", map[string]any{}},
		{"daemon.ui", map[string]any{"action": "navigate", "path": "/"}},
		{"daemon.screenshot", map[string]any{}},
		{"daemon.request_permission", map[string]any{"scopes": []any{"daemon.ui:click_ref"}, "duration_minutes": float64(5), "reason": "contract fixture"}},
		{"daemon.highlight", map[string]any{"action": "show", "target": map[string]any{"selector": "#fixture"}}},
		{"daemon.monitor", map[string]any{"action": "start", "events": []any{"tab_switched"}}},
	} {
		tc.args["format"] = "json"
		samples.response(tc.name, server.handleDaemonTool(context.Background(), json.RawMessage("1"), tc.name, tc.args, false))
	}
	server.cardOpen = &fakeCardOpenHost{}
	samples.response(sessionOpenCardTool, server.handleSessionOpenCard(context.Background(), json.RawMessage("1"), openCardExplorerArgs))
}

func returnShapeBoundCurlHandlers(t *testing.T, samples *returnShapeSamples) {
	server, key, host, _ := curlTestServer(t, true)
	host.result = populatedReturnShapeValue(wsdashboard.CurlResponse{}).(wsdashboard.CurlResponse)
	host.jobs = []wsagent.CurlJobMetadata{populatedReturnShapeValue(wsagent.CurlJobMetadata{}).(wsagent.CurlJobMetadata)}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{curlTool, map[string]any{"url": "https://example.test/"}},
		{curlResultTool, map[string]any{"curl_job_id": "fixture"}},
		{curlListTool, map[string]any{}},
		{curlStopTool, map[string]any{"curl_job_id": "fixture"}},
	} {
		tc.args["session_key"] = key
		samples.response(tc.name, server.callTool(context.Background(), doRequest(json.RawMessage("1"), tc.name, tc.args, nil)))
	}
}

func returnShapeBoundConversationHandlers(t *testing.T, samples *returnShapeSamples) {
	host := &fakeConvHost{
		access:       map[string]bool{"lead-all": true},
		sessionsResp: populatedReturnShapeValue(wsdashboard.ConvSessionsResponse{}).(wsdashboard.ConvSessionsResponse),
		searchResp:   populatedReturnShapeValue(wsdashboard.ConvSearchResponse{}).(wsdashboard.ConvSearchResponse),
		historyResp:  populatedReturnShapeValue(wsdashboard.ConvHistoryResponse{}).(wsdashboard.ConvHistoryResponse),
		readResp:     populatedReturnShapeValue(wsdashboard.ConvReadResponse{}).(wsdashboard.ConvReadResponse),
		revealResp:   populatedReturnShapeValue(wsdashboard.ConvRevealResponse{}).(wsdashboard.ConvRevealResponse),
	}
	server := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: "lead-all", Conv: host, ConvHistoryAccess: true})
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"conv.sessions", map[string]any{}},
		{"conv.search", map[string]any{"query": "sample"}},
		{"conv.history", map[string]any{"session_id": "s1"}},
		{"conv.read", map[string]any{"session_id": "s1", "entry_id": "entry"}},
		{"conv.reveal", map[string]any{"session_id": "s1", "entry_id": "entry", "reason": "contract"}},
	} {
		tc.args["format"] = "json"
		samples.response(tc.name, server.handleConvTool(context.Background(), json.RawMessage("1"), tc.name, tc.args, nil))
	}
	workspace := t.TempDir()
	initGit(t, workspace)
	mustWrite(t, workspace, "seed.txt", "seed\n")
	runGit(t, workspace, "add", "seed.txt")
	runGit(t, workspace, "commit", "-m", "test: workspace")
	mustWrite(t, workspace, "ai-docs/tickets/todo/261206-feat-peek.md", "---\ntitle: Peek fixture\n---\n\nBody.\n")
	peekHost := &fakePeekHost{fakeConvHost: &fakeConvHost{},
		target: wsdashboard.ConvPeekTarget{SessionID: "target", Label: "Target", Workspace: workspace, Status: "active", HasBoard: true},
		board:  populatedReturnShapeValue(wsdashboard.ConvBoardResponse{}).(wsdashboard.ConvBoardResponse),
	}
	brain, key := companionPeekServer(t, peekHost, wsagent.Record{Lead: true, CompanionRole: CompanionRoleWork}, CompanionRoleWork)
	t.Cleanup(brain.Close)
	for _, name := range []string{"conv.board", "conv.workspace"} {
		got := samples.response(name, brain.handleConvTool(context.Background(), json.RawMessage("1"), name, map[string]any{"session_key": key, "session_id": "target", "format": "json"}, nil)).(map[string]any)
		if name == "conv.workspace" {
			if len(got["tickets"].([]any)) != 1 || len(got["commits"].([]any)) != 1 {
				t.Fatalf("workspace fixture must exercise tickets+commits: %#v", got)
			}
		}
	}
}
