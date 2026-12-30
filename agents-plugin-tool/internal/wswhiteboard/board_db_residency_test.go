package wswhiteboard

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestBoardDBResidencyFullHistoryUpgradeAndReopen(t *testing.T) {
	dir := t.TempDir()
	initial, err := CreateBoardDB(dir, &State{}, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := initial.Close(); err != nil {
			t.Error(err)
		}
	})
	const entries = DisplayTail*3 + 1
	for i := range entries {
		commands := fmt.Sprintf(`<wb:topic name="History"><wb:log>entry-%03d</wb:log></wb:topic>`, i)
		_, problems, committed, err := initial.Apply(commands, Env{Now: stateNow.Add(time.Duration(i) * time.Second)}, nil)
		if err != nil || len(problems) != 0 || !committed {
			t.Fatalf("append %d: committed=%v problems=%v err=%v", i, committed, problems, err)
		}
	}
	if !initial.FullHistoryLoaded() {
		t.Fatal("newly created full board reported partial residency")
	}
	revision, instance := initial.Revision(), initial.Instance()
	want := initial.State()
	if err := initial.Close(); err != nil {
		t.Fatal(err)
	}
	for pass := range 2 {
		var observer displayObserver
		board := openTestBoardDB(t, dir, nil, observer.options())
		if board.Instance() == instance || board.Revision() != revision || board.FullHistoryLoaded() {
			t.Fatalf("pass %d did not reopen a partial board with stable revision", pass)
		}
		instance = board.Instance()
		before := observer.readRows()
		for range 3 {
			if board.FullHistoryLoaded() {
				t.Fatal("residency probe loaded history")
			}
		}
		if observer.readRows() != before || observer.count("entries-full-load") != 0 {
			t.Fatal("residency probes performed history I/O")
		}
		if _, _, _, err := board.DisplayProjectionErr(); err != nil {
			t.Fatal(err)
		}
		if board.FullHistoryLoaded() {
			t.Fatal("bounded display projection promoted full history")
		}
		state := board.State()
		if !board.FullHistoryLoaded() || state == nil || !reflect.DeepEqual(state, want) {
			t.Fatalf("pass %d full upgrade lost history", pass)
		}
		logs := 0
		for _, entry := range state.Topics[0].Entries {
			if !entry.IsLog() {
				continue
			}
			if entry.Text != fmt.Sprintf("entry-%03d", logs) {
				t.Fatalf("history[%d]=%q", logs, entry.Text)
			}
			logs++
		}
		if logs != entries {
			t.Fatalf("logs=%d want=%d", logs, entries)
		}
		loads, rows := observer.count("entries-full-load"), observer.readRows()
		if loads != 1 {
			t.Fatalf("full upgrade loads=%d want=1", loads)
		}
		board.State()
		if !board.FullHistoryLoaded() || observer.count("entries-full-load") != loads || observer.readRows() != rows || board.Revision() != revision {
			t.Fatal("unchanged full read reloaded or changed revision")
		}
		if err := board.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBoardDBResidencyHygieneCounterResetsButDurableHoldSurvives(t *testing.T) {
	dir := t.TempDir()
	options := BoardDBOptions{Now: func() time.Time { return stateNow }}
	board, err := CreateBoardDB(dir, &State{}, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := board.Close(); err != nil {
			t.Error(err)
		}
	})
	_, problems, committed, err := board.Apply(`<wb:topic name="Work"><wb:add class="check"><wb:title>Verify</wb:title></wb:add><wb:state value="discussing"/></wb:topic>`, Env{Now: stateNow}, nil)
	if err != nil || len(problems) != 0 || !committed {
		t.Fatalf("seed: committed=%v problems=%v err=%v", committed, problems, err)
	}
	revision := board.Revision()
	for _, held := range []bool{true, false, true} {
		before := board.HygieneRevision()
		if _, err := board.SetHold(1, held); err != nil {
			t.Fatal(err)
		}
		if board.HygieneRevision() <= before || board.Revision() != revision {
			t.Fatal("hold failed to change only hygiene revision")
		}
	}
	oldHygiene, oldInstance := board.HygieneRevision(), board.Instance()
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, options)
	if reopened.Instance() == oldInstance || reopened.Revision() != revision || reopened.HygieneRevision() >= oldHygiene || reopened.FullHistoryLoaded() {
		t.Fatal("fixture did not reopen with a reset raw hygiene counter and partial history")
	}
	if !slices.Equal(reopened.HeldIDs(), []int{1}) {
		t.Fatalf("reopen lost durable hold: %v", reopened.HeldIDs())
	}
	before := reopened.HygieneRevision()
	if _, err := reopened.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	if reopened.HygieneRevision() != before {
		t.Fatal("unchanged hold advanced raw hygiene revision")
	}
	if _, err := reopened.SetHold(1, false); err != nil {
		t.Fatal(err)
	}
	if reopened.HygieneRevision() <= before || reopened.Revision() != revision || reopened.FullHistoryLoaded() {
		t.Fatal("post-reopen hold write changed content revision or materialized history")
	}
}
