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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Uses the real page, projection, stream, history routes and frame lifecycle.
func TestBoardJSONRichBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, false)
}

func TestBoardHistoryGapRewriteBrowser(t *testing.T) {
	runBoardJSONRichBrowser(t, true)
}

func runBoardJSONRichBrowser(t *testing.T, gapRewrite bool) {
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
	var mu sync.Mutex
	st := &wswhiteboard.State{}
	tick := 0
	history := false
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
			FileText:    func(p string) string { return p },
			ImageSrc:    func(p string) string { return ImageSrc(f.project, "boardsession", p) },
			DocImageSrc: func(string) string { return "" },
		})
		view.Lang = "en"
		if op == "metadata" {
			view.Topics[0].Label = fmt.Sprintf("Metadata %d", st.Seq)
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
	publish("reset")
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
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	script := "testdata/board-json-rich.browser.cjs"
	if gapRewrite {
		script = "testdata/board-history-gap-rewrite.browser.cjs"
	}
	out, err := exec.CommandContext(ctx, node, script, f.base, controls.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("rich board JSON: %v", err)
	}
}
