package wsdashboard

import (
	"context"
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
// its body. The index applies the rewrite to each full stored entry before it
// slices an entry (byte_offset, max_bytes) or spends a window's byte budget,
// so a large tool batch, command, or mail never crowds out the prose around
// it, and offsets page the rewritten text. Only the read's copy is rewritten:
// the index and the ring are never touched.

// convProseParamValueMax bounds one tool argument value, in bytes.
const convProseParamValueMax = 256

// convReadIndexed reads one entry (aroundID "") or a window around aroundID
// from idx, prose-first per req's omissions.
func convReadIndexed(ctx context.Context, idx *wsconvidx.Store, sessionID, entryID, aroundID string, req ConvReadRequest) (ConvReadResponse, error) {
	transform, omitted := convProseTransform(req)
	opts := wsconvidx.ReadOptions{Transform: transform, MaxBytesCeiling: req.MaxBytesCeiling}
	if aroundID != "" {
		before := wsconvidx.DefaultWindowBefore
		if req.HasBefore {
			before = req.ContextBefore
		}
		after := wsconvidx.DefaultWindowAfter
		if req.HasAfter {
			after = req.ContextAfter
		}
		res, err := idx.ReadWindowTransformed(ctx, sessionID, aroundID, before, after, req.MaxBytes, opts)
		if err != nil {
			return ConvReadResponse{}, err
		}
		return ConvReadResponse{
			SessionID:     sessionID,
			Mode:          "window",
			TargetEntryID: res.TargetEntryID,
			Entries:       res.Entries,
			TotalBytes:    res.TotalBytes,
			WindowClipped: res.WindowClipped,
			OmittedBytes:  convProseOmitted(omitted, res.Entries...),
		}, nil
	}
	res, err := idx.ReadEntryTransformed(ctx, sessionID, entryID, req.ByteOffset, req.MaxBytes, opts)
	if err != nil {
		return ConvReadResponse{}, err
	}
	entry := res.Entry
	return ConvReadResponse{
		SessionID:    sessionID,
		Mode:         "entry",
		Entry:        &entry,
		ByteOffset:   res.ByteOffset,
		SliceBytes:   res.SliceBytes,
		NextOffset:   res.NextOffset,
		HasMore:      res.HasMore,
		OmittedBytes: convProseOmitted(omitted, entry),
	}, nil
}

// convProseTransform returns req's per-entry prose rewrite for the index read
// (nil when the read is verbatim) and the tally of content bytes it omitted,
// by entry id, which convProseOmitted sums over the entries returned.
func convProseTransform(req ConvReadRequest) (wsconvidx.EntryTransform, map[string]int) {
	if !req.OmitToolOutput && !req.OmitMailContent {
		return nil, nil
	}
	tally := map[string]int{}
	return func(e wsconvidx.EntryRecord) wsconvidx.EntryRecord {
		out, omitted := convProseEntry(e, req.OmitToolOutput, req.OmitMailContent)
		tally[e.EntryID] = omitted
		return out
	}, tally
}

// convProseOmitted sums the tallied omitted bytes of the entries a read
// returned; an entry the window budget dropped was never shown.
func convProseOmitted(tally map[string]int, entries ...wsconvidx.EntryRecord) int {
	total := 0
	for _, e := range entries {
		total += tally[e.EntryID]
	}
	return total
}

// convProseEntry renders one full stored entry prose-first and counts the
// content bytes it left out. A summarized command, wake, or mail counts every
// byte the entry held beyond what it keeps, including any the store had
// already cut (FullBytes), and its note names that same count.
func convProseEntry(e wsconvidx.EntryRecord, omitTools, omitMail bool) (wsconvidx.EntryRecord, int) {
	held := max(e.FullBytes, len(e.Text))
	switch e.Kind {
	case wslive.RingTools:
		if omitTools {
			out := e
			out.Text = convProseTools(e.Text)
			return out, max(len(e.Text)-len(out.Text), 0)
		}
	case wslive.RingCommand:
		if omitTools {
			return convProseHead(e, held, "command output", "include_tool_output")
		}
	case wslive.RingMail:
		if omitMail {
			out := e
			if out.Title == "" {
				out.Title = convMailFirstLine(e.Text)
			}
			out.Text = fmt.Sprintf("[mail body omitted: %d bytes; include_mail_content=true shows it]", held)
			return out, held
		}
	case wslive.RingWake:
		if omitMail {
			return convProseHead(e, held, "wake text", "include_mail_content")
		}
	}
	return e, 0
}

// convProseHead keeps e's first line and replaces the rest with a note of the
// bytes omitted (held minus the kept line) and the argument that shows them.
// An entry with nothing after its first line is kept whole.
func convProseHead(e wsconvidx.EntryRecord, held int, what, flag string) (wsconvidx.EntryRecord, int) {
	head, rest, found := strings.Cut(e.Text, "\n")
	if !found || strings.TrimSpace(rest) == "" {
		return e, 0
	}
	omitted := held - len(head)
	e.Text = head + fmt.Sprintf("\n[%s omitted: %d bytes; %s=true shows it]", what, omitted, flag)
	return e, omitted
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
		if i < 2 && convProseToolsSummaryLine(line) {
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

// convProseToolsSummaryLine reports whether line is a tool batch's header
// ("tools: 3 calls") or tally ("Read×2, Bash×1") line. A tally carries no
// "name: " separator, so a call line whose arguments hold a "×" is still cut.
func convProseToolsSummaryLine(line string) bool {
	return strings.HasPrefix(line, "tools: ") || (strings.Contains(line, "×") && !strings.Contains(line, ": "))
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
