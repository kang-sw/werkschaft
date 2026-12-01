package wswhiteboard

import (
	"bytes"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBoardDBUserCloseTopic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "board")
	fixture := boardDBFixture()
	fixture.LoadedAt = "2026-11-28T00:00:00.000Z"
	fixture.Items[0].Answer = "earlier answer"
	fixture.Items[0].AnswerQuote = "owner's words"
	fixture.Items[0].AnsweredAt = testNow.Format(time.RFC3339Nano)
	fixture.Items[0].ReaskedAt = testNow.Format(reaskLayout)
	fixture.Items[0].ChangedAt = testNow.Format(time.RFC3339)
	for i, status := range []string{StatusAnswered, StatusAssumed, StatusCommented, StatusWithdrawn, StatusSuperseded} {
		fixture.Items = append(fixture.Items, Item{ID: i + 5, Topic: "work", Class: ClassPolicy, Title: status,
			Status: status, Answer: "a", AnswerQuote: "kept", AnsweredAt: testNow.Format(time.RFC3339Nano),
			ChangedAt: testNow.Format(time.RFC3339), Settled: i + 1})
	}
	fixture.Counter, fixture.SettleSeq = 10, 5
	fixture.Items = append(fixture.Items, Item{ID: 10, Topic: "other", Class: ClassCheck, Title: "other open ask", Status: StatusOpen, ChangedAt: testNow.Format(time.RFC3339)})
	stateApply(t, fixture, `<wb:topic name="work"><wb:state value="implementing" owner="executor" eta_minutes="40"/></wb:topic>`, testNow)
	var transactions atomic.Int64
	board, err := CreateBoardDB(dir, fixture, BoardDBOptions{Observe: func(stage string) {
		if stage == "transaction-begin" {
			transactions.Add(1)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = board.Close() })
	for _, id := range []int{4, 10} {
		if _, err := board.SetHold(id, true); err != nil {
			t.Fatal(err)
		}
	}
	before, revision := board.Snapshot()
	transactions.Store(0)
	closedAt := testNow.Add(2 * time.Minute)
	result, err := board.UserCloseTopic("Work", fixture.LoadedAt, closedAt)
	if err != nil {
		t.Fatal(err)
	}
	want := UserCloseResult{Changed: true, Topic: "work", Label: "Work", Incarnation: fixture.LoadedAt, Revision: revision + 1}
	if result != want || transactions.Load() != 1 {
		t.Fatalf("close = %+v, transactions = %d; want %+v and 1", result, transactions.Load(), want)
	}
	after := board.State()
	if !after.topicClosed("work") || after.Seq != before.Seq+1 || after.LoadedAt != before.LoadedAt || after.MetadataRevision != before.MetadataRevision+1 {
		t.Fatalf("close metadata = %s", folderJSON(after))
	}
	wantItem := before.Items[0]
	wantItem.Status, wantItem.Changed, wantItem.ChangedAt, wantItem.Settled = StatusWithdrawn, after.Seq, closedAt.Format(time.RFC3339), before.SettleSeq+1
	if !reflect.DeepEqual(after.Items[0], wantItem) || !reflect.DeepEqual(after.Items[1:], before.Items[1:]) {
		t.Fatalf("withdrawal lost answers or changed settled/other-topic items: %s", folderJSON(after.Items))
	}
	beforeEntries, entries := before.Topics[0].Entries, after.Topics[0].Entries
	if !reflect.DeepEqual(entries[:len(beforeEntries)], beforeEntries) || len(entries) != len(beforeEntries)+2 {
		t.Fatalf("close history = %s", folderJSON(entries))
	}
	for _, entry := range entries[len(beforeEntries):] {
		if entry.Kind != EntrySystem || entry.At != closedAt.Format(time.RFC3339Nano) {
			t.Fatalf("user close authored non-system history: %+v", entry)
		}
	}
	last := entries[len(entries)-1]
	r, code := parseTopicState(last)
	if !strings.HasPrefix(last.Text, "Topic closed by user.") || r.Op != "reset" || code != "" || r.Run == nil || r.ElapsedMS == nil || *r.ElapsedMS != 120000 {
		t.Fatalf("close reset = %+v (%s); entry %+v", r, code, last)
	}
	if view := after.TopicStates()["work"]; view.State != nil || view.Diagnostic != nil {
		t.Fatalf("close retained topic state: %+v", view)
	}
	if got := board.HeldIDs(); !reflect.DeepEqual(got, []int{10}) {
		t.Fatalf("holds = %v, want only other topic", got)
	}
	var heldClosed int
	if err := board.db.QueryRow(`SELECT count(*) FROM item_holds WHERE item_id=4`).Scan(&heldClosed); err != nil || heldClosed != 0 {
		t.Fatalf("withdrawn hold persisted: %d, %v", heldClosed, err)
	}
	wal := folderRead(t, filepath.Join(dir, boardDBName+"-wal"))
	transactions.Store(0)
	result, err = board.UserCloseTopic("work", fixture.LoadedAt, closedAt.Add(time.Minute))
	want.Changed = false
	if err != nil || result != want || transactions.Load() != 0 || !reflect.DeepEqual(board.State(), after) {
		t.Fatalf("already closed = %+v, %v; transactions %d", result, err, transactions.Load())
	}
	if !bytes.Equal(wal, folderRead(t, filepath.Join(dir, boardDBName+"-wal"))) {
		t.Fatal("already closed wrote WAL frames")
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if !reflect.DeepEqual(reopened.State(), after) || reopened.Revision() != want.Revision || !reflect.DeepEqual(reopened.HeldIDs(), []int{10}) {
		t.Fatal("close or holds did not persist")
	}
	if err := reopened.Update(func(s *State) error {
		mustApply(t, s, `<wb:topic name="work"><wb:log>New activity</wb:log></wb:topic>`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	state := reopened.State()
	if state.topicClosed("work") || state.Items[0].Status != StatusWithdrawn || state.TopicStates()["work"].State != nil {
		t.Fatal("new activity failed to reopen or restored withdrawn ask/state")
	}
}

func TestBoardDBUserCloseIncarnationAndMissingTopic(t *testing.T) {
	for _, actual := range []string{"", "2026-11-28T00:00:00.000Z"} {
		t.Run("token="+actual, func(t *testing.T) {
			fixture := boardDBFixture()
			fixture.LoadedAt = actual
			dir := filepath.Join(t.TempDir(), "board")
			var transactions atomic.Int64
			board, err := CreateBoardDB(dir, fixture, BoardDBOptions{Observe: func(stage string) {
				if stage == "transaction-begin" {
					transactions.Add(1)
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = board.Close() })
			before, revision := board.Snapshot()
			transactions.Store(0)
			for _, token := range []string{actual + " ", "different", "2026-11-28T00:00:00Z"} {
				if _, err := board.UserCloseTopic("work", token, testNow); !errors.Is(err, ErrBoardIncarnation) {
					t.Fatalf("token %q accepted for %q: %v", token, actual, err)
				}
			}
			if actual != "" {
				if _, err := board.UserCloseTopic("work", "", testNow); !errors.Is(err, ErrBoardIncarnation) {
					t.Fatalf("empty token bypassed loaded board: %v", err)
				}
			}
			if _, err := board.UserCloseTopic("missing", actual, testNow); !errors.Is(err, ErrTopicNotFound) {
				t.Fatalf("missing topic = %v", err)
			}
			finish := (FolderStore{Dir: dir}).beginIncarnationLoad()
			_, err = board.UserCloseTopic("work", actual, testNow)
			finish(actual, nil)
			if !errors.Is(err, ErrBoardIncarnation) {
				t.Fatalf("load-in-progress accepted close: %v", err)
			}
			if transactions.Load() != 0 || revision != board.Revision() || !reflect.DeepEqual(board.State(), before) {
				t.Fatal("refused close changed board or opened a transaction")
			}
			if result, err := board.UserCloseTopic("work", actual, testNow); err != nil || !result.Changed {
				t.Fatalf("matching exact token refused: %+v, %v", result, err)
			}
			// The admission cache alone cannot authorize a now-replaced state.
			if err := board.Update(func(s *State) error { s.LoadedAt = "replacement"; return nil }); err != nil {
				t.Fatal(err)
			}
			if _, err := board.UserCloseTopic("work", actual, testNow); !errors.Is(err, ErrBoardIncarnation) {
				t.Fatalf("locked state guard failed after replacement: %v", err)
			}
		})
	}
}

func TestBoardDBUserCloseRollback(t *testing.T) {
	board, dir := createHoldTestBoard(t, `<wb:topic name="work"><wb:add class="check"><wb:title>Check</wb:title></wb:add></wb:topic>`)
	if _, err := board.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	before, revision := board.Snapshot()
	failure := errors.New("close commit failed")
	board.opts.Fault = func(stage string) error {
		if stage == "transaction-before-commit" {
			return failure
		}
		return nil
	}
	result, err := board.UserCloseTopic("work", "", testNow)
	if !errors.Is(err, failure) || result.Changed || board.Revision() != revision || !reflect.DeepEqual(board.State(), before) || !reflect.DeepEqual(board.HeldIDs(), []int{1}) {
		t.Fatalf("failed close escaped transaction: %+v, %v", result, err)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if !reflect.DeepEqual(reopened.State(), before) || !reflect.DeepEqual(reopened.HeldIDs(), []int{1}) {
		t.Fatal("failed close or hold clearing persisted")
	}
}

func TestBoardDBUserCloseContentOnlyWaitingTopic(t *testing.T) {
	board, _ := createHoldTestBoard(t, `<wb:topic name="content"><wb:body>Keep this content</wb:body><wb:state value="waiting" on="owner"/></wb:topic>`)
	before := board.State()
	if _, ok := before.waitingDeclarations()["content"]; !ok {
		t.Fatal("fixture has no waiting declaration")
	}
	if result, err := board.UserCloseTopic("content", "", testNow); err != nil || !result.Changed {
		t.Fatalf("content-only close = %+v, %v", result, err)
	}
	after := board.State()
	if after.TopicBody("content") != before.TopicBody("content") || len(after.waitingDeclarations()) != 0 || after.TopicStates()["content"].State != nil {
		t.Fatal("close lost content or retained waiting state")
	}
	entries := after.Topics[0].Entries
	if last := entries[len(entries)-1]; last.Kind != EntrySystem || last.Text != "Topic closed by user." {
		t.Fatalf("close attribution = %+v", last)
	}
}
