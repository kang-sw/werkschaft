package wswhiteboard

import "strings"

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
	var fenceLen, from, codeEnd int
	var backticks BacktickClosers
	split := false
	for pos := 0; pos < len(text); {
		line, _, more := strings.Cut(text[pos:], "\n")
		end := pos + len(line)
		switch {
		case fenceLen > 0:
			if IsFenceClose(line, fenceChar, fenceLen) {
				fenceLen = 0
			}
			pos = end + 1
			continue
		case pos >= codeEnd:
			if ch, n, _, ok := ParseFenceOpen(line); ok {
				fenceChar, fenceLen = ch, n
			} else if replySplitLine(line, streaming && !more) {
				segments = appendReplySegment(segments, text[from:pos])
				from = end + 1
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
