package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type workspacePeersTestHost struct {
	fakeLiveHost
	requester string
	rows      []wsdashboard.SessionPeer
}

func (h *workspacePeersTestHost) WorkspacePeers(requester string) ([]wsdashboard.SessionPeer, error) {
	h.requester = requester
	return h.rows, nil
}

func TestMailboxWorkspacePeersRolesFormatsAndReadOnly(t *testing.T) {
	f := newLiveFixture(t, true)
	host := &workspacePeersTestHost{rows: []wsdashboard.SessionPeer{{Mailbox: "id:peer", Label: "Peer label", Worktree: "/project", Branch: "develop", Harness: "codex", Status: "idle"}}}
	f.server.live.host = host
	t.Setenv(wsagent.EnvPermissionLevel, string(wsagent.PermissionReadOnly))
	var definition map[string]any
	for _, tool := range f.server.filteredTools() {
		if tool["name"] == "mailbox.workspace_peers" {
			definition = tool
		}
	}
	if definition == nil {
		t.Fatal("workspace peers missing from tools/list")
	}
	raw, _ := json.Marshal(definition)
	if len(raw) >= toolSchemaByteCap {
		t.Fatalf("schema = %d bytes, want < %d", len(raw), toolSchemaByteCap)
	}
	t.Logf("workspace peers tool schema: %d bytes (cap %d)", len(raw), toolSchemaByteCap)
	for _, role := range []toolRole{roleLead, roleDelegate, roleLeaf} {
		parent := f.keyA
		if role == roleLead {
			parent = ""
		}
		key, err := f.server.sessions.mint(f.root, role, parent)
		if err != nil {
			t.Fatal(err)
		}
		before, ok := f.server.sessions.readState(key, partKey)
		if !ok {
			t.Fatal("missing key")
		}
		got := callToolWithKey(t, f.server, 100, key, "mailbox.workspace_peers", map[string]any{"format": "json"})
		var rows []wsdashboard.SessionPeer
		if err := json.Unmarshal([]byte(got), &rows); err != nil || len(rows) != 1 || rows[0].Mailbox != "id:peer" {
			t.Fatalf("role %s JSON = %s: %v", role, got, err)
		}
		if host.requester != wsmailbox.ReplyID(key) {
			t.Fatalf("wrong caller: %s", host.requester)
		}
		got = callToolWithKey(t, f.server, 101, key, "mailbox.workspace_peers", nil)
		if !strings.Contains(got, `id:peer: label="Peer label"`) || !strings.Contains(got, "status=idle") {
			t.Fatalf("text = %s", got)
		}
		after, _ := f.server.sessions.readState(key, partKey)
		if before.MailboxReplyOpened || after.MailboxReplyOpened {
			t.Fatal("read opened mailbox reply channel")
		}
	}
	host.rows = nil
	if got := callToolWithKey(t, f.server, 102, f.keyA, "mailbox.workspace_peers", map[string]any{"format": "json"}); strings.TrimSpace(got) != "[]" {
		t.Fatalf("empty JSON = %s", got)
	}
	if got := callToolWithKey(t, f.server, 103, f.keyA, "mailbox.workspace_peers", nil); got != "No workspace peers.\n" {
		t.Fatalf("empty text = %s", got)
	}
}

func TestMailboxWorkspacePeersDaemonForwardingAndCall(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	key, err := f.server.sessions.mint(f.root, roleDelegate, f.keyA)
	if err != nil {
		t.Fatal(err)
	}
	requester := wsmailbox.ReplyID(key)
	var queries atomic.Int32
	var fail atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			if r.Header.Get("Authorization") != "" {
				t.Error("health leaked bearer")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"service": "ws-dashboard", "pid": 123})
			return
		}
		if r.URL.Path != wsdashboard.SessionPeersPath || r.Method != "GET" || r.URL.Query().Get("requester") != requester || r.Header.Get("Authorization") != "Bearer peers-token" {
			t.Errorf("wrong forwarded request: %s %s", r.Method, r.URL)
			http.Error(w, "bad request", 400)
			return
		}
		queries.Add(1)
		if fail.Load() {
			http.Error(w, "not ready", 503)
			return
		}
		_ = json.NewEncoder(w).Encode([]wsdashboard.SessionPeer{{Mailbox: "id:parent", Label: "Parent", Worktree: f.root, Harness: "codex", Status: "running", Role: "parent"}})
	}))
	defer endpoint.Close()
	port, _ := strconv.Atoi(strings.TrimPrefix(endpoint.URL, "http://127.0.0.1:"))
	raw, _ := json.Marshal(wsdashboard.Endpoint{SchemaVersion: 1, Port: port, PID: 123, Token: "peers-token"})
	if err := os.MkdirAll(f.stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.stateDir, "endpoint.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	f.server.descriptor = connectionDescriptor{callFallback: true}
	f.server.descriptorResolved = true
	direct := callToolWithKey(t, f.server, 200, key, "mailbox.workspace_peers", map[string]any{"format": "json"})
	indirect := callToolWithKey(t, f.server, 201, key, "call", map[string]any{"tool": "mailbox.workspace_peers", "arguments": map[string]any{"format": "json"}})
	if direct != indirect || !strings.Contains(direct, `"role":"parent"`) || queries.Load() != 2 {
		t.Fatalf("forwarding: direct=%s call=%s queries=%d", direct, indirect, queries.Load())
	}
	fail.Store(true)
	if got := hireToolCall(t, f.server, "mailbox.workspace_peers", map[string]any{"session_key": key}); !strings.Contains(got, "status 503") {
		t.Fatalf("forwarding error = %s", got)
	}
}
