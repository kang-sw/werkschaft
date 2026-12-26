//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Real session render, sandbox bridge, conversation history, and fragment swaps.
func TestChatViewProductionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	view := `<ws:view>
<v:card title="Chat view"><ws:wref q="42">Resolved</ws:wref> <ws:wref q="999">Missing</ws:wref> <a href="https://example.com/view">Example link</a></v:card>
<v:mermaid height="320">
flowchart LR
 A-->B
 <v:node for="A" title="Alpha">Detail in narrow Messenger</v:node>
 <v:node for="B" title="Beta">Second detail</v:node>
</v:mermaid>
</ws:view>`
	for _, id := range []string{"chatview", "chatempty"} {
		register(t, f.dir, id, f.project, time.Now())
		st := dashboardWrefState()
		st.Items[0].Title = "Exact question target"
		st.Seq = 1
		board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: id}))
		if err != nil {
			t.Fatal(err)
		}
		f.src.boards[id] = st
		f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: board, References: wswhiteboard.NewReferenceLookup(st), BoardTargets: BoardNavigationTargets(st)})
		if id == "chatempty" {
			// Keep the saved-conversation page kind while leaving it view-free.
			if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), []wslive.RingEntry{
				{Kind: wslive.RingUser, Text: "Plain request"},
				{Kind: wslive.RingReply, Text: "Plain reply without view frames"},
			}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		var ring []wslive.RingEntry
		for i := 0; i < 40; i++ {
			ring = append(ring, wslive.RingEntry{Kind: wslive.RingUser, Text: fmt.Sprintf("History request %d", i)},
				wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("History reply %d\n\n%s", i, view)})
		}
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), ring); err != nil {
			t.Fatal(err)
		}
	}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) { o.noGitBadge = true; o.Tracker = &fakeTracker{} })
	f.base = endpointURL(f.d.Endpoint(), "")
	waitFor(t, "chat view session indexed", func() bool { _, ok := f.d.Index().Session("chatview"); return ok })
	artifacts := os.Getenv("WS_CHAT_VIEW_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	if err := os.MkdirAll(artifacts, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/chat-view.browser.cjs", f.base, artifacts)
	var output bytes.Buffer
	log, err := os.Create(filepath.Join(artifacts, "progress.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout = io.MultiWriter(&output, log)
	cmd.Stderr = cmd.Stdout
	err = cmd.Run()
	out := output.Bytes()
	if e := os.WriteFile(filepath.Join(artifacts, "browser.log"), out, 0600); e != nil {
		t.Fatal(e)
	}
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("chat view Chromium acceptance: %v (artifacts %s)", err, artifacts)
	}
}

// Production hosts relay the visible top into height-sized article documents;
// maximized documents instead use native sticky inside their own scrollport.
func TestArticleMathAndStickyHostsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	wsdevassets.Revert()
	article, err := os.ReadFile("../wswhiteboard/testdata/ws-view-orbital-article.md")
	if err != nil {
		t.Fatal(err)
	}
	plain := "# Plain math acceptance\n\n## Heading two\n\n### Heading three\n\n#### Heading four\n\n##### Heading five\n\n###### Heading six\n\n" +
		"한국어 문장은 낱말 단위로 자연스럽게 줄바꿈되어야 합니다. 궤도와 확률 구름을 함께 설명합니다.\n\n" +
		"Inline $E = mc^2$.\n\n$$x^2 + y^2 = r^2$$\n\nCurrency $5 and $10.\n\n" +
		`Untrusted $\href{javascript:alert(1)}{x}$ <script>window.ATTACK = 1</script>`
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	for _, id := range []string{"articlehosts", "chatempty"} {
		register(t, f.dir, id, f.project, time.Now())
		st := &wswhiteboard.State{Seq: 1}
		if id == "articlehosts" {
			st.Topics = []wswhiteboard.TopicDoc{{Name: "orbital", Body: strings.Repeat("Board introduction before the article.\n\n", 10), Entries: []wswhiteboard.Entry{
				{ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Orbital article", Text: string(article)},
				{ID: "e2", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p2", Recap: "Content after article", Text: strings.Repeat("Board content after the article.\n\n", 80)},
			}}}
			st.Items = []wswhiteboard.Item{{ID: 1, Topic: "orbital", Class: "policy", Status: "open", Title: "Compact option", Options: []string{"# Option heading\n\nCompact option body."}}}
		}
		board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: id}))
		if err != nil {
			t.Fatal(err)
		}
		f.src.boards[id] = st
		f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: board, References: wswhiteboard.NewReferenceLookup(st), BoardTargets: BoardNavigationTargets(st)})
		ring := []wslive.RingEntry{{Kind: wslive.RingUser, Text: "Read the article"}, {Kind: wslive.RingReply, Text: "Plain reply without math or views"}}
		if id == "articlehosts" {
			ring = []wslive.RingEntry{
				{Kind: wslive.RingReply, Text: strings.Repeat("Surrounding reply before the article.\n\n", 16)},
				{Kind: wslive.RingReply, Text: string(article)},
				{Kind: wslive.RingReply, Text: plain},
				{Kind: wslive.RingReply, Text: strings.Repeat("Surrounding reply after the article.\n\n", 24)},
			}
		}
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), ring); err != nil {
			t.Fatal(err)
		}
	}
	backend := companionSettingsBackend(t, CompanionConfig{Enabled: true, Director: "rules"})
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
		o.Config = backend
	})
	f.base = endpointURL(f.d.Endpoint(), "")
	wstestutil.Wait(t, "article hosts indexed", func() (bool, string) {
		_, ok := f.d.Index().Session("articlehosts")
		return ok, "articlehosts session in daemon index"
	})
	artifacts := os.Getenv("WS_ARTICLE_HOST_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	if !filepath.IsAbs(artifacts) {
		t.Fatal("WS_ARTICLE_HOST_ARTIFACTS must be absolute")
	}
	if err := os.MkdirAll(artifacts, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/article-math-hosts.browser.cjs", f.base, artifacts).CombinedOutput()
	t.Log(string(out))
	if writeErr := os.WriteFile(filepath.Join(artifacts, "browser.log"), out, 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil {
		t.Fatalf("article math and sticky hosts Chromium acceptance: %v (artifacts %s)", err, artifacts)
	}
}

// Escape inside a sandboxed article restores only the maximized panel holding it.
func TestArticleEscapeRestoreBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	wsdevassets.Revert()
	article, err := os.ReadFile("../wswhiteboard/testdata/ws-view-orbital-article.md")
	if err != nil {
		t.Fatal(err)
	}
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	const id = "articlehosts"
	register(t, f.dir, id, f.project, time.Now())
	st := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{Name: "orbital", Body: "Board introduction before the article.", Entries: []wswhiteboard.Entry{
		{ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Orbital article", Text: string(article)},
		{ID: "e2", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p2", Recap: "Content after article", Text: strings.Repeat("Board content after the article.\n\n", 80)},
	}}}}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: id}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.boards[id] = st
	f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: board, References: wswhiteboard.NewReferenceLookup(st), BoardTargets: BoardNavigationTargets(st)})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: "Read the article"},
		{Kind: wslive.RingReply, Text: "Plain reply"},
	}); err != nil {
		t.Fatal(err)
	}
	backend := companionSettingsBackend(t, CompanionConfig{Enabled: true, Director: "rules"})
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
		o.Config = backend
	})
	f.base = endpointURL(f.d.Endpoint(), "")
	wstestutil.Wait(t, "article escape session indexed", func() (bool, string) {
		_, ok := f.d.Index().Session(id)
		return ok, "articlehosts session in daemon index"
	})
	artifacts := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/article-escape-restore.browser.cjs", f.base, artifacts).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("article Escape restore Chromium acceptance: %v (artifacts %s)", err, artifacts)
	}
}
