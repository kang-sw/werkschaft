package wswhiteboard

import (
	"strings"

	"github.com/yuin/goldmark/util"
)

const replySplitTag = "<ws:split/>"

// SplitReplySegments splits a finished reply at standalone split tags that
// are outside Markdown code. Kept segments retain their Markdown syntax.
func SplitReplySegments(text string) []string {
	return splitReplySegments(text, false)
}

// SplitReplySegmentsStreaming also holds back an unterminated split-tag
// prefix until the line completes or diverges.
func SplitReplySegmentsStreaming(text string) []string {
	return splitReplySegments(text, true)
}

// StripReplySplitTags joins the reply bubbles as plain text for summaries.
func StripReplySplitTags(text string) string {
	return strings.Join(SplitReplySegments(text), "\n")
}

func splitReplySegments(text string, streaming bool) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	lastLine := text[strings.LastIndexByte(text, '\n')+1:]
	if !strings.Contains(text, replySplitTag) && !(streaming && replySplitLine(lastLine, true)) {
		return []string{text}
	}

	var segments []string
	var fenceChar byte
	var fenceLen, fenceIndent, from, codeEnd int
	var listIndents []int
	var backticks BacktickClosers
	split := false
	inView := false
	for pos := 0; pos < len(text); {
		line, _, more := strings.Cut(text[pos:], "\n")
		end := pos + len(line)
		if inView {
			if viewClose.MatchString(line) {
				inView = false
			}
			pos = end + 1
			continue
		}
		if fenceLen > 0 {
			body, inside := removeMarkdownIndent(line, 0, fenceIndent)
			if inside || strings.Trim(line, " \t\r") == "" {
				if IsFenceClose(body, fenceChar, fenceLen) {
					fenceLen = 0
				}
				pos = end + 1
				continue
			}
			// A fenced block closes when its enclosing list item ends.
			fenceLen = 0
		}
		if pos >= codeEnd {
			var body string
			var indent int
			body, indent, listIndents = replyListLine(line, listIndents)
			if viewOpen.MatchString(line) {
				if !viewClose.MatchString(line) {
					inView = true
				}
				pos = end + 1
				continue
			}
			if ch, n, _, ok := ParseFenceOpen(body); ok {
				fenceChar, fenceLen, fenceIndent = ch, n, indent
			} else if replySplitLine(line, streaming && !more) {
				segments = appendReplySegment(segments, text[from:pos])
				from = end + 1
				listIndents = listIndents[:0]
				split = true
			}
		}
		if fenceLen == 0 && from <= pos {
			for i := max(pos, codeEnd); i < end; {
				switch text[i] {
				case '\\':
					if i+1 < end && IsASCIIPunct(text[i+1]) {
						i++
					}
					i++
				case '`':
					start := i
					for i < end && text[i] == '`' {
						i++
					}
					if close, ok := backticks.Find(text, i, i-start); ok {
						codeEnd, i = close, close
					}
				default:
					i++
				}
			}
		}
		pos = end + 1
	}
	if !split {
		return []string{text}
	}
	if from < len(text) {
		segments = appendReplySegment(segments, text[from:])
	}
	return segments
}

// replyListLine tracks the content indent of each open list item so fences
// follow their container. The separator itself is still checked on the raw line.
func replyListLine(line string, indents []int) (string, int, []int) {
	if strings.Trim(line, " \t\r") == "" {
		return line, 0, indents
	}
	width, _ := util.IndentWidth([]byte(line), 0)
	for len(indents) > 0 && width < indents[len(indents)-1] {
		indents = indents[:len(indents)-1]
	}
	column := 0
	if len(indents) > 0 {
		column = indents[len(indents)-1]
		line, _ = removeMarkdownIndent(line, 0, column)
	}
	for {
		body, indent := listItemContent(line, column)
		if indent == 0 {
			return line, column, indents
		}
		column += indent
		indents = append(indents, column)
		line = body
	}
}

func replySplitLine(line string, holdPrefix bool) bool {
	for i := 0; i < 3 && strings.HasPrefix(line, " "); i++ {
		line = line[1:]
	}
	return strings.TrimRight(line, " \t\r") == replySplitTag ||
		(holdPrefix && line != "" && strings.HasPrefix(replySplitTag, line))
}

func appendReplySegment(segments []string, text string) []string {
	// Remove blank boundary lines while keeping indentation and the spaces
	// that mark Markdown hard breaks on content lines.
	text = strings.TrimRight(text, "\r\n")
	for text != "" {
		line, rest, _ := strings.Cut(text, "\n")
		if strings.TrimSpace(line) != "" {
			break
		}
		text = rest
	}
	for text != "" {
		pos := strings.LastIndexByte(text, '\n')
		if strings.TrimSpace(text[pos+1:]) != "" {
			return append(segments, text)
		}
		text = strings.TrimRight(text[:pos+1], "\r\n")
	}
	return segments
}
