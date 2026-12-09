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
	// Admission can revisit a paired call or a rejected candidate. Prepare each
	// metadata record once, especially for adversarial large display fields.
	metadata := make(map[int]transcriptRecord)
	fields := make(map[string]string)
	getMetadata := func(index int) transcriptRecord {
		if r, ok := metadata[index]; ok {
			return r
		}
		r := transcriptToolMetadata(input, index, calls, secrets, fields)
		metadata[index] = r
		return r
	}
	bodies := make(map[int]transcriptRecord)
	getBody := func(index int) transcriptRecord {
		if r, ok := bodies[index]; ok {
			return r
		}
		ev := input[index]
		r := transcriptResultBody(ev, transcriptRecord{Truncated: ev.Truncated, Redacted: ev.Redacted}, secrets)
		bodies[index] = r
		return r
	}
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
			r := getMetadata(index)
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
		if !valid[i] || input[i].Kind != ToolEvidenceResult || !(input[i].Failed || input[i].Status == "failed") {
			continue
		}
		r := getBody(i)
		n := encodedTextBytes(r.Body)
		if reserved+n <= ToolFailureReserveBytes && admit(i) {
			reserved += n
		}
	}
	for i := len(input) - 1; i >= 0; i-- {
		admit(i)
	}
	// Exact original identities alone correlate an inner audit result with its
	// selected outer do result. ParentTool/name/text similarity proves nothing.
	outer := make(map[[sha256.Size]byte]int)
	for i, r := range out {
		if r.Type != "tool_result" || !transcriptDoTool(r.Tool) {
			continue
		}
		ev := input[r.source]
		if ev.ID != "" {
			outer[ev.eventKey()] = i
		}
		if ev.CallID != "" {
			outer[ev.callKey()] = i
			if call, ok := calls[ev.callKey()]; ok && selected[call] && input[call].ID != "" {
				outer[input[call].eventKey()] = i
			}
		}
	}
	// Body selection is source-newest first, independent of group admission.
	// The ladder later sheds selected failed bodies in chronological order.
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
		parent := ev
		if parent.ParentID == "" && r.callSource >= 0 {
			parent = input[r.callSource]
		}
		r.parentSource = -1
		if index, ok := outer[parent.parentKey()]; parent.ParentID != "" && ok {
			r.parentSource = out[index].source
		}
		body := getBody(r.source)
		r.Body, r.Omitted = body.Body, body.Omitted
		r.Truncated, r.Redacted = r.Truncated || body.Truncated, r.Redacted || body.Redacted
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
		if r.Status == "failed" && n > 0 && used+n <= ToolBodyBudgetBytes {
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

func transcriptToolMetadata(input []ToolEvidence, index int, calls map[[sha256.Size]byte]int, secrets []string, fields map[string]string) transcriptRecord {
	ev := input[index]
	field := func(ev ToolEvidence, value string) string {
		if ev.prepared {
			return value
		}
		if clean, ok := fields[value]; ok {
			return clean
		}
		clean := ev.displayField(value, secrets)
		fields[value] = clean
		return clean
	}
	r := transcriptRecord{
		Type: string(ev.Kind), ID: field(ev, ev.ID), Seq: ev.Seq,
		At: transcriptStamp(ev.At), CallID: field(ev, ev.CallID),
		Tool: field(ev, ev.Tool), when: ev.At, order: ev.Seq,
		source: index, callSource: -1,
	}
	if ev.CallID != "" {
		r.callIdentity = ev.callKey()
	}
	if ev.Kind == ToolEvidenceCall {
		r.ParentID, r.ParentTool = field(ev, ev.ParentID), field(ev, ev.ParentTool)
		clean := ev.Body
		if !ev.prepared {
			clean = prepareTool(DialogItem{ToolName: ev.Tool, ToolArgs: clean}).ToolArgs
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
		if ev.Failed || ev.Status == "failed" {
			r.Status = "failed"
		}
		r.BodyBytes, r.Truncated, r.Redacted = len(ev.Body), ev.Truncated, ev.Redacted
		if ev.prepared || ev.rawBounded {
			r.BodyBytes = ev.bodyBytes
		}
		if ev.CallID != "" {
			if call, ok := calls[ev.callKey()]; ok {
				r.callSource = call
				if r.Tool == "" {
					r.Tool = field(input[call], input[call].Tool)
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
		r.Omitted, r.Orphan, r.Truncated, r.Redacted = "passing", true, true, true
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
	if !ev.Failed && ev.Status != "failed" {
		r.Omitted = "passing"
		return r
	}
	if ev.prepared {
		r.Body = ev.Body
		return r
	}
	raw, cut := rawEvidenceText(ev.Body, ToolBodyPerOutputBytes)
	if ev.rawBounded {
		raw, cut = ev.Body, ev.bodyCut
	}
	raw, edgeRedacted := evidenceCutEdges(raw, cut, secrets)
	clean, redacted := transcriptClean(raw, secrets)
	body, truncated := boundEncodedText(clean, ToolBodyPerOutputBytes)
	r.Body, r.Truncated, r.Redacted = body, r.Truncated || truncated || cut > 0, r.Redacted || redacted || edgeRedacted
	return r
}

func transcriptDoTool(name string) bool {
	switch toolToken(name) {
	case "do", "wsdo", "wsflowdo", "mcpwsdo", "mcpwsflowdo":
		return true
	}
	return false
}
