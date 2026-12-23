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
	for i := range text {
		if max == 0 {
			return text[:i]
		}
		max--
	}
	return text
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
//
// Merge demotion is presentation-only and applies before quote selection:
// non-merge records gain priority for the compact quote cap. Thread.Records
// from groupThreads or a byte-bounded regroup is already partitioned, but
// the relevance branch re-sorts its own copy, so priority is re-applied
// there after relevance ranking and again after the display time sort.
// Hand-built (unpartitioned) threads get the same priority. Partitioning
// works on copies and never disturbs seq/rank indexes of the source thread.
func (v *view) shownRecords(th Thread) ([]Record, int) {
	total := len(th.Records)
	if v.full || total <= maxQuotesPerThread {
		return partitionMergeRecords(th.Records), total
	}
	if v.order != "relevance" {
		partitioned := partitionMergeRecords(th.Records)
		return partitioned[:maxQuotesPerThread], total
	}
	top := append([]Record(nil), th.Records...)
	sortRecords(top, "relevance")
	top = partitionMergeRecords(top)
	top = top[:maxQuotesPerThread]
	sortRecords(top, "time")
	return partitionMergeRecords(top), total
}

// FormatText renders text output in the Result's detail mode. Compact caps
// records per thread, cuts quotes at compactQuoteCut runes, and omits
// provenance; full renders every record verbatim with provenance lines. The
// `site:` line appears only in site mode, `next_before:` only when an older
// page remains, and the `omitted:` line is always last and always carries
// the scanned-commit count, so it is never empty.
func FormatText(res Result) string {
	return formatText(res, -1)
}

// Stop a size probe after the first overflowing line, especially for a
// commit whose every full-detail bullet names the same long stem list.
func formatText(res Result, budget int) string {
	var b strings.Builder
	v := newView(res)
	for _, th := range res.Threads {
		v.writeThread(&b, th, budget)
		if budget >= 0 && b.Len() > budget {
			return b.String()
		}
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

func (v *view) writeThread(b *strings.Builder, th Thread, budget int) {
	header := "(no ticket)"
	if th.Stem != "" {
		header = th.Stem
		if th.Status != "" {
			header += " (" + th.Status + ")"
		}
	}
	recs, total := v.shownRecords(th)
	if len(recs) < total {
		fmt.Fprintf(b, "thread: %s — %d records +%d more\n", header, len(recs), total-len(recs))
	} else {
		fmt.Fprintf(b, "thread: %s — %d records\n", header, total)
	}
	for _, rec := range recs {
		if budget >= 0 && b.Len() > budget {
			return
		}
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
		if v.full {
			b.WriteString(strings.Join(paths, " "))
		} else {
			b.WriteString(formatThreadPaths(paths))
		}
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
	// Paths and Stems are pointers so compact leaves them nil (omitted) while
	// full detail always emits an iterable array, even when empty. Do not
	// replace this with a MarshalJSON method: toolgen degrades types with
	// custom marshalers to `unknown` in the generated ReturnShape.
	Paths      *[]string `json:"paths,omitempty"`
	Stems      *[]string `json:"stems,omitempty"`
	OtherStems []string  `json:"other_stems,omitempty"`
	Score      float64   `json:"score"`
}

// presentArray returns a pointer to s, normalizing nil to an empty slice so
// omitempty keeps the field on the wire.
func presentArray(s []string) *[]string {
	if s == nil {
		s = []string{}
	}
	return &s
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
		jt, recs := v.jsonHeader(th)
		for _, rec := range recs {
			jt.Records = append(jt.Records, v.jsonRecord(rec))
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

func (v *view) jsonHeader(th Thread) (jsonThread, []Record) {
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
	shown, total := v.shownRecords(th)
	if len(shown) < total {
		jt.TotalRecords = total
	}
	return jt, shown
}

func (v *view) jsonRecord(rec Record) jsonRecord {
	jr := jsonRecord{
		Kind:       rec.Kind,
		Pointer:    rec.Pointer(),
		Date:       rec.Date,
		Text:       rec.Text,
		OtherStems: rec.OtherStems,
		Score:      rec.Score,
	}
	if v.full {
		jr.Paths = presentArray(rec.Paths)
		jr.Stems = presentArray(rec.Stems)
		if rec.Kind == "commit" {
			jr.Provenance = rec.Provenance
		}
	} else {
		jr.Text = cut(jr.Text, compactQuoteCut)
	}
	if rec.Kind == "commit" && rec.Subject != "" {
		jr.Subject = strPtr(rec.Subject)
	}
	return jr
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
	if text := formatText(res, maxBytes); len(text) <= maxBytes {
		return text
	}
	b := newUnitBounder(res)
	if prefix, ok := b.bound(maxBytes, false); ok {
		return FormatText(prefix)
	}
	if len(b.starts) > 0 {
		floor := b.summary(b.firstEnd(), 0)
		floor.Site = nil
		floor.Omitted = withNote(floor.Omitted, noteTextClipped)
		if text := FormatText(floor); len(text) <= maxBytes {
			return text
		}
		if text := FormatText(b.floorSummary(0, noteTextClipped)); len(text) <= maxBytes {
			return text
		}
	}
	if maxBytes >= len("omitted:\n") {
		return "omitted:\n"
	}
	return ""
}

// FormatJSONBounded trims before serialization; it never slices JSON bytes.
// Full detail retains verbatim quotes when the whole response fits. A
// positive budget smaller than the summary object returns valid JSON null or
// a numeric shell. A zero budget cannot contain any valid JSON value.
func FormatJSONBounded(res Result, maxBytes int) string {
	b := newUnitBounder(res)
	if prefix, ok := b.bound(maxBytes, true); ok {
		return FormatJSON(prefix)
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
func clipFullJSONText(res Result) (Result, bool) {
	needs := false
	for _, th := range res.Threads {
		for _, rec := range th.Records {
			needs = needs || len(rec.Text) > fullJSONTextCap
		}
	}
	if !needs {
		return res, false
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
	return out, true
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

// threadSpan is the half-open range from a thread's first through last
// active rank. Other threads can be interleaved within it.
type threadSpan struct{ first, end int }

// unitBounder trims a Result to a byte budget. Every byte bound that may cut
// records trims the tail of the page's active sort order (Record.seq) before
// thread grouping, never by thread-order skipping, so next_before taken from
// the last retained record resumes exactly at the first cut record. Units are
// (Date, Pointer) groups in both orders. Only time order emits a cursor.
type unitBounder struct {
	res       Result
	ordered   []recRef // records in active sort order
	rank      [][]int  // rank[ti][ri] = position in ordered
	starts    []int    // starts[u] = position of unit u's first record
	spans     []threadSpan
	timeOrder bool
}

func newUnitBounder(res Result) *unitBounder {
	b := &unitBounder{res: res, timeOrder: res.order != "relevance"}
	b.rank = make([][]int, len(res.Threads))
	b.spans = make([]threadSpan, len(res.Threads))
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
	if allZero && !b.timeOrder {
		groupRanked(b.ordered, at)
	}
	// Use the same sequence key for memoized wire sizes before and after
	// trimming. Never write the derived order into caller-owned records.
	if allZero && len(b.ordered) > 1 {
		b.res.Threads = append([]Thread(nil), res.Threads...)
		for i, th := range res.Threads {
			b.res.Threads[i].Records = append([]Record(nil), th.Records...)
		}
	}
	for pos, r := range b.ordered {
		if allZero && len(b.ordered) > 1 {
			b.res.Threads[r.ti].Records[r.ri].seq = pos
		}
		b.rank[r.ti][r.ri] = pos
		span := &b.spans[r.ti]
		if span.end == 0 {
			span.first = pos
		}
		span.end = pos + 1
		if pos == 0 || !sameGroup(at(r), at(b.ordered[pos-1])) {
			b.starts = append(b.starts, pos)
		}
	}
	return b
}

// build keeps the records ranked below keep, drops emptied threads (thread
// order is preserved by filtering), and records the trim in the summary:
// Truncated, the omitted count, and — under order "time" — next_before from
// the last retained record. Only retained records contribute metadata.
func (b *unitBounder) build(keep int) Result {
	out := b.summary(keep, keep)
	for ti, th := range b.res.Threads {
		th.Status, th.Title, th.Paths = "", "", nil
		var kept []Record
		for ri, rec := range th.Records {
			if b.rank[ti][ri] < keep {
				if rec.Kind == "ticket" && rec.Stem == th.Stem {
					th.Status, th.Title = rec.Status, rec.Subject
				}
				kept = append(kept, rec)
			}
		}
		if len(kept) == 0 {
			continue
		}
		// Regrouping a retained byte prefix re-applies the presentation
		// partition (records keep their seq, so cursor metadata is unchanged).
		th.Records = partitionMergeRecords(kept)
		out.Threads = append(out.Threads, th)
	}
	return out
}

func (b *unitBounder) firstEnd() int {
	if len(b.starts) > 1 {
		return b.starts[1]
	}
	return len(b.ordered)
}

// The floors advance past a whole group even when only one record (JSON)
// or none (text) survives. Drop optional metadata without losing the limit
// count. The value receiver keeps these changes local to the floor.
func (b unitBounder) floorSummary(emitted int, note string) Result {
	notes := b.res.Omitted
	b.res.Omitted = nil
	for _, n := range notes {
		if strings.HasSuffix(n, pastLimitSuffix) || isMergeExcludedNote(n) {
			b.res.Omitted = append(b.res.Omitted, n)
		}
	}
	b.res.Site = nil
	out := b.summary(b.firstEnd(), emitted)
	out.Omitted = append(out.Omitted, note)
	return out
}

// summary advances past the last complete emitted or skipped group. Only
// threads on the original page can be lost to the byte budget. Compare
// their spans with the emitted prefix, independently of the cursor.
func (b *unitBounder) summary(keep, emitted int) Result {
	out := b.res
	out.Threads = nil
	out.Truncated = true
	out.NextBefore = ""
	out.Omitted = append([]string(nil), b.res.Omitted...)
	var omitted, partial int
	for _, span := range b.spans {
		if span.end <= emitted {
			continue
		}
		if span.first >= emitted {
			omitted++
		} else {
			partial++
		}
	}
	if omitted > 0 {
		out.Omitted = append(out.Omitted, fmt.Sprintf("%d threads omitted by byte budget", omitted))
	}
	if partial > 0 {
		out.Omitted = append(out.Omitted, fmt.Sprintf("%d threads partially trimmed by byte budget", partial))
	}
	if b.timeOrder && keep > 0 && (keep < len(b.ordered) || b.res.NextBefore != "") {
		last := b.ordered[keep-1]
		out.NextBefore = cursorOf(b.res.Threads[last.ti].Records[last.ri])
	}
	return out
}

// bound searches whole groups in active order. JSON probes add cached sizes
// of the wire components and serialize the chosen prefix only once.
func (b *unitBounder) bound(maxBytes int, asJSON bool) (Result, bool) {
	size := func(res Result) int { return len(formatText(res, maxBytes)) }
	if asJSON {
		size = jsonMeasure(maxBytes)
		if size(b.res) <= maxBytes {
			return b.res, true
		}
		if b.res.detail == DetailFull {
			var changed bool
			b.res, changed = clipFullJSONText(b.res)
			if changed && size(b.res) <= maxBytes {
				return b.res, true
			}
		}
	}
	var best Result
	for lo, hi := 1, len(b.starts)-1; lo <= hi; {
		mid := (lo + hi) / 2
		prefix := b.build(b.starts[mid])
		if size(prefix) <= maxBytes {
			best, lo = prefix, mid+1
		} else {
			hi = mid - 1
		}
	}
	if len(best.Threads) > 0 {
		return best, true
	}
	if len(b.starts) == 0 {
		return Result{}, false
	}
	return b.clipFirst(maxBytes, asJSON)
}

// jsonMeasure sizes empty arrays in their containing envelopes, adding
// elements and separating commas independently. Stop on overflow so an
// oversized group never expands every bullet's shared paths into JSON.
func jsonMeasure(budget int) func(Result) int {
	type headerKey struct {
		stem, title, status             string
		paths                           [maxThreadPaths]string
		count, totalPaths, totalRecords int
	}
	type recordSize struct{ textLen, bytes int }
	headers := map[headerKey]int{}
	records := map[int]recordSize{}
	return func(res Result) int {
		v := newView(res)
		threads := res.Threads
		res.Threads = nil
		n := jsonSize(JSON(res))
		for ti, th := range threads {
			if ti > 0 {
				n++ // comma between threads
			}
			header, shown := v.jsonHeader(th)
			key := headerKey{
				stem: th.Stem, title: th.Title, status: th.Status,
				count: len(header.Paths), totalPaths: header.TotalPaths, totalRecords: header.TotalRecords,
			}
			copy(key.paths[:], header.Paths)
			if _, ok := headers[key]; !ok {
				headers[key] = jsonSize(header)
			}
			n += headers[key]
			for ri, rec := range shown {
				if ri > 0 {
					n++ // comma between records
				}
				if n > budget || v.full && len(rec.Text) > budget-n {
					return budget + 1
				}
				// The only content change during prefix search is the
				// optional 4096-byte text cut after a full page overflows.
				entry, ok := records[rec.seq]
				if !ok || entry.textLen != len(rec.Text) {
					entry = recordSize{len(rec.Text), jsonSize(v.jsonRecord(rec))}
					records[rec.seq] = entry
				}
				n += entry.bytes
			}
		}
		return n
	}
}

func jsonSize(value any) int {
	data, _ := json.Marshal(value)
	return len(data)
}

type clipQuote struct {
	record *Record
	text   string
	ends   []int
}

// clipFirst keeps the entire first group for counts and continuation, but
// only displayed quotes participate in fitting. Empty quotes establish the
// fixed cost before any text is decoded or searched.
func (b *unitBounder) clipFirst(maxBytes int, asJSON bool) (Result, bool) {
	res := b.build(b.firstEnd())
	res.Omitted = withNote(res.Omitted, noteTextClipped)
	v := newView(res)
	var quotes []clipQuote
	for ti := range res.Threads {
		th := &res.Threads[ti]
		th.Paths = v.threadPaths(*th)
		shown, _ := v.shownRecords(*th)
		visible := map[int]bool{}
		if len(shown) < len(th.Records) {
			for _, rec := range shown {
				visible[rec.seq] = true
			}
		}
		for i := range th.Records {
			r := &th.Records[i]
			if len(visible) == 0 || visible[r.seq] {
				quotes = append(quotes, clipQuote{record: r, text: r.Text})
				r.Text = ""
			}
		}
	}
	for _, dropFields := range []bool{false, true} {
		if dropFields {
			res.Omitted = withNote(res.Omitted, noteFieldsClipped)
			for ti := range res.Threads {
				th := &res.Threads[ti]
				th.Paths = []string{}
				for ri := range th.Records {
					r := &th.Records[ri]
					r.Paths, r.Stems, r.OtherStems = nil, nil, nil
				}
			}
		}
		var base int
		if asJSON {
			base = jsonMeasure(maxBytes)(res)
		} else {
			base = len(formatText(res, maxBytes))
		}
		if base > maxBytes {
			continue
		}
		fitQuotes(quotes, maxBytes-base, asJSON, v.full)
		return res, true
	}
	return Result{}, false
}

// fitQuotes caches byte boundaries up to the display limit. Probe only
// the changing string contents, excluding the quotes counted in base.
func fitQuotes(quotes []clipQuote, budget int, asJSON, full bool) {
	limit := budget
	if !full {
		limit = min(limit, compactQuoteCut)
	}
	longest := 0
	for i := range quotes {
		q := &quotes[i]
		q.ends = []int{0}
		for offset := 0; offset < len(q.text) && offset < budget && len(q.ends) <= limit; {
			_, width := utf8.DecodeRuneInString(q.text[offset:])
			offset += width
			q.ends = append(q.ends, offset)
		}
		longest = max(longest, len(q.ends)-1)
	}
	fits := func(count int) bool {
		remaining := budget
		for _, q := range quotes {
			n := q.ends[min(count, len(q.ends)-1)]
			if asJSON {
				n = jsonSize(q.text[:n]) - 2
			}
			remaining -= n
			if remaining < 0 {
				return false
			}
		}
		return true
	}
	n := sort.Search(longest+1, func(n int) bool { return !fits(n) }) - 1
	for _, q := range quotes {
		q.record.Text = q.text[:q.ends[min(n, len(q.ends)-1)]]
	}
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
	floor := b.floorSummary(1, noteFloor)
	floor.Threads = []Thread{{Stem: th.Stem, Records: []Record{floorRec}}}
	// The record pointer carries ticket identity even when the cursor or the
	// thread label is too large for the remaining envelope.
	for step := 0; step < 3; step++ {
		switch step {
		case 1:
			floor.Threads[0].Stem = ""
		case 2:
			floor.NextBefore = ""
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
