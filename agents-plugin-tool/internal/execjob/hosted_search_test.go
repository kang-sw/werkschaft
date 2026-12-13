package execjob

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func searchRing(t *testing.T, perJob int64, data string) *JobOutput {
	t.Helper()
	r := NewOutputRings(searchRingOptions(perJob))
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte(data))
	return j
}

// A match early in a 200 KiB retained buffer must be found: the scan covers
// the whole ring, not a trailing window.
func TestJobOutputSearchFindsEarlyMatchInLargeRetainedBuffer(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("needle early\n")
	buf.WriteString(strings.Repeat("filler line 0123456789\n", 7500))
	buf.WriteString("needle late\n")
	data := buf.String()
	if int64(len(data)) > 200*1024 {
		t.Fatalf("test data is %d bytes; the ring would evict", len(data))
	}
	j := searchRing(t, 200*1024, data)
	re := regexp.MustCompile("needle")
	res := j.Search(StreamCombined, re, -1, 0, 0)
	if res.MatchesTotal != 2 || res.Truncated {
		t.Fatalf("search = %+v, want 2 matches untruncated", res)
	}
	if len(res.Lines) != 2 || !res.Lines[0].Match || !res.Lines[1].Match {
		t.Fatalf("lines = %+v, want the two matches", res.Lines)
	}
	if res.Lines[0].Line != 1 || res.Lines[0].Text != "needle early" || res.Lines[0].Start != 0 || res.Lines[0].End != 12 {
		t.Fatalf("first line = %+v", res.Lines[0])
	}
	// Start/End span the line text, excluding its trailing newline.
	wantLate := int64(len(data) - len("needle late\n"))
	if res.Lines[1].Line != 7502 || res.Lines[1].Start != wantLate || res.Lines[1].End != int64(len(data))-1 {
		t.Fatalf("late line = %+v (want line 7502 at [%d, %d))", res.Lines[1], wantLate, len(data))
	}
	if res.NextFromByte != int64(len(data)) || res.End != int64(len(data)) {
		t.Fatalf("result offsets = %+v", res)
	}
}

func TestJobOutputSearchContextHunks(t *testing.T) {
	data := "l1\nl2\nneedle a\nl4\nl5\nl6\nneedle b\nl8\n"
	j := searchRing(t, 0, data)
	re := regexp.MustCompile("needle")

	// No context: only the matching lines, each its own hunk.
	res := j.Search(StreamCombined, re, -1, 0, 0)
	if res.MatchesTotal != 2 || res.MatchesShown != 2 || len(res.Lines) != 2 {
		t.Fatalf("no-context search = %+v", res)
	}
	if res.Lines[0].Line != 3 || res.Lines[0].Text != "needle a" || res.Lines[0].Hunk != 0 ||
		res.Lines[1].Line != 7 || res.Lines[1].Text != "needle b" || res.Lines[1].Hunk != 1 {
		t.Fatalf("no-context lines = %+v", res.Lines)
	}

	// Context 1 around matches one page apart: two hunks, gap between them.
	res = j.Search(StreamCombined, re, -1, 1, 0)
	want := []SearchLine{
		{Line: 2, Text: "l2", Hunk: 0},
		{Line: 3, Text: "needle a", Match: true, Hunk: 0},
		{Line: 4, Text: "l4", Hunk: 0},
		{Line: 6, Text: "l6", Hunk: 1},
		{Line: 7, Text: "needle b", Match: true, Hunk: 1},
		{Line: 8, Text: "l8", Hunk: 1},
	}
	if len(res.Lines) != len(want) {
		t.Fatalf("context lines = %+v, want %+v", res.Lines, want)
	}
	for i, w := range want {
		got := res.Lines[i]
		if got.Line != w.Line || got.Text != w.Text || got.Match != w.Match || got.Hunk != w.Hunk {
			t.Fatalf("line %d = %+v, want %+v", i, got, w)
		}
	}

	// Overlapping context ranges merge into one hunk.
	merge := searchRing(t, 0, "l1\nneedle a\nneedle b\nl4\n")
	res = merge.Search(StreamCombined, regexp.MustCompile("needle"), -1, 1, 0)
	if len(res.Lines) != 4 {
		t.Fatalf("merged lines = %+v", res.Lines)
	}
	for _, line := range res.Lines {
		if line.Hunk != 0 {
			t.Fatalf("merged hunk = %+v, want one hunk", res.Lines)
		}
	}
	if res.Lines[0].Line != 1 || res.Lines[3].Line != 4 {
		t.Fatalf("merged range = %+v", res.Lines)
	}
}

// Eviction trims the front; line numbers stay absolute and from_byte clamps
// to the earliest retained byte.
func TestJobOutputSearchEvictedClampAndLineNumbers(t *testing.T) {
	var buf bytes.Buffer
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&buf, "line%02d\n", i)
	}
	j := searchRing(t, 63, buf.String()) // 70 written, first 7 bytes (line01) evicted
	if got := j.Evicted(StreamCombined); got != 7 {
		t.Fatalf("evicted = %d, want 7", got)
	}
	re := regexp.MustCompile("line05")

	res := j.Search(StreamCombined, re, -1, 0, 0)
	if res.MatchesTotal != 1 || len(res.Lines) != 1 {
		t.Fatalf("search = %+v", res)
	}
	if res.Lines[0].Line != 5 || res.Lines[0].Text != "line05" {
		t.Fatalf("line = %+v, want absolute line 5", res.Lines[0])
	}
	if res.Evicted != 7 || res.Start != 7 {
		t.Fatalf("offsets = %+v, want the retained window from 7", res)
	}

	// A from_byte inside the evicted region clamps to the retained window.
	res = j.Search(StreamCombined, re, 3, 0, 0)
	if len(res.Lines) != 1 || res.Lines[0].Line != 5 || res.Start != 7 {
		t.Fatalf("clamped search = %+v lines %+v", res, res.Lines)
	}

	// A from_byte at a line start numbers that line absolutely.
	res = j.Search(StreamCombined, regexp.MustCompile("line03"), 14, 0, 0)
	if len(res.Lines) != 1 || res.Lines[0].Line != 3 || res.Lines[0].Text != "line03" {
		t.Fatalf("mid search = %+v lines %+v", res, res.Lines)
	}

	// At or past the end: nothing scanned.
	for _, from := range []int64{70, 71} {
		res = j.Search(StreamCombined, re, from, 0, 0)
		if res.MatchesTotal != 0 || len(res.Lines) != 0 || res.Truncated || res.NextFromByte != 70 {
			t.Fatalf("search from %d = %+v", from, res)
		}
	}
}

// A small budget pages through every match exactly once, with strictly
// forward progress on every page.
func TestJobOutputSearchTruncationPagination(t *testing.T) {
	var buf bytes.Buffer
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&buf, "filler %03d\n", i)
		fmt.Fprintf(&buf, "needle %03d aaaaaaaa\n", i)
	}
	j := searchRing(t, 0, buf.String())
	re := regexp.MustCompile("needle")

	from := int64(-1)
	seen := map[string]int{}
	shown := 0
	for page := 0; page < 200; page++ {
		res := j.Search(StreamCombined, re, from, 0, 100)
		for _, line := range res.Lines {
			if line.Match {
				seen[line.Text]++
				shown++
			}
		}
		if !res.Truncated {
			if res.NextFromByte != res.Written {
				t.Fatalf("final page NextFromByte = %d, want %d", res.NextFromByte, res.Written)
			}
			break
		}
		if res.NextFromByte <= from {
			t.Fatalf("page %d did not move forward: %d <= %d", page, res.NextFromByte, from)
		}
		from = res.NextFromByte
	}
	if shown != 50 {
		t.Fatalf("shown = %d, want 50", shown)
	}
	for i := 1; i <= 50; i++ {
		text := fmt.Sprintf("needle %03d aaaaaaaa", i)
		if seen[text] != 1 {
			t.Fatalf("match %q shown %d times", text, seen[text])
		}
	}
}

// A single over-long matching line is shown truncated on a rune boundary and
// steps the cursor past it, so pagination cannot stall.
func TestJobOutputSearchOverLongLineProgress(t *testing.T) {
	long := strings.Repeat("xé€", 500) // 3000 bytes, multi-byte runes
	data := "before\nneedle " + long + "\nafter\n"
	j := searchRing(t, 0, data)
	re := regexp.MustCompile("needle")

	res := j.Search(StreamCombined, re, -1, 0, 100)
	if !res.Truncated || res.MatchesTotal != 1 || res.MatchesShown != 1 || len(res.Lines) != 1 {
		t.Fatalf("search = %+v lines %+v", res, res.Lines)
	}
	line := res.Lines[0]
	if !line.Match || line.Line != 2 {
		t.Fatalf("line = %+v", line)
	}
	if !utf8.ValidString(line.Text) || len(line.Text) > 96 {
		t.Fatalf("truncated text is %d bytes, valid=%v; want a rune-safe prefix of at most 96", len(line.Text), utf8.ValidString(line.Text))
	}
	if !strings.HasPrefix("needle "+long, line.Text) {
		t.Fatalf("truncated text is not a prefix of the line")
	}
	// The cursor steps past the long line's newline delimiter, so the next
	// page starts on the following line instead of on the delimiter.
	lineEnd := int64(len("before\n") + len("needle "+long) + 1)
	if res.NextFromByte != lineEnd {
		t.Fatalf("NextFromByte = %d, want %d past the delimiter", res.NextFromByte, lineEnd)
	}

	// The follow-up search resumes on the line after the long one and finds
	// nothing more.
	res = j.Search(StreamCombined, re, res.NextFromByte, 0, 100)
	if res.MatchesTotal != 0 || res.Truncated || len(res.Lines) != 0 {
		t.Fatalf("follow-up = %+v", res)
	}
}

// An over-long matching line under an empty-matching pattern paginates without
// fabricating a spurious empty line at the page boundary: the cursor steps past
// the truncated line's newline, so the next page starts on the following line.
// Covers "" and x*, LF and CRLF, and both cursor paths (the truncated-match
// step under a roomy budget and the first-line stall guard under a tiny one).
func TestJobOutputSearchOverLongEmptyMatchPagination(t *testing.T) {
	for _, eol := range []struct{ name, nl string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		for _, pat := range []string{"", "x*"} {
			t.Run(eol.name+"/pattern "+pat, func(t *testing.T) {
				long := strings.Repeat("y", 5000)
				data := long + eol.nl + "middle" + eol.nl + "end" + eol.nl
				written := int64(len(data))
				// Raw start offsets of the three lines.
				starts := []int64{0, int64(len(long) + len(eol.nl)), int64(len(long) + 2*len(eol.nl) + len("middle"))}
				j := searchRing(t, 0, data)
				re := regexp.MustCompile(pat)

				for _, budget := range []int{100, 3} {
					from, pages := int64(-1), 0
					seen := map[int64]bool{}
					for ; pages < 50; pages++ {
						res := j.Search(StreamCombined, re, from, 0, budget)
						for _, line := range res.Lines {
							if seen[line.Start] {
								t.Fatalf("line at %d shown twice (budget %d, page %d)", line.Start, budget, pages)
							}
							seen[line.Start] = true
							if line.Text == "" {
								t.Fatalf("spurious empty line at %d (budget %d, page %d)", line.Start, budget, pages)
							}
						}
						if !res.Truncated {
							if res.NextFromByte != written {
								t.Fatalf("final NextFromByte = %d, want %d (budget %d)", res.NextFromByte, written, budget)
							}
							break
						}
						if res.NextFromByte <= from {
							t.Fatalf("no progress: %d <= %d (budget %d, page %d)", res.NextFromByte, from, budget, pages)
						}
						// The cursor lands on a line start (or the end), never
						// on a newline delimiter that would fabricate an empty
						// first line on the next page.
						atLineStart := res.NextFromByte == written
						for _, s := range starts {
							atLineStart = atLineStart || res.NextFromByte == s
						}
						if !atLineStart {
							t.Fatalf("NextFromByte = %d, want a line start %v or %d (budget %d, page %d)", res.NextFromByte, starts, written, budget, pages)
						}
						from = res.NextFromByte
					}
					if pages >= 50 {
						t.Fatalf("budget %d walk did not terminate", budget)
					}
				}

				// The roomy budget shows the over-long line truncated on page
				// one, then continues exactly on the following line.
				res := j.Search(StreamCombined, re, -1, 0, 100)
				if !res.Truncated || res.MatchesTotal != 3 || res.MatchesShown != 1 || len(res.Lines) != 1 {
					t.Fatalf("first page = %+v", res)
				}
				line := res.Lines[0]
				if !line.Match || line.Line != 1 || line.Start != 0 || line.End != int64(len(long)+len(eol.nl)-1) {
					t.Fatalf("truncated line = %+v", line)
				}
				if len(line.Text) > 96 || !strings.HasPrefix(long, line.Text) {
					t.Fatalf("truncated text = %d bytes, want a prefix of at most 96", len(line.Text))
				}
				if res.NextFromByte != starts[1] {
					t.Fatalf("NextFromByte = %d, want the next line start %d", res.NextFromByte, starts[1])
				}
				res = j.Search(StreamCombined, re, res.NextFromByte, 0, 100)
				if res.Truncated || res.MatchesTotal != 2 || len(res.Lines) != 2 ||
					res.Lines[0].Line != 2 || res.Lines[1].Line != 3 ||
					res.Lines[0].Start != starts[1] || res.Lines[1].Start != starts[2] {
					t.Fatalf("second page = %+v", res)
				}
				// A CRLF line's \r belongs to its text; LF lines carry none.
				if got := strings.TrimSuffix(res.Lines[0].Text, "\r"); got != "middle" {
					t.Fatalf("second page line = %q", got)
				}
				if got := strings.TrimSuffix(res.Lines[1].Text, "\r"); got != "end" {
					t.Fatalf("second page line = %q", got)
				}
				if res.NextFromByte != written {
					t.Fatalf("final NextFromByte = %d, want %d", res.NextFromByte, written)
				}
			})
		}
	}
}

// Degenerate inputs (an empty-matching pattern under a tiny budget) still
// move the cursor forward on every page.
func TestJobOutputSearchLivenessOnEmptyMatches(t *testing.T) {
	j := searchRing(t, 0, "ab\ncd\n")
	re := regexp.MustCompile("x*") // matches the empty text of every line
	from := int64(-1)
	for page := 0; page < 20; page++ {
		res := j.Search(StreamCombined, re, from, 0, 3)
		if !res.Truncated {
			return
		}
		if res.NextFromByte <= from {
			t.Fatalf("page %d did not move forward: %d <= %d", page, res.NextFromByte, from)
		}
		from = res.NextFromByte
	}
	t.Fatalf("liveness loop did not finish within 20 pages")
}

func TestJobOutputSearchNoMatchesAndPartialFirstLine(t *testing.T) {
	data := "aaaa\nneedle here\nbbbb\n"
	j := searchRing(t, 0, data)

	res := j.Search(StreamCombined, regexp.MustCompile("zzz"), -1, 0, 0)
	if res.MatchesTotal != 0 || len(res.Lines) != 0 || res.Truncated || res.NextFromByte != int64(len(data)) {
		t.Fatalf("no-match search = %+v", res)
	}

	// from_byte mid-line: the first scanned line is the partial remainder,
	// numbered as the line holding that byte.
	res = j.Search(StreamCombined, regexp.MustCompile("a"), 3, 0, 0)
	if len(res.Lines) != 1 || res.Lines[0].Line != 1 || res.Lines[0].Text != "a" || res.Lines[0].Start != 3 || res.Lines[0].End != 4 {
		t.Fatalf("partial-line search = %+v lines %+v", res, res.Lines)
	}
	res = j.Search(StreamCombined, regexp.MustCompile("needle"), 3, 0, 0)
	if len(res.Lines) != 1 || res.Lines[0].Line != 2 || res.Lines[0].Text != "needle here" {
		t.Fatalf("mid-line search = %+v lines %+v", res, res.Lines)
	}
	// A full first line keeps its own number.
	res = j.Search(StreamCombined, regexp.MustCompile("aaaa"), 0, 0, 0)
	if len(res.Lines) != 1 || res.Lines[0].Line != 1 || res.Lines[0].Text != "aaaa" {
		t.Fatalf("full-line search = %+v lines %+v", res, res.Lines)
	}
}

func TestJobOutputSearchInvalidUTF8(t *testing.T) {
	raw := "ok\nneedle \xff\xfe end\n"
	j := searchRing(t, 0, raw)
	res := j.Search(StreamCombined, regexp.MustCompile("needle"), -1, 0, 0)
	if !res.InvalidUTF8 || res.MatchesTotal != 1 || len(res.Lines) != 1 {
		t.Fatalf("search = %+v", res)
	}
	if !strings.Contains(res.Lines[0].Text, "\ufffd") {
		t.Fatalf("text = %q, want replacement characters", res.Lines[0].Text)
	}
	// The raw bytes stay untouched in the ring.
	if sl := j.Read(StreamCombined, 0, 0); !bytes.Equal(sl.Data, []byte(raw)) {
		t.Fatalf("ring bytes changed: %q", sl.Data)
	}
}

func TestRuneSafeCut(t *testing.T) {
	cases := []struct {
		in     string
		budget int
		want   string
	}{
		{"hello", 10, "hello"},
		{"hello", 5, "hello"},
		{"hello", 0, ""},
		{"hello", -1, ""},
		{"aé€b", 3, "aé"},
		{"aé€b", 2, "a"},
		{"aé€b", 1, "a"},
		{"é€", 2, "é"},
		{"é", 1, ""},
		{"é€", 5, "é€"},
	}
	for _, tc := range cases {
		if got := runeSafeCut(tc.in, tc.budget); got != tc.want {
			t.Errorf("runeSafeCut(%q, %d) = %q, want %q", tc.in, tc.budget, got, tc.want)
		}
	}
}

func TestJobOutputSearchContextPagination(t *testing.T) {
	data := `needle a
a1
a2
gap
gap
needle b
b1
b2
gap
gap
needle c
c1
c2
`
	for _, budget := range []int{45, 50, 55, 60, 65} {
		j := searchRing(t, 0, data)
		seen := map[string]int{}
		from := int64(-1)
		finished := false
		for page := 0; page < 20; page++ {
			res := j.Search(StreamCombined, regexp.MustCompile("needle"), from, 2, budget)
			count := 0
			for _, line := range res.Lines {
				seen[line.Text]++
				if line.Match {
					count++
				}
			}
			if count != res.MatchesShown {
				t.Fatalf("counts: %+v", res)
			}
			if !res.Truncated {
				finished = true
				break
			}
			if res.NextFromByte <= from {
				t.Fatalf("no progress: %+v", res)
			}
			from = res.NextFromByte
		}
		if !finished {
			t.Fatal("pagination did not terminate")
		}
		for _, text := range []string{"needle a", "a1", "a2", "needle b", "b1", "b2", "needle c", "c1", "c2"} {
			if seen[text] != 1 {
				t.Fatalf("budget %d: %q seen %d times", budget, text, seen[text])
			}
		}
	}
}

func TestJobOutputSearchOversizedContextProgress(t *testing.T) {
	j := searchRing(t, 0, "needle\n"+strings.Repeat("é", 100)+"\nend\n")
	from := int64(-1)
	for page := 0; page < 20; page++ {
		res := j.Search(StreamCombined, regexp.MustCompile("needle"), from, 2, 12)
		for _, line := range res.Lines {
			if !utf8.ValidString(line.Text) {
				t.Fatal("invalid UTF-8")
			}
		}
		if !res.Truncated {
			return
		}
		if res.NextFromByte <= from {
			t.Fatal("no progress")
		}
		from = res.NextFromByte
	}
	t.Fatal("pagination did not terminate")
}

func TestJobOutputSearchTrailingSpillover(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, prefix := range []string{"", "needle first" + nl + "a" + nl + "b" + nl + "gap" + nl + "gap" + nl} {
			for _, budget := range []int{16, 23, 35} {
				data := prefix + "needle last" + nl + "tail1" + nl + "tail2" + nl + "tail3" + nl
				j := searchRing(t, 0, data)
				from := int64(-1)
				seen := map[int64]bool{}
				shown, contextOnly := 0, false
				for page := 0; ; page++ {
					if page > 30 {
						t.Fatal("pagination did not terminate")
					}
					res := j.Search(StreamCombined, regexp.MustCompile("needle"), from, 3, budget)
					if res.MatchesTotal == 0 && len(res.Lines) > 0 {
						contextOnly = true
					}
					for _, line := range res.Lines {
						if seen[line.Start] {
							t.Fatalf("duplicate line: %+v", line)
						}
						seen[line.Start] = true
						if line.Match {
							shown++
						}
					}
					if !res.Truncated {
						break
					}
					if res.NextFromByte <= from {
						t.Fatal("no progress")
					}
					from = res.NextFromByte
				}
				wantMatches := 1
				if prefix != "" {
					wantMatches++
				}
				if shown != wantMatches || !contextOnly {
					t.Fatalf("shown=%d contextOnly=%v", shown, contextOnly)
				}
				for _, tail := range []string{"tail1", "tail2", "tail3"} {
					if !seen[int64(strings.Index(data, tail))] {
						t.Fatalf("lost %s", tail)
					}
				}
			}
		}
	}
}

func searchRingOptions(cap int64) RingOptions {
	if cap <= 0 {
		return RingOptions{RAMBytes: -1, IdleTTL: -1}
	}
	chunk := int64(128 << 10)
	if cap < 1000 {
		chunk = 7
	}
	return RingOptions{ChunkBytes: chunk, HeadChunks: 64, TailChunks: 192, RAMBytes: cap, IdleTTL: -1}
}
