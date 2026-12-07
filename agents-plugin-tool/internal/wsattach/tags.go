// Package wsattach provides attachment parsing, validation and local file staging.
package wsattach

import (
	"strconv"
	"strings"
)

type Tag struct {
	Start, End           int
	Path, Name, ID, Mime string
	Size                 int64
	Attrs                map[string]string
}

func HasTags(text string) bool { return len(Parse(text)) != 0 }

// Parse reports byte offsets in the original text. Code ranges are skipped by
// this same scanner for every consumer, including Rewrite.
func Parse(text string) []Tag {
	var tags []Tag
	for _, span := range proseRanges(text) {
		for i := span[0]; i < span[1]; {
			if text[i] == '`' {
				n := run(text, i, '`')
				end := i + n
				for end < span[1] {
					if text[end] != '`' {
						end++
						continue
					}
					m := run(text, end, '`')
					if m == n {
						break
					}
					end += m
				}
				if end < span[1] {
					i = end + n
				} else {
					i += n
				}
				continue
			}
			if text[i] == '<' {
				if tag, ok := parseTag(text[:span[1]], i); ok {
					tags = append(tags, tag)
					i = tag.End
					continue
				}
			}
			i++
		}
	}
	return tags
}

func Rewrite(text string, replace func(Tag) string) string {
	var b strings.Builder
	start := 0
	for _, tag := range Parse(text) {
		b.WriteString(text[start:tag.Start])
		b.WriteString(replace(tag))
		start = tag.End
	}
	b.WriteString(text[start:])
	return b.String()
}

func run(s string, i int, c byte) int {
	j := i
	for j < len(s) && s[j] == c {
		j++
	}
	return j - i
}
func space(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// A fence opens only within three leading spaces. Its closer uses the same
// character, at least the opening length, and nothing but trailing whitespace.
func proseRanges(text string) [][2]int {
	var ranges [][2]int
	start, fenceLen := 0, 0
	var fence byte
	for line := 0; line < len(text); {
		end := strings.IndexByte(text[line:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += line + 1
		}
		p := line
		for p < end && text[p] == ' ' && p-line < 4 {
			p++
		}
		if p < end && p-line <= 3 && (text[p] == '`' || text[p] == '~') {
			n := run(text, p, text[p])
			if fenceLen == 0 && n >= 3 && (text[p] == '~' || !strings.ContainsRune(text[p+n:end], '`')) {
				ranges = append(ranges, [2]int{start, line})
				fenceLen = n
				fence = text[p]
			} else if fenceLen > 0 && text[p] == fence && n >= fenceLen && strings.TrimSpace(text[p+n:end]) == "" {
				fenceLen = 0
				start = end
			}
		}
		line = end
	}
	if fenceLen == 0 {
		ranges = append(ranges, [2]int{start, len(text)})
	}
	return ranges
}

var decodeAttr = strings.NewReplacer("&quot;", `"`, "&amp;", "&", "&lt;", "<", "&gt;", ">", "&apos;", "'")
var encodeAttr = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;", "'", "&apos;")

func attrChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == ':'
}
func parseTag(text string, start int) (Tag, bool) {
	t := Tag{Start: start, Attrs: map[string]string{}}
	if !strings.HasPrefix(text[start:], "<ws:attach") {
		return t, false
	}
	i := start + len("<ws:attach")
	for i < len(text) {
		before := i
		for i < len(text) && space(text[i]) {
			i++
		}
		if strings.HasPrefix(text[i:], "/>") {
			t.End = i + 2
			t.Path = t.Attrs["path"]
			t.Name = t.Attrs["name"]
			t.ID = t.Attrs["id"]
			t.Mime = t.Attrs["mime"]
			t.Size, _ = strconv.ParseInt(t.Attrs["size"], 10, 64)
			return t, true
		}
		if i == before {
			return t, false
		}
		a := i
		for i < len(text) && attrChar(text[i]) {
			i++
		}
		key := text[a:i]
		if key == "" {
			return t, false
		}
		for i < len(text) && space(text[i]) {
			i++
		}
		if i >= len(text) || text[i] != '=' {
			return t, false
		}
		i++
		for i < len(text) && space(text[i]) {
			i++
		}
		if i >= len(text) || text[i] != '"' {
			return t, false
		}
		i++
		a = i
		for i < len(text) && text[i] != '"' {
			i++
		}
		if i >= len(text) {
			return t, false
		}
		if _, exists := t.Attrs[key]; exists {
			return t, false
		}
		t.Attrs[key] = decodeAttr.Replace(text[a:i])
		i++
	}
	return t, false
}

func Placeholder(name string) string { return "[attachment: " + SanitizeName(name) + "]" }
func SenderTag(path, name string) string {
	return `<ws:attach path="` + encodeAttr.Replace(path) + `" name="` + encodeAttr.Replace(name) + `"/>`
}
func WireTag(id, name string) string {
	return `<ws:attach id="` + encodeAttr.Replace(id) + `" name="` + encodeAttr.Replace(name) + `"/>`
}
func ReceiverTag(path, name, mime string, size int64) string {
	return `<ws:attach path="` + encodeAttr.Replace(path) + `" name="` + encodeAttr.Replace(name) + `" mime="` + encodeAttr.Replace(mime) + `" size="` + strconv.FormatInt(size, 10) + `"/>`
}
