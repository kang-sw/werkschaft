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
	group   string
}

func (h *testQueueHold) Enqueued()         { h.queued++ }
func (h *testQueueHold) Held() bool        { return h.held }
func (h *testQueueHold) HoldGroup() string { return h.group }
func (h *testQueueHold) Removed()          { h.removed++ }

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

func TestQueueHoldsSurviveCapacityAndCompletionReport(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	member := &testQueueHold{held: true}
	completion := &testQueueHold{held: true}
	const id = "collecting-parent"
	if err := store.Update("fill", func(tx *Tx) error {
		for range MaxQueueLen {
			if err := tx.Enqueue("", id, Envelope{Content: "intermediate"}, member); err != nil {
				return err
			}
		}
		if err := tx.Enqueue("", id, Envelope{Content: "completion"}, completion); err != nil {
			return err
		}
		return tx.Enqueue("", id, Envelope{Content: "unrelated"}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	visible, err := store.replyQueue(id, true)
	if err != nil || len(visible) != 1 || visible[0].Content != "unrelated" {
		t.Fatalf("before release: %v %v", visible, err)
	}
	member.held, completion.held = false, false
	var claimed []Envelope
	if err := store.Update("drain", func(tx *Tx) error {
		var err error
		claimed, err = tx.ClaimQueue("", id, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(claimed) != MaxQueueLen+2 || claimed[0].Content != "intermediate" ||
		claimed[MaxQueueLen].Content != "completion" || member.removed != MaxQueueLen || completion.removed != 1 {
		t.Fatalf("drained %d entries; removed %d intermediate and %d completion holds", len(claimed), member.removed, completion.removed)
	}
}

func TestCollectionNamedHookHidesHeldUnread(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	path, err := f.paths.ForScope(ScopeMachine, "")
	if err != nil {
		t.Fatal(err)
	}
	held := &testQueueHold{held: true}
	if err := f.paths.Store().Update("send", func(tx *Tx) error {
		return tx.Enqueue(path, "lead", Envelope{Content: "child mail"}, held)
	}); err != nil {
		t.Fatal(err)
	}
	if notify, unread, err := f.paths.ShouldNotifyNamedInboxUnread("lead@machine", ""); err != nil || notify || unread != 0 {
		t.Fatalf("before release: notify=%v unread=%d err=%v", notify, unread, err)
	}
	held.held = false
	if notify, unread, err := f.paths.ShouldNotifyNamedInboxUnread("lead@machine", ""); err != nil || !notify || unread != 1 {
		t.Fatalf("after release: notify=%v unread=%d err=%v", notify, unread, err)
	}
}

func TestQueueHoldsSnapshotReadinessAcrossClaim(t *testing.T) {
	var view queueVisibility
	first := &testQueueHold{held: true, group: "batch"}
	second := &testQueueHold{held: false, group: "batch"}
	if !view.held(first) || !view.held(second) {
		t.Fatal("a release within the claim split the collection")
	}
	view = nil
	if view.held(second) || view.held(first) {
		t.Fatal("the next claim did not see the released collection")
	}
}
