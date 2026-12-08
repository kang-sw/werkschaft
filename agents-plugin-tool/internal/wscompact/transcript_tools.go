package wscompact

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
)

// Calls are indexed by the original identity before any display-field cap.
// Display truncation must never correlate two distinct adversarial CallIDs.
// Only admitted call identities are returned for replacing dialog previews.
func selectTranscriptTools(input []ToolEvidence, secrets []string, metaBudget int) ([]transcriptRecord, map[[sha256.Size]byte]int) {
	calls := make(map[[sha256.Size]byte]int)
	seen := make(map[[sha256.Size]byte]bool)
	valid := make([]bool, len(input))
	for i := len(input) - 1; i >= 0; i-- {
		ev := input[i]
		if ev.Kind != ToolEvidenceCall && ev.Kind != ToolEvidenceResult || ev.ID != "" && seen[ev.eventKey()] {
			continue
		}
		if ev.ID != "" {
			seen[ev.eventKey()] = true
		}
		valid[i] = true
		if ev.Kind == ToolEvidenceCall && ev.CallID != "" {
			if _, ok := calls[ev.callKey()]; !ok {
				calls[ev.callKey()] = i
			}
		}
	}
	selected := make(map[int]bool)
	out := make([]transcriptRecord, 0, min(len(input), ToolRecordCap))
	meta := 0
	admit := func(i int) bool {
		if !valid[i] || selected[i] || len(out) == ToolRecordCap {
			return false
		}
		group := []int{i}
		if input[i].Kind == ToolEvidenceResult && input[i].CallID != "" {
			if call, ok := calls[input[i].callKey()]; ok && !selected[call] {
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
			return false
		}
		out = append(out, candidates...)
		meta += cost
		for _, index := range group {
			selected[index] = true
		}
		return true
	}
	// Reserve admission as well as body bytes: newer successes must not spend
	// the record/metadata capacity needed by the bounded failure evidence.
	reserved := 0
	for i := len(input) - 1; i >= 0; i-- {
		if !valid[i] || input[i].Kind != ToolEvidenceResult || !input[i].Failed {
			continue
		}
		r := transcriptResultBody(input[i], transcriptRecord{}, secrets)
		n := encodedTextBytes(r.Body)
		if reserved+n <= ToolFailureReserveBytes && admit(i) {
			reserved += n
		}
	}
	for i := len(input) - 1; i >= 0; i-- {
		admit(i)
	}
	// Body selection is source-newest first, independent of group admission.
	// Reservation protects failures on admission and here; the ladder later sheds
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
		*r = transcriptResultBody(input[r.source], *r, secrets)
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
	admittedCalls := make(map[[sha256.Size]byte]int)
	for index := range selected {
		if ev := input[index]; ev.Kind == ToolEvidenceCall && ev.CallID != "" {
			admittedCalls[ev.callKey()] = index
		}
	}
	return out, admittedCalls
}

func transcriptToolMetadata(input []ToolEvidence, index int, calls map[[sha256.Size]byte]int, secrets []string) transcriptRecord {
	ev := input[index]
	r := transcriptRecord{
		Type: string(ev.Kind), ID: ev.displayField(ev.ID, secrets), Seq: ev.Seq,
		At: transcriptStamp(ev.At), CallID: ev.displayField(ev.CallID, secrets),
		Tool: ev.displayField(ev.Tool, secrets), when: ev.At, order: ev.Seq,
		source: index, callSource: -1,
	}
	if ev.CallID != "" {
		r.callIdentity = ev.callKey()
	}
	if ev.Kind == ToolEvidenceCall {
		r.ParentID, r.ParentTool = ev.displayField(ev.ParentID, secrets), ev.displayField(ev.ParentTool, secrets)
		clean := ev.Body
		if !ev.prepared {
			clean, _ = transcriptClean(clean, secrets)
		}
		if ev.Binary || !ev.prepared && transcriptBinary(clean) {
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
		if ev.prepared {
			r.BodyBytes = ev.bodyBytes
		}
		if ev.CallID != "" {
			if call, ok := calls[ev.callKey()]; ok {
				r.callSource = call
				if r.Tool == "" {
					r.Tool = input[call].displayField(input[call].Tool, secrets)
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

// Keep body preparation shared with the streaming collector. The original
// length and producer flags belong to the skeleton even when no body survives.
func transcriptResultBody(ev ToolEvidence, r transcriptRecord, secrets []string) transcriptRecord {
	if ev.Binary || !ev.prepared && transcriptBinary(ev.Body) {
		r.Omitted = "binary"
		return r
	}
	if ev.prepared {
		r.Body = ev.Body
		return r
	}
	clean, redacted := transcriptClean(ev.Body, secrets)
	body, truncated := boundEncodedText(clean, ToolBodyPerOutputBytes)
	r.Body, r.Truncated, r.Redacted = body, r.Truncated || truncated, r.Redacted || redacted
	return r
}
