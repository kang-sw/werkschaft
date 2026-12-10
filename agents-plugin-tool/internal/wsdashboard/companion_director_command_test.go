package wsdashboard

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func directorReplyCatalog() *companionDirectorCatalog {
	return &companionDirectorCatalog{PackID: "test", Rev: "one", Stickers: []string{"custom"}, Clips: []companionDirectorClip{
		{Key: "wave", Mask: "upper", DurationMs: 4200, Sections: []companionDirectorSection{
			{Name: "peak", StartMs: 1000, EndMs: 2800}, {Name: "tiny", EndMs: 100}, {Name: "zero"}, {Name: "backward", StartMs: 2, EndMs: 1},
		}},
		{Key: "full", Mask: "full", DurationMs: 20000},
		{Key: "loop", Mask: "head", DurationMs: 2500, Loop: true},
		{Key: "no_duration", Mask: "touched"},
	}}
}

func TestCompanionDirectorReplyFields(t *testing.T) {
	cat := directorReplyCatalog()
	allowed := map[string][]string{
		"scenario": {"celebrate_done"}, "gesture": {"bow", "phone_typing"},
		"expression": {"happy"}, "prop": {"coffee"}, "fx": {"sparkle"},
	}
	for _, tc := range []struct {
		name, reply string
		want        CompanionCommand
		outcome     companionDirectorOutcome
	}{
		{"clip", `{"clip":"wave","section":"peak","scenario":"celebrate_done","gesture":"bow"}`, CompanionCommand{Clip: "wave", Section: "peak", TTLms: 1800}, companionDirectorCommand},
		{"phone", `{"clip":"wave","gesture":"phone_typing"}`, CompanionCommand{Clip: "wave", Gesture: "phone_typing", TTLms: 4200}, companionDirectorCommand},
		{"bad clip keeps legacy", `{"clip":"absent","scenario":"celebrate_done","gesture":"bow","section":"peak"}`, CompanionCommand{Scenario: "celebrate_done", Gesture: "bow", TTLms: 6000}, companionDirectorCommand},
		{"bad section", `{"clip":"wave","section":"absent"}`, CompanionCommand{Clip: "wave", TTLms: 4200}, companionDirectorCommand},
		{"overlay", `{"overlay":"wave"}`, CompanionCommand{Overlay: "wave", TTLms: 4200}, companionDirectorCommand},
		{"full overlay", `{"overlay":"full","expression":"happy"}`, CompanionCommand{Expression: "happy", TTLms: 6000}, companionDirectorCommand},
		{"unknown overlay", `{"overlay":"missing","quip":"Fine"}`, CompanionCommand{Quip: "Fine", TTLms: 6000}, companionDirectorCommand},
		{"gaze", `{"gaze":"composer-top"}`, CompanionCommand{Gaze: "composer-top", TTLms: 6000}, companionDirectorCommand},
		{"bad gaze", `{"gaze":"prop:coffee","prop":"coffee"}`, CompanionCommand{Prop: "coffee", TTLms: 6000}, companionDirectorCommand},
		{"preset pop", `{"pop":"sweat"}`, CompanionCommand{Pop: &CompanionPop{ID: "sweat"}, TTLms: 6000}, companionDirectorCommand},
		{"sticker pop", `{"pop":{"id":"custom","at":"side"}}`, CompanionCommand{Pop: &CompanionPop{ID: "custom", At: "side"}, TTLms: 6000}, companionDirectorCommand},
		{"unknown pop", `{"pop":"absent","quip":"Fine"}`, CompanionCommand{Quip: "Fine", TTLms: 6000}, companionDirectorCommand},
		{"unknown anchor", `{"pop":{"id":"sweat","at":"moon"}}`, CompanionCommand{Pop: &CompanionPop{ID: "sweat"}, TTLms: 6000}, companionDirectorCommand},
		{"wrong anchor type", `{"pop":{"id":"sweat","at":7}}`, CompanionCommand{Pop: &CompanionPop{ID: "sweat"}, TTLms: 6000}, companionDirectorCommand},
		{"null anchor", `{"pop":{"id":"sweat","at":null}}`, CompanionCommand{Pop: &CompanionPop{ID: "sweat"}, TTLms: 6000}, companionDirectorCommand},
		{"extra pop members", `{"pop":{"id":"sweat","at":"head","ttlMs":100,"scale":{"arbitrary":true},"unknown":[]}}`, CompanionCommand{Pop: &CompanionPop{ID: "sweat", At: "head"}, TTLms: 6000}, companionDirectorCommand},
		{"bad pop shape", `{"pop":["sweat"],"quip":"Fine"}`, CompanionCommand{Quip: "Fine", TTLms: 6000}, companionDirectorCommand},
		{"bad pop type", `{"pop":{"id":7},"quip":"Fine"}`, CompanionCommand{Quip: "Fine", TTLms: 6000}, companionDirectorCommand},
		{"no pop id", `{"pop":{"at":"head"}}`, CompanionCommand{}, companionDirectorDiscarded},
		{"all invalid", `{"clip":"absent","section":"peak","overlay":"full","gaze":"rail-alert","pop":"absent","expression":"absent","gesture":"wave","scenario":"absent","prop":"absent","fx":"absent"}`, CompanionCommand{}, companionDirectorDiscarded},
		{"section alone", `{"section":"peak"}`, CompanionCommand{}, companionDirectorDiscarded},
		{"noop", `{"noop":true}`, CompanionCommand{}, companionDirectorNoop},
		{"noop alongside fields", `{"noop":true,"clip":"wave","pop":"sweat","quip":"Hello"}`, CompanionCommand{}, companionDirectorNoop},
		{"empty", `{}`, CompanionCommand{}, companionDirectorNoop},
		{"metadata only", `{"ttl_ms":2000,"breakout_target":"head","noop":false,"sessionId":"ignored"}`, CompanionCommand{}, companionDirectorNoop},
		{"empty actions", `{"clip":"","section":null,"overlay":"","gaze":null,"pop":"","quip":null}`, CompanionCommand{}, companionDirectorNoop},
		{"null pop", `{"pop":null}`, CompanionCommand{}, companionDirectorNoop},
		{"empty pop object", `{"pop":{}}`, CompanionCommand{}, companionDirectorDiscarded},
		{"empty pop id", `{"pop":{"id":""}}`, CompanionCommand{}, companionDirectorDiscarded},
		{"whitespace quip", `{"quip":"  "}`, CompanionCommand{}, companionDirectorDiscarded},
		{"unknown top-level", `{"quip":"Fine","unknown":true}`, CompanionCommand{}, companionDirectorDiscarded},
		{"trailing", `{"pop":"sweat"} {}`, CompanionCommand{}, companionDirectorDiscarded},
		{"wrong clip type", `{"clip":7}`, CompanionCommand{}, companionDirectorDiscarded},
		{"null reply", `null`, CompanionCommand{}, companionDirectorDiscarded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, outcome := parseCompanionDirectorReply(tc.reply, allowed, cat)
			if outcome != tc.outcome || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v / %v, want %+v / %v", got, outcome, tc.want, tc.outcome)
			}
		})
	}
	for _, gaze := range companionDirectorGazes {
		cmd, outcome := parseCompanionDirectorReply(`{"gaze":"`+gaze+`"}`, allowed, cat)
		if outcome != companionDirectorCommand || cmd.Gaze != gaze {
			t.Fatal(gaze, cmd, outcome)
		}
	}
	for _, at := range companionPopAnchors {
		cmd, outcome := parseCompanionDirectorReply(`{"pop":{"id":"sparkle","at":"`+at+`"}}`, allowed, cat)
		if outcome != companionDirectorCommand || cmd.Pop.At != at {
			t.Fatal(at, cmd, outcome)
		}
	}
}

func TestCompanionDirectorReplyTTL(t *testing.T) {
	for _, tc := range []struct {
		reply string
		want  int
	}{
		{`{"clip":"wave","section":"peak"}`, 1800},
		{`{"clip":"wave"}`, 4200},
		{`{"overlay":"wave","section":"peak"}`, 4200},
		{`{"clip":"loop"}`, 6000},
		{`{"clip":"no_duration"}`, 6000},
		{`{"clip":"wave","section":"zero"}`, 6000},
		{`{"clip":"wave","section":"backward"}`, 6000},
		{`{"clip":"wave","section":"tiny"}`, 1000},
		{`{"clip":"full"}`, 15000},
		{`{"clip":"wave","section":"peak","ttl_ms":9000}`, 9000},
		{`{"clip":"wave","ttl_ms":0}`, 1000},
		{`{"clip":"wave","ttl_ms":90000}`, 15000},
		{`{"clip":"wave","ttl_ms":null}`, 4200},
		{`{"clip":"wave","overlay":"loop"}`, 4200},
		{`{"clip":"loop","overlay":"wave"}`, 6000},
		{`{"overlay":"loop"}`, 6000},
		{`{"quip":"Hi"}`, 6000},
	} {
		cmd, outcome := parseCompanionDirectorReply(tc.reply, nil, directorReplyCatalog())
		if outcome != companionDirectorCommand || cmd.TTLms != tc.want {
			t.Errorf("%s: %+v / %v, want TTL %d", tc.reply, cmd, outcome, tc.want)
		}
	}
}

func TestCompanionCommandDirectorNormalization(t *testing.T) {
	for _, n := range []int{64, 65} {
		id := strings.Repeat("a", n)
		pop := &CompanionPop{ID: id, At: id}
		cmd, ok := normalizeCompanionCommand(CompanionCommand{SessionID: "s", Clip: id, Section: id, Overlay: id, Gaze: id, Pop: pop})
		if !ok {
			t.Fatal("valid session refused")
		}
		want := id
		if n > 64 {
			want = ""
		}
		if cmd.Clip != want || cmd.Section != want || cmd.Overlay != want || cmd.Gaze != want || (cmd.Pop == nil) != (n > 64) {
			t.Fatalf("length %d: %+v", n, cmd)
		}
		if pop.ID != id || pop.At != id {
			t.Fatal("normalization mutated caller's pop")
		}
	}
	for _, pop := range []*CompanionPop{{}, {At: "head"}, {ID: "sweat", At: strings.Repeat("界", 22)}} {
		cmd, _ := normalizeCompanionCommand(CompanionCommand{SessionID: "s", Pop: pop})
		if pop.ID == "" {
			if cmd.Pop != nil {
				t.Fatal(cmd.Pop)
			}
		} else if cmd.Pop == nil || cmd.Pop.At != "" {
			t.Fatal(cmd.Pop)
		}
	}
	cmd, _ := normalizeCompanionCommand(CompanionCommand{SessionID: "s", Clip: strings.Repeat("界", 22)})
	if cmd.Clip != "" {
		t.Fatal("limit must use bytes")
	}
	data, err := json.Marshal(CompanionCommand{SessionID: "s"})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"clip", "section", "overlay", "gaze", "pop"} {
		if strings.Contains(string(data), `"`+field+`"`) {
			t.Fatal("empty additive field emitted", string(data))
		}
	}
}
