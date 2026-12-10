//go:build browser

package wsdashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestBoardSwapStageProfileBrowser records elapsed times as diagnostic output;
// its correctness contract is applied swaps, stage attribution and no page errors.
func TestBoardSwapStageProfileBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/board-swap-profile.browser.cjs", func(f *pageFixture) {
		const topics, rounds = 80, 8
		boards := make([]wswhiteboard.Regions, rounds+1)
		for step := range boards {
			state := &wswhiteboard.State{Seq: step + 10}
			for i := 0; i < topics; i++ {
				// Eight topics change per round; all other rendered inputs stay identical.
				version := 0
				for change := 1; change <= step; change++ {
					if i/8 == (change-1)%(topics/8) {
						version = change
					}
				}
				body := fmt.Sprintf("# Topic %02d architecture\n\nRevision %d.\n\n", i, version) +
					strings.Repeat("A deterministic **markdown** paragraph with [a local link](#details), inline `code`, and realistic implementation notes.\n\n"+
						"| Field | Value | Constraint |\n|---|---|---|\n| owner | worker | retained |\n| revision | stable | keyed |\n\n"+
						"```go\nfunc apply(value string) string { return value }\n```\n\n", 24)
				topic := wswhiteboard.TopicDoc{Name: fmt.Sprintf("Profile topic %02d", i), Body: body, Changed: version + 1}
				// Retained history exercises the real restoration passes.
				for j := 0; j < 96; j++ {
					topic.Entries = append(topic.Entries, wswhiteboard.Entry{
						ID: fmt.Sprintf("e%d", i*96+j+1), Kind: wswhiteboard.EntryAgent,
						Text: fmt.Sprintf("Update %d: checked the retained state and its constraints.\n\n%s", j, strings.Repeat("Detailed implementation evidence. ", 24)),
						Seq:  j + 1,
					})
				}
				state.Topics = append(state.Topics, topic)
			}
			var err error
			boards[step], err = wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("board profile fixture: %d topics, 24 markdown/table/code blocks and 96 history entries per topic, 8 changed topics/round, %d rounds, initial HTML %d bytes", topics, rounds, len(boards[0].Board))
		page := PageContent{HasBoard: true, Seq: 10, Board: boards[0]}
		f.src.setPage("boardsession", page)
		var mu sync.Mutex
		next := 1
		// Node requests one mutation only after Chromium acknowledges the preceding
		// data-h change. The HTTP request is the readiness signal, without a ticker.
		control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if r.Method != http.MethodPost || next > rounds {
				http.Error(w, "no pending profile change", http.StatusBadRequest)
				return
			}
			page := f.src.page("boardsession")
			page.HasBoard, page.Seq, page.Board = true, next+10, boards[next]
			f.src.setPage("boardsession", page)
			if !f.d.index.Nudge("boardsession", f.project) {
				http.Error(w, "profile nudge refused", http.StatusInternalServerError)
				return
			}
			f.d.index.Settle()
			next++
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(control.Close)
		t.Setenv("WS_BOARD_PROFILE_CONTROL", control.URL)
	})
}
