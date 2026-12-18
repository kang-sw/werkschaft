package wsinbox

import (
	"errors"
	"os"
	"reflect"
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
		{User: true, Parts: []string{"photo"}, Images: []string{"image"}},
	} {
		if got, err := StageMessage(e, time.Now(), false); err == nil || got != nil {
			t.Fatalf("staged %+v: %v", e, err)
		}
	}
}
