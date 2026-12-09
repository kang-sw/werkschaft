package wscompact

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
)

// BuildEvidenceFallbackSummary uses the same bounded selection as inference and
// restore. A missing transcript preserves the legacy post-cut fallback exactly.
// Results supply failure evidence only; they never establish successful work or
// reread paths, especially when orphaned or omitted.
func BuildEvidenceFallbackSummary(records []wslive.RingRecord, root string, tr *Transcript, secrets ...string) *LeadSummary {
	if tr == nil {
		return BuildWorkerFallbackSummary(records, root, secrets...)
	}
	identities := make(map[[sha256.Size]byte]bool)
	failed := make(map[int]bool)
	for _, r := range tr.records {
		if r.Type == "tool_call" && r.CallID != "" {
			identities[r.callIdentity] = true
		}
		if r.Type == "tool_result" && r.Status == "failed" && r.callSource >= 0 {
			failed[r.callSource] = true
		}
	}
	combined := fallbackWithoutPreviews(records, identities)
	for _, r := range tr.records {
		if r.Type != "tool_call" {
			continue
		}
		combined = append(combined, wslive.RingRecord{RingEntry: wslive.RingEntry{
			Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{{Name: r.Tool, ArgsPreview: r.Args, Failed: failed[r.source]}}}}},
		}})
	}
	out := BuildWorkerFallbackSummary(combined, root, secrets...)
	var failures, names []string
	omitted := 0
	for i := len(tr.records) - 1; i >= 0; i-- {
		r := tr.records[i]
		if r.Type != "tool_result" {
			continue
		}
		if r.Omitted == "budget" || r.Omitted == "shed" || r.Omitted == "binary" {
			omitted++
		}
		if r.Status != "failed" || len(failures) >= maxFallbackToolTargets {
			continue
		}
		name := r.Tool
		if name == "" {
			name = "unknown tool"
		}
		label := name + " failed"
		if r.Orphan {
			label += " (call context missing)"
		}
		if r.Body != "" {
			label += ": " + BoundedText(normalizeInlineWhitespace(r.Body), 256)
		}
		failures, names = append(failures, label), append(names, name)
	}
	var details strings.Builder
	if len(failures) > 0 {
		details.WriteString("Recent failed tools:\n- " + strings.Join(failures, "\n- ") + "\n")
		out.Prose[3] = BoundedText(Scrub("Recent failed tools: "+strings.Join(names, ", ")+".\n"+out.Prose[3], secrets...), ProseFieldBytes)
	}
	if omitted > 0 {
		fmt.Fprintf(&details, "%d tool output(s) omitted; outcomes require retained metadata or fresh verification.\n", omitted)
	}
	if tr.status != EvidenceAvailable {
		fmt.Fprintf(&details, "Tool evidence %s (%s).\n", tr.status, tr.reason)
	}
	details.WriteString(out.Prose[6])
	out.Prose[6] = BoundedText(Scrub(strings.TrimSpace(details.String()), secrets...), ProseFieldBytes)
	return out
}

// Copy only changed ring summaries. Exact call identities, fingerprinted before
// display capping, replace previews; name/text similarity proves nothing.
func fallbackWithoutPreviews(records []wslive.RingRecord, identities map[[sha256.Size]byte]bool) []wslive.RingRecord {
	out := append([]wslive.RingRecord(nil), records...)
	for i, record := range out {
		if record.Kind != wslive.RingTools || record.Tools == nil {
			continue
		}
		ts := *record.Tools
		ts.Batches = append([]wslive.ToolBatch(nil), ts.Batches...)
		for b, batch := range ts.Batches {
			calls := make([]wslive.ToolCallArgs, 0, len(batch.CallArgs))
			for _, call := range batch.CallArgs {
				if call.ID != "" && identities[sha256.Sum256([]byte(call.ID))] {
					continue
				}
				calls = append(calls, call)
			}
			ts.Batches[b].CallArgs = calls
		}
		out[i].Tools = &ts
	}
	return out
}
