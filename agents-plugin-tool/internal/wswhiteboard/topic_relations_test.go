package wswhiteboard

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUnifiedReferences(t *testing.T) {
	for _, attrs := range []string{`ticket="261202-feat-test"`, `topic="future" role="reference"`, `agent="id:child"`} {
		s := &State{}
		xml := relateXML("work", attrs)
		if _, p := Apply(s, xml, relateEnv()); len(p) > 0 {
			t.Fatal(p)
		}
		if len(s.Topics) != 1 {
			t.Fatal("reference-only topic was dropped")
		}
		n := s.EntrySeq
		if _, p := Apply(s, xml, relateEnv()); len(p) > 0 {
			t.Fatal(p)
		}
		if s.EntrySeq != n {
			t.Fatal("duplicate appended")
		}
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var restored State
		if err := json.Unmarshal(raw, &restored); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(attrs, "topic=") && len(topicRelations(restored.Topics[0])) != 1 {
			t.Fatal("lost reference")
		}
		attrs = strings.ReplaceAll(attrs, ` role="reference"`, "")
		if _, p := Apply(&restored, strings.ReplaceAll(relateXML("work", attrs), "wb:relate", "wb:unrelate"), relateEnv()); len(p) > 0 {
			t.Fatal(p)
		}
		if len(topicRelations(restored.Topics[0])) != 0 || len(restored.Topics[0].Tickets) != 0 || len(topicAgentRelations(restored.Topics[0])) != 0 {
			t.Fatal("remove failed")
		}
	}
	for _, attrs := range []string{`topic="work"`, `topic="bad stem"`, `ticket=" bad "`, `agent="id:child" ticket="261202-feat-test"`, `ticket="261202-feat-test" role="x"`, `topic=""`} {
		if _, p := Apply(&State{}, relateXML("work", attrs), relateEnv()); len(p) == 0 {
			t.Fatal("accepted", attrs)
		}
	}
}

// Model the previous Entry reader by retaining the additive field as unknown.
func TestTopicReferenceOldReaderPreservation(t *testing.T) {
	e := Entry{Kind: EntrySystem, TopicRelation: json.RawMessage(`{"topic":"future"}`)}
	raw, _ := json.Marshal(e)
	var old Entry
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	old.unknown = map[string]json.RawMessage{"topic_relation": old.TopicRelation}
	old.TopicRelation = nil
	raw, _ = json.Marshal(old)
	var restored Entry
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if len(topicRelations(TopicDoc{Entries: []Entry{restored}})) != 1 {
		t.Fatal("old reader lost metadata")
	}
}

func TestTopicReferencesDBQueryAndView(t *testing.T) {
	s := &State{}
	if _, p := Apply(s, relateXML("work", `topic="future" role="design"`)+`<wb:topic name="future" label="Future work"><wb:log>Target</wb:log></wb:topic>`, relateEnv()); len(p) > 0 {
		t.Fatal(p)
	}
	path := t.TempDir()
	b := openTestBoardDB(t, path, s, BoardDBOptions{})
	if err := b.Update(func(work *State) error { work.Topics[0].Body = "old writer edit"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b = openTestBoardDB(t, path, nil, BoardDBOptions{})
	s = b.State()
	if len(topicRelations(s.Topics[0])) != 1 {
		t.Fatal("reload lost relation")
	}
	q, p := queryItems(s, map[string]any{"topic": "work", "depth": "topics"}, QueryOptions{})
	if len(p) > 0 || !strings.Contains(FormatQuery(q), "related topic: future design") {
		t.Fatalf("%v %s", p, FormatQuery(q))
	}
	v := BuildView(s, ViewInput{Layout: LayoutFull, ReplyID: "owner"})
	regions, err := RenderRegions(v)
	if err != nil {
		t.Fatal(err)
	}
	html := string(regions.Board)
	if !strings.Contains(html, `href="#`+topicAnchor("future")+`"`) || !strings.Contains(html, ">Future work</span>") || !strings.Contains(html, `class="st wb-topic-ref-role">design</span>`) || !strings.Contains(html, `class="dw wb-topic-refs"`) || strings.Contains(html, `class="dw"`) {
		t.Fatal("reference rendering missing or mixed with waiting dependencies")
	}
}
