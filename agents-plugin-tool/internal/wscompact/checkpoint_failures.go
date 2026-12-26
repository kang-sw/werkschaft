package wscompact

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// Select by original event/call identity before display bounding. Replayed
// duplicates keep their newest occurrence, just as transcript selection does.
func writeFailedTools(out *strings.Builder, input []ToolEvidence, live wsredact.LiveLookup, secrets []string) {
	calls := make(map[[sha256.Size]byte]string)
	seen := make(map[[sha256.Size]byte]bool)
	failures := make([]int, 0)
	for i := len(input) - 1; i >= 0; i-- {
		ev := input[i]
		if ev.Kind != ToolEvidenceCall && ev.Kind != ToolEvidenceResult || ev.ID != "" && seen[ev.eventKey()] {
			continue
		}
		if ev.ID != "" {
			seen[ev.eventKey()] = true
		}
		if ev.Kind == ToolEvidenceCall && ev.CallID != "" {
			if _, ok := calls[ev.callKey()]; !ok {
				calls[ev.callKey()] = ev.Tool
			}
		}
		if ev.Kind == ToolEvidenceResult && ev.Failed {
			failures = append(failures, i)
		}
	}
	if len(failures) == 0 {
		return
	}
	entries := make([]string, 0, FailedToolEntries)
	const open = "\n<failed-tools>\n## Failed tools\n"
	const close = "</failed-tools>\n"
	// Reserve the largest possible omission trailer before admitting entries.
	trailer := fmt.Sprintf("+%d older failed tools omitted\n", len(failures))
	left := FailedToolsBytes - len(open) - len(close) - len(trailer)
	for _, index := range failures {
		if len(entries) == FailedToolEntries || left == 0 {
			break
		}
		ev := input[index]
		body := live.Mask(ev.Body)
		if ev.Binary || transcriptBinary(body) {
			body = "[binary/media omitted]"
		}
		raw, cut := rawEvidenceText(body, FailedToolOutputBytes)
		raw, _ = evidenceCutEdges(raw, cut, secrets)
		body, _ = transcriptClean(raw, secrets)
		tool := ev.Tool
		if tool == "" && ev.CallID != "" {
			tool = calls[ev.callKey()]
		}
		attr := func(value string) string {
			return EscapeXMLAttr(BoundedText(Scrub(live.Mask(value), secrets...), 128))
		}
		wrapper := fmt.Sprintf("<failed-tool tool=\"%s\" call-id=\"%s\" status=\"failed\">\n%s\n</failed-tool>\n", attr(tool), attr(ev.CallID), "")
		available := min(FailedToolOutputBytes, left-len(wrapper))
		if available < len("…") {
			break
		}
		body = BoundedText(body, available)
		entry := fmt.Sprintf("<failed-tool tool=\"%s\" call-id=\"%s\" status=\"failed\">\n%s\n</failed-tool>\n", attr(tool), attr(ev.CallID), body)
		entries = append(entries, entry)
		left -= len(entry)
	}
	out.WriteString(open)
	for i := len(entries) - 1; i >= 0; i-- {
		out.WriteString(entries[i])
	}
	if omitted := len(failures) - len(entries); omitted > 0 {
		fmt.Fprintf(out, "+%d older failed tools omitted\n", omitted)
	}
	out.WriteString(close)
}
