//go:build browser

package wsdashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestDashboardLatencyBrowser records diagnostic timings. Only completion,
// payload identity and ordered installation are correctness requirements.
func TestDashboardLatencyBrowser(t *testing.T) {
	env := startTicketMapBrowser(t)

	// Render both full stream events up front so the reveal excludes server
	// time. Interleave replies and logs to create multiple closed history folds.
	const topics, updates, messages = 16, 48, 40
	state := &wswhiteboard.State{Seq: topics * updates}
	for i := range topics {
		topic := wswhiteboard.TopicDoc{Name: fmt.Sprintf("Review %02d", i), Changed: i + 1}
		for j := range updates {
			seq := i*updates + j + 1
			entry := wswhiteboard.Entry{
				ID: fmt.Sprintf("e%d", seq), Kind: wswhiteboard.EntryAgent, Seq: seq,
				Text: fmt.Sprintf("Review %d. Checked **changes** against the retained history and the current selection.", seq),
			}
			if j%4 == 3 {
				entry.Role = wswhiteboard.EntryRoleReply
			}
			topic.Entries = append(topic.Entries, entry)
		}
		state.Topics = append(state.Topics, topic)
	}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	var ring []wslive.RingRecord
	for i := range messages {
		ring = append(ring, ringRecord(i+1, wslive.RingEntry{Kind: wslive.RingReply,
			Text: fmt.Sprintf("Review message %02d\n\n", i) + strings.Repeat("- Checked **history** and `selection` after the update.\n", 6)}))
	}
	view := historyView(ring, "", PageContent{HasBoard: true, Board: board}, sessionLookup{})
	regions, err := renderSessionRegions(view, newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	var events []regionEvent
	for _, name := range []string{regionBoard, regionEntries} {
		r := regions[name]
		events = append(events, regionEvent{Name: name, Hash: r.Hash, HTML: string(r.content())})
	}
	data, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "regions.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("Reveal input: %d topics x %d updates, %d messages, %d board and %d entries HTML bytes",
		topics, updates, messages, len(events[0].HTML), len(events[1].HTML))
	env.run(t, "dashboard latency", "testdata/dashboard-latency.browser.cjs", env.f.base, env.graph, path)
}
