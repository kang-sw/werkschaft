package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

func readDashboardSource(read func(string) ([]byte, error), name string) ([]byte, error) {
	var files []string
	switch name {
	case "dashboard.js":
		files = dashboardScriptFiles
	case "dashboard.css":
		files = dashboardStyleFiles
	case "tracker.css":
		files = trackerStyleFiles
	case "tracker.js":
		files = trackerScriptFiles
	case "usage.css":
		files = usageStyleFiles
	case "rail.js":
		files = railScriptFiles
	case "usage.js":
		files = usageScriptFiles
	case "cards.js":
		files = cardsScriptFiles
	case "preview.js":
		files = previewScriptFiles
	case "files.js":
		files = filesScriptFiles
	case "dashboard-companion.js":
		files = companionScriptFiles
	case "dashboard-companion.css":
		files = companionStyleFiles
	default:
		return read(name)
	}
	var source bytes.Buffer
	for _, file := range files {
		raw, err := read(file)
		if err != nil {
			return nil, err
		}
		source.Write(raw)
	}
	return source.Bytes(), nil
}

type scriptFileRange struct {
	File       string `json:"file"`
	StartChar  int    `json:"startChar"`
	EndChar    int    `json:"endChar"`
	StartLine  int    `json:"startLine"`
	EndLine    int    `json:"endLine"`
	LineStarts []int  `json:"-"`
	LineDeltas string `json:"lineDeltas"`
}

type scriptSourceMapData struct {
	MapID            string                       `json:"mapId,omitempty"`
	BundleHash       string                       `json:"bundleHash"`
	InlineHash       string                       `json:"inlineHash"`
	InlineScriptFile string                       `json:"inlineScriptFile"`
	InlineFiles      []scriptFileRange            `json:"inlineFiles,omitempty"`
	ScriptFile       string                       `json:"scriptFile,omitempty"`
	FrameScriptFile  string                       `json:"frameScriptFile,omitempty"`
	TermFile         string                       `json:"termFile,omitempty"`
	WebFile          string                       `json:"webFile,omitempty"`
	SelectFile       string                       `json:"selectFile,omitempty"`
	TotalChars       int                          `json:"totalChars"`
	TotalLines       int                          `json:"totalLines"`
	Files            []scriptFileRange            `json:"files"`
	FrameFiles       []scriptFileRange            `json:"frameFiles,omitempty"`
	ResourceFiles    map[string][]scriptFileRange `json:"resourceFiles,omitempty"`
}

type scriptPart struct {
	file      string
	content   string
	generated bool
	// wb marks fragments that originated in the whiteboard form or viewer
	// part sets. It travels with the part through frame assembly so the
	// captured span can qualify the file for inspection-bundle consumers
	// without relying on frame group positions.
	wb bool
}

// framePartSpan is one ordered fragment of the retained frame script body:
// file is the source-map alias for the fragment (empty for wrappers and
// separators), start/end are Go byte offsets into the retained frame body
// (not UTF-16 source-map character offsets), generated mirrors
// scriptPart.generated, and wb mirrors scriptPart.wb.
type framePartSpan struct {
	file      string
	start     int
	end       int
	generated bool
	wb        bool
}

// captureFrameSpans records Go byte ranges over the concatenation of parts
// in order. It copies no body bytes.
func captureFrameSpans(parts []scriptPart) []framePartSpan {
	spans := make([]framePartSpan, len(parts))
	off := 0
	for i, part := range parts {
		spans[i] = framePartSpan{file: part.file, start: off, end: off + len(part.content), generated: part.generated, wb: part.wb}
		off += len(part.content)
	}
	return spans
}

// frameInspectionParts rehydrates the ordered frame fragments from the
// captured spans over the retained frame body. Slicing the retained string
// shares its bytes; no body copy and no source re-read is performed.
func (a *dashboardAssets) frameInspectionParts() []scriptPart {
	if a == nil || len(a.frameSpans) == 0 {
		return nil
	}
	body := a.files[a.data.FrameScriptFile].body
	parts := make([]scriptPart, len(a.frameSpans))
	for i, span := range a.frameSpans {
		start, end := span.start, span.end
		if start < 0 {
			start = 0
		}
		if start > len(body) {
			start = len(body)
		}
		if end < start {
			end = start
		}
		if end > len(body) {
			end = len(body)
		}
		parts[i] = scriptPart{file: span.file, content: body[start:end], generated: span.generated, wb: span.wb}
	}
	return parts
}

func assembleScriptParts(parts []scriptPart) ([]byte, []scriptFileRange, int, int) {
	var source bytes.Buffer
	ranges := make([]scriptFileRange, 0, len(parts))
	charPos := 0
	lineNum := 1
	for _, part := range parts {
		startChar := charPos
		startLine := lineNum
		lineStarts := []int{0}
		for _, r := range part.content {
			n := utf16.RuneLen(r)
			if n < 0 {
				n = 1
			}
			charPos += n
			if r == '\n' {
				lineStarts = append(lineStarts, charPos-startChar)
				lineNum++
			}
		}
		if part.file != "" && charPos > startChar {
			endLine := lineNum
			if len(part.content) > 0 && part.content[len(part.content)-1] == '\n' && endLine > startLine {
				endLine--
			}
			ranges = append(ranges, scriptFileRange{
				File:       part.file,
				StartChar:  startChar,
				EndChar:    charPos,
				StartLine:  startLine,
				EndLine:    endLine,
				LineStarts: lineStarts,
				LineDeltas: lineStartDeltas(lineStarts),
			})
		}
		source.WriteString(part.content)
	}
	totalLines := lineNum
	b := source.Bytes()
	if len(b) == 0 {
		totalLines = 0
	} else if b[len(b)-1] == '\n' && totalLines > 1 {
		totalLines--
	}
	return b, ranges, charPos, totalLines
}

func readNamedScriptParts(read func(string) ([]byte, error), names []string, sep string) ([]scriptPart, string, error) {
	parts := make([]scriptPart, 0, len(names)*2)
	var buf strings.Builder
	for _, name := range names {
		raw, err := read(name)
		if err != nil {
			return nil, "", err
		}
		if len(raw) == 0 {
			continue
		}
		if buf.Len() > 0 && sep != "" {
			parts = append(parts, scriptPart{content: sep})
			buf.WriteString(sep)
		}
		s := string(raw)
		parts = append(parts, scriptPart{file: name, content: s})
		buf.WriteString(s)
	}
	return parts, buf.String(), nil
}

// assembleDashboardScripts joins dashboardScriptFiles without separators while
// computing exact UTF-16 character and 1-based line spans for each fragment.
func assembleDashboardScripts(read func(string) ([]byte, error)) ([]byte, scriptSourceMapData, error) {
	parts, _, err := readNamedScriptParts(read, dashboardScriptFiles, "")
	if err != nil {
		return nil, scriptSourceMapData{}, err
	}
	b, ranges, totalChars, totalLines := assembleScriptParts(parts)
	// HTML parsing normalizes CRLF/CR in inline script text. Index the actual
	// inline source separately and give it a unique sourceURL (never the page URL).
	bundleHash := scriptHash(b)
	inlineHash := bundleHash
	var inlineRanges []scriptFileRange
	// LF-only bundles use the external index and identity as-is. Rebuilding
	// every line table for identical inline bytes doubles dev rebuild work.
	if bytes.IndexByte(b, '\r') >= 0 {
		inline, ranges, _, _ := assembleScriptParts(normalizeInlineParts(parts))
		inlineHash = scriptHash(inline)
		inlineRanges = ranges
	}
	return b, scriptSourceMapData{
		BundleHash:       bundleHash,
		InlineHash:       inlineHash,
		InlineScriptFile: "dashboard-inline-" + inlineHash[:24] + ".js",
		InlineFiles:      inlineRanges,
		TotalChars:       totalChars,
		TotalLines:       totalLines,
		Files:            ranges,
	}, nil
}

// Source line lengths are small; base36 deltas keep the served metadata
// compact. The browser decodes once, lazily, only when exporting a location.
func lineStartDeltas(starts []int) string {
	var out strings.Builder
	for i := 1; i < len(starts); i++ {
		if i > 1 {
			out.WriteByte(',')
		}
		out.WriteString(strconv.FormatInt(int64(starts[i]-starts[i-1]), 36))
	}
	return out.String()
}

func scriptHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var inlineOriginHost = regexp.MustCompile(`^([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]+)?$`)

// withInlineOrigin keeps the cached bytes host-neutral. Chromium suppresses
// LoAF script attribution for a relative sourceURL; only a validated absolute
// origin can identify this inline bundle. Callers without a request origin
// retain ordinary inline execution and are honestly reported as unmapped.
func (d pageAssetsData) withInlineOrigin(origins ...string) pageAssetsData {
	if len(origins) == 0 {
		return d
	}
	u, err := url.Parse(origins[0])
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return d
	}
	if !inlineOriginHost.MatchString(u.Host) {
		return d
	}
	host := strings.ToLower(u.Host)
	if u.Scheme == "http" {
		host = strings.TrimSuffix(host, ":80")
	} else {
		host = strings.TrimSuffix(host, ":443")
	}
	d.InlineSourceURL = template.JS("\n//# sourceURL=" + u.Scheme + "://" + host + "/s/" + d.InlineScriptFile + "\n")
	return d
}

// Preserve HTML's CRLF folding even when the pair spans source fragments.
func normalizeInlineParts(parts []scriptPart) []scriptPart {
	out := make([]scriptPart, len(parts))
	previousCR := false
	for i, part := range parts {
		body := normalizeInlineScript(part.content)
		if previousCR && strings.HasPrefix(part.content, "\n") {
			body = strings.TrimPrefix(body, "\n")
		}
		out[i] = scriptPart{file: part.file, content: body}
		if len(part.content) > 0 {
			previousCR = strings.HasSuffix(part.content, "\r")
		}
	}
	return out
}

func normalizeInlineScript(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}
