//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestBoardFrameResidencyBrowser drives a tall open topic whose every latest
// panel renders open (each a sandboxed document frame) on a board-only page:
// the first history window is bounded, a never-measured placeholder reserves
// its band (--wb-frame-reserve), once every panel is loaded only the frames
// near the view mount, and scrolling to a far panel mounts its frame
// (dashboard-frames.js frameOwnNear).
func TestBoardFrameResidencyBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	st := &wswhiteboard.State{}
	day := time.Now().Add(-time.Hour)
	const panels = 16
	var lines strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&lines, "- residency line %d\n", i)
	}
	// One batch: the history window keeps older batches behind gaps, so all
	// panels share the latest row and its frames are the residency's alone.
	var cmd strings.Builder
	cmd.WriteString(`<wb:topic name="tall" label="Tall topic">`)
	for i := 0; i < panels; i++ {
		fmt.Fprintf(&cmd, `<wb:panel name="p%d" recap="Panel %d">### Panel %d`+"\n\n%s"+`</wb:panel>`, i, i, i, lines.String())
	}
	cmd.WriteString(`</wb:topic>`)
	if _, problems := wswhiteboard.Apply(st, cmd.String(), wswhiteboard.Env{Now: day}); len(problems) != 0 {
		t.Fatalf("Apply: %v", problems)
	}
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "boardsession"})
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(regions.Board), `data-srcdoc="`); n < panels {
		t.Fatalf("fixture renders %d document frames, want %d", n, panels)
	}
	f.src.setPage("boardsession", PageContent{HasBoard: true, Seq: st.Seq, Board: regions})
	f.d.index.Nudge("boardsession", f.project)
	f.d.index.Settle()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/board-frame-residency.browser.cjs", f.base, fmt.Sprint(panels)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium frame residency: %v", err)
	}
}
