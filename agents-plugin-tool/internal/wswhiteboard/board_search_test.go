package wswhiteboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Values are calculated from command-modal-state.ts's UTF-16 scorer, rather
// than from a second invocation of the Go implementation.
func TestBoardSearchJSNumericOracle(t *testing.T) {
	for _, tc := range []struct {
		text, query string
		score       float64
		indices     []int
	}{
		{"검색 기능", "검", 290, []int{0}},
		{"검색 기능", "검색", 300, []int{0, 1}},
		{"검색 기능", "검능", 30.2, []int{0, 4}},
		{"command", "cmd", 33.6, []int{0, 2, 6}},
		{"😀 검색 기능", "검색", 263.5, []int{3, 4}},
		{"😀 검색 기능", "검능", 18.2, []int{3, 7}},
		{"😀 검색 기능", "😀", 300, []int{0, 1}},
		{"검색", "검색", 360, []int{0, 1}},
	} {
		t.Run(tc.text+"/"+tc.query, func(t *testing.T) {
			score, indices, ok, err := boardSearchFuzzy(context.Background(), tc.text, tc.query, false)
			if err != nil || !ok || score != tc.score || !reflect.DeepEqual(indices, tc.indices) {
				t.Fatalf("got %v %v %v %v; want %v %v", score, indices, ok, err, tc.score, tc.indices)
			}
		})
	}
}

func TestBoardSearchRankingContracts(t *testing.T) {
	ctx := context.Background()
	rows := []BoardSearchHit{}
	for _, kind := range []string{"board-topic", "board-panel", "board-item", "board-entry", "board-answer", "board-body"} {
		row := BoardSearchHit{Kind: kind, Topic: "a", Title: "검색 기능"}
		switch kind {
		case "board-item", "board-answer":
			row.ID = "12"
		case "board-entry", "board-panel":
			row.Entry = "e12"
			row.Panel = "p12"
		}
		rows = append(rows, row)
	}
	for _, mode := range []string{"quick", "board", "jump"} {
		s := NewBoardSearch(mode, "검능")
		if mode == "jump" {
			s = NewBoardSearch(mode, "12")
		}
		for _, r := range rows {
			if err := s.Add(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.Results(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "jump" {
			if len(got) != 3 || got[0].Score != 1000 || got[1].Score != 950 {
				t.Fatalf("jump: %+v", got)
			}
			continue
		}
		if len(got) != 6 || got[0].Kind != "board-topic" {
			t.Fatalf("%s: %+v", mode, got)
		}
		want := 430.2
		if mode == "quick" {
			want = 1150.2
		}
		if got[0].Score != want {
			t.Fatalf("%s topic score=%v", mode, got[0].Score)
		}
	}
	s := NewBoardSearch("board", "")
	for _, r := range rows {
		_ = s.Add(ctx, r)
	}
	got, _ := s.Results(ctx)
	if len(got) != 4 || got[0].Score != 500 || got[3].Score != 280 {
		t.Fatalf("empty: %+v", got)
	}
	s = NewBoardSearch("quick", "")
	_ = s.Add(ctx, rows[0])
	got, _ = s.Results(ctx)
	if len(got) != 0 {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		q     string
		score float64
	}{{"12", 1000}, {"1", 700}, {"2", 400}, {"(12)", 1000}, {"", 200}} {
		s = NewBoardSearch("jump", tc.q)
		_ = s.Add(ctx, rows[2])
		got, _ = s.Results(ctx)
		if len(got) != 1 || got[0].Score != tc.score {
			t.Fatalf("jump %q: %+v", tc.q, got)
		}
	}
	s = NewBoardSearch("board", "x")
	for _, r := range []BoardSearchHit{{Kind: "board-entry", Topic: "a", Entry: "e1", Title: "x", At: 1}, {Kind: "board-entry", Topic: "a", Entry: "e2", Title: "x", At: 2}, {Kind: "board-entry", Topic: "a", Entry: "e3", Title: "x", At: 2}, {Kind: "board-entry", Topic: "a", Entry: "e1", Title: "x", At: 3}} {
		_ = s.Add(ctx, r)
	}
	got, _ = s.Results(ctx)
	if len(got) != 3 || got[0].Entry != "e1" || got[1].Entry != "e2" || got[2].Entry != "e3" {
		t.Fatalf("dedup/recency/stability: %+v", got)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if !errors.Is(s.Add(canceled, rows[0]), context.Canceled) {
		t.Fatal("Add ignored cancellation")
	}
	if _, err := s.Results(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := NewBoardSearch("invalid", "").Add(ctx, rows[0]); err == nil {
		t.Fatal("invalid mode accepted")
	}
}

func boardSearchFixture() State {
	s := State{Seq: 150, EntrySeq: 140, Counter: 3, PanelCounter: 1, Labels: map[string]string{"a": "검색 기능"}, Items: []Item{
		{ID: 1, Topic: "a", Class: ClassCheck, Status: StatusAnswered, Title: "settled", Answer: "answer", AnsweredAt: "2026-12-01T00:00:00Z"},
		{ID: 2, Topic: "a", Class: ClassCheck, Status: StatusAnswered, Title: "undated", Answer: "legacy"},
		{ID: 3, Topic: "a", Class: ClassCheck, Status: StatusOpen, Title: "open"},
	}}
	d := TopicDoc{Name: "a", Body: "Visible **body** <script>scriptsecret</script>\n\n<span hidden>hiddensecret</span>\n\n<div data-secret='attributesecret'>markupvisible</div>", Entries: []Entry{
		{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "panel", Recap: "historical", Text: strings.Repeat("oversized ", 30000) + "oldneedle"},
		{ID: "e2", Kind: EntryAgent, Role: EntryRoleReply, ForPanel: "p1", ForEntry: "e1", Text: "oldpaired " + strings.Repeat("r", 300000)},
		{ID: "e3", Kind: EntrySystem, ItemID: 1, Text: "Item {{1}} answered [check]: answer"},
		{ID: "e4", Kind: EntryPanel, PanelID: "p1", PanelName: "panel", Recap: "latest", Text: "newneedle"},
		{ID: "e5", Kind: EntryAgent, Role: EntryRoleReply, ForPanel: "p1", ForEntry: "e4", Text: "newpaired"},
	}}
	for i := 6; i <= 140; i++ {
		d.Entries = append(d.Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: fmt.Sprintf("history %d", i), At: "2026-12-01T00:00:00Z"})
	}
	s.Topics = []TopicDoc{d}
	return s
}

func boardSearchRun(t *testing.T, b *BoardDB, mode, q string) []BoardSearchHit {
	t.Helper()
	s := NewBoardSearch(mode, q)
	if err := ScanBoardSearch(context.Background(), b.Instance(), b.Revision(), func(fn func(*BoardDB)) bool { fn(b); return true }, s); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Results(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return hits
}

func TestBoardSearchMockupFallbackText(t *testing.T) {
	const token = "mockup-fallback-search-token"
	dir := createDisplayDB(t, State{
		EntrySeq: 1, PanelCounter: 1,
		Topics: []TopicDoc{{
			Name: "mockup-topic",
			Entries: []Entry{{
				ID:        "e1",
				Kind:      EntryPanel,
				PanelID:   "p1",
				PanelName: "mockup-panel",
				Recap:     "snapshot",
				Text:      "# Generated mockup\n\n" + token,
				Mockup:    &MockupMeta{Root: "index.html", SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
			}},
		}},
	})
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})

	hits := boardSearchRun(t, b, "board", token)
	found := false
	for _, hit := range hits {
		if hit.Kind != "board-entry" {
			continue
		}
		if hit.Topic != "mockup-topic" || hit.Entry != "e1" || hit.Panel != "p1" || hit.EntryKind != EntryPanel {
			t.Fatalf("unexpected board-entry hit: %+v", hit)
		}
		if !strings.Contains(hit.Title, token) {
			t.Fatalf("fallback token missing from title: %+v", hit)
		}
		found = true
	}
	if !found {
		t.Fatalf("mockup fallback board-entry missing from hits: %+v", hits)
	}
	if hits := boardSearchRun(t, b, "board", "unrelated-board-search-term"); len(hits) != 0 {
		t.Fatalf("unrelated query matched: %+v", hits)
	}
}

func TestBoardSearchColdFullSparseAndNavigation(t *testing.T) {
	dir := createDisplayDB(t, boardSearchFixture())
	var o displayObserver
	opts := o.options()
	opens := 0
	opts.beforeSQLiteOpen = func(ctx context.Context, until time.Time) (context.Context, time.Time) { opens++; return ctx, until }
	cold := openTestBoardDB(t, dir, nil, opts)
	var writesBefore int
	if err := cold.db.QueryRow("SELECT total_changes()").Scan(&writesBefore); err != nil {
		t.Fatal(err)
	}
	if cold.full || len(cold.state.Topics[0].Entries) != 0 {
		t.Fatal("fixture is not cold")
	}
	// Deliberately leave only some tail entries and two nonadjacent old anchors
	// resident. No numeric adjacency may justify skipping the intervening SQL rows.
	cold.display.Topics["a"].Entries = []Entry{boardSearchFixture().Topics[0].Entries[0], boardSearchFixture().Topics[0].Entries[3], boardSearchFixture().Topics[0].Entries[138]}
	modes := []struct{ mode, q string }{{"quick", "needle"}, {"board", ""}, {"jump", "p1"}, {"board", "paired"}, {"board", "history"}, {"board", "oldneedle"}}
	want := make([][]BoardSearchHit, len(modes))
	for i, tc := range modes {
		want[i] = boardSearchRun(t, cold, tc.mode, tc.q)
	}
	var writesAfter int
	if err := cold.db.QueryRow("SELECT total_changes()").Scan(&writesAfter); err != nil {
		t.Fatal(err)
	}
	if opens != 1 || writesBefore != writesAfter {
		t.Fatalf("warm opens=%d writes=%d", opens-1, writesAfter-writesBefore)
	}
	if cold.full || o.count("entries-full-load") != 0 || o.count("display-summary-rebuild") != 0 {
		t.Fatalf("search promoted/rebuilt: %v", o.stages)
	}
	if len(want[4]) != 135 {
		t.Fatalf("cold gap lost rows: %d", len(want[4]))
	}
	if err := cold.Close(); err != nil {
		t.Fatal(err)
	}
	full := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	_ = full.State()
	if !full.full {
		t.Fatal("oracle is not full")
	}
	for i, tc := range modes {
		got := boardSearchRun(t, full, tc.mode, tc.q)
		if !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("cold/full mismatch %v: got %d want %d", tc, len(got), len(want[i]))
		}
	}
	hits := boardSearchRun(t, full, "board", "")
	found := map[string]BoardSearchHit{}
	for _, h := range hits {
		found[h.Kind+"/"+h.Entry+"/"+h.ID] = h
		if h.Entry == "e2" || h.Entry == "e5" {
			t.Fatal("paired reply became separate result")
		}
	}
	for _, tc := range []struct {
		key   string
		after int
	}{{"board-entry/e1/", 137}, {"board-entry/e4/", 135}, {"board-panel/e4/", 135}, {"board-item/e3/1", 136}} {
		h, ok := found[tc.key]
		if !ok || h.VisibleAfter == nil || *h.VisibleAfter != tc.after {
			t.Fatalf("anchor %s: %+v", tc.key, h)
		}
	}
	for _, h := range hits {
		if (h.ID == "2" || h.ID == "3") && (h.Entry != "" || h.VisibleAfter != nil) {
			t.Fatalf("invented anchor: %+v", h)
		}
	}
	for _, q := range []string{"scriptsecret", "hiddensecret", "attributesecret", "ForEntry", "entry_json"} {
		if got := boardSearchRun(t, full, "board", q); len(got) != 0 {
			t.Fatalf("hidden %q: %+v", q, got)
		}
	}
	if len(boardSearchRun(t, full, "board", "markupvisible")) != 1 {
		t.Fatal("visible body missing")
	}
}

func TestBoardSearchStaleSummaryAdmissionAndCancellation(t *testing.T) {
	dir := createDisplayDB(t, boardSearchFixture())
	raw, err := openBoardDBHandle(dir, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.db.Exec(`UPDATE display_summary SET payload='bad' WHERE topic_dir='$stamp'`); err != nil {
		t.Fatal(err)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	var o displayObserver
	b := openTestBoardDB(t, dir, nil, o.options())
	if o.count("display-summary-rebuild") != 1 || o.count("entries-full-load") != 1 {
		t.Fatalf("cold rebuild missing: %v", o.stages)
	}
	_ = boardSearchRun(t, b, "board", "history")
	if o.count("display-summary-rebuild") != 1 || o.count("entries-full-load") != 1 {
		t.Fatalf("search rebuilt again: %v", o.stages)
	}
	ctx, cancel := context.WithCancel(context.Background())
	visits := 0
	err = ScanBoardSearch(ctx, b.Instance(), b.Revision(), func(fn func(*BoardDB)) bool { visits++; fn(b); cancel(); return true }, NewBoardSearch("board", "history"))
	if !errors.Is(err, context.Canceled) || visits != 1 {
		t.Fatalf("cancellation=%v visits=%d", err, visits)
	}
	err = ScanBoardSearch(context.Background(), b.Instance(), b.Revision()+1, func(fn func(*BoardDB)) bool { fn(b); return true }, NewBoardSearch("board", ""))
	if !errors.Is(err, ErrBoardSearchChanged) {
		t.Fatal(err)
	}
}

func TestBoardSearchBatchBudgets(t *testing.T) {
	dir := createDisplayDB(t, boardSearchFixture())
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	before, total, oversized := 0, 0, 0
	for {
		b.mu.Lock()
		rows, err := b.boardSearchEntriesLocked(context.Background(), 0, before)
		b.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			break
		}
		if len(rows) > boardSearchBatchRecords {
			t.Fatalf("records=%d", len(rows))
		}
		size := 0
		for _, raw := range rows {
			e, err := raw.decode()
			if err != nil {
				t.Fatal(err)
			}
			size += boardSearchEntryBytes(e)
			before = raw.seq
			total++
		}
		if size > boardSearchBatchBytes {
			if len(rows) != 1 {
				t.Fatalf("oversized batch has %d rows", len(rows))
			}
			oversized++
		}
	}
	if total != 140 || oversized != 2 || b.full {
		t.Fatalf("total=%d oversized=%d full=%v", total, oversized, b.full)
	}
}

func TestBoardSearchVisibleMarkdownDialect(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"CJK emphasis", "한글**(괄호)**은", "한글(괄호)은"},
		{"table", "| 이름 | 값 |\n| --- | --- |\n| 검색 | 기능 |", "이름 값 검색 기능"},
		{"strike", "~~삭제~~ ~유지~", "삭제 ~유지~"},
		{"tasks", "- [x] 완료\n- [ ] 대기", "완료 대기"},
		{"hidden noise", "표시 <span hidden>비밀</span><span aria-hidden=\"true\">잡음</span><span style=\"display: none\">숨김</span><script>scriptsecret</script><style>stylesecret</style><iframe src=\"external\">mockupsecret</iframe>", "표시"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := newBoardSearchText().plain(context.Background(), tc.source)
			if err != nil || got != tc.want {
				t.Fatalf("plain=%q err=%v want=%q", got, err, tc.want)
			}
		})
	}
	// Exercise the scanner too: body rows must use the same dialect and omit noise.
	state := State{Topics: []TopicDoc{{Name: "dialect", Body: "한글**(괄호)**은\n\n~~삭제~~\n\n<span hidden>hiddennoise</span>"}}}
	b := openTestBoardDB(t, createDisplayDB(t, state), nil, BoardDBOptions{})
	hits := boardSearchRun(t, b, "board", "괄호")
	if len(hits) != 1 || hits[0].Kind != "board-body" || hits[0].Title != "한글(괄호)은 삭제" {
		t.Fatalf("body normalization: %+v", hits)
	}
	if hits := boardSearchRun(t, b, "board", "hiddennoise"); len(hits) != 0 {
		t.Fatalf("hidden body: %+v", hits)
	}
}

func TestBoardSearchCompactSpanParity(t *testing.T) {
	ctx := context.Background()
	for _, span := range []int{40, 41} {
		text := "a" + strings.Repeat("x", span-2) + "b"
		for _, tc := range []struct {
			mode, kind, title, hint string
			want                    bool
			score                   float64
		}{
			{"quick", "board-panel", "unrelated", text, span == 40, 709.2},
			{"board", "board-body", text, "", span == 40, 109.2},
			{"board", "board-entry", text, "", true, 180 + max(1, 32-float64(span-2)*0.6)},
		} {
			t.Run(fmt.Sprintf("%s/%s/%d", tc.mode, tc.kind, span), func(t *testing.T) {
				s := NewBoardSearch(tc.mode, "ab")
				if err := s.Add(ctx, BoardSearchHit{Kind: tc.kind, Topic: "topic", Title: tc.title, Hint: tc.hint}); err != nil {
					t.Fatal(err)
				}
				hits, err := s.Results(ctx)
				if err != nil || (len(hits) == 1) != tc.want {
					t.Fatalf("hits=%+v err=%v want match=%v", hits, err, tc.want)
				}
				if tc.want && (hits[0].Score < tc.score-0.000001 || hits[0].Score > tc.score+0.000001) {
					t.Fatalf("score=%v want=%v", hits[0].Score, tc.score)
				}
				if tc.mode == "quick" && len(hits) > 0 && len(hits[0].Indices) != 0 {
					t.Fatalf("fallback title highlights: %+v", hits[0])
				}
			})
		}
	}
}

func TestBoardSearchSettledNavigation(t *testing.T) {
	state := boardSearchFixture()
	state.Items[2].Answer = "open answer"
	for i := range state.Items {
		state.Items[i].Title += " match"
		state.Items[i].Answer += " match"
	}
	b := openTestBoardDB(t, createDisplayDB(t, state), nil, BoardDBOptions{})
	for _, tc := range []struct{ mode, query string }{{"quick", "match"}, {"board", "match"}, {"jump", ""}} {
		t.Run(tc.mode, func(t *testing.T) {
			// Use numeric queries for jump so both item and answer identities match.
			hits := boardSearchRun(t, b, tc.mode, tc.query)
			if tc.mode == "jump" {
				hits = nil
				for _, id := range []string{"1", "2", "3"} {
					hits = append(hits, boardSearchRun(t, b, tc.mode, id)...)
				}
			}
			seen := map[string]bool{}
			for _, h := range hits {
				want := (h.Kind == "board-item" || h.Kind == "board-answer") && h.ID != "3"
				if h.Settled != want {
					t.Fatalf("settled: %+v, want %v", h, want)
				}
				if h.Kind == "board-item" || h.Kind == "board-answer" {
					seen[h.Kind+"/"+h.ID] = true
					if (h.ID == "1") != (h.Entry != "") {
						t.Fatalf("anchor: %+v", h)
					}
				}
				raw, err := json.Marshal(h)
				if err != nil {
					t.Fatal(err)
				}
				var wire map[string]any
				if err := json.Unmarshal(raw, &wire); err != nil {
					t.Fatal(err)
				}
				value, present := wire["settled"]
				if present != want || (present && value != true) {
					t.Fatalf("wire: %s", raw)
				}
			}
			for _, kind := range []string{"board-item", "board-answer"} {
				if tc.mode == "jump" && kind == "board-answer" {
					continue
				}
				for _, id := range []string{"1", "2", "3"} {
					if !seen[kind+"/"+id] {
						t.Fatalf("missing %s/%s", kind, id)
					}
				}
			}
		})
	}
}
