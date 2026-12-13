package execjob

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/textreader"
)

// Stream names one output stream of a job.
type Stream int

const (
	StreamCombined Stream = iota // interleaved stdout+stderr in arrival order
	StreamStdout
	StreamStderr
)

const streamCount = 3

func (s Stream) String() string {
	switch s {
	case StreamCombined:
		return "combined"
	case StreamStdout:
		return "stdout"
	case StreamStderr:
		return "stderr"
	default:
		return fmt.Sprintf("Stream(%d)", int(s))
	}
}

func (s Stream) valid() bool { return s >= StreamCombined && s <= StreamStderr }

// ParseStream resolves a reader's stream argument. An empty name selects
// stdout, matching the legacy file-backed readers.
func ParseStream(name string) (Stream, string, error) {
	if strings.TrimSpace(name) == "" {
		name = "stdout"
	}
	switch name {
	case "stdout":
		return StreamStdout, name, nil
	case "stderr":
		return StreamStderr, name, nil
	case "combined":
		return StreamCombined, name, nil
	default:
		return StreamStdout, "", fmt.Errorf("invalid stream %q", name)
	}
}

// runeAlign returns how many bytes past buf[lead] the next rune boundary is.
// buf[:lead] holds retained bytes just before the cut; cut reports whether the
// stream had any bytes before buf[lead].
func runeAlign(buf []byte, lead int, cut bool) int {
	for k := 1; k <= lead; k++ {
		if utf8.RuneStart(buf[lead-k]) {
			if _, size := utf8.DecodeRune(buf[lead-k:]); size > k {
				return size - k
			}
			return 0
		}
	}
	if !cut || lead >= utf8.UTFMax-1 {
		return 0
	}
	// The sequence's lead byte is evicted: skip its orphaned continuation bytes.
	n := 0
	for lead+n < len(buf) && lead+n < utf8.UTFMax-1 && !utf8.RuneStart(buf[lead+n]) {
		n++
	}
	return n
}

// SearchMaxContextLines caps the context lines a retained-buffer search may
// surround each match with.
const SearchMaxContextLines = 20

// SearchLine is one retained line a Search shows. Line is its 1-based
// absolute line number (newlines evicted before the retained window still
// count, as Grep's do), Start and End its raw byte offsets in the stream
// (End excludes the line's newline), Hunk the ordinal of the run of shown
// lines it belongs to, and Match reports whether the line matched itself.
type SearchLine struct {
	Line  int
	Text  string
	Match bool
	Start int64
	End   int64
	Hunk  int
}

// SearchResult is one retained-buffer search. MatchesTotal counts every
// match in the scanned range; MatchesShown counts the shown ones (a match
// the byte budget cannot hold whole is shown truncated). Start and End bound
// the scanned range. When Truncated, NextFromByte is the raw offset of the
// first unshown line, so a follow-up search taking it as from_byte continues
// exactly where this one stopped; otherwise it is the retained run end.
type SearchResult struct {
	Below        bool
	Lines        []SearchLine
	MatchesShown int
	MatchesTotal int
	Truncated    bool
	NextFromByte int64
	Start        int64
	End          int64
	Written      int64
	Evicted      int64
	InvalidUTF8  bool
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
	if !s.valid() || re == nil {
		return SearchResult{}
	}
	if maxBytes <= 0 {
		maxBytes = InlineBudget
	} else if maxBytes > textreader.MaxReadLimit {
		maxBytes = textreader.MaxReadLimit
	}
	contextLines = min(max(contextLines, 0), SearchMaxContextLines)

	plan := j.plan(s, fromByte, false)
	written, evicted, evictedLines := plan.written, plan.run.start, plan.run.lines
	start := plan.start
	data := plan.run.copy(evicted, plan.run.end)
	res := SearchResult{Start: start, End: plan.run.end, Written: written, Evicted: evicted, NextFromByte: plan.run.end, Below: plan.below}
	scan := int(start - evicted)
	if scan >= len(data) {
		return res
	}
	// The first scanned line is the one holding byte start, even mid-line;
	// evicted newlines still count, so its number stays absolute.
	lineNum := int(evictedLines) + 1 + bytes.Count(data[:scan], newline)

	// Include nearby pre-cursor matches only to recover their trailing
	// context. They neither count as matches on this page nor get emitted.
	lookback, firstWin := scan, 0
	for firstWin > -contextLines && lookback > 0 && (scan == 0 || data[scan-1] == '\n') {
		end := lookback
		if data[end-1] == '\n' {
			end--
		}
		lookback = bytes.LastIndexByte(data[:end], '\n') + 1
		firstWin--
	}
	// Pass 1: record the window-line index of every match, in order.
	var matches []int
	priorMatches := 0
	for idx, win := lookback, firstWin; idx < len(data); win++ {
		nl := bytes.IndexByte(data[idx:], '\n')
		textEnd := len(data)
		if nl >= 0 {
			textEnd = idx + nl
		}
		if re.Match(data[idx:textEnd]) {
			matches = append(matches, win)
			if win < 0 {
				priorMatches++
			}
		}
		if nl < 0 {
			break
		}
		idx = textEnd + 1
	}
	res.MatchesTotal = len(matches) - priorMatches
	if len(matches) == 0 {
		return res
	}

	// Pass 2: merge each match with its context into hunks. Context reaches
	// no line before the scan start; hunks touching or adjacent to the
	// previous one merge, the rest keep their own ordinal.
	type hunkRange struct{ from, to int }
	var hunks []hunkRange
	for _, m := range matches {
		from, to := max(m-contextLines, 0), m+contextLines
		if n := len(hunks); n > 0 && from <= hunks[n-1].to+1 {
			hunks[n-1].to = max(hunks[n-1].to, to)
			continue
		}
		hunks = append(hunks, hunkRange{from, to})
	}

	// Pass 3: emit the hunk lines in order while they fit the byte budget.
	used, hp, mi := 0, 0, priorMatches
	for idx, win := scan, 0; idx < len(data); win++ {
		nl := bytes.IndexByte(data[idx:], '\n')
		textEnd := len(data)
		if nl >= 0 {
			textEnd = idx + nl
		}
		for hp < len(hunks) && win > hunks[hp].to {
			hp++
		}
		if hp < len(hunks) && win >= hunks[hp].from {
			match := mi < len(matches) && matches[mi] == win
			if match {
				mi++
			}
			rawStart, rawEnd := evicted+int64(idx), evicted+int64(textEnd)
			text, replaced := DecodeText(data[idx:textEnd])
			if replaced {
				res.InvalidUTF8 = true
			}
			prefix := len(strconv.Itoa(lineNum)) + 2 // ": " or "- "
			cost := prefix + len(text) + 1
			if hp > 0 && win == hunks[hp].from {
				cost += 3 // the "--" separator line before this hunk
			}
			if used+cost <= maxBytes {
				res.Lines = append(res.Lines, SearchLine{Line: lineNum, Text: text, Match: match, Start: rawStart, End: rawEnd, Hunk: hp})
				used += cost
				if match {
					res.MatchesShown++
				}
			} else {
				res.Truncated = true
				// Where a follow-up search continues past this line: one byte
				// beyond its newline delimiter (a preceding \r belongs to the
				// line text, so LF and CRLF alike), or the line's own end at
				// EOF. Landing on the delimiter itself would begin the next
				// page with a spurious empty line - a fabricated match for
				// empty regexes ("" and x*) and corrupted boundary context.
				lineEnd := rawEnd
				if nl >= 0 {
					lineEnd = min(evicted+int64(textEnd+1), plan.run.end)
				}
				if used == 0 && maxBytes-prefix-1 > 0 {
					// An over-long line with nothing shown yet:
					// show as much as fits on a rune boundary and step
					// past it, so pagination cannot stall on it.
					res.Lines = append(res.Lines, SearchLine{Line: lineNum, Text: runeSafeCut(text, maxBytes-prefix-1), Match: match, Start: rawStart, End: rawEnd, Hunk: hp})
					if match {
						res.MatchesShown++
					}
					res.NextFromByte = lineEnd
				} else {
					res.NextFromByte = rawStart
					if res.NextFromByte <= evicted+int64(scan) {
						// The first scanned line cannot move the cursor past
						// itself: step past its delimiter, never onto it.
						// lineEnd always lands beyond the scan start, so no
						// further fallback can be needed.
						res.NextFromByte = lineEnd
					}
				}
				return res
			}
		}
		if nl < 0 {
			break
		}
		idx = textEnd + 1
		lineNum++
	}
	return res
}

// runeSafeCut returns the longest prefix of s of at most budget bytes that
// ends on a rune boundary.
func runeSafeCut(s string, budget int) string {
	if budget <= 0 {
		return ""
	}
	if len(s) <= budget {
		return s
	}
	cut := budget
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// partsReader reads a sequence of byte slices as one stream.
type partsReader struct {
	parts [][]byte
}

func (p *partsReader) Read(b []byte) (int, error) {
	for len(p.parts) > 0 && len(p.parts[0]) == 0 {
		p.parts = p.parts[1:]
	}
	if len(p.parts) == 0 {
		return 0, io.EOF
	}
	n := copy(b, p.parts[0])
	p.parts[0] = p.parts[0][n:]
	return n, nil
}

// DecodeText validates UTF-8: it returns the text with each invalid byte
// replaced by U+FFFD and reports whether any replacement happened. Raw bytes
// stay untouched in the ring.
func DecodeText(b []byte) (text string, replaced bool) {
	if utf8.Valid(b) {
		return string(b), false
	}
	var sb strings.Builder
	sb.Grow(len(b) + 8)
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			sb.WriteRune(utf8.RuneError)
		} else {
			sb.Write(b[:size])
		}
		b = b[size:]
	}
	return sb.String(), true
}
