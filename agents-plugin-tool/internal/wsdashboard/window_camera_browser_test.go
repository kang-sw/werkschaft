//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestWindowCameraBrowser drives the status-bar window camera (ticket
// 261212) in Chromium against the real dashboard bundle with a test-only
// Desktop host mock: wide and compact placement right of #gear, the
// no-session and older-host states, picker keyboard and cancellation, the
// outer modal over settings, shortcut focus and titlebar drag regions,
// exact main and secondary crops, pinned Apply with lost and late replies,
// the frozen overlay (draw, Step 2 annotation
// drawing/erasing/undo-redo/clear/theme contrast, adjust move/resize, back to
// edit, note retention, refused Apply and real protected Apply/persistence), no
// camera writes before Apply or through cancel/re-arm with ordinary prose,
// footer fit against the
// real right telemetry in every shipped language, Esc and close-button
// release, reload cancellation, the live-receiver gate (board-only and
// history routes, swap and receiver loss), direct-owner opaque preview
// snapshots through scaled session frames with stale bounds/navigation
// rejection, and the held recovery UI. Set
// WS_CAMERA_SHOT_DIR to keep screenshots (never committed).
func TestWindowCameraBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{
		"layout", "fit", "order", "text", "owner", "nosession", "older", "picker",
		"flow", "annotate", "escape", "reload", "receiver", "recovery", "full",
		"modal", "secondary", "lostack", "lateack", "copy", "resize",
	} {
		t.Run(scenario, func(t *testing.T) {
			f := startPageFixture(t)
			writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
			f.d.snapshots.Invalidate(f.dir, "livesession")
			if scenario == "resize" {
				// A second live session: a warm swap needs two pages of one kind.
				register(t, f.dir, "livepeer", f.project, time.Now())
				f.src.setPage("livepeer", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "peer board")})
				writeSnapshot(t, f.dir, "livepeer", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
				f.d.Index().Refresh()
				wstestutil.Wait(t, "livepeer in the index", func() (bool, string) {
					_, ok := f.d.Index().Session("livepeer")
					return ok, "waiting for the peer session"
				})
			}
			if scenario == "receiver" {
				// An offline session with saved history (!live, !worktree -> data-mode="history").
				register(t, f.dir, "histsession", f.project, time.Now().Add(-time.Hour))
				f.src.setPage("histsession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "archived history board")})
				if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "histsession")), []wslive.RingEntry{
					{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "saved history prompt"},
				}); err != nil {
					t.Fatal(err)
				}
				f.d.Index().Refresh()
				wstestutil.Wait(t, "histsession in the index", func() (bool, string) {
					_, ok := f.d.Index().Session("histsession")
					return ok, "waiting for saved history"
				})
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			out, err := exec.CommandContext(ctx, node, "testdata/window-camera.browser.cjs", f.base, scenario).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium window camera %s: %v", scenario, err)
			}
		})
	}
}
