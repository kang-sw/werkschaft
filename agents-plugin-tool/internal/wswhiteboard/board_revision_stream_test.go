package wswhiteboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// legacyFrozenBoardRevision is the frozen pre-streaming reference: it rebuilds
// the legacy projection struct in its original field order and hashes
// sha256(json.Marshal(board)). It deliberately re-derives the marker and
// authority predicates instead of calling the streaming helpers, so a change
// to production serialization cannot silently move the expectation.
func legacyFrozenBoardRevision(s *State) string {
	type topic struct {
		Name, Body, Recap     string
		Changed, RecapChanged int
		Tickets               []string
		Entries               []Entry
		RevisionMarkers       []string
	}
	type board struct {
		Items            []Item
		Topics           []topic
		ClosedTopics     []string
		CloseResults     map[string]string
		Labels           map[string]string
		MetadataRevision uint64 `json:",omitempty"`
	}
	b := board{Items: append([]Item(nil), s.Items...), ClosedTopics: s.ClosedTopics, CloseResults: s.CloseResults, Labels: s.Labels, MetadataRevision: s.MetadataRevision}
	for i := range b.Items {
		b.Items[i].ChangedAt = ""
	}
	marker := func(e Entry) bool {
		if len(e.BoardNotice) == 0 {
			return false
		}
		var p struct {
			RevisionMarker bool `json:"revision_marker"`
		}
		return json.Unmarshal(e.BoardNotice, &p) == nil && p.RevisionMarker
	}
	for _, d := range s.Topics {
		t := topic{Name: d.Name, Body: d.Body, Recap: d.Recap, Changed: d.Changed, RecapChanged: d.RecapChanged, Tickets: d.Tickets}
		for _, e := range d.Entries {
			if marker(e) {
				t.RevisionMarkers = append(t.RevisionMarkers, e.ID)
			}
			if e.Kind == EntryAgent || e.Kind == EntryPanel || len(e.TopicState) != 0 || len(e.WaitingOn) != 0 ||
				(e.Kind == EntrySystem && strings.HasPrefix(e.Text, "Dashboard answer received: ")) {
				e.Inputs, e.InputsFloor, e.Seq, e.AnswerSentAt = nil, "", 0, 0
				e.BoardNotice, e.UnblockedReceipt = nil, nil
				t.Entries = append(t.Entries, e)
			}
		}
		if t.Body != "" || t.Recap != "" || len(t.Tickets) != 0 || len(t.Entries) != 0 || len(t.RevisionMarkers) != 0 {
			b.Topics = append(b.Topics, t)
		}
	}
	data, _ := json.Marshal(b)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func revisionRichState() *State {
	return &State{
		Counter: 42, EntrySeq: 9, PanelCounter: 3, Seq: 7, SettleSeq: 2, AnswerSeq: 5,
		LastNudgeAt: "2026-11-04T08:00:00Z", LoadedAt: "2026-11-04T07:00:00.000Z",
		StaleNudgeRevision: "receipt-excluded-from-revision",
		MetadataRevision:   3,
		Items: []Item{
			{ID: 2, Class: ClassCheck, Topic: "Alpha", Title: "verify <>&", Options: []string{"yes", "no"}, Recommendation: "yes", Rationale: "why", Status: StatusOpen, Answer: "a", AnswerQuote: "q", AnsweredAt: "2026-11-04T01:00:00Z", Links: []string{"t1"}, Changed: 4, ChangedAt: "2026-11-04T02:00:00Z", Settled: 0, ReaskedAt: "2026-11-04T03:00:00.000Z", Asked: 1},
			{ID: 1, Class: ClassPolicy, Topic: "Alpha", Title: "ship?", Status: StatusAnswered, Changed: 2, ChangedAt: "display-age-only", Settled: 9, Asked: 3},
		},
		ClosedTopics: []string{"zeta", "alpha"},
		CloseResults: map[string]string{"zeta": "done <ok>", "alpha": "folded"},
		Labels:       map[string]string{"beta": "Beta", "alpha": "Alpha"},
		Topics: []TopicDoc{
			{Name: "Alpha", Body: "body alpha", Changed: 4, ChangedAt: "2026-11-04T02:00:00Z", Recap: "recap alpha", RecapChanged: 3, RecapAt: "2026-11-04T01:30:00Z", Tickets: []string{"261112-feat-a"}, Entries: []Entry{
				{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "status", Recap: "panel recap", Text: "panel <b>text</b>", At: "2026-11-04T01:00:00Z", Inputs: json.RawMessage(`["in"]`), InputsFloor: "f1", Seq: 44, AnswerSentAt: 12345, BoardNotice: json.RawMessage(`{"revision_marker":false}`), UnblockedReceipt: json.RawMessage(`{"u":1}`)},
				{ID: "e2", Kind: EntryAgent, Text: "log entry", At: "2026-11-04T01:05:00Z", AgentEvent: json.RawMessage(`{"event":"tick"}`)},
				{ID: "e3", Kind: EntrySystem, Text: "explicit state", At: "2026-11-04T01:10:00Z", TopicState: json.RawMessage(`{"value":"implementing"}`)},
				{ID: "e4", Kind: EntrySystem, Text: "waiting record", At: "2026-11-04T01:15:00Z", WaitingOn: json.RawMessage(`{"on":"ticket:x"}`)},
				{ID: "e5", Kind: EntrySystem, Text: "Dashboard answer received: \"inbox-1\"", At: "2026-11-04T01:20:00Z"},
				{ID: "e6", Kind: EntrySystem, Text: "Stale topic nudge sent", At: "2026-11-04T01:25:00Z", BoardNotice: json.RawMessage(`{"stale_revision":"r6"}`)},
				{ID: "e7", Kind: EntrySystem, Text: "Board revision recorded", At: "2026-11-04T01:30:00Z", BoardNotice: json.RawMessage(`{"revision_marker":true}`)},
			}},
			{Name: "Beta", Entries: []Entry{
				{ID: "e8", Kind: EntrySystem, Text: "reconciliation", At: "2026-11-04T01:35:00Z"},
			}},
			{Name: "Gamma", Entries: []Entry{
				{ID: "e9", Kind: EntrySystem, Text: "Board revision recorded", At: "2026-11-04T01:40:00Z", BoardNotice: json.RawMessage(`{"revision_marker":true,"run":"g"}`)},
			}},
			{Name: "Delta", Recap: "only recap", Entries: nil},
		},
	}
}

func TestBoardRevisionStreamGoldenVectors(t *testing.T) {
	unknownEntry := func(raw string) Entry {
		t.Helper()
		var e Entry
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	esc := "html <>& \"quote\" \\ slash\nnewline\ttab\u2028line-sep\u2029para é😀 " + string([]byte{0xff, 0xfe}) + " invalid"
	// esc carries U+2028/U+2029 via escapes so the separator bytes stay visible.
	rich := revisionRichState()
	reversedItems := revisionRichState()
	reversedItems.Items[0], reversedItems.Items[1] = reversedItems.Items[1], reversedItems.Items[0]

	cases := []struct {
		name    string
		state   *State
		wantHex string // hard-coded pin where the legacy JSON is written out by hand
	}{
		{name: "empty nil", state: &State{}, wantHex: "899cf7451a346356f8fc5381a68c0044602a1abc1b189aad5c1a25a1c84009f3"},
		{name: "empty non-nil slices and maps keep null-empty distinction", state: &State{
			Items: []Item{}, ClosedTopics: []string{}, CloseResults: map[string]string{}, Labels: map[string]string{}, MetadataRevision: 7,
		}, wantHex: "1f44e8f1a27f554dc10346d2d2c9a831d8c5fd9ad99a8523e583f8345673382e"},
		{name: "rich authority marker dashboard and receipts", state: rich},
		{name: "mixed item order reversed", state: reversedItems},
		{name: "tickets nil vs empty marshaling", state: &State{Topics: []TopicDoc{
			{Name: "NilT", Body: "b"},
			{Name: "EmptyT", Body: "b", Tickets: []string{}},
		}}},
		{name: "metadata zero omitted", state: &State{Topics: []TopicDoc{{Name: "A", Body: "b"}}}},
		{name: "metadata one included", state: &State{MetadataRevision: 1, Topics: []TopicDoc{{Name: "A", Body: "b"}}}},
		{name: "escaping and invalid utf8 everywhere", state: &State{
			Items:        []Item{{ID: 1, Topic: "A", Title: esc, Status: StatusOpen}},
			Labels:       map[string]string{"k<>": esc, "a": "first"},
			CloseResults: map[string]string{"A": esc},
			Topics: []TopicDoc{{Name: "A", Body: esc, Recap: esc, Changed: 1, Entries: []Entry{
				{ID: "e1", Kind: EntryPanel, PanelID: "p1", Text: esc, At: "2026-11-04T01:00:00Z"},
				{ID: "e2", Kind: EntryAgent, Text: esc, At: "2026-11-04T01:01:00Z"},
			}}},
		}},
		{name: "large panel and body text", state: &State{Topics: []TopicDoc{{Name: "Big", Body: strings.Repeat("body<>&\u2028", 60000), Entries: []Entry{
			{ID: "e1", Kind: EntryPanel, PanelID: "p1", Text: strings.Repeat("panel<>&\u2028xyz", 120000), At: "2026-11-04T01:00:00Z"},
		}}}}},
		{name: "unknown entry members merged on authority entries", state: &State{Topics: []TopicDoc{{Name: "A", Body: "b", Entries: []Entry{
			unknownEntry(`{"id":"e1","kind":"agent","text":"log","at":"2026-11-04T01:00:00Z","future_z":[1,true,"<>&"],"future_a":{"x":2}}`),
			unknownEntry(`{"id":"e2","kind":"system","text":"Dashboard answer received: \"i\"","at":"2026-11-04T01:01:00Z","future_mid":"kept"}`),
			unknownEntry(`{"id":"e3","kind":"system","text":"ordinary","at":"2026-11-04T01:02:00Z","future_excluded":"dropped-with-entry"}`),
		}}}}},
		{name: "system only topic excluded", state: &State{Topics: []TopicDoc{{Name: "Sys", Entries: []Entry{
			{ID: "e1", Kind: EntrySystem, Text: "reconciliation", At: "2026-11-04T01:00:00Z", BoardNotice: json.RawMessage(`{"revision_marker":false}`)},
		}}}}},
		{name: "marker only topic included with null entries", state: &State{Topics: []TopicDoc{{Name: "M", Entries: []Entry{
			{ID: "e9", Kind: EntrySystem, Text: "Board revision recorded", At: "2026-11-04T01:00:00Z", BoardNotice: json.RawMessage(`{"revision_marker":true}`)},
		}}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := legacyFrozenBoardRevision(tc.state)
			if tc.wantHex != "" && want != tc.wantHex {
				t.Fatalf("frozen reference = %s, want hand-pinned %s (reference itself drifted)", want, tc.wantHex)
			}
			if got := tc.state.boardRevision(); got != want {
				t.Fatalf("boardRevision() = %s, frozen legacy = %s", got, want)
			}
		})
	}
	if rich.boardRevision() == reversedItems.boardRevision() {
		t.Fatal("mixed item order did not change revision")
	}
}

func TestBoardRevisionStreamFieldMutations(t *testing.T) {
	base := revisionRichState()
	baseRev := base.boardRevision()
	if baseRev != legacyFrozenBoardRevision(base) {
		t.Fatalf("rich base = %s, frozen = %s", baseRev, legacyFrozenBoardRevision(base))
	}
	same := map[string]func(*State){
		"item ChangedAt display age": func(s *State) { s.Items[0].ChangedAt = "2099-01-01T00:00:00Z" },
		"item Options nil vs empty":  func(s *State) { s.Items[1].Options = []string{} },
		"topic display times and marks": func(s *State) {
			d := &s.Topics[0]
			d.ChangedAt = "2099-01-01T00:00:00Z"
			d.RecapAt = "2099-01-01T00:00:00Z"
			d.Marks = []BlockMark{{}}
			d.BodyTimeProof = &BodyTimeProof{Version: 1, At: "2026-11-04T01:00:00Z", Changed: 4, Digest: "x"}
		},
		"state counters and stamps": func(s *State) {
			s.Seq++
			s.Counter++
			s.EntrySeq++
			s.LastNudgeAt = "2099-01-01T00:00:00Z"
			s.LoadedAt = "2099-01-01T00:00:00.000Z"
		},
		"stale receipt value": func(s *State) { s.StaleNudgeRevision = "another-receipt" },
		"authority display provenance": func(s *State) {
			e := &s.Topics[0].Entries[0]
			e.Inputs = json.RawMessage(`["other"]`)
			e.InputsFloor = "f9"
			e.Seq = 99
			e.AnswerSentAt = 777
			e.BoardNotice = json.RawMessage(`{"revision_marker":false,"extra":1}`)
			e.UnblockedReceipt = json.RawMessage(`{"u":2}`)
		},
		"ordinary system entry text": func(s *State) { s.Topics[0].Entries[5].Text = "changed ordinary receipt" },
		"appended ordinary system entry": func(s *State) {
			s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e900", Kind: EntrySystem, Text: "reconciliation", At: "2026-11-04T02:00:00Z"})
		},
		"system-only topic entry text": func(s *State) { s.Topics[1].Entries[0].Text = "other noise" },
	}
	for name, mutate := range same {
		t.Run("unchanged/"+name, func(t *testing.T) {
			st := base.clone()
			mutate(st)
			if got := st.boardRevision(); got != baseRev {
				t.Fatalf("mutation changed revision to %s, want %s (frozen %s)", got, baseRev, legacyFrozenBoardRevision(st))
			}
		})
	}
	different := map[string]func(*State){
		"item order swap": func(s *State) { s.Items[0], s.Items[1] = s.Items[1], s.Items[0] },
		"item title":      func(s *State) { s.Items[0].Title = "other" },
		"item status":     func(s *State) { s.Items[0].Status = StatusAnswered },
		"item answer fields": func(s *State) {
			s.Items[0].Answer = "other"
			s.Items[0].AnswerQuote = "other"
			s.Items[0].AnsweredAt = "2026-11-05T00:00:00Z"
		},
		"item changed asked settled": func(s *State) { s.Items[0].Changed++; s.Items[0].Asked++; s.Items[0].Settled++ },
		"item options":               func(s *State) { s.Items[0].Options = append(s.Items[0].Options, "maybe") },
		"item links":                 func(s *State) { s.Items[1].Links = []string{"x"} },
		"topic body":                 func(s *State) { s.Topics[0].Body = "other body" },
		"topic recap and marks seq":  func(s *State) { s.Topics[0].Recap = "other"; s.Topics[0].Changed++; s.Topics[0].RecapChanged++ },
		"topic tickets":              func(s *State) { s.Topics[0].Tickets = append(s.Topics[0].Tickets, "261112-feat-b") },
		"topic name":                 func(s *State) { s.Topics[2].Name = "GammaRenamed" },
		"closed topics order":        func(s *State) { s.ClosedTopics[0], s.ClosedTopics[1] = s.ClosedTopics[1], s.ClosedTopics[0] },
		"close results map":          func(s *State) { s.CloseResults["zeta"] = "other" },
		"labels map":                 func(s *State) { s.Labels["alpha"] = "Other"; s.Labels["new"] = "New" },
		"metadata revision":          func(s *State) { s.MetadataRevision++ },
		"panel entry text and id fields": func(s *State) {
			e := &s.Topics[0].Entries[0]
			e.Text = "other panel"
			e.PanelID = "p9"
			e.Recap = "other recap"
		},
		"agent entry at and event": func(s *State) {
			e := &s.Topics[0].Entries[1]
			e.At = "2026-11-04T09:00:00Z"
			e.AgentEvent = json.RawMessage(`{"event":"tock"}`)
		},
		"topicstate payload":                   func(s *State) { s.Topics[0].Entries[2].TopicState = json.RawMessage(`{"value":"waiting"}`) },
		"waitingon payload":                    func(s *State) { s.Topics[0].Entries[3].WaitingOn = json.RawMessage(`{"on":"ticket:y"}`) },
		"dashboard answer system entry":        func(s *State) { s.Topics[0].Entries[4].Text = "Dashboard answer received: \"inbox-2\"" },
		"ordinary becomes dashboard authority": func(s *State) { s.Topics[0].Entries[5].Text = "Dashboard answer received: \"inbox-3\"" },
		"authority gains revision marker":      func(s *State) { s.Topics[0].Entries[0].BoardNotice = json.RawMessage(`{"revision_marker":true}`) },
		"ordinary becomes marker":              func(s *State) { s.Topics[0].Entries[5].BoardNotice = json.RawMessage(`{"revision_marker":true}`) },
		"unknown entry member": func(s *State) {
			s.Topics[0].Entries[1].unknown = map[string]json.RawMessage{"future": json.RawMessage(`{"x":1}`)}
		},
	}
	for name, mutate := range different {
		t.Run("changed/"+name, func(t *testing.T) {
			st := base.clone()
			mutate(st)
			want := legacyFrozenBoardRevision(st)
			if got := st.boardRevision(); got == baseRev || got != want {
				t.Fatalf("mutation revision = %s, frozen = %s, base = %s", got, want, baseRev)
			}
		})
	}
}

func TestStaleNudgeRevisionGateNoHash(t *testing.T) {
	counting := func(returnRev string, got **State) (func(*State) string, *int) {
		calls := new(int)
		return func(s *State) string { *calls++; *got = s; return returnRev }, calls
	}
	// Under the open-topic threshold: candidates are never even gathered.
	few := &State{}
	applyAt(t, few, bodies("A", "B", "C", "D"), testNow)
	revOf, calls := counting("unused", new(*State))
	if got := few.staleNudgeWithRevisionFunc(testNow.Add(2*time.Hour), revOf); got != "" || *calls != 0 {
		t.Fatalf("under-threshold gate hashed: got=%q calls=%d", got, *calls)
	}
	// Enough open topics, none stale yet.
	fresh := &State{}
	applyAt(t, fresh, bodies("A", "B", "C", "D", "E"), testNow)
	revOf, calls = counting("unused", new(*State))
	if got := fresh.staleNudgeWithRevisionFunc(testNow.Add(59*time.Minute), revOf); got != "" || *calls != 0 {
		t.Fatalf("no-candidate gate hashed: got=%q calls=%d", got, *calls)
	}
	// Candidates exist: exactly one hash, on the actual state, and an unchanged
	// receipt suppresses the nudge without stamping LastNudgeAt.
	st := staleBoard(t)
	st.StaleNudgeRevision = "injected-rev"
	var gotState *State
	revOf, calls = counting("injected-rev", &gotState)
	if got := st.staleNudgeWithRevisionFunc(testNow.Add(61*time.Minute), revOf); got != "" || *calls != 1 || gotState != st {
		t.Fatalf("matching-receipt gate: got=%q calls=%d sameState=%v", got, *calls, gotState == st)
	}
	if st.LastNudgeAt != "" {
		t.Fatalf("suppressed nudge stamped LastNudgeAt=%q", st.LastNudgeAt)
	}
	// Candidates exist and the revision moved: one hash on the actual state,
	// the injected revision becomes the persisted receipt.
	st = staleBoard(t)
	revOf, calls = counting("injected-rev-2", &gotState)
	at := testNow.Add(61 * time.Minute)
	if got := st.staleNudgeWithRevisionFunc(at, revOf); got != wantStaleInfo || *calls != 1 || gotState != st {
		t.Fatalf("firing gate: got=%q calls=%d sameState=%v", got, *calls, gotState == st)
	}
	if st.StaleNudgeRevision != "injected-rev-2" || st.LastNudgeAt != at.UTC().Format(time.RFC3339) {
		t.Fatalf("receipt = %q last=%q, want injected-rev-2/%s", st.StaleNudgeRevision, st.LastNudgeAt, at.UTC().Format(time.RFC3339))
	}
	// Legacy entry receipts migrate only after the gate, still with one hash.
	st = staleBoard(t)
	st.appendEntry("A", Entry{Kind: EntrySystem, Text: "Stale topic nudge sent", BoardNotice: json.RawMessage(`{"stale_revision":"legacy-rev"}`)}, testNow)
	revOf, calls = counting("legacy-rev", &gotState)
	if got := st.staleNudgeWithRevisionFunc(testNow.Add(61*time.Minute), revOf); got != "" || *calls != 1 {
		t.Fatalf("legacy receipt migration: got=%q calls=%d", got, *calls)
	}
}

// TestStaleApplyMatchesLegacyOnBothStores drives the same batch sequence
// through BoardDB.Apply and FolderStore.Update+Apply. Receipt-only batches
// (empty commands: only Seq moves) keep the frozen revision and debounce;
// authority batches (metadata tickets, then a fresh log entry) move the
// frozen revision of the post-batch working state, re-fire, and persist the
// new receipt byte-for-byte across reopen.
func TestStaleApplyMatchesLegacyOnBothStores(t *testing.T) {
	type store struct {
		apply   func(cmd string, now time.Time) Outcome
		reopen  func() *State
		cleanup func()
	}
	newStore := func(t *testing.T, name string) store {
		t.Helper()
		base := staleBoard(t)
		switch name {
		case "BoardDB":
			dbDir := t.TempDir()
			makeLegacyBoard(t, dbDir, base.clone())
			board := openTestBoardDB(t, dbDir, nil, BoardDBOptions{})
			return store{
				apply: func(cmd string, now time.Time) Outcome {
					o, problems, committed, err := board.Apply(cmd, Env{Now: now}, nil)
					if err != nil || !committed || len(problems) > 0 {
						t.Fatalf("BoardDB.Apply(%q) committed=%v problems=%v err=%v", cmd, committed, problems, err)
					}
					return o
				},
				reopen: func() *State {
					_ = board.Close()
					board = openTestBoardDB(t, dbDir, nil, BoardDBOptions{})
					return board.State()
				},
				cleanup: func() { _ = board.Close() },
			}
		case "FolderStore":
			folderDir := t.TempDir()
			folder := FolderStore{Dir: folderDir}
			makeLegacyBoard(t, folderDir, base.clone())
			return store{
				apply: func(cmd string, now time.Time) Outcome {
					var o Outcome
					if err := folder.Update(nil, func(s *State) error { o = applyAt(t, s, cmd, now); return nil }); err != nil {
						t.Fatal(err)
					}
					return o
				},
				reopen: func() *State {
					s, err := folder.Open(nil)
					if err != nil {
						t.Fatal(err)
					}
					return s
				},
				cleanup: func() {},
			}
		default:
			t.Fatalf("unknown store %q", name)
			return store{}
		}
	}

	for _, name := range []string{"BoardDB", "FolderStore"} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t, name)
			defer st.cleanup()
			at := func(min int) time.Time { return testNow.Add(time.Duration(min) * time.Minute) }
			seed := st.reopen()
			seedRev := legacyFrozenBoardRevision(seed)
			if seed.StaleNudgeRevision != "" {
				t.Fatalf("seed receipt = %q, want empty", seed.StaleNudgeRevision)
			}
			// Receipt-only batch: fires once, receipt = frozen post-batch revision.
			if got := nudgeOf(st.apply("", at(61))); got != wantStaleInfo {
				t.Fatalf("first empty batch nudge = %q, want %q", got, wantStaleInfo)
			}
			post := st.reopen()
			if legacyFrozenBoardRevision(post) != seedRev || post.StaleNudgeRevision != seedRev || post.StaleNudgeRevision != legacyFrozenBoardRevision(post) {
				t.Fatalf("receipt-only batch moved revision or receipt = frozen(post): seed=%s post=%s receipt=%q", seedRev, legacyFrozenBoardRevision(post), post.StaleNudgeRevision)
			}
			// Identical receipt-only batch debounces.
			if got := nudgeOf(st.apply("", at(62))); got != "" {
				t.Fatalf("second empty batch re-fired: %q", got)
			}
			if post2 := st.reopen(); post2.StaleNudgeRevision != seedRev {
				t.Fatalf("debounced batch changed receipt to %q", post2.StaleNudgeRevision)
			}
			// Authority batch (metadata): same stale set re-fires with the new
			// post-batch revision, never the pre-batch one.
			if got := nudgeOf(st.apply(`<wb:topic name="A" tickets="261112-feat-a"/>`, at(63))); got != wantStaleInfo {
				t.Fatalf("metadata batch nudge = %q, want %q", got, wantStaleInfo)
			}
			post = st.reopen()
			metaRev := legacyFrozenBoardRevision(post)
			if metaRev == seedRev || post.StaleNudgeRevision != metaRev || post.MetadataRevision == 0 {
				t.Fatalf("metadata batch receipt=%q frozen(post)=%s seed=%s metaRevField=%d", post.StaleNudgeRevision, metaRev, seedRev, post.MetadataRevision)
			}
			if got := nudgeOf(st.apply("", at(64))); got != "" {
				t.Fatalf("post-metadata empty batch re-fired: %q", got)
			}
			// Authority batch (fresh log on B): B leaves the stale set and the
			// receipt tracks the new post-batch revision.
			wantLog := "4 of 7 open topics unchanged for 60+ min (S, A, D, E); if merged and awaiting user sign-off, set awaiting-confirmation with a check; close (<wb:close/>) only after user confirmation (or if cancelled/folded/one-off)."
			if got := nudgeOf(st.apply(`<wb:topic name="B"><wb:log>fresh evidence</wb:log></wb:topic>`, at(65))); got != wantLog {
				t.Fatalf("log batch nudge = %q, want %q", got, wantLog)
			}
			post = st.reopen()
			if frozen := legacyFrozenBoardRevision(post); frozen == metaRev || post.StaleNudgeRevision != frozen {
				t.Fatalf("log batch receipt=%q frozen(post)=%s meta=%s", post.StaleNudgeRevision, frozen, metaRev)
			}
			if got := nudgeOf(st.apply("", at(66))); got != "" {
				t.Fatalf("post-log empty batch re-fired: %q", got)
			}
		})
	}
}
