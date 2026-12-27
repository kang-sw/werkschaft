//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// External OAuth and agent/CLI processes are deterministic. HTTP, sockets,
// pairing, crypto, directory projections and mailbox persistence use production code.
type remoteE2ECommands struct {
	mu     sync.Mutex
	logins int
}

func (*remoteE2ECommands) LookPath(name string) (string, error) { return name, nil }
func (c *remoteE2ECommands) Run(ctx context.Context, spec wsremote.CommandSpec, output func(string)) error {
	if len(spec.Args) > 2 && spec.Args[2] == "login" {
		c.mu.Lock()
		c.logins++
		n := c.logins
		c.mu.Unlock()
		output("Open https://dash.cloudflare.com/oauth2/auth?state=acceptance\n")
		if n == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return errors.New("deterministic OAuth refusal")
	}
	return nil
}

func preserveRemoteBrowserCache(t *testing.T) {
	t.Helper()
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		// rail fixtures isolate HOME, but Chromium belongs to the invoking user.
		cache := filepath.Join(home, ".cache", "ms-playwright")
		switch runtime.GOOS {
		case "darwin":
			cache = filepath.Join(home, "Library", "Caches", "ms-playwright")
		case "windows":
			cache = filepath.Join(os.Getenv("LOCALAPPDATA"), "ms-playwright")
		default:
			if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
				cache = filepath.Join(xdg, "ms-playwright")
			}
		}
		t.Setenv("PLAYWRIGHT_BROWSERS_PATH", cache)
	}
}

type remoteE2EAgents struct{}

func (remoteE2EAgents) Start(func(string, string)) {}
func (remoteE2EAgents) InboxChanged(string)        {}
func (remoteE2EAgents) Close()                     {}
func (remoteE2EAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/agents/"), "backend": "codex", "status": "running", "can_control": false, "process": false})
	})
}

func TestRemoteChatE2EBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("starts real relay, daemon and Chromium")
	}
	wstestutil.RequirePlaywright(t)
	if name, _ := remoteChatAsset(); name == "" {
		t.Skip("frontend build has not run")
	}
	preserveRemoteBrowserCache(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	root, dir := t.TempDir(), t.TempDir()
	project := filepath.Join(root, "Project")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	ids := []string{"hosted", "manual", "free", "archive", "treeroot", "treelinked"}
	treeRoot, treeLinked := filepath.Join(root, "ZRepo"), filepath.Join(root, "ZLinked")
	for _, path := range []string{filepath.Join(treeRoot, ".git"), treeLinked} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	src := newPageFake()
	for _, id := range ids {
		now := stampFor(time.Now())
		reg := Registration{ReplyID: id, Project: project, Harness: "codex", Hosted: id == "hosted", RegisteredAt: now, HeartbeatAt: stampFor(time.Now().Add(time.Hour))}
		if strings.HasPrefix(id, "tree") {
			reg.Project, reg.GitCommonDir = treeRoot, filepath.Join(treeRoot, ".git")
			if id == "treelinked" {
				reg.Project = treeLinked
			}
		}
		if id == "archive" {
			// A stopped process leaves its hosted conversation open. EndedAt
			// would model deletion, which must disappear from the address book.
			reg.Hosted, reg.HostStopped = true, true
			reg.HostExitReason, reg.HostStoppedAt = "exit", now
			code := 1
			reg.HostExitCode = &code
		}
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		if err := writeSessionLabel(SessionDir(dir, id), map[string]string{"hosted": "설계", "manual": "검토", "free": "도우미", "archive": "지난 작업", "treeroot": "트리 루트", "treelinked": "트리 작업"}[id]); err != nil {
			t.Fatal(err)
		}
		src.setPage(id, PageContent{HasBoard: true})
	}
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		seedPostCutoverFloor(t, o)
		o.Config, _ = workflowModeTestBackend(t)
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.noGitBadge = true
		o.Agents = remoteE2EAgents{}
		o.Tracker = &fakeTracker{stores: []TrackerStore{}}
		o.Support = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, 200, map[string]any{"harnesses": []any{}, "tiers": []any{}})
		})
		o.Worktrees = sessionRowWorktrees{{Path: project, Branch: "topic"}, {Path: treeRoot, Branch: "main"}, {Path: treeLinked, Branch: "tree-topic"}}
	})
	bindGalleryShellServices(t, d)
	waitFor(t, "real indexed sessions", func() bool { return len(d.Index().Sessions()) == len(ids) && d.Index().Loaded() })
	// Seed the completed worktree projection, avoiding git subprocesses in this fixture.
	d.rail.mu.Lock()
	d.rail.repos[project] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: project, Branch: "topic"}}}
	d.rail.repos[treeRoot] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: treeRoot, Branch: "main"}, {Path: treeLinked, Branch: "tree-topic"}}}
	d.rail.mu.Unlock()
	classify := func(id string) wsremote.SessionClass {
		if id == "archive" {
			return wsremote.Stopped
		}
		if id == "hosted" {
			return wsremote.AutoWake
		}
		return wsremote.ManualPoll
	}
	stopped, ok := d.Index().Session("archive")
	if !ok || stopped.Lifecycle != SessionStopped || stopped.EndedAt != "" || !stopped.Hosted {
		t.Fatalf("stopped hosted lead fixture: %+v", stopped)
	}
	entry, eligible := d.RemoteSessionDirectory(classify).GetSession("archive")
	if !eligible || entry.Status != "stopped" || entry.DeliveryMode != wsremote.Stopped {
		t.Fatalf("stopped hosted lead missing from address book: %+v eligible=%v", entry, eligible)
	}
	paths := wsmailbox.Paths{}
	persistent, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = persistent.Close() })
	var mu sync.Mutex
	deliveries := []wsremote.Delivery{}
	mail, err := wsremote.Open(dir, wsremote.Options{Classify: classify,
		Enqueue: func(ctx context.Context, del wsremote.Delivery) (bool, error) {
			fresh, e := paths.Store().AdmitRemote(del.Key, del.SessionReplyID, del.Envelope)
			if fresh && e == nil {
				mu.Lock()
				deliveries = append(deliveries, del)
				mu.Unlock()
			}
			return fresh, e
		},
		Finalize: func(_ context.Context, del wsremote.Delivery) error { return paths.Store().FinalizeRemote(del.Key) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mail.Close() })
	for _, id := range []string{"hosted", "manual", "archive"} {
		if err = mail.SetBinding(id, wsremote.RemoteBound); err != nil {
			t.Fatal(err)
		}
	}
	store, err := openFixtureBridgeStore(t, filepath.Join(dir, wsremote.BridgeDBName), wsremote.BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: "acceptance-host-token"})
	if err != nil {
		t.Fatal(err)
	}
	relayHTTP := httptest.NewServer(relay)
	t.Cleanup(func() { _ = relay.Close(); relayHTTP.Close() })
	bridge, err := wsremote.NewBridge(wsremote.BridgeOptions{Store: store, Mailbox: mail, Directory: d.RemoteSessionDirectory(classify),
		CFDeploy: wsremote.CFDeployOptions{WorkDir: t.TempDir(), Commands: &remoteE2ECommands{}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.SetRemoteBridge(bridge)
	t.Cleanup(func() { d.SetRemoteBridge(nil); _ = bridge.Close() })
	// A second independent host lets the desktop exercise a real remote-PC
	// directory alongside its local host, without replacing its own identity.
	peerDir := t.TempDir()
	peerMail, err := wsremote.Open(peerDir, wsremote.Options{Classify: classify})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peerMail.Close() })
	for _, id := range []string{"hosted", "manual", "archive"} {
		if err = peerMail.SetBinding(id, wsremote.RemoteBound); err != nil {
			t.Fatal(err)
		}
	}
	peerStore, err := openFixtureBridgeStore(t, filepath.Join(peerDir, wsremote.BridgeDBName), wsremote.BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peerStore.Close() })
	peerConfig := peerStore.ServeConfig()
	peerConfig.TransportKind = wsremote.TransportDirectRelayWS
	peerConfig.RelayURL = relayHTTP.URL
	peerConfig.HostToken = "acceptance-host-token"
	if err = peerStore.SetHostName("원격 PC"); err != nil {
		t.Fatal(err)
	}
	if err = peerStore.SetServeConfig(peerConfig); err != nil {
		t.Fatal(err)
	}
	peer, err := wsremote.NewBridge(wsremote.BridgeOptions{Store: peerStore, Mailbox: peerMail, Directory: d.RemoteSessionDirectory(classify)})
	if err != nil {
		t.Fatal(err)
	}
	if err = peer.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	peerPair, err := peer.CreatePairing(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Control only the session side of the real mailbox seam. No browser API or
	// relay route is intercepted; replies and receipts enter through real hooks.
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		snapshot := append([]wsremote.Delivery{}, deliveries...)
		mu.Unlock()
		if r.Method == "GET" {
			_ = json.NewEncoder(w).Encode(snapshot)
			return
		}
		var req struct {
			EventID string
			Action  string
			Text    string
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "invalid control", 400)
			return
		}
		var found *wsremote.Delivery
		for i := range snapshot {
			if snapshot[i].EventID == req.EventID {
				found = &snapshot[i]
				break
			}
		}
		if found == nil {
			http.Error(w, "delivery not found", 404)
			return
		}
		var e error
		switch req.Action {
		case "claim":
			e = mail.Claimed(found.SessionReplyID, []wsmailbox.Envelope{found.Envelope})
		case "reply":
			e = mail.SendReply(found.SessionReplyID, found.Handle, req.Text)
		case "end":
			e = mail.Submitted(found.SessionReplyID, []wsmailbox.Envelope{found.Envelope})
			if e == nil {
				e = mail.EndTurn(found.SessionReplyID)
			}
		default:
			http.Error(w, "unknown control", 400)
			return
		}
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	}))
	t.Cleanup(control.Close)
	repo, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	site := filepath.Join(repo, "site", "remote")
	// app.mjs is gitignored and only the site target emits it.
	if _, err = os.Stat(filepath.Join(site, "app.mjs")); os.IsNotExist(err) {
		build := exec.Command("node", filepath.Join(repo, "agents-plugin-tool", "frontend", "build.mjs"), "--target=site")
		if out, buildErr := build.CombinedOutput(); buildErr != nil {
			t.Fatalf("build site/remote/app.mjs: %v\n%s", buildErr, out)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	static := httptest.NewServer(http.FileServer(http.Dir(site)))
	t.Cleanup(static.Close)
	mockURL := ""
	if visual := os.Getenv("WS_REMOTE_VISUAL_DIR"); visual != "" {
		abs, e := filepath.Abs(visual)
		if e != nil {
			t.Fatal(e)
		}
		rel, e := filepath.Rel(repo, abs)
		if e != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			t.Fatal("visual captures must be outside the repository")
		}
		mock := httptest.NewServer(http.FileServer(http.Dir(filepath.Join(repo, "ai-docs/assets/mockups/261205/remote-chat-tablet-mobile"))))
		t.Cleanup(mock.Close)
		mockURL = mock.URL
	}
	config, _ := json.Marshal(map[string]string{"base": endpointURL(d.Endpoint(), ""), "relay": relayHTTP.URL, "control": control.URL, "mobile": static.URL, "mockup": mockURL, "peer_pair": peerPair.PairURI})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/remote-chat-e2e.browser.cjs", string(config))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("live remote chat acceptance: %v", err)
	}
}
