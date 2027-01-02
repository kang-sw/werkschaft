package mcp

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestDashboardPagePanelPriors(t *testing.T) {
	f := newWhiteboardFixture(t)
	at := "2027-01-02T05:00:00Z"
	priorText := "## Rollout Policy\n\n" +
		"Panels remain editable documents after creation.\n\n" +
		"### 1. Background\n\n" +
		"Revisions previously accumulated indefinitely.\n\n" +
		"### 2. Retention\n\n" +
		"Latest and pinned revisions stay available.\n\n" +
		"### 3. Stages\n\n" +
		"- Stage 1 runs internal checks.\n" +
		"- Stage 2 runs a 12-hour soak before promotion.\n"
	curText := "## Rollout Policy\n\n" +
		"Panels remain editable documents after creation.\n\n" +
		"### 1. Background\n\n" +
		"Revisions previously accumulated indefinitely.\n\n" +
		"### 2. Retention\n\n" +
		"Latest and pinned revisions stay available.\n\n" +
		"### 3. Stages\n\n" +
		"- Stage 1 runs internal checks.\n" +
		"- Stage 2 runs a 24-hour soak before promotion.\n" +
		"- Do not auto-restart the daemon during promotion.\n"

	state := wswhiteboard.State{
		Seq:          10,
		LoadedAt:     at,
		PanelCounter: 1,
		EntrySeq:     2,
		Labels:       map[string]string{"plan": "Plan"},
		Topics: []wswhiteboard.TopicDoc{
			{
				Name: "plan",
				Entries: []wswhiteboard.Entry{
					{ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1", PanelName: "policy", Seq: 1, At: at, Text: priorText},
					{ID: "e2", Kind: wswhiteboard.EntryPanel, PanelID: "p1", PanelName: "policy", Seq: 2, At: at, Text: curText},
				},
			},
		},
	}

	dir := f.s.sessions.boards.dashboardDir
	if err := f.s.sessions.boards.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := wswhiteboard.CreateBoardDB(f.pageDir(), &state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	registry := NewWhiteboardStores(dir, nil)
	t.Cleanup(func() {
		if err := registry.Close(); err != nil {
			t.Error(err)
		}
	})
	observer := &pageProjectionObserver{}
	observer.reset()
	registry.options.Observe = observer.stage
	registry.options.ObserveRows = observer.row

	src := dashboardPageSource(t, nil, registry)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}

	page, ok, err := src.ReadPageLangTiming(reg, "en", nil)
	if err != nil || !ok {
		t.Fatalf("cold ReadPageLangTiming: ok=%v err=%v", ok, err)
	}
	if page.PanelPriors == nil {
		t.Fatal("ReadPageLangTiming left page.PanelPriors nil")
	}

	req := wswhiteboard.PanelPriorRequest{Topic: "plan", PanelID: "p1", EntryID: "e2"}
	resolved := page.PanelPriors.Lookup([]wswhiteboard.PanelPriorRequest{req})
	got, found := resolved[req]
	if !found || !got.HasPrior || got.EntryID != "e1" || got.Text != priorText || got.Mockup {
		t.Fatalf("resolved prior = %+v (found=%v), want e1 with priorText", got, found)
	}

	// Same-generation re-lookup hits the bounded LRU cache with zero extra SQLite queries.
	observer.reset()
	again := page.PanelPriors.Lookup([]wswhiteboard.PanelPriorRequest{req})
	if again[req] != got {
		t.Fatalf("warm prior = %+v, want %+v", again[req], got)
	}
	observer.mu.Lock()
	priorStages := observer.stages["panel-prior-lookup"]
	observer.mu.Unlock()
	if priorStages != 0 {
		t.Fatalf("expected 0 SQLite panel-prior-lookup queries on warm cache hit, got %d", priorStages)
	}

	// Confirm the ring entry renders Option 1 preview (not top-lead fallback) through wsdashboard.
	ringEntry, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
		{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: curText},
		{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "recap", After: "Updated rollout stages"},
	})
	if !ok {
		t.Fatal("NewWhiteboardEffects failed")
	}
	conv := wsdashboard.ConvEntry{RingEntry: ringEntry, PanelPriors: wsdashboard.PanelPriorMap(resolved), Lang: "en"}
	card := conv.WhiteboardCard()
	if len(card.Topics) != 1 || len(card.Topics[0].Rows) != 1 {
		t.Fatalf("unexpected card shape: %+v", card)
	}
	preview := string(card.Topics[0].Rows[0].PreviewHTML)
	if preview == "" {
		t.Fatal("empty PreviewHTML")
	}
	for _, want := range []string{`class="wbupdate-preview-kicker"`, "3. Stages", "24-hour soak"} {
		if !containsAll(preview, want) {
			t.Errorf("missing %q in preview: %s", want, preview)
		}
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
