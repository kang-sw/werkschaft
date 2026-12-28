package wswhiteboard

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

var errStampFault = errors.New("fault")

// stampBoard is a board with a transaction count and a commit fault switch.
type stampBoard struct {
	*BoardDB
	transactions int
	fail         bool
}

func newStampBoard(t *testing.T, topics ...string) *stampBoard {
	t.Helper()
	seed := ""
	for _, name := range topics {
		seed += hygieneTopic(name, "", StateWaiting, "")
	}
	f := &stampBoard{}
	f.BoardDB = hygieneBoard(t, hygieneState(t, seed), f.options())
	return f
}

func (f *stampBoard) options() BoardDBOptions {
	return BoardDBOptions{
		Observe: func(stage string) {
			if stage == "transaction-begin" {
				f.transactions++
			}
		},
		Fault: func(stage string) error {
			if f.fail && stage == "transaction-before-commit" {
				return errStampFault
			}
			return nil
		},
	}
}

func (f *stampBoard) reopen(t *testing.T) {
	t.Helper()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f.BoardDB = openTestBoardDB(t, f.dir, nil, f.options())
}

// action targets the board as it is now loaded.
func (f *stampBoard) action(topic string, on bool) wsinbox.StagedAction {
	return wsinbox.StagedAction{Kind: wsinbox.ActionTopicRubberStamp, Topic: topic, On: &on, Incarnation: f.State().LoadedAt}
}

func (f *stampBoard) deliver(quote string, actions ...wsinbox.StagedAction) ([]wsinbox.StagedActionFailure, error) {
	return f.ApplyStagedActions(wsinbox.StagedDelivery{EntryID: "entry", Actions: actions, Quote: quote})
}

func (f *stampBoard) apply(t *testing.T, quote string, actions ...wsinbox.StagedAction) {
	t.Helper()
	if failures, err := f.deliver(quote, actions...); err != nil || len(failures) != 0 {
		t.Fatalf("failures %+v, err %v", failures, err)
	}
}

func (f *stampBoard) rev() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rubberStampRev
}

// want checks the lead's view, the stored view, and the rows behind them.
func (f *stampBoard) want(t *testing.T, step string, quotes map[string]string, stored ...string) {
	t.Helper()
	if got := f.RubberStampQuotes(); !maps.Equal(got, quotes) {
		t.Fatalf("%s: quotes %q, want %q", step, got, quotes)
	}
	if got := f.RubberStampTopics(); !slices.Equal(got, stored) {
		t.Fatalf("%s: stored topics %q, want %q", step, got, stored)
	}
	if n := stampRows(t, f.BoardDB); n != len(stored) {
		t.Fatalf("%s: %d rows, want %d", step, n, len(stored))
	}
}

func stampRows(t *testing.T, b *BoardDB) (n int) {
	t.Helper()
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM topic_rubber_stamp`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRubberStampStoresDesiredState(t *testing.T) {
	f := newStampBoard(t, "A", "B")
	f.State() // the footprint of a lazily opened board settles once it is loaded
	before, hygiene := hygieneFootprint(t, f.BoardDB), f.HygieneRevision()
	step := func(name, quote string, transactions int, moved bool, quotes map[string]string, stored []string, actions ...wsinbox.StagedAction) {
		t.Helper()
		f.transactions = 0
		rev := f.rev()
		f.apply(t, quote, actions...)
		if f.transactions != transactions || (f.rev() != rev) != moved {
			t.Fatalf("%s: %d transactions, marker revision moved %d", name, f.transactions, f.rev()-rev)
		}
		f.want(t, name, quotes, stored...)
	}
	none := map[string]string{}
	step("OFF while off", "", 0, false, none, nil, f.action("A", false))
	on := f.action("A", true)
	step("ON", "go ahead", 1, true, map[string]string{"A": "go ahead"}, []string{"A"}, on)
	step("replayed ON", "go ahead", 0, false, map[string]string{"A": "go ahead"}, []string{"A"}, on)
	step("later ON", "still fine", 1, false, map[string]string{"A": "still fine"}, []string{"A"}, on)
	step("capsule only", "", 1, false, map[string]string{"A": on.RequestLine()}, []string{"A"}, on)
	step("two topics", "both", 1, true, map[string]string{"B": "both"}, []string{"B"}, f.action("B", true), f.action("A", false))
	step("last one wins", "x", 1, true, none, nil, f.action("B", true), f.action("B", false))
	step("ON again", "again", 1, true, map[string]string{"B": "again"}, []string{"B"}, f.action("B", true))

	// The result is the caller's own copy.
	f.RubberStampQuotes()["A"] = "forged"
	f.want(t, "edited copy", map[string]string{"B": "again"}, "B")
	if hygieneFootprint(t, f.BoardDB) != before || f.HygieneRevision() != hygiene {
		t.Fatal("a rubber-stamp write changed the board")
	}
	f.reopen(t)
	f.want(t, "reopened", map[string]string{"B": "again"}, "B")
	f.State()
	if hygieneFootprint(t, f.BoardDB) != before {
		t.Fatal("board differs after reopen")
	}
}

func TestRubberStampRefusals(t *testing.T) {
	for _, loaded := range []string{"", "2026-11-28T00:00:00.000Z"} {
		t.Run("token="+loaded, func(t *testing.T) {
			f := newStampBoard(t, "Open", "Shut")
			snoozeApply(t, f.BoardDB, snoozeIn("Shut", `<wb:close/>`), hygieneBase)
			if loaded != "" {
				if err := f.Update(func(s *State) error { s.LoadedAt = loaded; return nil }); err != nil {
					t.Fatal(err)
				}
				f.reopen(t) // publishes the new token
			}
			f.transactions = 0
			rev := f.rev()
			good := f.action("Open", true)
			bad := func(edit func(*wsinbox.StagedAction)) wsinbox.StagedAction {
				a := good
				edit(&a)
				return a
			}
			stale := ""
			if loaded == "" {
				stale = "other"
			}
			actions := []wsinbox.StagedAction{
				bad(func(a *wsinbox.StagedAction) { a.Kind = "other" }),
				bad(func(a *wsinbox.StagedAction) { a.On = nil }),
				bad(func(a *wsinbox.StagedAction) { a.Topic = "" }),
				bad(func(a *wsinbox.StagedAction) { a.Incarnation = stale }),
				bad(func(a *wsinbox.StagedAction) { a.Incarnation = loaded + " " }),
				f.action("Unknown", false),
				f.action("Shut", true),
			}
			want := []wsinbox.StagedActionFailure{
				{EntryID: "entry", Topic: "Open", On: true, Reason: "invalid"},
				{EntryID: "entry", Topic: "Open", Reason: "invalid"},
				{EntryID: "entry", On: true, Reason: "invalid"},
				{EntryID: "entry", Topic: "Open", On: true, Reason: "stale"},
				{EntryID: "entry", Topic: "Open", On: true, Reason: "stale"},
				{EntryID: "entry", Topic: "Unknown", Reason: "missing"},
				{EntryID: "entry", Topic: "Shut", On: true, Reason: "closed"},
			}
			got, err := f.deliver("q", actions...)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("failures %+v, err %v", got, err)
			}
			finish := (FolderStore{Dir: f.dir}).beginIncarnationLoad()
			got, err = f.deliver("q", good)
			finish(loaded, nil)
			if err != nil || len(got) != 1 || got[0].Reason != "stale" {
				t.Fatalf("during a load: failures %+v, err %v", got, err)
			}
			if f.transactions != 0 || f.rev() != rev {
				t.Fatal("a refused action opened a transaction or moved the markers")
			}
			f.want(t, "refused", map[string]string{})

			// Refused neighbors do not hold back a valid action.
			if got, err = f.deliver("q", append(actions, good)...); err != nil || !slices.Equal(got, want) {
				t.Fatalf("mixed entry: failures %+v, err %v", got, err)
			}
			f.want(t, "mixed entry", map[string]string{"Open": "q"}, "Open")

			// The admission gate alone cannot authorize a replaced state.
			if err := f.Update(func(s *State) error { s.LoadedAt = "replacement"; return nil }); err != nil {
				t.Fatal(err)
			}
			if got, err = f.deliver("q", good); err != nil || len(got) != 1 || got[0].Reason != "stale" {
				t.Fatalf("replaced state: failures %+v, err %v", got, err)
			}
			f.want(t, "replaced state", map[string]string{})
		})
	}
}

func TestRubberStampStoreError(t *testing.T) {
	f := newStampBoard(t, "A", "B")
	f.apply(t, "kept", f.action("A", true))
	failing := func(quote string, actions ...wsinbox.StagedAction) []wsinbox.StagedActionFailure {
		t.Helper()
		f.fail = true
		defer func() { f.fail = false }()
		failures, err := f.deliver(quote, actions...)
		if !errors.Is(err, errStampFault) {
			t.Fatalf("err = %v", err)
		}
		return failures
	}
	offA := wsinbox.StagedActionFailure{EntryID: "entry", Topic: "A", Reason: "store", Retrying: true}
	onB := wsinbox.StagedActionFailure{EntryID: "entry", Topic: "B", On: true, Reason: "store"}
	onA := wsinbox.StagedActionFailure{EntryID: "entry", Topic: "A", On: true, Reason: "store"}
	none := map[string]string{}

	// A failed ON leaves the earlier authority as it was.
	rev := f.rev()
	if got := failing("new", f.action("A", true), f.action("B", true)); !slices.Equal(got, []wsinbox.StagedActionFailure{onA, onB}) {
		t.Fatalf("failed ON = %+v", got)
	}
	f.want(t, "failed ON", map[string]string{"A": "kept"}, "A")
	if f.rev() != rev {
		t.Fatal("a failed ON moved the markers")
	}

	// A failed OFF withdraws it at once; the row and its neighbor stay.
	if got := failing("new", f.action("A", false), f.action("B", true)); !slices.Equal(got, []wsinbox.StagedActionFailure{offA, onB}) {
		t.Fatalf("failed OFF = %+v", got)
	}
	f.want(t, "failed OFF", none, "A")
	if f.rev() != rev+1 {
		t.Fatalf("failed OFF moved the markers %d times", f.rev()-rev)
	}
	failing("", f.action("A", false))
	if f.rev() != rev+1 {
		t.Fatal("a retry that failed again moved the markers")
	}
	failing("kept", f.action("A", true), f.action("B", true))
	f.want(t, "failed superseding ON", none, "A")

	// A later ON replaces the waiting OFF, even with nothing to write.
	f.transactions = 0
	f.apply(t, "kept", f.action("A", true))
	if f.transactions != 0 || f.rev() != rev+2 {
		t.Fatalf("superseding ON: %d transactions, markers moved %d", f.transactions, f.rev()-rev)
	}
	f.want(t, "superseding ON", map[string]string{"A": "kept"}, "A")

	// An OFF followed by an ON that both fail still revokes.
	if got := failing("new", f.action("A", false), f.action("A", true)); !slices.Equal(got, []wsinbox.StagedActionFailure{offA, onA}) {
		t.Fatalf("failed OFF then ON = %+v", got)
	}
	f.want(t, "failed OFF then ON", none, "A")
	f.apply(t, "", f.action("A", false))
	f.want(t, "retried OFF", none)
	f.reopen(t)
	f.want(t, "reopened", none)

	// A closed handle fails the same way, before any topic lookup.
	off, on := f.action("A", false), f.action("B", true)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := f.deliver("", off, on); err == nil || !slices.Equal(got, []wsinbox.StagedActionFailure{offA, onB}) {
		t.Fatalf("closed handle: failures %+v, err %v", got, err)
	}
}

func TestRubberStampClearedByClose(t *testing.T) {
	at := hygieneBase.Add(time.Hour)
	for name, closeTopic := range map[string]func(*stampBoard) error{
		"command": func(f *stampBoard) error {
			_, _, _, err := f.Apply(snoozeIn("A", `<wb:close/>`), Env{Now: at}, nil)
			return err
		},
		"command and reopen": func(f *stampBoard) error {
			_, _, _, err := f.Apply(snoozeIn("A", `<wb:close/><wb:log>again</wb:log><wb:state value="waiting"/>`), Env{Now: at}, nil)
			return err
		},
		"dashboard": func(f *stampBoard) error {
			_, err := f.UserCloseTopic("A", f.State().LoadedAt, at)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStampBoard(t, "A", "B")
			f.apply(t, "q", f.action("A", true), f.action("B", true))
			rev := f.rev()
			f.fail = true
			if err := closeTopic(f); !errors.Is(err, errStampFault) {
				t.Fatalf("err = %v", err)
			}
			f.fail = false
			f.want(t, "failed close", map[string]string{"A": "q", "B": "q"}, "A", "B")
			if f.rev() != rev {
				t.Fatal("a failed close moved the markers")
			}
			if err := closeTopic(f); err != nil {
				t.Fatal(err)
			}
			f.want(t, "closed", map[string]string{"B": "q"}, "B")
			if f.rev() != rev+1 {
				t.Fatalf("close moved the markers %d times", f.rev()-rev)
			}
			snoozeApply(t, f.BoardDB, snoozeIn("A", `<wb:log>more</wb:log>`), at)
			f.want(t, "new activity", map[string]string{"B": "q"}, "B")
			if f.rev() != rev+1 {
				t.Fatal("an ordinary write moved the markers")
			}
			f.reopen(t)
			f.want(t, "reopened", map[string]string{"B": "q"}, "B")
		})
	}
}

func TestRubberStampFollowsRenamedTopic(t *testing.T) {
	f := newStampBoard(t, "Long name")
	f.apply(t, "q", f.action("Long name", true))
	snoozeApply(t, f.BoardDB, `<wb:topic name="stem" label="Long name"/>`, hygieneBase)
	f.want(t, "adopted", map[string]string{"stem": "q"}, "stem")
	f.reopen(t)
	f.want(t, "reopened", map[string]string{"stem": "q"}, "stem")
	// An action staged under the old title still finds the topic.
	f.apply(t, "", f.action("Long name", false))
	f.want(t, "off by label", map[string]string{})
}

func TestRubberStampStaysOutOfCopies(t *testing.T) {
	f := newStampBoard(t, "A")
	const quote = "standing-quote-marker"
	f.apply(t, quote, f.action("A", true))
	old := f.action("A", true)
	if bytes.Contains(folderJSON(f.State()), []byte(quote)) {
		t.Fatal("State holds the quote")
	}
	data, err := f.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range zr.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		if err := errors.Join(err, r.Close()); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(body, []byte(quote)) {
			t.Fatalf("archive file %s holds the quote", file.Name)
		}
	}

	clone, err := CreateBoardDB(filepath.Join(t.TempDir(), "clone"), f.State(), BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clone.Close() })
	if len(clone.RubberStampTopics()) != 0 || stampRows(t, clone) != 0 {
		t.Fatal("a clone starts ON")
	}

	zipPath := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(zipPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	rev := f.rev()
	if _, _, err := f.LoadArchive(zipPath, hygieneBase); err != nil {
		t.Fatal(err)
	}
	f.want(t, "loaded", map[string]string{})
	if f.rev() != rev+1 {
		t.Fatalf("load moved the markers %d times", f.rev()-rev)
	}
	if got, err := f.deliver(quote, old); err != nil || len(got) != 1 || got[0].Reason != "stale" {
		t.Fatalf("action for the replaced board: failures %+v, err %v", got, err)
	}
	f.apply(t, quote, f.action("A", true))
	f.reopen(t)
	f.want(t, "loaded and reopened", map[string]string{"A": quote}, "A")
}

// An older binary closes topics, loads archives and opens boards without
// knowing the table.
func TestRubberStampOlderBinary(t *testing.T) {
	f := newStampBoard(t, "Keep", "Shut", "Loaded")
	f.apply(t, "q", f.action("Keep", true))
	snoozeApply(t, f.BoardDB, snoozeIn("Shut", `<wb:close/>`), hygieneBase)
	put := func(b *BoardDB, dir, loadedAt string) {
		t.Helper()
		if _, err := b.db.Exec(`INSERT INTO topic_rubber_stamp(topic_dir,loaded_at,quote) VALUES(?,?,'q')`, dir, loadedAt); err != nil {
			t.Fatal(err)
		}
	}
	loadedAt := f.State().LoadedAt
	put(f.BoardDB, f.topicDirs["Shut"], loadedAt)
	put(f.BoardDB, f.topicDirs["Loaded"], "2020-01-01T00:00:00.000Z")
	put(f.BoardDB, "t999", loadedAt)
	f.reopen(t)
	f.want(t, "pruned", map[string]string{"Keep": "q"}, "Keep")

	// Its archive load deletes the tables it knows with foreign keys on.
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, table := range []string{"item_holds", "mockup_bundles", "panels", "entries", "topics"} {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			t.Fatalf("delete %s: %v", table, err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	// A board it created has no table at all.
	if _, err := f.db.Exec(`DROP TABLE topic_rubber_stamp`); err != nil {
		t.Fatal(err)
	}
	f.reopen(t)
	f.want(t, "upgraded", map[string]string{})
	f.apply(t, "q", f.action("Keep", true))
	f.want(t, "upgraded ON", map[string]string{"Keep": "q"}, "Keep")
	var schema int
	if err := f.db.QueryRow(`SELECT schema_version FROM board_meta`).Scan(&schema); err != nil || schema != 1 {
		t.Fatalf("schema_version = %d, %v", schema, err)
	}

	// A stored row proves that a data transaction committed.
	empty, err := openBoardDBHandle(filepath.Join(t.TempDir(), "empty"), BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = empty.db.Close() })
	if fresh, err := empty.uncommitted(); err != nil || !fresh {
		t.Fatalf("schema-only board: uncommitted %v, %v", fresh, err)
	}
	put(empty, "t1", "")
	if fresh, err := empty.uncommitted(); err != nil || fresh {
		t.Fatalf("board with a row: uncommitted %v, %v", fresh, err)
	}
}

func TestRubberStampReceipt(t *testing.T) {
	f := newStampBoard(t, "A", "B")
	on := f.action("A", true)
	deliver := func(id, quote string, a wsinbox.StagedAction) {
		t.Helper()
		if failures, err := f.ApplyStagedActions(wsinbox.StagedDelivery{EntryID: id, Quote: quote, Actions: []wsinbox.StagedAction{a}}); err != nil || len(failures) != 0 {
			t.Fatalf("failures %+v, err %v", failures, err)
		}
	}
	want := func(step, id string, a wsinbox.StagedAction, committed, available bool) {
		t.Helper()
		if c, ok := f.HasStagedReceipt(id, a); c != committed || ok != available {
			t.Fatalf("%s: receipt %v, %v; want %v, %v", step, c, ok, committed, available)
		}
	}
	want("never on", "1", on, false, true)
	want("no entry", "", on, false, true)
	deliver("1", "q", on)
	want("on", "1", on, true, true)
	want("other entry", "2", on, false, true)
	want("other topic", "1", f.action("B", true), false, true)
	want("unknown topic", "1", f.action("C", true), false, true)
	want("OFF", "1", f.action("A", false), false, true)
	other := on
	other.Incarnation = "other"
	want("other board", "1", other, false, true)

	// Another entry with the same words takes the receipt, not the markers.
	rev := f.rev()
	f.transactions = 0
	deliver("1", "q", on)
	deliver("2", "q", on)
	deliver("2", "q", on)
	if f.transactions != 1 || f.rev() != rev {
		t.Fatalf("%d transactions, marker revision moved %d", f.transactions, f.rev()-rev)
	}
	want("taken over", "1", on, false, true)
	f.reopen(t)
	want("reopened", "2", on, true, true)

	// A write that fails leaves the receipt where it was.
	f.fail = true
	for _, a := range []wsinbox.StagedAction{on, f.action("A", false)} {
		if failures, err := f.ApplyStagedActions(wsinbox.StagedDelivery{EntryID: "3", Quote: "q", Actions: []wsinbox.StagedAction{a}}); !errors.Is(err, errStampFault) || len(failures) != 1 || failures[0].Reason != "store" {
			t.Fatalf("failures %+v, err %v", failures, err)
		}
	}
	f.fail = false
	want("failed ON", "3", on, false, true)
	want("waiting OFF", "2", on, true, true)

	deliver("4", "", f.action("A", false))
	want("off", "2", on, false, true)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	want("closed", "2", on, false, false)
}

// The journal and the board commit apart. These crash between the two.
func TestRubberStampReplayAfterCrash(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("20261228T00000%d.000000000Z-0000000%d", n, n) }
	refused := func(n int, reason string) wsinbox.StagedActionFailure {
		return wsinbox.StagedActionFailure{EntryID: id(n), Topic: "A", On: true, Reason: reason}
	}
	type fixture struct {
		*stampBoard
		accept func(n int, quote string, on bool)
		crash  func()
		replay func(want ...wsinbox.StagedActionFailure)
	}
	setup := func(t *testing.T) fixture {
		b := newStampBoard(t, "A")
		inbox := filepath.Join(filepath.Dir(b.dir), "inbox")
		if err := os.MkdirAll(inbox, 0o755); err != nil {
			t.Fatal(err)
		}
		replay := func(crash bool) ([]wsinbox.StagedActionFailure, error) {
			return wsinbox.ReplayStagedActionsWithReceipts(inbox, func(d wsinbox.StagedDelivery) []wsinbox.StagedActionFailure {
				failures, _ := b.ApplyStagedActions(d)
				if crash {
					panic(errStampFault)
				}
				return failures
			}, func(id string, a wsinbox.StagedAction) (bool, bool) { return b.HasStagedReceipt(id, a) })
		}
		return fixture{
			stampBoard: b,
			accept: func(n int, quote string, on bool) {
				t.Helper()
				rec := wsinbox.Record{Name: id(n) + ".json", Entry: wsinbox.Entry{Parts: []string{quote}, StagedActions: []wsinbox.StagedAction{b.action("A", on)}}}
				if err := errors.Join(wsinbox.PrepareStagedActions(inbox, []wsinbox.Record{rec}), wsinbox.AcceptStagedActions(inbox, []string{id(n)})); err != nil {
					t.Fatal(err)
				}
			},
			crash: func() {
				t.Helper()
				defer func() {
					if recover() != errStampFault {
						t.Fatal("the replay did not crash")
					}
				}()
				_, _ = replay(true)
			},
			replay: func(want ...wsinbox.StagedActionFailure) {
				t.Helper()
				b.transactions = 0
				if got, err := replay(false); err != nil || !slices.Equal(got, want) {
					t.Fatalf("replay returned %+v, %v; want %+v", got, err, want)
				}
			},
		}
	}
	newer := map[string]string{"A": "newer"}

	t.Run("after the commit", func(t *testing.T) {
		f := setup(t)
		f.accept(3, "newer", true)
		f.crash()
		f.reopen(t)
		f.accept(2, "older", true)
		f.replay(refused(2, "superseded"))
		f.accept(3, "newer", true) // delivered twice
		f.replay()
		if f.transactions != 0 {
			t.Fatal("a settled ON was written again")
		}
		f.want(t, "replayed", newer, "A")
		f.accept(1, "", false)
		f.replay()
		f.want(t, "late OFF", map[string]string{})
	})

	t.Run("before the commit", func(t *testing.T) {
		f := setup(t)
		f.accept(3, "newer", true)
		f.fail = true
		f.crash()
		f.fail = false
		f.reopen(t)
		f.replay(refused(3, "store"))
		f.accept(3, "newer", true)
		f.replay(refused(3, "store"))
		f.want(t, "replayed", map[string]string{})
	})

	t.Run("board unavailable", func(t *testing.T) {
		f := setup(t)
		f.accept(3, "newer", true)
		f.crash()
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		f.replay(refused(3, "unconfirmed"))
		f.reopen(t)
		f.accept(2, "older", true)
		f.replay(refused(2, "superseded"))
		f.want(t, "reopened", newer, "A")
	})
}

// The mask hides every stamp from the lead alone, in all three views at once.
func TestRubberStampMask(t *testing.T) {
	f := newStampBoard(t, "A", "B")
	none := map[string]string{}
	standing := map[string]string{"A": "standing"}
	check := func(step string, quotes map[string]string, stored ...string) {
		t.Helper()
		f.want(t, step, quotes, stored...)
		for view, idx := range map[string]BoardIndex{"base": f.BoardIndex(nil), "touched": f.BoardIndex(map[string]bool{"A": true})} {
			for _, topic := range []string{"A", "B"} {
				if got := indexTopic(t, idx, topic).RubberStamp; got != (quotes[topic] != "") {
					t.Fatalf("%s: %s view marks %s %v", step, view, topic, got)
				}
			}
		}
		out := snoozeApply(t, f.BoardDB, snoozeIn("A", stampAsk(ClassTechnical)), hygieneBase)
		if got := len(stampNudges(t, out, "standing")) != 0; got != (quotes["A"] != "") {
			t.Fatalf("%s: nudged %v", step, got)
		}
	}
	mask := func(masked bool, moved uint64) {
		t.Helper()
		rev := f.rev()
		f.transactions = 0
		f.MaskRubberStamps(masked)
		f.MaskRubberStamps(masked)
		if f.rev()-rev != moved || f.transactions != 0 {
			t.Fatalf("mask %v: %d transactions, marker revision moved %d, want %d", masked, f.transactions, f.rev()-rev, moved)
		}
	}

	mask(true, 0) // nothing was visible
	mask(false, 0)
	f.apply(t, "standing", f.action("A", true))
	check("ON", standing, "A")
	mask(true, 1)
	check("masked", none, "A")
	f.apply(t, "later", f.action("B", true))
	check("ON under the mask", none, "A", "B")
	mask(false, 1)
	check("unmasked", map[string]string{"A": "standing", "B": "later"}, "A", "B")

	// An OFF that waits for its write outlasts the mask.
	f.failOff(t, "B")
	mask(true, 1)
	mask(false, 1)
	check("OFF waiting", standing, "A", "B")
	f.apply(t, "", f.action("B", false))

	mask(true, 1)
	f.reopen(t)
	check("reopened", standing, "A")
	f.failOff(t, "A")
	mask(true, 0)
}

func TestRubberStampBefore(t *testing.T) {
	f := newStampBoard(t, "A", "B")
	want := func(step, entryID string, want bool) {
		t.Helper()
		if got := f.HasRubberStampBefore(entryID); got != want {
			t.Fatalf("%s: a stamp before %q: %v", step, entryID, got)
		}
	}
	want("no stamp", "z", false)
	f.apply(t, "q", f.action("A", true)) // by "entry"
	for range 2 {
		want("older", "entrx", false)
		want("same", "entry", false)
		want("newer", "entrz", true)
		f.reopen(t)
	}
	f.apply(t, "", f.action("A", false))
	want("OFF", "z", false)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	want("closed", "a", true)
}
