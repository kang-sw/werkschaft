package wscompact

import (
	"regexp"
	"slices"
	"strings"
)

const checkpointCloseTag = "</compaction-checkpoint>"

var (
	// structuralDialogRE is protectedTagPattern("dialog") anchored at a line
	// start: a line-start <dialog> paired with a later line-start raw
	// </dialog>. Every framing payload escapes inner closes to &lt;/dialog&gt;,
	// so prose, hint, and summary mentions never match.
	structuralDialogRE = regexp.MustCompile(`(?ms)^` + protectedTagPattern(dialogTagName))
	// dialogOpenLineRE matches a whole (right-trimmed) dialog opening line.
	dialogOpenLineRE = regexp.MustCompile(`^<` + dialogTagName + `\b[^>]*>$`)
)

// HasStructuralDialog reports whether s carries a real rendered dialog block:
// a line-start <dialog> opening closed by a later line-start unescaped
// </dialog>. Headingless payloads and full "## Dialog" sections both match;
// inline or escaped mentions do not.
func HasStructuralDialog(s string) bool {
	return strings.Contains(s, "<"+dialogTagName) && structuralDialogRE.MatchString(s)
}

// StripCheckpointDialog removes the trailing rendered dialog section (the
// "## Dialog" heading, optional pointer line, and <dialog>...</dialog> block,
// or a headingless <dialog> block) from a compaction checkpoint, preserving
// everything before it and a closing </compaction-checkpoint>.
//
// The block must close on the last line-start </dialog>, followed only by
// whitespace up to </compaction-checkpoint> or end of string. Its opening must
// follow the last raw section-level framing close, meaning any close tag the
// dialog renderer does not itself emit inside a dialog, with only blank lines
// and the renderer's heading layout in between. A summary that quotes a
// line-start <dialog> therefore stays before the anchor, and a message body
// that carries one stays inside the stripped block. Any other shape returns
// out unchanged.
func StripCheckpointDialog(out string) string {
	tailAt := len(out)
	body := strings.TrimRight(out, " \t\r\n")
	if strings.HasSuffix(body, checkpointCloseTag) {
		tailAt = len(body) - len(checkpointCloseTag)
		body = strings.TrimRight(out[:tailAt], " \t\r\n")
	}
	if !strings.HasSuffix(body, dialogCloseTag) {
		return out
	}
	closeAt := len(body) - len(dialogCloseTag)
	if closeAt > 0 && body[closeAt-1] != '\n' {
		return out
	}
	start, ok := dialogSectionStart(out, lastSectionClose(out[:closeAt]), closeAt)
	if !ok {
		return out
	}
	head := strings.TrimRight(out[:start], " \t\r\n")
	if head != "" {
		head += "\n"
	}
	return head + out[tailAt:]
}

// lastSectionClose returns the end offset of the last raw framing close tag in
// s that the dialog renderer does not emit inside a dialog, or 0.
func lastSectionClose(s string) int {
	end := 0
	for _, m := range framingCloseTagRE.FindAllStringSubmatchIndex(s, -1) {
		if !slices.Contains(dialogEntryTagNames, strings.ToLower(s[m[2]:m[3]])) {
			end = m[1]
		}
	}
	return end
}

// dialogSectionStart walks the lines of out[from:limit] and returns where the
// renderDialog layout begins: blank lines, then either a "## Dialog" heading
// followed (after optional pointer lines) by a line-start <dialog> opening, or
// a bare line-start <dialog> opening.
func dialogSectionStart(out string, from, limit int) (int, bool) {
	heading := -1
	for pos := from; pos < limit; {
		next := strings.IndexByte(out[pos:limit], '\n')
		lineEnd := limit
		if next >= 0 {
			lineEnd = pos + next
		}
		line := strings.TrimRight(out[pos:lineEnd], " \t\r")
		lineStart := pos == 0 || out[pos-1] == '\n'
		switch {
		case heading >= 0:
			if lineStart && dialogOpenLineRE.MatchString(line) {
				return heading, true
			}
		case strings.TrimSpace(line) == "":
		case lineStart && line == dialogHeading:
			heading = pos
		case lineStart && dialogOpenLineRE.MatchString(line):
			return pos, true
		default:
			return 0, false
		}
		if next < 0 {
			break
		}
		pos = lineEnd + 1
	}
	return 0, false
}
