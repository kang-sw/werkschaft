//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

func TestRailFolderDropBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)

	home := t.TempDir()
	for _, name := range []string{
		"HOME",
		"XDG_CONFIG_HOME",
		"XDG_CACHE_HOME",
		"XDG_DATA_HOME",
		"XDG_STATE_HOME",
		"CODEX_HOME",
		"CLAUDE_CONFIG_DIR",
		"WS_CACHE_ROOT",
	} {
		t.Setenv(name, filepath.Join(home, name))
	}
	wsdevassets.Revert()

	dir := t.TempDir()
	workspacesFile := filepath.Join(dir, "dashboard", "workspaces.json")
	stats := &streamStats{}
	broker := newBroker(stats)
	broker.after = func(time.Duration, func()) {}

	// The daemon answers with symlink-resolved paths; macOS TMPDIR sits under /var -> /private/var.
	base := wstestutil.CanonicalTempDir(t)
	const fillerCount = 24
	fillerDirs := make([]string, fillerCount)
	for i := range fillerDirs {
		fillerDirs[i] = mkDir(t, filepath.Join(base, fmt.Sprintf("%02d-filler-ws", i)))
	}

	repoRoot := mkDir(t, filepath.Join(base, "zz-target-repo"))
	gitRun(t, base, "init", "-q", repoRoot)
	gitRun(t, repoRoot, "config", "user.email", "test@example.com")
	gitRun(t, repoRoot, "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repoRoot, "README.md"), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repoRoot, "add", "README.md")
	gitRun(t, repoRoot, "commit", "-q", "-m", "initial")

	linkedWt := filepath.Join(base, "zz-target-wt")
	gitRun(t, repoRoot, "worktree", "add", "-q", "-b", "feat/dropped-wt", linkedWt)
	plainDir := mkDir(t, filepath.Join(base, "zz-plain-folder"))

	// Determine the main branch name (main or master depending on git defaults).
	headBytes, err := exec.Command("git", "-C", repoRoot, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	headOut := strings.TrimSpace(string(headBytes))
	if headOut == "" {
		headOut = "main"
	}

	d := &Daemon{
		dir:         dir,
		log:         io.Discard,
		stats:       stats,
		broker:      broker,
		index:       NewIndex(IndexOptions{Dir: dir, Source: newFakeSource()}),
		layout:      openRailLayoutStore(dir),
		workspaces:  openWorkspaceStore(workspacesFile),
		wsAdmission: openWorkspaceAdmissionStore(WorkspaceAdmissionFilePath(workspacesFile)),
		pathHost:    daemonPathHost(),
	}
	readRepoFn := func(repo string, _ []Registration) (RepoWorktrees, error) {
		if samePath(repo, repoRoot) {
			return RepoWorktrees{
				Worktrees: []RepoWorktree{
					{Path: repoRoot, Branch: headOut},
					{Path: linkedWt, Branch: "feat/dropped-wt"},
				},
			}, nil
		}
		return RepoWorktrees{}, nil
	}
	d.rail = newRailLister(readRepoFn, nil, make(chan struct{}))
	d.rail.admission = newRailAdmissionTracker(d.layout)

	for _, p := range fillerDirs {
		if _, err := d.workspaces.add(p, false); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	reg0 := register(t, dir, "fixturesess", fillerDirs[0], now)
	reg0.Harness = "claude"
	if err := WriteRegistration(dir, reg0); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, dir, "fixturesess", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "claude",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})

	reg1 := register(t, dir, "fillersess01", fillerDirs[1], now.Add(-2*time.Minute))
	reg1.Harness = "codex"
	if err := WriteRegistration(dir, reg1); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, dir, "fillersess01", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "codex",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})

	d.index.Refresh()
	d.index.Settle()

	var mu sync.Mutex
	dropCalls := 0
	conns := map[*websocket.Conn]bool{}
	const defaultLang = "ko"

	renderRail := func(lang string) renderedRegion {
		r, err := renderRailRegion(d.railView(d.pagesIn(lang)), lang)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	sendRail := func(lang string) {
		r := renderRail(lang)
		for c := range conns {
			_ = websocket.JSON.Send(c, map[string]any{
				"event": "region",
				"data": map[string]any{
					"name": "rail",
					"hash": r.Hash,
					"html": r.HTML,
				},
			})
		}
	}

	makeSessionView := func(lang, theme string) SessionView {
		return SessionView{
			ReplyID:     "fixturesess",
			ProjectName: filepath.Base(fillerDirs[0]),
			Project:     fillerDirs[0],
			Harness:     "claude",
			Adapter:     true,
			Live:        true,
			Lang:        lang,
			Theme:       theme,
		}
	}

	serveShell := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		lang := r.URL.Query().Get("lang")
		if lang == "" {
			lang = defaultLang
		}
		theme := r.URL.Query().Get("theme")
		if theme != "light" && theme != "dark" {
			theme = "dark"
		}
		view := makeSessionView(lang, theme)
		frameSrc := "/s/fixturesess?frame=1&lang=" + lang + "&theme=" + theme
		page, err := renderShellPage(shellPageData{
			Lang:    lang,
			Theme:   theme,
			SysOpen: true,
			RID:     "fixturesess",
			Src:     frameSrc,
			Title:   "Rail folder drop fixture",
			regions: regionSet{regionRail: renderRail(lang)},
		}, &view)
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, page)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			serveShell(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"entries":[],"memos":[],"writable":true}`)
	})
	mux.HandleFunc("/s/fixturesess", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("frame") != "1" {
			serveShell(w, r)
			return
		}
		lang := r.URL.Query().Get("lang")
		if lang == "" {
			lang = defaultLang
		}
		theme := r.URL.Query().Get("theme")
		if theme != "light" && theme != "dark" {
			theme = "dark"
		}
		view := makeSessionView(lang, theme)
		regions, err := renderSessionRegions(view, nil)
		if err != nil {
			t.Fatal(err)
		}
		page, err := renderSessionPageData(sessionPageData{
			SessionView: view,
			SysOpen:     true,
			Frame:       true,
			Kind:        "session",
			regions:     regions,
		})
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, page)
	})
	mux.Handle("/s/fixturesess/events", websocket.Handler(func(c *websocket.Conn) {
		defer c.Close()
		for {
			var incoming string
			if websocket.Message.Receive(c, &incoming) != nil {
				return
			}
		}
	}))
	mux.HandleFunc("/s/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/s/fixturesess/") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{}`)
			return
		}
		d.handleSessionRoutes(w, r)
	})
	mux.HandleFunc("/rail/workspaces/drop", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		dropCalls++
		mu.Unlock()
		d.handleWorkspaceDrop(w, r)
	})
	mux.Handle(railEventsRoute, websocket.Handler(func(c *websocket.Conn) {
		mu.Lock()
		conns[c] = true
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(conns, c)
			mu.Unlock()
			c.Close()
		}()
		for {
			var incoming string
			if websocket.Message.Receive(c, &incoming) != nil {
				return
			}
		}
	}))
	mux.HandleFunc("/fixture-control", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		lang := r.URL.Query().Get("lang")
		if lang == "" {
			lang = defaultLang
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("op") {
		case "drop-calls":
			_ = json.NewEncoder(w).Encode(map[string]any{"dropCalls": dropCalls})
		case "reset-drop-calls":
			dropCalls = 0
			_ = json.NewEncoder(w).Encode(map[string]any{"dropCalls": dropCalls})
		case "reset-repo":
			d.rail.mu.Lock()
			delete(d.rail.repos, repoRoot)
			d.rail.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		case "swap", "swap-workspaces":
			d.layout.mu.Lock()
			d.layout.gen++
			gen := d.layout.gen
			d.layout.mu.Unlock()
			sendRail(lang)
			_ = json.NewEncoder(w).Encode(map[string]any{"gen": gen})
		case "swap-worktrees":
			repo := d.rail.readRepo(repoRoot, nil)
			d.rail.mu.Lock()
			d.rail.repos[repoRoot] = repo
			d.rail.mu.Unlock()
			d.layout.mu.Lock()
			d.layout.gen++
			gen := d.layout.gen
			d.layout.mu.Unlock()
			sendRail(lang)
			_ = json.NewEncoder(w).Encode(map[string]any{"gen": gen, "worktreeCount": len(repo.Entries)})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"repoRoot":    repoRoot,
				"linkedWt":    linkedWt,
				"plainDir":    plainDir,
				"dropCalls":   dropCalls,
				"fillerCount": fillerCount,
			})
		}
	})

	server := httptest.NewServer(mux)
	defer server.Close()
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		for c := range conns {
			c.Close()
		}
	}()

	shots := os.Getenv("WS_RAIL_DROP_SHOTS_DIR")
	if shots == "" {
		shots = t.TempDir()
	}
	if err := os.MkdirAll(shots, 0755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/rail-folder-drop.browser.cjs", server.URL, shots)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("rail folder drop browser: %v", err)
	}

	pngMagic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	for _, name := range []string{"overlay-dark.png", "overlay-light.png"} {
		shotPath := filepath.Join(shots, name)
		data, err := os.ReadFile(shotPath)
		if err != nil {
			t.Fatalf("read screenshot %s: %v", name, err)
		}
		if len(data) < len(pngMagic) || !bytes.HasPrefix(data, pngMagic) {
			t.Fatalf("screenshot %s is not a valid PNG (len=%d)", name, len(data))
		}
	}
}
