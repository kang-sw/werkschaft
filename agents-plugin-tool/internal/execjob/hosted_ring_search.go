package execjob

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/regexcache"
	"github.com/kang-sw/devenv/internal/textreader"
)

// scanPlan retains metadata only. Payloads are captured one chunk at a time;
// in particular no cold payload escapes visit into this plan or the RAM LRU.
type scanPlan struct {
	j            *JobOutput
	s            Stream
	runs         []outputRun
	written      int64
	chunks       []scanChunk
	preview      []byte
	previewStart int64
}

type scanChunk struct {
	windowChunk
	first, end           int64
	lineStart, lineCount int64
}

func (j *JobOutput) scanPlan(s Stream) scanPlan {
	j.hydrateRead()
	r := j.rings
	r.mu.Lock()
	defer r.mu.Unlock()
	p := scanPlan{j: j, s: s, written: j.written[s], runs: j.runsLocked(s, false, nil)}
	j.eachChunkLocked(func(c *outChunk) {
		p.chunks = append(p.chunks, scanChunk{
			windowChunk: windowChunk{c: c, key: c.meta.ChunkKey, gen: c.putGeneration},
			first:       c.meta.First[s],
			end:         c.meta.End[s],
			lineStart:   c.meta.LineStart[s],
			lineCount:   c.meta.LineCount[s],
		})
	})
	p.preview = j.preview[s]
	p.previewStart = j.previewEnd[s] - int64(len(p.preview))
	return p
}

// visit borrows resident bytes at captured lengths or owns exactly one decoded
// chunk until f returns. Neither resident nor cold scans touch recency.
func (p *scanPlan) visit(w scanChunk, from, to int64, f func(int64, []byte) bool) bool {
	if w.first >= to || w.end <= from {
		return true
	}
	r := p.j.rings
	r.mu.Lock()
	records := captureRecords(w.c.records, p.s, from, to)
	cold := len(records) == 0 && w.c.cold == coldCommitted && r.opts.Cold != nil
	r.mu.Unlock()
	if cold {
		loaded, ok, err := r.opts.Cold.LoadChunk(w.key)
		if err != nil || !ok {
			return true
		}
		r.mu.Lock()
		valid := !p.j.released && !w.c.detached && w.c.putGeneration == w.gen
		r.mu.Unlock()
		if !valid {
			return true
		}
		records = loaded.Records
	}
	for _, rec := range records {
		if p.s != StreamCombined && rec.Stream != p.s {
			continue
		}
		start := rec.SStart
		if p.s == StreamCombined {
			start = rec.CStart
		}
		a, b := max(from, start), min(to, start+int64(len(rec.Data)))
		if a < b && !f(a, rec.Data[a-start:b-start]) {
			return false
		}
	}
	return true
}

func (p *scanPlan) bytes(run outputRun, from int64, f func(int64, []byte) bool) {
	visitRange := func(a, b int64) bool {
		for _, w := range p.chunks {
			if !p.visit(w, a, b, f) {
				return false
			}
		}
		return true
	}
	from = max(from, run.start)
	a, b := max(from, p.previewStart), min(run.end, p.previewStart+int64(len(p.preview)))
	if a >= b {
		visitRange(from, run.end)
		return
	}
	if !visitRange(from, a) {
		return
	}
	if !f(a, p.preview[a-p.previewStart:b-p.previewStart]) {
		return
	}
	visitRange(b, run.end)
}

type scanLine struct {
	start, end, next int64
	number           int
	raw              []byte // borrowed until the callback returns
}

// lines joins records/chunks and carries UTF-8 through fragment boundaries.
// Scanning begins at from with 1-based line number. A cursor splits only its
// containing line; earlier complete lines remain available to Search for
// pre-cursor trailing context.
func (p *scanPlan) lines(run outputRun, from int64, number int, cursor int64, f func(scanLine) bool) {
	buf := make([]byte, 0, 4096)
	start, pos := from, from
	stopped := false
	emit := func(next int64) bool {
		ok := f(scanLine{start: start, end: start + int64(len(buf)), next: next, number: number, raw: buf})
		start = next
		buf = buf[:0]
		return ok
	}
	p.bytes(run, from, func(at int64, b []byte) bool {
		if at != pos { // A failed cold load is a hole, never a line join.
			buf = buf[:0]
			start = at
			pos = at
		}
		for len(b) > 0 {
			if pos == cursor && start < cursor {
				buf = buf[:0]
				start = cursor
			}
			n := len(b)
			if nl := bytes.IndexByte(b, '\n'); nl >= 0 {
				n = nl
			}
			n = min(n, searchLineFragment-len(buf))
			if cursor > pos {
				n = min(n, int(cursor-pos))
			}
			buf = append(buf, b[:n]...)
			b = b[n:]
			pos += int64(n)
			if len(b) > 0 && b[0] == '\n' {
				if !emit(pos + 1) {
					stopped = true
					return false
				}
				b = b[1:]
				pos++
				number++
			} else if len(buf) == searchLineFragment && len(b) > 0 {
				// Keep a split rune's bytes for the next fragment.
				cut := len(buf)
				for k := 1; k < utf8.UTFMax && k <= len(buf); k++ {
					if utf8.RuneStart(buf[len(buf)-k]) {
						if !utf8.FullRune(buf[len(buf)-k:]) {
							cut = len(buf) - k
						}
						break
					}
				}
				carry := append([]byte(nil), buf[cut:]...)
				buf = buf[:cut]
				if !emit(start + int64(cut)) {
					stopped = true
					return false
				}
				buf = append(buf, carry...)
			}
		}
		return true
	})
	if !stopped && len(buf) > 0 {
		emit(pos)
	}
}

func (p *scanPlan) chunksOverlap(from, to int64) bool {
	for _, w := range p.chunks {
		if w.first < to && w.end > from {
			return true
		}
	}
	return false
}

// searchScanStart selects the latest chunk start >= run.start whose chunks
// before cursorChunk hold at least contextLines+1 newlines, avoiding the
// preview range [previewStart, previewEnd) where preview bytes override chunks.
func (p *scanPlan) searchScanStart(run outputRun, cursor int64, contextLines int) (int64, int) {
	scanStart := run.start
	scanNumber := int(run.lines) + 1
	if cursor <= run.start {
		return scanStart, scanNumber
	}
	cursorChunk := -1
	for i, w := range p.chunks {
		if w.first <= cursor && cursor < w.end {
			cursorChunk = i
			break
		}
	}
	previewEnd := p.previewStart + int64(len(p.preview))
	hasPreview := len(p.preview) > 0
	if cursorChunk < 0 && hasPreview && cursor >= p.previewStart && cursor < previewEnd &&
		len(p.chunks) > 0 && cursor >= p.chunks[len(p.chunks)-1].end {
		cursorChunk = len(p.chunks)
	}
	if cursorChunk <= 0 {
		return scanStart, scanNumber
	}
	var lineSum int64
	for i := cursorChunk - 1; i >= 0; i-- {
		w := p.chunks[i]
		if w.first < run.start {
			break
		}
		lineSum += w.lineCount
		if lineSum < int64(contextLines)+1 {
			continue
		}
		if hasPreview && w.first >= p.previewStart && w.first < previewEnd {
			continue
		}
		scanStart = w.first
		scanNumber = int(w.lineStart) + 1
		if hasPreview && p.previewStart >= run.start && scanStart >= previewEnd && !p.chunksOverlap(p.previewStart, previewEnd) {
			// Restore+Append prepends a preview whose newlines were not counted
			// in subsequent chunks' LineStart metadata.
			scanNumber += bytes.Count(p.preview, newline)
		}
		return scanStart, scanNumber
	}
	return scanStart, scanNumber
}

type contextLine struct {
	line              SearchLine
	next              int64
	selected, invalid bool
	index             int
	display           []byte
}

// Search scans the retained bytes of s for matches of re and returns the
// matching lines with contextLines lines of context around each, merged into
// hunks. A negative fromByte starts at the earliest retained byte; any other
// value clamps forward to a retained run, and scanning stops at its end. The
// shown text stays within maxBytes (<= 0 means InlineBudget; above
// textreader.MaxReadLimit clamps to it): when a line does not fit, Truncated
// is set and NextFromByte marks where a follow-up search continues. Progress
// is guaranteed even on a single over-long matching line, which is shown
// truncated rather than blocking the cursor. Invalid UTF-8 decodes as
// U+FFFD (InvalidUTF8 reports it); the raw bytes stay untouched in the ring.
func (j *JobOutput) Search(s Stream, re *regexp.Regexp, fromByte int64, contextLines, maxBytes int) SearchResult {
	return j.SearchWithin(s, re, fromByte, contextLines, maxBytes, textreader.MaxReadLimit)
}

// SearchWithin is Search with ceiling (<= 0: textreader.MaxReadLimit) as the
// upper clamp of maxBytes instead of textreader.MaxReadLimit.
func (j *JobOutput) SearchWithin(s Stream, re *regexp.Regexp, fromByte int64, contextLines, maxBytes, ceiling int) SearchResult {
	if !s.valid() || re == nil {
		return SearchResult{}
	}
	if maxBytes <= 0 {
		maxBytes = InlineBudget
	}
	if ceiling <= 0 {
		ceiling = textreader.MaxReadLimit
	}
	maxBytes = min(maxBytes, ceiling)
	contextLines = min(max(contextLines, 0), SearchMaxContextLines)
	p := j.scanPlan(s)
	plan := selectRun(p.runs, p.written, fromByte, false)
	res := SearchResult{Start: plan.start, End: plan.run.end, Written: p.written, Evicted: plan.run.start, NextFromByte: plan.run.end, Below: plan.below}
	if plan.start >= plan.run.end {
		return res
	}
	var pending [SearchMaxContextLines + 1]contextLine
	head, count := 0, 0
	slots := contextLines + 1
	index, lastSelected, hunk, used, after := 0, -2, -1, 0, 0
	full := false
	emit := func(v contextLine) {
		if full || !v.selected {
			return
		}
		if v.index > lastSelected+1 {
			hunk++
		}
		sep := 0
		if hunk > 0 && v.index > lastSelected+1 {
			sep = 3
		}
		v.line.Text, _ = DecodeText(v.display)
		prefix := len(strconv.Itoa(v.line.Line)) + 2
		cost := prefix + len(v.line.Text) + 1 + sep
		v.line.Hunk = hunk
		res.InvalidUTF8 = res.InvalidUTF8 || v.invalid
		if used+cost <= maxBytes {
			res.Lines = append(res.Lines, v.line)
			used += cost
			if v.line.Match {
				res.MatchesShown++
			}
		} else {
			res.Truncated = true
			full = true
			res.NextFromByte = v.line.Start
			if used == 0 && maxBytes-prefix-1 > 0 {
				v.line.Text = runeSafeCut(v.line.Text, maxBytes-prefix-1)
				res.Lines = append(res.Lines, v.line)
				if v.line.Match {
					res.MatchesShown++
				}
				res.NextFromByte = v.next
			} else if res.NextFromByte <= res.Start {
				res.NextFromByte = v.next
			}
		}
		lastSelected = v.index
	}
	scanStart, scanNumber := p.searchScanStart(plan.run, plan.start, contextLines)
	// Earlier complete lines only restore trailing context at a line-start
	// cursor. A cursor inside a line discards its prefix in lines().
	priorNext := scanStart
	p.lines(plan.run, scanStart, scanNumber, plan.start, func(l scanLine) bool {
		match := re.Match(l.raw)
		if l.start < plan.start {
			priorNext = l.next
			if match {
				after = contextLines + 1
			}
			if after > 0 {
				after--
			}
			return true
		}
		if l.start == plan.start && priorNext != plan.start {
			after = 0
		}
		if match {
			res.MatchesTotal++
		}
		if full {
			return true
		} // total still covers the entire scanned range
		selected := after > 0 || match
		if match {
			after = contextLines + 1
			for i := 0; i < count; i++ {
				pending[(head+i)%slots].selected = true
			}
		}
		if after > 0 {
			after--
		}
		slot := &pending[(head+count)%slots]
		display := slot.display[:0]
		invalid := false
		if contextLines > 0 || selected {
			// Already cut display lines bound the context ring independently of raw
			// fragment size; raw offsets still cover the whole fragment.
			raw := l.raw
			if len(raw) > maxBytes {
				cut := maxBytes
				for cut > 0 && cut < len(raw) && !utf8.RuneStart(raw[cut]) {
					cut--
				}
				raw = raw[:cut]
			}
			display = append(display, raw...)
			invalid = !utf8.Valid(l.raw)
		}
		*slot = contextLine{line: SearchLine{Line: l.number, Match: match, Start: l.start, End: l.end}, next: l.next, selected: selected, invalid: invalid, index: index, display: display}
		count++
		index++
		if count > contextLines {
			emit(pending[head])
			head = (head + 1) % slots
			count--
		}
		return true
	})
	for i := 0; i < count; i++ {
		emit(pending[(head+i)%slots])
	}
	return res
}

func (j *JobOutput) Grep(s Stream, pattern string, before, after, maxMatches int, regex bool) (textreader.GrepResult, error) {
	var out textreader.GrepResult
	if !s.valid() {
		return out, fmt.Errorf("invalid stream %q", s.String())
	}
	if pattern == "" {
		return out, fmt.Errorf("pattern is required")
	}
	var re *regexp.Regexp
	if regex {
		var err error
		re, err = regexcache.Compile(pattern)
		if err != nil {
			return out, err
		}
	}
	if maxMatches <= 0 {
		maxMatches = textreader.DefaultMaxMatches
	}
	maxMatches = min(maxMatches, textreader.MaxMatchesLimit)
	before = min(max(before, 0), SearchMaxContextLines)
	after = min(max(after, 0), SearchMaxContextLines)
	p := j.scanPlan(s)
	for _, run := range p.runs {
		var history [SearchMaxContextLines][]byte
		historyHead, historyCount := 0, 0
		active := make([]int, 0, after)
		p.lines(run, run.start, int(run.lines)+1, run.start, func(l scanLine) bool {
			raw := bytes.TrimSuffix(l.raw, []byte{'\r'})
			display := raw
			if len(display) > textreader.MaxReadLimit {
				display = display[:textreader.MaxReadLimit]
			}
			for _, i := range active {
				out.Matches[i].After = append(out.Matches[i].After, string(display))
			}
			kept := active[:0]
			for _, i := range active {
				if len(out.Matches[i].After) < after {
					kept = append(kept, i)
				}
			}
			active = kept
			matched := false
			if !out.Truncated {
				if regex {
					matched = re.Match(raw)
				} else {
					matched = bytes.Contains(raw, []byte(pattern))
				}
			}
			if matched {
				m := textreader.GrepMatch{Line: l.number, Text: string(raw)}
				for k := 0; k < historyCount; k++ {
					m.Before = append(m.Before, string(history[(historyHead+k)%before]))
				}
				out.Matches = append(out.Matches, m)
				if after > 0 {
					active = append(active, len(out.Matches)-1)
				}
				if len(out.Matches) >= maxMatches {
					out.Truncated = true
				}
			}
			if before > 0 {
				slot := (historyHead + historyCount) % before
				if historyCount == before {
					slot = historyHead
					historyHead = (historyHead + 1) % before
				} else {
					historyCount++
				}
				history[slot] = append(history[slot][:0], display...)
			}
			return !out.Truncated || len(active) > 0
		})
		if out.Truncated {
			break
		}
	}
	return out, nil
}

// TailLines returns the requested suffix, capped at searchLineFragment bytes
// including the trailing newline. An over-long line keeps its newest fragment;
// a byte-cap cut skips an orphaned UTF-8 continuation prefix.
func (j *JobOutput) TailLines(s Stream, lines int) string {
	if !s.valid() {
		return ""
	}
	if lines <= 0 {
		lines = textreader.DefaultTailLines
	}
	lines = min(lines, textreader.MaxTailLines)
	p := j.scanPlan(s)
	plan := selectRun(p.runs, p.written, 0, true)
	// Seek backwards by chunk, stopping as soon as enough newline delimiters
	// are known. Only the requested suffix is accumulated for the return value.
	end := plan.run.end
	count := 0
	var suffix []byte
	byteCut := false
	consume := func(at int64, b []byte) bool {
		room := searchLineFragment - 1 - len(suffix)
		if len(b) > room {
			at += int64(len(b) - room)
			b = b[len(b)-room:]
			byteCut = true
		}
		for i := len(b) - 1; i >= 0; i-- {
			if b[i] == '\n' && at+int64(i) != end-1 {
				count++
				if count == lines {
					b = b[i+1:]
					break
				}
			}
		}
		joined := make([]byte, 0, len(b)+len(suffix))
		joined = append(joined, b...)
		joined = append(joined, suffix...)
		suffix = joined
		return count < lines && len(suffix) < searchLineFragment-1
	}
	visitRange := func(from, to int64) {
		for i := len(p.chunks) - 1; i >= 0 && count < lines && len(suffix) < searchLineFragment-1; i-- {
			var parts []readPart
			p.visit(p.chunks[i], from, to, func(at int64, b []byte) bool {
				parts = append(parts, readPart{start: at, data: b})
				return true
			})
			for k := len(parts) - 1; k >= 0 && count < lines && len(suffix) < searchLineFragment-1; k-- {
				consume(parts[k].start, parts[k].data)
			}
		}
	}
	a, b := max(plan.run.start, p.previewStart), min(end, p.previewStart+int64(len(p.preview)))
	if a < b {
		visitRange(b, end)
		if count < lines && len(suffix) < searchLineFragment-1 {
			consume(a, p.preview[a-p.previewStart:b-p.previewStart])
		}
		visitRange(plan.run.start, a)
	} else {
		visitRange(plan.run.start, end)
	}
	if byteCut || len(suffix) == searchLineFragment-1 {
		skip := 0
		for skip < len(suffix) && skip < utf8.UTFMax-1 && !utf8.RuneStart(suffix[skip]) {
			skip++
		}
		suffix = suffix[skip:]
	}
	return textreader.TailText(suffix, lines)
}
