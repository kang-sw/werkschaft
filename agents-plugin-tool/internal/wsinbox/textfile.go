package wsinbox

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	textFileOpenPrefix = `<textfile id="#`
	textFileClose      = `</textfile>`

	// TextFileBlockReserve is the fixed byte budget reserved per file-backed
	// <textfile> block (including the "\n\n" separator the daemon inserts to
	// join it to prose or the previous block) inside maxTextBytes.
	TextFileBlockReserve = 4096

	// textFileSepBytes is the byte length of the "\n\n" join separator.
	textFileSepBytes = 2

	// textFileMaxBlockBytes is the maximum byte length of a single serialized
	// <textfile>...</textfile> block so that separator + block <= 4096.
	textFileMaxBlockBytes = TextFileBlockReserve - textFileSepBytes

	textFileMaxNameBytes = 120

	textFileHeadMaxLines = 20
	textFileHeadMaxBytes = 2 << 10
	textFileTailMaxLines = 10
	textFileTailMaxBytes = 1 << 10
)

var (
	// textAttachmentNamePattern is <upload-id>-<k>.txt: a 16-hex upload id
	// minted per message request and the 1-based attachment index. Kept
	// separate from attachmentNamePattern so .txt files never pass image checks.
	textAttachmentNamePattern = regexp.MustCompile(`^[0-9a-f]{16}-[1-9][0-9]?\.txt$`)
)

// TextFile is one length-framed file-backed text attachment extracted from
// message text:
//
//	<textfile id="#n" bytes="B" lines="L" preview="P"[ name="…"] path="…">…</textfile>
//
// where P is the exact UTF-8 byte length of Preview. No preview escaping is
// performed.
type TextFile struct {
	Num     int
	Bytes   int
	Lines   int
	Name    string
	Path    string
	Preview string
}

// TextFilePart is a lossless segment of message text. Text always holds the
// original bytes; TextFile is non-nil only for a complete, length-verified
// <textfile> block. Malformed, mismatched, or truncated tags remain plain text.
type TextFilePart struct {
	Text     string
	TextFile *TextFile
}

// TextBlockPart is a lossless segment produced by scanning <textref> and
// <textfile> envelopes together in a single left-to-right pass so that neither
// envelope's opaque body can ever be parsed as the other.
type TextBlockPart struct {
	Text     string
	TextRef  *TextRef
	TextFile *TextFile
}

// ValidTextAttachmentName reports whether name is a text attachment file name
// (<upload-id>-<k>.txt), distinct from image attachment names.
func ValidTextAttachmentName(name string) bool {
	return textAttachmentNamePattern.MatchString(name)
}

// TextAttachmentName returns the file name of path when it names a text
// attachment directly inside attachDir; false for any other path. It reads no
// file.
func TextAttachmentName(attachDir, path string) (string, bool) {
	if path == "" || !filepath.IsAbs(path) {
		return "", false
	}
	path = filepath.Clean(path)
	if filepath.Dir(path) != filepath.Clean(attachDir) {
		return "", false
	}
	name := filepath.Base(path)
	return name, ValidTextAttachmentName(name)
}

// CleanTextFileName returns the cleaned basename for a <textfile> name
// attribute: takes the basename after the last '/' or '\', removes '"', '<',
// '>', '&', ASCII control characters, and path separators, preserves other
// valid UTF-8, and caps the result at 120 UTF-8 bytes on a rune boundary.
// Returns "" when empty after cleaning.
func CleanTextFileName(raw string) string {
	if raw == "" {
		return ""
	}
	if idx := strings.LastIndexAny(raw, `/\`); idx >= 0 {
		raw = raw[idx+1:]
	}
	var b strings.Builder
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRuneInString(raw[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size
		if r < 0x20 || r == 0x7f || r == '"' || r == '<' || r == '>' || r == '&' || r == '/' || r == '\\' {
			continue
		}
		if b.Len()+size > textFileMaxNameBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CountTextFileLines counts lines in data: the number of '\n' bytes, plus one
// when data is non-empty and does not end in '\n' (CRLF counts once).
func CountTextFileLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// utf8Prefix returns the longest valid UTF-8 prefix of s with byte length <= maxBytes.
func utf8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// splitTextLines splits s into logical lines (preserving each line's content
// without its trailing '\n'; '\r' before '\n' is kept only in the raw bytes
// when previewed whole, and stripped from individual lines when sliced so
// omission lines join cleanly with '\n').
type textLineSlice struct {
	start int
	end   int // exclusive, includes trailing '\n' if present
}

func indexTextLines(data []byte) []textLineSlice {
	if len(data) == 0 {
		return nil
	}
	var lines []textLineSlice
	start := 0
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' {
			lines = append(lines, textLineSlice{start: start, end: i + 1})
			start = i + 1
		}
	}
	if start < len(data) {
		lines = append(lines, textLineSlice{start: start, end: len(data)})
	}
	return lines
}

func lineContent(data []byte, sl textLineSlice) string {
	s := string(data[sl.start:sl.end])
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	return s
}

func buildPreviewWithBudgets(data []byte, lines []textLineSlice, headBudget, tailBudget int, allowTail bool) string {
	totalLines := len(lines)
	if totalLines == 0 || (headBudget <= 0 && (!allowTail || tailBudget <= 0)) {
		return ""
	}
	// Take head lines (at most textFileHeadMaxLines and headBudget bytes).
	headCount := 0
	headBytes := 0
	for headCount < totalLines && headCount < textFileHeadMaxLines {
		lnLen := len(lineContent(data, lines[headCount]))
		addLen := lnLen
		if headCount > 0 {
			addLen++ // '\n'
		}
		if headBytes+addLen > headBudget {
			break
		}
		headBytes += addLen
		headCount++
	}
	// Single overlong first line: cut on UTF-8 boundary within headBudget.
	headCut := ""
	headPartial := false
	if headCount == 0 && headBudget > 0 {
		first := lineContent(data, lines[0])
		headCut = utf8Prefix(first, headBudget)
		if len(headCut) < len(first) {
			headPartial = true
		}
		headCount = 1
	}

	// Take tail lines (at most textFileTailMaxLines and tailBudget bytes), not
	// overlapping head.
	tailCount := 0
	tailBytes := 0
	if allowTail && tailBudget > 0 && headCount < totalLines {
		for tailCount < textFileTailMaxLines && headCount+tailCount < totalLines {
			idx := totalLines - 1 - tailCount
			lnLen := len(lineContent(data, lines[idx]))
			addLen := lnLen
			if tailCount > 0 {
				addLen++ // '\n'
			}
			if tailBytes+addLen > tailBudget {
				break
			}
			tailBytes += addLen
			tailCount++
		}
	}

	// If every line fits without truncation, return the whole file as-is when
	// it fits within head+tail budgets.
	if !headPartial && headCount+tailCount == totalLines {
		if len(data) <= headBudget+tailBudget {
			return string(data)
		}
	}

	var b strings.Builder
	if headPartial {
		b.WriteString(headCut)
	} else {
		for i := 0; i < headCount; i++ {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(lineContent(data, lines[i]))
		}
	}

	omitted := totalLines - headCount - tailCount
	if omitted > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "[... %d lines omitted ...]", omitted)
	}

	if tailCount > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		startIdx := totalLines - tailCount
		for i := startIdx; i < totalLines; i++ {
			if i > startIdx {
				b.WriteByte('\n')
			}
			b.WriteString(lineContent(data, lines[i]))
		}
	}
	return b.String()
}

// TextFilePreview builds the head/omission/tail preview for valid UTF-8 data,
// capped at maxBytes (shrinking tail first, then head).
func TextFilePreview(data []byte, maxBytes int) string {
	if len(data) == 0 || maxBytes <= 0 {
		return ""
	}
	lines := indexTextLines(data)
	if len(lines) == 0 {
		return ""
	}
	// Fast path: whole file fits within head+tail limits and maxBytes.
	if len(lines) <= textFileHeadMaxLines+textFileTailMaxLines && len(data) <= textFileHeadMaxBytes+textFileTailMaxBytes && len(data) <= maxBytes {
		return string(data)
	}

	headBudget := textFileHeadMaxBytes
	if headBudget > maxBytes {
		headBudget = maxBytes
	}
	tailBudget := textFileTailMaxBytes

	// 1. Standard head + omission + tail.
	preview := buildPreviewWithBudgets(data, lines, headBudget, tailBudget, true)
	if len(preview) <= maxBytes {
		return preview
	}

	// 2. Shrink tail first while keeping head.
	headOnly := buildPreviewWithBudgets(data, lines, headBudget, 0, false)
	if len(headOnly) <= maxBytes {
		rem := maxBytes - len(headOnly) - 1 // 1 byte for '\n' before tail
		for rem > 0 {
			cand := buildPreviewWithBudgets(data, lines, headBudget, min(tailBudget, rem), true)
			if len(cand) <= maxBytes {
				return cand
			}
			// Omission count may have fewer digits when tail shrinks, or tail
			// lines did not leave enough room for the omission line; step down.
			over := len(cand) - maxBytes
			if over >= rem {
				break
			}
			rem -= over
		}
		return headOnly
	}

	// 3. Tail already dropped; shrink head to fit within maxBytes.
	// Reserve room for "\n[... <k> lines omitted ...]" if lines remain omitted.
	omissionReserve := len(fmt.Sprintf("\n[... %d lines omitted ...]", len(lines)))
	if maxBytes > omissionReserve {
		hb := maxBytes - omissionReserve
		for hb > 0 {
			cand := buildPreviewWithBudgets(data, lines, hb, 0, false)
			if len(cand) <= maxBytes {
				return cand
			}
			over := len(cand) - maxBytes
			if over >= hb {
				break
			}
			hb -= over
		}
	}
	// Very small budget: emit just a UTF-8 prefix of the first line (or empty).
	return utf8Prefix(lineContent(data, lines[0]), maxBytes)
}

// TextFileBlock serializes a server-authoritative length-framed <textfile>
// block for T0 transport inside Parts text. The serialized block is at most
// TextFileBlockReserve - 2 (4094) bytes so that adding a "\n\n" separator never
// exceeds TextFileBlockReserve (4096) bytes.
func TextFileBlock(num int, name, path string, data []byte) (string, error) {
	if num < 1 || num > maxImageNum {
		return "", fmt.Errorf("%w: textfile number %d", ErrInvalid, num)
	}
	if path == "" || !filepath.IsAbs(path) || strings.ContainsAny(path, "\"<>\x00\r\n") {
		return "", fmt.Errorf("%w: textfile path %q", ErrInvalid, path)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%w: textfile body is not valid UTF-8", ErrInvalid)
	}
	cleanName := CleanTextFileName(name)
	totalBytes := len(data)
	totalLines := CountTextFileLines(data)

	var nameAttr string
	if cleanName != "" {
		nameAttr = ` name="` + cleanName + `"`
	}
	prefix := fmt.Sprintf(`<textfile id="#%d" bytes="%d" lines="%d" preview="`, num, totalBytes, totalLines)
	suffix := fmt.Sprintf(`"%s path="%s">`, nameAttr, path)
	fixedOverhead := len(prefix) + len(suffix) + len(textFileClose)

	// Minimum possible block size (preview="0" with empty preview).
	if fixedOverhead+1 > textFileMaxBlockBytes {
		return "", fmt.Errorf("%w: textfile header exceeds %d-byte reserve", ErrInvalid, TextFileBlockReserve)
	}

	// Compute the tightest preview byte budget accounting for len(strconv.Itoa(P)).
	previewBudget := textFileMaxBlockBytes - fixedOverhead - 4 // conservative for 4-digit P
	if previewBudget < 0 {
		previewBudget = 0
	}
	// Refine upward if smaller P needs fewer digits.
	for digits := 4; digits >= 1; digits-- {
		avail := textFileMaxBlockBytes - fixedOverhead - digits
		if avail < 0 {
			continue
		}
		maxForDigits := 1
		for d := 0; d < digits; d++ {
			maxForDigits *= 10
		}
		maxForDigits-- // 9, 99, 999, 9999
		if avail > maxForDigits {
			avail = maxForDigits
		}
		if avail > previewBudget {
			previewBudget = avail
		}
	}

	preview := TextFilePreview(data, previewBudget)
	for fixedOverhead+len(strconv.Itoa(len(preview)))+len(preview) > textFileMaxBlockBytes {
		shrink := textFileMaxBlockBytes - fixedOverhead - len(strconv.Itoa(len(preview)))
		if shrink <= 0 {
			preview = ""
			break
		}
		preview = TextFilePreview(data, shrink)
		if len(preview) > shrink {
			preview = utf8Prefix(preview, shrink)
		}
	}

	return prefix + strconv.Itoa(len(preview)) + suffix + preview + textFileClose, nil
}

// parseNonNegDigits parses a canonical non-negative integer (either "0" or
// [1-9][0-9]* with no leading zeros).
func parseNonNegDigits(s string, pos int) (val, nextPos int, ok bool) {
	start := pos
	for pos < len(s) && s[pos] >= '0' && s[pos] <= '9' {
		pos++
	}
	if pos == start || (pos-start > 1 && s[start] == '0') {
		return 0, 0, false
	}
	v, err := strconv.Atoi(s[start:pos])
	if err != nil || v < 0 {
		return 0, 0, false
	}
	return v, pos, true
}

// parseTextFileAt parses a complete length-framed <textfile> starting at
// text[0]. Fixed attribute order:
//
//	<textfile id="#n" bytes="B" lines="L" preview="P"[ name="…"] path="…">…</textfile>
func parseTextFileAt(text string) (TextFile, int, bool) {
	if !strings.HasPrefix(text, textFileOpenPrefix) {
		return TextFile{}, 0, false
	}
	pos := len(textFileOpenPrefix)
	numStart := pos
	for pos < len(text) && pos-numStart < 6 && text[pos] >= '0' && text[pos] <= '9' {
		pos++
	}
	if pos == numStart || text[numStart] == '0' {
		return TextFile{}, 0, false
	}
	num, err := strconv.Atoi(text[numStart:pos])
	if err != nil || num < 1 || num > maxImageNum {
		return TextFile{}, 0, false
	}

	const bytesAttr = `" bytes="`
	if !strings.HasPrefix(text[pos:], bytesAttr) {
		return TextFile{}, 0, false
	}
	pos += len(bytesAttr)
	nBytes, next, ok := parseNonNegDigits(text, pos)
	if !ok {
		return TextFile{}, 0, false
	}
	pos = next

	const linesAttr = `" lines="`
	if !strings.HasPrefix(text[pos:], linesAttr) {
		return TextFile{}, 0, false
	}
	pos += len(linesAttr)
	nLines, next, ok := parseNonNegDigits(text, pos)
	if !ok {
		return TextFile{}, 0, false
	}
	pos = next

	const previewAttr = `" preview="`
	if !strings.HasPrefix(text[pos:], previewAttr) {
		return TextFile{}, 0, false
	}
	pos += len(previewAttr)
	nPreview, next, ok := parseNonNegDigits(text, pos)
	if !ok {
		return TextFile{}, 0, false
	}
	pos = next

	var name string
	const nameAttr = `" name="`
	if strings.HasPrefix(text[pos:], nameAttr) {
		pos += len(nameAttr)
		nameStart := pos
		for pos < len(text) && text[pos] != '"' {
			c := text[pos]
			if c < 0x20 || c == 0x7f || c == '<' || c == '>' || c == '&' || c == '/' || c == '\\' {
				return TextFile{}, 0, false
			}
			pos++
			if pos-nameStart > textFileMaxNameBytes {
				return TextFile{}, 0, false
			}
		}
		if pos >= len(text) || text[pos] != '"' || pos == nameStart {
			return TextFile{}, 0, false
		}
		name = text[nameStart:pos]
		if !utf8.ValidString(name) {
			return TextFile{}, 0, false
		}
	}

	const pathAttr = `" path="`
	if !strings.HasPrefix(text[pos:], pathAttr) {
		return TextFile{}, 0, false
	}
	pos += len(pathAttr)
	pathStart := pos
	for pos < len(text) && text[pos] != '"' {
		c := text[pos]
		if c == '<' || c == '>' || c == 0 || c == '\r' || c == '\n' {
			return TextFile{}, 0, false
		}
		pos++
	}
	if pos >= len(text) || text[pos] != '"' || pos == pathStart {
		return TextFile{}, 0, false
	}
	path := text[pathStart:pos]
	if !strings.HasPrefix(text[pos:], `">`) {
		return TextFile{}, 0, false
	}
	bodyStart := pos + 2
	if nPreview > len(text)-bodyStart-len(textFileClose) {
		return TextFile{}, 0, false
	}
	bodyEnd := bodyStart + nPreview
	if !strings.HasPrefix(text[bodyEnd:], textFileClose) {
		return TextFile{}, 0, false
	}
	return TextFile{
		Num:     num,
		Bytes:   nBytes,
		Lines:   nLines,
		Name:    name,
		Path:    path,
		Preview: text[bodyStart:bodyEnd],
	}, bodyEnd + len(textFileClose), true
}

// ParseTextBlocks splits text losslessly in a single left-to-right pass into
// plain segments, valid <textref> blocks, and valid <textfile> blocks. Because
// both envelopes are scanned together, neither can ever be parsed from inside
// the other's opaque body or preview.
func ParseTextBlocks(text string) []TextBlockPart {
	if text == "" {
		return nil
	}
	hasRef := strings.Contains(text, textRefOpenPrefix)
	hasFile := strings.Contains(text, textFileOpenPrefix)
	if !hasRef && !hasFile {
		return []TextBlockPart{{Text: text}}
	}
	var parts []TextBlockPart
	appendPlain := func(s string) {
		if s == "" {
			return
		}
		if len(parts) > 0 && parts[len(parts)-1].TextRef == nil && parts[len(parts)-1].TextFile == nil {
			parts[len(parts)-1].Text += s
			return
		}
		parts = append(parts, TextBlockPart{Text: s})
	}
	pos := 0
	plainStart := 0
	for pos < len(text) {
		refIdx := -1
		if hasRef {
			refIdx = strings.Index(text[pos:], textRefOpenPrefix)
		}
		fileIdx := -1
		if hasFile {
			fileIdx = strings.Index(text[pos:], textFileOpenPrefix)
		}
		if refIdx < 0 && fileIdx < 0 {
			break
		}
		tryFile := false
		rel := refIdx
		if fileIdx >= 0 && (refIdx < 0 || fileIdx < refIdx) {
			rel = fileIdx
			tryFile = true
		}
		tagStart := pos + rel
		if tryFile {
			tf, consumed, ok := parseTextFileAt(text[tagStart:])
			if !ok {
				pos = tagStart + 1
				continue
			}
			appendPlain(text[plainStart:tagStart])
			f := tf
			parts = append(parts, TextBlockPart{Text: text[tagStart : tagStart+consumed], TextFile: &f})
			pos = tagStart + consumed
			plainStart = pos
		} else {
			ref, consumed, ok := parseTextRefAt(text[tagStart:])
			if !ok {
				pos = tagStart + 1
				continue
			}
			appendPlain(text[plainStart:tagStart])
			r := ref
			parts = append(parts, TextBlockPart{Text: text[tagStart : tagStart+consumed], TextRef: &r})
			pos = tagStart + consumed
			plainStart = pos
		}
	}
	appendPlain(text[plainStart:])
	return parts
}

// ParseTextFiles splits text losslessly into plain segments and valid
// length-framed <textfile> blocks, skipping over valid <textref> bodies as
// opaque plain text.
func ParseTextFiles(text string) []TextFilePart {
	if text == "" {
		return nil
	}
	if !strings.Contains(text, textFileOpenPrefix) {
		return []TextFilePart{{Text: text}}
	}
	blocks := ParseTextBlocks(text)
	var parts []TextFilePart
	appendPlain := func(s string) {
		if s == "" {
			return
		}
		if len(parts) > 0 && parts[len(parts)-1].TextFile == nil {
			parts[len(parts)-1].Text += s
			return
		}
		parts = append(parts, TextFilePart{Text: s})
	}
	for _, b := range blocks {
		if b.TextFile != nil {
			parts = append(parts, TextFilePart{Text: b.Text, TextFile: b.TextFile})
		} else {
			appendPlain(b.Text)
		}
	}
	return parts
}

// StripTextBlocks extracts all valid length-framed <textref> and <textfile>
// blocks from text in one pass, returning the remaining prose with separator
// blank lines around removed blocks tidied.
func StripTextBlocks(text string) (string, []TextRef, []TextFile) {
	return StripTextBlocksWhere(text, nil)
}

// StripTextBlocksWhere extracts all valid length-framed <textref> blocks and
// every <textfile> block accepted by acceptFile (all when nil); rejected
// <textfile> blocks remain verbatim in the returned prose.
func StripTextBlocksWhere(text string, acceptFile func(TextFile) bool) (string, []TextRef, []TextFile) {
	if !strings.Contains(text, textRefOpenPrefix) && !strings.Contains(text, textFileOpenPrefix) {
		return text, nil, nil
	}
	parts := ParseTextBlocks(text)
	var refs []TextRef
	var files []TextFile
	stripped := make([]bool, len(parts))
	for i, p := range parts {
		if p.TextRef != nil {
			refs = append(refs, *p.TextRef)
			stripped[i] = true
		} else if p.TextFile != nil && (acceptFile == nil || acceptFile(*p.TextFile)) {
			files = append(files, *p.TextFile)
			stripped[i] = true
		}
	}
	if len(refs) == 0 && len(files) == 0 {
		return text, nil, nil
	}
	var prose strings.Builder
	hadStripped := false
	for i, p := range parts {
		if stripped[i] {
			hadStripped = true
			continue
		}
		seg := p.Text
		prevBlock := i > 0 && stripped[i-1]
		nextBlock := i+1 < len(parts) && stripped[i+1]
		if prevBlock && nextBlock && strings.TrimSpace(seg) == "" {
			continue
		}
		if prevBlock {
			seg = trimLeadingBlockSep(seg)
		}
		if nextBlock {
			seg = trimTrailingBlockSep(seg)
		}
		if seg == "" {
			continue
		}
		if hadStripped && prose.Len() > 0 && !strings.HasSuffix(prose.String(), "\n") && !strings.HasPrefix(seg, "\n") {
			prose.WriteString("\n\n")
		}
		prose.WriteString(seg)
		hadStripped = false
	}
	return prose.String(), refs, files
}

// StripTextFiles extracts all valid length-framed <textfile> blocks from text
// (treating <textref> bodies as opaque plain text) and returns the remaining
// prose with separator blank lines around removed blocks tidied.
func StripTextFiles(text string) (string, []TextFile) {
	if !strings.Contains(text, textFileOpenPrefix) {
		return text, nil
	}
	parts := ParseTextFiles(text)
	var files []TextFile
	for _, p := range parts {
		if p.TextFile != nil {
			files = append(files, *p.TextFile)
		}
	}
	if len(files) == 0 {
		return text, nil
	}
	var prose strings.Builder
	for i, p := range parts {
		if p.TextFile != nil {
			continue
		}
		seg := p.Text
		prevFile := i > 0 && parts[i-1].TextFile != nil
		nextFile := i+1 < len(parts) && parts[i+1].TextFile != nil
		if prevFile && nextFile && strings.TrimSpace(seg) == "" {
			continue
		}
		if prevFile {
			seg = trimLeadingBlockSep(seg)
		}
		if nextFile {
			seg = trimTrailingBlockSep(seg)
		}
		if seg == "" {
			continue
		}
		if prose.Len() > 0 && !strings.HasSuffix(prose.String(), "\n") && !strings.HasPrefix(seg, "\n") {
			prose.WriteString("\n\n")
		}
		prose.WriteString(seg)
	}
	return prose.String(), files
}
