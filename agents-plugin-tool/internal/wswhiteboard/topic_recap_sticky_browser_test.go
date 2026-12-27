//go:build browser

package wswhiteboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// topicRecapStickyState is a representative thread: a stored topic recap long
// enough to need the 2-line clamp, folded log runs, an unpaired panel, a
// paired panel + reply turn with an about quote, and an open question whose
// jump bar makes the topic clip (not hide) its overflow.
func topicRecapStickyState(t *testing.T) *State {
	t.Helper()
	st := &State{}
	day := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	long := strings.Repeat("- body line for the sticky range\n", 40)
	steps := []string{
		`<wb:topic name="s" label="Whiteboard look rework" recap="Phase 2 restyles the thread into Option A: calm tonal panels, 1-line fold runs, paired reply turns, and a recap bar that stays inside the sticky topic head so stuck panel headers stack below it without overlap even when the recap wraps past two lines. The remaining sentences only exist to overflow the clamp at desktop widths: open questions expand inline under a sticky jump bar, storage keeps explicit folds only, and every frequent header action stays reachable while a panel header is stuck."><wb:log>planning started</wb:log><wb:add class="policy"><wb:title>Keep the recap bar inside the sticky head?</wb:title><wb:option>Yes</wb:option><wb:option>No</wb:option></wb:add></wb:topic>`,
		logXML("s", "map of the surface written"),
		logXML("s", "mockup Option A approved"),
		logXML("s", "restyle landed in the worktree"),
		// Both panels share the latest batch so both render live and open.
		`<wb:topic name="s"><wb:panel name="plan" title="Plan · unpaired panel with a long body">` + "### Plan\n\n" + long + `</wb:panel>` +
			`<wb:panel name="look" title="Look · paired panel turn">` + "### Look\n\n" + long + `</wb:panel>` +
			`<wb:reply panel="look" about="Does the stuck panel header stay below the topic recap bar?">Yes: the rail offsets every stuck header by the measured topic head height.</wb:reply></wb:topic>`,
	}
	for i, commands := range steps {
		env := testEnv()
		env.Now = day.Add(time.Duration(i) * time.Minute)
		before := 0
		if len(st.Topics) > 0 {
			before = len(st.Topics[0].Entries)
		}
		if _, problems := Apply(st, commands, env); len(problems) > 0 {
			t.Fatalf("Apply(%s): %v", commands, problems)
		}
		// Match Store.Apply by stamping the batch Seq onto new entries so the
		// latest batch stays live instead of folding into a history gap.
		for ei := before; ei < len(st.Topics[0].Entries); ei++ {
			st.Topics[0].Entries[ei].Seq = st.Seq
		}
	}
	return st
}

// The sticky stacking invariant in Chromium, dark and light, desktop and
// short viewports: the topic recap bar renders inside .tophead (clamped to two
// lines) so --wb-topic-head-h covers it, a stuck unpaired summary and a stuck
// paired head/tools row sit directly below the topic head without overlap,
// and the designed stuck actions stay visible, while the open-question jump bar
// (which makes the topic overflow: clip) sticks to the bottom without
// trapping either sticky head.
// WS_TOPIC_RECAP_STICKY_SHOTS=<dir> saves viewport captures for the mockup
// comparison.
func TestTopicRecapStickyBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	view := BuildView(topicRecapStickyState(t), ViewInput{Layout: LayoutFull, ReplyID: "topic-recap-sticky", Location: time.UTC})
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(regions.Board), `<div class="tsub"><div class="trecap">`) {
		t.Fatalf("topic recap bar missing from .tophead:\n%s", regions.Board)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := `<!doctype html><html data-wb-reply="topic-recap-sticky"><head><meta charset="utf-8"><style>
body { margin: 0; padding: 16px; }
main { max-width: 960px; margin: 0 auto; }
</style><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main id="bcol">` + string(regions.Board) + `</main><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
			return
		}
		if data, kind, ok := FrameAsset(strings.TrimPrefix(r.URL.Path, "/")); ok {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/topic-recap-sticky.browser.cjs", srv.URL, os.Getenv("WS_TOPIC_RECAP_STICKY_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("topic recap sticky: %v", err)
	}
}
