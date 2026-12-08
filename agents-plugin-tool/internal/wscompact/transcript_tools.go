package wscompact

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
)

// Calls are indexed by the original identity before any display-field cap.
// Display truncation must never correlate two distinct adversarial CallIDs.
func selectTranscriptTools(input []ToolEvidence, secrets []string, metaBudget int) ([]transcriptRecord, map[string]int) {
	calls := make(map[string]int)
	seen := make(map[string]bool)
	valid := make([]bool, len(input))
	for i := len(input) - 1; i >= 0; i-- {
		ev := input[i]
		if ev.Kind != ToolEvidenceCall && ev.Kind != ToolEvidenceResult || ev.ID != "" && seen[ev.ID] {
			continue
		}
		if ev.ID != "" {
			seen[ev.ID] = true
		}
		valid[i] = true
		if ev.Kind == ToolEvidenceCall && ev.CallID != "" {
			if _, ok := calls[ev.CallID]; !ok {
				calls[ev.CallID] = i
			}
		}
	}
	selected := make(map[int]bool)
	out := make([]transcriptRecord, 0, min(len(input), ToolRecordCap))
	meta := 0
	for i := len(input) - 1; i >= 0 && len(out) < ToolRecordCap; i-- {
		if !valid[i] || selected[i] {
			continue
		}
		group := []int{i}
		if input[i].Kind == ToolEvidenceResult && input[i].CallID != "" {
			if call, ok := calls[input[i].CallID]; ok && !selected[call] {
				group = append(group, call)
			}
		}
		candidates := make([]transcriptRecord, 0, len(group))
		cost := 0
		for _, index := range group {
			r := transcriptToolMetadata(input, index, calls, secrets)
			cost += transcriptMetadataBytes(r)
			candidates = append(candidates, r)
		}
		// Prefer a whole call/result group. If it cannot fit, retain the newer
		// individual record honestly (an unselected call makes a result orphan).
		if len(out)+len(group) > ToolRecordCap || meta+cost > metaBudget {
			group, candidates = group[:1], candidates[:1]
			cost = transcriptMetadataBytes(candidates[0])
		}
		if meta+cost > metaBudget {
			continue
		}
		out = append(out, candidates...)
		meta += cost
		for _, index := range group {
			selected[index] = true
		}
	}
	// Body selection is source-newest first, independent of group admission.
	// Reservation protects failures only here; the overflow ladder later sheds
	// all selected bodies in emitted chronological order, including failures.
	for i := range out {
		r := &out[i]
		if r.Type != "tool_result" {
			continue
		}
		if r.callSource >= 0 && !selected[r.callSource] {
			r.callSource = -1
		}
		r.Orphan = r.callSource < 0
		ev := input[r.source]
		if ev.Binary || transcriptBinary(ev.Body) {
			r.Omitted = "binary"
			continue
		}
		clean, redacted := transcriptClean(ev.Body, secrets)
		r.Redacted = r.Redacted || redacted
		body, truncated := boundEncodedText(clean, ToolBodyPerOutputBytes)
		r.Body, r.Truncated = body, r.Truncated || truncated
	}
	// Admission above is newest-first but a skewed call can introduce an older
	// group member ahead of a newer result. Compare actual source positions.
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	// At most 128 entries; insertion sort avoids a second full record copy.
	for i := 1; i < len(order); i++ {
		for j := i; j > 0 && out[order[j]].source > out[order[j-1]].source; j-- {
			order[j], order[j-1] = order[j-1], order[j]
		}
	}
	kept := make([]bool, len(out))
	used := 0
	for _, i := range order {
		r := out[i]
		n := encodedTextBytes(r.Body)
		if r.Status == "failed" && n > 0 && used+n <= ToolFailureReserveBytes {
			kept[i] = true
			used += n
		}
	}
	for _, i := range order {
		n := encodedTextBytes(out[i].Body)
		if !kept[i] && n > 0 && used+n <= ToolBodyBudgetBytes {
			kept[i] = true
			used += n
		}
	}
	for i := range out {
		if out[i].Body != "" && !kept[i] {
			out[i].Body, out[i].Omitted = "", "budget"
		}
	}
	return out, calls
}

func transcriptToolMetadata(input []ToolEvidence, index int, calls map[string]int, secrets []string) transcriptRecord {
	ev := input[index]
	r := transcriptRecord{
		Type: string(ev.Kind), ID: transcriptField(ev.ID, secrets), Seq: ev.Seq,
		At: transcriptStamp(ev.At), CallID: transcriptField(ev.CallID, secrets),
		Tool: transcriptField(ev.Tool, secrets), when: ev.At, order: ev.Seq,
		source: index, callSource: -1,
	}
	if ev.CallID != "" {
		r.callIdentity = sha256.Sum256([]byte(ev.CallID))
	}
	if ev.Kind == ToolEvidenceCall {
		r.ParentID, r.ParentTool = transcriptField(ev.ParentID, secrets), transcriptField(ev.ParentTool, secrets)
		clean, _ := transcriptClean(ev.Body, secrets)
		if ev.Binary || transcriptBinary(clean) {
			clean = "[binary/media omitted]"
			r.ArgsTruncated = true
		}
		args, truncated := boundEncodedText(clean, 512)
		r.Args, r.ArgsTruncated = args, r.ArgsTruncated || truncated || ev.Truncated
	} else {
		r.Status = "ok"
		if ev.Failed {
			r.Status = "failed"
		}
		r.BodyBytes, r.Truncated, r.Redacted = len(ev.Body), ev.Truncated, ev.Redacted
		if ev.CallID != "" {
			if call, ok := calls[ev.CallID]; ok {
				r.callSource = call
				if r.Tool == "" {
					r.Tool = transcriptField(input[call].Tool, secrets)
				}
			}
		}
	}
	return r
}

func transcriptMetadataBytes(r transcriptRecord) int {
	r.Body = ""
	if r.Type == "tool_result" {
		// Reserve the largest dynamic skeleton before selection; shedding or
		// budget/binary omission must never push metadata over its ceiling.
		r.Omitted, r.Orphan, r.Truncated, r.Redacted = "budget", true, true, true
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(r)
	if r.Type == "tool_result" {
		return b.Len() + len(`,"body":""`)
	}
	return b.Len()
}
