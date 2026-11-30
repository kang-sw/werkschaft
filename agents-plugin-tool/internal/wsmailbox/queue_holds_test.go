package wsmailbox

import (
	"errors"
	"slices"
	"testing"
)

type testQueueHold struct {
	held    bool
	queued  int
	removed int
}

func (h *testQueueHold) Enqueued()  { h.queued++ }
func (h *testQueueHold) Held() bool { return h.held }
func (h *testQueueHold) Removed()   { h.removed++ }

func TestQueueHoldsPreserveEntryIdentityAndRestartFailsOpen(t *testing.T) {
	f := newMemFixture(t)
	persistent := f.open()
	store := f.paths.Store()
	const parentKey = "parent-key"
	parent := ReplyID(parentKey)
	hold := &testQueueHold{held: true}
	mail := Envelope{Label: "agent:display-only", Content: "same", SentAt: "2026-12-01T00:00:00Z"}
	if err := store.Update("enqueue", func(tx *Tx) error {
		if err := tx.Enqueue("", parent, mail, hold); err != nil {
			return err
		}
		return tx.Enqueue("", parent, mail, nil)
	}); err != nil {
		t.Fatal(err)
	}
	peek, err := NewPeeker(WaitTarget{SessionKey: parentKey, Paths: f.paths, Automatic: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := peek(); err != nil || !slices.Equal(got.Reply, []Envelope{mail}) {
		t.Fatalf("automatic peek=%+v, %v", got.Reply, err)
	}
	claim := func(automatic bool, fail error) []Envelope {
		t.Helper()
		var got []Envelope
		err := store.Update("claim", func(tx *Tx) error {
			var err error
			got, err = tx.ClaimQueue("", parent, automatic)
			return errors.Join(err, fail)
		})
		if !errors.Is(err, fail) {
			t.Fatal(err)
		}
		return got
	}
	if got := claim(true, nil); !slices.Equal(got, []Envelope{mail}) || hold.queued != 1 || hold.removed != 0 {
		t.Fatalf("automatic claim=%+v, hold=%+v", got, hold)
	}
	if got, err := peek(); err != nil || got.Woke() {
		t.Fatalf("polling saw held mail: %+v, %v", got, err)
	}
	if got := claim(false, errors.New("abort explicit pull")); len(got) != 1 || hold.removed != 0 {
		t.Fatalf("aborted pull=%+v, hold=%+v", got, hold)
	}
	f.kill(persistent)
	f.open()
	if got, err := peek(); err != nil || !slices.Equal(got.Reply, []Envelope{mail}) {
		t.Fatalf("restarted peek=%+v, %v", got, err)
	}
	if got := claim(false, nil); !slices.Equal(got, []Envelope{mail}) {
		t.Fatalf("restarted explicit claim=%+v", got)
	}
}
