//go:build browser

package wsdashboard

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestPanelFreezeContracts runs the WsPanelFreeze controller fixture: freeze
// and thaw on visibility, page activation, conversation tabs and hidden tabs,
// keep-awake exclusions, forced thaw, and scroll-offset honesty.
func TestPanelFreezeContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/panel-freeze.test.cjs")
}

// TestPanelFreezeBrowser checks a docked topic across a real Chromium skip.
func TestPanelFreezeBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/panel-freeze.browser.cjs", func(f *pageFixture) {
		// One update keeps all rows in the live timeline. Recap-only panels
		// give the scroller stable heights without iframe sizing.
		topic := wswhiteboard.TopicDoc{Name: "Reading"}
		for i := 1; i <= 40; i++ {
			topic.Entries = append(topic.Entries, wswhiteboard.Entry{
				ID: fmt.Sprintf("e%d", i), Kind: wswhiteboard.EntryPanel, Seq: 1,
				PanelID: fmt.Sprintf("p%d", i), Recap: fmt.Sprintf("Reading point %d", i),
			})
		}
		state := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{topic}}
		view := wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"})
		board, err := wswhiteboard.RenderRegions(view)
		if err != nil {
			t.Fatal(err)
		}
		f.src.setPage("livesession", PageContent{HasBoard: true, Seq: state.Seq, Board: board})
		f.d.Index().Refresh()
	})
}
