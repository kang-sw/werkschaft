package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func assertDeltaMatchesFullRows(t *testing.T, label string, before, after *State, known map[string]string, nextTopic int, detach bool) (boardDBRows, boardDBRows, boardDeltaChanges) {
	t.Helper()
	committedOwners := buildPanelOwners(before)
	beforeRows, afterRows, delta, err := boardRowsDelta(before, after, known, nextTopic, detach, committedOwners)
	if err != nil {
		t.Fatalf("%s: boardRowsDelta(detach=%v) err = %v", label, detach, err)
	}
	fullRows, err := boardRows(after, known, nextTopic, before)
	if err != nil {
		t.Fatalf("%s: boardRows err = %v", label, err)
	}
	if !bytes.Equal(afterRows.State, fullRows.State) {
		t.Fatalf("%s: State JSON mismatch\ndelta: %s\nfull:  %s", label, afterRows.State, fullRows.State)
	}
	if !bytes.Equal(afterRows.ItemOrder, fullRows.ItemOrder) {
		t.Fatalf("%s: ItemOrder JSON mismatch\ndelta: %s\nfull:  %s", label, afterRows.ItemOrder, fullRows.ItemOrder)
	}
	if afterRows.NextTopic != fullRows.NextTopic {
		t.Fatalf("%s: NextTopic = %d, want %d", label, afterRows.NextTopic, fullRows.NextTopic)
	}
	if !reflect.DeepEqual(afterRows.Dirs, fullRows.Dirs) {
		t.Fatalf("%s: Dirs = %#v, want %#v", label, afterRows.Dirs, fullRows.Dirs)
	}
	if len(afterRows.Topics) != len(fullRows.Topics) {
		t.Fatalf("%s: len(Topics) = %d, want %d", label, len(afterRows.Topics), len(fullRows.Topics))
	}
	for dir, fullRow := range fullRows.Topics {
		gotRow, ok := afterRows.Topics[dir]
		if !ok {
			t.Fatalf("%s: missing dir %q in delta afterRows", label, dir)
		}
		if gotRow.Dir != fullRow.Dir || gotRow.Key != fullRow.Key || gotRow.Position != fullRow.Position {
			t.Fatalf("%s: topic %q header mismatch: got (%q,%q,%d) want (%q,%q,%d)",
				label, dir, gotRow.Dir, gotRow.Key, gotRow.Position, fullRow.Dir, fullRow.Key, fullRow.Position)
		}
		if gotRow.EntryCount != len(fullRow.Entries) {
			t.Fatalf("%s: topic %q EntryCount = %d, want %d", label, dir, gotRow.EntryCount, len(fullRow.Entries))
		}
		if gotRow.MetaChanged && !bytes.Equal(gotRow.Data, fullRow.Data) {
			t.Fatalf("%s: topic %q Data mismatch\ngot:  %s\nwant: %s", label, dir, gotRow.Data, fullRow.Data)
		}
		var wantNew []boardDBEntryRow
		for _, e := range fullRow.Entries {
			if e.Seq > before.EntrySeq {
				wantNew = append(wantNew, e)
			}
		}
		if !reflect.DeepEqual(gotRow.Entries, wantNew) {
			t.Fatalf("%s: topic %q appended entries mismatch\ngot:  %+v\nwant: %+v", label, dir, gotRow.Entries, wantNew)
		}
	}
	return beforeRows, afterRows, delta
}

func TestBoardRowsDeltaIncrementalParityAndCases(t *testing.T) {
	baseTime := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

	t.Run("single_and_multi_topic_append_and_new_topic_via_apply", func(t *testing.T) {
		dir := t.TempDir()
		st := &State{
			Seq:          1,
			EntrySeq:     2,
			PanelCounter: 1,
			LoadedAt:     baseTime.Format(reaskLayout),
			Labels:       map[string]string{"alpha": "Alpha", "beta": "Beta"},
			Topics: []TopicDoc{
				{
					Name: "alpha",
					Entries: []Entry{
						{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "spec", Text: "v1", At: "2027-01-02T10:00:00Z"},
					},
				},
				{
					Name: "beta",
					Entries: []Entry{
						{ID: "e2", Kind: EntryAgent, Text: "beta log", At: "2027-01-02T10:00:01Z"},
					},
				},
			},
		}
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })

		// 1. Single-topic CoW append via Apply (untouched "beta" hits O(1) fast path).
		before1 := db.State()
		known1 := map[string]string{"alpha": "t1", "beta": "t2"}
		work1, out1, problems1 := applyWork(before1.cloneCoW(), `<wb:topic name="alpha"><wb:log>hello</wb:log></wb:topic>`, Env{Now: baseTime.Add(time.Minute)})
		if work1 == nil || len(problems1) > 0 || out1.Accepted == 0 {
			t.Fatalf("applyWork single = (%+v, %v)", out1, problems1)
		}
		_, after1, d1 := assertDeltaMatchesFullRows(t, "single-append-cow", before1, work1, known1, 2, false)
		assertDeltaMatchesFullRows(t, "single-append-detach", before1, work1, known1, 2, true)
		if !d1.changedTopics["alpha"] || d1.changedTopics["beta"] {
			t.Fatalf("single-append changedTopics = %#v\nbefore1=%s\nwork1=%s\nafter1.beta=%+v", d1.changedTopics, folderJSON(before1), folderJSON(work1), after1.Topics["t2"])
		}
		if d1.neutralAppends {
			t.Fatal("agent log append should clear neutralAppends")
		}

		// Commit via BoardDB.Apply and verify lazy panelOwners population + update.
		_, probs, committed, err := db.Apply(`<wb:topic name="alpha"><wb:log>hello</wb:log></wb:topic>`, Env{Now: baseTime.Add(time.Minute)}, nil)
		if err != nil || !committed || len(probs) > 0 {
			t.Fatalf("Apply single = committed %v probs %v err %v", committed, probs, err)
		}

		// 2. Multi-topic append + new topic with a new panel in one Apply batch.
		before2 := db.State()
		cmd2 := `<wb:topic name="alpha"><wb:panel name="spec" recap="r2">v2</wb:panel></wb:topic>` +
			`<wb:topic name="beta"><wb:log>beta 2</wb:log></wb:topic>` +
			`<wb:topic name="gamma"><wb:panel name="plan" recap="r">gamma v1</wb:panel></wb:topic>`
		work2, out2, problems2 := applyWork(before2.cloneCoW(), cmd2, Env{Now: baseTime.Add(2 * time.Minute)})
		if work2 == nil || len(problems2) > 0 || out2.Accepted == 0 {
			t.Fatalf("applyWork multi = (%+v, %v)", out2, problems2)
		}
		_, _, d2 := assertDeltaMatchesFullRows(t, "multi-new-cow", before2, work2, known1, 2, false)
		assertDeltaMatchesFullRows(t, "multi-new-detach", before2, work2, known1, 2, true)
		if d2.panelOwnerUpdates["p2"] != "gamma" {
			t.Fatalf("panelOwnerUpdates = %#v, want p2->gamma", d2.panelOwnerUpdates)
		}

		_, probs, committed, err = db.Apply(cmd2, Env{Now: baseTime.Add(2 * time.Minute)}, nil)
		if err != nil || !committed || len(probs) > 0 {
			t.Fatalf("Apply multi = committed %v probs %v err %v", committed, probs, err)
		}

		db.mu.Lock()
		ownersCopy := make(map[string]string, len(db.panelOwners))
		for k, v := range db.panelOwners {
			ownersCopy[k] = v
		}
		db.mu.Unlock()
		wantOwners := map[string]string{"p1": "alpha", "p2": "gamma"}
		if !reflect.DeepEqual(ownersCopy, wantOwners) {
			t.Fatalf("BoardDB.panelOwners = %#v, want %#v", ownersCopy, wantOwners)
		}

		// Verify SQLite persistence matches full State on reopen.
		wantState := db.State()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
		if got := reopened.State(); !reflect.DeepEqual(got, wantState) {
			t.Fatalf("reopened state mismatch\nwant %s\ngot  %s", folderJSON(wantState), folderJSON(got))
		}
	})

	t.Run("topic_rename_with_panels_updates_owners_and_blocks_cross_topic_reuse", func(t *testing.T) {
		dir := t.TempDir()
		st := &State{
			Seq:          1,
			EntrySeq:     2,
			PanelCounter: 1,
			LoadedAt:     baseTime.Format(reaskLayout),
			Labels:       map[string]string{"old": "Old", "other": "Other"},
			Topics: []TopicDoc{
				{
					Name: "old",
					Body: "body",
					Entries: []Entry{
						{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "spec", Text: "v1", At: "2027-01-02T10:00:00Z"},
					},
				},
				{
					Name: "other",
					Body: "other body",
					Entries: []Entry{
						{ID: "e2", Kind: EntryAgent, Text: "log", At: "2027-01-02T10:00:01Z"},
					},
				},
			},
		}
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })

		// Rename "old" -> "renamed" AND append an update to p1 in "renamed" in the same commit.
		before := db.State()
		candidate := before.clone()
		candidate.Topics[0].Name = "renamed"
		delete(candidate.Labels, "old")
		candidate.Labels["renamed"] = "Old"
		candidate.EntrySeq++
		candidate.Topics[0].Entries = append(candidate.Topics[0].Entries, Entry{
			ID: "e3", Kind: EntryPanel, PanelID: "p1", PanelName: "spec", Text: "v2", At: "2027-01-02T10:01:00Z",
		})
		assertDeltaMatchesFullRows(t, "rename-with-panel-update", before, candidate, map[string]string{"old": "t1", "other": "t2"}, 2, true)

		if err := db.Update(func(s *State) error {
			s.Topics[0].Name = "renamed"
			delete(s.Labels, "old")
			s.Labels["renamed"] = "Old"
			s.EntrySeq++
			s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{
				ID: "e3", Kind: EntryPanel, PanelID: "p1", PanelName: "spec", Text: "v2", At: "2027-01-02T10:01:00Z",
			})
			return nil
		}); err != nil {
			t.Fatalf("rename update failed: %v", err)
		}

		db.mu.Lock()
		owner := db.panelOwners["p1"]
		db.mu.Unlock()
		if owner != "renamed" {
			t.Fatalf("panelOwners[p1] = %q, want renamed", owner)
		}

		// Subsequent commit creating a fresh topic with the old name "old" must NOT steal p1.
		if err := db.Update(func(s *State) error {
			s.EntrySeq++
			s.Topics = append(s.Topics, TopicDoc{
				Name: "old",
				Entries: []Entry{
					{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryPanel, PanelID: "p1", PanelName: "stolen", Text: "bad", At: "2027-01-02T10:02:00Z"},
				},
			})
			return nil
		}); err == nil || !strings.Contains(err.Error(), "belongs to multiple topics") {
			t.Fatalf("expected panel ownership error for recreated old topic, got %v", err)
		}
	})

	t.Run("cross_topic_panel_collision_cases", func(t *testing.T) {
		base := &State{
			Seq:          1,
			EntrySeq:     2,
			PanelCounter: 2,
			Labels:       map[string]string{"alpha": "Alpha", "beta": "Beta"},
			Topics: []TopicDoc{
				{
					Name: "alpha",
					Entries: []Entry{
						{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "spec", Text: "v1", At: "2027-01-02T10:00:00Z"},
					},
				},
				{
					Name: "beta",
					Entries: []Entry{
						{ID: "e2", Kind: EntryAgent, Text: "log", At: "2027-01-02T10:00:01Z"},
					},
				},
			},
		}
		known := map[string]string{"alpha": "t1", "beta": "t2"}
		owners := buildPanelOwners(base)

		// Case 1: collision against committed panel in untouched topic (both detach=false and detach=true).
		for _, detach := range []bool{false, true} {
			cand := base.cloneCoW()
			if detach {
				cand = base.clone()
			}
			cand.EntrySeq++
			cand.Topics[1].Entries = append(cand.Topics[1].Entries, Entry{
				ID: "e3", Kind: EntryPanel, PanelID: "p1", PanelName: "dup", Text: "x", At: "2027-01-02T10:01:00Z",
			})
			_, _, _, err := boardRowsDelta(base, cand, known, 2, detach, owners)
			if err == nil || !strings.Contains(err.Error(), "panel p1 belongs to multiple topics") {
				t.Fatalf("detach=%v untouched collision err = %v", detach, err)
			}
		}

		// Case 2: collision against renamed topic's panel when colliding topic is BEFORE renamed topic in keys.
		candBefore := base.clone()
		candBefore.Topics[0], candBefore.Topics[1] = candBefore.Topics[1], candBefore.Topics[0]
		// Topics[0] is now "beta", Topics[1] is renamed "alpha" -> "alpha-renamed".
		candBefore.Topics[1].Name = "alpha-renamed"
		delete(candBefore.Labels, "alpha")
		candBefore.Labels["alpha-renamed"] = "Alpha"
		candBefore.EntrySeq++
		candBefore.Topics[0].Entries = append(candBefore.Topics[0].Entries, Entry{
			ID: "e3", Kind: EntryPanel, PanelID: "p1", PanelName: "dup", Text: "x", At: "2027-01-02T10:01:00Z",
		})
		if _, _, _, err := boardRowsDelta(base, candBefore, known, 2, true, owners); err == nil || !strings.Contains(err.Error(), "panel p1 belongs to multiple topics") {
			t.Fatalf("collision before renamed topic err = %v", err)
		}

		// Case 3: collision against renamed topic's panel when colliding topic is AFTER renamed topic in keys.
		candAfter := base.clone()
		candAfter.Topics[0].Name = "alpha-renamed"
		delete(candAfter.Labels, "alpha")
		candAfter.Labels["alpha-renamed"] = "Alpha"
		candAfter.EntrySeq++
		candAfter.Topics[1].Entries = append(candAfter.Topics[1].Entries, Entry{
			ID: "e3", Kind: EntryPanel, PanelID: "p1", PanelName: "dup", Text: "x", At: "2027-01-02T10:01:00Z",
		})
		if _, _, _, err := boardRowsDelta(base, candAfter, known, 2, true, owners); err == nil || !strings.Contains(err.Error(), "panel p1 belongs to multiple topics") {
			t.Fatalf("collision after renamed topic err = %v", err)
		}

		// Case 4: two newly appended panels with same PanelID in two topics in one commit.
		candNewDup := base.cloneCoW()
		candNewDup.EntrySeq += 2
		candNewDup.Topics[0].Entries = append(candNewDup.Topics[0].Entries, Entry{
			ID: "e3", Kind: EntryPanel, PanelID: "p2", PanelName: "new", Text: "a", At: "2027-01-02T10:01:00Z",
		})
		candNewDup.Topics[1].Entries = append(candNewDup.Topics[1].Entries, Entry{
			ID: "e4", Kind: EntryPanel, PanelID: "p2", PanelName: "new", Text: "b", At: "2027-01-02T10:01:01Z",
		})
		if _, _, _, err := boardRowsDelta(base, candNewDup, known, 2, false, owners); err == nil || !strings.Contains(err.Error(), "panel p2 belongs to multiple topics") {
			t.Fatalf("same-commit new panel collision err = %v", err)
		}
	})

	t.Run("neutral_appends_detection", func(t *testing.T) {
		base := &State{
			Seq:      1,
			EntrySeq: 1,
			Topics: []TopicDoc{
				{Name: "alpha", Entries: []Entry{{ID: "e1", Kind: EntryAgent, Text: "init", At: "2027-01-02T10:00:00Z"}}},
			},
		}
		known := map[string]string{"alpha": "t1"}
		owners := buildPanelOwners(base)

		// Neutral system event (not authority, not marker).
		candNeutral := base.cloneCoW()
		candNeutral.EntrySeq = 2
		candNeutral.Topics[0].Entries = append(candNeutral.Topics[0].Entries, Entry{
			ID: "e2", Kind: EntrySystem, Text: "agent spawned", AgentEvent: json.RawMessage(`{"kind":"spawn"}`), At: "2027-01-02T10:01:00Z",
		})
		_, _, dNeutral, err := boardRowsDelta(base, candNeutral, known, 1, false, owners)
		if err != nil {
			t.Fatal(err)
		}
		if !dNeutral.neutralAppends {
			t.Fatal("neutral system entry cleared neutralAppends")
		}

		// Revision marker entry clears neutralAppends.
		candMarker := base.cloneCoW()
		candMarker.EntrySeq = 2
		candMarker.Topics[0].Entries = append(candMarker.Topics[0].Entries, Entry{
			ID: "e2", Kind: EntrySystem, Text: revisionMarkerText, BoardNotice: json.RawMessage(`{"revision_marker":true}`), At: "2027-01-02T10:01:00Z",
		})
		_, _, dMarker, err := boardRowsDelta(base, candMarker, known, 1, false, owners)
		if err != nil {
			t.Fatal(err)
		}
		if dMarker.neutralAppends {
			t.Fatal("revision marker failed to clear neutralAppends")
		}

		// Authority entry (EntryAgent) clears neutralAppends.
		candAuth := base.cloneCoW()
		candAuth.EntrySeq = 2
		candAuth.Topics[0].Entries = append(candAuth.Topics[0].Entries, Entry{
			ID: "e2", Kind: EntryAgent, Text: "work", At: "2027-01-02T10:01:00Z",
		})
		_, _, dAuth, err := boardRowsDelta(base, candAuth, known, 1, false, owners)
		if err != nil {
			t.Fatal(err)
		}
		if dAuth.neutralAppends {
			t.Fatal("authority entry failed to clear neutralAppends")
		}
	})

	t.Run("multi_topic_metadata_only_items_unchanged", func(t *testing.T) {
		// Verify lazy newItems map construction when itemsUnchanged == true and
		// many topics have metaChanged (topic insert/reorder shifting position +
		// label updates across topics that own items).
		base := &State{
			Seq:          5,
			EntrySeq:     4,
			LoadedAt:     baseTime.Format(reaskLayout),
			Labels:       map[string]string{"b": "B", "c": "C", "d": "D"},
			CloseResults: map[string]string{},
			Topics: []TopicDoc{
				{Name: "b", Body: "body-b", Entries: []Entry{{ID: "e1", Kind: EntryAgent, Text: "b1", At: "2027-01-02T10:00:00Z"}}},
				{Name: "c", Body: "body-c", Entries: []Entry{{ID: "e2", Kind: EntryAgent, Text: "c1", At: "2027-01-02T10:00:01Z"}}},
				{Name: "d", Body: "body-d", Entries: []Entry{{ID: "e3", Kind: EntryAgent, Text: "d1", At: "2027-01-02T10:00:02Z"}}},
				{Name: "e", Body: "body-e", Entries: []Entry{{ID: "e4", Kind: EntryAgent, Text: "e1", At: "2027-01-02T10:00:03Z"}}},
			},
			Items: []Item{
				{ID: 1, Topic: "b", Class: ClassTechnical, Title: "B item 1", Status: StatusOpen},
				{ID: 2, Topic: "c", Class: ClassPolicy, Title: "C item 1", Status: StatusOpen},
				{ID: 3, Topic: "d", Class: ClassTechnical, Title: "D item 1", Status: StatusAnswered, Answer: "ok"},
				{ID: 4, Topic: "b", Class: ClassCheck, Title: "B item 2", Status: StatusOpen},
				{ID: 5, Topic: "e", Class: ClassTechnical, Title: "E item 1", Status: StatusOpen},
			},
		}
		known := map[string]string{"b": "t1", "c": "t2", "d": "t3", "e": "t4"}

		// Insert topic "a" at position 0 (shifting positions of b, c, d, e) and
		// update labels on c and d without touching State.Items at all.
		after := base.cloneCoW()
		after.Seq++
		after.Labels["c"] = "C-updated"
		after.Labels["d"] = "D-updated"
		after.Topics = append([]TopicDoc{{Name: "a", Body: "body-a"}}, after.Topics...)

		_, afterRows, delta := assertDeltaMatchesFullRows(t, "multi-meta-items-unchanged-cow", base, after, known, 4, false)
		assertDeltaMatchesFullRows(t, "multi-meta-items-unchanged-detach", base, after, known, 4, true)
		for _, topic := range []string{"a", "b", "c", "d", "e"} {
			if !delta.changedTopics[topic] {
				t.Fatalf("expected %q in changedTopics (position or label changed): %#v", topic, delta.changedTopics)
			}
		}
		if len(delta.changedItemTopics) != 1 || !delta.changedItemTopics["a"] {
			t.Fatalf("unexpected changedItemTopics = %#v, want only new topic 'a'", delta.changedItemTopics)
		}
		// Verify serialized topic metadata retained every topic's exact items.
		var metaB boardDBTopic
		if err := json.Unmarshal(afterRows.Topics["t1"].Data, &metaB); err != nil {
			t.Fatal(err)
		}
		if len(metaB.Items) != 2 || metaB.Items[0].ID != 1 || metaB.Items[1].ID != 4 {
			t.Fatalf("topic b serialized items = %+v, want IDs [1, 4]", metaB.Items)
		}
	})
}

func TestBoardDBRollbackAndStateReplacementResetPanelOwners(t *testing.T) {
	baseTime := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	failCommit := false
	errInjected := errors.New("injected commit rollback")
	st := &State{
		Seq:          1,
		EntrySeq:     1,
		PanelCounter: 1,
		LoadedAt:     baseTime.Format(reaskLayout),
		Topics: []TopicDoc{
			{
				Name: "alpha",
				Entries: []Entry{
					{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "spec", Text: "v1", At: "2027-01-02T10:00:00Z"},
				},
			},
			{
				Name: "beta",
				Body: "beta",
			},
		},
	}
	db, err := CreateBoardDB(dir, st, BoardDBOptions{
		Fault: func(stage string) error {
			if failCommit && stage == "transaction-before-commit" {
				return errInjected
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// 1. Validation rollback: attempt to add new panel p2 AND collide on p1 in beta.
	err = db.Update(func(s *State) error {
		s.PanelCounter = 2
		s.EntrySeq += 2
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{
			ID: "e2", Kind: EntryPanel, PanelID: "p2", PanelName: "new", Text: "ok", At: "2027-01-02T10:01:00Z",
		})
		s.Topics[1].Entries = append(s.Topics[1].Entries, Entry{
			ID: "e3", Kind: EntryPanel, PanelID: "p1", PanelName: "dup", Text: "bad", At: "2027-01-02T10:01:01Z",
		})
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "belongs to multiple topics") {
		t.Fatalf("validation error = %v", err)
	}
	db.mu.Lock()
	if _, leaked := db.panelOwners["p2"]; leaked || db.panelOwners["p1"] != "alpha" {
		db.mu.Unlock()
		t.Fatalf("validation failure mutated panelOwners: %#v", db.panelOwners)
	}
	db.mu.Unlock()

	// 2. Transaction commit rollback: valid panel p2 in alpha fails at transaction-before-commit.
	failCommit = true
	err = db.Update(func(s *State) error {
		s.PanelCounter = 2
		s.EntrySeq++
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{
			ID: "e2", Kind: EntryPanel, PanelID: "p2", PanelName: "new", Text: "rolled back", At: "2027-01-02T10:02:00Z",
		})
		return nil
	})
	failCommit = false
	if !errors.Is(err, errInjected) {
		t.Fatalf("expected injected fault, got %v", err)
	}
	db.mu.Lock()
	if _, leaked := db.panelOwners["p2"]; leaked || db.panelOwners["p1"] != "alpha" {
		db.mu.Unlock()
		t.Fatalf("tx rollback mutated panelOwners: %#v", db.panelOwners)
	}
	db.mu.Unlock()

	// Now beta can legitimately allocate p2 because alpha's rolled-back p2 never leaked.
	if err := db.Update(func(s *State) error {
		s.PanelCounter = 2
		s.EntrySeq++
		s.Topics[1].Entries = append(s.Topics[1].Entries, Entry{
			ID: "e2", Kind: EntryPanel, PanelID: "p2", PanelName: "beta-panel", Text: "ok", At: "2027-01-02T10:03:00Z",
		})
		return nil
	}); err != nil {
		t.Fatalf("beta p2 after alpha rollback failed: %v", err)
	}
	db.mu.Lock()
	if db.panelOwners["p2"] != "beta" {
		db.mu.Unlock()
		t.Fatalf("panelOwners[p2] = %q, want beta", db.panelOwners["p2"])
	}
	db.mu.Unlock()

	// 3. LoadArchive wholesale replacement resets panelOwners so new archive's p1 belongs to archive topic.
	archiveSrcDir := t.TempDir()
	archiveState := &State{
		Seq:          1,
		EntrySeq:     1,
		PanelCounter: 1,
		Topics: []TopicDoc{
			{
				Name: "archived-topic",
				Entries: []Entry{
					{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "arch", Text: "from archive", At: "2027-01-02T10:00:00Z"},
				},
			},
		},
	}
	makeLegacyBoard(t, archiveSrcDir, archiveState)
	zipBytes, err := (FolderStore{Dir: archiveSrcDir}).ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "replace.zip")
	if err := os.WriteFile(zipPath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.LoadArchive(zipPath, baseTime.Add(5*time.Minute)); err != nil {
		t.Fatalf("LoadArchive failed: %v", err)
	}
	db.mu.Lock()
	if db.panelOwners != nil {
		db.mu.Unlock()
		t.Fatalf("LoadArchive did not reset panelOwners: %#v", db.panelOwners)
	}
	db.mu.Unlock()

	// Updating p1 in archived-topic must succeed (and p2 from prior board must not block a new topic).
	if err := db.Update(func(s *State) error {
		s.EntrySeq++
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{
			ID: "e2", Kind: EntryPanel, PanelID: "p1", PanelName: "arch", Text: "updated", At: "2027-01-02T10:06:00Z",
		})
		return nil
	}); err != nil {
		t.Fatalf("post-LoadArchive panel update failed: %v", err)
	}
	db.mu.Lock()
	if db.panelOwners["p1"] != "archived-topic" || len(db.panelOwners) != 1 {
		db.mu.Unlock()
		t.Fatalf("post-LoadArchive panelOwners = %#v", db.panelOwners)
	}
	db.mu.Unlock()
}

func TestBoardRowsDeltaDetachRejections(t *testing.T) {
	baseFixture := func() *State {
		return &State{
			Seq:          1,
			EntrySeq:     5,
			PanelCounter: 2,
			Topics: []TopicDoc{
				{
					Name: "first",
					Entries: []Entry{
						{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "spec", Text: "v1", At: "2027-01-02T10:00:00Z"},
						{ID: "e2", Kind: EntryAgent, Text: "log 2", At: "2027-01-02T10:00:01Z"},
					},
				},
				{
					Name: "second",
					Entries: []Entry{
						{ID: "e3", Kind: EntryPanel, PanelID: "p2", PanelName: "notes", Text: "v1", At: "2027-01-02T10:00:02Z"},
						// Intentional gap at e4 to test sequence reuse without moving an existing entry.
						{ID: "e5", Kind: EntryAgent, Text: "log 5", At: "2027-01-02T10:00:03Z"},
					},
				},
			},
		}
	}

	cases := []struct {
		name    string
		mutate  func(*State)
		wantErr string
	}{
		{
			name:    "rewrite_first",
			mutate:  func(s *State) { s.Topics[0].Entries[0].Text = "mutated" },
			wantErr: "append-only",
		},
		{
			name:    "remove_head",
			mutate:  func(s *State) { s.Topics[0].Entries = s.Topics[0].Entries[1:] },
			wantErr: "append-only",
		},
		{
			name:    "remove_tail",
			mutate:  func(s *State) { s.Topics[0].Entries = s.Topics[0].Entries[:1] },
			wantErr: "append-only",
		},
		{
			name:    "delete_topic_with_entries",
			mutate:  func(s *State) { s.Topics = s.Topics[:1] },
			wantErr: "append-only",
		},
		{
			name: "move_forward_order",
			mutate: func(s *State) {
				moved := s.Topics[0].Entries[1]
				s.Topics[0].Entries = s.Topics[0].Entries[:1]
				s.Topics[1].Entries = append(s.Topics[1].Entries, moved)
			},
			wantErr: "append-only",
		},
		{
			name: "move_reverse_order_log",
			mutate: func(s *State) {
				moved := s.Topics[1].Entries[1] // e5 from second -> end of first
				s.Topics[1].Entries = s.Topics[1].Entries[:1]
				s.Topics[0].Entries = append(s.Topics[0].Entries, moved)
			},
			wantErr: "append-only",
		},
		{
			name: "move_reverse_order_panel",
			mutate: func(s *State) {
				moved := s.Topics[1].Entries[0] // e3 (p2) from second -> end of first
				s.Topics[1].Entries = s.Topics[1].Entries[1:]
				s.Topics[0].Entries = append(s.Topics[0].Entries, moved)
			},
			wantErr: "append-only",
		},
		{
			name: "reuse_gap_sequence_below_before_entry_seq",
			mutate: func(s *State) {
				// e4 <= before.EntrySeq (5), never existed in before.
				s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{
					ID: "e4", Kind: EntryAgent, Text: "reused gap", At: "2027-01-02T10:01:00Z",
				})
			},
			wantErr: "new entry reuses sequence",
		},
		{
			name: "duplicate_new_entry_across_topics",
			mutate: func(s *State) {
				s.EntrySeq = 6
				s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e6", Kind: EntryAgent, Text: "a", At: "2027-01-02T10:01:00Z"})
				s.Topics[1].Entries = append(s.Topics[1].Entries, Entry{ID: "e6", Kind: EntryAgent, Text: "b", At: "2027-01-02T10:01:01Z"})
			},
			wantErr: "invalid entry sequence",
		},
		{
			name: "shrink_entry_seq",
			mutate: func(s *State) {
				s.EntrySeq = 2
			},
			wantErr: "invalid entry sequence",
		},
		{
			name: "shrink_panel_counter",
			mutate: func(s *State) {
				s.PanelCounter = 1
			},
			wantErr: "invalid panel ID",
		},
	}

	for _, tc := range cases {
		for _, mode := range boardUpdateModes {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				db, err := CreateBoardDB(dir, baseFixture(), BoardDBOptions{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				err = mode.run(db, func(s *State) error {
					tc.mutate(s)
					return nil
				})
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("%s/%s: err = %v, want substring %q", mode.name, tc.name, err, tc.wantErr)
				}
			})
		}
	}
}

func TestTopicDocMetaEqualCoversAllFields(t *testing.T) {
	base := TopicDoc{
		Name:          "t",
		Body:          "body",
		Entries:       []Entry{{ID: "e1", Kind: EntryAgent, Text: "x"}},
		Changed:       1,
		ChangedAt:     "2027-01-02T10:00:00Z",
		Marks:         []BlockMark{{Block: 0, Kind: MarkNew}},
		BodyTimeProof: &BodyTimeProof{Version: 1, At: "2027-01-02T10:00:00Z", Changed: 1, Digest: "abc", raw: json.RawMessage(`{"v":1}`)},
		Recap:         "recap",
		RecapChanged:  2,
		RecapAt:       "2027-01-02T10:01:00Z",
		Tickets:       []string{"270102-a"},
	}

	// Changing only Entries must still compare equal.
	sameMeta := base
	sameMeta.Entries = append([]Entry(nil), base.Entries...)
	sameMeta.Entries = append(sameMeta.Entries, Entry{ID: "e2", Kind: EntryAgent, Text: "y"})
	if !topicDocMetaEqual(&base, &sameMeta) {
		t.Fatal("topicDocMetaEqual returned false when only Entries differed")
	}

	// Verify every non-Entries field of TopicDoc is checked by topicDocMetaEqual.
	mutations := map[string]func(*TopicDoc){
		"Name":      func(d *TopicDoc) { d.Name = "t2" },
		"Body":      func(d *TopicDoc) { d.Body = "body2" },
		"Changed":   func(d *TopicDoc) { d.Changed = 99 },
		"ChangedAt": func(d *TopicDoc) { d.ChangedAt = "2027-01-03T10:00:00Z" },
		"Marks":     func(d *TopicDoc) { d.Marks = []BlockMark{{Block: 1, Kind: MarkDel}} },
		"BodyTimeProof": func(d *TopicDoc) {
			d.BodyTimeProof = &BodyTimeProof{Version: 1, At: "2027-01-02T10:00:00Z", Changed: 1, Digest: "xyz", raw: json.RawMessage(`{"v":1}`)}
		},
		"Recap":        func(d *TopicDoc) { d.Recap = "recap2" },
		"RecapChanged": func(d *TopicDoc) { d.RecapChanged = 99 },
		"RecapAt":      func(d *TopicDoc) { d.RecapAt = "2027-01-03T10:01:00Z" },
		"Tickets":      func(d *TopicDoc) { d.Tickets = []string{"270102-b"} },
	}
	typ := reflect.TypeOf(TopicDoc{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i).Name
		if field == "Entries" {
			continue
		}
		mut, ok := mutations[field]
		if !ok {
			t.Fatalf("TopicDoc field %q missing from topicDocMetaEqual coverage table", field)
		}
		other := base
		mut(&other)
		if topicDocMetaEqual(&base, &other) {
			t.Fatalf("topicDocMetaEqual missed mutation to TopicDoc.%s", field)
		}
	}
}

func TestItemEqualCoversAllFields(t *testing.T) {
	base := Item{
		ID:             1,
		Class:          ClassTechnical,
		Topic:          "t",
		Title:          "title",
		Options:        []string{"a", "b"},
		Recommendation: "a",
		Rationale:      "why",
		Status:         StatusOpen,
		Answer:         "ans",
		AnswerQuote:    "quote",
		AnsweredAt:     "2027-01-02T10:00:00Z",
		Links:          []string{"link1"},
		Changed:        1,
		ChangedAt:      "2027-01-02T10:00:00Z",
		Settled:        1,
		ReaskedAt:      "2027-01-02T10:00:00.000Z",
		Asked:          1,
	}
	if !itemEqual(base, base) {
		t.Fatal("itemEqual returned false for identical items")
	}
	mutations := map[string]func(*Item){
		"ID":             func(it *Item) { it.ID = 2 },
		"Class":          func(it *Item) { it.Class = ClassPolicy },
		"Topic":          func(it *Item) { it.Topic = "t2" },
		"Title":          func(it *Item) { it.Title = "title2" },
		"Options":        func(it *Item) { it.Options = []string{"c"} },
		"Recommendation": func(it *Item) { it.Recommendation = "b" },
		"Rationale":      func(it *Item) { it.Rationale = "why2" },
		"Status":         func(it *Item) { it.Status = StatusCommented },
		"Answer":         func(it *Item) { it.Answer = "ans2" },
		"AnswerQuote":    func(it *Item) { it.AnswerQuote = "quote2" },
		"AnsweredAt":     func(it *Item) { it.AnsweredAt = "2027-01-03T10:00:00Z" },
		"Links":          func(it *Item) { it.Links = []string{"link2"} },
		"Changed":        func(it *Item) { it.Changed = 2 },
		"ChangedAt":      func(it *Item) { it.ChangedAt = "2027-01-03T10:00:00Z" },
		"Settled":        func(it *Item) { it.Settled = 2 },
		"ReaskedAt":      func(it *Item) { it.ReaskedAt = "2027-01-03T10:00:00.000Z" },
		"Asked":          func(it *Item) { it.Asked = 2 },
	}
	typ := reflect.TypeOf(Item{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i).Name
		mut, ok := mutations[field]
		if !ok {
			t.Fatalf("Item field %q missing from itemEqual coverage table", field)
		}
		other := base
		mut(&other)
		if itemEqual(base, other) {
			t.Fatalf("itemEqual missed mutation to Item.%s", field)
		}
	}
}

func BenchmarkBoardRowsDelta500Append(b *testing.B) {
	st := benchBoard500()
	known := make(map[string]string, len(st.Topics))
	for i, doc := range st.Topics {
		known[doc.Name] = fmt.Sprintf("t%d", i+1)
	}
	nextTopic := len(st.Topics)
	owners := buildPanelOwners(st)

	cowAfter := st.cloneCoW()
	cowAfter.EntrySeq++
	cowAfter.Topics[0].Entries = append(cowAfter.Topics[0].Entries, Entry{
		ID:   fmt.Sprintf("e%d", cowAfter.EntrySeq),
		Kind: EntryAgent,
		Text: "single-topic benchmark append",
		At:   bench500BaseTime.Add(10 * time.Minute).Format(time.RFC3339),
	})

	detachAfter := st.clone()
	detachAfter.EntrySeq++
	detachAfter.Topics[0].Entries = append(detachAfter.Topics[0].Entries, Entry{
		ID:   fmt.Sprintf("e%d", detachAfter.EntrySeq),
		Kind: EntryAgent,
		Text: "single-topic benchmark append",
		At:   bench500BaseTime.Add(10 * time.Minute).Format(time.RFC3339),
	})

	b.Run("cow_detach_false", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, afterRows, delta, err := boardRowsDelta(st, cowAfter, known, nextTopic, false, owners)
			if err != nil || len(delta.changedTopics) != 1 || len(afterRows.Topics) != len(st.Topics) {
				b.Fatalf("boardRowsDelta = (%d changed, %d topics, err=%v)", len(delta.changedTopics), len(afterRows.Topics), err)
			}
		}
	})

	b.Run("unrestricted_detach_true", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, afterRows, delta, err := boardRowsDelta(st, detachAfter, known, nextTopic, true, owners)
			if err != nil || len(delta.changedTopics) != 1 || len(afterRows.Topics) != len(st.Topics) {
				b.Fatalf("boardRowsDelta = (%d changed, %d topics, err=%v)", len(delta.changedTopics), len(afterRows.Topics), err)
			}
		}
	})
}
