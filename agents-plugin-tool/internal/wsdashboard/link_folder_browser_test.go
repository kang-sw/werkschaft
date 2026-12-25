//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestLinkFolderBrowser drives folder vs file file-link probing, explorer
// reveal, context menu filtering, ~/ path handling, the verified local
// owner's preview and new-tab access to formerly protected ~/.ssh files, and
// the 404 gone preview state against a fixture daemon in Chromium.
func TestLinkFolderBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" && runtime.GOOS == "darwin" {
		if origHome := os.Getenv("HOME"); origHome != "" {
			cached := filepath.Join(origHome, "Library", "Caches", "ms-playwright")
			if info, err := os.Stat(cached); err == nil && info.IsDir() {
				t.Setenv("PLAYWRIGHT_BROWSERS_PATH", cached)
			}
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	project := t.TempDir()
	for path, body := range map[string]string{
		filepath.Join(project, "docs", "guide", "intro.md"): "# Project Guide\nHello project guide\n",
		filepath.Join(home, "notes", "sub", "readme.md"):    "# Tilde Sub\nHello tilde folder\n",
		filepath.Join(home, "tilde-doc.md"):                 "# Tilde Doc\nHello tilde file\n",
		filepath.Join(home, ".ssh", "id_rsa"):               "FAKE-SSH-PRIVATE-KEY\n",
		filepath.Join(home, ".ssh", "secret.html"):          "<!doctype html><title>Secret</title><h1>Secret</h1>\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HOME", home)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	wsdevassets.Revert()

	f := &pageFixture{dir: t.TempDir(), project: project, src: newPageFake()}
	register(t, f.dir, "linkdir", project, time.Now())
	st := &wswhiteboard.State{
		Seq:    1,
		Topics: []wswhiteboard.TopicDoc{{Name: "links", Entries: []wswhiteboard.Entry{{ID: "e1", Text: "Board active"}}}},
	}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "linkdir"}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.boards["linkdir"] = st
	f.src.setPage("linkdir", PageContent{HasBoard: true, Seq: 1, Board: board})

	missingPath := filepath.Join(t.TempDir(), "missing-outside.txt")
	reply := strings.Join([]string{
		"[In-root folder](docs/guide)",
		"[Tilde folder](~/notes/sub)",
		"[Tilde home](~/)",
		"[Tilde file](~/tilde-doc.md)",
		"[Protected key](~/.ssh/id_rsa)",
		"[Protected html](~/.ssh/secret.html)",
		"[Missing outside](" + missingPath + ")",
	}, "\n\n")
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "linkdir")), []wslive.RingEntry{{Kind: wslive.RingReply, Text: reply}}); err != nil {
		t.Fatal(err)
	}

	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) { o.noGitBadge = true; o.Tracker = &fakeTracker{} })
	f.base = endpointURL(f.d.Endpoint(), "")
	waitFor(t, "linkdir session indexed", func() bool { _, ok := f.d.Index().Session("linkdir"); return ok })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/link-folder.browser.cjs", f.base, "linkdir").CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("Chromium link folder browser test: %v", err)
	}
}
