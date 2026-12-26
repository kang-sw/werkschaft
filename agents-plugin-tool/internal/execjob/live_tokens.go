package execjob

import (
	"bytes"
	"io"
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/textreader"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// live_tokens.go masks the daemon's live credentials in the commands and the
// output a reader gets. A command is masked whole, before anything cuts it;
// the stored row and the launch keep the raw one.
//
// For output, The rings and the stores keep the raw bytes, and a mask is as long as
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
	var streams [streamCount][]byte
	if len(spans) > 1 {
		for _, s := range []Stream{StreamStdout, StreamStderr} {
			streams[s] = joinStream(buf, spans, s)
			live.MaskOutput(streams[s], missingLeft, true)
		}
	}
	live.MaskOutput(buf, missingLeft, true)
	for s, joined := range streams {
		if len(joined) > 0 {
			overlayMask(buf, spans, Stream(s), joined)
		}
	}
}

// joinStream copies what s wrote, and the unattributed bytes, out of buf.
func joinStream(buf []byte, spans []streamSpan, s Stream) []byte {
	out := make([]byte, 0, len(buf))
	at := 0
	for _, span := range spans {
		if span.stream == s || span.stream == StreamCombined {
			out = append(out, buf[at:span.end]...)
		}
		at = span.end
	}
	return out
}

// overlayMask copies the masks of joined, a masked joinStream result, to buf.
func overlayMask(buf []byte, spans []streamSpan, s Stream, joined []byte) {
	at := 0
	for _, span := range spans {
		if span.stream == s || span.stream == StreamCombined {
			dst := buf[at:span.end]
			src := joined[:len(dst)]
			joined = joined[len(dst):]
			if !bytes.Equal(dst, src) {
				for i, c := range src {
					if c == '*' {
						dst[i] = '*'
					}
				}
			}
		}
		at = span.end
	}
}

// maskParts masks buf, the private concatenation of parts, which are bytes of
// stream s in order. A gap between parts is an edge with nothing beyond it.
func maskParts(live wsredact.LiveLookup, buf []byte, s Stream, parts []readPart) {
	if !live.Enabled() {
		return
	}
	for len(parts) > 0 {
		var spans []streamSpan
		size, n := 0, 0
		for n < len(parts) && parts[n].start == parts[0].start+int64(size) {
			size += len(parts[n].data)
			if s == StreamCombined {
				spans = appendSpan(spans, size, parts[n].stream)
			}
			n++
		}
		maskLive(live, buf[:size], spans, parts[0].start > 0)
		buf, parts = buf[size:], parts[n:]
	}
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
	var parts []readPart
	lead, trail := 0, 0
	for _, part := range p.run.parts {
		a, b := max(lo, part.start), min(hi, part.start+int64(len(part.data)))
		if a >= b {
			continue
		}
		part.data = part.data[a-part.start : b-part.start]
		part.start = a
		buf = append(buf, part.data...)
		parts = append(parts, part)
		lead += int(max(0, min(b, from)-a))
		trail += int(max(0, b-max(a, to)))
	}
	maskParts(live, buf, s, parts)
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

// shownRow is row with its command masked for a view.
func (h *Hosted) shownRow(row HostedJobRow) HostedJobRow {
	live := h.opts.LiveTokens
	if !live.Enabled() {
		return row
	}
	row.Command = live.Mask(row.Command)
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
