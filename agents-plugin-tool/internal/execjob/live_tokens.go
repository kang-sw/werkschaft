package execjob

import (
	"bytes"
	"io"
	"math"
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/textreader"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// live_tokens.go masks the daemon's live credentials in the commands and the
// output a reader gets. A command is masked whole, before anything cuts it;
// the stored row and the launch keep the raw one.
//
// For output, the rings and the stores keep the raw bytes, and a mask is as long as
// the value it hides, so offsets, lengths and line numbers never move.
//
// A value can straddle the edge of a read, so a reader masks its range
// together with liveContext bytes on each side and cuts afterwards. Where
// those bytes are gone (evicted, not loaded, not written yet), MaskOutput
// masks an edge fragment of 16 digits or more.

// liveContext is how far outside a range a value that reaches into it can
// extend.
const liveContext = wsredact.LiveTokenSize - 1

// streamSpan attributes the bytes from the previous span's end up to end.
// StreamCombined marks bytes whose stream is unknown (a stored preview).
type streamSpan struct {
	end    int
	stream Stream
}

func appendSpan(spans []streamSpan, end int, s Stream) []streamSpan {
	if n := len(spans); n > 0 && spans[n-1].stream == s {
		spans[n-1].end = end
		return spans
	}
	return append(spans, streamSpan{end: end, stream: s})
}

// maskLive masks buf, a private copy of adjacent output bytes. spans is their
// attribution in combined output: a value one stream wrote around the other's
// bytes is masked too. missingLeft is false only at the start of the output.
// The right edge always counts as missing, which changes nothing when buf ends
// in liveContext bytes the caller cuts off.
func maskLive(live wsredact.LiveLookup, buf []byte, spans []streamSpan, missingLeft bool) {
	if !live.Enabled() {
		return
	}
	// Every mask is found in the raw bytes, then written.
	var split []int
	if len(spans) > 1 {
		split = findSplit(live, buf, spans, StreamStdout, missingLeft, split)
		split = findSplit(live, buf, spans, StreamStderr, missingLeft, split)
	}
	live.MaskOutput(buf, missingLeft, true)
	for _, at := range split {
		buf[at] = '*'
	}
}

// holds reports whether the span's bytes count as s's: unattributed ones count
// as both streams'.
func (v streamSpan) holds(s Stream) bool { return v.stream == s || v.stream == StreamCombined }

// findSplit appends to found the offsets in buf of the values, and of the edge
// fragments, that only show once the other stream's bytes are left out of s's.
// Such a value has a digit on both sides of each run of bytes left out, and a
// fragment has one where s's bytes start or end inside buf, so two bytes per
// span rule out ordinary output. buf stays raw.
func findSplit(live wsredact.LiveLookup, buf []byte, spans []streamSpan, s Stream, missingLeft bool, found []int) []int {
	start, prev := 0, 0 // prev is where s's bytes before this span end; 0 for none.
	for i, span := range spans {
		if span.holds(s) {
			if start > prev && liveDigit(buf[start]) && (prev == 0 && missingLeft || prev > 0 && liveDigit(buf[prev-1])) {
				found = findAround(live, buf, spans, i, s, missingLeft, found)
			}
			prev = span.end
		}
		start = span.end
	}
	if prev > 0 && prev < len(buf) && liveDigit(buf[prev-1]) {
		found = findAround(live, buf, spans, len(spans), s, missingLeft, found)
	}
	return found
}

// findAround is findSplit for what touches the start of spans[i]. It looks at
// the liveContext bytes s wrote on each side, which hold any such value whole.
func findAround(live wsredact.LiveLookup, buf []byte, spans []streamSpan, i int, s Stream, missingLeft bool, found []int) []int {
	var at [2 * liveContext]int // the offsets in buf of the window's bytes
	lo, hi := liveContext, liveContext
	for k := i - 1; k >= 0 && lo > 0; k-- {
		if !spans[k].holds(s) {
			continue
		}
		start := 0
		if k > 0 {
			start = spans[k-1].end
		}
		for from := spans[k].end - 1; from >= start && lo > 0; from-- {
			lo--
			at[lo] = from
		}
	}
	for k := i; k < len(spans) && hi < len(at); k++ {
		if !spans[k].holds(s) {
			continue
		}
		start := 0
		if k > 0 {
			start = spans[k-1].end
		}
		for from := start; from < spans[k].end && hi < len(at); from++ {
			at[hi] = from
			hi++
		}
	}
	var window [len(at)]byte
	for k := lo; k < hi; k++ {
		window[k] = buf[at[k]]
	}
	// A side that filled up has no edge of s's bytes in the window.
	live.MaskOutput(window[lo:hi], missingLeft && lo > 0, hi < len(at))
	for k := lo; k < hi; k++ {
		if window[k] != buf[at[k]] {
			found = append(found, at[k])
		}
	}
	return found
}

// liveDigit reports whether c can be part of a live value.
func liveDigit(c byte) bool { return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' }

// maskParts masks buf, the private concatenation of parts, which are bytes of
// stream s in order. A gap between parts is an edge with nothing beyond it.
func maskParts(live wsredact.LiveLookup, buf []byte, s Stream, parts []readPart) {
	maskClipped(live, buf, s, parts, 0, math.MaxInt64)
}

// maskClipped is maskParts for the bytes of parts inside [lo, hi).
func maskClipped(live wsredact.LiveLookup, buf []byte, s Stream, parts []readPart, lo, hi int64) {
	if !live.Enabled() {
		return
	}
	var spans []streamSpan
	if s == StreamCombined {
		spans = make([]streamSpan, 0, len(parts))
	}
	var from int64 // where the adjacent bytes buf[:size] start in the stream
	size := 0
	for _, part := range parts {
		a, b := max(lo, part.start), min(hi, part.start+int64(len(part.data)))
		if a >= b {
			continue
		}
		if size > 0 && a != from+int64(size) {
			maskLive(live, buf[:size], spans, from > 0)
			buf, spans, size = buf[size:], spans[:0], 0
		}
		if size == 0 {
			from = a
		}
		size += int(b - a)
		if s == StreamCombined {
			spans = appendSpan(spans, size, part.stream)
		}
	}
	maskLive(live, buf[:size], spans, from > 0)
}

// liveMargin is the context a window read plans for.
func (r *OutputRings) liveMargin() int64 {
	if r.opts.LiveTokens.Enabled() {
		return liveContext
	}
	return 0
}

// maskStored masks a stored output tail, whose neighbors are not at hand.
func (r *OutputRings) maskStored(sl Slice) Slice {
	if r.opts.LiveTokens.Enabled() {
		sl.Data = bytes.Clone(sl.Data)
		r.opts.LiveTokens.MaskOutput(sl.Data, sl.Start > 0, true)
	}
	return sl
}

// copyMasked is p.run.copy with the live values masked, using the context p
// was planned with.
func (j *JobOutput) copyMasked(p readPlan, s Stream, from, to int64) []byte {
	live := j.rings.opts.LiveTokens
	if from >= to || !live.Enabled() {
		return p.run.copy(from, to)
	}
	lo, hi := from-liveContext, to+liveContext
	buf := make([]byte, 0, hi-lo)
	lead, trail := 0, 0
	for _, part := range p.run.parts {
		a, b := max(lo, part.start), min(hi, part.start+int64(len(part.data)))
		if a >= b {
			continue
		}
		buf = append(buf, part.data[a-part.start:b-part.start]...)
		lead += int(max(0, min(b, from)-a))
		trail += int(max(0, b-max(a, to)))
	}
	maskClipped(live, buf, s, p.run.parts, lo, hi)
	end := len(buf) - trail
	return buf[lead:end:end]
}

// lineCopy is a private copy of a scanned line's first size bytes, preceded by
// lead bytes of context and followed by the rest of buf as context.
type lineCopy struct {
	buf        []byte
	lead, size int
	cutLeft    bool
	spans      []streamSpan
}

// copyLine copies l's first size bytes to dst, with their context when live
// values are to be masked. Masking itself waits until the line is shown.
func (p *scanPlan) copyLine(dst *lineCopy, run outputRun, l scanLine, size int) {
	dst.buf, dst.spans = dst.buf[:0], dst.spans[:0]
	dst.lead, dst.size = 0, size
	if !p.live {
		dst.buf = append(dst.buf, l.raw[:size]...)
		return
	}
	dst.lead = len(l.before)
	dst.cutLeft = l.start > int64(dst.lead)
	raw := l.raw[:min(size+liveContext, len(l.raw))]
	dst.buf = append(append(dst.buf, l.before...), raw...)
	if missing := size + liveContext - len(raw); l.split && missing > 0 {
		dst.buf = append(dst.buf, p.peek(run, l.end, l.end+int64(missing))...)
	}
	if len(l.spans) < 2 {
		return
	}
	if dst.lead > 0 {
		dst.spans = append(dst.spans, streamSpan{end: dst.lead, stream: StreamCombined})
	}
	for _, span := range l.spans {
		dst.spans = appendSpan(dst.spans, dst.lead+min(span.end, len(raw)), span.stream)
		if span.end >= len(raw) {
			break
		}
	}
	if end := dst.spans[len(dst.spans)-1].end; end < len(dst.buf) {
		dst.spans = appendSpan(dst.spans, len(dst.buf), StreamCombined)
	}
}

// shown is the copied line's text with the live values masked. The masks go
// into c.buf, so a line shown twice is masked once.
func (p *scanPlan) shown(c *lineCopy) []byte {
	if p.live {
		maskLive(p.j.rings.opts.LiveTokens, c.buf, c.spans, c.cutLeft)
	}
	return c.buf[c.lead : c.lead+c.size]
}

// shownCommand is displayCommand with the live values masked.
func (h *Hosted) shownCommand(row HostedJobRow) string {
	return h.opts.LiveTokens.Mask(displayCommand(row))
}

// shownEnd is endText, which can quote the row's error, with the live values
// masked. Any cut of the text comes after it.
func (h *Hosted) shownEnd(row HostedJobRow) string {
	return h.opts.LiveTokens.Mask(endText(row))
}

// maskedError is an error whose text holds a live value: it shows text and
// keeps err's tree for errors.Is and errors.As.
type maskedError struct {
	text string
	err  error
}

func (e *maskedError) Error() string { return e.text }
func (e *maskedError) Unwrap() error { return e.err }

// shownError is err as a caller may read it: err itself unless its text holds
// a live value. A launch error can quote the program it failed to start.
func (h *Hosted) shownError(err error) error {
	if err == nil || !h.opts.LiveTokens.Enabled() {
		return err
	}
	text := err.Error()
	if masked := h.opts.LiveTokens.Mask(text); masked != text {
		return &maskedError{text: masked, err: err}
	}
	return err
}

// shownRow is row with its command and error masked for a view.
func (h *Hosted) shownRow(row HostedJobRow) HostedJobRow {
	live := h.opts.LiveTokens
	if !live.Enabled() {
		return row
	}
	row.Command = live.Mask(row.Command)
	row.Error = live.Mask(row.Error)
	if row.Argv != nil {
		argv := make([]string, len(row.Argv))
		for i, arg := range row.Argv {
			argv[i] = live.Mask(arg)
		}
		row.Argv = argv
	}
	return row
}

// maskText masks whole lines of a file-backed stream. The file may still be
// growing, so a value can be cut off at the end of the last line.
func (st Store) maskText(text string) string {
	if text == "" || !st.LiveTokens.Enabled() {
		return text
	}
	buf := []byte(text)
	st.LiveTokens.MaskOutput(bytes.TrimSuffix(buf, []byte("\n")), false, true)
	return string(buf)
}

// maskMatch masks a grep match, found in the raw lines.
func (st Store) maskMatch(m *textreader.GrepMatch) {
	if !st.LiveTokens.Enabled() {
		return
	}
	m.Text = st.maskText(m.Text)
	for _, lines := range [][]string{m.Before, m.After} {
		for i, line := range lines {
			lines[i] = st.maskText(line)
		}
	}
}

// maskRead is rr's text, read from path, masked together with the bytes
// around it.
func (st Store) maskRead(path string, rr textreader.ReadResult) string {
	if rr.Text == "" || !st.LiveTokens.Enabled() {
		return rr.Text
	}
	var before, after string
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		from := max(0, rr.Offset-liveContext)
		if b, ok := readSection(f, from, rr.Offset-from); ok {
			before = b
		}
		after, _ = readSection(f, rr.NextOffset, liveContext)
	}
	buf := []byte(before + rr.Text + after)
	st.LiveTokens.MaskOutput(buf, rr.Offset > int64(len(before)), true)
	return string(buf[len(before) : len(before)+len(rr.Text)])
}

// readSection reads up to n bytes at offset and reports whether it got all.
func readSection(f *os.File, offset, n int64) (string, bool) {
	var b strings.Builder
	got, _ := io.Copy(&b, io.NewSectionReader(f, offset, n))
	return b.String(), got == n
}

// peek copies the run's bytes in [from, to), or none when some are gone.
func (p *scanPlan) peek(run outputRun, from, to int64) []byte {
	from, to = max(from, run.start), min(to, run.end)
	if from >= to {
		return nil
	}
	out := make([]byte, 0, to-from)
	p.bytes(outputRun{start: from, end: to}, from, func(part readPart) bool {
		if part.start != from+int64(len(out)) {
			return false
		}
		out = append(out, part.data...)
		return true
	})
	if int64(len(out)) != to-from {
		return nil
	}
	return out
}

// trailing copies the last liveContext bytes of a followed by b.
func trailing(a, b []byte) []byte {
	b = b[max(0, len(b)-liveContext):]
	a = a[max(0, len(a)+len(b)-liveContext):]
	return append(append(make([]byte, 0, liveContext), a...), b...)
}
