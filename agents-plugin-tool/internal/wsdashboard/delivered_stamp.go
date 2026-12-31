package wsdashboard

import (
	"html"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// deliveredStamp describes a request in retained prose, never committed board
// state. It is confined to the conversation view and grants no authority.
type deliveredStamp struct {
	Kind, Topic, State string
}

var requestTextEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func parseDeliveredStamp(line string) (deliveredStamp, bool) {
	if !strings.HasPrefix(line, "[User ") {
		return deliveredStamp{}, false
	}
	// Decode once, then require the producer's exact encoding on the way out.
	decoded := html.UnescapeString(line)
	for _, form := range []struct{ prefix, suffix, state string }{
		{"[User activated rubber-stamp ON for whiteboard topic ", " — autonomously proceed with low-risk decisions until turned OFF]", "ON"},
		{"[User deactivated rubber-stamp OFF for whiteboard topic ", " — return to manual approval]", "OFF"},
		{"[User requested rubber-stamp ON for whiteboard topic ", "]", "ON"},
		{"[User requested rubber-stamp OFF for whiteboard topic ", "]", "OFF"},
		{"[User requested rubber-stamp OFF (return to manual approval) for whiteboard topic ", "]", "OFF"},
		{"[User requested rubber-stamp for whiteboard topic ", "]", ""},
	} {
		if !strings.HasPrefix(decoded, form.prefix) || !strings.HasSuffix(decoded, form.suffix) {
			continue
		}
		quoted := strings.TrimSuffix(strings.TrimPrefix(decoded, form.prefix), form.suffix)
		topic, err := strconv.Unquote(quoted)
		if err == nil && line == requestTextEscaper.Replace(form.prefix+strconv.Quote(topic)+form.suffix) {
			return deliveredStamp{wsinbox.ActionTopicRubberStamp, topic, form.state}, true
		}
	}
	const prefix = "[User requested staged action "
	if !strings.HasPrefix(decoded, prefix) || !strings.HasSuffix(decoded, "]") {
		return deliveredStamp{}, false
	}
	// Quoted kinds can themselves contain the separator. UnquoteChar consumes
	// one Go string literal without guessing its closing quote.
	rest := strings.TrimPrefix(decoded, prefix)
	if !strings.HasPrefix(rest, `"`) {
		return deliveredStamp{}, false
	}
	end := 1
	for end < len(rest) && rest[end] != '"' {
		_, _, tail, err := strconv.UnquoteChar(rest[end:], '"')
		if err != nil {
			return deliveredStamp{}, false
		}
		end = len(rest) - len(tail)
	}
	if end >= len(rest) {
		return deliveredStamp{}, false
	}
	kind, err := strconv.Unquote(rest[:end+1])
	if err != nil || kind == wsinbox.ActionTopicRubberStamp {
		return deliveredStamp{}, false
	}
	rest = rest[end+1:]
	state := ""
	var on *bool
	if strings.HasPrefix(rest, " ON") {
		value := true
		on, state, rest = &value, "ON", rest[3:]
	} else if strings.HasPrefix(rest, " OFF") {
		value := false
		on, state, rest = &value, "OFF", rest[4:]
	}
	const topicPrefix = " for whiteboard topic "
	if !strings.HasPrefix(rest, topicPrefix) {
		return deliveredStamp{}, false
	}
	topic, err := strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(rest, topicPrefix), "]"))
	action := wsinbox.StagedAction{Kind: kind, Topic: topic, On: on}
	if err != nil || action.RequestLine() != line {
		return deliveredStamp{}, false
	}
	return deliveredStamp{kind, topic, state}, true
}

// projectDeliveredStamps removes only complete producer lines in ordinary
// prose. Existing envelope parsers keep source, previews and command bodies
// opaque, including malformed candidates. No attachment file is opened here.
func projectDeliveredStamps(text string) (string, []deliveredStamp) {
	if !strings.Contains(text, "[User ") {
		return text, nil
	}
	// Leading board/web blocks precede the staged request in real deliveries.
	// Preserve their exact bytes, including separators, outside the line scan.
	rest := text
	if _, tail, ok := wsinbox.ParseAnswerBlock(rest); ok {
		rest = tail
	}
	_, rest = wsinbox.ParseMentions(rest)
	_, rest = wsinbox.ParseCloseRequests(rest)
	_, _, rest = wsinbox.ParseWebElements(rest)
	prefix := text[:len(text)-len(rest)]
	var body strings.Builder
	var stamps []deliveredStamp
	cursor := len(prefix)
	opaque := func(s string) { body.WriteString(s); cursor += len(s) }
	plain := func(s string) {
		for _, line := range strings.SplitAfter(s, "\n") {
			end := cursor + len(line)
			wholeLine := (cursor == 0 || text[cursor-1] == '\n') &&
				(end == len(text) || strings.HasSuffix(line, "\n") || text[end] == '\n')
			if stamp, ok := parseDeliveredStamp(strings.TrimSuffix(line, "\n")); ok && wholeLine {
				stamps = append(stamps, stamp)
			} else {
				body.WriteString(line)
			}
			cursor = end
		}
	}
	for _, attachment := range wsinbox.ParseTextBlocks(rest) {
		if attachment.TextRef != nil || attachment.TextFile != nil || attachment.BinFile != nil {
			opaque(attachment.Text)
			continue
		}
		// A failed length-framed attachment has no trustworthy body boundary.
		// Do not let a nested selection or command expose its remaining bytes.
		safeEnd := len(attachment.Text)
		for _, tag := range []string{"<textref", "<textfile", "<binfile"} {
			if i := strings.Index(attachment.Text, tag); i >= 0 && i < safeEnd {
				safeEnd = i
			}
		}
		for _, selection := range wsinbox.ParseSelections(attachment.Text[:safeEnd]) {
			if selection.Selection != nil {
				opaque(selection.Text)
				continue
			}
			// ParseSelections coalesces malformed spans with preceding prose.
			prose, _, _ := strings.Cut(selection.Text, "<wb:selection")
			for _, capture := range wsinbox.ParseCaptures(prose) {
				if capture.Capture != nil || capture.Opaque {
					opaque(capture.Text)
					continue
				}
				for _, command := range wsinbox.ParseUserCommands(capture.Text) {
					if command.Command != nil {
						opaque(command.Text)
						continue
					}
					// Failed attachment/command and other XML envelopes stay plain.
					// Scan only the preceding prose, leaving the uncertain tail opaque.
					cut := len(command.Text)
					for _, tag := range []string{"<textref", "<textfile", "<binfile", "<ws:", "<wb:"} {
						if i := strings.Index(command.Text, tag); i >= 0 && i < cut {
							cut = i
						}
					}
					plain(command.Text[:cut])
					opaque(command.Text[cut:])
				}
			}
			opaque(selection.Text[len(prose):])
		}
		opaque(attachment.Text[safeEnd:])
	}
	if len(stamps) == 0 {
		return text, nil
	}
	return prefix + body.String(), stamps
}
