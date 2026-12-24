package wsinbox

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRouterStagedMessage(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		accept, canSteer, answers, journal bool
	}{
		{"routed", true, true, false, false},
		{"declined", false, true, false, false},
		{"steer unavailable", false, false, false, false},
		{"automatic journal", false, false, true, false},
		{"explicit journal", false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := Dir(t.TempDir())
			now := time.UnixMilli(1761200000123)
			offset := 540
			e := Entry{User: true, Operator: true, Steer: true, UTCOffsetMinutes: &offset,
				Parts:         []string{"\n  original question?  ", " "},
				Mentions:      []Mention{{Topic: " issue ", Entry: "e2", Text: " excerpt "}},
				CloseRequests: []CloseRequest{{Topic: " issue ", Reason: " resolved "}},
			}
			if tc.answers {
				e.Chips = []Chip{{ID: "42", Answer: "b"}, {ID: "42", Answer: " a ", SentAt: 123}}
				e.Topics = []TopicNote{{Topic: " issue ", Note: " decision "}}
			}
			staged, err := StageMessage(e, now, tc.journal)
			if err != nil {
				t.Fatal(err)
			}
			mutate := func(e Entry) {
				e.Parts[0] = "replacement"
				e.Mentions[0].Text = "other"
				e.CloseRequests[0].Reason = "other"
				*e.UTCOffsetMinutes = -60
				if tc.answers {
					e.Chips[0] = Chip{ID: "9", Answer: "b", SentAt: 1}
					e.Topics[0].Note = "wrong"
				}
			}
			mutate(e)
			mutate(staged.Entry())
			wantOffset := 540
			want := Entry{SchemaVersion: SchemaVersion, User: true, Operator: true, Steer: true, SentAt: now.UnixMilli(), UTCOffsetMinutes: &wantOffset,
				Parts: []string{"  original question?"}, Mentions: []Mention{{Topic: "issue", Entry: "e2", Text: "excerpt"}},
				CloseRequests: []CloseRequest{{Topic: "issue", Reason: "resolved"}},
			}
			if tc.answers {
				want.Chips = []Chip{{ID: "42", Answer: "a", SentAt: want.SentAt}}
				want.Topics = []TopicNote{{Topic: "issue", Note: "decision"}}
			}
			if got := staged.Entry(); !reflect.DeepEqual(got, want) {
				t.Fatalf("staged = %+v, want %+v", got, want)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("staged send touched inbox: %v", err)
			}
			want.Steer = tc.canSteer
			var candidateID string
			id, routed, err := staged.Commit(dir, tc.canSteer, func(r Record) bool {
				if tc.answers || tc.journal || !reflect.DeepEqual(r.Entry, want) {
					t.Fatalf("unexpected candidate %+v", r)
				}
				candidateID = r.ID()
				r.Name = "changed"
				mutate(r.Entry)
				return tc.accept
			})
			if err != nil || id == "" || routed != tc.accept || (!tc.answers && !tc.journal && id != candidateID) {
				t.Fatalf("commit = %q %v %v, candidate %q", id, routed, err, candidateID)
			}
			if id2, ok, err := staged.Commit(dir, true, func(Record) bool { t.Fatal("duplicate admission"); return true }); !errors.Is(err, ErrGone) || ok || id2 != "" {
				t.Fatalf("duplicate = %q %v %v", id2, ok, err)
			}
			if routed {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("admitted send touched inbox: %v", err)
				}
				return
			}
			held, err := Held(dir)
			if err != nil || len(held) != 1 || held[0].ID() != id || !reflect.DeepEqual(held[0].Entry, want) {
				t.Fatalf("held = %+v %v, want %q %+v", held, err, id, want)
			}
			count := 0
			for range 2 {
				if err := ReplayAnswerJournal(dir, func(key string, entry Entry) error {
					count++
					if key != id || !reflect.DeepEqual(entry, want) {
						t.Fatalf("journal = %q %+v", key, entry)
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if count > 1 || (count == 1) != (tc.journal || tc.answers) {
				t.Fatalf("journal replays = %d", count)
			}
		})
	}
}

func TestRouterStageRejectsInvalidInput(t *testing.T) {
	for _, e := range []Entry{
		{Parts: []string{"not user"}}, {User: true, Interrupt: true}, {User: true, Command: &Command{Name: "save"}},
		{User: true, Parts: []string{" "}}, {User: true, Chips: []Chip{{ID: "bad", Answer: "a"}}},
		{User: true, Parts: []string{"photo"}, Images: []string{"relative-image"}},
		{User: true, Parts: []string{"photo"}, Picks: []Pick{{URL: "", Selector: "a"}}},
		// VoiceInput is stageable, but every other staging gate remains.
		{User: true, VoiceInput: true, Interrupt: true, Parts: []string{"x"}},
		{User: true, VoiceInput: true, SteeredFrom: "previous", Parts: []string{"x"}},
	} {
		if got, err := StageMessage(e, time.Now(), false); err == nil || got != nil {
			t.Fatalf("staged %+v: %v", e, err)
		}
	}
}

// Voice structured board sends stage with VoiceInput and all structured
// fields intact. Routed sends transfer ownership once to a router forward;
// declined sends publish exactly one held Lead record with the same entry.
func TestRouterVoiceStagedMessage(t *testing.T) {
	for _, accept := range []bool{true, false} {
		name := "declined"
		if accept {
			name = "routed"
		}
		t.Run(name, func(t *testing.T) {
			dir := Dir(t.TempDir())
			now := time.UnixMilli(1761200000123)
			offset := 540
			e := Entry{User: true, Operator: true, Steer: true, VoiceInput: true, UTCOffsetMinutes: &offset,
				Parts:         []string{"record by voice"},
				Chips:         []Chip{{ID: "42", Answer: "b"}},
				Topics:        []TopicNote{{Topic: "plan", Note: "approved"}},
				Mentions:      []Mention{{Topic: "plan", ID: "42", Entry: "e5", Text: "option A"}},
				CloseRequests: []CloseRequest{{Topic: "plan", Reason: "resolved"}},
			}
			staged, err := StageMessage(e, now, false)
			if err != nil {
				t.Fatal(err)
			}
			want := staged.Entry()
			if !want.VoiceInput || len(want.Chips) != 1 || len(want.Topics) != 1 || len(want.Mentions) != 1 || len(want.CloseRequests) != 1 {
				t.Fatalf("staged voice entry = %+v", want)
			}
			// Mutating the caller's slices/offset after staging must not leak in.
			e.Parts[0] = "replacement"
			e.Chips[0].Answer = "a"
			e.Topics[0].Note = "wrong"
			e.Mentions[0].Text = "other"
			e.CloseRequests[0].Reason = "other"
			*e.UTCOffsetMinutes = -60
			if got := staged.Entry(); !reflect.DeepEqual(got, want) {
				t.Fatalf("staged voice entry changed after caller mutation: %+v, want %+v", got, want)
			}
			var candidate Record
			var stageErr error
			id, routed, err := staged.CommitBoard(dir, true, func(r Record) bool {
				candidate = r
				if !reflect.DeepEqual(r.Entry, want) {
					t.Errorf("voice candidate = %+v, want %+v", r.Entry, want)
				}
				if !accept {
					return false
				}
				stageErr = StageRouterForward(dir, r)
				return stageErr == nil
			})
			if err != nil || stageErr != nil || routed != accept || id == "" || candidate.ID() != id {
				t.Fatalf("commit = %q routed=%t err=%v stage=%v candidate=%q", id, routed, err, stageErr, candidate.ID())
			}
			if _, _, err := staged.CommitBoard(dir, true, func(Record) bool { t.Fatal("duplicate admission"); return true }); !errors.Is(err, ErrGone) {
				t.Fatalf("duplicate commit: %v", err)
			}
			held, err := Held(dir)
			if err != nil {
				t.Fatal(err)
			}
			if accept {
				if len(held) != 0 {
					t.Fatalf("routed voice forward visible before publish: %+v", held)
				}
				ok, err := PublishRouterForward(dir, id)
				if err != nil || !ok {
					t.Fatalf("publish voice forward: %t %v", ok, err)
				}
				if ok, err := PublishRouterForward(dir, id); err != nil || ok {
					t.Fatalf("duplicate publish: %t %v", ok, err)
				}
				held, err = Held(dir)
				if err != nil || len(held) != 1 || held[0].ID() != id {
					t.Fatalf("published voice forward held = %+v (%v)", held, err)
				}
				wantForward := want
				wantForward.Parts = append([]string(nil), want.Parts...)
				wantForward.Parts = append(wantForward.Parts, routerReport(id, "interrupted, inspect uncertain edits, do not replay"))
				if !reflect.DeepEqual(held[0].Entry, wantForward) {
					t.Fatalf("published voice forward = %+v, want %+v", held[0].Entry, wantForward)
				}
				return
			}
			if len(held) != 1 || held[0].ID() != id || !reflect.DeepEqual(held[0].Entry, want) {
				t.Fatalf("declined voice held = %+v, want %q %+v", held, id, want)
			}
			count := 0
			if err := ReplayAnswerJournal(dir, func(key string, entry Entry) error {
				count++
				if key != id || !reflect.DeepEqual(entry, want) {
					t.Errorf("journal = %q %+v", key, entry)
				}
				return nil
			}); err != nil || count != 1 {
				t.Fatalf("journal replay count=%d err=%v", count, err)
			}
			if ok, err := PublishRouterForward(dir, id); err != nil || ok {
				t.Fatalf("declined voice created a forward: %t %v", ok, err)
			}
			if held, err := Held(dir); err != nil || len(held) != 1 {
				t.Fatalf("declined voice delivery changed after publish probe: %+v (%v)", held, err)
			}
		})
	}
}

func attachmentEntry(t *testing.T) Entry {
	t.Helper()
	img := filepath.Join(t.TempDir(), "a.png")
	return Entry{User: true, Parts: []string{" look "}, Images: []string{img}, ImageNums: []int{3},
		Picks:    []Pick{{URL: "https://example.test/", Selector: "#x", Text: "txt"}},
		Consoles: []Console{{URL: "https://example.test/", Lines: []string{"err one", "err two"}}},
		Routing:  &RouterInput{Text: "look", Attachments: []RouterAttachment{{Name: "a.png", MIME: "image/png", Path: img}}},
	}
}

func TestRouterStagedAttachmentsDetachedAndAdmitted(t *testing.T) {
	dir := Dir(t.TempDir())
	e := attachmentEntry(t)
	staged, err := StageMessage(e, time.UnixMilli(1761200000123), false)
	if err != nil {
		t.Fatal(err)
	}
	want := staged.Entry()
	if want.Routing == nil || len(want.Images) != 1 || want.ImageNums[0] != 3 || len(want.Picks) != 1 || len(want.Consoles[0].Lines) != 2 {
		t.Fatalf("staged lost data: %+v", want)
	}
	// Caller and returned copies are both detached from the stored record.
	e.Routing.Text, e.Routing.Attachments[0].Path = "x", "x"
	e.Consoles[0].Lines[0], e.Picks[0].Text, e.Images[0], e.ImageNums[0] = "x", "x", "x", 9
	got := staged.Entry()
	got.Routing.Attachments[0].Name, got.Consoles[0].Lines[1] = "z", "z"
	got.Images[0], got.ImageNums[0], got.Picks[0].Selector = "z", 8, "z"
	if again := staged.Entry(); !reflect.DeepEqual(again, want) {
		t.Fatalf("mutation leaked: %+v want %+v", again, want)
	}
	var cand Record
	id, routed, err := staged.CommitBoard(dir, true, func(r Record) bool {
		cand = r
		r.Entry.Routing.Text = "mut"
		r.Entry.Consoles[0].Lines[0] = "mut"
		return false
	})
	if err != nil || routed {
		t.Fatalf("commit = %q %v %v", id, routed, err)
	}
	if !reflect.DeepEqual(cand.Entry.Images, want.Images) || cand.Entry.Routing == nil {
		t.Fatalf("candidate = %+v", cand.Entry)
	}
	held, err := Held(dir)
	if err != nil || len(held) != 1 {
		t.Fatalf("held = %+v %v", held, err)
	}
	wantHeld := want
	wantHeld.Routing = nil
	if !reflect.DeepEqual(held[0].Entry, wantHeld) {
		t.Fatalf("fallback held = %+v, want %+v", held[0].Entry, wantHeld)
	}
}

func TestRouterCommitLeadSteer(t *testing.T) {
	for _, tc := range []struct {
		name           string
		steer, journal bool
	}{{"steer", true, false}, {"follow up", false, false}, {"journal steer", true, true}, {"journal follow up", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := Dir(t.TempDir())
			e := attachmentEntry(t)
			e.Steer = !tc.steer // the decision overrides the request flag
			staged, err := StageMessage(e, time.UnixMilli(1761200000123), tc.journal)
			if err != nil {
				t.Fatal(err)
			}
			want := staged.Entry()
			want.Routing, want.Steer = nil, tc.steer
			id, routed, err := staged.CommitLead(dir, tc.steer)
			if err != nil || routed || id == "" {
				t.Fatalf("commit = %q %v %v", id, routed, err)
			}
			if id2, _, err := staged.CommitLead(dir, tc.steer); !errors.Is(err, ErrGone) || id2 != "" {
				t.Fatalf("duplicate = %q %v", id2, err)
			}
			if _, _, err := staged.Commit(dir, true, nil); !errors.Is(err, ErrGone) {
				t.Fatalf("commit after lead: %v", err)
			}
			held, err := Held(dir)
			if err != nil || len(held) != 1 || held[0].ID() != id || !reflect.DeepEqual(held[0].Entry, want) {
				t.Fatalf("held = %+v %v want %+v", held, err, want)
			}
			count := 0
			if err := ReplayAnswerJournal(dir, func(string, Entry) error { count++; return nil }); err != nil {
				t.Fatal(err)
			}
			if (count == 1) != tc.journal {
				t.Fatalf("journal replays = %d", count)
			}
		})
	}
}

func TestRouterHandoffContextBeyondUserCap(t *testing.T) {
	dir := Dir(t.TempDir())
	ctx := strings.Repeat("x", maxTextBytes+1024)
	name, merged, err := SendRouterHandoff(dir, Entry{User: true, Steer: true, Parts: []string{"go on"}}, time.UnixMilli(1761200000123), true, ctx)
	if err != nil || merged {
		t.Fatal(name, merged, err)
	}
	held, err := Held(dir)
	if err != nil || len(held) != 1 {
		t.Fatalf("held = %+v %v", held, err)
	}
	e, err := readEntry(filepath.Join(string(dir), name))
	if err != nil || !e.Steer || len(e.Parts) != 2 || e.Parts[0] != "go on" || e.Parts[1] != ctx {
		t.Fatalf("roundtrip = %v steer=%v parts=%d", err, e.Steer, len(e.Parts))
	}
	count := 0
	if err := ReplayAnswerJournal(dir, func(string, Entry) error { count++; return nil }); err != nil || count != 1 {
		t.Fatalf("journal count=%d err=%v", count, err)
	}
	// The user's own text stays capped, with or without context.
	if _, _, err := SendRouterHandoff(dir, Entry{User: true, Parts: []string{strings.Repeat("y", maxTextBytes+1)}}, time.Now(), false, "ctx"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversize user text: %v", err)
	}
	// Textless handoff gets the default text; with no context it stays empty.
	name, _, err = SendRouterHandoff(dir, Entry{User: true}, time.Now(), false, "ctx")
	if err != nil {
		t.Fatal(err)
	}
	e, err = readEntry(filepath.Join(string(dir), name))
	if err != nil || !reflect.DeepEqual(e.Parts, []string{RouterHandoffDefaultText, "ctx"}) {
		t.Fatalf("default parts = %v %v", e.Parts, err)
	}
	if _, _, err := SendRouterHandoff(dir, Entry{User: true}, time.Now(), false, " "); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty handoff: %v", err)
	}
}

// A textless handoff that carries answers still gets the default text as
// its own first Part, so the context is always a separate final Part.
func TestRouterHandoffContextSeparatePartWithoutText(t *testing.T) {
	dir := Dir(t.TempDir())
	name, _, err := SendRouterHandoff(dir, Entry{User: true, Parts: []string{"  "}, Chips: []Chip{{ID: "01", Answer: "ok"}}}, time.Now(), false, "ctx")
	if err != nil {
		t.Fatal(err)
	}
	e, err := readEntry(filepath.Join(string(dir), name))
	if err != nil || !reflect.DeepEqual(e.Parts, []string{RouterHandoffDefaultText, "ctx"}) || len(e.Chips) != 1 {
		t.Fatalf("chips-only handoff parts = %q chips=%d %v", e.Parts, len(e.Chips), err)
	}
}
