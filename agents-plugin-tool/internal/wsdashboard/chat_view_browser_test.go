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

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Real session render, sandbox bridge, conversation history, and fragment swaps.
func TestChatViewProductionBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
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
