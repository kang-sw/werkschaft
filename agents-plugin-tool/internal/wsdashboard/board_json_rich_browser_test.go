//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Uses the real page, projection, stream, history routes and frame lifecycle.
func TestBoardJSONRichBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, "board-json-rich")
}

func TestBoardHistoryGapRewriteBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, "board-history-gap-rewrite")
}

func TestBoardJSONRetainedBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, "board-json-retained")
}

func TestBoardJSONAnchorBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, "board-json-anchor")
}

func TestBoardAskAnchorBrowser(t *testing.T) {
	for _, mode := range []string{"column", "dock", "document"} {
		t.Run(mode, func(t *testing.T) {
			runBoardJSONRichBrowser(t, "board-ask-anchor:"+mode)
		})
	}
}

func TestBoardJSONMotionBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, "board-json-motion")
}

func TestBoardJSONViewBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, "board-json-view")
}

// Both views use the same state names so an ordinal restore would leak choices.
func boardViewReport(op string) string {
	body := "Report without views."
	if op != "view-plain" {
		kind, target := "report", "B"
		tab := `<v:tab value="b" label="Details"><p>Details selected</p></v:tab>`
		switch op {
		case "view-invalid":
			tab, target = "", "C"
		case "view-kind":
			kind = "summary"
		}
		metrics := fmt.Sprintf(`<ws:view key="metrics" kind="%s" state="tab=a;open=false">
<v:tabs state="tab"><v:tab value="a" label="Overview"><p>Overview selected</p></v:tab>%s</v:tabs>
<v:trigger ws-toggle="open=true">Show metrics</v:trigger>
<v:when expr="open == true"><p>Metrics expanded</p></v:when>
<v:mermaid title="Flow" height="300">
flowchart LR
A-->%s
<v:node for="A" title="Alpha"/>
<v:node for="%s" title="Destination"/>
</v:mermaid>
</ws:view>`, kind, tab, target, target)
		other := `<ws:view key="notes" kind="report" state="open=false">
<v:trigger ws-set="open=true">Show notes</v:trigger>
<v:when expr="open == true"><p>Notes expanded</p></v:when>
</ws:view>`
		body = other + "\n\n" + metrics
		if op == "view-start" {
			body = metrics + "\n\n" + other
		}
	}
	return fmt.Sprintf(`<wb:topic name="alpha"><wb:panel name="report" recap="Report">%s

%s</wb:panel></wb:topic>`, op, body)
}

func runBoardJSONRichBrowser(t *testing.T, script string) {
	t.Helper()
	script, mode, _ := strings.Cut(script, ":")
	askAnchor := script == "board-ask-anchor"
	gapRewrite := script == "board-history-gap-rewrite"
	retained := script == "board-json-retained"
	anchor := script == "board-json-anchor"
	viewTest := script == "board-json-view"
	motion := script == "board-json-motion"
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Sessions = &boardJSONPageFake{pageFake: o.Sessions.(*pageFake)}
	})
	writeTestPNG(t, filepath.Join(f.project, "relay.png"), color.RGBA{R: 40, G: 140, B: 220, A: 255})
	if anchor {
		// The session the anchor script swaps to: a board without open
		// questions, so no dock reserve may follow it from boardsession.
		calm := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{Name: "calm", Body: "<p>Calm board without open questions.</p>"}}}
		board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(calm, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
		if err != nil {
			t.Fatal(err)
		}
		page := f.src.page("livesession")
		page.HasBoard = true
		page.Board = board
		f.src.setPage("livesession", page)
		f.d.Index().Refresh()
	}
	var mu sync.Mutex
	st := &wswhiteboard.State{}
	tick := 0
	history := false
	alphaFirst := false
	var anchorHeld []int
	var boardHTML string
	apply := func(xml string) {
		tick++
		if _, problems := wswhiteboard.Apply(st, xml, wswhiteboard.Env{Now: time.Date(2026, 12, 1, 0, tick, 0, 0, time.UTC)}); len(problems) > 0 {
			t.Errorf("apply: %v", problems)
		}
	}
	publish := func(op string) {
		mu.Lock()
		defer mu.Unlock()
		if op == "reset" || op == "sheet" || op == "closed" || op == "churn" || op == "ordered" {
			history = false
		}
		switch op {
		case "view-start", "view-reorder", "view-sheet", "view-invalid", "view-kind", "view-plain":
			apply(boardViewReport(op))
		case "motion":
			st = &wswhiteboard.State{}
			apply(`<wb:topic name="alpha"><wb:log>Initial log</wb:log><wb:add class="policy"><wb:title>Choose a release</wb:title><wb:option>Stable</wb:option><wb:option>Preview</wb:option></wb:add></wb:topic>`)
		case "reply-append":
			// A log lands folded in a 1-line run ((7595)=a), where arrival
			// motion never plays; a reply stays an exposed row.
			apply(fmt.Sprintf("<wb:topic name=\"alpha\"><wb:reply>Append %d</wb:reply></wb:topic>", tick+1))
		case "motion-edit":
			// Change exactly one existing card without regrouping any log rows.
			st.Seq++
			st.Items[0].Title = fmt.Sprintf("Choose release %d", st.Seq)
			st.Items[0].Changed = st.Seq
		case "anchor":
			st = &wswhiteboard.State{}
			alphaFirst = false
			apply("<wb:topic name=\"alpha\"><wb:panel name=\"report\" recap=\"Report\">Reading notes.\n\nSecond paragraph.</wb:panel></wb:topic>")
			for i := 1; i <= 14; i++ {
				apply(fmt.Sprintf("<wb:topic name=\"alpha\"><wb:reply>Reading row %02d. %s</wb:reply></wb:topic>", i, strings.Repeat("Review the latest notes before continuing. ", 4)))
			}
			apply("<wb:topic name=\"beta\"><wb:log>Other topic.</wb:log></wb:topic>")
			apply("<wb:topic name=\"beta\"><wb:panel name=\"filler\" recap=\"Filler\">" + strings.Repeat("Filler context for below-fold questions.\n\n", 60) + "</wb:panel></wb:topic>")
			apply("<wb:topic name=\"beta\"><wb:add class=\"policy\"><wb:title>Below-fold open question</wb:title><wb:option>Approve</wb:option><wb:option>Reject</wb:option></wb:add><wb:add class=\"check\"><wb:title>Below-fold held check</wb:title></wb:add></wb:topic>")
			anchorHeld = []int{2}
		case "anchor-grow":
			apply(`<wb:topic name="beta"><wb:reply>Expanded above. ` + strings.Repeat("Additional notes and findings. ", 15) +
				`</wb:reply><wb:add class="policy"><wb:title>Follow-up question</wb:title><wb:option>Yes</wb:option><wb:option>No</wb:option></wb:add></wb:topic>`)
		case "ask-anchor":
			// The settled history target will be far above its former open card.
			apply(`<wb:topic name="alpha"><wb:add class="policy"><wb:title>Choose a route</wb:title><wb:option>Route A</wb:option><wb:option>Route B</wb:option></wb:add></wb:topic>`)
			rows := 3
			if mode == "dock" {
				rows = 12 // The wider pane needs enough scrollable content above the ask.
			}
			for i := 1; i <= rows; i++ {
				apply(fmt.Sprintf(`<wb:topic name="alpha"><wb:reply>Approach %d</wb:reply></wb:topic>`, i))
			}
			for i := 2; i <= 5; i++ {
				apply(fmt.Sprintf(`<wb:topic name="alpha"><wb:add class="policy"><wb:title>Check %d</wb:title><wb:option>Yes</wb:option><wb:option>No</wb:option></wb:add></wb:topic>`, i))
			}
			apply(`<wb:topic name="alpha"><wb:add class="policy"><wb:title>Last choice</wb:title><wb:option>Yes</wb:option><wb:option>No</wb:option><wb:why>` + strings.Repeat("Verify the selected route. ", 70) + `</wb:why></wb:add></wb:topic>`)
			apply(`<wb:topic name="beta"><wb:reply>Before the viewed topic</wb:reply></wb:topic>`)
		case "ask-settle":
			apply(`<wb:answer id="1" value="a">Route A</wb:answer><wb:topic name="beta"><wb:reply>Above the viewed topic</wb:reply><wb:add class="policy"><wb:title>Next decision</wb:title><wb:option>Yes</wb:option><wb:option>No</wb:option></wb:add></wb:topic>`)
		case "ask-shrink":
			apply(`<wb:patch id="6"><wb:why>Verified.</wb:why></wb:patch>`)
		case "anchor-reorder":
			alphaFirst = !alphaFirst
			st.Seq++
		case "anchor-mixed":
			st.Seq++
		case "anchor-burst":
			apply("<wb:topic name=\"alpha\"><wb:reply>First arrival.</wb:reply><wb:reply>Second arrival.</wb:reply></wb:topic>")
		case "anchor-runway":
			// An ask-free topic taller than the board leads it, so beta's
			// docked asks sit wholly below the fold at the top.
			for i := 1; i <= 24; i++ {
				apply(fmt.Sprintf("<wb:topic name=\"runway\"><wb:reply>Runway row %02d. %s</wb:reply></wb:topic>", i, strings.Repeat("Context that keeps the questions below the fold. ", 8)))
			}
		case "selection", "selection-panel":
			revision := st.Seq + 1
			panel := ""
			if op == "selection-panel" {
				panel = fmt.Sprintf("<wb:panel name=\"report\" recap=\"Report\">Replacement %d.\n\n%s</wb:panel>", revision, strings.Repeat("Sheet content.\n\n", 15))
			}
			apply(fmt.Sprintf("<wb:topic name=\"alpha\">%s<wb:reply>Sibling %d.</wb:reply></wb:topic>", panel, revision))
		case "edit-ask":
			apply(fmt.Sprintf("<wb:patch id=\"1\"><wb:title>Revised choice %d</wb:title></wb:patch><wb:topic name=\"alpha\"><wb:reply>Ask sibling %d</wb:reply></wb:topic>", st.Seq+1, st.Seq+1))
		case "retained":
			history = true
			st = &wswhiteboard.State{}
			for i := 0; i < 12; i++ {
				apply(fmt.Sprintf("<wb:topic name=\"other-%d\"><wb:reply>Other topic %d</wb:reply></wb:topic>", i, i))
			}
			for i := 1; i <= wswhiteboard.DisplayTail+4; i++ {
				apply(fmt.Sprintf("<wb:topic name=\"alpha\"><wb:reply>Reading **row %02d**</wb:reply></wb:topic>", i))
			}
		case "slide":
			// One oversized publication. Consecutive logs share a single fold,
			// keeping the row budget independent of the server's entry cap.
			var batch strings.Builder
			for i := 1; i <= wswhiteboard.DisplayTail+1; i++ {
				fmt.Fprintf(&batch, "<wb:log>Progress %d</wb:log>", i)
			}
			apply("<wb:topic name=\"alpha\">" + batch.String() + "<wb:reply>Slide complete</wb:reply></wb:topic>")
			// Apply leaves Entry.Seq unset here. Stamp only this new
			// batch so BuildView exercises the same live cutoff as the DB.
			for _, topic := range st.Topics {
				if topic.Name == "alpha" {
					entries := topic.Entries[len(topic.Entries)-wswhiteboard.DisplayTail-2:]
					for i := range entries {
						entries[i].Seq = st.Seq
					}
				}
			}
		case "gap-history":
			history = true
			st = &wswhiteboard.State{}
			for i := 0; i < 30; i++ {
				if i == 15 {
					apply("<wb:topic name=\"alpha\"><wb:add class=\"policy\"><wb:title>Original choice</wb:title><wb:option>A</wb:option></wb:add></wb:topic>")
					apply("<wb:answer id=\"1\" value=\"a\">Choose A</wb:answer>")
				}
				apply(fmt.Sprintf("<wb:topic name=\"alpha\"><wb:reply>History %d</wb:reply></wb:topic>", i))
			}
		case "metadata":
			st.Seq++
			st.Topics[0].Recap = "Metadata changed"
		case "gap-rewrite":
			// Isolate the derived title from the extra event a patch would
			// append. Only the inert gap changes in the server timeline.
			st.Seq++
			st.Items[0].Title = "Revised history choice"
			st.Items[0].Changed = st.Seq
		case "rewrite":
			apply(fmt.Sprintf("<wb:topic name=\"alpha\"><wb:log>New current line %d</wb:log></wb:topic>", st.Seq+1))
		case "answer":
			apply("<wb:answer id=\"1\" value=\"a\">Choose A</wb:answer>")
		case "items":
			apply("<wb:topic name=\"alpha\"><wb:add class=\"policy\"><wb:title>Choose</wb:title><wb:option>A</wb:option></wb:add><wb:add class=\"check\"><wb:title>Verify</wb:title></wb:add></wb:topic>")
		case "relay":
			apply("<wb:topic name=\"alpha\"><wb:panel name=\"image\" recap=\"Relayed image\">![Relay](relay.png)</wb:panel></wb:topic>")
		case "churn":
			st = &wswhiteboard.State{}
			for i := 0; i < 45; i++ {
				apply(fmt.Sprintf("<wb:topic name=\"churn-%d\"><wb:panel name=\"doc\" recap=\"Document\">Churn body %d.</wb:panel></wb:topic>", i, i))
			}
			apply("<wb:topic name=\"alpha\"><wb:log>Selected topic</wb:log></wb:topic>")
		case "reset":
			st = &wswhiteboard.State{}
			apply("<wb:topic name=\"alpha\"><wb:reply panel=\"report\">Stable **reply**</wb:reply><wb:log>Initial log</wb:log></wb:topic>")
		case "pair-start":
			history = true
			st = &wswhiteboard.State{}
			// Create the topic first so its state event cannot separate the
			// dangling reply from the first matching future panel.
			apply(`<wb:topic name="alpha"><wb:log>Before pairing</wb:log></wb:topic>`)
			apply(`<wb:topic name="alpha"><wb:reply panel="report">Stable **reply**</wb:reply></wb:topic>`)
		case "pair":
			apply("<wb:topic name=\"alpha\"><wb:panel name=\"report\" recap=\"Report\">Stable panel</wb:panel></wb:topic>")
		case "ordered":
			st = &wswhiteboard.State{}
			apply(`<wb:topic name="alpha"><wb:panel name="report" recap="Report">Ordered sheet.` + "\n\n" + strings.Repeat("Sheet content.\n\n", 15) + "</wb:panel></wb:topic>")
			apply(`<wb:topic name="beta"><wb:log>Second topic</wb:log></wb:topic>`)
		case "reverse", "both-headers":
			st.Seq++
		case "sheet":
			st = &wswhiteboard.State{}
			apply("<wb:topic name=\"alpha\"><wb:panel name=\"report\" recap=\"Report\">Version one.\n\n" + strings.Repeat("Sheet content.\n\n", 15) + "</wb:panel></wb:topic>")
		case "version":
			apply("<wb:topic name=\"alpha\"><wb:panel name=\"report\" recap=\"Report updated\">Version two.\n\n" + strings.Repeat("Updated sheet content.\n\n", 15) + "</wb:panel></wb:topic>")
		case "repeat":
			apply("<wb:topic name=\"alpha\"><wb:reply>Stable **reply**</wb:reply></wb:topic>")
		case "rich":
			apply("<wb:topic name=\"alpha\"><wb:reply>Rich marker\n\n```mermaid\ngraph LR; A-->B\n```\n\n$x^2$</wb:reply></wb:topic>")
		case "history":
			history = true
			st = &wswhiteboard.State{}
			for i := 0; i < 160; i++ {
				apply(fmt.Sprintf("<wb:topic name=\"alpha\"><wb:log>History %d. %s</wb:log></wb:topic>", i, strings.Repeat("Deferred log content wraps across the board. ", 8)))
			}
			// The head recap line shows the latest log when no recap is set; an
			// explicit one-line recap keeps the metadata op from resizing the head.
			st.Topics[0].Recap = "Metadata initial"
		case "closed":
			st = closedTopicsBoard(2*wswhiteboard.ClosedCap + 3)
			apply("<wb:topic name=\"alpha\"><wb:log>Open topic</wb:log></wb:topic>")
		default:
			apply(fmt.Sprintf("<wb:topic name=\"alpha\"><wb:log>Append %d</wb:log></wb:topic>", tick))
		}
		// Sheet scenarios hold membership steady; history deliberately
		// keeps separate batches so deferred history and folds remain real.
		if !history && op != "metadata" && op != "reverse" && op != "both-headers" {
			for i := range st.Topics {
				for j := range st.Topics[i].Entries {
					st.Topics[i].Entries[j].Seq = st.Seq
				}
			}
		}
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{
			Layout: wswhiteboard.LayoutFull, ReplyID: "boardsession", Location: time.UTC, LazyHistory: !gapRewrite,
			Held:        anchorHeld,
			FileText:    func(p string) string { return p },
			ImageSrc:    func(p string) string { return ImageSrc(f.project, "boardsession", p) },
			DocImageSrc: func(string) string { return "" },
		})
		view.Lang = "en"
		if op == "metadata" {
			view.Topics[0].Label = fmt.Sprintf("Metadata %d", st.Seq)
		}
		if op == "anchor-mixed" {
			for i := range view.Topics {
				view.Topics[i].Label = "Revised " + view.Topics[i].Name
			}
		}
		if anchor || askAnchor {
			// alpha/beta follow alphaFirst; the runway topic, once published, leads.
			rank := func(name string) int {
				switch {
				case name == "runway":
					return 0
				case (name == "alpha") == alphaFirst:
					return 1
				}
				return 2
			}
			sort.SliceStable(view.Topics, func(i, j int) bool { return rank(view.Topics[i].Name) < rank(view.Topics[j].Name) })
		}
		if op == "ordered" || op == "reverse" || op == "both-headers" {
			// Move the framed topic itself through the existing card placement path.
			first := "alpha"
			if op == "ordered" {
				first = "beta"
			}
			if view.Topics[0].Name != first {
				view.Topics[0], view.Topics[1] = view.Topics[1], view.Topics[0]
			}
			if op == "both-headers" {
				for i := range view.Topics {
					view.Topics[i].Label = "Updated " + view.Topics[i].Name
				}
			}
		}
		regions, projection, err := wswhiteboard.ProjectBoard(view, wswhiteboard.BoardJSONReuse{})
		if err != nil {
			t.Errorf("project: %v", err)
			return
		}
		regions.Board = template.HTML(projection.AssembleBoardHTML())
		boardHTML = string(regions.Board)
		raw, _ := json.Marshal(st)
		var frozen wswhiteboard.State
		if err := json.Unmarshal(raw, &frozen); err != nil {
			t.Errorf("freeze: %v", err)
		}
		// The real bounded range/entry routes need their board DB, not only the
		// full-topic fallback snapshot. Keep each published DB alive for readers.
		db, err := wswhiteboard.CreateBoardDB(t.TempDir(), &frozen, wswhiteboard.BoardDBOptions{})
		if err != nil {
			t.Errorf("history DB: %v", err)
			return
		}
		t.Cleanup(func() { db.Close() })
		f.src.mu.Lock()
		f.src.ranges = map[string]*wswhiteboard.BoardDB{"boardsession": db}
		f.src.boards["boardsession"] = &frozen
		f.src.mu.Unlock()
		f.src.setPage("boardsession", PageContent{HasBoard: true, Seq: st.Seq, Board: regions, BoardProjection: projection})
		f.d.index.Nudge("boardsession", f.project)
		f.d.index.Settle()
	}
	if anchor || viewTest || motion || retained || (askAnchor && mode != "document") {
		// Use the live canvas for anchor checks and live-to-live session swaps.
		writeSnapshot(t, f.dir, "boardsession", &wslive.Snapshot{
			SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
		})
	}
	if retained {
		publish("retained")
	} else if motion {
		publish("motion")
	} else if askAnchor {
		publish("ask-anchor")
	} else if anchor {
		publish("anchor")
	} else if viewTest {
		publish("view-start")
	} else {
		publish("reset")
	}
	controls := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("op") == "source" {
			mu.Lock()
			defer mu.Unlock()
			// The stream pins the request theme on the otherwise unthemed projection.
			if theme := r.URL.Query().Get("theme"); theme != "" {
				fmt.Fprint(w, wswhiteboard.ThemeFrames(template.HTML(boardHTML), theme))
				return
			}
			fmt.Fprint(w, boardHTML)
			return
		}
		publish(r.URL.Query().Get("op"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer controls.Close()
	var ctx context.Context
	var cancel context.CancelFunc
	if anchor || viewTest || motion || retained || askAnchor {
		ctx, cancel = wstestutil.WaitContext(t)
	} else {
		ctx, cancel = context.WithTimeout(context.Background(), 240*time.Second)
	}
	defer cancel()
	args := []string{"testdata/" + script + ".browser.cjs", f.base, controls.URL}
	if askAnchor {
		args = append(args, mode)
	}
	out, err := exec.CommandContext(ctx, node, args...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("rich board JSON: %v", err)
	}
}
