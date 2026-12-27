package wswhiteboard

import (
	"reflect"
	"testing"
)

const preExistingSeed = `<wb:topic name="t"><wb:add class="technical"><wb:title>First ask</wb:title></wb:add><wb:add class="technical"><wb:title>Second ask</wb:title></wb:add><wb:panel name="plan" title="draft">old text</wb:panel><wb:state value="implementing" owner="lead" eta_minutes="30"/></wb:topic>`
const preExistingPanel = `<wb:topic name="t"><wb:panel title="update">new text</wb:panel></wb:topic>`

func TestPreExistingOpenAsksTriggers(t *testing.T) {
	for _, tc := range []struct {
		name, commands string
		trigger        bool
	}{
		{"new panel", preExistingPanel, true},
		{"panel patch", `<wb:topic name="t"><wb:panel name="plan" title="revised"><wb:change><wb:old>old text</wb:old><wb:new>revised text</wb:new></wb:change></wb:panel></wb:topic>`, true},
		{"add", `<wb:topic name="t"><wb:add class="technical"><wb:title>New ask</wb:title></wb:add></wb:topic>`, true},
		{"log", `<wb:topic name="t"><wb:log>progress</wb:log></wb:topic>`, false},
		{"state", `<wb:topic name="t"><wb:state value="researching" eta_minutes="20"/></wb:topic>`, false},
		{"eta", `<wb:topic name="t"><wb:eta minutes="40" reason="progress"/></wb:topic>`, false},
		{"patch", `<wb:patch id="1" status="open"/>`, false},
		{"answer", `<wb:answer id="1" value="yes">yes</wb:answer>`, false},
		{"close", `<wb:topic name="t"><wb:close result="done"/></wb:topic>`, false},
		{"body", `<wb:topic name="t"><wb:body>body</wb:body></wb:topic>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{}
			applyAt(t, st, preExistingSeed, testNow)
			out := applyAt(t, st, tc.commands, testNow)
			var want []TopicOpenAsks
			if tc.trigger {
				want = []TopicOpenAsks{{Topic: "t", Items: []OpenAsk{{1, "First ask"}, {2, "Second ask"}}}}
			}
			if !reflect.DeepEqual(out.PreExistingOpenAsks, want) {
				t.Fatalf("asks=%+v want=%+v", out.PreExistingOpenAsks, want)
			}
		})
	}
}

func TestPreExistingOpenAsksExclusions(t *testing.T) {
	for _, tc := range []struct {
		name, commands string
		ids            []int
		seen           []int
	}{
		{"no-op patch", `<wb:patch id="1" status="open"/>`, []int{2}, []int{1}},
		{"superseded", `<wb:topic name="t"><wb:add class="technical"><wb:title>Replacement</wb:title></wb:add></wb:topic><wb:patch id="1" status="superseded"/>`, []int{2}, []int{3, 1}},
		{"title patch", `<wb:patch id="1"><wb:title>Rephrased</wb:title></wb:patch>`, []int{2}, []int{1}},
		{"patch before panel", `<wb:patch id="2" status="open"/>`, []int{1}, []int{2}},
		{"answer", `<wb:answer id="1" value="yes">yes</wb:answer>`, []int{2}, []int{1}},
		{"multi answer", `<wb:answer ids="1 2" value="yes">yes</wb:answer>`, nil, []int{1, 2}},
		{"answer then reopen", `<wb:answer id="1" value="yes">yes</wb:answer><wb:patch id="1" status="open"/>`, []int{2}, []int{1, 1}},
		{"close then reopen", `<wb:topic name="t"><wb:close result="done"/></wb:topic><wb:patch id="1" status="open"/>`, nil, []int{1}},
		{"new add", `<wb:topic name="t"><wb:add class="technical"><wb:title>New</wb:title></wb:add></wb:topic>`, []int{1, 2}, []int{3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{}
			applyAt(t, st, preExistingSeed, testNow)
			commands := preExistingPanel + tc.commands
			if tc.name == "patch before panel" {
				commands = tc.commands + preExistingPanel
			}
			out := applyAt(t, st, commands, testNow)
			var ids []int
			for _, topic := range out.PreExistingOpenAsks {
				for _, ask := range topic.Items {
					ids = append(ids, ask.ID)
				}
			}
			if !reflect.DeepEqual(ids, tc.ids) || !reflect.DeepEqual(out.SeenIDs, tc.seen) {
				t.Fatalf("asks=%v seen=%v want=%v/%v", ids, out.SeenIDs, tc.ids, tc.seen)
			}
		})
	}
}

func TestPreExistingOpenAsksAcceptedParticipationAndSorting(t *testing.T) {
	st := &State{}
	applyAt(t, st, `<wb:topic name="z"><wb:add class="technical"><wb:title>Z</wb:title></wb:add></wb:topic><wb:topic name="a"><wb:add class="technical"><wb:title>A</wb:title></wb:add></wb:topic>`, testNow)
	out := applyAt(t, st, `<wb:topic name="z"><wb:panel title="one">one</wb:panel><wb:panel title="two">two</wb:panel></wb:topic><wb:topic name="a"><wb:panel title="one">one</wb:panel></wb:topic>`, testNow)
	want := []TopicOpenAsks{{"a", []OpenAsk{{2, "A"}}}, {"z", []OpenAsk{{1, "Z"}}}}
	if !reflect.DeepEqual(out.PreExistingOpenAsks, want) {
		t.Fatalf("%+v", out.PreExistingOpenAsks)
	}
	// A failed patch neither excludes nor marks the old ask seen.
	out, problems := Apply(st, `<wb:patch id="1" status="invalid"/><wb:topic name="z"><wb:panel title="three">three</wb:panel></wb:topic>`, testEnv())
	if len(problems) == 0 || len(out.PreExistingOpenAsks) != 1 || len(out.SeenIDs) != 0 {
		t.Fatalf("out=%+v problems=%v", out, problems)
	}
	// A refused panel is not a trigger, even beside an accepted log.
	out, problems = Apply(st, `<wb:topic name="z"><wb:panel name="missing"><wb:change><wb:old>no match</wb:old><wb:new>x</wb:new></wb:change></wb:panel><wb:log>still sound</wb:log></wb:topic>`, testEnv())
	if len(problems) == 0 || out.Accepted == 0 || len(out.PreExistingOpenAsks) != 0 {
		t.Fatalf("out=%+v problems=%v", out, problems)
	}
	// Unpartitionable input never exposes participation or asks.
	out, problems = Apply(st, preExistingPanel+`<wb:topic`, testEnv())
	if len(problems) == 0 || !out.Unpartitioned || len(out.PreExistingOpenAsks) != 0 || len(out.SeenIDs) != 0 {
		t.Fatalf("out=%+v problems=%v", out, problems)
	}
}

func TestPreExistingOpenAsksTopicAdoption(t *testing.T) {
	st := &State{}
	applyAt(t, st, `<wb:topic name="Long title"><wb:add class="technical"><wb:title>Keep this ask</wb:title></wb:add></wb:topic>`, testNow)
	out := applyAt(t, st, `<wb:topic name="Long title"><wb:panel title="progress">progress</wb:panel></wb:topic><wb:topic name="short" label="Long title"/>`, testNow)
	want := []TopicOpenAsks{{"short", []OpenAsk{{1, "Keep this ask"}}}}
	if !reflect.DeepEqual(out.PreExistingOpenAsks, want) {
		t.Fatalf("adopted topic lost edit participation: %+v", out.PreExistingOpenAsks)
	}
}

func TestPreExistingOpenAsksOnlyEditedTopic(t *testing.T) {
	st := &State{}
	applyAt(t, st, preExistingSeed+`<wb:topic name="sibling"><wb:add class="technical"><wb:title>Leave me alone</wb:title></wb:add></wb:topic>`, testNow)
	out := applyAt(t, st, preExistingPanel, testNow)
	if len(out.PreExistingOpenAsks) != 1 || out.PreExistingOpenAsks[0].Topic != "t" || len(out.PreExistingOpenAsks[0].Items) != 2 {
		t.Fatalf("sibling leaked: %+v", out.PreExistingOpenAsks)
	}
}

// TestBoardDBApplyHeldAsksAndHeldPatches pins the BoardDB.Apply handoff:
// user-held asks leave PreExistingOpenAsks (no stale-ask nudge), and each
// patched item held before the batch reports whether its hold survived.
func TestBoardDBApplyHeldAsksAndHeldPatches(t *testing.T) {
	b, _ := createHoldTestBoard(t, preExistingSeed+`<wb:topic name="u"><wb:add class="policy"><wb:title>Policy</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add><wb:add class="check"><wb:title>Check</wb:title></wb:add><wb:add class="check"><wb:title>Unheld</wb:title></wb:add></wb:topic>`)
	apply := func(commands string) Outcome {
		t.Helper()
		out, problems, committed, err := b.Apply(commands, Env{Now: testNow}, nil)
		if err != nil || !committed || len(problems) > 0 {
			t.Fatalf("Apply(%s) = committed %v err %v problems %v", commands, committed, err, problems)
		}
		return out
	}
	if _, _, err := b.SetHolds([]int{1}, true); err != nil {
		t.Fatal(err)
	}
	out := apply(preExistingPanel)
	if want := []TopicOpenAsks{{Topic: "t", Items: []OpenAsk{{2, "Second ask"}}}}; !reflect.DeepEqual(out.PreExistingOpenAsks, want) {
		t.Fatalf("held ask reached the reminder: %+v", out.PreExistingOpenAsks)
	}
	if out.HeldPatches != nil {
		t.Fatalf("HeldPatches without patches = %+v", out.HeldPatches)
	}
	if _, _, err := b.SetHolds([]int{2}, true); err != nil {
		t.Fatal(err)
	}
	if out := apply(preExistingPanel); out.PreExistingOpenAsks != nil {
		t.Fatalf("all-held topic still reminded: %+v", out.PreExistingOpenAsks)
	}

	if _, _, err := b.SetHolds([]int{3, 4}, true); err != nil {
		t.Fatal(err)
	}
	out = apply(`<wb:patch id="1"><wb:why>context only</wb:why></wb:patch><wb:patch id="1"><wb:why>again</wb:why></wb:patch>` +
		`<wb:patch id="3"><wb:title>Policy reworded</wb:title></wb:patch><wb:patch id="4" status="withdrawn"/><wb:patch id="5"><wb:why>not held</wb:why></wb:patch>`)
	want := []HeldPatch{{ID: 1, Kept: true, Open: true}, {ID: 3, Kept: false, Open: true}, {ID: 4, Kept: false, Open: false}}
	if !reflect.DeepEqual(out.HeldPatches, want) {
		t.Fatalf("HeldPatches = %+v, want %+v", out.HeldPatches, want)
	}
	if got := b.HeldIDs(); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("HeldIDs = %v, want [1 2]", got)
	}
}
