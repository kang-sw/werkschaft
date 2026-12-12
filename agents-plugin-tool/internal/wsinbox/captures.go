package wsinbox

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Capture is a transient view of the canonical message-text grammar:
//
//	<ws:capture path?="P" card="frame|image|window" rect="X,Y,WxH" raster="R" image?="N" lineage-state?="S">
//	<ws:dom untrusted="page-data" method="intersect|center" incomplete="true" items-truncated?="true" budget-truncated?="true">
//	<ws:context ancestors-truncated?="true">root &gt; leaf</ws:context>
//	<ws:center selector="SEL"/>
//	<ws:item selector="SEL">excerpt</ws:item>
//	</ws:dom>
//	<ws:note>note</ws:note>
//	</ws:capture>
//
// Lines use LF, without a trailing LF. Optional attributes are omitted, never
// reordered. Path is absolute and required except on window captures. Image
// exists iff raster is attached. LineageState exists except on image captures,
// and is ok iff DOM exists. DOM needs a center or 1..5 items, at most 6 context
// segments, 120 UTF-16 units per selector/segment, 80 per excerpt, and at most
// 2048 escaped UTF-8 bytes. Context, center, DOM and note may be omitted.
// Notes are outside DOM and may contain LF, never CR. Closed-set escaping and
// one-pass decoding, followed by byte-equal reserialization, define acceptance.
type Capture struct {
	Card         string      `json:"card"`
	Path         string      `json:"path,omitempty"`
	Rect         CaptureRect `json:"rect"`
	Raster       string      `json:"raster"`
	Image        *int        `json:"image"`
	LineageState *string     `json:"lineageState"`
	DOM          *CaptureDOM `json:"dom"`
	Note         string      `json:"note"`
}

type CaptureRect struct {
	X      int64 `json:"x"`
	Y      int64 `json:"y"`
	Width  int64 `json:"width"`
	Height int64 `json:"height"`
}

type CaptureDOM struct {
	Method             string        `json:"method"`
	Context            []string      `json:"context"`
	AncestorsTruncated bool          `json:"ancestorsTruncated"`
	Center             *string       `json:"center"`
	Items              []CaptureItem `json:"items"`
	ItemsTruncated     bool          `json:"itemsTruncated"`
	BudgetTruncated    bool          `json:"budgetTruncated"`
}

type CaptureItem struct {
	Selector string `json:"selector"`
	Text     string `json:"text"`
}

// CapturePart preserves original bytes. Opaque marks a failed candidate group;
// adjacent literal parts merge and inherit opacity so later renderers cannot
// interpret image markers or another envelope inside that failed group.
type CapturePart struct {
	Text    string
	Capture *Capture
	Opaque  bool
}

var (
	capturePathPattern    = regexp.MustCompile(`^(?:/|[A-Za-z]:[\\/]|\\\\)`)
	captureTagPrefix      = regexp.MustCompile(`^</?ws:capture(?:[^A-Za-z0-9_.:-]|$)`)
	captureOpenPattern    = regexp.MustCompile(`^<ws:capture(?: path="([^"<]*)")? card="([^"<]*)" rect="([0-9]+),([0-9]+),([0-9]+)x([0-9]+)" raster="([^"<]*)"(?: image="([0-9]+)")?(?: lineage-state="([^"<]*)")?>$`)
	captureDOMPattern     = regexp.MustCompile(`^<ws:dom untrusted="page-data" method="(intersect|center)" incomplete="true"( items-truncated="true")?( budget-truncated="true")?>$`)
	captureContextPattern = regexp.MustCompile(`^<ws:context( ancestors-truncated="true")?>([^<]*)</ws:context>$`)
	captureCenterPattern  = regexp.MustCompile(`^<ws:center selector="([^"<]*)"/>$`)
	captureItemPattern    = regexp.MustCompile(`^<ws:item selector="([^"<]*)">([^<]*)</ws:item>$`)
	captureEntityPattern  = regexp.MustCompile(`&(?:lt|gt|quot|amp);|&#91;`)
)

func captureEscape(s string, attr bool) string {
	s = mentionTextEscaper.Replace(s)
	if attr {
		s = strings.ReplaceAll(s, `"`, "&quot;")
	}
	return protectSelectionMarkers(s)
}

func captureDecode(s string) string {
	return captureEntityPattern.ReplaceAllStringFunc(s, func(e string) string {
		switch e {
		case "&lt;":
			return "<"
		case "&gt;":
			return ">"
		case "&quot;":
			return `"`
		case "&amp;":
			return "&"
		default:
			return "["
		}
	})
}

func captureUnits(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

func captureControl(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

func captureSegment(s string) bool {
	return s != "" && utf8.ValidString(s) && captureUnits(s) <= 120 &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || captureControl(r) }) < 0
}

func captureSelector(s string) bool {
	if captureUnits(s) > 120 {
		return false
	}
	for _, segment := range strings.Split(s, " > ") {
		if !captureSegment(segment) {
			return false
		}
	}
	return true
}

func captureDOMBlock(d CaptureDOM) (string, error) {
	fail := func() (string, error) { return "", fmt.Errorf("%w: malformed capture DOM", ErrInvalid) }
	if (d.Method != "intersect" && d.Method != "center") || len(d.Context) > 6 ||
		len(d.Items) > 5 || (len(d.Items) == 0 && d.Center == nil) ||
		(d.AncestorsTruncated && len(d.Context) == 0) {
		// The ancestor flag belongs to context, so cannot be represented
		// when the context itself is omitted.
		return fail()
	}
	open := `<ws:dom untrusted="page-data" method="` + d.Method + `" incomplete="true"`
	if d.ItemsTruncated {
		open += ` items-truncated="true"`
	}
	if d.BudgetTruncated {
		open += ` budget-truncated="true"`
	}
	lines := []string{open + ">"}
	if len(d.Context) > 0 {
		for _, segment := range d.Context {
			if !captureSegment(segment) {
				return fail()
			}
		}
		tag := "<ws:context"
		if d.AncestorsTruncated {
			tag += ` ancestors-truncated="true"`
		}
		lines = append(lines, tag+">"+captureEscape(strings.Join(d.Context, " > "), false)+"</ws:context>")
	}
	if d.Center != nil {
		if !captureSelector(*d.Center) {
			return fail()
		}
		lines = append(lines, `<ws:center selector="`+captureEscape(*d.Center, true)+`"/>`)
	}
	for _, item := range d.Items {
		if !captureSelector(item.Selector) || !utf8.ValidString(item.Text) || captureUnits(item.Text) > 80 ||
			strings.IndexFunc(item.Text, captureControl) >= 0 {
			return fail()
		}
		lines = append(lines, `<ws:item selector="`+captureEscape(item.Selector, true)+`">`+captureEscape(item.Text, false)+"</ws:item>")
	}
	block := strings.Join(append(lines, "</ws:dom>"), "\n")
	if len(block) > 2048 {
		return fail()
	}
	return block, nil
}

// CaptureBlock validates every field and serializes in the fixed canonical
// order. It never trims input or silently repairs an invalid stored projection.
func CaptureBlock(c Capture) (string, error) {
	fail := func() (string, error) { return "", fmt.Errorf("%w: malformed capture", ErrInvalid) }
	if c.Card != "frame" && c.Card != "image" && c.Card != "window" {
		return fail()
	}
	if c.Card == "window" {
		if c.Path != "" || (c.Raster != "attached" && c.Raster != "image-removed") {
			return fail()
		}
	} else if !utf8.ValidString(c.Path) || !capturePathPattern.MatchString(c.Path) || captureUnits(c.Path) > 4096 ||
		strings.IndexFunc(c.Path, captureControl) >= 0 {
		return fail()
	}
	const max = 9007199254740991
	if c.Rect.X < 0 || c.Rect.Y < 0 || c.Rect.Width < 1 || c.Rect.Height < 1 ||
		c.Rect.X > max || c.Rect.Y > max || c.Rect.Width > max || c.Rect.Height > max {
		return fail()
	}
	switch c.Raster {
	case "attached", "older-shell", "secondary-window", "unavailable", "capture-failed", "image-removed":
	default:
		return fail()
	}
	if (c.Raster == "attached") != (c.Image != nil) || (c.Image != nil && (*c.Image < 1 || *c.Image > 999999)) {
		return fail()
	}
	if c.Card == "image" {
		if c.LineageState != nil || c.DOM != nil {
			return fail()
		}
	} else {
		if c.LineageState == nil {
			return fail()
		}
		switch *c.LineageState {
		case "ok", "empty", "timeout", "unavailable":
		default:
			return fail()
		}
		if (*c.LineageState == "ok") != (c.DOM != nil) {
			return fail()
		}
	}
	if !utf8.ValidString(c.Note) || strings.ContainsRune(c.Note, '\r') {
		return fail()
	}
	open := "<ws:capture"
	if c.Path != "" {
		open += ` path="` + captureEscape(c.Path, true) + `"`
	}
	open += fmt.Sprintf(` card="%s" rect="%d,%d,%dx%d" raster="%s"`, c.Card, c.Rect.X, c.Rect.Y, c.Rect.Width, c.Rect.Height, c.Raster)
	if c.Image != nil {
		open += fmt.Sprintf(` image="%d"`, *c.Image)
	}
	if c.LineageState != nil {
		open += ` lineage-state="` + *c.LineageState + `"`
	}
	lines := []string{open + ">"}
	if c.DOM != nil {
		block, err := captureDOMBlock(*c.DOM)
		if err != nil {
			return "", err
		}
		lines = append(lines, block)
	}
	if c.Note != "" {
		lines = append(lines, "<ws:note>"+captureEscape(c.Note, false)+"</ws:note>")
	}
	return strings.Join(append(lines, "</ws:capture>"), "\n"), nil
}

func parseCapture(raw string) *Capture {
	openEnd := strings.IndexByte(raw, '\n')
	if openEnd < 0 || !strings.HasSuffix(raw, "\n</ws:capture>") {
		return nil
	}
	m := captureOpenPattern.FindStringSubmatch(raw[:openEnd])
	if m == nil {
		return nil
	}
	c := Capture{Card: m[2], Path: captureDecode(m[1]), Raster: m[7]}
	nums := []*int64{&c.Rect.X, &c.Rect.Y, &c.Rect.Width, &c.Rect.Height}
	for i, dest := range nums {
		n, err := strconv.ParseInt(m[i+3], 10, 64)
		if err != nil {
			return nil
		}
		*dest = n
	}
	if m[8] != "" {
		n, err := strconv.Atoi(m[8])
		if err != nil {
			return nil
		}
		c.Image = &n
	}
	if m[9] != "" {
		c.LineageState = &m[9]
	}
	body := raw[openEnd+1 : len(raw)-len("</ws:capture>")]
	if strings.HasPrefix(body, "<ws:dom ") {
		end := strings.Index(body, "\n</ws:dom>\n")
		if end < 0 {
			return nil
		}
		lines := strings.Split(body[:end], "\n")
		dm := captureDOMPattern.FindStringSubmatch(lines[0])
		if dm == nil {
			return nil
		}
		d := &CaptureDOM{Method: dm[1], ItemsTruncated: dm[2] != "", BudgetTruncated: dm[3] != "", Context: []string{}, Items: []CaptureItem{}}
		pos := 1
		if pos < len(lines) {
			if cm := captureContextPattern.FindStringSubmatch(lines[pos]); cm != nil {
				d.Context = strings.Split(captureDecode(cm[2]), " > ")
				d.AncestorsTruncated = cm[1] != ""
				pos++
			}
		}
		if pos < len(lines) {
			if cm := captureCenterPattern.FindStringSubmatch(lines[pos]); cm != nil {
				center := captureDecode(cm[1])
				d.Center = &center
				pos++
			}
		}
		for ; pos < len(lines); pos++ {
			im := captureItemPattern.FindStringSubmatch(lines[pos])
			if im == nil {
				return nil
			}
			d.Items = append(d.Items, CaptureItem{Selector: captureDecode(im[1]), Text: captureDecode(im[2])})
		}
		c.DOM = d
		body = body[end+len("\n</ws:dom>\n"):]
	}
	if body != "" {
		if !strings.HasPrefix(body, "<ws:note>") || !strings.HasSuffix(body, "</ws:note>\n") {
			return nil
		}
		note := body[len("<ws:note>") : len(body)-len("</ws:note>\n")]
		if strings.ContainsRune(note, '<') {
			return nil
		}
		c.Note = captureDecode(note)
	}
	block, err := CaptureBlock(c)
	if err != nil || block != raw {
		return nil
	}
	return &c
}

// ParseCaptures splits line-delimited canonical captures. Failed/nested groups
// stay literal as a whole. Comments, CDATA, PI and quoted attributes are opaque;
// other declarations abort lexing. Call on plain parts after ParseSelections.
func ParseCaptures(text string) []CapturePart {
	var parts []CapturePart
	appendPart := func(raw string, c *Capture, opaque bool) {
		if raw == "" {
			return
		}
		if c == nil && len(parts) > 0 && parts[len(parts)-1].Capture == nil {
			p := &parts[len(parts)-1]
			p.Text += raw
			p.Opaque = p.Opaque || opaque
		} else {
			parts = append(parts, CapturePart{Text: raw, Capture: c, Opaque: opaque})
		}
	}
	tags := envelopeTags(text, captureTagPrefix)
	last := 0
	for i := 0; i < len(tags); i++ {
		start := tags[i][0]
		if text[start+1] == '/' {
			continue
		}
		appendPart(text[last:start], nil, false)
		depth, end := 1, len(text)
		nested := false
		for i++; i < len(tags); i++ {
			if text[tags[i][0]+1] == '/' {
				depth--
			} else {
				depth++
				nested = true
			}
			if depth == 0 {
				end = tags[i][1]
				break
			}
		}
		raw := text[start:end]
		var c *Capture
		if !nested && (start == 0 || text[start-1] == '\n') && (end == len(text) || text[end] == '\n') {
			c = parseCapture(raw)
		}
		appendPart(raw, c, c == nil)
		last = end
	}
	appendPart(text[last:], nil, false)
	return parts
}
