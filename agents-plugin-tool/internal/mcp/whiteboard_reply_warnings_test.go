package mcp

import (
	"strings"
	"testing"
)

// whiteboardReplyWarningLines collects the whiteboard.update response
// lines carrying a wb:reply advisory. It pins the line shape
// ("warning: topic <stem> entry <ID>: wb:reply: ...") without asserting
// the reason prose that follows the label.
func whiteboardReplyWarningLines(text string) []string {
	var got []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "warning: ") && strings.Contains(line, ": wb:reply:") {
			got = append(got, line)
		}
	}
	return got
}

func whiteboardReplyWarningEntryID(t *testing.T, line string) string {
	t.Helper()
	const marker = " entry "
	i := strings.Index(line, marker)
	if i < 0 {
		t.Fatalf("warning line %q has no entry label", line)
	}
	id, _, _ := strings.Cut(line[i+len(marker):], ":")
	return id
}

func TestWhiteboardReplyWarningLineOnAcceptedStructuredReplies(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)

	// A short single-paragraph reply commits with no reply advisory.
	text := f.update(t, `<wb:topic name="a"><wb:reply>Short direct answer.</wb:reply></wb:topic>`)
	if got := whiteboardReplyWarningLines(text); len(got) != 0 {
		t.Fatalf("short reply warnings = %v\nresponse:\n%s", got, text)
	}

	// Two offending replies in one accepted update: exactly one warning
	// line per reply, each labelled with its own topic/entry ID. The
	// update itself succeeds (f.update fails the test on a tool error),
	// so the writes were accepted despite the advisories.
	longRun := strings.Repeat("word ", 120)
	commands := `<wb:topic name="a">` +
		"<wb:reply>" + longRun + "\n\n- one\n- two</wb:reply>" +
		"<wb:reply>First paragraph.\n\nSecond paragraph.</wb:reply>" +
		`</wb:topic>`
	text = f.update(t, commands)
	lines := whiteboardReplyWarningLines(text)
	if len(lines) != 2 {
		t.Fatalf("reply warning lines = %v, want 2\nresponse:\n%s", lines, text)
	}
	seen := map[string]bool{}
	for _, line := range lines {
		if !strings.HasPrefix(line, "warning: topic a entry e") {
			t.Fatalf("warning line = %q, want topic/entry label prefix", line)
		}
		id := whiteboardReplyWarningEntryID(t, line)
		if seen[id] {
			t.Fatalf("entry %s warned twice in one update: %v", id, lines)
		}
		seen[id] = true
	}

	// An unrelated log update does not re-warn the accepted replies.
	text = f.update(t, `<wb:topic name="a"><wb:log>status update</wb:log></wb:topic>`)
	if got := whiteboardReplyWarningLines(text); len(got) != 0 {
		t.Fatalf("unrelated update re-warned accepted replies: %v\nresponse:\n%s", got, text)
	}
}

func TestWhiteboardReplyWarningAbsentForLongInlineLog(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)

	// A long single-line log is accepted (inline Markdown only) and is
	// not a reply, so it emits no wb:reply advisory.
	line := "**status** " + strings.Repeat("a", 600)
	text := f.update(t, `<wb:topic name="a"><wb:log>`+line+`</wb:log></wb:topic>`)
	if got := whiteboardReplyWarningLines(text); len(got) != 0 {
		t.Fatalf("long log reply warnings = %v\nresponse:\n%s", got, text)
	}

	// A long single-paragraph reply in the same topic does warn once.
	reply := strings.Repeat("a", 451)
	text = f.update(t, `<wb:topic name="a"><wb:reply>`+reply+`</wb:reply></wb:topic>`)
	lines := whiteboardReplyWarningLines(text)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "warning: topic a entry e") {
		t.Fatalf("long reply warning lines = %v, want one labelled line\nresponse:\n%s", lines, text)
	}
}
