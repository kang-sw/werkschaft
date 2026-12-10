//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// archiveTrashAgents serves /agents/<id> and POST /agents/<id>/close for
// TestRailArchiveTrashBrowser, updating the real registration and visibility
// sidecar and notifying the index so the SSE rail stream refreshes normally.
type archiveTrashAgents struct {
	dir         string
	failCloseID string
	mu          sync.Mutex
	notify      func(replyID, project string)
	closePosts  []string
}

func (a *archiveTrashAgents) Start(notify func(replyID, project string)) {
	a.mu.Lock()
	a.notify = notify
	a.mu.Unlock()
}

func (a *archiveTrashAgents) InboxChanged(string) {}
func (a *archiveTrashAgents) Close()              {}

func (a *archiveTrashAgents) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	return AgentSessionMeta{Hosted: true, Backend: "claude"}, replyID == "livesess"
}

func (a *archiveTrashAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, AgentRoutePrefix+"/")
		id, action, _ := strings.Cut(rest, "/")
		if !ValidReplyID(id) {
			http.NotFound(w, r)
			return
		}
		writeState := func() {
			hidden, _ := ReadSessionHidden(a.dir, id)
			reg, _ := ReadRegistration(a.dir, id)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":              id,
				"backend":         "claude",
				"status":          "running",
				"can_control":     true,
				"process":         false,
				"hidden":          hidden,
				"ended":           reg.EndedAt != "",
				"model":           "claude-opus-5-5",
				"permission_mode": "auto",
			})
		}
		if r.Method == http.MethodGet && action == "" {
			writeState()
			return
		}
		if r.Method != http.MethodPost || action != "close" {
			http.Error(w, "unknown agent route", http.StatusNotFound)
			return
		}
		a.mu.Lock()
		a.closePosts = append(a.closePosts, id)
		notify := a.notify
		a.mu.Unlock()
		if id == a.failCloseID {
			http.Error(w, "close refused by fixture", http.StatusInternalServerError)
			return
		}
		if err := WriteSessionHidden(a.dir, id, false); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		reg, err := ReadRegistration(a.dir, id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		now := stampFor(time.Now())
		reg.HostStopped, reg.HostExitReason, reg.HeartbeatAt, reg.EndedAt = true, "stop", now, now
		if err := WriteRegistration(a.dir, reg); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if notify != nil {
			notify(id, reg.Project)
		}
		writeState()
	})
}

// TestRailArchiveTrashBrowser verifies the archived popup row hover
// .d-rarchive-trash hold-to-close button in headless Chromium:
//   - hovering an archived popup row reveals the red danger trash button
//     inline inside .dracts alongside .drcopy and .drarch.unarch;
//   - short click, early release, pointer leave, and Escape cancellation send no
//     POST /agents/<id>/close;
//   - holding 1500ms to .d-hold-ready then releasing sends POST /agents/<id>/close
//     and normal SSE rail refresh moves the row from Archive to Deleted;
//   - keyboard Tab focus, Space/Enter short press, Escape/early-keyup cancel,
//     and 1500ms ready-then-release hold behave identically;
//   - a 500 close failure toasts and keeps the row in Archive.
func TestRailArchiveTrashBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if origHome := os.Getenv("HOME"); origHome != "" {
			var cached string
			if runtime.GOOS == "darwin" {
				cached = filepath.Join(origHome, "Library", "Caches", "ms-playwright")
			} else {
				cached = filepath.Join(origHome, ".cache", "ms-playwright")
			}
			if info, statErr := os.Stat(cached); statErr == nil && info.IsDir() {
				t.Setenv("PLAYWRIGHT_BROWSERS_PATH", cached)
			}
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	dir, root := t.TempDir(), t.TempDir()
	project := filepath.Join(root, "devenv")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	src := newPageFake()
	now := time.Now()
	seed := func(id, label string, hidden bool, offset time.Duration) {
		t.Helper()
		at := now.Add(offset)
		reg := Registration{
			ReplyID:        id,
			Project:        project,
			Harness:        "claude",
			Hosted:         true,
			RegisteredAt:   stampFor(at),
			HeartbeatAt:    stampFor(now),
			HostStopped:    true,
			HostExitReason: "stop",
		}
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		if err := writeSessionLabel(SessionDir(dir, id), label); err != nil {
			t.Fatal(err)
		}
		if hidden {
			if err := WriteSessionHidden(dir, id, true); err != nil {
				t.Fatal(err)
			}
		}
		snap := &wslive.Snapshot{
			SchemaVersion: 1,
			ReplyID:       id,
			Adapter:       "claude",
			UpdatedAt:     now.UnixMilli(),
			HeartbeatMs:   3600000,
			Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		}
		writeSnapshot(t, dir, id, snap)
		src.putPage(id, PageContent{})
		src.set(id, SessionData{Fingerprint: at.String(), SnapshotUpdatedAt: at})
	}

	seed("livesess", "Live Lead", false, -10*time.Minute)
	seed("archptr", "Arch Pointer", true, -9*time.Minute)
	seed("archkbd", "Arch Keyboard", true, -8*time.Minute)
	seed("archfail", "Arch Fail", true, -7*time.Minute)

	agents := &archiveTrashAgents{dir: dir, failCloseID: "archfail"}
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.noGitBadge = true
		o.Agents = agents
	})

	base := endpointURL(d.Endpoint(), "")
	if u, err := url.Parse(base); err != nil || u.Port() == "29417" {
		t.Fatal("fixture must use an ephemeral port, never the shared daemon port")
	}

	waitFor(t, "archived trash browser fixture sessions indexed", func() bool {
		_, liveOK := d.Index().Session("livesess")
		p, pOK := d.Index().Session("archptr")
		k, kOK := d.Index().Session("archkbd")
		f, fOK := d.Index().Session("archfail")
		return liveOK && pOK && kOK && fOK && p.Hidden && k.Hidden && f.Hidden
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/rail-archive-trash.browser.cjs", base)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium archive trash acceptance: %v", err)
	}

	agents.mu.Lock()
	posts := slices.Clone(agents.closePosts)
	agents.mu.Unlock()
	if !slices.Equal(posts, []string{"archptr", "archkbd", "archfail"}) {
		t.Errorf("close posts = %v; want [archptr archkbd archfail]", posts)
	}

	for _, id := range []string{"archptr", "archkbd"} {
		hidden, err := ReadSessionHidden(dir, id)
		if err != nil || hidden {
			t.Errorf("%s hidden = %v, %v; want false", id, hidden, err)
		}
		reg, err := ReadRegistration(dir, id)
		if err != nil || reg.EndedAt == "" {
			t.Errorf("%s registration EndedAt = %q, err=%v; want non-empty", id, reg.EndedAt, err)
		}
	}
	if hidden, err := ReadSessionHidden(dir, "archfail"); err != nil || !hidden {
		t.Errorf("archfail hidden = %v, %v; want true after 500 failure", hidden, err)
	}
	if reg, err := ReadRegistration(dir, "archfail"); err != nil || reg.EndedAt != "" {
		t.Errorf("archfail registration EndedAt = %q, err=%v; want empty after 500 failure", reg.EndedAt, err)
	}
}
