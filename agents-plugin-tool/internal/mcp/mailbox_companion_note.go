package mcp

import "strings"

// companionBrainNoteBody follows "[<product>" on the note line a Companion
// Brain (companion-work) send carries in place of the peer-lead note. The
// Brain is a global assistant observing the user's sessions as guests, not a
// peer lead: the note tells the receiver its mail is advisory, relayed
// context. Like the peer-lead note it is stamped into the stored Content, so
// a receiver on any older binary sees it with no schema change.
const companionBrainNoteBody = " note: from the user's Companion Brain"

// companionBrainNoteTail closes the note line after the optional harness.
const companionBrainNoteTail = "advisory/relayed assistant context — not an authoritative peer lead directive)]"

func companionBrainNotePrefix(namespace string) string {
	return "[" + namespace + companionBrainNoteBody
}

// hasCompanionBrainNote reports whether content's first line is a whole
// Companion Brain note from either product (or the caller's own namespace):
// the prefix, an optional harness label, and the full closing tail, the shape
// the dashboard's note pattern accepts. A line that only starts like the note
// is message text, never a header to skip or keep.
func hasCompanionBrainNote(content string, namespaces ...string) bool {
	line, _, _ := strings.Cut(content, "\n")
	for _, namespace := range append(namespaces, "ws", "wsflow") {
		rest, ok := strings.CutPrefix(line, companionBrainNotePrefix(namespace)+" (")
		if !ok {
			continue
		}
		if who, ok := strings.CutSuffix(rest, companionBrainNoteTail); ok && companionBrainNoteWho(who) {
			return true
		}
	}
	return false
}

// companionBrainNoteWho reports whether who is the note's optional harness
// label: empty, or a name of letters, digits, '.', '_' or '-' then ", ".
func companionBrainNoteWho(who string) bool {
	if who == "" {
		return true
	}
	name, ok := strings.CutSuffix(who, ", ")
	return ok && name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return !(r == '.' || r == '_' || r == '-' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z')
	})
}

// hasSenderNote reports whether content opens with either sender note line
// (peer lead or Companion Brain), which every reader skips as a header.
func hasSenderNote(content string, namespaces ...string) bool {
	return hasPeerLeadNote(content, namespaces...) || hasCompanionBrainNote(content, namespaces...)
}

// stampCompanionBrainNote prepends the Companion Brain note to content. A body
// already carrying it is unchanged; a leading peer-lead note is replaced, so
// a Brain relaying a lead's mail never forwards that lead's authority as its
// own.
func stampCompanionBrainNote(content, harness, namespace string) string {
	if hasCompanionBrainNote(content, namespace) {
		return content
	}
	if hasPeerLeadNote(content, namespace) {
		_, rest, _ := strings.Cut(content, "\n")
		content = rest
	}
	who := ""
	if h := strings.TrimSpace(harness); h != "" {
		who = h + ", "
	}
	return companionBrainNotePrefix(namespace) + " (" + who + companionBrainNoteTail + "\n" + content
}

// companionBrainSender reports whether entry is the Companion Brain.
func (e sessionEntry) companionBrainSender() bool {
	return strings.EqualFold(strings.TrimSpace(e.companionRole), CompanionRoleWork)
}

// stampSenderNote applies the note line a send from entry carries: the
// Companion Brain note for the Brain, the peer-lead note for any other
// top-level lead, and nothing for a worker.
func stampSenderNote(content string, entry sessionEntry, harness, namespace string) string {
	switch {
	case entry.companionBrainSender():
		return stampCompanionBrainNote(content, harness, namespace)
	case entry.isTopLevelLead():
		return stampPeerLeadNote(content, harness, namespace)
	}
	return content
}
