//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Exercise the shared fullscreen host through real board and conversation frames.
func TestWSViewMermaidFullscreenBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	wsdevassets.Revert()
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	const id = "mermaidfullscreen"
	const view = `<ws:view>
<v:card title="Outside target">Surrounding document content stays inline.</v:card>
<v:mermaid title="Other diagram" height="240">
flowchart LR
 X-->Y
 <v:node for="X" title="Other node">Unrelated diagram detail.</v:node>
</v:mermaid>
<v:mermaid title="Fullscreen target" height="320">
flowchart LR
 A-->B
 <v:node for="A" title="Target Alpha">Interactive Alpha detail.</v:node>
 <v:node for="B" title="Target Beta">Interactive Beta detail.</v:node>
</v:mermaid>
</ws:view>`
	register(t, f.dir, id, f.project, time.Now())
	writeSnapshot(t, f.dir, id, &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
	})
	st := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{
		Name: "Fullscreen", Body: "The panel contains two independent diagrams.",
		Entries: []wswhiteboard.Entry{{ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel,
			PanelID: "p1", Recap: "Interactive Mermaid", Text: view}},
	}}}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{
		Layout: wswhiteboard.LayoutFull, ReplyID: id,
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.boards[id] = st
	f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: board,
		References: wswhiteboard.NewReferenceLookup(st), BoardTargets: BoardNavigationTargets(st)})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: "Inspect the interactive diagram"},
		{Kind: wslive.RingReply, Text: view},
	}); err != nil {
		t.Fatal(err)
	}
	const nextID = "fullscreenempty"
	register(t, f.dir, nextID, f.project, time.Now())
	writeSnapshot(t, f.dir, nextID, &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
	})
	f.src.setPage(nextID, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "Replacement board without diagrams")})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, nextID)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: "Navigate away from the diagram"},
		{Kind: wslive.RingReply, Text: "Replacement conversation without diagrams"},
	}); err != nil {
		t.Fatal(err)
	}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
	})
	f.base = endpointURL(f.d.Endpoint(), "")
	wstestutil.Wait(t, "fullscreen session indexed", func() (bool, string) {
		_, ok := f.d.Index().Session(id)
		_, next := f.d.Index().Session(nextID)
		return ok && next && f.d.Index().Loaded(), "both fullscreen sessions and initial index refresh completed"
	})
	artifacts := os.Getenv("WS_VIEW_FULLSCREEN_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	if !filepath.IsAbs(artifacts) {
		t.Fatal("WS_VIEW_FULLSCREEN_ARTIFACTS must be absolute")
	}
	if err := os.MkdirAll(artifacts, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/ws-view-fullscreen.browser.cjs", f.base, artifacts).CombinedOutput()
	t.Log(string(out))
	if writeErr := os.WriteFile(filepath.Join(artifacts, "browser.log"), out, 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil {
		t.Fatalf("ws:view Mermaid fullscreen Chromium acceptance: %v (artifacts %s)", err, artifacts)
	}
}
