//go:build browser

package wswhiteboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// foldBarState is one topic of older log ranges split by replies: fold A
// (the topic's creation and a state change among 40 logs, so it carries a
// system toggle), reply R0, fold B (60 logs and one state change), the
// quoted reply R1, and fold C (all six trailing logs coalesced into one
// contiguous tail fold under A2, with no separate 1-event tail run). Folds
// count at their expanded height, so B fills the window and A and R0 stay
// in the history gap. extra appends that many further logs into fold C.
func foldBarState(t *testing.T, extra int) *State {
	t.Helper()
	st := &State{}
	seq := 0
	logs := func(n int) {
		for i := 0; i < n; i++ {
			seq++
			mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:log>log %d: a reasonably long line of text for the history window</wb:log></wb:topic>`, seq))
		}
	}
	logs(20)
	mustApply(t, st, `<wb:topic name="t"><wb:state value="researching"/></wb:topic>`)
	logs(20)
	mustApply(t, st, `<wb:topic name="t"><wb:reply>Plain reply without a quoted question.</wb:reply></wb:topic>`)
	logs(30)
	mustApply(t, st, `<wb:topic name="t"><wb:state value="discussing"/></wb:topic>`)
	logs(30)
	mustApply(t, st, `<wb:topic name="t"><wb:reply about="Why does the &lt;b&gt;fold&lt;/b&gt; keep three logs?">Three keeps the **latest context** visible, see <ws:wref topic="t"/>.

- older logs fold
- replies never fold</wb:reply></wb:topic>`)
	logs(6 + extra)
	return st
}

// foldBarResizeState is 60 runs of four long logs and a short reply. Each
// run is one closed fold of prose that wraps differently by width, so the
// window cut after a resize shows whether expanded heights were re-measured.
func foldBarResizeState(t *testing.T) *State {
	t.Helper()
	st := &State{}
	prose := strings.Repeat("a long line of history prose that wraps differently at each board width ", 4)
	for i := 1; i <= 60; i++ {
		for j := 1; j <= 4; j++ {
			mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:log>run %d log %d: %s</wb:log></wb:topic>`, i, j, prose))
		}
		mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:reply>reply %d</wb:reply></wb:topic>`, i))
	}
	return st
}

func foldBarHTML(t *testing.T, view View) string {
	t.Helper()
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	return `<!DOCTYPE html><html><head><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
}

func foldBarPage(t *testing.T, st *State, path string) {
	t.Helper()
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "fold-bar", Location: time.UTC})
	if err := os.WriteFile(path, []byte(foldBarHTML(t, view)), 0o600); err != nil {
		t.Fatal(err)
	}
}

type foldBarLivePayload struct {
	Snapshot BoardJsonSnapshot `json:"snapshot"`
	Delta1   BoardJsonDelta    `json:"delta1"`
	Delta2   BoardJsonDelta    `json:"delta2"`
}

func foldBarLiveSteps(t *testing.T) (View, []byte) {
	t.Helper()
	t0 := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	mkAt := func(m int) string { return t0.Add(time.Duration(m) * time.Minute).Format(time.RFC3339Nano) }
	base := []Entry{
		{ID: "e1", Seq: 1, Kind: EntryAgent, Role: EntryRoleReply, Text: "First reply before system event.", At: mkAt(1)},
		{ID: "e2", Seq: 2, Kind: EntrySystem, Text: "State -> researching", TopicState: json.RawMessage(`{"value":"researching"}`), At: mkAt(2)},
		{ID: "e3", Seq: 3, Kind: EntryAgent, Role: EntryRoleReply, Text: "Second reply after system event.", At: mkAt(3)},
		{ID: "e4", Seq: 4, Kind: EntrySystem, Text: "Waiting on: owner", WaitingOn: json.RawMessage(`{"targets":["owner"]}`), At: mkAt(4)},
	}
	project := func(seq int, entries []Entry) (View, *BoardProjection) {
		st := &State{Seq: seq, EntrySeq: seq, Topics: []TopicDoc{{Name: "t", Entries: entries}}}
		view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "fold-bar", Location: time.UTC})
		_, bp, err := ProjectBoard(view, BoardJSONReuse{})
		if err != nil {
			t.Fatalf("ProjectBoard seq %d: %v", seq, err)
		}
		return view, bp
	}

	view0, bp0 := project(4, append([]Entry(nil), base...))
	entries1 := append(append([]Entry(nil), base...), Entry{
		ID: "e5", Seq: 5, Kind: EntrySystem, Text: "Agent spawned: worker-1", AgentEvent: json.RawMessage(`{"kind":"spawn","reply_id":"abc"}`), At: mkAt(5),
	})
	_, bp1 := project(5, entries1)
	entries2 := append(append([]Entry(nil), entries1...), Entry{
		ID: "e6", Seq: 6, Kind: EntryAgent, Text: "live log arrival 3", At: mkAt(6),
	})
	_, bp2 := project(6, entries2)

	d1, ok := bp1.DeltaFrom(bp0)
	if !ok {
		t.Fatal("expected delta1 from bp0 to bp1")
	}
	d2, ok := bp2.DeltaFrom(bp1)
	if !ok {
		t.Fatal("expected delta2 from bp1 to bp2")
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(foldBarLivePayload{Snapshot: bp0.Snapshot(), Delta1: d1, Delta2: d2}); err != nil {
		t.Fatalf("encode live steps: %v", err)
	}
	return view0, buf.Bytes()
}

// Fold Bar B and the compact reply card in Chromium, dark and light: closed
// folds hold the window at their expanded height; the bar toggles by
// keyboard with aria-expanded; expand/collapse all and the system toggle are
// independent and reversible; a jump into a fold reveals its entry; a swap
// restores the fold state; a further log coalesces into fold C without
// splitting a 1-event tail run; a sandwiched 1-event system-only fold renders
// its inline summary without the count prefix and opens cleanly; live
// board-json arrivals coalesce adjacent system/log events into one fold via
// window.wbHistory.labelFold; after a narrowing and a widening resize, load
// older cuts at fresh expanded heights, not ones cached at the old width; the
// reply clock sits beside the quote or the first line of prose. Toggles and
// loads are measured (DOM mutations, forced layouts, requests). Needs
// Playwright. WS_FOLD_BAR_SHOTS=<dir> saves dark/light captures
// and the mockup references beside them.
func TestHistoryFoldBarBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	modData, err := os.ReadFile("../wsdashboard/assets/generated/board-json.mjs")
	if err != nil {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatalf("board-json.mjs missing when WS_REQUIRE_FRONTEND_BUILD=1: %v", err)
		}
		t.Skip("frontend build has not run")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	three, four := filepath.Join(dir, "three.html"), filepath.Join(dir, "four.html")
	foldBarPage(t, foldBarState(t, 0), three)
	foldBarPage(t, foldBarState(t, 1), four)
	resize := filepath.Join(dir, "resize.html")
	foldBarPage(t, foldBarResizeState(t), resize)
	liveView, liveSteps := foldBarLiveSteps(t)
	liveHTML := []byte(foldBarHTML(t, liveView))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(liveHTML)
		case "/s/board-json.mjs":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(modData)
		case "/live-steps.json":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write(liveSteps)
		case "/favicon.ico":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	mockup, err := filepath.Abs("../../../ai-docs/assets/mockups/261208/wb-log-compaction/index.html")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/history-fold-bar.cjs", three, four, resize, mockup, srv.URL+"/live.html", os.Getenv("WS_FOLD_BAR_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("fold bar: %v", err)
	}
}
