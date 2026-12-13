package execjob

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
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
