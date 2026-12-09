package wscompact

import (
	"fmt"
	"strings"
	"testing"
	"unsafe"
)

func TestEvidenceCollectorTranscriptEquivalence(t *testing.T) {
	secret := strings.Repeat("session-private-", 700)
	secrets := []string{secret, "session-key-private"}
	collector := NewEvidenceCollector(secrets...)
	var all []ToolEvidence
	// More than the transcript's 128-record cap, within the replay frontier.
	for i := 0; i < 100; i++ {
		id := fmt.Sprint(i)
		body := "Bearer recognized-private session-key-private " + strings.Repeat("h", 4050) + secret + strings.Repeat("字\"\n", 6000) + "</transcript> tail"
		if i%7 == 0 {
			body = "data:image/png;base64," + strings.Repeat("aB1/", 4000)
		}
		for _, ev := range []ToolEvidence{
			{Kind: ToolEvidenceCall, ID: "call-" + id, Seq: uint64(2*i + 1), CallID: id, Tool: "read", Body: `{"args":"` + secret + strings.Repeat("x", 800) + `"}`},
			{Kind: ToolEvidenceResult, ID: "result-" + id, Seq: uint64(2*i + 2), CallID: id, Body: body, Failed: i%9 == 0},
		} {
			collector.Add(ev)
			all = append(all, ev)
		}
	}
	full := BuildTranscript(TranscriptInput{Secrets: secrets, SharedOrder: true, Tools: ToolEvidenceSet{Records: all}})
	bounded := BuildTranscript(TranscriptInput{Secrets: secrets, SharedOrder: true, Tools: collector.Set()})
	for _, p := range append([]int{100}, ShedPercents...) {
		if full.Stream(p) != bounded.Stream(p) {
			t.Fatalf("bounded preparation differs at %d%%", p)
		}
	}
	if strings.Contains(bounded.Stream(100), "session-private-") || strings.Contains(bounded.Stream(100), "recognized-private") {
		t.Fatal("secret survived preparation")
	}
	if got := BuildTranscript(TranscriptInput{Tools: collector.Set(), SharedOrder: true}).Stream(100); got != bounded.Stream(100) {
		t.Fatal("collector did not own redaction or deterministic preparation")
	}
}

func TestEvidenceCollectorIdentityBeforeMetadataCap(t *testing.T) {
	collector := NewEvidenceCollector()
	long := strings.Repeat("x", 500)
	var all []ToolEvidence
	for i := 0; i < 2; i++ {
		id := long + fmt.Sprint(i)
		all = append(all, ToolEvidence{Kind: ToolEvidenceCall, ID: "call-" + id, CallID: id, Tool: "read", Seq: uint64(i + 1)})
	}
	all = append(all, ToolEvidence{Kind: ToolEvidenceResult, ID: "result", CallID: long + "0", Body: "first", Seq: 3})
	for _, ev := range all {
		collector.Add(ev)
	}
	in := TranscriptInput{Tools: ToolEvidenceSet{Records: all}, Dialog: []DialogItem{{Kind: DialogTool, ToolCallID: long + "0", ToolName: "read", ToolArgs: "remove me"}}}
	want := BuildTranscript(in).Stream(100)
	in.Tools = collector.Set()
	if got := BuildTranscript(in).Stream(100); got != want {
		t.Fatalf("identity collision after metadata cap: %s", got)
	}
}

func TestEvidenceCollectorDelayedPairAndEviction(t *testing.T) {
	for _, evicted := range []bool{false, true} {
		t.Run(fmt.Sprint(evicted), func(t *testing.T) {
			collector := NewEvidenceCollector()
			collector.Add(ToolEvidence{Kind: ToolEvidenceCall, ID: "late-call", CallID: "late", Tool: "read", Seq: 1})
			for i := 0; i < EvidenceRecentCap+10; i++ {
				ev := ToolEvidence{Kind: ToolEvidenceResult, ID: fmt.Sprint(i), Seq: uint64(i + 2), Body: "intermediate"}
				if evicted {
					ev.Kind = ToolEvidenceCall
					ev.CallID = fmt.Sprint(i)
				}
				collector.Add(ev)
			}
			collector.Add(ToolEvidence{Kind: ToolEvidenceResult, ID: "late-result", CallID: "late", Seq: 1000, Body: "delayed"})
			tr := BuildTranscript(TranscriptInput{Tools: collector.Set()})
			found := false
			for _, r := range tr.records {
				if r.ID == "late-result" {
					found = true
					if r.Orphan != evicted || !evicted && r.Tool != "read" {
						t.Fatalf("delayed pairing changed: %+v", r)
					}
				}
			}
			if !found {
				t.Fatal("newest result was lost")
			}
		})
	}
}

func TestEvidenceCollectorFailureFrontierAndReset(t *testing.T) {
	collector := NewEvidenceCollector()
	collector.Add(ToolEvidence{Kind: ToolEvidenceCall, ID: "old-call", CallID: "failure", Tool: "check"})
	collector.Add(ToolEvidence{Kind: ToolEvidenceResult, ID: "old-failure", CallID: "failure", Failed: true, Body: "failure diagnostic"})
	for i := 0; i < 1000; i++ {
		collector.Add(resultEvidence(i, "success", false))
	}
	tr := BuildTranscript(TranscriptInput{Tools: collector.Set()})
	if !strings.Contains(tr.Stream(100), "failure diagnostic") || !strings.Contains(tr.Stream(100), `"id":"old-call"`) {
		t.Fatal("bounded replay lost failure reservation or its call")
	}
	collector.Reset()
	if collector.Len() != 0 || len(collector.Set().Records) != 0 || len(collector.calls) != 0 || len(collector.failures) != 0 {
		t.Fatal("reset retained previous window")
	}
	collector.Add(ToolEvidence{Kind: ToolEvidenceResult, CallID: "failure", Body: "fresh"})
	if !BuildTranscript(TranscriptInput{Tools: collector.Set()}).records[0].Orphan {
		t.Fatal("reset leaked call pairing")
	}
}

func TestEvidenceCollectorRetainedMemoryBound(t *testing.T) {
	collector := NewEvidenceCollector()
	// Every output slices one shared MiB buffer. Bound assertions concern live
	// retained copies, independent of allocation totals or elapsed/GC timing.
	shared := strings.Repeat("result: useful output.\n", (1<<20)/20+100)
	start := uintptr(unsafe.Pointer(unsafe.StringData(shared)))
	end := start + uintptr(len(shared))
	count := func() (int, int) {
		t.Helper()
		bytes, records := 0, 0
		for _, group := range [][]evidenceCandidate{collector.recent, collector.calls, collector.failures} {
			for _, candidate := range group {
				records++
				bytes += len(candidate.event.Body)
				if body := candidate.event.Body; len(body) > 0 {
					ptr := uintptr(unsafe.Pointer(unsafe.StringData(body)))
					if ptr >= start && ptr < end {
						t.Fatal("candidate pins shared source backing array")
					}
				}
				if candidate.call != nil {
					records++
					bytes += len(candidate.call.event.Body)
					if body := candidate.call.event.Body; len(body) > 0 {
						ptr := uintptr(unsafe.Pointer(unsafe.StringData(body)))
						if ptr >= start && ptr < end {
							t.Fatal("paired call pins shared source backing array")
						}
					}
				}
			}
		}
		return records, bytes
	}
	n := EvidenceRecentCap + 1
	previousRecords, previousBytes := 0, 0
	for i := 0; i < 2*n; i++ {
		id := fmt.Sprint(i)
		collector.Add(ToolEvidence{Kind: ToolEvidenceCall, ID: "call-" + id, CallID: id, Body: shared[i%100 : i%100+1000]})
		collector.Add(ToolEvidence{Kind: ToolEvidenceResult, ID: "result-" + id, CallID: id, Body: shared[i%100 : i%100+(1<<20)], Failed: true})
		if i+1 == n {
			previousRecords, previousBytes = count()
		}
	}
	records, bytes := count()
	maxRecords := 2*(EvidenceRecentCap+EvidenceFailureCap) + EvidenceCallCap
	maxBytes := (EvidenceRecentCap+EvidenceFailureCap)*2*(ToolBodyPerOutputBytes+EvidenceCutMargin) + (EvidenceRecentCap+EvidenceFailureCap+EvidenceCallCap)*2*(512+EvidenceCutMargin) + maxRecords*len(transcriptTruncation)
	if records > maxRecords || bytes > maxBytes || bytes == 0 {
		t.Fatalf("retained records=%d/%d body bytes=%d/%d", records, maxRecords, bytes, maxBytes)
	}
	if records != previousRecords || bytes != previousBytes {
		t.Fatalf("retention grows from N to 2N: %d/%d -> %d/%d", previousRecords, previousBytes, records, bytes)
	}
	t.Logf("retained slot records=%d body bytes=%d at both N=%d and 2N (maxima %d/%d)", records, bytes, n, maxRecords, maxBytes)
}
