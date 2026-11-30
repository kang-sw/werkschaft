package wswhiteboard

import "strings"

// ParseFenceOpen recognizes an opening Markdown code fence.
func ParseFenceOpen(line string) (ch byte, n int, info string, ok bool) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0, "", false
	}
	ch = line[i]
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	n = j - i
	if n < 3 {
		return 0, 0, "", false
	}
	info = strings.TrimSpace(line[j:])
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, "", false
	}
	return ch, n, info, true
}

// IsFenceClose checks a line against an open Markdown code fence.
func IsFenceClose(line string, ch byte, minLen int) bool {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	if j-i < minLen {
		return false
	}
	return strings.Trim(line[j:], " \t\r") == ""
}

// IsASCIIPunct reports whether a byte can be backslash-escaped in Markdown.
func IsASCIIPunct(b byte) bool {
	return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", b) >= 0
}

// BacktickClosers indexes exact-length runs within a Markdown paragraph.
// Call Find in forward order on the same source. Indexing a paragraph once
// avoids repeatedly scanning it for unmatched opening runs.
type BacktickClosers struct {
	end  int
	runs map[int][]int
}

// Find returns the offset just after the next closing run of count ticks.
func (b *BacktickClosers) Find(s string, start, count int) (int, bool) {
	if b.runs == nil || start >= b.end {
		b.end = len(s)
		b.runs = make(map[int][]int)
		for i := start; i < len(s); {
			switch s[i] {
			case '\n':
				line, _, _ := strings.Cut(s[i+1:], "\n")
				if strings.Trim(line, " \t\r") == "" {
					b.end = i + 1
				} else if _, _, _, ok := ParseFenceOpen(line); ok {
					b.end = i + 1
				}
				if b.end == i+1 {
					i = len(s)
				} else {
					i++
				}
			case '`':
				j := i + 1
				for j < len(s) && s[j] == '`' {
					j++
				}
				b.runs[j-i] = append(b.runs[j-i], i)
				i = j
			default:
				i++
			}
		}
	}
	runs := b.runs[count]
	for len(runs) > 0 && runs[0] < start {
		runs = runs[1:]
	}
	b.runs[count] = runs
	if len(runs) == 0 {
		return 0, false
	}
	return runs[0] + count, true
}
