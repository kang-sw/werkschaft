package wscompact

import "strings"

// This is context for conservative cut-edge handling, not a maximum secret
// length: credential regexes and explicit session secrets can be unbounded.
// Twice the final output allowance leaves room to discard an incomplete line
// or token before final encoded head/tail selection.
const EvidenceCutMargin = 16 << 10

// Clone bounded fragments so a candidate never pins the source backing array.
// cut is the internal head boundary; zero means the complete input was copied.
func rawEvidenceText(s string, window int) (text string, cut int) {
	side := window + EvidenceCutMargin
	if len(s) <= 2*side {
		return strings.Clone(s), 0
	}
	return s[:side] + transcriptTruncation + s[len(s)-side:], side
}

func rawEvidence(ev ToolEvidence) ToolEvidence {
	if ev.prepared || ev.rawBounded {
		return ev
	}
	ev.callIdentity, ev.eventIdentity = ev.callKey(), ev.eventKey()
	ev.parentIdentity = ev.parentKey()
	ev.Failed = ev.Failed || ev.Status == "failed"
	ev.bodyBytes = len(ev.Body)
	window := ToolBodyPerOutputBytes
	if ev.Kind == ToolEvidenceCall {
		window = 512
		// Body-heavy call families must condense before raw windowing can make
		// their JSON incomplete. Other calls keep raw fragments until Set.
		name := toolToken(ev.Tool)
		if strings.HasSuffix(name, "mailboxsend") || strings.HasSuffix(name, "whiteboardupdate") {
			ev.Body = prepareTool(DialogItem{ToolName: ev.Tool, ToolArgs: ev.Body}).ToolArgs
		}
	}
	if ev.Binary || transcriptBinary(ev.Body) {
		ev.Body, ev.Binary = "", true
	} else if ev.Kind == ToolEvidenceResult && !ev.Failed {
		ev.Body = "" // Passing results retain metadata only.
	} else {
		ev.Body, ev.bodyCut = rawEvidenceText(ev.Body, window)
		ev.Truncated = ev.Truncated || ev.bodyCut > 0
	}
	fields := []*string{&ev.ID, &ev.CallID, &ev.Tool, &ev.ParentID, &ev.ParentTool}
	for i, field := range fields {
		*field, ev.fieldCuts[i] = rawEvidenceText(*field, 128)
	}
	ev.Status = "" // Status is not consumed; Failed is the authoritative signal.
	ev.rawBounded = true
	return ev
}

// Whole inputs follow the original scrub path unchanged. Pre-cut inputs lose
// ambiguous boundary segments before scrubbing. Explicit secret overlaps are
// masked even when the secret is longer than either retained fragment.
func evidenceCutEdges(text string, cut int, secrets []string) (string, bool) {
	if cut == 0 {
		return text, false
	}
	head, tail := text[:cut], text[cut+len(transcriptTruncation):]
	head, tail = trimEvidenceEdge(head, true), trimEvidenceEdge(tail, false)
	headHasBegin := strings.Contains(head, "-----BEGIN")
	if begin := strings.LastIndex(head, "-----BEGIN"); begin >= 0 && strings.LastIndex(head, "-----END") < begin {
		head = head[:begin]
		if !strings.Contains(tail, "-----END") {
			tail = ""
		}
	}
	if end := strings.Index(tail, "-----END"); end >= 0 && !strings.Contains(tail[:end], "-----BEGIN") {
		if !headHasBegin {
			head = ""
		}
		after := end + len("-----END")
		if close := strings.Index(tail[after:], "-----"); close >= 0 {
			tail = tail[after+close+5:]
		} else {
			tail = ""
		}
	}
	redacted := false
	for _, secret := range secrets {
		if len(secret) < 8 {
			continue
		}
		if n := prefixSecretOverlap(head, secret); n > 0 {
			head = head[:len(head)-n] + "***"
			redacted = true
		}
		// Reverse only bounded fragments of the explicit secret, never its full
		// potentially large backing string. Overlap length remains a byte count.
		suffix := secret[max(0, len(secret)-len(tail)):]
		if n := prefixSecretOverlap(reverseEvidenceBytes(tail), reverseEvidenceBytes(suffix)); n > 0 {
			tail = "***" + tail[n:]
			redacted = true
		}
	}
	return head + transcriptTruncation + tail, redacted
}

func trimEvidenceEdge(s string, head bool) string {
	margin := min(len(s), EvidenceCutMargin)
	start, end := 0, margin
	if head {
		start, end = len(s)-margin, len(s)
	}
	fragment := s[start:end]
	index := -1
	if head {
		index = strings.LastIndexByte(fragment, '\n')
	} else {
		index = strings.IndexByte(fragment, '\n')
	}
	if index < 0 {
		delimiter := func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '"' || r == '\'' }
		if head {
			index = strings.LastIndexFunc(fragment, delimiter)
		} else {
			index = strings.IndexFunc(fragment, delimiter)
		}
	}
	if index < 0 {
		if head {
			return s[:start]
		}
		return s[end:]
	}
	if head {
		return s[:start+index+1]
	}
	return s[start+index+1:]
}

// Longest prefix of secret matching a suffix of fragment, in linear time.
// Complete secrets are left for Scrub; matching shorter overlaps may safely
// over-mask ambiguous repeated text on the explicitly degraded pre-cut path.
func prefixSecretOverlap(fragment, secret string) int {
	if len(fragment) == 0 || len(secret) == 0 {
		return 0
	}
	pattern := secret[:min(len(secret), len(fragment))]
	failure := make([]int, len(pattern))
	for i, j := 1, 0; i < len(pattern); i++ {
		for j > 0 && pattern[i] != pattern[j] {
			j = failure[j-1]
		}
		if pattern[i] == pattern[j] {
			j++
		}
		failure[i] = j
	}
	matched := 0
	for i := 0; i < len(fragment); i++ {
		for matched > 0 && (matched == len(pattern) || fragment[i] != pattern[matched]) {
			matched = failure[matched-1]
		}
		if fragment[i] == pattern[matched] {
			matched++
		}
	}
	return matched
}

func reverseEvidenceBytes(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}
