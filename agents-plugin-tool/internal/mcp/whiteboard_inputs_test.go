package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func inputEntries(t *testing.T, f *whiteboardFixture) []wswhiteboard.Entry {
	t.Helper()
	rec, err := f.s.sessions.readWhiteboard(f.key)
	if err != nil {
		t.Fatal(err)
	}
	var all []wswhiteboard.Entry
	for _, doc := range rec.Whiteboard.Topics {
		all = append(all, doc.Entries...)
	}
	return all
}
func lastInput(t *testing.T, f *whiteboardFixture) wswhiteboard.Entry {
	all := inputEntries(t, f)
	return all[len(all)-1]
}
func stampList(t *testing.T, e wswhiteboard.Entry) []boardInputStamp {
	t.Helper()
	var inputs []boardInputStamp
	if err := json.Unmarshal(e.Inputs, &inputs); err != nil {
		t.Fatal(err)
	}
	return inputs
}

func TestWhiteboardInputsActivationRestartAndEventless(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	dir, err := f.s.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	send := func(text string) string {
		t.Helper()
		name, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{text}}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return (wsinbox.Record{Name: name}).ID()
	}
	drain := func() {
		t.Helper()
		if _, err := wsinbox.Drain(dir); err != nil {
			t.Fatal(err)
		}
	}
	queued := send("queued before activation")
	old := send("already delivered")
	names, _ := wsinbox.Names(dir)
	if _, err := wsinbox.Steer(dir, names[len(names)-1]); err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.DrainSteer(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>activate</wb:log></wb:topic>`)
	all := inputEntries(t, f)
	if string(all[0].Inputs) != "[]" || all[0].InputsFloor <= old || all[0].InputsFloor <= queued {
		t.Fatalf("activation stamp %+v", all[0])
	}
	floor := all[0].InputsFloor
	f.s = restartTestBoardOwner(t, f.s, f.root, "restart")
	drain()
	f.update(t, `<wb:topic name="t"><wb:log>old queued record is below floor</wb:log></wb:topic>`)
	if lastInput(t, f).Inputs != nil {
		t.Fatal("below-floor message credited")
	}
	fresh := send("visible response later")
	drain()
	before := len(inputEntries(t, f))
	f.update(t, "")
	if len(inputEntries(t, f)) != before {
		t.Fatal("eventless batch invented an entry")
	}
	f.update(t, `<wb:topic name="t"><wb:log>response</wb:log></wb:topic>`)
	got := stampList(t, lastInput(t, f))
	if len(got) != 1 || got[0].InboxID != fresh || got[0].Excerpt != "visible response later" {
		t.Fatal("eventless attribution", got)
	}
	all = inputEntries(t, f)
	if all[0].InputsFloor != floor {
		t.Fatal("floor lost on restart")
	}
	f.update(t, `<wb:topic name="t"><wb:log>same iteration</wb:log></wb:topic>`)
	if lastInput(t, f).Inputs != nil {
		t.Fatal("delivery double credited")
	}
}

func TestWhiteboardInputsSteeringSetAndNewestAnswerChip(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	dir, _ := f.s.sessionInboxDir(f.key)
	f.update(t, `<wb:topic name="t"><wb:add class="policy"><wb:title>pick</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`)
	send := func(text string, at int64, answer string) string {
		t.Helper()
		e := wsinbox.Entry{Parts: []string{text}}
		if answer != "" {
			e.Chips = []wsinbox.Chip{{ID: "1", Answer: answer}}
		}
		name, _, err := wsinbox.Send(dir, e, time.UnixMilli(at))
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	follow := send("follow up", 1000, "")
	steer := send("steering", 2000, "")
	steer, err := wsinbox.Steer(dir, steer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.DrainSteer(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>steered</wb:log></wb:topic>`)
	if got := stampList(t, lastInput(t, f)); len(got) != 1 || got[0].InboxID != (wsinbox.Record{Name: steer}).ID() {
		t.Fatal(got)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>followed</wb:log></wb:topic>`)
	if got := stampList(t, lastInput(t, f)); len(got) != 1 || got[0].InboxID != (wsinbox.Record{Name: follow}).ID() {
		t.Fatal("high water skipped follow-up", got)
	}
	send("older answer", 3000, "a")
	send("newer answer", 4000, "b")
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>applied</wb:log></wb:topic><wb:answer id="1" value="b">owner words</wb:answer>`)
	all := inputEntries(t, f)
	last := all[len(all)-1]
	prev := all[len(all)-2]
	if last.AnswerSentAt != 4000 || prev.Seq == 0 || prev.Seq != last.Seq || len(stampList(t, prev)) != 2 {
		t.Fatalf("batch/answer stamps %+v %+v", prev, last)
	}
	f.update(t, `<wb:patch id="1" status="open"/><wb:answer id="1" value="a">manual answer</wb:answer>`)
	if lastInput(t, f).AnswerSentAt != 0 {
		t.Fatal("invented unmatched owner time")
	}
}

func TestWhiteboardInputsNoteOnlyCommentSendTime(t *testing.T) {
	t.Parallel()
	for _, olderAnswer := range []string{"", "a"} {
		t.Run("older-answer-"+olderAnswer, func(t *testing.T) {
			f := newParallelWhiteboardFixture(t)
			dir, err := f.s.sessionInboxDir(f.key)
			if err != nil {
				t.Fatal(err)
			}
			f.update(t, `<wb:topic name="t"><wb:add class="policy"><wb:title>pick</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`)
			if olderAnswer != "" {
				if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "1", Answer: olderAnswer}}}, time.UnixMilli(3000)); err != nil {
					t.Fatal(err)
				}
			}
			const note = "Please consider a third option"
			name, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "1", Note: note}}}, time.UnixMilli(4000))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := wsinbox.Drain(dir); err != nil {
				t.Fatal(err)
			}
			f.update(t, `<wb:answer id="1" value="">`+note+`</wb:answer>`)
			last := lastInput(t, f)
			if !(wswhiteboard.EntryView{Entry: last}).OwnerAnswer() || last.ItemID != 1 || last.AnswerSentAt != 4000 {
				t.Fatalf("note-only comment lost owner send time: %+v", last)
			}
			inputs := stampList(t, last)
			wantInputs := 1
			if olderAnswer != "" {
				wantInputs++
			}
			if len(inputs) != wantInputs {
				t.Fatalf("input count: %+v", inputs)
			}
			input := inputs[len(inputs)-1]
			if input.InboxID != (wsinbox.Record{Name: name}).ID() || input.SentAt != 4000 || len(input.ChipIDs) != 1 || input.ChipIDs[0] != "1" {
				t.Fatalf("note-only input provenance: %+v", inputs)
			}
			rec, err := f.s.sessions.readWhiteboard(f.key)
			if err != nil {
				t.Fatal(err)
			}
			item := rec.Whiteboard.Items[0]
			if item.Status != wswhiteboard.StatusCommented || item.Answer != "" || item.AnswerQuote != note {
				t.Fatalf("note-only comment: %+v", item)
			}
		})
	}
}

func TestWhiteboardInputsRetainedRecordsOnly(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	dir, _ := f.s.sessionInboxDir(f.key)
	f.update(t, `<wb:topic name="t"><wb:log>activate</wb:log></wb:topic>`)
	for i := 0; i < wsinbox.DrainedCap+1; i++ {
		if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{fmt.Sprint(i)}}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>retained response</wb:log></wb:topic>`)
	inputs := stampList(t, lastInput(t, f))
	if len(inputs) != wsinbox.DrainedCap || inputs[0].Excerpt != "1" {
		t.Fatal("aged-out record credited", inputs)
	}
	nudge := "Dashboard answer check: the owner's answers to (01) reached you, but those board items are still open. Record each answer you acted on with wb:answer (the owner's words as its body); if an item should stay open, say why. This check runs once per answer batch."
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Parts: []string{nudge}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>machine-only response</wb:log></wb:topic>`)
	if lastInput(t, f).Inputs != nil {
		t.Fatal("answer-check nudge credited as owner input")
	}
}

func TestWhiteboardInputsFiltersExecAndCronSystemEntries(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	dir, err := f.s.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>activate</wb:log></wb:topic>`)

	const execText = "[ws exec] exec_abc exited with code 0\nno output.\nRead more with exec.tail (exec_id exec_abc)."
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{
		Parts:   []string{execText},
		Steer:   true,
		EventID: "exec:exec_abc:exit",
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>after exec notice</wb:log></wb:topic>`)
	if got := lastInput(t, f).Inputs; got != nil {
		t.Fatalf("exec completion notice stamped as owner input: %s", got)
	}

	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{
		Parts: []string{"nightly status check"},
		Steer: true,
		Cron:  &wsinbox.Cron{ID: "c1", Name: "nightly", At: "2026-11-26T00:00:00Z"},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>after cron prompt</wb:log></wb:topic>`)
	if got := lastInput(t, f).Inputs; got != nil {
		t.Fatalf("scheduled cron prompt stamped as owner input: %s", got)
	}

	const quotedText = "[ws exec] exec_abc exited with code 0 — why did this happen?"
	userName, _, err := wsinbox.Send(dir, wsinbox.Entry{
		Parts: []string{quotedText},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>after user quote</wb:log></wb:topic>`)
	inputs := stampList(t, lastInput(t, f))
	wantID := (wsinbox.Record{Name: userName}).ID()
	if len(inputs) != 1 || inputs[0].InboxID != wantID || inputs[0].Excerpt != quotedText {
		t.Fatalf("quoted user message inputs = %+v, want single input id=%q excerpt=%q", inputs, wantID, quotedText)
	}
}

func TestStampBoardInputsCoWIsolation(t *testing.T) {
	f := newWhiteboardFixture(t)
	dir, err := f.s.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="alpha"><wb:add class="policy"><wb:title>pick</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add><wb:log>init-a</wb:log></wb:topic><wb:topic name="beta"><wb:log>init-b</wb:log></wb:topic>`)

	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{
		Parts: []string{"owner choice"},
		Chips: []wsinbox.Chip{{ID: "1", Answer: "a", SentAt: 5000}},
	}, time.UnixMilli(5000)); err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}

	rec, err := f.s.sessions.readWhiteboard(f.key)
	if err != nil {
		t.Fatal(err)
	}
	snap := rec.Whiteboard
	before := snap.EntrySeq
	if out, ps := wswhiteboard.Apply(snap, `<wb:topic name="alpha"><wb:log>fresh-one</wb:log></wb:topic><wb:answer id="1" value="a">owner chose A</wb:answer>`, wswhiteboard.Env{Now: time.UnixMilli(6000)}); len(ps) > 0 || out.Accepted == 0 {
		t.Fatalf("apply failed: %v", ps)
	}

	// Model a CoW-cloned State where every topic's Entries slice shares snap's
	// capacity-clipped backing slice immediately before stampBoardInputs runs.
	cow := *snap
	cow.Topics = slices.Clone(snap.Topics)
	for i := range cow.Topics {
		n := len(cow.Topics[i].Entries)
		cow.Topics[i].Entries = cow.Topics[i].Entries[:n:n]
	}

	origAlphaPtr := unsafe.SliceData(snap.Topics[0].Entries)
	origBetaPtr := unsafe.SliceData(snap.Topics[1].Entries)

	f.s.stampBoardInputs(f.key, &cow, before)

	if unsafe.SliceData(cow.Topics[0].Entries) == origAlphaPtr {
		t.Fatal("stampBoardInputs mutated CoW-shared Entries slice in place on alpha")
	}
	if unsafe.SliceData(cow.Topics[1].Entries) != origBetaPtr {
		t.Fatal("stampBoardInputs allocated a new Entries slice on untouched topic beta")
	}

	alpha := cow.Topics[0].Entries
	firstFresh := alpha[len(alpha)-2]
	secondFresh := alpha[len(alpha)-1]
	if firstFresh.Seq != cow.Seq || secondFresh.Seq != cow.Seq {
		t.Fatalf("fresh Seq mismatch: first=%d second=%d want=%d", firstFresh.Seq, secondFresh.Seq, cow.Seq)
	}
	if len(stampList(t, firstFresh)) != 1 || stampList(t, firstFresh)[0].Excerpt != "owner choice" {
		t.Fatalf("first fresh entry lost Inputs stamp after second fresh entry: %+v", firstFresh)
	}
	if secondFresh.AnswerSentAt != 5000 {
		t.Fatalf("second fresh entry AnswerSentAt = %d, want 5000", secondFresh.AnswerSentAt)
	}

	origAlpha := snap.Topics[0].Entries
	if origAlpha[len(origAlpha)-2].Seq != 0 || origAlpha[len(origAlpha)-2].Inputs != nil || origAlpha[len(origAlpha)-1].AnswerSentAt != 0 {
		t.Fatalf("source snapshot was mutated through CoW sharing: %+v", origAlpha[len(origAlpha)-2:])
	}

	// Also verify end-to-end whiteboard.update stamps multiple fresh entries in one topic while keeping beta untouched.
	f.update(t, `<wb:patch id="1" status="open"/>`)
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{
		Parts: []string{"owner choice b"},
		Chips: []wsinbox.Chip{{ID: "1", Answer: "b", SentAt: 7000}},
	}, time.UnixMilli(7000)); err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="alpha"><wb:log>e2e-fresh</wb:log></wb:topic><wb:answer id="1" value="b">owner chose B</wb:answer>`)
	recAfter, err := f.s.sessions.readWhiteboard(f.key)
	if err != nil {
		t.Fatal(err)
	}
	e2eAlpha := recAfter.Whiteboard.Topics[0].Entries
	e2eFirst := e2eAlpha[len(e2eAlpha)-2]
	e2eSecond := e2eAlpha[len(e2eAlpha)-1]
	e2eInputs := stampList(t, e2eFirst)
	if e2eFirst.Seq == 0 || e2eFirst.Seq != e2eSecond.Seq || len(e2eInputs) != 2 ||
		e2eInputs[0].Excerpt != "owner choice" || e2eInputs[1].Excerpt != "owner choice b" ||
		e2eSecond.AnswerSentAt != 7000 {
		t.Fatalf("e2e multi-entry stamps mismatch: %+v %+v", e2eFirst, e2eSecond)
	}
}
