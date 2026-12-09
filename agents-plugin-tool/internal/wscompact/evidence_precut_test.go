package wscompact

import (
	"strings"
	"testing"
)

func TestEvidencePrecutExplicitSecretEdges(t *testing.T) {
	secret := "private-start-" + strings.Repeat("sensitive-material-", 6000) + "-private-end"
	for i, body := range []string{
		"safe head " + secret + " safe tail",
		strings.Repeat("x", ToolBodyPerOutputBytes-100) + secret + strings.Repeat("z", 100000),
		strings.Repeat("z", 100000) + secret + strings.Repeat("x", ToolBodyPerOutputBytes-100),
		strings.Repeat("x", ToolBodyPerOutputBytes+EvidenceCutMargin-100) + secret + strings.Repeat("z", 100000),
		strings.Repeat("z", 100000) + secret + strings.Repeat("x", ToolBodyPerOutputBytes+EvidenceCutMargin-100),
	} {
		collector := NewEvidenceCollector(secret)
		collector.Add(ToolEvidence{Kind: ToolEvidenceResult, Failed: true, ID: "edge", Body: body})
		ev := collector.Set().Records[0]
		tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: []ToolEvidence{ev}}})
		row := tr.records[0]
		if strings.Contains(row.Body, "sensitive-material-") || strings.Contains(row.Body, "private-start-") || strings.Contains(row.Body, "private-end") {
			t.Fatal("explicit secret overlap survived pre-cut edge")
		}
		if !row.Truncated || row.BodyBytes != len(body) {
			t.Fatalf("case %d: truncated=%v body_bytes=%d want=%d", i, row.Truncated, row.BodyBytes, len(body))
		}
		// The first three retain an overlap that must be masked. The final
		// two discard the entire overlap in the conservative edge margin.
		if i < 3 && !row.Redacted {
			t.Fatalf("case %d: retained explicit-secret overlap was not marked redacted", i)
		}
	}
}

func TestEvidencePrecutPEMEdges(t *testing.T) {
	for _, body := range []string{
		"safe head\n-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("private-key-data\n", 10000) + "-----END PRIVATE KEY-----\nsafe tail",
		"safe head\n-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("private-key-data", 10000),
		strings.Repeat("private-key-data", 10000) + "\n-----END PRIVATE KEY-----\nsafe tail",
	} {
		collector := NewEvidenceCollector()
		collector.Add(ToolEvidence{Kind: ToolEvidenceResult, Failed: true, Body: body})
		text := BuildTranscript(TranscriptInput{Tools: collector.Set()}).Stream(100)
		if strings.Contains(text, "private-key-data") || strings.Contains(text, "PRIVATE KEY") {
			t.Fatal("partial PEM leaked from a cut edge")
		}
	}
}

func TestEvidencePrecutWholeAndOrdinaryEquivalence(t *testing.T) {
	for _, body := range []string{
		strings.Repeat("x", 4050) + "known-session-secret" + strings.Repeat("plain text.\n", 2000),
		strings.Repeat("ordinary output.\n", 10000),
	} {
		collector := NewEvidenceCollector("known-session-secret")
		ev := ToolEvidence{Kind: ToolEvidenceResult, Failed: true, Body: body}
		collector.Add(ev)
		want := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: []ToolEvidence{ev}}, Secrets: []string{"known-session-secret"}}).Stream(100)
		if got := BuildTranscript(TranscriptInput{Tools: collector.Set()}).Stream(100); got != want {
			t.Fatal("whole or ordinary pre-cut evidence changed final head/tail")
		}
	}
}
