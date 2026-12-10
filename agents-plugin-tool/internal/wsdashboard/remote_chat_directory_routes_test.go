package wsdashboard

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Both metadata interfaces must be consulted even when SessionMeta knows the row.
type remoteDirectoryAgentHost struct {
	*stubWhiteboardAgentHost
	recordsMu sync.RWMutex
	records   map[string]AgentRecordSnapshot
}

func (h *remoteDirectoryAgentHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	h.recordsMu.RLock()
	defer h.recordsMu.RUnlock()
	record, ok := h.records[id]
	return record, ok
}

type remoteDirectoryTransport struct {
	wsremote.RemoteTransport
	events chan wsremote.TransportEvent
	sent   chan wsremote.TransportEnvelope
}

func (r *remoteDirectoryTransport) Connect(context.Context) error { return nil }
func (r *remoteDirectoryTransport) Close() error                  { return nil }
func (r *remoteDirectoryTransport) Status() wsremote.TransportStatus {
	return wsremote.TransportStatus{State: wsremote.ConnConnected}
}
func (r *remoteDirectoryTransport) Frames() <-chan wsremote.TransportEvent { return r.events }
func (r *remoteDirectoryTransport) Send(_ context.Context, e wsremote.TransportEnvelope) error {
	r.sent <- e
	return nil
}

func TestRemoteSessionDirectoryEligibility(t *testing.T) {
	transport := &remoteDirectoryTransport{events: make(chan wsremote.TransportEvent, 8), sent: make(chan wsremote.TransportEnvelope, 64)}
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
		o.RemoteFactory = func(wsremote.RelayWSTransportOptions) (wsremote.RemoteTransport, error) { return transport, nil }
	})
	d := f.d
	d.agents = &remoteDirectoryAgentHost{
		stubWhiteboardAgentHost: &stubWhiteboardAgentHost{meta: map[string]AgentSessionMeta{
			"metachild": {IsChild: true}, "recordchild": {},
		}},
		records: map[string]AgentRecordSnapshot{"recordchild": {Parent: &AgentRecordParent{ReplyID: "parent"}}},
	}
	d.cardBound = func(id string) bool { return id == "cardchild" }
	cases := []struct {
		id   string
		edit func(*Session)
		want bool
	}{
		{"hidden", func(s *Session) { s.Hidden = true }, false},
		{"archived", func(s *Session) { s.Hosted, s.Hidden = true, true }, false},
		{"pending", func(s *Session) { s.Hosted, s.EndedAt = true, "2026-01-01T00:00:00Z" }, false},
		{"ended", func(s *Session) { s.EndedAt = "2026-01-01T00:00:00Z" }, false},
		{"nonlive", func(s *Session) { s.HeartbeatAt = "2020-01-01T00:00:00Z" }, false},
		{"unlisted", func(s *Session) { s.Registration.Unlisted = true }, false},
		{"parent", func(s *Session) { s.ParentReplyID = "session" }, false},
		{"cardchild", func(*Session) {}, false},
		{"metachild", func(*Session) {}, false},
		{"recordchild", func(*Session) {}, false},
		{"stopped", func(s *Session) {
			s.Hosted, s.HostStopped, s.HostExitReason = true, true, "crash"
			s.HostStoppedAt = "2026-01-01T00:00:00Z"
		}, true},
		{"asleep", func(s *Session) { s.Hosted, s.HostStopped = true, true }, true},
		{"agentlead", func(s *Session) { s.Agent, s.Hosted = true, true }, true},
	}
	for _, tc := range cases {
		s := remoteTestSession(tc.id, d.dir)
		tc.edit(&s)
		remotePutSession(d, s)
		// Seed bindings before filtering: stale persisted bindings cannot confer eligibility.
		if err := f.mail.SetBinding(tc.id, wsremote.RemoteBound); err != nil {
			t.Fatal(err)
		}
		f.bridge.NotifyDirectoryChanged()
	}
	server := httptest.NewServer(d.Handler())
	defer server.Close()
	obj := remoteObject(t, remoteRequest(t, d, "GET", "sessions", ""), 200, "entries")
	var httpEntries []wsremote.SessionDirectoryEntry
	if err := json.Unmarshal(obj["entries"], &httpEntries); err != nil {
		t.Fatal(err)
	}
	drawer := remoteOpenDrawer(t, d, server.URL, server.URL)
	raw, err := json.Marshal(drawer.receive(t, "directory_snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	var local wsremote.DirectorySnapshotEnvelope
	if err := json.Unmarshal(raw, &local); err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	device := wsremote.PairedDevice{DeviceID: "phone", SlotID: "phone", PublicKey: key.PublicKey().Bytes(), SlotToken: "test-token"}
	if err := f.store.UpsertDevice(device); err != nil {
		t.Fatal(err)
	}
	config, _ := json.Marshal(wsremote.ServeConfigUpdate{TransportKind: wsremote.TransportDirectRelayWS, RelayURL: "http://127.0.0.1:12345", HostToken: "test-token"})
	remoteObject(t, remoteRequest(t, d, "PUT", "serve/config", string(config)), 200, "transport_kind")
	transport.events <- wsremote.TransportEvent{Kind: wsremote.TransportEventDeviceOnline, SlotID: device.SlotID}
	host := f.store.HostIdentity()
	keys, err := wsremote.DeriveDirectionalKeys(key.Bytes(), host.PublicKey, host.HostID, device.SlotID)
	if err != nil {
		t.Fatal(err)
	}
	var remote []wsremote.SessionDirectoryEntry
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	for remote == nil {
		select {
		case envelope := <-transport.sent:
			if envelope.Kind != wsremote.TransportSendEnvelope {
				continue
			}
			plain, err := wsremote.OpenEnvelope(keys.H2D, host.HostID, device.SlotID, wsremote.DirectionH2D, envelope.EnvelopeID, envelope.Ciphertext)
			if err != nil {
				t.Fatal(err)
			}
			var snapshot wsremote.DirectorySnapshotEnvelope
			if err := json.Unmarshal(plain, &snapshot); err != nil {
				t.Fatal(err)
			}
			if snapshot.Type == "directory_snapshot" {
				remote = snapshot.Entries
			}
		case <-timer.C:
			t.Fatal("waiting for encrypted remote directory snapshot")
		}
	}
	for name, entries := range map[string][]wsremote.SessionDirectoryEntry{
		"GET": httpEntries, "local WS snapshot": local.Entries, "remote-bound snapshot": remote,
	} {
		t.Run(name, func(t *testing.T) {
			ids := map[string]bool{}
			for _, entry := range entries {
				ids[entry.SessionReplyID] = true
			}
			for _, tc := range cases {
				if ids[tc.id] != tc.want {
					t.Errorf("%s listed=%v, want %v", tc.id, ids[tc.id], tc.want)
				}
			}
		})
	}
	for _, tc := range cases {
		if _, ok := d.RemoteSessionDirectory(nil).GetSession(tc.id); ok != tc.want {
			t.Errorf("GetSession(%s)=%v, want %v", tc.id, ok, tc.want)
		}
		if !tc.want {
			remoteError(t, remoteRequest(t, d, "PUT", "sessions/"+tc.id+"/binding", `{"binding_mode":"local_only"}`), 404, "unknown_session")
		}
	}
}

func TestRemoteLifecycleMethodAndClosedBridge(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	for _, path := range []string{"serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown"} {
		w := remoteRequest(t, f.d, "GET", path, "")
		remoteError(t, w, 405, "method_not_allowed")
		if w.Header().Get("Allow") != "POST" {
			t.Fatal(w.Header())
		}
	}
	remoteError(t, remoteRequest(t, f.d, "POST", "serve/cf-deploy/verify", "{}"), 409, "no_pending_deploy")
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown"} {
		remoteError(t, remoteRequest(t, f.d, "POST", path, "{}"), 503, "bridge_unavailable")
	}
}

type remoteDeleteCommands struct {
	output string
	err    error
	specs  []wsremote.CommandSpec
}

func (c *remoteDeleteCommands) LookPath(s string) (string, error) { return s, nil }
func (c *remoteDeleteCommands) Run(_ context.Context, spec wsremote.CommandSpec, output func(string)) error {
	c.specs = append(c.specs, spec)
	output(c.output)
	return c.err
}

func TestRemoteTeardownHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, output, code string
		status             int
	}{
		{"success", "", "", 200},
		{"accounts", "multiple accounts\nFirst (aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa)\nSecond (bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb)", "multiple_accounts_select", 409},
		{"auth", "not authenticated private-secret", "auth_required", 401},
		{"failure", "private-secret HOST_TOKEN", "teardown_failed", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commands := &remoteDeleteCommands{output: tc.output}
			if tc.status != 200 {
				commands.err = errors.New("private-secret")
			}
			f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) { o.CFDeploy.Commands = commands })
			if err := f.store.SetPendingHostToken("private-secret"); err != nil {
				t.Fatal(err)
			}
			if err := f.store.SetCFDeployMetadata(wsremote.CFDeployMetadata{WorkerName: "test-worker", PendingRelayURL: "https://test.example"}); err != nil {
				t.Fatal(err)
			}
			before, meta := f.store.ServeConfig(), f.store.CFDeployMetadata()
			w := remoteRequest(t, f.d, "POST", "serve/cf-deploy/teardown", `{"account_id":"explicit-account"}`)
			if tc.status == 200 {
				remoteObject(t, w, 200, "transport_kind")
			} else {
				remoteError(t, w, tc.status, tc.code)
				if !reflect.DeepEqual(before, f.store.ServeConfig()) || !reflect.DeepEqual(meta, f.store.CFDeployMetadata()) {
					t.Fatal("failed teardown mutated local state")
				}
			}
			if strings.Contains(w.Body.String(), "private-secret") || strings.Contains(w.Body.String(), "HOST_TOKEN") {
				t.Fatal(w.Body)
			}
			if tc.code == "multiple_accounts_select" {
				var body struct {
					Error wsremote.APIError `json:"error"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(body.Error.Detail)
				if !strings.Contains(string(raw), `"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"First"`) {
					t.Fatal(string(raw))
				}
			}
			if len(commands.specs) != 1 || !strings.Contains(strings.Join(commands.specs[0].Env, " "), "CLOUDFLARE_ACCOUNT_ID=explicit-account") {
				t.Fatal(commands.specs)
			}
		})
	}
}

func TestRemoteVerifyAndDisconnectHTTP(t *testing.T) {
	relay, _ := remoteRelay(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var probes atomic.Int32
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
		o.CFDeploy.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if probes.Add(1) == 1 {
				return nil, errors.New("private-probe-secret")
			}
			return http.DefaultTransport.RoundTrip(r)
		})}
		o.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	server := httptest.NewServer(f.d.Handler())
	defer server.Close()
	drawer := remoteOpenDrawer(t, f.d, server.URL, server.URL)
	drawer.receive(t, "directory_snapshot")
	if err := f.store.SetPendingHostToken("relay-host-token"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetCFDeployMetadata(wsremote.CFDeployMetadata{WorkerName: "test-worker", PendingRelayURL: relay.URL}); err != nil {
		t.Fatal(err)
	}
	w := remoteRequest(t, f.d, "GET", "serve/status", "")
	remoteObject(t, w, 200, "worker_name", "has_staged_cf_worker", "can_verify_only")
	if strings.Contains(w.Body.String(), "relay-host-token") || strings.Contains(w.Body.String(), "pending_host_token") {
		t.Fatal(w.Body)
	}
	started := remoteObject(t, remoteRequest(t, f.d, "POST", "serve/cf-deploy/verify", "{}"), 200, "job_id", "state")
	if string(started["state"]) != `"running"` {
		t.Fatal(started)
	}
	wstestutil.WaitSignal(t, "failed verification probe", entered)
	for _, path := range []string{"serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown"} {
		remoteError(t, remoteRequest(t, f.d, "POST", path, "{}"), 409, "deploy_running")
	}
	remoteError(t, remoteRequest(t, f.d, "PUT", "serve/config", `{"transport_kind":"direct_relay_ws","relay_url":"https://direct.example","host_token":"direct-token"}`), 409, "deploy_running")
	status := remoteObject(t, remoteRequest(t, f.d, "GET", "serve/cf-deploy/status", ""), 200, "worker_url", "can_verify_only", "last_probe_detail")
	if strings.Contains(string(status["last_probe_detail"]), "private-probe-secret") {
		t.Fatal(status)
	}
	for {
		frame := drawer.receive(t, "cf_deploy_progress")
		if frame["last_probe_detail"] != nil {
			if frame["worker_url"] != relay.URL || frame["can_verify_only"] != true {
				t.Fatal(frame)
			}
			break
		}
	}
	once.Do(func() { close(release) })
	wstestutil.Wait(t, "verification completes", func() (bool, string) {
		s := f.bridge.CFDeployStatus()
		return s.State == wsremote.DeploySucceeded, fmt.Sprintf("%+v", s)
	})
	if f.store.ServeConfig().TransportKind != wsremote.TransportCFOAuth {
		t.Fatal("pending deployment not promoted")
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertDevice(wsremote.PairedDevice{DeviceID: "preserved", SlotID: "preserved", PublicKey: key.PublicKey().Bytes()}); err != nil {
		t.Fatal(err)
	}
	view := remoteObject(t, remoteRequest(t, f.d, "POST", "serve/disconnect", "{}"), 200, "transport_kind", "can_verify_only")
	if string(view["transport_kind"]) != `"local_only"` || string(view["can_verify_only"]) != "true" {
		t.Fatal(view)
	}
	if _, ok := f.store.Device("preserved"); !ok {
		t.Fatal("disconnect removed device")
	}
	remoteError(t, remoteRequest(t, f.d, "POST", "pair/create", "{}"), 409, "relay_not_configured")
}

func TestRemoteSessionDirectoryWorkspaceGrouping(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) { panic("directory scheduled Git") }, nil, nil)
	root := filepath.Join(d.dir, "private-parent", "repo")
	linked := filepath.Join(d.dir, "private-pool", "feature")
	plain := filepath.Join(d.dir, "private-folder", "notes")
	other := filepath.Join(d.dir, "another-parent", "repo")
	for _, tc := range []struct{ id, path, common string }{
		{"root", root, filepath.Join(root, ".git")},
		{"linked", linked, filepath.Join(root, ".git")},
		{"linked-again", filepath.Join(linked, "."), filepath.Join(root, ".git")},
		{"plain", plain, ""}, {"other", other, filepath.Join(other, ".git")},
	} {
		s := remoteTestSession(tc.id, tc.path)
		s.Hosted = true
		s.GitCommonDir = tc.common
		remotePutSession(d, s)
	}
	provider := d.RemoteSessionDirectory(nil)
	get := func(id string) wsremote.SessionDirectoryEntry {
		t.Helper()
		e, ok := provider.GetSession(id)
		if !ok {
			t.Fatalf("missing %s", id)
		}
		return e
	}
	r, l, l2, p, o := get("root"), get("linked"), get("linked-again"), get("plain"), get("other")
	if r.WorkspaceKey == "" || r.WorkspaceKey != l.WorkspaceKey || r.WorkspaceName != "repo" || l.WorkspaceName != "repo" || !r.IsRoot || l.IsRoot || r.IsPlainFolder || l.IsPlainFolder {
		t.Fatalf("repository grouping: root=%+v linked=%+v", r, l)
	}
	if r.WorktreeKey == l.WorktreeKey || l.WorktreeKey != l2.WorktreeKey || len(l.WorktreeKey) != 32 || len(l.WorkspaceKey) != 32 {
		t.Fatal("worktree identities not distinct/stable opaque hashes")
	}
	if o.WorkspaceName != r.WorkspaceName || o.WorkspaceKey == r.WorkspaceKey {
		t.Fatal("same-name repositories collided")
	}
	if !p.IsPlainFolder || p.IsRoot || p.WorkspaceKey != p.WorktreeKey || p.WorkspaceName != "notes" {
		t.Fatalf("plain=%+v", p)
	}
	// Exercise the full serialized projection, not just the key helper.
	raw, err := json.Marshal(provider.ListSessions())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{d.dir, "private-parent", "private-pool", "private-folder", "another-parent"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("directory leaked private path %q: %s", secret, raw)
		}
	}
	// Warm rail data and memoized pageview fallback resolve old registrations.
	d.rail.repos[plain] = railRepo{} // A failed/unread rail request is not repository evidence.
	if e := get("plain"); !e.IsPlainFolder {
		t.Fatal("unread cache entry classified a plain folder as a repository")
	}
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: linked}}}
	cached := remoteTestSession("cached", linked)
	cached.Hosted = true
	remotePutSession(d, cached)
	if get("cached").WorkspaceKey != r.WorkspaceKey {
		t.Fatal("rail cache grouping differs from registration")
	}
	fallback := filepath.Join(d.dir, "fallback")
	railFallbacks.Store(fallback, root)
	t.Cleanup(func() { railFallbacks.Delete(fallback) })
	cached.ReplyID, cached.Project = "fallback", fallback
	remotePutSession(d, cached)
	if get("fallback").WorkspaceKey != r.WorkspaceKey {
		t.Fatal("pageview memo grouping differs")
	}
	raw, err = json.Marshal(wsremote.SessionDirectoryEntry{})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"workspace_key", "workspace_name", "worktree_key", "is_root", "is_plain_folder"} {
		if bytes.Contains(raw, []byte(field)) {
			t.Fatalf("optional field %s present in legacy zero entry: %s", field, raw)
		}
	}
}

func TestRemoteSessionDirectoryContainingWorktree(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) { panic("unexpected Git read") }, nil, nil)
	root := filepath.Join(d.dir, "repo")
	linked := filepath.Join(root, "trees", "feature")
	// Nested linked worktrees must beat the containing main worktree.
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}, {Path: linked}}}
	for _, common := range []string{"", filepath.Join(root, ".git")} {
		for _, tc := range []struct {
			project, tree string
			isRoot, plain bool
		}{
			{root, root, true, false}, {filepath.Join(root, "sub"), root, true, false},
			{linked, linked, false, false}, {filepath.Join(linked, "sub", "deep"), linked, false, false},
		} {
			s := remoteTestSession("session", tc.project)
			s.Hosted = true
			s.GitCommonDir = common
			remotePutSession(d, s)
			e, ok := d.RemoteSessionDirectory(nil).GetSession("session")
			if !ok || e.WorkspaceKey != remoteDirectoryKey(root) || e.WorktreeKey != remoteDirectoryKey(tc.tree) || e.IsRoot != tc.isRoot || e.IsPlainFolder != tc.plain {
				t.Fatalf("project=%s common=%s: %+v", tc.project, common, e)
			}
		}
	}
	// A shared string prefix is not containment at a directory boundary.
	s := remoteTestSession("sibling", root+"-other")
	s.Hosted = true
	remotePutSession(d, s)
	e, _ := d.RemoteSessionDirectory(nil).GetSession("sibling")
	if !e.IsPlainFolder || e.WorkspaceKey == remoteDirectoryKey(root) {
		t.Fatalf("sibling grouped into repo: %+v", e)
	}
}

func TestRemoteSessionDirectorySubfolderDisplayMetadata(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) { panic("unexpected Git read") }, nil, nil)
	root := filepath.Join(d.dir, "repo")
	linked := filepath.Join(d.dir, "linked")
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root, Branch: "main"}, {Path: linked, Branch: "feat/tree"}}}
	for _, tc := range []struct{ id, path string }{
		{"a-root-sub", filepath.Join(root, "src")}, {"z-root", root},
		{"a-linked-sub", filepath.Join(linked, "src")}, {"z-linked", linked},
	} {
		s := remoteTestSession(tc.id, tc.path)
		s.Hosted = true
		s.GitCommonDir = filepath.Join(root, ".git")
		remotePutSession(d, s)
	}
	entries := d.RemoteSessionDirectory(nil).ListSessions()
	sort.Slice(entries, func(i, j int) bool { return entries[i].SessionReplyID < entries[j].SessionReplyID })
	seen := map[string]bool{}
	for _, e := range entries {
		branch := "feat/tree"
		isRoot := strings.Contains(e.SessionReplyID, "root")
		if isRoot {
			branch = "main"
		}
		if e.DirName != "repo" || e.WorkspaceName != "repo" || e.BranchName != branch || e.IsRoot != isRoot {
			t.Fatalf("subfolder display differs from containing worktree: %+v", e)
		}
		if !seen[e.WorktreeKey] && !strings.HasPrefix(e.SessionReplyID, "a-") {
			t.Fatalf("fixture must expose subfolder first: %+v", e)
		}
		seen[e.WorktreeKey] = true
	}
	if len(seen) != 2 {
		t.Fatalf("worktree groups=%d", len(seen))
	}
}
