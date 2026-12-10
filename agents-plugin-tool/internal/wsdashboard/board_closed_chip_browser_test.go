//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestBoardClosedPageChipBrowser covers the closed-page fallback when the
// initial board has neither the destination nor an inert history shortcut.
// Only owned source content is synthetic; paging, history mounting and chip
// navigation run through the daemon and the browser's production scripts.
func TestBoardClosedPageChipBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: browser subprocess")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	wsdevassets.Revert()
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	st := &wswhiteboard.State{}
	apply := func(text string) {
		t.Helper()
		if _, problems := wswhiteboard.Apply(st, text, wswhiteboard.Env{Now: time.Now()}); len(problems) != 0 {
			t.Fatalf("fixture Apply: %v", problems)
		}
	}
	apply(`<wb:topic name="destination"><wb:panel name="archive" recap="Archived target">Closed page target</wb:panel><wb:close result="Done"/></wb:topic>`)
	target := st.Topics[0].Entries[0]
	// The oldest destination requires two subsequent pages, catching a retry
	// that loads only one page as well as a missing closed-page fallback.
	for i := 0; i < 2*wswhiteboard.ClosedCap; i++ {
		apply(fmt.Sprintf(`<wb:topic name="archive%d"><wb:log>Archived %d</wb:log><wb:close result="Done"/></wb:topic>`, i, i))
	}
	apply(`<wb:topic name="source"><wb:reply panel="` + target.PanelID + `">CLOSED-PAGE-CHIP</wb:reply></wb:topic>`)
	chip := st.Topics[len(st.Topics)-1].Entries[0]
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"})
	// A paginated response need not advertise omitted topics as deferred
	// history. Retain the real cursor while excluding that alternative route,
	// so the closed-page fallback itself must fetch and mount the destination.
	view.DeferredTopics = nil
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	f.src.mu.Lock()
	f.src.boards["livesession"] = st
	f.src.mu.Unlock()
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: st.Seq, Board: regions})
	f.d.Index().Refresh()
	ids, err := json.Marshal(map[string]string{"panel": target.PanelID, "entry": target.ID, "chip": chip.ID})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/board-closed-chip.browser.cjs", f.base, string(ids)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium closed-page chip acceptance: %v", err)
	}
}
