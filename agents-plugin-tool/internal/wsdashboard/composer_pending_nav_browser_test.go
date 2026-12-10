//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestComposerPendingNavigationBrowser verifies in headless Chromium that
// pending composer whiteboard capsules navigate to their board targets without
// breaking inline editing, selection popovers, drag selection, or remove buttons.
func TestComposerPendingNavigationBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     time.Now().UnixMilli(),
		HeartbeatMs:   3600000,
	})
	state := &wswhiteboard.State{
		Seq: 1,
		Topics: []wswhiteboard.TopicDoc{
			{Name: "A", Body: "A target", Changed: 1},
			{Name: "topic-41", Body: "Literal topic target", Changed: 1},
			{
				Name:    "Alpha",
				Body:    "Alpha whiteboard overview.",
				Changed: 1,
				Entries: []wswhiteboard.Entry{
					{
						ID:        "e1",
						Kind:      "panel",
						PanelID:   "p1",
						PanelName: "Design",
						Recap:     "Architecture panel",
						Text:      "Alpha panel details",
						At:        "2026-12-05T00:00:00Z",
					},
				},
			},
			{
				Name:    "Beta",
				Body:    "Beta whiteboard overview.",
				Changed: 2,
				Entries: []wswhiteboard.Entry{
					{
						ID:   "e2",
						Kind: "log",
						Text: "Beta quote target text for selection",
						At:   "2026-12-05T00:01:00Z",
					},
				},
			},
		},
		Items: []wswhiteboard.Item{
			{
				ID:      44,
				Class:   wswhiteboard.ClassPolicy,
				Topic:   "Alpha",
				Title:   "Choose alpha approach",
				Options: []string{"yes", "no"},
				Status:  wswhiteboard.StatusOpen,
				Changed: 1,
			},
		},
	}
	view := wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull})
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 5, Board: regions})
	f.d.Index().Refresh()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/composer-pending-nav.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium composer pending nav acceptance: %v", err)
	}
}
