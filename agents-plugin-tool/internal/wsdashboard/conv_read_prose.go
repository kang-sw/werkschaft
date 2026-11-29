package wsdashboard

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wslive"
)

// conv.read's prose-first rendering. User and assistant prose stays
// verbatim; a tool batch keeps each call's tool name and arguments with every
// argument value cut to convProseParamValueMax bytes (the display ring never
// stores tool results); a command keeps its command line and drops its
// output; a mail keeps direction, peer, and title (or first line) and drops
// its body. It rewrites the already read entries in memory: the index and the
// ring are never touched.

// convProseParamValueMax bounds one tool argument value, in bytes.
const convProseParamValueMax = 256

// convProseRead applies req's omissions to res and counts the omitted bytes.
func convProseRead(res ConvReadResponse, req ConvReadRequest) ConvReadResponse {
	if !req.OmitToolOutput && !req.OmitMailContent {
		return res
	}
	if res.Entry != nil {
		e, omitted, summarized := convProseEntry(*res.Entry, req.OmitToolOutput, req.OmitMailContent)
		res.Entry = &e
		res.OmittedBytes += omitted
		if summarized {
			// A summary replaces the whole entry: nothing remains to page.
			res.ByteOffset, res.NextOffset, res.HasMore = 0, 0, false
			res.SliceBytes = len(e.Text)
		}
	}
	if len(res.Entries) > 0 {
		entries := make([]wsconvidx.EntryRecord, len(res.Entries))
		total := 0
		for i, e := range res.Entries {
			var omitted int
			entries[i], omitted, _ = convProseEntry(e, req.OmitToolOutput, req.OmitMailContent)
			res.OmittedBytes += omitted
			total += len(entries[i].Text)
		}
		res.Entries = entries
		res.TotalBytes = total
	}
	return res
}

// convProseEntry renders one entry prose-first and counts the content bytes
// it left out. summarized reports that the text was replaced by a summary
// (rather than trimmed in place).
func convProseEntry(e wsconvidx.EntryRecord, omitTools, omitMail bool) (out wsconvidx.EntryRecord, omitted int, summarized bool) {
	out = e
	switch e.Kind {
	case wslive.RingTools:
		if omitTools {
			out.Text = convProseTools(e.Text)
			omitted = max(len(e.Text)-len(out.Text), 0)
		}
	case wslive.RingCommand:
		if omitTools {
			out.Text, omitted = convProseHead(e.Text, "command output", "include_tool_output")
			summarized = true
		}
	case wslive.RingMail:
		if omitMail {
			if out.Title == "" {
				out.Title = convMailFirstLine(e.Text)
			}
			out.Text, omitted = fmt.Sprintf("[mail body omitted: %d bytes; include_mail_content=true shows it]", max(e.FullBytes, len(e.Text))), len(e.Text)
			summarized = true
		}
	case wslive.RingWake:
		if omitMail {
			out.Text, omitted = convProseHead(e.Text, "wake text", "include_mail_content")
			summarized = true
		}
	}
	if summarized && e.FullBytes > len(e.Text) {
		// The stored slice may already be cut; count what the entry held.
		omitted += e.FullBytes - len(e.Text)
	}
	return out, omitted, summarized
}

// convProseHead keeps text's first line and notes the omitted rest and the
// argument that shows it; omitted is the rest's length.
func convProseHead(text, what, flag string) (string, int) {
	head, rest, found := strings.Cut(text, "\n")
	if !found || strings.TrimSpace(rest) == "" {
		return text, 0
	}
	return head + fmt.Sprintf("\n[%s omitted: %d bytes; %s=true shows it]", what, len(rest), flag), len(rest)
}

// convMailFirstLine is a mail body's first line, skipping leading ws note
// and group marker lines.
func convMailFirstLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || (strings.HasPrefix(line, "[") && strings.Contains(line, " note: ")) || strings.HasPrefix(line, "[ws group mail") || strings.HasPrefix(line, "[wsflow group mail") {
			continue
		}
		return convTruncBytes(line, 200)
	}
	return ""
}

// convProseTools cuts every argument value of a tool batch's "name: args"
// lines. The header and tally lines carry no arguments and stay.
func convProseTools(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if i < 2 && (strings.HasPrefix(line, "tools: ") || strings.Contains(line, "×")) {
			continue
		}
		name, args, found := strings.Cut(line, ": ")
		if !found {
			lines[i] = convTruncBytes(line, convProseParamValueMax)
			continue
		}
		lines[i] = name + ": " + convProseArgs(args)
	}
	return strings.Join(lines, "\n")
}

// convProseArgs cuts each value of a "k: v, k2: v2" argument preview; a
// preview without that shape is cut as one value.
func convProseArgs(args string) string {
	starts := convArgStarts(args)
	if len(starts) == 0 {
		return convTruncBytes(args, convProseParamValueMax)
	}
	var b strings.Builder
	for i, at := range starts {
		end := len(args)
		if i+1 < len(starts) {
			end = starts[i+1] - len(", ")
		}
		param := args[at:end]
		key, value, _ := strings.Cut(param, ": ")
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(key + ": " + convTruncBytes(value, convProseParamValueMax))
	}
	return b.String()
}

// convArgStarts returns the offsets where each "key: " parameter begins: the
// preview's start and every ", key: " boundary. nil when the preview does not
// open with a key.
func convArgStarts(s string) []int {
	if convKeyLen(s) == 0 {
		return nil
	}
	starts := []int{0}
	for i := 0; i+2 < len(s); i++ {
		if s[i] == ',' && s[i+1] == ' ' && convKeyLen(s[i+2:]) > 0 {
			starts = append(starts, i+2)
		}
	}
	return starts
}

// convKeyLen is the length of the "key: " prefix s opens with (an argument
// name of letters, digits, '_', '-', or '.' starting with a letter or '_'),
// 0 when it has none.
func convKeyLen(s string) int {
	for i := 0; i < len(s) && i < 64; i++ {
		c := s[i]
		switch {
		case c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		case i > 0 && ((c >= '0' && c <= '9') || c == '-' || c == '.'):
		case i > 0 && c == ':' && i+1 < len(s) && s[i+1] == ' ':
			return i + 2
		default:
			return 0
		}
	}
	return 0
}

// convTruncBytes cuts s to at most n bytes on a rune boundary, the ellipsis
// marking a cut included.
func convTruncBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const mark = "…"
	cut := max(n-len(mark), 0)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + mark
}
