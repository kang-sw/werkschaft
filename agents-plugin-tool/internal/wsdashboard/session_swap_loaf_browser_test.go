//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestSessionSwapLoafBrowser checks real task/frame handoffs and cancellation.
// Elapsed LoAF/script/layout values are diagnostics, not scheduler-speed gates.
func TestSessionSwapLoafBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium yield acceptance")
	}
	manager := newTermGoHub(t, filepath.Join(t.TempDir(), wsholder.DirName), 0)
	f := startPageFixture(t, withHolders(manager), func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.terminalShell = termTestShell
	})
	addLivePeer(t, f)
	now := time.Now()
	register(t, f.dir, "liveother", f.project, now)
	writeSnapshot(t, f.dir, "liveother", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000})
	for _, id := range []string{"livesession", "livepeer", "liveother"} {
		state := &wswhiteboard.State{Seq: 1}
		for i := 0; i < 36; i++ {
			state.Topics = append(state.Topics, wswhiteboard.TopicDoc{
				Name: fmt.Sprintf("%s topic %d", id, i), Changed: 1,
				Body: strings.Repeat("A substantial board paragraph to require viewport-first stubs.\n\n", 24),
				Entries: []wswhiteboard.Entry{{ID: fmt.Sprintf("entry-%d", i), Kind: wswhiteboard.EntryPanel,
					PanelID: fmt.Sprintf("panel-%d", i), Recap: "Inline panel", Text: "<p>Hydrated frame</p>"}},
			})
		}
		board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
		if err != nil {
			t.Fatal(err)
		}
		page := f.src.page(id)
		page.HasBoard, page.Board = true, board
		f.src.setPage(id, page)
		var entries []wslive.RingEntry
		for i := 0; i < 90; i++ {
			entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply,
				Text: fmt.Sprintf("%s history %d\n\n%s\n\n```mermaid\ngraph TD; A-->B;\n```\n\n$$x^2 + y^2$$", id, i, strings.Repeat("History paragraph. ", 30))})
		}
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), entries); err != nil {
			t.Fatal(err)
		}
	}
	f.d.Index().Refresh()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/session-swap-loaf.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium session-swap slicing: %v", err)
	}
}
