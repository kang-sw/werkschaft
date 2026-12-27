package mcp

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscodeindex"
)

// fs_symbol_format.go renders one fsSymbolPage, the code.symbols
// reply, as grouped text (YAML frontmatter, @path groups, footer) or as
// interned tabular JSON.
//
// Rows keep the page's combined order (Tier 1, then Tier 2, then Tier 3).
// Text groups only adjacent rows of one path and tier, so the rows a reply
// shows are always a prefix of the page: a reply cut at the direct text
// budget continues at offset+shown and never skips or repeats a row.
//
// A Tier 3 row is one text hit: Start (and End) is its one-based line and
// Sig is the line's text. Kind may be empty.
//
// A Tier 1 or 2 row of a usage or zone kind (wscodeindex.UsageKind) is one
// classified match: Sig is its line and QName the callee or target
// identifier. Text shows the line, never an owner prefix, tagged with its
// kind; a possible_call row's [syntactic-call] or [possible-call] meta tag
// names it instead.

const (
	fsSymbolTierConfirmed = 1
	fsSymbolTierPossible  = 2
	fsSymbolTierText      = 3

	// fsSymbolJSONFieldBytes cuts one direct JSON string field, as direct
	// raw fs.grep JSON cuts a line.
	fsSymbolJSONFieldBytes = 4096
	// fsSymbolJSONBudget bounds a whole direct JSON reply (F2): rows are
	// kept whole until the next would pass it. Four direct text budgets
	// (16 KiB) hold a default 20-row page of long signatures, and typically a
	// 100-row outline, while interned JSON stays far below the 100-700 KB
	// replies an unbounded page produced. A reply always shows at least one
	// row, so it exceeds the budget only when its first row alone does
	// (string fields cut at fsSymbolJSONFieldBytes bound such a row).
	fsSymbolJSONBudget = 4 * fsResultBudget
	// Direct text frontmatter bounds. With fsLineBytes row and header cuts
	// they leave room for at least one row in fsResultBudget.
	fsSymbolQueryBytes  = 256
	fsSymbolScalarBytes = 24
	fsSymbolMaxKinds    = 8
	fsSymbolNoteBytes   = 256
	fsSymbolNotesBytes  = 1024
	fsSymbolMetaBytes   = 64
	// fsSymbolTightBytes is the cut a first row falls back to when it does
	// not fit at fsLineBytes, so a direct reply always shows a row.
	fsSymbolTightBytes = 128
	// fsSymbolSlack covers the frontmatter and footer growth between the
	// estimate and the final reply; a final pass enforces the budget.
	fsSymbolSlack = 64

	fsSymbolTip = "body: fs.read(path, offset: start-1, limit: end-start+1); raw text: fs.grep"
)

// fsSymbolNarrowing names symbol mode's narrowing arguments for a ws/do
// fail-closed reply.
const fsSymbolNarrowing = `limit/offset, or a narrower pattern, path or glob`

// fsSymbolCols names the JSON row columns.
var fsSymbolCols = []string{"fi", "s", "e", "k", "t", "qname", "sig"}

// formatFSSymbolPage renders page as text or JSON within lim. Direct text
// stays within fsResultBudget, cutting long lines and stopping at a row
// boundary with next_offset at the first unshown row. Inside ws/do nothing
// is cut and a reply over the CallBudget ceiling fails closed; direct JSON
// is bounded by the page and cuts long fields.
func formatFSSymbolPage(page fsSymbolPage, jsonFormat bool, lim fsLimits) (string, error) {
	if jsonFormat {
		return formatFSSymbolJSON(page, lim)
	}
	return formatFSSymbolText(page, lim)
}

// fsSymbolNotes is the page's notes plus a degradation notice, never nil.
func fsSymbolNotes(page fsSymbolPage) []string {
	notes := make([]string, 0, len(page.Result.Notes)+1)
	if status := page.Result.Status; status != "" {
		what := "definitions"
		if page.Usage {
			what = "classified rows"
			if slices.ContainsFunc(page.Query.Kinds, func(k string) bool { return fsSymbolKindValues[k] }) {
				what = "definitions or classified rows"
			}
		}
		notes = append(notes, fmt.Sprintf("code index %s: %s may be missing; text matches are the fallback", status, what))
	}
	return append(notes, page.Result.Notes...)
}

func fsSymbolTier(tier int) int {
	switch tier {
	case fsSymbolTierConfirmed, fsSymbolTierPossible:
		return tier
	}
	return fsSymbolTierText
}

func fsSymbolTierLabel(tier int) string {
	switch fsSymbolTier(tier) {
	case fsSymbolTierConfirmed:
		return "confirmed"
	case fsSymbolTierPossible:
		return "possible"
	}
	return "text"
}

// fsSymbolOffset is the page's first combined index.
func fsSymbolOffset(page fsSymbolPage) int { return max(0, page.Query.Offset) }

type fsSymbolJSONCounts struct {
	Confirmed  int  `json:"confirmed"`
	Exact      int  `json:"exact"`
	Candidates int  `json:"candidates"`
	Text       *int `json:"text,omitempty"`
}

type fsSymbolJSONResult struct {
	Counts      fsSymbolJSONCounts        `json:"counts"`
	Files       []string                  `json:"files"`
	Cols        []string                  `json:"cols"`
	Rows        [][]any                   `json:"rows"`
	Meta        map[string]map[string]any `json:"meta,omitempty"`
	NextOffset  int                       `json:"next_offset,omitempty"`
	TextCounted bool                      `json:"text_counted"`
	IndexStatus string                    `json:"index_status,omitempty"`
	Notes       []string                  `json:"notes"`
}

// fsSymbolNoteJSONCut leads the note of a direct JSON reply cut at
// fsSymbolJSONBudget; the note goes on with the budget, the rows shown and
// the offset to continue at (also next_offset).
const fsSymbolNoteJSONCut = "direct JSON reply cut at whole rows"

// formatFSSymbolJSON renders page as interned JSON. Inside ws/do every row
// is kept whole and lim.fit fails an oversized reply closed. A direct reply
// keeps the longest row prefix (at least one row) that fits
// fsSymbolJSONBudget, with next_offset at the first unshown row and a
// fsSymbolNoteJSONCut note ((9121)); files and meta then reference only
// the shown rows.
func formatFSSymbolJSON(page fsSymbolPage, lim fsLimits) (string, error) {
	rows := len(page.Result.Rows)
	data, err := fsSymbolJSONRender(page, lim, rows)
	if err != nil {
		return "", err
	}
	if lim.inDo || len(data) <= fsSymbolJSONBudget || rows <= 1 {
		return lim.fit("code.symbols", string(data), fsSymbolNarrowing)
	}
	// The reply grows with each shown row, so the largest prefix that fits
	// is found by bisection over [1, rows).
	lo, hi := 1, rows-1
	best := []byte(nil)
	for lo <= hi {
		mid := (lo + hi) / 2
		cand, err := fsSymbolJSONRender(page, lim, mid)
		if err != nil {
			return "", err
		}
		if len(cand) <= fsSymbolJSONBudget {
			best, lo = cand, mid+1
		} else {
			hi = mid - 1
		}
	}
	if best == nil {
		if best, err = fsSymbolJSONRender(page, lim, 1); err != nil {
			return "", err
		}
	}
	return string(best), nil
}

// fsSymbolJSONRender marshals the reply showing the page's first shown
// rows; shown below the page's row count marks a budget cut.
func fsSymbolJSONRender(page fsSymbolPage, lim fsLimits, shown int) ([]byte, error) {
	res := page.Result
	total := len(res.Rows)
	out := fsSymbolJSONResult{
		Counts:      fsSymbolJSONCounts{Confirmed: res.Confirmed, Exact: res.Exact, Candidates: res.Candidates},
		Files:       []string{},
		Cols:        fsSymbolCols,
		Rows:        make([][]any, 0, shown),
		NextOffset:  max(0, res.NextOffset),
		TextCounted: page.TextCounted,
		IndexStatus: res.Status,
		Notes:       fsSymbolNotes(page),
	}
	if page.TextCounted {
		text := page.TextCount
		out.Counts.Text = &text
	}
	fileIndex := map[string]int{}
	cut := false
	field := func(s string) string {
		if lim.inDo || len(s) <= fsSymbolJSONFieldBytes {
			return s
		}
		cut = true
		return fsSymbolCut(s, fsSymbolJSONFieldBytes)
	}
	for i, r := range res.Rows[:shown] {
		fi, ok := fileIndex[r.Path]
		if !ok {
			fi = len(out.Files)
			fileIndex[r.Path] = fi
			out.Files = append(out.Files, field(r.Path))
		}
		tier := fsSymbolTier(r.Tier)
		kind := r.Kind
		if kind == "" && tier == fsSymbolTierText {
			kind = "text"
		}
		end := max(r.End, r.Start)
		out.Rows = append(out.Rows, []any{fi, r.Start, end, field(kind), tier, field(r.QName), field(r.Sig)})
		meta := r.Meta
		if page.Query.Pattern == "" {
			meta = fsSymbolOutlineMeta(meta)
		}
		if len(meta) > 0 {
			if out.Meta == nil {
				out.Meta = map[string]map[string]any{}
			}
			out.Meta[strconv.Itoa(i)] = meta
		}
	}
	if cut {
		out.Notes = append(out.Notes, fmt.Sprintf("long fields cut at %d bytes on a UTF-8 rune boundary; use ws/do for full text", fsSymbolJSONFieldBytes))
	}
	if shown < total {
		out.NextOffset = fsSymbolOffset(page) + shown
		out.Notes = append(out.Notes, fmt.Sprintf("%s within the %d-byte budget after %d of %d rows; continue with offset=%d, or use ws/do",
			fsSymbolNoteJSONCut, fsSymbolJSONBudget, shown, total, out.NextOffset))
	}
	return json.Marshal(out)
}

// fsSymbolOutlineMeta is meta without the member preview, which outline
// replies omit; meta itself is not modified.
func fsSymbolOutlineMeta(meta map[string]any) map[string]any {
	if _, ok := meta["fields"]; !ok {
		return meta
	}
	out := maps.Clone(meta)
	delete(out, "fields")
	return out
}

// fsSymbolTextState carries the grouping context between rendered rows.
type fsSymbolTextState struct {
	started bool
	tier    int
	path    string
	owner   string
	// outline omits the member preview lines.
	outline bool
}

// chunk renders r's lines: a tier section line when the tier changes, an
// @path header when the group changes, and the row. n > 0 cuts each line
// at n bytes.
func (st *fsSymbolTextState) chunk(r wscodeindex.Row, n int) string {
	var b strings.Builder
	tier := fsSymbolTier(r.Tier)
	section := !st.started || tier != st.tier
	if section && (st.started || tier != fsSymbolTierConfirmed) {
		b.WriteString("-- " + fsSymbolTierLabel(tier) + " --\n")
	}
	if section || r.Path != st.path {
		b.WriteString(fsSymbolCut("@"+fsSymbolPathText(r.Path), n) + "\n")
		st.owner = ""
	}
	st.started, st.tier, st.path = true, tier, r.Path
	if tier == fsSymbolTierText {
		st.owner = ""
		b.WriteString(fsSymbolCut(fmt.Sprintf("  %d: %s", r.Start, fsSymbolEscape(r.Sig)), n) + "\n")
		return b.String()
	}
	if wscodeindex.UsageKind(r.Kind) {
		st.owner = ""
		text := r.Sig
		if text == "" {
			text = r.QName
		}
		line := fmt.Sprintf("  %d-%d  %s  [%s]", r.Start, max(r.End, r.Start), fsSymbolEscape(text), fsSymbolUsageTags(r, n))
		b.WriteString(fsSymbolCut(line, n) + "\n")
		return b.String()
	}
	line := fmt.Sprintf("  %d-%d  %s", r.Start, max(r.End, r.Start), st.display(r))
	if tags := fsSymbolMetaTags(r.Meta, n); tags != "" {
		line += "  [" + tags + "]"
	}
	b.WriteString(fsSymbolCut(line, n) + "\n")
	// The preview shares the row's chunk, so paging keeps both or neither.
	if fields, ok := r.Meta["fields"].(string); ok && fields != "" && !st.outline {
		b.WriteString(fsSymbolCut("    fields: "+fsSymbolEscape(fields), n) + "\n")
	}
	return b.String()
}

// display is r's escaped signature with its owner shown once per run: a
// signature that already names the qualified name stands alone, the first
// member of an owner is prefixed "Owner::", and later adjacent members of
// the same owner continue with "-::".
func (st *fsSymbolTextState) display(r wscodeindex.Row) string {
	text := r.Sig
	if text == "" {
		text = r.QName
	}
	if text == "" {
		text = r.Name
	}
	owner, leaf := fsSymbolOwner(r.QName)
	if r.Name != "" {
		leaf = r.Name
	}
	sep := ":: "
	if leaf != "" && strings.HasPrefix(text, leaf) {
		sep = "::"
	}
	switch {
	case owner == "":
		st.owner = ""
	case strings.Contains(text, r.QName):
		st.owner = owner
	case owner == st.owner:
		text = "-" + sep + text
	default:
		st.owner = owner
		text = owner + sep + text
	}
	return fsSymbolEscape(text)
}

// fsSymbolUsageTags is a usage or zone row's tag list: its kind, then its
// meta tags, except that a possible_call row's meta tag alone
// ([syntactic-call] or [possible-call]) already names it.
func fsSymbolUsageTags(r wscodeindex.Row, n int) string {
	tags := fsSymbolMetaTags(r.Meta, n)
	if r.Kind == wscodeindex.KindPossibleCall && tags != "" {
		return tags
	}
	if tags == "" {
		return r.Kind
	}
	return r.Kind + " " + tags
}

// fsSymbolOwner splits a "::"-qualified name into owner and leaf.
func fsSymbolOwner(qname string) (string, string) {
	if i := strings.LastIndex(qname, "::"); i > 0 {
		return qname[:i], qname[i+2:]
	}
	return "", qname
}

// fsSymbolMetaTags renders meta as sorted language-neutral tags: a true
// flag as its key, doc_lines as doc:NL, other scalars as key:value.
func fsSymbolMetaTags(meta map[string]any, n int) string {
	if len(meta) == 0 {
		return ""
	}
	keys := make([]string, 0, len(meta))
	for k := range meta {
		if k == "fields" {
			continue // rendered on its own line
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	tags := make([]string, 0, len(keys))
	for _, k := range keys {
		key := fsSymbolEscape(k)
		var tag string
		switch v := meta[k].(type) {
		case bool:
			if !v {
				continue
			}
			tag = key
		case float64:
			num := strconv.FormatFloat(v, 'f', -1, 64)
			if k == "doc_lines" {
				tag = "doc:" + num + "L"
			} else {
				tag = key + ":" + num
			}
		case int:
			if k == "doc_lines" {
				tag = fmt.Sprintf("doc:%dL", v)
			} else {
				tag = fmt.Sprintf("%s:%d", key, v)
			}
		case string:
			tag = key + ":" + fsSymbolEscape(v)
		default:
			continue
		}
		if n > 0 {
			tag = fsSymbolCut(tag, fsSymbolMetaBytes)
		}
		tags = append(tags, tag)
	}
	return strings.Join(tags, " ")
}

// fsSymbolTextLayout holds a direct or ws/do text reply's parts.
type fsSymbolTextLayout struct {
	page   fsSymbolPage
	lim    fsLimits
	notes  []string
	chunks []string
	// tiers[i] is the tier of row i.
	tiers []int
}

func formatFSSymbolText(page fsSymbolPage, lim fsLimits) (string, error) {
	rows := page.Result.Rows
	l := fsSymbolTextLayout{page: page, lim: lim, notes: fsSymbolNotes(page)}
	l.tiers = make([]int, len(rows))
	for i, r := range rows {
		l.tiers[i] = fsSymbolTier(r.Tier)
	}
	st := fsSymbolTextState{outline: page.Query.Pattern == ""}
	if lim.inDo {
		for _, r := range rows {
			l.chunks = append(l.chunks, st.chunk(r, 0))
		}
		return lim.fit("code.symbols", l.render(len(rows)), fsSymbolNarrowing)
	}
	// Estimate the fixed parts at their largest, then add whole rows.
	offset := fsSymbolOffset(page)
	fixed := len(l.frontmatter(len(rows), offset+len(rows), true)) + len(l.footer(0)) + fsTruncNote + fsSymbolSlack
	used := 0
	for _, r := range rows {
		prev := st
		c := st.chunk(r, fsLineBytes)
		if fixed+used+len(c) > fsResultBudget && len(l.chunks) == 0 {
			st = prev
			c = st.chunk(r, fsSymbolTightBytes)
		}
		if fixed+used+len(c) > fsResultBudget {
			break
		}
		used += len(c)
		l.chunks = append(l.chunks, c)
	}
	shown := len(l.chunks)
	text := l.render(shown)
	for len(text) > fsResultBudget && shown > 0 {
		shown--
		text = l.render(shown)
	}
	return text, nil
}

// render assembles the reply showing the first shown rows.
func (l *fsSymbolTextLayout) render(shown int) string {
	rows := len(l.page.Result.Rows)
	offset := fsSymbolOffset(l.page)
	truncated := shown < rows
	next := max(0, l.page.Result.NextOffset)
	if truncated {
		next = offset + shown
	}
	var b strings.Builder
	b.WriteString(l.frontmatter(shown, next, false))
	for _, c := range l.chunks[:shown] {
		b.WriteString(c)
	}
	if rows == 0 {
		if l.page.EmptyMessage != "" {
			b.WriteString(l.page.EmptyMessage + "\n")
		} else {
			b.WriteString("no matches.\n")
		}
	}
	b.WriteString(l.footer(shown))
	if truncated {
		fmt.Fprintf(&b, "[truncated at the %d-byte reply budget after %d of %d rows; continue with offset=%d]\n", fsResultBudget, shown, rows, next)
	}
	return b.String()
}

// frontmatter renders the YAML header. worst renders every tier label so
// the estimate bounds the final header.
func (l *fsSymbolTextLayout) frontmatter(shown, next int, worst bool) string {
	page, res := l.page, l.page.Result
	direct := !l.lim.inDo
	scalar := func(n int) int {
		if direct {
			return n
		}
		return 0
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("query: " + fsSymbolYAMLQuote(page.Query.Pattern, scalar(fsSymbolQueryBytes)) + "\n")
	kinds := page.Query.Kinds
	more := 0
	if direct && len(kinds) > fsSymbolMaxKinds {
		more = len(kinds) - fsSymbolMaxKinds
		kinds = kinds[:fsSymbolMaxKinds]
	}
	items := make([]string, 0, len(kinds)+1)
	for _, k := range kinds {
		items = append(items, fsSymbolYAMLScalar(k, scalar(fsSymbolScalarBytes)))
	}
	if more > 0 {
		items = append(items, strconv.Quote(fmt.Sprintf("+%d more", more)))
	}
	b.WriteString("kind: [" + strings.Join(items, ", ") + "]\n")
	if m := page.Query.MatchIn; m != "" && m != "name" {
		b.WriteString("match_in: " + fsSymbolYAMLScalar(m, scalar(fsSymbolScalarBytes)) + "\n")
	}
	text := "not_counted"
	if page.TextCounted {
		text = strconv.Itoa(page.TextCount)
	}
	fmt.Fprintf(&b, "counts: {confirmed: %d, exact: %d, candidates: %d, text: %s}\n", res.Confirmed, res.Exact, res.Candidates, text)
	b.WriteString("showing: " + strconv.Quote(l.showing(shown, worst)) + "\n")
	if next > 0 {
		fmt.Fprintf(&b, "next_offset: %d\n", next)
	}
	if res.Status != "" {
		b.WriteString("index_status: " + fsSymbolYAMLScalar(res.Status, scalar(fsSymbolScalarBytes)) + "\n")
	}
	if len(l.notes) > 0 {
		b.WriteString("notes:\n")
		used := 0
		for i, note := range l.notes {
			q := fsSymbolYAMLQuote(note, scalar(fsSymbolNoteBytes))
			if direct && used+len(q) > fsSymbolNotesBytes {
				fmt.Fprintf(&b, "  - %s\n", strconv.Quote(fmt.Sprintf("+%d more notes; use format: \"json\"", len(l.notes)-i)))
				break
			}
			used += len(q)
			b.WriteString("  - " + q + "\n")
		}
	}
	b.WriteString("tip: " + strconv.Quote(fsSymbolTip) + "\n")
	b.WriteString("---\n")
	return b.String()
}

// showing is the shown rows' one-based combined range and tiers.
func (l *fsSymbolTextLayout) showing(shown int, worst bool) string {
	if shown == 0 && !worst {
		return "none"
	}
	offset := fsSymbolOffset(l.page)
	last := offset + shown
	if worst {
		last = offset + len(l.tiers)
		return fmt.Sprintf("%d..%d (confirmed, possible, text)", offset+1, last)
	}
	var labels []string
	seen := map[int]bool{}
	for _, t := range l.tiers[:shown] {
		if !seen[t] {
			seen[t] = true
			labels = append(labels, fsSymbolTierLabel(t))
		}
	}
	return fmt.Sprintf("%d..%d (%s)", offset+1, last, strings.Join(labels, ", "))
}

// footer is the always-visible count of Tier 2 and Tier 3 rows after the
// shown ones, or "text not counted" when Tier 3 was skipped.
func (l *fsSymbolTextLayout) footer(shown int) string {
	res := l.page.Result
	pos := fsSymbolOffset(l.page) + shown
	ahead := func(start, total int) int {
		return total - min(max(pos-start, 0), total)
	}
	possible := ahead(res.Confirmed, max(0, res.Candidates))
	if !l.page.TextCounted {
		return fmt.Sprintf("+%d possible / text not counted\n", possible)
	}
	text := ahead(res.Confirmed+max(0, res.Candidates), max(0, l.page.TextCount))
	return fmt.Sprintf("+%d possible / +%d text\n", possible, text)
}

// fsSymbolPathText is path bare when it needs no escaping, else quoted, so
// a path never starts or splits a line.
func fsSymbolPathText(path string) string {
	q := strconv.Quote(path)
	if path != "" && q[1:len(q)-1] == path && !strings.HasPrefix(path, " ") && !strings.HasSuffix(path, " ") {
		return path
	}
	return q
}

// fsSymbolEscape escapes every non-printable rune (line breaks, controls,
// format characters) and invalid byte, keeping tabs and spaces, so text
// stays on one line.
func fsSymbolEscape(s string) string {
	clean := true
	for _, r := range s {
		if r == utf8.RuneError || (r != '\t' && !unicode.IsPrint(r)) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size <= 1) || (r != '\t' && !unicode.IsPrint(r)) {
			q := strconv.Quote(s[i : i+size])
			b.WriteString(q[1 : len(q)-1])
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// fsSymbolYAMLScalar is s as a plain YAML scalar when it is a lower-case
// identifier, else quoted.
func fsSymbolYAMLScalar(s string, n int) string {
	plain := s != "" && len(s) <= fsSymbolScalarBytes
	for i := 0; plain && i < len(s); i++ {
		c := s[i]
		plain = (c >= 'a' && c <= 'z') || (i > 0 && c == '_')
	}
	if plain {
		return s
	}
	return fsSymbolYAMLQuote(s, n)
}

// fsSymbolYAMLQuote is s as a double-quoted scalar whose escapes are valid
// YAML. n > 0 stops the escaped content near n bytes on an escape boundary
// and marks the cut inside the quotes.
func fsSymbolYAMLQuote(s string, n int) string {
	q := strconv.Quote(s)
	if n <= 0 || len(q) <= n+2 {
		return q
	}
	var b strings.Builder
	b.WriteByte('"')
	i := 0
	for i < len(s) {
		_, size := utf8.DecodeRuneInString(s[i:])
		piece := strconv.Quote(s[i : i+size])
		piece = piece[1 : len(piece)-1]
		if b.Len()-1+len(piece) > n {
			break
		}
		b.WriteString(piece)
		i += size
	}
	fmt.Fprintf(&b, " …[cut at %d of %d bytes]\"", i, len(s))
	return b.String()
}

// fsSymbolCut cuts s at n bytes on a UTF-8 boundary and marks the cut; n
// <= 0 keeps s.
func fsSymbolCut(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	end := n
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + fmt.Sprintf(" …[line cut at %d of %d bytes]", end, len(s))
}
