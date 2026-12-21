package mcp

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wschat/mockadapter"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	extChatMockPlugin = "chat-mock-e2e"
	extChatMockLabel  = "Mock owner lead"
)

type extChatMockFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *wsext.RPCError `json:"error,omitempty"`
}

// extChatMockMailSlot is one in-flight mail_archive_stream staging file
// owned by the fixture runtime on behalf of the demo adapter.
type extChatMockMailSlot struct {
	path         string
	owner        wsmailarchive.Owner
	mime         string
	expectedSize *int64
	expectedSHA  string
}

// This runtime forwards real wire frames and commits reverse cache RPCs before
// acknowledging them. Calls records every method in both directions, including
// unexpected methods, so checking the complete sequence also forbids other writes.
type extChatMockRuntime struct {
	t        *testing.T
	cache    *wsext.CacheStore
	blobs    *wsext.BlobStore
	archive  *wsmailarchive.Store
	stageDir string
	slots    map[string]*extChatMockMailSlot
	conn     net.Conn
	enc      *json.Encoder
	dec      *json.Decoder
	mu       sync.Mutex
	next     int
	calls    []string
	snapshot wsext.PluginSnapshot
}

func (r *extChatMockRuntime) Snapshot(plugin string) (wsext.PluginSnapshot, bool) {
	return r.snapshot, plugin == extChatMockPlugin
}

func (r *extChatMockRuntime) Call(ctx context.Context, plugin, method string, in, out any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, method)
	if plugin != extChatMockPlugin {
		return fmt.Errorf("unexpected plugin %q", plugin)
	}
	if err := r.conn.SetDeadline(wstestutil.WaitDeadline(r.t)); err != nil {
		return err
	}
	r.next++
	id := r.next
	if err := r.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": in}); err != nil {
		return err
	}
	for {
		var f extChatMockFrame
		if err := r.dec.Decode(&f); err != nil {
			return err
		}
		if f.Method != "" {
			r.calls = append(r.calls, f.Method)
			result, rpcErr, handled := r.reverseRPC(ctx, plugin, f)
			if !handled {
				return fmt.Errorf("unexpected reverse RPC %q", f.Method)
			}
			reply := extChatMockFrame{JSONRPC: "2.0", ID: f.ID}
			if rpcErr != nil {
				reply.Error = rpcErr
			} else if raw, marshalErr := json.Marshal(result); marshalErr != nil {
				return marshalErr
			} else {
				reply.Result = raw
			}
			if err := r.enc.Encode(reply); err != nil {
				return err
			}
			continue
		}
		if string(f.ID) != fmt.Sprint(id) {
			return fmt.Errorf("response ID %s, want %d", f.ID, id)
		}
		if f.Error != nil {
			return f.Error
		}
		if out != nil {
			return json.Unmarshal(f.Result, out)
		}
		return nil
	}
}

// reverseRPC serves adapter-to-host calls on the fixture wire: cache
// upserts commit through the real projector, legacy blob staging goes
// through the real BlobStore, and mail_archive_stream staging commits
// into the real archive store — the same host-side pieces the supervisor
// wires in production, scoped to this one test plugin.
func (r *extChatMockRuntime) reverseRPC(ctx context.Context, plugin string, f extChatMockFrame) (any, *wsext.RPCError, bool) {
	internal := func(err error) *wsext.RPCError {
		var rpcErr *wsext.RPCError
		if errors.As(err, &rpcErr) {
			return rpcErr
		}
		return &wsext.RPCError{Code: wsext.JSONRPCInternalError, Message: err.Error()}
	}
	invalid := func(msg string) *wsext.RPCError {
		return &wsext.RPCError{Code: wsext.JSONRPCInvalidParams, Message: msg}
	}
	switch f.Method {
	case "cache/upsert":
		var params wsext.CacheUpsertParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return nil, internal(err), true
		}
		if params.Mode != wsext.CacheUpsertModeDelta {
			return nil, invalid("unexpected cache mode " + params.Mode), true
		}
		result, err := r.cache.Upsert(ctx, plugin, params)
		if err != nil {
			return nil, internal(err), true
		}
		if len(result.Rejected) != 0 {
			return nil, internal(fmt.Errorf("rejected simulator records: %+v", result.Rejected)), true
		}
		return result, nil, true
	case "blob/prepare":
		if r.blobs == nil {
			return nil, invalid("blob store unavailable"), true
		}
		var params wsext.BlobPrepareParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return nil, internal(err), true
		}
		result, err := r.blobs.Prepare(plugin, params, 0)
		return result, internalOrNil(err), true
	case "blob/commit":
		if r.blobs == nil {
			return nil, invalid("blob store unavailable"), true
		}
		var params wsext.BlobCommitParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return nil, internal(err), true
		}
		result, err := r.blobs.Commit(ctx, plugin, params)
		return result, internalOrNil(err), true
	case "blob/abort":
		if r.blobs == nil {
			return nil, invalid("blob store unavailable"), true
		}
		var params wsext.BlobAbortParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return nil, internal(err), true
		}
		return nil, internalOrNil(r.blobs.Abort(plugin, params)), true
	case wsext.MethodMailArchiveBlobPrepare:
		if r.archive == nil {
			return nil, invalid("mail archive unavailable"), true
		}
		var params wsext.MailArchiveBlobPrepareParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return nil, internal(err), true
		}
		if params.PluginID != "" && params.PluginID != plugin {
			return nil, invalid("plugin_id does not match the calling plugin"), true
		}
		var tokenBytes [16]byte
		if _, err := rand.Read(tokenBytes[:]); err != nil {
			return nil, internal(err), true
		}
		token := hex.EncodeToString(tokenBytes[:])
		path := filepath.Join(r.stageDir, "mail-stage-"+token)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			return nil, internal(err), true
		}
		if r.slots == nil {
			r.slots = map[string]*extChatMockMailSlot{}
		}
		r.slots[token] = &extChatMockMailSlot{
			path: path,
			owner: wsmailarchive.Owner{
				PluginID: plugin, WorkspaceExtID: params.WorkspaceExtID,
				ExtMsgID: params.ExtMsgID, DraftID: params.DraftID,
			},
			mime: params.MIME, expectedSize: params.ExpectedSizeBytes, expectedSHA: params.ExpectedSHA256,
		}
		return wsext.MailArchiveBlobPrepareResult{
			BlobToken: token, Path: path,
			ExpiresAtMs: wstestutil.WaitDeadline(r.t).UnixMilli(), ChunkSizeBytes: 128 * 1024,
		}, nil, true
	case wsext.MethodMailArchiveBlobCommit:
		if r.archive == nil {
			return nil, invalid("mail archive unavailable"), true
		}
		var params wsext.MailArchiveBlobCommitParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return nil, internal(err), true
		}
		slot, ok := r.slots[params.BlobToken]
		if !ok {
			return nil, invalid("unknown blob_token"), true
		}
		cleanup := func() {
			delete(r.slots, params.BlobToken)
			_ = os.Remove(slot.path)
		}
		effSize := slot.expectedSize
		if params.ExpectedSizeBytes != nil {
			if effSize != nil && *effSize != *params.ExpectedSizeBytes {
				cleanup()
				return nil, invalid("expected_size_bytes mismatch"), true
			}
			effSize = params.ExpectedSizeBytes
		}
		effSHA := slot.expectedSHA
		if params.ExpectedSHA256 != "" {
			if effSHA != "" && strings.EqualFold(effSHA, params.ExpectedSHA256) == false {
				cleanup()
				return nil, invalid("expected_sha256 mismatch"), true
			}
			effSHA = params.ExpectedSHA256
		}
		file, err := os.Open(slot.path)
		if err != nil {
			cleanup()
			return nil, internal(err), true
		}
		blob, putErr := r.archive.PutBlob(ctx, slot.owner, file, slot.mime, effSize, effSHA)
		_ = file.Close()
		cleanup()
		if putErr != nil {
			return nil, internal(putErr), true
		}
		return wsext.MailArchiveBlobCommitResult{SHA256: blob.SHA256, SizeBytes: blob.SizeBytes, MIME: blob.MIME}, nil, true
	case wsext.MethodMailArchiveBlobAbort:
		var params wsext.MailArchiveBlobAbortParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return nil, internal(err), true
		}
		if slot, ok := r.slots[params.BlobToken]; ok {
			delete(r.slots, params.BlobToken)
			_ = os.Remove(slot.path)
		}
		return nil, nil, true
	}
	return nil, nil, false
}

func internalOrNil(err error) *wsext.RPCError {
	if err == nil {
		return nil
	}
	var rpcErr *wsext.RPCError
	if errors.As(err, &rpcErr) {
		return rpcErr
	}
	return &wsext.RPCError{Code: wsext.JSONRPCInternalError, Message: err.Error()}
}

func (r *extChatMockRuntime) HistoryFetch(ctx context.Context, plugin string, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
	var result wsext.HistoryFetchResult
	err := r.Call(ctx, plugin, wsext.MethodHistoryFetch, p, &result)
	return result, err
}

func (r *extChatMockRuntime) SyncNow(ctx context.Context, plugin, workspace string, conversations ...string) error {
	return r.Call(ctx, plugin, "sync/now", map[string]any{"workspace_id": workspace, "conversation_ext_ids": conversations}, nil)
}

func (r *extChatMockRuntime) BlobFetch(ctx context.Context, plugin, ref, purpose string) (wsext.BlobFetchResult, error) {
	var result wsext.BlobFetchResult
	err := r.Call(ctx, plugin, "blob/fetch", map[string]any{"ext_ref": ref, "purpose": purpose}, &result)
	return result, err
}

type extChatMockHost struct{ *fakeExtChatHost }

func (h *extChatMockHost) ExtChatSessionLabel(string) string { return extChatMockLabel }

type extChatMockEvents struct {
	mu      sync.Mutex
	created []wschat.Proposal
}

func (e *extChatMockEvents) publish(_ string, events []wsext.ProjectionEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, event := range events {
		if event.Kind == "proposal.created" {
			if p, ok := event.Payload.(wschat.Proposal); ok {
				e.created = append(e.created, p)
			}
		}
	}
}

type extChatMockFixture struct {
	runtime *extChatMockRuntime
	host    *fakeExtChatHost
	server  *Server
	events  *extChatMockEvents
	key     string
	wantRPC []string
}

func newExtChatMockFixture(t *testing.T, scenario string) *extChatMockFixture {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	cache, err := wsext.OpenCache(t.TempDir(), wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	mailBlobsSet := scenario == "lv4-chat-mail"
	var mailBlobs *wsext.BlobStore
	var mailArchive *wsmailarchive.Store
	if mailBlobsSet {
		// The expanded demo now seeds mail that a real archive host must
		// ingest (streamed large payloads, legacy small payloads staged
		// through the capped blob path), so this scenario runs against
		// RegisterWithMailArchive plus a real archive store.
		blobs, err := wsext.NewBlobStore(cache.Dir(), wsext.BlobStoreOptions{Cache: cache})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(blobs.Close)
		archive, err := wsmailarchive.Open(t.TempDir(), "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = archive.Close() })
		mailBlobs = blobs
		mailArchive = archive
		if err := wschat.RegisterWithMailArchive(context.Background(), cache, []string{extChatMockPlugin}, nil, nil, archive, blobs); err != nil {
			t.Fatal(err)
		}
	} else if err := wschat.Register(context.Background(), cache, []string{extChatMockPlugin}, nil, nil); err != nil {
		t.Fatal(err)
	}
	hostConn, adapterConn := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- mockadapter.Run(ctx, adapterConn, adapterConn, mockadapter.Options{Scenario: scenario, Seed: 42})
	}()
	t.Cleanup(func() {
		cancel()
		_ = hostConn.Close()
		_ = adapterConn.Close()
		seen := false
		wstestutil.Wait(t, "mock adapter terminates", func() (bool, string) {
			if seen {
				return true, ""
			}
			select {
			case err := <-done:
				seen = true
				if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
					t.Logf("adapter cleanup: %v", err)
				}
				return true, ""
			default:
				return false, "mock adapter still running"
			}
		})
	})
	runtime := &extChatMockRuntime{t: t, cache: cache, blobs: mailBlobs, archive: mailArchive, stageDir: t.TempDir(), slots: map[string]*extChatMockMailSlot{}, conn: hostConn, enc: json.NewEncoder(hostConn), dec: json.NewDecoder(hostConn)}
	var initialized wsext.InitializeResult
	initParams := map[string]any{"protocol": wsext.ProtocolV1}
	if mailBlobsSet {
		initParams["host_capabilities"] = []string{wsext.CapabilityMailArchiveStream}
	}
	if err := runtime.Call(ctx, extChatMockPlugin, "ext/initialize", initParams, &initialized); err != nil {
		t.Fatal(err)
	}
	if initialized.Protocol != wsext.ProtocolV1 {
		t.Fatalf("protocol = %q", initialized.Protocol)
	}
	runtime.snapshot = wsext.PluginSnapshot{Enabled: true, Running: true, AuthState: initialized.AuthState, Capabilities: initialized.Capabilities, Limits: initialized.Limits}
	// sync/start seeds fault-offline too; only an explicit approval attempts send.
	if err := runtime.Call(ctx, extChatMockPlugin, "sync/start", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	events := &extChatMockEvents{}
	host := &fakeExtChatHost{access: []string{extChatMockPlugin}, service: wschat.NewService(cache, runtime, mailBlobs, wschat.Options{Publish: events.publish, MailArchive: mailArchive})}
	server := extChatTestServer(t, host, host.access, wsagent.Record{Lead: true})
	server.extChat = &extChatMockHost{host}
	key, err := server.sessions.mint(server.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	f := &extChatMockFixture{runtime: runtime, host: host, server: server, events: events, key: key}
	if mailBlobsSet {
		// Archive hosts negotiate mail_archive_stream: the demo stages the
		// large payload through the archive stream and the small payload
		// through the legacy blob path before its single seed upsert.
		f.expectRPC(t, "ext/initialize", "sync/start", "mail/archive_blob_prepare", "mail/archive_blob_commit", "blob/prepare", "blob/commit", "cache/upsert")
	} else {
		f.expectRPC(t, "ext/initialize", "sync/start", "cache/upsert")
	}
	f.requireDB(t, "Mock Workspace", "SELECT display_name FROM chat_workspaces WHERE plugin_id=? AND workspace_ext_id=?", extChatMockPlugin, mockadapter.WorkspaceID)
	kind := "channel_public"
	if scenario == "lv1-basic" {
		kind = "dm"
	}
	f.requireDB(t, kind, "SELECT kind FROM chat_conversations WHERE plugin_id=? AND conversation_ext_id=?", extChatMockPlugin, mockadapter.ConversationID)
	f.requireDB(t, "1800000042000", "SELECT ts_ms FROM chat_messages WHERE plugin_id=? AND ext_msg_id=?", extChatMockPlugin, mockadapter.MessageID)
	return f
}

func (f *extChatMockFixture) expectRPC(t *testing.T, methods ...string) {
	t.Helper()
	f.wantRPC = append(f.wantRPC, methods...)
	f.runtime.mu.Lock()
	got := slices.Clone(f.runtime.calls)
	f.runtime.mu.Unlock()
	if !slices.Equal(got, f.wantRPC) {
		t.Fatalf("all adapter methods = %v, want %v", got, f.wantRPC)
	}
}

func (f *extChatMockFixture) dbText(t *testing.T, query string, args ...any) string {
	t.Helper()
	var value string
	if err := f.runtime.cache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, query, args...).Scan(&value)
	}); err != nil {
		t.Fatal(err)
	}
	return value
}

func (f *extChatMockFixture) requireDB(t *testing.T, want, query string, args ...any) {
	t.Helper()
	if got := f.dbText(t, query, args...); got != want {
		t.Fatalf("query %s = %q, want %q", query, got, want)
	}
}

func (f *extChatMockFixture) prefs(t *testing.T, conv string, approval bool) {
	t.Helper()
	opt := true
	if err := f.host.service.UpdatePrefs(context.Background(), extChatMockPlugin, wschat.ConversationTarget{WorkspaceID: mockadapter.WorkspaceID, ConversationExtID: conv}, wschat.PrefsPatch{AgentReadOptIn: &opt, AllowApprovalMode: &approval}); err != nil {
		t.Fatal(err)
	}
}

func extChatMockArgs(conv string) map[string]any {
	return map[string]any{"plugin_id": extChatMockPlugin, "workspace_id": mockadapter.WorkspaceID, "conv_id": conv}
}

func (f *extChatMockFixture) call(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	args["session_key"] = f.key
	return extChatReadResponse(t, invokeCompanionTestToolRaw(t, f.server, name, args))
}

func (f *extChatMockFixture) read(t *testing.T, name string, args map[string]any) extChatXMLNode {
	t.Helper()
	text, isErr := f.call(t, name, args)
	if isErr {
		t.Fatalf("%s: %s", name, text)
	}
	return parseExtChatXML(t, text)
}

func (f *extChatMockFixture) refuse(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	before := f.dbText(t, "SELECT count(*) FROM chat_proposals")
	f.events.mu.Lock()
	eventsBefore := len(f.events.created)
	f.events.mu.Unlock()
	text, isErr := f.call(t, name, args)
	if !isErr {
		t.Fatalf("%s unexpectedly succeeded: %s", name, text)
	}
	f.requireDB(t, before, "SELECT count(*) FROM chat_proposals")
	f.events.mu.Lock()
	eventsAfter := len(f.events.created)
	f.events.mu.Unlock()
	if eventsAfter != eventsBefore {
		t.Fatal("refused call published proposal.created")
	}
	f.expectRPC(t)
	return text
}

func (f *extChatMockFixture) basicReads(t *testing.T) {
	t.Helper()
	list := f.read(t, extChatListTool, map[string]any{})
	row := list.child("ext-chat-conversation")
	if row.attr("conversation") != mockadapter.ConversationID || row.child("display_name").Text != "Mock General" {
		t.Fatalf("conversation: %+v", row)
	}
	messages := f.read(t, extChatGetTool, extChatMockArgs(mockadapter.ConversationID))
	message := messages.child("ext-chat-message")
	if message.attr("id") != mockadapter.MessageID || !strings.Contains(message.child("text_md").Text, "Deterministic mock message seed 42") || message.child("display_name").Text != "Mock User" {
		t.Fatalf("cached message: %+v", message)
	}
	search := extChatMockArgs(mockadapter.ConversationID)
	search["query"] = "Deterministic"
	hits := f.read(t, extChatSearchTool, search)
	if hits.child("ext-chat-message").attr("id") != mockadapter.MessageID {
		t.Fatalf("local search: %+v", hits)
	}
	f.expectRPC(t)
}

func (f *extChatMockFixture) propose(t *testing.T, kind, conv, mode string) wschat.Proposal {
	t.Helper()
	name := extChatMessageTool
	args := extChatMockArgs(conv)
	if kind == "reaction" {
		name = extChatReactionTool
		args["ext_msg_id"], args["emoji"] = mockadapter.MessageID, ":ok:"
	} else {
		args["text_md"] = "Owner-reviewed mock proposal"
	}
	if mode != "" {
		args["mode"] = mode
	}
	text, isErr := f.call(t, name, args)
	if isErr {
		t.Fatalf("%s: %s", name, text)
	}
	var receipt struct {
		ProposalID string `json:"proposal_id"`
		Mode       string `json:"mode"`
		Status     string `json:"status"`
	}
	if err := json.Unmarshal([]byte(text), &receipt); err != nil {
		t.Fatal(err)
	}
	if mode == "" {
		mode = "draft"
	}
	status := "draft_saved"
	if mode == "approval" {
		status = "awaiting_owner_approval"
	}
	if receipt.ProposalID == "" || receipt.Mode != mode || receipt.Status != status {
		t.Fatalf("proposal receipt: %+v", receipt)
	}
	p, err := f.host.service.Proposal(context.Background(), receipt.ProposalID)
	if err != nil {
		t.Fatal(err)
	}
	if p.PluginID != extChatMockPlugin || p.WorkspaceExtID != mockadapter.WorkspaceID || p.Kind != kind || p.Mode != mode || p.Status != status || p.ConversationExtID != conv || p.ProposerSessionKey != f.server.conversation || p.ProposerLabel != extChatMockLabel {
		t.Fatalf("persisted proposal: %+v", p)
	}
	f.requireDB(t, f.server.conversation, "SELECT proposer_session_key FROM chat_proposals WHERE proposal_id=?", p.ProposalID)
	f.requireDB(t, extChatMockLabel, "SELECT proposer_label FROM chat_proposals WHERE proposal_id=?", p.ProposalID)
	persisted := f.dbText(t, "SELECT json_object('session',proposer_session_key,'label',proposer_label,'payload',payload_json) FROM chat_proposals WHERE proposal_id=?", p.ProposalID)
	if strings.Contains(persisted, f.key) {
		t.Fatal("credential-bearing MCP session key persisted")
	}
	f.events.mu.Lock()
	created := slices.Clone(f.events.created)
	f.events.mu.Unlock()
	found := false
	for _, event := range created {
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), f.key) {
			t.Fatal("credential-bearing MCP session key in proposal.created")
		}
		if event.ProposalID == p.ProposalID {
			found = true
			if event.ProposerSessionKey != f.server.conversation || event.ProposerLabel != extChatMockLabel || event.Mode != mode || event.Status != status {
				t.Fatalf("proposal.created: %+v", event)
			}
		}
	}
	if !found {
		t.Fatal("missing committed proposal.created")
	}
	f.expectRPC(t)
	return p
}

func (f *extChatMockFixture) dismiss(t *testing.T, proposal wschat.Proposal) {
	t.Helper()
	result, err := f.host.service.DismissProposal(context.Background(), proposal.ProposalID)
	if err != nil || result.Status != "dismissed" {
		t.Fatalf("dismiss: %+v, %v", result, err)
	}
	f.requireDB(t, "dismissed", "SELECT status FROM chat_proposals WHERE proposal_id=?", proposal.ProposalID)
	if _, err := f.host.service.ApproveProposal(context.Background(), proposal.ProposalID); err == nil {
		t.Fatal("dismissed proposal was approved")
	}
	f.expectRPC(t)
}

func (f *extChatMockFixture) approve(t *testing.T, proposal wschat.Proposal, offline bool) {
	t.Helper()
	// This is the existing explicit owner action, separate from every MCP call.
	result, err := f.host.service.ApproveProposal(context.Background(), proposal.ProposalID)
	method := "msg/send"
	if proposal.Kind == "reaction" {
		method = "msg/react"
	}
	if offline {
		if err == nil || !strings.Contains(err.Error(), "NETWORK_TRANSIENT") || result.Status != "failed" || !strings.Contains(result.ErrorText, "NETWORK_TRANSIENT") || result.ResultExtMsgID != "" || result.ResolvedAtMS != 0 {
			t.Fatalf("offline approval: %+v, %v", result, err)
		}
		f.expectRPC(t, method)
		f.requireDB(t, "failed", "SELECT status FROM chat_proposals WHERE proposal_id=?", proposal.ProposalID)
		if !strings.Contains(f.dbText(t, "SELECT error_text FROM chat_proposals WHERE proposal_id=?", proposal.ProposalID), "NETWORK_TRANSIENT") {
			t.Fatal("missing persisted offline error")
		}
		f.requireDB(t, "0", "SELECT count(*) FROM chat_proposals WHERE status='sent'")
		f.requireDB(t, "1", "SELECT count(*) FROM chat_messages WHERE plugin_id=? AND delivery_state='failed' AND delivery_error LIKE '%NETWORK_TRANSIENT%'", extChatMockPlugin)
		return
	}
	if err != nil || result.Status != "sent" || result.ErrorText != "" || result.ResultExtMsgID == "" || result.ResolvedAtMS == 0 {
		t.Fatalf("owner approval: %+v, %v", result, err)
	}
	f.expectRPC(t, method, "cache/upsert")
	f.requireDB(t, "sent", "SELECT status FROM chat_proposals WHERE proposal_id=?", proposal.ProposalID)
	if proposal.Kind == "message" {
		var payload wschat.SendParams
		if err := json.Unmarshal(proposal.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		f.requireDB(t, "1", "SELECT count(*) FROM chat_messages WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=? AND ext_msg_id=? AND text_md=? AND delivery_state='committed'", extChatMockPlugin, mockadapter.WorkspaceID, proposal.ConversationExtID, result.ResultExtMsgID, payload.TextMD)
		f.requireDB(t, "0", "SELECT count(*) FROM chat_messages WHERE plugin_id=? AND client_msg_id=? AND delivery_state!='committed'", extChatMockPlugin, payload.ClientMsgID)
	} else {
		if result.ResultExtMsgID != mockadapter.MessageID {
			t.Fatalf("reaction target = %s", result.ResultExtMsgID)
		}
		raw := f.dbText(t, "SELECT reactions_json FROM chat_messages WHERE plugin_id=? AND ext_msg_id=?", extChatMockPlugin, mockadapter.MessageID)
		var reactions []struct {
			Emoji string `json:"emoji"`
			Count int    `json:"count"`
		}
		if err := json.Unmarshal([]byte(raw), &reactions); err != nil || len(reactions) != 1 || reactions[0].Emoji != ":ok:" || reactions[0].Count != 1 {
			t.Fatalf("projected reactions = %s, %v", raw, err)
		}
	}
	again, err := f.host.service.ApproveProposal(context.Background(), proposal.ProposalID)
	if err != nil || again.Status != "sent" || again.ResultExtMsgID != result.ResultExtMsgID {
		t.Fatalf("repeat owner approval: %+v, %v", again, err)
	}
	f.expectRPC(t)
}

func TestExtChatMockAdapterE2EBasic(t *testing.T) {
	f := newExtChatMockFixture(t, "lv1-basic")
	// A real synced DM remains invisible until its owner opts it in.
	list := f.read(t, extChatListTool, map[string]any{})
	if len(list.Children) != 0 {
		t.Fatalf("unopted DM leaked: %+v", list)
	}
	f.refuse(t, extChatGetTool, extChatMockArgs(mockadapter.ConversationID))
	f.prefs(t, mockadapter.ConversationID, false)
	f.basicReads(t)

	reaction := extChatMockArgs(mockadapter.ConversationID)
	reaction["ext_msg_id"], reaction["emoji"] = mockadapter.MessageID, ":ok:"
	f.refuse(t, extChatReactionTool, reaction)
	thread := extChatMockArgs(mockadapter.ConversationID)
	thread["text_md"], thread["thread_root_id"] = "Unsupported thread", mockadapter.MessageID
	f.refuse(t, extChatMessageTool, thread)
	remote := extChatMockArgs(mockadapter.ConversationID)
	remote["query"], remote["remote"] = "Deterministic", true
	f.refuse(t, extChatSearchTool, remote)

	draft := f.propose(t, "message", mockadapter.ConversationID, "")
	f.approve(t, draft, false)
	f.dismiss(t, f.propose(t, "message", mockadapter.ConversationID, ""))
}

func TestExtChatMockAdapterE2EFullOrg(t *testing.T) {
	f := newExtChatMockFixture(t, "lv3-full-org")
	f.requireDB(t, "Engineering", "SELECT display_name FROM chat_org_nodes WHERE plugin_id=?", extChatMockPlugin)
	f.prefs(t, mockadapter.ConversationID, false)
	f.basicReads(t)
	remote := extChatMockArgs(mockadapter.ConversationID)
	remote["query"], remote["remote"] = "Deterministic", true
	hits := f.read(t, extChatSearchTool, remote)
	hit := hits.child("ext-chat-message")
	if hit.attr("id") != mockadapter.MessageID || hit.child("excerpt").Text != "Deterministic mock message" {
		t.Fatalf("remote search: %+v", hit)
	}
	f.expectRPC(t, "search/remote")

	// Real-wire chained backfill against mockadapter: read limited cached page,
	// then request backfill using the cache cursor and follow the adapter cursor.
	f.upsert(t, wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": mockadapter.WorkspaceID, "conv_id": mockadapter.ConversationID, "ext_msg_id": "mock-newer-1"}, Data: map[string]any{"ts_ms": int64(1800000100000), "text_md": "Newer cached message", "sender_ext_id": mockadapter.UserID}})
	page1Args := extChatMockArgs(mockadapter.ConversationID)
	page1Args["limit"] = 1
	page1 := f.read(t, extChatGetTool, page1Args)
	if page1.child("ext-chat-message").attr("id") != "mock-newer-1" || page1.attr("next_cursor") == "" {
		t.Fatalf("cached page 1: %+v", page1)
	}
	backfillArgs := extChatMockArgs(mockadapter.ConversationID)
	backfillArgs["limit"] = 1
	backfillArgs["cursor"] = page1.attr("next_cursor")
	backfillArgs["backfill"] = true
	var backfilledIDs []string
	for cur := page1.attr("next_cursor"); cur != ""; {
		backfillArgs["cursor"] = cur
		pg := f.read(t, extChatGetTool, backfillArgs)
		for _, ch := range pg.Children {
			backfilledIDs = append(backfilledIDs, ch.attr("id"))
		}
		cur = pg.attr("next_cursor")
		if len(backfilledIDs) > 10 {
			t.Fatalf("mockadapter backfill did not terminate: %v", backfilledIDs)
		}
	}
	if !slices.Equal(backfilledIDs, []string{mockadapter.MessageID, "mock-history-1"}) {
		t.Fatalf("mockadapter backfill IDs=%v", backfilledIDs)
	}
	f.expectRPC(t, "history/fetch", "cache/upsert", "history/fetch")

	messageDraft := f.propose(t, "message", mockadapter.ConversationID, "")
	approvalDenied := extChatMockArgs(mockadapter.ConversationID)
	approvalDenied["text_md"], approvalDenied["mode"] = "Approval disabled", "approval"
	f.refuse(t, extChatMessageTool, approvalDenied)
	f.prefs(t, mockadapter.ConversationID, true)
	messageApproval := f.propose(t, "message", mockadapter.ConversationID, "approval")
	reactionDraft := f.propose(t, "reaction", mockadapter.ConversationID, "")
	reactionApproval := f.propose(t, "reaction", mockadapter.ConversationID, "approval")
	f.requireDB(t, "2", "SELECT count(*) FROM chat_proposals WHERE status='draft_saved'")
	f.requireDB(t, "2", "SELECT count(*) FROM chat_proposals WHERE status='awaiting_owner_approval'")
	f.expectRPC(t)

	f.dismiss(t, messageDraft)
	f.dismiss(t, reactionDraft)
	f.approve(t, messageApproval, false)
	f.approve(t, reactionApproval, false)
	f.requireDB(t, "2", "SELECT count(*) FROM chat_proposals WHERE status='sent'")
	f.requireDB(t, "2", "SELECT count(*) FROM chat_proposals WHERE status='dismissed'")
}

func (f *extChatMockFixture) upsert(t *testing.T, records ...wsext.CacheUpsertRecord) {
	t.Helper()
	result, err := f.runtime.cache.Upsert(context.Background(), extChatMockPlugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: records})
	if err != nil || len(result.Rejected) != 0 {
		t.Fatalf("fixture delta: %+v, %v", result, err)
	}
}

func TestExtChatMockAdapterE2EChatMail(t *testing.T) {
	f := newExtChatMockFixture(t, "lv4-chat-mail")
	f.requireDB(t, "10", "SELECT count(*) FROM chat_conversations WHERE plugin_id=?", extChatMockPlugin)
	f.requireDB(t, "Mock mail subject", "SELECT mail_subject FROM chat_messages WHERE plugin_id=? AND conversation_ext_id='mock-inbox'", extChatMockPlugin)
	f.prefs(t, mockadapter.ConversationID, true)
	f.prefs(t, "mock-inbox", true)

	// Add hostile mail data and matching private messages through the same cache
	// projector after the simulator's seed, without replacing its real transport.
	subject := "Mail & <subject> \"quoted\" 'apostrophe'"
	f.upsert(t, wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": mockadapter.WorkspaceID, "conv_id": "mock-inbox", "ext_msg_id": "mock-mail-1"}, Data: map[string]any{"mail_meta": map[string]any{"subject": subject, "to": []string{"reader@example.invalid"}}}})
	private := []string{"sent", "drafts", "trash", "other"}
	for _, role := range private {
		f.upsert(t, wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": mockadapter.WorkspaceID, "conv_id": "mock-" + role, "ext_msg_id": "private-" + role}, Data: map[string]any{"ts_ms": int64(1800000042000), "text_md": "Mock PRIVATE-FOLDER-" + role}})
	}
	list := f.read(t, extChatListTool, map[string]any{})
	if len(list.Children) != 2 {
		t.Fatalf("visible chat/mail rows: %+v", list)
	}
	visible := map[string]bool{}
	for _, row := range list.Children {
		visible[row.attr("conversation")] = true
	}
	if !visible[mockadapter.ConversationID] || !visible["mock-inbox"] {
		t.Fatalf("visible conversations: %v", visible)
	}
	mailArgs := extChatMockArgs("mock-inbox")
	raw, isErr := f.call(t, extChatGetTool, mailArgs)
	if isErr {
		t.Fatal(raw)
	}
	mailPage := parseExtChatXML(t, raw)
	var mail *extChatXMLNode
	for i := range mailPage.Children {
		if mailPage.Children[i].attr("id") == "mock-mail-1" {
			mail = &mailPage.Children[i]
			break
		}
	}
	if mail == nil || mail.child("mail_subject").Text != subject || mail.child("text_md").Text != "Mock mail body" {
		t.Fatalf("mail projection: %+v", mail)
	}
	for _, entity := range []string{"&amp;", "&lt;", "&gt;", "&quot;", "&apos;"} {
		if !strings.Contains(raw, entity) {
			t.Fatalf("mail subject missing %s: %s", entity, raw)
		}
	}
	if strings.Contains(raw, "<subject>") {
		t.Fatal("mail subject became markup")
	}
	searchArgs := map[string]any{"query": "Mock"}
	search, isErr := f.call(t, extChatSearchTool, searchArgs)
	if isErr || strings.Contains(search, "PRIVATE-FOLDER-") {
		t.Fatalf("private search leak: %s (error=%v)", search, isErr)
	}
	hits := parseExtChatXML(t, search)
	// Expanded demo seeds: sender-name matches in the opted-in inbox and the
	// chat conversation are public; every unopted folder must stay absent.
	publicHits := map[string]bool{}
	for _, hit := range hits.Children {
		publicHits[hit.attr("id")] = true
		if hit.attr("conversation") != mockadapter.ConversationID && hit.attr("conversation") != "mock-inbox" {
			t.Fatalf("private search hit leaked: %+v", hit)
		}
	}
	for _, wantID := range []string{mockadapter.MessageID, "mock-mail-1", "mock-mail-large", "mock-mail-atlas-2"} {
		if !publicHits[wantID] {
			t.Fatalf("public search missing %s: %+v", wantID, hits)
		}
	}
	if len(hits.Children) != 4 {
		t.Fatalf("public search rows: %+v", hits)
	}
	for _, role := range private {
		for _, name := range []string{extChatGetTool, extChatSearchTool, extChatMessageTool, extChatReactionTool} {
			args := extChatMockArgs("mock-" + role)
			switch name {
			case extChatSearchTool:
				args["query"] = "Mock"
			case extChatMessageTool:
				args["text_md"] = "Forbidden private proposal"
			case extChatReactionTool:
				args["ext_msg_id"], args["emoji"] = "private-"+role, ":ok:"
			}
			denial := f.refuse(t, name, args)
			for _, marker := range []string{"mock-" + role, "Mail " + role, "PRIVATE-FOLDER-"} {
				if strings.Contains(denial, marker) {
					t.Fatalf("private denial leaked %q: %s", marker, denial)
				}
			}
			if name == extChatMessageTool || name == extChatReactionTool {
				args["mode"] = "approval"
				f.refuse(t, name, args)
			}
		}
	}
	f.expectRPC(t)
	// Expanded demo: proposing to a mail folder now creates a session-linked
	// local mail draft (Decision 7 alias receipt) instead of a chat
	// proposal row. The draft is readable through the new linked-draft
	// tools, and only the owner's service-level approval sends it.
	mailProposalArgs := extChatMockArgs("mock-inbox")
	mailProposalArgs["text_md"] = "Owner-reviewed mail proposal"
	mailProposalArgs["mail_meta"] = map[string]any{"subject": "Owner subject", "to": []any{"reader@example.invalid"}}
	mailProposalArgs["focus_mode"] = "background"
	proposalText, isErr := f.call(t, extChatMessageTool, mailProposalArgs)
	if isErr {
		t.Fatalf("mail propose: %s", proposalText)
	}
	var mailReceipt struct {
		ProposalID string `json:"proposal_id"`
		DraftID    string `json:"draft_id"`
		Mode       string `json:"mode"`
		Status     string `json:"status"`
	}
	if err := json.Unmarshal([]byte(proposalText), &mailReceipt); err != nil {
		t.Fatal(err)
	}
	if mailReceipt.DraftID == "" || mailReceipt.ProposalID != mailReceipt.DraftID || mailReceipt.Mode != "manual" || mailReceipt.Status != "pending" {
		t.Fatalf("mail alias receipt: %+v", mailReceipt)
	}
	f.expectRPC(t)
	linkedText, isErr := f.call(t, extChatMailGetTool, map[string]any{"draft_id": mailReceipt.DraftID})
	if isErr {
		t.Fatalf("linked get: %s", linkedText)
	}
	var linkedDraft struct {
		Subject string   `json:"subject"`
		Body    string   `json:"body"`
		To      []string `json:"to"`
	}
	if err := json.Unmarshal([]byte(linkedText), &linkedDraft); err != nil {
		t.Fatal(err)
	}
	if linkedDraft.Subject != "Owner subject" || linkedDraft.Body != "Owner-reviewed mail proposal" || len(linkedDraft.To) != 1 || linkedDraft.To[0] != "reader@example.invalid" {
		t.Fatalf("linked draft: %+v", linkedDraft)
	}
	listText, isErr := f.call(t, extChatMailListTool, map[string]any{})
	if isErr || !strings.Contains(listText, mailReceipt.DraftID) {
		t.Fatalf("linked list: %s err=%v", listText, isErr)
	}
	f.expectRPC(t)
	result, err := f.host.service.ApproveProposal(context.Background(), mailReceipt.DraftID)
	if err != nil || result.Status != "sent" || result.ResultExtMsgID == "" {
		t.Fatalf("owner mail approval: %+v, %v", result, err)
	}
	f.expectRPC(t, "msg/send", "cache/upsert")
}

func TestExtChatMockAdapterE2EOffline(t *testing.T) {
	f := newExtChatMockFixture(t, "fault-offline")
	f.prefs(t, mockadapter.ConversationID, true)
	f.basicReads(t)
	draft := f.propose(t, "message", mockadapter.ConversationID, "")
	approval := f.propose(t, "message", mockadapter.ConversationID, "approval")
	f.requireDB(t, "draft_saved", "SELECT status FROM chat_proposals WHERE proposal_id=?", draft.ProposalID)
	f.requireDB(t, "awaiting_owner_approval", "SELECT status FROM chat_proposals WHERE proposal_id=?", approval.ProposalID)
	f.expectRPC(t)
	f.approve(t, approval, true)
	// Reads and proposal inspection after failure cannot trigger a retry.
	messages := f.read(t, extChatGetTool, extChatMockArgs(mockadapter.ConversationID))
	found := false
	for _, row := range messages.Children {
		if row.attr("id") == mockadapter.MessageID {
			found = strings.Contains(row.child("text_md").Text, "Deterministic mock message seed 42")
		}
	}
	if !found {
		t.Fatal("offline failure lost cached message")
	}
	f.requireDB(t, "draft_saved", "SELECT status FROM chat_proposals WHERE proposal_id=?", draft.ProposalID)
	f.expectRPC(t)
}
