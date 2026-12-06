package wswhiteboard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Reused entry IDs lose all three sparse fact kinds: first-batch inputs,
// panel versions and created-item metadata. The replacement also changes the
// visible tail, removes a topic and reuses its entry ID in a different topic.
func summaryReplacementFixture() (State, State) {
	old := State{Seq: 1, EntrySeq: 5, PanelCounter: 1, Counter: 1,
		Items: []Item{{ID: 1, Topic: "work", Class: ClassCheck, Status: StatusOpen, Title: "old ask"}},
		Topics: []TopicDoc{{Name: "work", Entries: []Entry{
			{ID: "e1", Seq: 1, Kind: EntryAgent, Text: "old batch"},
			{ID: "e2", Seq: 2, Kind: EntryAgent, Text: "old input", Inputs: json.RawMessage(`[{"excerpt":"obsolete input","sent_at":1234567890000}]`)},
			{ID: "e3", Seq: 3, Kind: EntryPanel, PanelID: "p1", PanelName: "old", Text: "old panel"},
			{ID: "e4", Seq: 4, Kind: EntrySystem, ItemID: 1, Text: "Item {{1}} added [check]"},
		}}, {Name: "retired", Entries: []Entry{{ID: "e5", Seq: 5, Kind: EntryAgent, Text: "retired"}}}},
	}
	next := State{Seq: 9, EntrySeq: 5, Topics: []TopicDoc{{Name: "work", Entries: []Entry{
		{ID: "e1", Seq: 9, Kind: EntryAgent, Text: "replacement batch"},
		{ID: "e2", Seq: 9, Kind: EntrySystem, Text: "non-first plain log"},
		{ID: "e3", Seq: 9, Kind: EntrySystem, Text: "no panel now"},
		{ID: "e4", Seq: 9, Kind: EntrySystem, Text: dashboardAnswerRevisionPrefix + "hidden"},
	}}, {Name: "new", Entries: []Entry{{ID: "e5", Seq: 10, Kind: EntryAgent, Text: "new topic"}}}}}
	for _, state := range []*State{&old, &next} {
		for i := range state.Topics {
			for j := range state.Topics[i].Entries {
				state.Topics[i].Entries[j].At = time.Date(2026, 12, 6, 0, 0, j, 0, time.UTC).Format(time.RFC3339Nano)
			}
		}
	}
	return old, next
}

func summaryRowsForTest(t *testing.T, b *BoardDB) map[string]string {
	t.Helper()
	rows, err := b.db.Query("SELECT topic_dir,payload FROM display_summary")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			t.Fatal(err)
		}
		out[key] = raw
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func assertReplacementSummary(t *testing.T, got, fresh *BoardDB) {
	t.Helper()
	in := historyInput()
	for _, lang := range []string{"en", "ko"} {
		for _, name := range []string{"work", "new", "retired"} {
			for _, before := range []bool{false, true} {
				for cursor := 0; cursor <= 6; cursor++ {
					a, _, _, err := got.TopicRange(name, cursor, 1, before)
					if err != nil {
						t.Fatal(err)
					}
					b, _, _, err := fresh.TopicRange(name, cursor, 1, before)
					if err != nil {
						t.Fatal(err)
					}
					ah, err := RenderRangeRows(a, in, lang)
					if err != nil {
						t.Fatal(err)
					}
					bh, err := RenderRangeRows(b, in, lang)
					if err != nil {
						t.Fatal(err)
					}
					if ah != bh || !reflect.DeepEqual(a.FirstSeq, b.FirstSeq) || !reflect.DeepEqual(a.LastSeq, b.LastSeq) || a.Remaining != b.Remaining {
						t.Fatalf("%s/%s before=%t cursor=%d differs from fresh import\nwant %s\ngot %s", lang, name, before, cursor, bh, ah)
					}
				}
			}
			for _, tail := range []int{1, 2, DisplayTail} {
				render := func(board *BoardDB) []TopicFragment {
					p, _, _, err := board.HistoryTopics([]string{name}, tail)
					if err != nil {
						t.Fatal(err)
					}
					v := BuildProjectedView(p, in)
					v.Lang = lang
					fragments, err := RenderTopicTailFragmentsReuse(v, []string{name}, nil)
					if err != nil {
						t.Fatal(err)
					}
					return fragments
				}
				assertHistoryHTML(t, render(fresh), render(got))
			}
		}
	}
	// Also compare persisted sparse facts, including metadata that may not
	// affect the replacement row's kind. No old fact may wait for a later read.
	a, b := summaryRowsForTest(t, got), summaryRowsForTest(t, fresh)
	for _, key := range []string{"$range:e2", "$range:e3", "$range:e4", "$future:e2"} {
		if a[key] != b[key] {
			t.Fatalf("stale disposable row %s: %s", key, a[key])
		}
	}
	for _, name := range []string{"work", "new"} {
		if a[tailShellPrefix+got.topicDirs[name]] != b[tailShellPrefix+fresh.topicDirs[name]] {
			t.Fatalf("tail shells differ for %s", name)
		}
	}
}

func TestBoardDBDisplayArchiveResetDerivedSummary(t *testing.T) {
	old, next := summaryReplacementFixture()
	source := openTestBoardDB(t, createDisplayDB(t, next), nil, BoardDBOptions{})
	archive, err := source.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "replacement.zip")
	if err := os.WriteFile(path, archive, 0600); err != nil {
		t.Fatal(err)
	}
	fresh, _, err := LoadNewBoardDB(t.TempDir(), path, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	freshDir := fresh.dir
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	fresh = openTestBoardDB(t, freshDir, nil, BoardDBOptions{})

	dir := createDisplayDB(t, old)
	fail := false
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{Fault: func(stage string) error {
		if fail && stage == "transaction-before-commit" {
			return folderCrash
		}
		return nil
	}})
	rows := summaryRowsForTest(t, board)
	var first, panel, created rangeEntryFact
	for key, dst := range map[string]*rangeEntryFact{"$range:e2": &first, "$range:e3": &panel, "$range:e4": &created} {
		if err := json.Unmarshal([]byte(rows[key]), dst); err != nil {
			t.Fatal(err)
		}
	}
	if !first.First || len(first.Inputs) == 0 || panel.Version == nil || len(created.Created) == 0 {
		t.Fatal("fixture lacks old sparse facts")
	}
	if _, err := board.db.Exec("INSERT INTO display_summary(topic_dir,payload) VALUES('$future:e2','obsolete')"); err != nil {
		t.Fatal(err)
	}
	prior := summaryRowsForTest(t, board)
	fail = true
	if _, _, err := board.LoadArchive(path, stateNow); !errors.Is(err, folderCrash) {
		t.Fatalf("archive fault: %v", err)
	}
	if !reflect.DeepEqual(prior, summaryRowsForTest(t, board)) {
		t.Fatal("failed replacement changed disposable rows")
	}
	fail = false
	if _, _, err := board.LoadArchive(path, stateNow); err != nil {
		t.Fatal(err)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	board = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if board.full {
		t.Fatal("comparison must exercise cold persisted facts")
	}
	assertReplacementSummary(t, board, fresh)
}

func TestBoardDBDisplayRebuildResetDerivedSummary(t *testing.T) {
	old, next := summaryReplacementFixture()
	oldFacts := buildBoardDisplay(&old, nil, nil).Topics["work"].Range
	for _, mode := range []string{"format", "old-writer-generation", "missing-stamp", "import", "create"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			// Import may resume a schema-only recovery DB. Create instead
			// refuses the existing DB, even when it has no authority rows.
			if mode != "import" && mode != "create" {
				dir = createDisplayDB(t, next)
			} else if mode == "import" {
				makeLegacyBoard(t, dir, &next)
			}
			raw, err := openBoardDBHandle(dir, BoardDBOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for id, fact := range oldFacts {
				if id == "e1" {
					continue
				}
				if _, err := raw.db.Exec("INSERT INTO display_summary(topic_dir,payload) VALUES(?,?) ON CONFLICT(topic_dir) DO UPDATE SET payload=excluded.payload", rangeFactPrefix+id, folderJSON(fact)); err != nil {
					t.Fatal(err)
				}
			}
			for _, key := range []string{tailShellPrefix + "t1", "$future:e2"} {
				if _, err := raw.db.Exec("INSERT INTO display_summary(topic_dir,payload) VALUES(?,'obsolete') ON CONFLICT(topic_dir) DO UPDATE SET payload=excluded.payload", key); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "format":
				_, err = raw.db.Exec("UPDATE display_summary SET payload=? WHERE topic_dir='$stamp'", folderJSON(boardDisplayStamp{1, summaryFormat - 1}))
			case "old-writer-generation":
				// 0.55.1 writes authority and increments generation while
				// ignoring the new binary's unknown disposable side table.
				_, err = raw.db.Exec("UPDATE board_meta SET generation=generation+1")
			case "missing-stamp":
				_, err = raw.db.Exec("DELETE FROM display_summary WHERE topic_dir='$stamp'")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
			var o displayObserver
			var board *BoardDB
			if mode == "create" {
				board, err = CreateBoardDB(dir, &next, o.options())
				if !errors.Is(err, os.ErrExist) || board != nil {
					t.Fatalf("create must refuse an existing DB: %v", err)
				}
				return
			} else {
				board = openTestBoardDB(t, dir, nil, o.options())
			}
			if mode != "create" && mode != "import" && o.count("display-summary-rebuild") != 1 {
				t.Fatal("invalid stamp must rebuild once")
			}
			if err := board.Close(); err != nil {
				t.Fatal(err)
			}
			var reopened displayObserver
			board = openTestBoardDB(t, dir, nil, reopened.options())
			if reopened.count("display-summary-rebuild") != 0 {
				t.Fatal("new stamp did not survive reopen")
			}
			fresh := openTestBoardDB(t, createDisplayDB(t, next), nil, BoardDBOptions{})
			assertReplacementSummary(t, board, fresh)
			t.Logf("%s reset sparse facts and tail shells", mode)
		})
	}
}
