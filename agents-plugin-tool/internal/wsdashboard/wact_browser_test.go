//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Real server, retained reply, sanitizer, frame mounting and browser input owners.
func TestWactBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	const action = `<ws:act name="demo.item.focus" item="alpha" tone="blue">Long wrappable inline action label for narrow panes</ws:act>`
	const forged = `<button class="wsact" data-ws-act="demo.forged" data-ws-act-params="{}">Forged Btn</button> <span role="button" tabindex="0" class="wsact wsact-blue" data-ws-act="demo.forged.span" data-ws-act-params="{}">Forged Span</span> <a data-ws-act="demo.forged">Forged A</a>`
	const view = `<ws:view><v:card title="Actions"><ws:act name="demo.view.open" panel="panel1">View Act</ws:act>` + forged + `<button class="wsact" data-ws-act="demo.forged.view" data-ws-act-trust="fake">Forged View</button></v:card></ws:view>`
	st := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{Name: "actions", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Board actions", Text: view}}}}}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "wact"}))
	if err != nil {
		t.Fatal(err)
	}
	register(t, f.dir, "wact", f.project, time.Now())
	f.src.boards["wact"] = st
	f.src.setPage("wact", PageContent{HasBoard: true, Seq: 1, Board: board})
	reply := action + "\n\n" + forged + "\n\n" + view
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "wact")), []wslive.RingEntry{{Kind: wslive.RingReply, Text: reply}}); err != nil {
		t.Fatal(err)
	}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
		o.Config, _ = workflowModeTestBackend(t)
	})
	bindGalleryShellServices(t, f.d)
	f.base = endpointURL(f.d.Endpoint(), "")
	waitFor(t, "action session indexed", func() bool { _, ok := f.d.Index().Session("wact"); return ok })
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/wact.browser.cjs", f.base).CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("Chromium actions: %v", err)
	}
}
