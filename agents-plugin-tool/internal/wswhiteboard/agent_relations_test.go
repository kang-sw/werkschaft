package wswhiteboard

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func relateEnv() Env {
	env := testEnv()
	env.RelatableAgent = func(id string) bool { return id == "child" || id == "second" }
	return env
}

func relateXML(topic, attrs string) string {
	return `<wb:topic name="` + topic + `"><wb:relate ` + attrs + `/></wb:topic>`
}

func TestAgentLinkTopicEvidence(t *testing.T) {
	s := &State{}
	for _, tc := range []struct {
		attrs            string
		changed, refused bool
	}{
		{`agent="id:child"`, true, false},
		{`agent="id:child"`, false, false},
		{`agent="id:other"`, false, true},
		{`agent="id:second" action="remove"`, false, true},
		{`agent="id:child" role="review"`, true, false},
		{`agent="id:child" action="remove"`, true, false},
	} {
		out, problems := Apply(s, relateXML("work", tc.attrs), relateEnv())
		var want []string
		if tc.changed {
			want = []string{"work"}
		}
		if (len(problems) != 0) != tc.refused || !reflect.DeepEqual(out.AgentLinkTopics, want) {
			t.Fatalf("%s: topics=%v, problems=%v", tc.attrs, out.AgentLinkTopics, problems)
		}
	}
}

func TestRelateValidationAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		attrs string
		valid bool
	}{
		{`agent="id:child"`, true},
		{`agent="id:child" action="add" role="reviewer"`, true},
		{`agent="child"`, false}, {`agent="id:"`, false}, {`agent="id:../child"`, false},
		{`agent="id:other"`, false}, {`agent="id:child" action="replace"`, false},
		{`agent="id:child" role="line&#10;break"`, false},
		{`agent="id:child" role="` + strings.Repeat("a", 65) + `"`, false},
		{`agent="id:child" role="line&#x2028;break"`, false},
	} {
		t.Run(tc.attrs, func(t *testing.T) {
			s := &State{}
			_, p := Apply(s, relateXML("work", tc.attrs), relateEnv())
			if (len(p) == 0) != tc.valid {
				t.Fatalf("problems=%v", p)
			}
			if tc.valid && topicAgentRelations(s.Topics[0])["child"] != "" && !strings.Contains(tc.attrs, "reviewer") {
				t.Fatal(s)
			}
		})
	}
	s := &State{}
	apply := func(attrs string) {
		t.Helper()
		if _, p := Apply(s, relateXML("work", attrs), relateEnv()); len(p) > 0 {
			t.Fatal(p)
		}
	}
	apply(`agent="id:child" role="builder"`)
	n := s.EntrySeq
	apply(`agent="id:child" role="builder"`)
	if s.EntrySeq != n {
		t.Fatal("same-role add appended")
	}
	apply(`agent="id:child" role="reviewer"`)
	if s.EntrySeq != n+1 || topicAgentRelations(s.Topics[0])["child"] != "reviewer" {
		t.Fatal(s)
	}
	raw, _ := json.Marshal(s)
	var recovered State
	if err := json.Unmarshal(raw, &recovered); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(topicAgentRelations(s.Topics[0]), topicAgentRelations(recovered.Topics[0])) {
		t.Fatal("lost relations")
	}
	// A removed/unavailable daemon record must never prevent unlinking.
	env := testEnv()
	if _, p := Apply(&recovered, relateXML("work", `agent="id:child" action="remove"`), env); len(p) > 0 {
		t.Fatal(p)
	}
	if _, p := Apply(&recovered, relateXML("work", `agent="id:child" action="remove"`), env); len(p) == 0 {
		t.Fatal("unrelated remove accepted")
	}
	if len(topicAgentRelations(recovered.Topics[0])) != 0 {
		t.Fatal("remove did not survive replay")
	}
}

type relationBadgeResolver struct {
	badge AgentBadge
	ok    bool
}

func (r relationBadgeResolver) AgentStatus(string) (AgentBadge, bool) { return r.badge, r.ok }

func TestAgentBadgeProjectionAndClosedRetention(t *testing.T) {
	s := &State{}
	if _, p := Apply(s, relateXML("work", `agent="id:child" role="builder"`), relateEnv()); len(p) > 0 {
		t.Fatal(p)
	}
	for _, status := range []string{"running", "done", "closed", "failed", "unknown"} {
		b := AgentBadge{Status: status, Label: "label", Model: "model", Tier: "small", Holding: true, Alive: true}
		view := BuildView(s, ViewInput{Agents: relationBadgeResolver{b, true}})
		var got []AgentBadge
		for _, topic := range view.Topics {
			if topic.Name == "work" {
				got = topic.Agents
			}
		}
		if len(got) != 1 || got[0].ReplyID != "child" || got[0].Role != "builder" || got[0].Status != status {
			t.Fatalf("%s: %+v", status, got)
		}
		if status == "done" && got[0].StateLabel() != "idle" {
			t.Fatal(got)
		}
	}
}

func TestTopicCardAgentPresentation(t *testing.T) {
	s := &State{}
	if _, p := Apply(s, relateXML("work", `agent="id:child" role="builder"`), relateEnv()); len(p) > 0 {
		t.Fatal(p)
	}
	b := AgentBadge{Status: "running", Label: "Builder", Model: "model-1", Tier: "small", Holding: false, Alive: true}
	view := BuildView(s, ViewInput{Layout: LayoutFull, ReplyID: "owner", Agents: relationBadgeResolver{b, true}})
	if len(view.Topics) != 1 || len(view.Topics[0].Agents) != 1 || view.Topics[0].Agents[0].ReplyID != "child" || view.Topics[0].Agents[0].Role != "builder" {
		t.Fatalf("view model lost agent relation data: %+v", view.Topics)
	}
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	board := string(regions.Board)
	if !strings.Contains(board, `<span class="tname" title="work">work</span>`) || !strings.Contains(board, "Related agent id:child (builder): add.") {
		t.Fatalf("topic header or system log missing from board:\n%s", board)
	}
	for _, want := range []string{`class="dw wbag"`, `>1/1</span>`, `href="/s/child"`} {
		if !strings.Contains(board, want) {
			t.Fatalf("board markup missing %s:\n%s", want, board)
		}
	}
	if strings.Contains(board, "wb-agent-strip") {
		t.Fatalf("board renders a live agent strip:\n%s", board)
	}
	frags, err := RenderTopicFragments(view, []string{"work"})
	if err != nil || len(frags) != 1 {
		t.Fatalf("RenderTopicFragments: %v (%d)", err, len(frags))
	}
	frag := string(frags[0].HTML)
	for _, want := range []string{`class="dw wbag"`, `>1/1</span>`, `href="/s/child"`} {
		if !strings.Contains(frag, want) {
			t.Fatalf("topic fragment missing %s:\n%s", want, frag)
		}
	}
	if strings.Contains(frag, "wb-agent-strip") {
		t.Fatalf("topic fragment renders a live agent strip:\n%s", frag)
	}
}

func TestAgentLifecycleIndexRecoveryDedupAndIO(t *testing.T) {
	s := &State{}
	for _, topic := range []string{"a", "b", "closed"} {
		if _, p := Apply(s, relateXML(topic, `agent="id:child" role="builder"`), relateEnv()); len(p) > 0 {
			t.Fatal(p)
		}
	}
	mustApply(t, s, `<wb:topic name="closed"><wb:close/></wb:topic>`)
	dir := filepath.Join(t.TempDir(), "board")
	b := openTestBoardDB(t, dir, s, BoardDBOptions{})
	appendEvent := func(event AgentEvent) {
		t.Helper()
		if err := b.RecordAgentLifecycle(event, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	event := AgentEvent{ReplyID: "child", Kind: "started", HolderID: "holder-a", TurnStartSeq: 1}
	appendEvent(event)
	checkCount := func(want int) {
		t.Helper()
		got := 0
		for _, doc := range b.State().Topics {
			for _, e := range doc.Entries {
				a, ok := parseAgentEvent(e)
				if ok && a.Kind != "add" && a.Kind != "remove" {
					got++
					if doc.Name == "closed" || strings.ContainsAny(e.Text, "\r\n") || len(e.TopicState) > 0 || len(e.WaitingOn) > 0 {
						t.Fatalf("bad lifecycle %+v", e)
					}
				}
			}
		}
		if got != want {
			t.Fatalf("lifecycle rows %d want %d", got, want)
		}
	}
	checkCount(2)
	rev := b.Revision()
	before := wsstate.FileIOCounters()
	for i := 0; i < 25; i++ {
		appendEvent(event)
		appendEvent(AgentEvent{ReplyID: "unrelated", Kind: "started"})
	}
	after := wsstate.FileIOCounters()
	if b.Revision() != rev || !reflect.DeepEqual(before, after) {
		t.Fatalf("duplicate/unrelated changed revision or I/O: %v -> %v", before, after)
	}
	event.Kind = "completed"
	appendEvent(event) // No TurnID exists, by design.
	event.HolderID = "holder-b"
	event.Kind = "started"
	appendEvent(event)
	event.Kind = "failed"
	appendEvent(event)
	event.Kind = "closed"
	event.OpenGen = 1
	appendEvent(event)
	event.OpenGen = 2
	appendEvent(event)
	checkCount(12)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if !b.HasRelatedAgent("child") {
		t.Fatal("reload lost relation")
	}
	appendEvent(event)
	checkCount(12)
	event.Kind = "started"
	event.TurnStartSeq = 2
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := b.RecordAgentLifecycle(event, time.Now()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	checkCount(14)
	if !b.State().topicClosed("closed") {
		t.Fatal("lifecycle reopened closed topic")
	}
}

func TestAgentRelationSurvivesOldTopicUpsertAndUnknownEntryRoundTrip(t *testing.T) {
	s := &State{}
	if _, p := Apply(s, relateXML("work", `agent="id:child" role="builder"`), relateEnv()); len(p) > 0 {
		t.Fatal(p)
	}
	dir := filepath.Join(t.TempDir(), "board")
	b := openTestBoardDB(t, dir, s, BoardDBOptions{})
	// Model the old Entry decoder: agent_event is held only in its unknown map.
	entry := b.State().Topics[0].Entries[0]
	var old Entry
	raw, _ := json.Marshal(entry)
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	old.unknown = map[string]json.RawMessage{"agent_event": old.AgentEvent}
	old.AgentEvent = nil
	preserved, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var reread Entry
	if err := json.Unmarshal(preserved, &reread); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(entry.AgentEvent, reread.AgentEvent) {
		t.Fatal("old entry round trip lost metadata")
	}
	// The old topic-only writer strips future TopicDoc fields during UPSERT;
	// immutable entries remain in separate rows and reconstruct the relation.
	if err := b.Update(func(work *State) error { work.Topics[0].Body = "old writer edit"; work.Topics[0].Changed++; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if !b.HasRelatedAgent("child") {
		t.Fatal("old topic rewrite lost append-only relation")
	}
}

func TestAgentPresentationStates(t *testing.T) {
	for _, tc := range []struct {
		status                       string
		holding, alive, active, live bool
	}{
		{"running", false, true, true, true}, {"done", true, true, true, false},
		{"done", false, true, false, false}, {"closed", false, false, false, false},
		{"failed", false, false, false, true}, {"unknown", false, false, false, false},
	} {
		a := AgentBadge{Status: tc.status, Holding: tc.holding, Alive: tc.alive}
		topic := TopicView{Agents: []AgentBadge{a}}
		if a.Active() != tc.active || topic.HasLiveAgent() != tc.live || topic.HasFailedAgent() != (tc.status == "failed") {
			t.Fatalf("state %+v", tc)
		}
		if (len(topic.ActiveAgents()) == 1) != tc.active || (len(topic.AgentHistory()) == 1) == tc.active {
			t.Fatalf("partition %+v", tc)
		}
	}
	view := View{Layout: LayoutFull, Topics: []TopicView{{Name: "work", Agents: []AgentBadge{{Status: "done"}, {Status: "closed"}, {Status: "failed"}}}}}
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(regions.Board), `>0/3</span>`) || !strings.Contains(string(regions.Board), `<details class="wbag-history">`) {
		t.Fatal("missing count / history disclosure")
	}
}

func TestRelatedAgentLabelsLocalized(t *testing.T) {
	for _, tc := range []struct {
		lang, related, active, none, history, show string
	}{
		{"en", "Related agents", "Active (running / idle)", "None", "Completed / Closed history", "Show history (3)"},
		{"ko", "관련 에이전트", "활성 (실행 중 / 대기 중)", "없음", "완료 / 종료 이력", "이력 보기 (3)"},
		{"ja", "関連エージェント", "アクティブ（実行中 / 待機中）", "なし", "完了 / 終了の履歴", "履歴を表示（3）"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			// Failed agents leave the active list empty.
			view := View{Layout: LayoutFull, Lang: tc.lang, Topics: []TopicView{{Name: "work", Agents: []AgentBadge{{ReplyID: "failed", Status: "failed"}, {Status: "done"}, {Status: "closed"}}}}}
			regions, err := RenderRegions(view)
			if err != nil {
				t.Fatal(err)
			}
			frags, err := RenderTopicFragments(view, []string{"work"})
			if err != nil || len(frags) != 1 {
				t.Fatalf("topic fragments: %v (%d)", err, len(frags))
			}
			for _, markup := range []string{string(regions.Board), string(frags[0].HTML)} {
				for _, want := range []string{`aria-label="` + tc.related + `"`, `title="` + tc.related + `"`, `>` + tc.active + `<`, `>` + tc.none + `<`, `>` + tc.history + `<`, `<summary>` + tc.show + `</summary>`} {
					if !strings.Contains(markup, want) {
						t.Errorf("missing localized markup %q", want)
					}
				}
				if strings.Contains(markup, "wb-agent-strip") {
					t.Error("live agent strip rendered")
				}
			}
		})
	}
}

func TestTopicAgentRelationsResidentProjection(t *testing.T) {
	state := &State{}
	env := relateEnv()
	for _, xml := range []string{
		relateXML("alpha", `agent="id:second" role="build"`),
		relateXML("alpha", `agent="id:child" role="review"`),
		relateXML("beta", `agent="id:child"`),
	} {
		if _, problems := Apply(state, xml, env); len(problems) > 0 {
			t.Fatal(problems)
		}
	}
	// There is deliberately no SQLite handle: every projection must use RAM.
	b := &BoardDB{state: state}
	want := map[string][]TopicAgentLink{
		"alpha": {{ReplyID: "child", Role: "review"}, {ReplyID: "second", Role: "build"}},
		"beta":  {{ReplyID: "child"}},
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 5 {
		got := b.TopicAgentRelations()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("relations=%+v", got)
		}
		got["alpha"][0].Role = "caller mutation"
		delete(got, "beta")
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("file operations=%d", delta)
	}
	b.closed = true
	if got := b.TopicAgentRelations(); got != nil {
		t.Fatalf("closed=%v", got)
	}
	if got := (&BoardDB{state: &State{}}).TopicAgentRelations(); len(got) != 0 {
		t.Fatalf("empty=%v", got)
	}
}
