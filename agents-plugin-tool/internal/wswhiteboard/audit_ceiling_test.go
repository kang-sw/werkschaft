package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func ceilingDoc() auditDocument {
	doc := auditDocument{Trust: auditTrust, Mode: "focused"}
	for n := 0; n < 3; n++ {
		t := auditTopic{Name: fmt.Sprintf("t%d", n), Label: "label"}
		for i := 0; i < 6; i++ {
			t.Logs = append(t.Logs, auditEntry{ID: fmt.Sprintf("e%d", i), Text: strings.Repeat("l", 300)})
		}
		for i := 1; i <= 4; i++ {
			st := StatusOpen
			if i > 2 {
				st = StatusAnswered
			}
			t.Items = append(t.Items, auditItem{ID: i, Status: st, Title: strings.Repeat("t", 300), Rationale: strings.Repeat("r", 300), Answer: strings.Repeat("a", 300), Evidence: []string{"e1"}})
		}
		for i := 0; i < 12; i++ {
			t.Panels = append(t.Panels, auditEntry{ID: fmt.Sprintf("e%d", 50+i), PanelID: fmt.Sprintf("p%d", i), Text: strings.Repeat("p", 300)})
		}
		t.StatePanel = &auditEntry{ID: "e99", Text: strings.Repeat("s", 3000)}
		doc.Topics = append(doc.Topics, t)
	}
	return doc
}

// Sweeping the ceiling downward must shed in the documented order, count every
// omission, and never exceed the ceiling while any topic remains.
func TestEnforceCeilingShedOrderAndAccounting(t *testing.T) {
	orig := ceilingDoc()
	for ceiling := 20000; ceiling >= 150; ceiling -= 50 {
		var doc auditDocument
		raw, _ := json.Marshal(orig)
		_ = json.Unmarshal(raw, &doc)
		data, err := enforceCeiling(&doc, ceiling)
		if err != nil || (len(doc.Topics) > 0 && len(data) > ceiling) {
			t.Fatalf("ceiling %d: len %d topics %d %v", ceiling, len(data), len(doc.Topics), err)
		}
		if len(doc.Topics)+doc.OmittedTopics != 3 || (doc.OmittedTopics > 0 && !doc.Truncated) {
			t.Fatalf("ceiling %d: topics %d omitted %d truncated %v", ceiling, len(doc.Topics), doc.OmittedTopics, doc.Truncated)
		}
		logsGone, answeredGone, stateGone, panelTextGone, itemsCleared, panelsGone, itemsCut := true, true, true, true, true, true, false
		for _, tp := range doc.Topics {
			if len(tp.Logs)+tp.OmittedLogs != 6 || len(tp.Items)+tp.OmittedItems+tp.OmittedAnswered != 4 {
				t.Fatalf("ceiling %d: unaccounted %s logs %d+%d items %d+%d+%d", ceiling, tp.Name, len(tp.Logs), tp.OmittedLogs, len(tp.Items), tp.OmittedItems, tp.OmittedAnswered)
			}
			logsGone = logsGone && len(tp.Logs) == 0
			answeredGone = answeredGone && tp.OmittedAnswered == 2
			stateGone = stateGone && tp.StatePanel == nil
			for _, p := range tp.Panels {
				panelTextGone = panelTextGone && p.Text == ""
			}
			for _, it := range tp.Items {
				itemsCleared = itemsCleared && it.Rationale == "" && it.Answer == ""
			}
			panelsGone = panelsGone && len(tp.Panels) == 0
			itemsCut = itemsCut || tp.OmittedItems > 0
		}
		switch {
		case doc.OmittedTopics > 0 && !itemsCut && !panelsGone,
			itemsCut && !panelsGone,
			panelsGone && !itemsCleared,
			itemsCleared && len(doc.Topics) > 0 && !panelTextGone,
			panelTextGone && !stateGone,
			stateGone && !answeredGone,
			answeredGone && !logsGone:
			t.Fatalf("ceiling %d: shed out of order", ceiling)
		}
	}
	// A tight ceiling must reach the tail steps and count what they dropped.
	doc := ceilingDoc()
	if _, err := enforceCeiling(&doc, 400); err != nil || !doc.Truncated || doc.OmittedTopics == 0 {
		t.Fatalf("tail shed uncounted: %+v %v", doc.OmittedTopics, err)
	}
}

// quietRecaps drops recaps only for topics without open items and says so.
func TestAuditBuildQuietRecapsKeepsOpenTopicRecaps(t *testing.T) {
	s := &State{Items: []Item{{ID: 1, Topic: "busy", Status: StatusOpen, Title: "q"}}}
	for _, n := range []string{"busy", "idle"} {
		s.Topics = append(s.Topics, TopicDoc{Name: n, Entries: []Entry{{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Recap: "recap-" + n}}})
	}
	src := auditSource{s: s, names: []string{"busy", "idle"}}
	loud := src.build(auditDocument{}, auditLimits{logs: 2, logText: 100, recap: 100, itemText: 100, answer: 100, structural: 100})
	if loud.Truncated || loud.Topics[0].Panels[0].Text != "recap-busy" || loud.Topics[1].Panels[0].Text != "recap-idle" {
		t.Fatalf("loud: %+v", loud)
	}
	quiet := src.build(auditDocument{}, auditLimits{logs: 2, logText: 100, recap: 100, itemText: 100, answer: 100, structural: 100, quietRecaps: true})
	if !quiet.Truncated || quiet.Topics[0].Panels[0].Text != "recap-busy" || quiet.Topics[1].Panels[0].Text != "" {
		t.Fatalf("quiet: %+v", quiet)
	}
}
