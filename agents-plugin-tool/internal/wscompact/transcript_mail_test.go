package wscompact

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTranscriptMailProjectionAcrossFields(t *testing.T) {
	at := time.Unix(100, 0)
	body := "canonical body for the projection"
	envelope := "mail from id:peer (" + at.UTC().Format(time.RFC3339) + "):\n" + body
	items := []DialogItem{
		{Kind: DialogMail, Timestamp: at, HistoryKey: "mail.json", Direction: "recv", Peer: "id:peer", Title: "message", Text: body},
		{Kind: DialogWake, Timestamp: at, Cause: "mail", Text: envelope},
	}
	tr := BuildTranscript(TranscriptInput{Dialog: items, Tools: ToolEvidenceSet{Records: []ToolEvidence{{Kind: ToolEvidenceResult, Body: "tool body"}}}})
	original := tr.Stream(100)
	before := "<worker-task>\ntask\n</worker-task>\n<session-state>\nstate\n</session-state>\n<recent-mail>\n" + restoreRecent("mail", "id:peer", body, at, body) + "</recent-mail>\n"
	after := "<held-mail>\nheld\n</held-mail>\n"
	// Derive the old canonical occurrence directly from the legacy projection.
	legacy := new(MailProjection).Project(before + BuildDialog("", items, DialogBytes) + "\n" + after)
	var prior []string
	for _, p := range []int{100, 80, 60, 40, 20, 0} {
		text, pre, post := tr.StreamWithMail(p, before, after)
		full := pre + text + post
		if strings.Count(full, body) != strings.Count(legacy, body) || strings.Count(full, body) != 1 {
			t.Fatalf("p=%d bodies: new=%s\nold=%s", p, full, legacy)
		}
		if strings.Contains(pre, body) != strings.Contains(legacy[:strings.Index(legacy, "## Dialog")], body) {
			t.Fatal("canonical occurrence changed", pre, legacy)
		}
		var dialog []string
		for _, row := range transcriptRows(t, text) {
			if row["type"] == "dialog" {
				dialog = append(dialog, row["text"].(string))
			}
		}
		if p == 100 {
			prior = dialog
		} else if !reflect.DeepEqual(prior, dialog) {
			t.Fatal("projection changed with shedding")
		}
		if text2, pre2, post2 := tr.StreamWithMail(p, before, after); text2 != text || pre2 != pre || post2 != post {
			t.Fatal("nondeterministic projection")
		}
	}
	if tr.Stream(100) != original {
		t.Fatal("mutated immutable transcript")
	}
	for _, empty := range []*Transcript{nil, BuildTranscript(TranscriptInput{})} {
		empty.StreamWithMail(100, "task", "held")
	}
}

func TestTranscriptMailActualTaskHeldParity(t *testing.T) {
	at := time.Unix(100, 0)
	body := "body shared by actual task and held mail"
	envelope := "mail from id:peer (" + at.UTC().Format(time.RFC3339) + "):\n" + body
	items := []DialogItem{{Kind: DialogMail, Timestamp: at, HistoryKey: "mail.json", Direction: "recv", Peer: "id:peer", Title: "message", Text: body}}
	before := "<worker-task>\n" + envelope + "\n</worker-task>\n<session-state>\nstate\n</session-state>\n"
	after := "<held-mail>\n- [1] " + envelope + "\n</held-mail>\n"
	legacy := new(MailProjection).Project(before + BuildDialog("", items, DialogBytes) + "\n" + after)
	tr := BuildTranscript(TranscriptInput{Dialog: items})
	text, pre, post := tr.StreamWithMail(100, before, after)
	// These legacy frames are not cross-source matches: preserve that behavior.
	if strings.Count(pre+text+post, body) != strings.Count(legacy, body) || strings.Count(legacy, body) != 3 {
		t.Fatal(pre, text, post, legacy)
	}
}
