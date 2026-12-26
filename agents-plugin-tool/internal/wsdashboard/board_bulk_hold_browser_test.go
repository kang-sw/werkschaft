//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardBulkHoldBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	boards := map[string]*wswhiteboard.BoardDB{}
	for _, theme := range []string{"dark", "light"} {
		boards[theme] = newTestBoardDB(t, `<wb:topic name="A"><wb:body>`+strings.Repeat("Context paragraph.<br/><br/>", 80)+`</wb:body><wb:add class="policy"><wb:title>Policy</wb:title><wb:option>Yes</wb:option></wb:add><wb:add class="check"><wb:title>Check</wb:title></wb:add><wb:add class="policy"><wb:title>Draft</wb:title><wb:option>Yes</wb:option></wb:add></wb:topic><wb:topic name="B"><wb:add class="policy"><wb:title>Gallery</wb:title><wb:option>Yes</wb:option></wb:add></wb:topic><wb:topic name="C"><wb:add class="policy"><wb:title>Folded</wb:title><wb:option>Yes</wb:option></wb:add></wb:topic><wb:topic name="D"><wb:add class="policy"><wb:title>Filtered</wb:title><wb:option>Yes</wb:option></wb:add><wb:state value="waiting"/></wb:topic><wb:topic name="E"><wb:add class="policy"><wb:title>Virtual</wb:title><wb:option>Yes</wb:option></wb:add></wb:topic><wb:topic name="F"><wb:add class="technical"><wb:title>Closed details ack</wb:title></wb:add></wb:topic>`+
			// G is ask-free scroll runway: the open-question dock keeps A's asks on
			// screen while A is in view, so the capsule check scrolls A wholly away.
			`<wb:topic name="G"><wb:body>`+strings.Repeat("Trailing context paragraph.<br/><br/>", 80)+`</wb:body></wb:topic>`)
	}
	_, base, _ := startHoldDaemonFixture(t, boards)
	f, root, _ := worktreePageFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/board-bulk-hold.browser.cjs", base, f.base, root)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("bulk hold Chromium acceptance: %v", err)
	}
	for theme, b := range boards {
		_, _, held := b.SnapshotWithHolds()
		if !reflect.DeepEqual(held, []int{1, 2, 3, 4, 5, 6, 7, 8}) {
			t.Fatalf("%s final persisted holds: %v", theme, held)
		}
	}
}
