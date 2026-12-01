package wswhiteboard

import (
	"reflect"
	"testing"
)

const preExistingSeed = `<wb:topic name="t"><wb:add class="technical"><wb:title>First ask</wb:title></wb:add><wb:add class="technical"><wb:title>Second ask</wb:title></wb:add><wb:panel name="plan" recap="draft">old text</wb:panel><wb:state value="implementing" owner="lead" eta_minutes="30"/></wb:topic>`
const preExistingPanel = `<wb:topic name="t"><wb:panel recap="update">new text</wb:panel></wb:topic>`

func TestPreExistingOpenAsksTriggers(t *testing.T) {
	for _, tc := range []struct {
		name, commands string
		trigger        bool
	}{
		{"new panel", preExistingPanel, true},
		{"panel patch", `<wb:topic name="t"><wb:panel name="plan" recap="revised"><wb:change><wb:old>old text</wb:old><wb:new>revised text</wb:new></wb:change></wb:panel></wb:topic>`, true},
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
	out := applyAt(t, st, `<wb:topic name="z"><wb:panel recap="one">one</wb:panel><wb:panel recap="two">two</wb:panel></wb:topic><wb:topic name="a"><wb:panel recap="one">one</wb:panel></wb:topic>`, testNow)
	want := []TopicOpenAsks{{"a", []OpenAsk{{2, "A"}}}, {"z", []OpenAsk{{1, "Z"}}}}
	if !reflect.DeepEqual(out.PreExistingOpenAsks, want) {
		t.Fatalf("%+v", out.PreExistingOpenAsks)
	}
	// A failed patch neither excludes nor marks the old ask seen.
	out, problems := Apply(st, `<wb:patch id="1" status="invalid"/><wb:topic name="z"><wb:panel recap="three">three</wb:panel></wb:topic>`, testEnv())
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
	out := applyAt(t, st, `<wb:topic name="Long title"><wb:panel recap="progress">progress</wb:panel></wb:topic><wb:topic name="short" label="Long title"/>`, testNow)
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
