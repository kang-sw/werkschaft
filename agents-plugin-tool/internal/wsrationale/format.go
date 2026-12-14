package wsrationale

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsprovenance"
)

const (
	// compactQuoteCut is the rune cut for compact text quotes and compact
	// JSON record text.
	compactQuoteCut = 200
	maxThreadPaths  = 5
	// maxAlsoStems caps the compact text `[also: …]` sibling-stem suffix.
	maxAlsoStems = 3
	// fullJSONTextCap clips oversized record text in bounded full-mode JSON.
	fullJSONTextCap = 4096
)

func shortHash(hash string) string {
	if len(hash) >= 8 {
		return hash[:8]
	}
	return hash
}

func cut(text string, max int) string {
	if len(text) <= max {
		return text // byte length bounds rune count
	}
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max])
}

// view carries a Result's rendering mode to the per-thread writers. Detail
// modes read res.detail: empty or unknown (externally built Results) renders
// compact.
type view struct {
	full    bool
	order   string
	filter  []string
	globs   []compiledGlob
	compile bool
}

func newView(res Result) *view {
	return &view{full: res.detail == DetailFull, order: res.order, filter: res.pathFilter}
}

// threadPaths is Thread.Paths, or — for Results whose threads carry none,
// such as hand-built Results or threads a byte bound trimmed — the same
// filter-first union computed from the thread's records.
func (v *view) threadPaths(th Thread) []string {
	if th.Paths != nil {
		return th.Paths
	}
	if !v.compile {
		v.globs, v.compile = compileGlobs(v.filter), true
	}
	return unionPaths(th.Records, v.globs)
}

// shownRecords returns the records a thread renders and the thread's total.
// Full detail renders every record. Compact renders at most
// maxQuotesPerThread: the first records in display (date desc) order, or under
// order "relevance" the highest-scored ones, displayed date desc. Hidden
// records still belong to the page (visited; reported via the total).
func (v *view) shownRecords(th Thread) ([]Record, int) {
	total := len(th.Records)
	if v.full || total <= maxQuotesPerThread {
		return th.Records, total
	}
	if v.order != "relevance" {
		return th.Records[:maxQuotesPerThread], total
	}
	top := append([]Record(nil), th.Records...)
	sortRecords(top, "relevance")
	top = top[:maxQuotesPerThread]
	sortRecords(top, "time")
	return top, total
}

// FormatText renders text output in the Result's detail mode. Compact caps
// records per thread, cuts quotes at compactQuoteCut runes, and omits
// provenance; full renders every record verbatim with provenance lines. The
// `site:` line appears only in site mode, `next_before:` only when an older
// page remains, and the `omitted:` line is always last and always carries
// the scanned-commit count, so it is never empty.
func FormatText(res Result) string {
	var b strings.Builder
	v := newView(res)
	for _, th := range res.Threads {
		v.writeThread(&b, th)
	}
	if res.isSite && res.Site != nil {
		writeSiteLine(&b, res.Site)
	}
	if res.NextBefore != "" {
		fmt.Fprintf(&b, "next_before: %s\n", res.NextBefore)
	}
	writeOmitted(&b, res)
	return b.String()
}

func (v *view) writeThread(b *strings.Builder, th Thread) {
	header := "(no ticket)"
	if th.Stem != "" {
		header = th.Stem
		if th.Status != "" {
			header += " (" + th.Status + ")"
		}
	}
	recs, total := v.shownRecords(th)
	if len(recs) < total {
		fmt.Fprintf(b, "thread: %s — %d of %d records\n", header, len(recs), total)
	} else {
		fmt.Fprintf(b, "thread: %s — %d records\n", header, total)
	}
	for _, rec := range recs {
		quote := rec.Text
		if !v.full {
			quote = cut(quote, compactQuoteCut)
		}
		if rec.Kind == "ticket" {
			fmt.Fprintf(b, "  %s ticket %s — %s", rec.Date, rec.Section, quote)
		} else {
			fmt.Fprintf(b, "  %s %s — %s", rec.Date, shortHash(rec.Hash), quote)
		}
		writeAlso(b, rec.OtherStems, v.full)
		b.WriteString("\n")
		if v.full && rec.Kind == "commit" && rec.Provenance != nil {
			fmt.Fprintf(b, "    provenance: %s\n", CompactProvenance(*rec.Provenance))
		}
	}
	if paths := v.threadPaths(th); len(paths) > 0 {
		b.WriteString("  paths: ")
		b.WriteString(formatThreadPaths(paths))
		b.WriteString("\n")
	}
}

// writeAlso appends the ` [also: s1 s2 +N]` sibling-stem suffix; compact
// shows at most maxAlsoStems stems, full shows all.
func writeAlso(b *strings.Builder, stems []string, full bool) {
	if len(stems) == 0 {
		return
	}
	shown := stems
	if !full && len(shown) > maxAlsoStems {
		shown = shown[:maxAlsoStems]
	}
	b.WriteString(" [also: ")
	b.WriteString(strings.Join(shown, " "))
	if len(shown) < len(stems) {
		fmt.Fprintf(b, " +%d", len(stems)-len(shown))
	}
	b.WriteString("]")
}

func formatThreadPaths(paths []string) string {
	if len(paths) <= maxThreadPaths {
		return strings.Join(paths, " ")
	}
	shown := strings.Join(paths[:maxThreadPaths], " ")
	return fmt.Sprintf("%s +%d more", shown, len(paths)-maxThreadPaths)
}

func writeSiteLine(b *strings.Builder, site *SiteSummary) {
	intro := "unknown"
	if site.Introduced != nil {
		intro = fmt.Sprintf("%s %s", shortHash(site.Introduced.Hash), site.Introduced.Date)
	}
	last := "unknown"
	if site.LastChanged != nil {
		last = fmt.Sprintf("%s %s", shortHash(site.LastChanged.Hash), site.LastChanged.Date)
	}
	fmt.Fprintf(b, "site: introduced %s; last changed %s; %d changes\n", intro, last, site.Changes)
}

func writeOmitted(b *strings.Builder, res Result) {
	parts := []string{fmt.Sprintf("scanned %d commits", res.ScannedCommits)}
	parts = append(parts, res.Omitted...)
	fmt.Fprintf(b, "omitted: %s\n", strings.Join(parts, "; "))
}

// --- JSON output ---

type jsonResult struct {
	Threads        []jsonThread `json:"threads"`
	Site           *jsonSite    `json:"site"`
	ScannedCommits int          `json:"scanned_commits"`
	Truncated      bool         `json:"truncated"`
	Omitted        []string     `json:"omitted"`
	NextBefore     string       `json:"next_before,omitempty"`
}

type jsonThread struct {
	Stem   *string `json:"stem"`
	Status *string `json:"status"`
	Title  *string `json:"title"`
	// Paths is the capped thread path sample (both detail modes);
	// TotalPaths / TotalRecords are set only when the sample / the compact
	// per-thread record cap hides entries.
	Paths        []string     `json:"paths,omitempty"`
	TotalPaths   int          `json:"total_paths,omitempty"`
	TotalRecords int          `json:"total_records,omitempty"`
	Records      []jsonRecord `json:"records"`
}

type jsonRecord struct {
	Provenance *wsprovenance.Provenance `json:"provenance,omitempty"`
	Kind       string                   `json:"kind"`
	Pointer    string                   `json:"pointer"`
	Date       string                   `json:"date"`
	Text       string                   `json:"text"`
	Subject    *string                  `json:"subject"`
	// Paths, Stems, and Provenance are full-detail only; compact JSON keeps
	// OtherStems (the record's stems are the thread stem plus these).
	Paths      []string `json:"paths,omitempty"`
	Stems      []string `json:"stems,omitempty"`
	OtherStems []string `json:"other_stems,omitempty"`
	Score      float64  `json:"score"`
}

type jsonSite struct {
	Introduced  *ChainPoint `json:"introduced"`
	LastChanged *ChainPoint `json:"last_changed"`
	Changes     int         `json:"changes"`
	Truncated   bool        `json:"truncated"`
}

// JSON returns the structured output value for format=json in the Result's
// detail mode (see FormatText).
func JSON(res Result) any {
	v := newView(res)
	out := jsonResult{
		ScannedCommits: res.ScannedCommits,
		Truncated:      res.Truncated,
		Omitted:        res.Omitted,
		NextBefore:     res.NextBefore,
	}
	if out.Omitted == nil {
		out.Omitted = []string{}
	}
	for _, th := range res.Threads {
		jt := jsonThread{Records: []jsonRecord{}}
		if th.Stem != "" {
			jt.Stem = strPtr(th.Stem)
		}
		if th.Status != "" {
			jt.Status = strPtr(th.Status)
		}
		if th.Title != "" {
			jt.Title = strPtr(th.Title)
		}
		if paths := v.threadPaths(th); len(paths) > 0 {
			jt.Paths = paths
			if len(paths) > maxThreadPaths {
				jt.Paths = paths[:maxThreadPaths]
				jt.TotalPaths = len(paths)
			}
		}
		recs, total := v.shownRecords(th)
		if len(recs) < total {
			jt.TotalRecords = total
		}
		for _, rec := range recs {
			jr := jsonRecord{
				Kind:       rec.Kind,
				Pointer:    rec.Pointer(),
				Date:       rec.Date,
				Text:       rec.Text,
				OtherStems: rec.OtherStems,
				Score:      rec.Score,
			}
			if v.full {
				jr.Paths = rec.Paths
				jr.Stems = rec.Stems
				if rec.Kind == "commit" {
					jr.Provenance = rec.Provenance
				}
			} else {
				jr.Text = cut(jr.Text, compactQuoteCut)
			}
			if rec.Kind == "commit" && rec.Subject != "" {
				jr.Subject = strPtr(rec.Subject)
			}
			jt.Records = append(jt.Records, jr)
		}
		out.Threads = append(out.Threads, jt)
	}
	if out.Threads == nil {
		out.Threads = []jsonThread{}
	}
	if res.Site != nil {
		out.Site = &jsonSite{
			Introduced:  res.Site.Introduced,
			LastChanged: res.Site.LastChanged,
			Changes:     res.Site.Changes,
			Truncated:   res.Site.Truncated,
		}
	}
	return out
}

func strPtr(s string) *string { return &s }

// FormatJSON renders the whole format=json value in the Result's detail mode
// without any byte budget. jsonResult holds only JSON-native fields, so
// encoding cannot fail.
func FormatJSON(res Result) string {
	b, _ := json.Marshal(JSON(res))
	return string(b)
}

// --- byte bounding ---

const (
	noteTextClipped   = "record text clipped by byte budget"
	noteFieldsClipped = "record paths/stems clipped by byte budget"
	noteFloor         = "record fields and metadata clipped by byte budget"
)

// FormatTextBounded renders FormatText within maxBytes by trimming the tail
// of the page's active sort order at unit boundaries (see unitBounder).
// Budgets too small for any record return a compact omission shell.
func FormatTextBounded(res Result, maxBytes int) string {
	if text := FormatText(res); len(text) <= maxBytes {
		return text
	}
	if text, ok := newUnitBounder(res).bound(maxBytes, FormatText); ok {
		return text
	}
	if maxBytes >= len("omitted:\n") {
		return "omitted:\n"
	}
	return ""
}

// FormatJSONBounded trims before serialization; it never slices JSON bytes.
// Full-detail record text over fullJSONTextCap bytes is clipped first. A
// positive budget smaller than the summary object returns valid JSON null or
// a numeric shell. A zero budget cannot contain any valid JSON value.
func FormatJSONBounded(res Result, maxBytes int) string {
	res = clipFullJSONText(res)
	if text := FormatJSON(res); len(text) <= maxBytes {
		return text
	}
	b := newUnitBounder(res)
	if text, ok := b.bound(maxBytes, FormatJSON); ok {
		return text
	}
	if text, ok := b.jsonFloor(maxBytes); ok {
		return text
	}
	if maxBytes >= 4 {
		return "null"
	}
	if maxBytes >= 1 {
		return "0"
	}
	return ""
}

// clipFullJSONText clips full-detail record text over fullJSONTextCap bytes
// (on a rune boundary, marked with an ellipsis) on copies of the records.
func clipFullJSONText(res Result) Result {
	if res.detail != DetailFull {
		return res
	}
	needs := false
	for _, th := range res.Threads {
		for _, rec := range th.Records {
			needs = needs || len(rec.Text) > fullJSONTextCap
		}
	}
	if !needs {
		return res
	}
	out := res
	out.Threads = make([]Thread, len(res.Threads))
	for ti, th := range res.Threads {
		th.Records = append([]Record(nil), th.Records...)
		for ri := range th.Records {
			if text := th.Records[ri].Text; len(text) > fullJSONTextCap {
				n := fullJSONTextCap - len("…")
				for n > 0 && !utf8.RuneStart(text[n]) {
					n--
				}
				th.Records[ri].Text = text[:n] + "…"
			}
		}
		out.Threads[ti] = th
	}
	out.Truncated = true
	out.Omitted = withNote(res.Omitted, noteTextClipped)
	return out
}

// withNote returns a copy of notes with note appended unless already present.
func withNote(notes []string, note string) []string {
	out := append([]string(nil), notes...)
	for _, n := range out {
		if n == note {
			return out
		}
	}
	return append(out, note)
}

// recRef addresses one record of a Result by thread and record index.
type recRef struct{ ti, ri int }

// unitBounder trims a Result to a byte budget. Every byte bound that may cut
// records trims the tail of the page's active sort order (Record.seq) before
// thread grouping, never by thread-order skipping, so next_before taken from
// the last retained record resumes exactly at the first cut record. Units are
// the indivisible trim steps: under order "time" each (Date, Pointer) group
// (a page never splits one, matching the cursor key), under "relevance" each
// record (lowest-scored cut first; no cursor).
type unitBounder struct {
	res       Result
	ordered   []recRef // records in active sort order
	rank      [][]int  // rank[ti][ri] = position in ordered
	starts    []int    // starts[u] = position of unit u's first record
	timeOrder bool
}

func newUnitBounder(res Result) *unitBounder {
	b := &unitBounder{res: res, timeOrder: res.order != "relevance"}
	b.rank = make([][]int, len(res.Threads))
	allZero := true
	for ti, th := range res.Threads {
		b.rank[ti] = make([]int, len(th.Records))
		for ri, rec := range th.Records {
			b.ordered = append(b.ordered, recRef{ti, ri})
			allZero = allZero && rec.seq == 0
		}
	}
	at := func(r recRef) Record { return res.Threads[r.ti].Records[r.ri] }
	order := res.order
	if order == "" {
		order = "time"
	}
	sort.SliceStable(b.ordered, func(i, j int) bool {
		x, y := at(b.ordered[i]), at(b.ordered[j])
		if allZero {
			// Hand-built Results carry no seq: derive the active order.
			return recordRanksBefore(x, y, order)
		}
		return x.seq < y.seq
	})
	for pos, r := range b.ordered {
		b.rank[r.ti][r.ri] = pos
		if pos == 0 || !b.timeOrder || !sameGroup(at(r), at(b.ordered[pos-1])) {
			b.starts = append(b.starts, pos)
		}
	}
	return b
}

// build keeps the records ranked below keep, drops emptied threads (thread
// order is preserved by filtering), and records the trim in the summary:
// Truncated, the omitted count, and — under order "time" — next_before from
// the last retained record. A partially kept thread's Paths is reset so the
// formatter recomputes it from the retained records. edit, when non-nil,
// rewrites each kept record (clipping).
func (b *unitBounder) build(keep int, notes []string, edit func(*Record)) Result {
	out := b.res
	out.Threads = nil
	for ti, th := range b.res.Threads {
		var kept []Record
		for ri, rec := range th.Records {
			if b.rank[ti][ri] < keep {
				if edit != nil {
					edit(&rec)
				}
				kept = append(kept, rec)
			}
		}
		if len(kept) == 0 {
			continue
		}
		if len(kept) != len(th.Records) || edit != nil {
			th.Paths = nil
		}
		th.Records = kept
		out.Threads = append(out.Threads, th)
	}
	out.Truncated = true
	out.Omitted = append([]string(nil), b.res.Omitted...)
	if dropped := len(b.ordered) - keep; dropped > 0 {
		out.Omitted = append(out.Omitted, fmt.Sprintf("%d records omitted by byte budget", dropped))
	}
	for _, note := range notes {
		out.Omitted = withNote(out.Omitted, note)
	}
	if b.timeOrder && keep > 0 && (keep < len(b.ordered) || b.res.NextBefore != "") {
		last := b.ordered[keep-1]
		out.NextBefore = cursorOf(b.res.Threads[last.ti].Records[last.ri])
	}
	return out
}

// bound finds, by binary search over the unit count, the largest unit prefix
// whose render fits maxBytes: O(log units) renders, never a per-record
// re-render loop. When not even one unit fits, the first unit is emitted
// clipped (record text shrunk, then paths/stems dropped) so paging still
// advances past it. ok is false when nothing fits.
func (b *unitBounder) bound(maxBytes int, render func(Result) string) (string, bool) {
	units := len(b.starts)
	if units == 0 {
		text := render(b.build(0, nil, nil))
		return text, len(text) <= maxBytes
	}
	best, found := "", false
	for lo, hi := 1, units-1; lo <= hi; {
		mid := (lo + hi) / 2
		if text := render(b.build(b.starts[mid], nil, nil)); len(text) <= maxBytes {
			best, found, lo = text, true, mid+1
		} else {
			hi = mid - 1
		}
	}
	if found {
		return best, true
	}
	return b.clipFirst(maxBytes, render)
}

// clipFirst emits only the first unit, shrinking every kept record's text to
// the largest rune cap that fits (binary search), then additionally dropping
// record paths/stems/other_stems.
func (b *unitBounder) clipFirst(maxBytes int, render func(Result) string) (string, bool) {
	keep := len(b.ordered)
	if len(b.starts) > 1 {
		keep = b.starts[1]
	}
	maxRunes := 0
	for _, r := range b.ordered[:keep] {
		maxRunes = max(maxRunes, utf8.RuneCountInString(b.res.Threads[r.ti].Records[r.ri].Text))
	}
	for _, dropFields := range []bool{false, true} {
		notes := []string{noteTextClipped}
		if dropFields {
			notes = append(notes, noteFieldsClipped)
		}
		attempt := func(runeCap int) string {
			return render(b.build(keep, notes, func(rec *Record) {
				rec.Text = cut(rec.Text, runeCap)
				if dropFields {
					rec.Paths, rec.Stems, rec.OtherStems = nil, nil, nil
				}
			}))
		}
		best, found := "", false
		for lo, hi := 0, maxRunes; lo <= hi; {
			mid := (lo + hi) / 2
			if text := attempt(mid); len(text) <= maxBytes {
				best, found, lo = text, true, mid+1
			} else {
				hi = mid - 1
			}
		}
		if found {
			return best, true
		}
	}
	return "", false
}

// jsonFloor is the last JSON resort when optional metadata outweighs every
// record payload: the real first record reduced to its address, with scan
// accounting, and the thread label / cursor kept only while they fit.
func (b *unitBounder) jsonFloor(maxBytes int) (string, bool) {
	if len(b.ordered) == 0 {
		return "", false
	}
	first := b.ordered[0]
	th := b.res.Threads[first.ti]
	rec := th.Records[first.ri]
	floorRec := Record{Kind: rec.Kind, Hash: rec.Hash, Stem: rec.Stem, Section: rec.Section, Score: rec.Score}
	floor := Result{
		ScannedCommits: b.res.ScannedCommits,
		Truncated:      true,
		Threads:        []Thread{{Stem: th.Stem, Records: []Record{floorRec}}},
		Omitted:        []string{noteFloor},
	}
	if total := len(b.ordered); total > 1 {
		floor.Omitted = append(floor.Omitted, fmt.Sprintf("%d records omitted by byte budget", total-1))
	}
	if b.timeOrder && (len(b.ordered) > 1 || b.res.NextBefore != "") {
		floor.NextBefore = cursorOf(rec)
	}
	// The record pointer carries ticket identity even when the cursor or the
	// thread label is too large for the remaining envelope.
	for step := 0; step < 3; step++ {
		switch step {
		case 1:
			floor.NextBefore = ""
		case 2:
			floor.Threads[0].Stem = ""
		}
		if text := FormatJSON(floor); len(text) <= maxBytes {
			return text, true
		}
	}
	return "", false
}

// CompactProvenance renders a fixed, compact subset for local text output.
func CompactProvenance(p wsprovenance.Provenance) string {
	var parts []string
	for _, pair := range [][2]string{{"harness", p.Harness}, {"model", p.Model}, {"tier", p.Tier}, {"playbook", p.Playbook}, {"wt", p.WT}, {"kind", p.Kind}} {
		if pair[1] != "" {
			parts = append(parts, pair[0]+"="+strings.Join(strings.Fields(pair[1]), "_"))
		}
	}
	return strings.Join(parts, " ")
}
