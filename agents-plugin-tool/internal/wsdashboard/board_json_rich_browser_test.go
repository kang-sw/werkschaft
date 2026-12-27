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

func TestBoardJSONAnchorBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, "board-json-anchor")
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
	gapRewrite := script == "board-history-gap-rewrite"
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
		rewriteIndex := 0
		if strings.HasPrefix(op, "gap-rewrite-") {
			fmt.Sscanf(op, "gap-rewrite-%d", &rewriteIndex)
			op = "gap-rewrite"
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
			for i, e := range st.Topics[0].Entries {
				if strings.HasPrefix(e.Text, "Reading row 01.") {
					st.Topics[0].Entries[i].Text = "Expanded above. " + strings.Repeat("Additional notes and findings. ", 32)
				}
			}
			st.Seq++
		case "anchor-reorder":
			alphaFirst = !alphaFirst
			st.Seq++
		case "anchor-mixed":
			for i, e := range st.Topics[1].Entries {
				if e.Text == "Other topic." {
					st.Topics[1].Entries[i].Text = "Revised other topic. " + strings.Repeat("More context. ", 34)
				}
			}
			apply("<wb:topic name=\"alpha\"><wb:reply>Mixed arrival.</wb:reply></wb:topic>")
		case "anchor-burst":
			apply("<wb:topic name=\"alpha\"><wb:reply>First arrival.</wb:reply><wb:reply>Second arrival.</wb:reply></wb:topic>")
		case "anchor-runway":
			// An ask-free topic taller than the board leads it, so beta's
			// docked asks sit wholly below the fold at the top.
			for i := 1; i <= 24; i++ {
				apply(fmt.Sprintf("<wb:topic name=\"runway\"><wb:reply>Runway row %02d. %s</wb:reply></wb:topic>", i, strings.Repeat("Context that keeps the questions below the fold. ", 8)))
			}
		case "selection":
			// Keep e1 (reply or panel) keyed while changing its body and a
			// sibling in the same publication. Panel versioning is tested separately.
			revision := st.Seq + 1
			entry := &st.Topics[0].Entries[0]
			// Preserve the sheet's other paragraphs. Markdown omits <p> for a lone paragraph.
			_, rest, multi := strings.Cut(entry.Text, "\n\n")
			entry.Text = fmt.Sprintf("Replacement %d.", revision)
			if multi {
				entry.Text += "\n\n" + rest
			}
			apply(fmt.Sprintf(`<wb:topic name="alpha"><wb:log>Sibling %d.</wb:log></wb:topic>`, revision))
		case "metadata":
			st.Seq++
			st.Topics[0].Recap = "Metadata changed"
		case "gap-rewrite":
			st.Topics[0].Entries[rewriteIndex].Text = "Rewritten history reader"
			st.Seq++
		case "rewrite":
			tick++
			st.Topics[0].Entries[1].Text = fmt.Sprintf("Rewritten exposed row %d", tick)
			st.Seq++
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
		case "pair":
			apply("<wb:topic name=\"alpha\"><wb:panel name=\"report\" recap=\"Report\">Stable panel</wb:panel></wb:topic>")
		case "unpair":
			st.Topics[0].Entries[0].ForPanel = ""
			st.Seq++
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
		// Pairing and sheet scenarios hold membership steady; history deliberately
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
		if anchor {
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
	if anchor || viewTest || motion {
		// Use the live canvas for anchor checks and live-to-live session swaps.
		writeSnapshot(t, f.dir, "boardsession", &wslive.Snapshot{
			SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
		})
	}
	if motion {
		publish("motion")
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
	if anchor || viewTest || motion {
		ctx, cancel = wstestutil.WaitContext(t)
	} else {
		ctx, cancel = context.WithTimeout(context.Background(), 240*time.Second)
	}
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/"+script+".browser.cjs", f.base, controls.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("rich board JSON: %v", err)
	}
}
