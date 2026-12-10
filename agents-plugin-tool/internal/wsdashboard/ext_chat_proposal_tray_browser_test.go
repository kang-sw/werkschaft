//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wschat/mockadapter"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const proposalTrayPlugin = "proposal-mock"

type proposalTrayCall struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Every outbound RPC uses the real transport. Recording at this seam includes
// retries even when the mock adapter would deduplicate their external effects.
type proposalTrayRuntime struct {
	d         *Daemon
	transport *wsext.Transport
	snapshot  wsext.PluginSnapshot
	mu        sync.Mutex
	calls     []proposalTrayCall
}

func (f *proposalTrayRuntime) Snapshot(id string) (wsext.PluginSnapshot, bool) {
	return f.snapshot, id == proposalTrayPlugin
}

func (f *proposalTrayRuntime) Call(ctx context.Context, id, method string, params, out any) error {
	if id != proposalTrayPlugin {
		return fmt.Errorf("unexpected plugin %q", id)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, proposalTrayCall{Method: method, Params: raw})
	f.mu.Unlock()
	return f.transport.Call(ctx, method, params, out)
}

func (f *proposalTrayRuntime) SyncNow(ctx context.Context, id, conv string, workspace ...string) error {
	return f.Call(ctx, id, wsext.MethodSyncNow, wsext.SyncNowParams{WorkspaceID: workspace[0], ConversationExtID: conv}, nil)
}

func (f *proposalTrayRuntime) HistoryFetch(ctx context.Context, id string, params wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
	var result wsext.HistoryFetchResult
	err := f.Call(ctx, id, wsext.MethodHistoryFetch, params, &result)
	return result, err
}

func (f *proposalTrayRuntime) BlobFetch(ctx context.Context, id, ref, purpose string) (wsext.BlobFetchResult, error) {
	var result wsext.BlobFetchResult
	err := f.Call(ctx, id, "blob/fetch", map[string]any{"ext_ref": ref, "purpose": purpose}, &result)
	return result, err
}

func (f *proposalTrayRuntime) recorded() []proposalTrayCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proposalTrayCall{}, f.calls...)
}

// The mock's reverse RPCs commit to the daemon's held stores and projector;
// the browser consumes their actual HTTP/SSE results, including lazy blobs.
func (f *proposalTrayRuntime) hostRequest(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case "cache/upsert":
		var params wsext.CacheUpsertParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return f.d.extCache.Upsert(ctx, proposalTrayPlugin, params)
	case "blob/prepare":
		var params wsext.BlobPrepareParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return f.d.extBlobs.Prepare(proposalTrayPlugin, params, 0)
	case "blob/commit":
		var params wsext.BlobCommitParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return f.d.extBlobs.Commit(ctx, proposalTrayPlugin, params)
	case "blob/abort":
		var params wsext.BlobAbortParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return struct{}{}, f.d.extBlobs.Abort(proposalTrayPlugin, params)
	default:
		return nil, &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "unexpected mock host method: " + method}
	}
}

func TestExtChatProposalTrayBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("live daemon, mock adapter and Chromium")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	page := startPageFixture(t, withTracker(extChatBrowserTracker{newFakeTracker()}), func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = extensionSettingsBackend(t)
	})
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 4*time.Minute))
	t.Cleanup(cancel)
	host, adapter := net.Pipe()
	runtime := &proposalTrayRuntime{d: page.d}
	runtime.transport = wsext.NewTransport(host, host, wsext.TransportOptions{HandleRequest: runtime.hostRequest})
	done := make(chan struct{})
	var adapterErr error
	go func() {
		defer close(done)
		adapterErr = mockadapter.Run(ctx, adapter, adapter, mockadapter.Options{Scenario: "lv3-full-org", Seed: 42})
	}()
	t.Cleanup(func() {
		cancel()
		_ = runtime.transport.Close()
		_ = host.Close()
		_ = adapter.Close()
		wstestutil.WaitSignal(t, "mock adapter exits", done)
		wstestutil.WaitSignal(t, "mock transport reader exits", runtime.transport.Done())
		if adapterErr != nil && !errors.Is(adapterErr, context.Canceled) && !errors.Is(adapterErr, net.ErrClosed) && !errors.Is(adapterErr, io.ErrClosedPipe) {
			t.Errorf("mock adapter: %v", adapterErr)
		}
	})
	var initialized wsext.InitializeResult
	if err := runtime.Call(ctx, proposalTrayPlugin, "ext/initialize", map[string]any{"protocol": wsext.ProtocolV1}, &initialized); err != nil {
		t.Fatal(err)
	}
	runtime.snapshot = wsext.PluginSnapshot{PluginID: proposalTrayPlugin, Enabled: true, Running: true, Status: "ready", AuthState: initialized.AuthState, Capabilities: initialized.Capabilities, Limits: initialized.Limits}
	// Setup finishes before any browser request can see the replacement service.
	page.d.extChat = wschat.NewService(page.d.extCache, runtime, page.d.extBlobs, wschat.Options{Publish: page.d.extChatEvents.publish})
	page.d.rememberExtChatPlugin(proposalTrayPlugin, "Mock Chat")
	if err := runtime.SyncNow(ctx, proposalTrayPlugin, mockadapter.ConversationID, mockadapter.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	target := wschat.ConversationTarget{WorkspaceID: mockadapter.WorkspaceID, ConversationExtID: mockadapter.ConversationID}
	allowed := true
	if err := page.d.extChat.UpdatePrefs(ctx, proposalTrayPlugin, target, wschat.PrefsPatch{AgentReadOptIn: &allowed, AllowApprovalMode: &allowed}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.d.extChat.CreateDrawer(ctx, wschat.Drawer{PluginID: proposalTrayPlugin, Domain: "chat", WorkspaceExtID: mockadapter.WorkspaceID, Label: "Proposal Messenger", Accent: "blue"}); err != nil {
		t.Fatal(err)
	}
	proposals := map[string]wschat.Proposal{}
	for _, seed := range []struct {
		name, kind, mode, payload, status string
	}{
		{"message", "message", "approval", `{"text_md":"Owner approved mock message"}`, "awaiting_owner_approval"},
		{"reaction", "reaction", "draft", `{"ext_msg_id":"` + mockadapter.MessageID + `","emoji":"👍","action":"add"}`, "draft_saved"},
		{"dismiss", "message", "draft", `{"text_md":"Dismiss this mock draft"}`, "draft_saved"},
	} {
		proposal, err := page.d.extChat.CreateProposal(ctx, wschat.CreateProposalInput{
			PluginID: proposalTrayPlugin, WorkspaceID: target.WorkspaceID, ConversationExtID: target.ConversationExtID,
			Kind: seed.kind, Mode: seed.mode, Payload: json.RawMessage(seed.payload), RequireAgentReadOptIn: true,
			ProposerSessionKey: "lead-reply-id", ProposerLabel: "Lead Session",
		})
		if err != nil {
			t.Fatal(err)
		}
		if proposal.Status != seed.status || proposal.ProposerSessionKey != "lead-reply-id" || proposal.ProposerLabel != "Lead Session" {
			t.Fatalf("seeded %s proposal: %+v", seed.name, proposal)
		}
		proposals[seed.name] = proposal
	}
	for _, call := range runtime.recorded() {
		if call.Method == wschat.MethodMsgSend || call.Method == wschat.MethodMsgReact {
			t.Fatalf("proposal creation dispatched %s before owner approval", call.Method)
		}
	}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/stats" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"calls": runtime.recorded()})
	}))
	defer control.Close()
	cookie, err := page.d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := json.Marshal(map[string]any{"plugin": proposalTrayPlugin, "workspace": target.WorkspaceID, "conversation": target.ConversationExtID, "message_id": mockadapter.MessageID, "proposals": proposals})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "node", "testdata/ext-chat-proposal-tray.browser.cjs", page.base, cookie, control.URL, string(fixture)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium proposal tray: %v", err)
	}
	var sends, reactions []proposalTrayCall
	for _, call := range runtime.recorded() {
		switch call.Method {
		case wschat.MethodMsgSend:
			sends = append(sends, call)
		case wschat.MethodMsgReact:
			reactions = append(reactions, call)
		}
	}
	if len(sends) != 1 || len(reactions) != 1 {
		t.Fatalf("owner actions dispatched sends=%d reactions=%d; calls=%+v", len(sends), len(reactions), runtime.recorded())
	}
	var send wschat.SendParams
	if err := json.Unmarshal(sends[0].Params, &send); err != nil {
		t.Fatal(err)
	}
	if send.ConversationTarget != target || send.TextMD != "Owner approved mock message" {
		t.Fatalf("approved send: %+v", send)
	}
	var reaction wschat.ReactParams
	if err := json.Unmarshal(reactions[0].Params, &reaction); err != nil {
		t.Fatal(err)
	}
	if reaction.ConversationTarget != target || reaction.ExtMsgID != mockadapter.MessageID || reaction.Emoji != "👍" || reaction.Action != "add" {
		t.Fatalf("approved reaction: %+v", reaction)
	}
	for name, seeded := range proposals {
		proposal, err := page.d.extChat.Proposal(ctx, seeded.ProposalID)
		if err != nil {
			t.Fatal(err)
		}
		want := "sent"
		if name == "dismiss" {
			want = "dismissed"
		}
		if proposal.Status != want || proposal.ProposerSessionKey != "lead-reply-id" || proposal.ProposerLabel != "Lead Session" {
			t.Fatalf("resolved %s proposal: %+v", name, proposal)
		}
	}
	prefs, err := page.d.extChat.Prefs(ctx, proposalTrayPlugin, target)
	if err != nil || !prefs.AgentReadOptIn || !prefs.AllowApprovalMode {
		t.Fatalf("proposal actions changed host opt-in/approval prefs: %+v, %v", prefs, err)
	}
}
