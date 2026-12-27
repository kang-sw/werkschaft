package wsrationale

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// Site and pickaxe paths are projections. Stem order affects thread ownership
// but never filter membership or rank. Resolve all surviving candidates so
// the page boundary and omission count use the same ownership as grouping.
func assembleProjected(ctx context.Context, runner wsgit.Runner, root string, commits []rawCommit, opts Options, since, until string) (Result, error) {
	records, err := buildRecords(ctx, commits, nil)
	if err != nil {
		return Result{}, err
	}
	return assemblePage(ctx, records, opts, since, until, func(candidates []Record) (map[string][]string, error) {
		return projectedStemOrder(ctx, runner, root, commits, candidates)
	}, nil, nil)
}

// recordBuilder turns raw commits and tickets into the flat record list. Every
// record owns its strings and slices: large texts are fresh allocations and
// small repeated fields are interned, so neither raw commit and ticket bodies
// nor the caller's slices stay reachable. Records of one commit or ticket
// share its slices. Add all commits before the tickets.
type recordBuilder struct {
	strings *stringInterner
	out     recordChunks

	// donors holds, per ticket stem, the path list of each commit that
	// mentions it. The lists alias the raw commits.
	donors map[string][][]string

	// Scratch reused across bodies.
	lines   parsedLines
	split   recordSplitter
	pathSet map[string]bool
	paths   []string
	// ticketPathBuf holds addTicketBody's body paths while paths is in use.
	ticketPathBuf []string
}

func newRecordBuilder() *recordBuilder {
	return &recordBuilder{
		strings: newStringInterner(),
		donors:  map[string][][]string{},
		pathSet: map[string]bool{},
	}
}

// records returns the records added so far in an exact-sized slice and resets
// the list.
func (b *recordBuilder) records() []Record {
	return b.out.flatten()
}

// detach returns an exact-sized copy of in with interned strings, keeping nil
// and empty apart.
func (b *recordBuilder) detach(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = b.strings.intern(s)
	}
	return out
}

// ticketPaths returns the detached paths of t's records: its body paths, then
// the sorted other paths of the commits that mention it, so that a ticket
// record matches a path filter through a commit in its thread.
func (b *recordBuilder) ticketPaths(t rawTicket) []string {
	donors := b.donors[t.stem]
	if len(donors) == 0 {
		return b.detach(t.paths)
	}
	clear(b.pathSet)
	for _, p := range t.paths {
		b.pathSet[p] = true
	}
	extra := b.paths[:0]
	for _, paths := range donors {
		for _, p := range paths {
			if !b.pathSet[p] {
				b.pathSet[p] = true
				extra = append(extra, p)
			}
		}
	}
	clear(b.pathSet) // its keys may alias the ticket's reused read buffer
	sort.Strings(extra)
	b.paths = extra
	out := make([]string, 0, len(t.paths)+len(extra))
	for _, p := range t.paths {
		out = append(out, b.strings.intern(p))
	}
	for _, p := range extra {
		out = append(out, b.strings.intern(p))
	}
	return out
}

// matchesPrefix reports whether a record of the ticket could match a path
// filter that is limited to prefixes. No prefixes means no such limit.
func (b *recordBuilder) matchesPrefix(prefixes []string, stem string, bodyPaths []string) bool {
	if len(prefixes) == 0 || anyPathUnder(prefixes, bodyPaths) {
		return true
	}
	for _, paths := range b.donors[stem] {
		if anyPathUnder(prefixes, paths) {
			return true
		}
	}
	return false
}

func anyPathUnder(prefixes, paths []string) bool {
	for _, p := range paths {
		p = strings.Trim(p, "/")
		for _, prefix := range prefixes {
			if matchSegmentPrefix(prefix, p) {
				return true
			}
		}
	}
	return false
}

// addTicketBody parses and appends one ticket, unless prefixes rule it out.
// body may alias a buffer that is reused after the call.
func (b *recordBuilder) addTicketBody(stem, status, body string, prefixes []string) {
	b.ticketPathBuf = appendTicketBodyPaths(b.ticketPathBuf[:0], body, b.pathSet)
	clear(b.pathSet)
	paths := b.ticketPathBuf
	if len(paths) == 0 {
		paths = nil
	}
	if b.matchesPrefix(prefixes, stem, paths) {
		b.addTicket(rawTicket{stem: stem, status: status, title: ticketTitle(body), body: body, paths: paths})
	}
}

// recordChunks accumulates records without the copies and slack of one growing
// slice.
type recordChunks struct {
	full [][]Record
	cur  []Record
	n    int
}

func (r *recordChunks) add(rec Record) {
	if len(r.cur) == cap(r.cur) {
		if len(r.cur) > 0 {
			r.full = append(r.full, r.cur)
		}
		r.cur = make([]Record, 0, min(max(r.n, 8), 1024))
	}
	r.cur = append(r.cur, rec)
	r.n++
}

// flatten moves the records into one slice without spare capacity.
func (r *recordChunks) flatten() []Record {
	if r.n == 0 {
		return nil
	}
	out := make([]Record, 0, r.n)
	for i, chunk := range r.full {
		out = append(out, chunk...)
		r.full[i] = nil
	}
	out = append(out, r.cur...)
	*r = recordChunks{}
	return out
}

// buildRecords turns raw commits and tickets into the flat record list. See
// recordBuilder.
func buildRecords(ctx context.Context, commits []rawCommit, tickets []rawTicket) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := newRecordBuilder()
	for i, c := range commits {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		b.addCommit(c)
	}
	for i, t := range tickets {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		b.addTicket(t)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return b.records(), nil
}

// assemble applies every post-scan filter (including the before cursor), ranks,
// pages at limit, and groups the surviving records into ordered threads. It
// reports limit cuts independently of scan truncation.
func assemble(ctx context.Context, records []Record, opts Options, since, until string) (Result, error) {
	return assemblePage(ctx, records, opts, since, until, nil, nil, nil)
}

// assemblePage applies every post-scan filter, ranks, pages, and groups.
// presetStats/captureStats are the corpus-cache BM25 plumbing: a non-nil
// preset supplies prebuilt corpus statistics (built on demand by the
// caller for a cache hit), and captureStats, when set, receives the
// statistics built here so the caller can retain them. With both nil this
// behaves exactly as assemblePage always has; the phase-deadline tests
// identify this frame by name, so the body stays in assemblePage.
func assemblePage(ctx context.Context, records []Record, opts Options, since, until string, resolveStems func([]Record) (map[string][]string, error), presetStats *bm25, captureStats func(bm25)) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	order := effectiveOrder(opts.Order, opts.Query)
	detail := effectiveDetail(opts.Detail)
	hasQuery := strings.TrimSpace(opts.Query) != ""
	var queryTokens []string
	var stats bm25
	if hasQuery {
		queryTokens = tokenize(opts.Query)
		if len(queryTokens) == 0 {
			return Result{Threads: []Thread{}, detail: detail, order: order, pathFilter: opts.Paths}, nil
		}
		if presetStats != nil {
			stats = *presetStats
		} else {
			var err error
			stats, err = newBM25(ctx, records)
			if err != nil {
				return Result{}, err
			}
			if captureStats != nil {
				captureStats(stats)
			}
		}
	}
	// Query validated Before; direct in-package callers pass valid cursors.
	before, _ := parseBefore(opts.Before)

	kinds := kindSet(opts.Kinds)
	stemFilter := stringSet(opts.Stems)
	compiledPaths := compileGlobs(opts.Paths)
	includeMerges := effectiveIncludeMerges(opts)
	var excludedMerges map[string]bool

	// Filter. The before cursor is a candidate filter in both orders, so it
	// applies before ranking and limit never counts records it discards.
	// A commit shares one ordered stem list across its bullets. Cache even
	// failed selections, but defer allocating siblings until after paging.
	primaries := map[string]string{}
	candidates := records[:0:0]
	for i, rec := range records {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
		}
		if !kinds[rec.Kind] {
			continue
		}
		if !dateInBounds(rec.Date, since, until) {
			continue
		}
		if !before.keeps(rec) {
			continue
		}
		if rec.Kind == "commit" {
			key, ok := primaries[rec.Hash]
			if !ok {
				key = primaryKey(rec, stemFilter, opts.ExcludeStem)
				primaries[rec.Hash] = key
			}
			if key == "" {
				continue
			}
		} else if primaryKey(rec, stemFilter, opts.ExcludeStem) == "" {
			continue
		}
		if len(compiledPaths) > 0 && !matchAnyCompiled(compiledPaths, rec.Paths) {
			continue
		}
		if len(queryTokens) > 0 {
			rec.Score = stats.score(queryTokens, rec)
			if rec.Score == 0 {
				continue
			}
		}
		// Merge policy runs last, after every other candidate filter
		// (kinds, dates, before cursor, stems, paths, query score) over the
		// original BM25 corpus, so the hint counts distinct merge commits
		// that would otherwise have survived this query. Excluding here
		// keeps merges out of pageLen slots and the next_before cursor.
		if !includeMerges && isMergeRecord(rec) {
			if excludedMerges == nil {
				excludedMerges = map[string]bool{}
			}
			excludedMerges[rec.Hash] = true
			continue
		}
		candidates = append(candidates, rec)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	sortRecords(candidates, order)

	if order == "relevance" {
		groupRanked(candidates, func(r Record) Record { return r })
	}
	if resolveStems != nil {
		resolved, err := resolveStems(candidates)
		if err != nil {
			return Result{}, err
		}
		for i := range candidates {
			if i%ctxCheckStride == 0 {
				if err := ctx.Err(); err != nil {
					return Result{}, err
				}
			}
			rec := &candidates[i]
			if stems := resolved[rec.Hash]; stems != nil {
				rec.Stems = stems
				if i == 0 || candidates[i-1].Hash != rec.Hash {
					primaries[rec.Hash] = primaryKey(*rec, stemFilter, opts.ExcludeStem)
				}
			}
		}
	}
	n, omitted, err := pageLen(ctx, candidates, effectiveLimit(opts.Limit), primaries)
	if err != nil {
		return Result{}, err
	}
	page := candidates[:n]

	res := Result{
		Threads:    groupThreads(page, order, primaries, compiledPaths),
		detail:     detail,
		order:      order,
		pathFilter: opts.Paths,
	}
	if omitted > 0 {
		res.Truncated = true
		res.Omitted = append(res.Omitted, fmt.Sprintf("%d%s", omitted, pastLimitSuffix))
		if order == "time" {
			res.NextBefore = cursorOf(page[n-1])
		}
	}
	if len(excludedMerges) > 0 {
		res.Omitted = append(res.Omitted, mergeExcludedNote(len(excludedMerges)))
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return res, nil
}

// groupRanked moves each group to its best record's position, preserving
// rank within a group. The same stable grouping applies to hand-built
// Results whose page order must be derived by the byte bounder.
func groupRanked[T any](items []T, record func(T) Record) {
	type group struct{ date, pointer string }
	indices := make(map[group]int)
	var offsets []int
	groups := make([]int, len(items))
	for i, item := range items {
		r := record(item)
		key := group{r.Date, r.Pointer()}
		id, ok := indices[key]
		if !ok {
			id = len(offsets)
			indices[key] = id
			offsets = append(offsets, 0)
		}
		groups[i] = id
		offsets[id]++
	}
	if len(offsets) == len(items) {
		return
	}
	start := 0
	for i, count := range offsets {
		offsets[i] = start
		start += count
	}
	out := make([]T, len(items))
	for i, id := range groups {
		out[offsets[id]] = items[i]
		offsets[id]++
	}
	copy(items, out)
}

func recordThreadKey(rec Record, primaries map[string]string) string {
	if rec.Kind == "commit" {
		return primaries[rec.Hash]
	}
	return rec.Stem
}

// pageLen stops before the first additional thread. Every pointer group
// shares one key, so the cut cannot split a group. Keep counting distinct
// keys through the tail without counting recurrences of admitted threads.
func pageLen(ctx context.Context, sorted []Record, limit int, primaries map[string]string) (int, int, error) {
	n := len(sorted)
	seen := make(map[string]bool)
	for i, rec := range sorted {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return 0, 0, err
			}
		}
		key := recordThreadKey(rec, primaries)
		if seen[key] {
			continue
		}
		if len(seen) == limit {
			n = i
		}
		seen[key] = true
	}
	return n, max(0, len(seen)-limit), nil
}

// sameGroup reports whether two records share the (Date, Pointer) cursor key.
func sameGroup(a, b Record) bool {
	return a.Date == b.Date && a.Pointer() == b.Pointer()
}

func effectiveOrder(order, query string) string {
	switch order {
	case "relevance", "time":
		return order
	default:
		if strings.TrimSpace(query) != "" {
			return "relevance"
		}
		return "time"
	}
}

func effectiveLimit(limit int) int {
	if limit <= 0 {
		return defaultLimit
	}
	if limit > maxLimit {
		return maxLimit
	}
	return limit
}

// sortRecords orders records with recordRanksBefore: relevance score desc,
// then date desc, committer timestamp desc, and pointer asc.
func sortRecords(records []Record, order string) {
	sort.SliceStable(records, func(i, j int) bool {
		return recordRanksBefore(records[i], records[j], order)
	})
}

// groupThreads assembles the page into threads. Each record lands in exactly
// one thread, its primaryKey; sibling stems go to OtherStems instead of
// cloning the record into every mentioned thread. Threads are ordered by their
// best record; records within a thread are date descending (sorting moves
// whole records, so seq survives). Thread.Paths is the distinct union of the
// thread's record paths, paths matching the query's paths filter first.
func groupThreads(records []Record, order string, primaries map[string]string, pathGlobs []compiledGlob) []Thread {
	index := map[string]*Thread{}
	var keysInOrder []string
	best := map[string]Record{}
	var siblings []string
	for i, rec := range records {
		rec.seq = i
		key := recordThreadKey(rec, primaries)
		if rec.Kind == "commit" {
			if i == 0 || records[i-1].Hash != rec.Hash {
				siblings = otherStems(rec.Stems, key)
			}
			rec.OtherStems = siblings
		}
		th, ok := index[key]
		if !ok {
			th = &Thread{}
			if key != noTicket {
				th.Stem = key
			}
			index[key] = th
			keysInOrder = append(keysInOrder, key)
			best[key] = rec
		}
		th.Records = append(th.Records, rec)
		if recordRanksBefore(rec, best[key], order) {
			best[key] = rec
		}
		// A ticket record carries the authoritative status/title for its
		// thread.
		if rec.Kind == "ticket" && key == rec.Stem {
			th.Status = rec.Status
			th.Title = rec.Subject
		}
	}

	threads := make([]Thread, 0, len(keysInOrder))
	for _, key := range keysInOrder {
		th := index[key]
		sortRecords(th.Records, "time") // within a thread, always date descending
		// Presentation demotes merges within the thread only; thread order
		// and each record's seq (global page/cursor order) are unchanged.
		th.Records = partitionMergeRecords(th.Records)
		th.Paths = unionPaths(th.Records, pathGlobs)
		threads = append(threads, *th)
	}
	sort.SliceStable(threads, func(i, j int) bool {
		return recordRanksBefore(best[threadKey(threads[i])], best[threadKey(threads[j])], order)
	})
	return threads
}

// primaryKey returns the first permitted thread, or "" to drop
// the commit. Ticket-only drafting and move commits remain excluded even
// when their messages cite related stems.
func primaryKey(rec Record, stemFilter map[string]bool, exclude string) string {
	if rec.Kind == "commit" && exclude != "" && len(rec.Paths) > 0 && allPathsOwnTicketDoc(rec.Paths, exclude) {
		return ""
	}
	for _, key := range rec.threadKeys() {
		if key != exclude && (len(stemFilter) == 0 || stemFilter[key]) {
			return key
		}
	}
	return ""
}

// otherStems returns stems minus primary in priority order, nil when empty.
func otherStems(stems []string, primary string) []string {
	var out []string
	for _, stem := range stems {
		if stem != primary {
			out = append(out, stem)
		}
	}
	return out
}

func matchesAnyGlob(globs []compiledGlob, p string) bool {
	for _, g := range globs {
		if g.match(p) {
			return true
		}
	}
	return false
}

// stringSlice identifies a shared immutable list without comparing its contents.
type stringSlice struct {
	first  *string
	length int
}

func sliceID(s []string) stringSlice {
	if len(s) == 0 {
		return stringSlice{}
	}
	return stringSlice{&s[0], len(s)}
}

// unionPaths is the distinct union of the records' paths: paths matching
// pathGlobs first, then the rest, each partition in first-seen order.
func unionPaths(records []Record, pathGlobs []compiledGlob) []string {
	seen := map[string]bool{}
	sources := map[stringSlice]bool{}
	var matched, rest []string
	for _, rec := range records {
		id := sliceID(rec.Paths)
		if sources[id] {
			continue
		}
		sources[id] = true
		for _, p := range rec.Paths {
			if seen[p] {
				continue
			}
			seen[p] = true
			if matchesAnyGlob(pathGlobs, p) {
				matched = append(matched, p)
			} else {
				rest = append(rest, p)
			}
		}
	}
	if len(matched) == 0 {
		return rest
	}
	return append(matched, rest...)
}

func threadKey(t Thread) string {
	if t.Stem == "" {
		return noTicket
	}
	return t.Stem
}

// recordRanksBefore reports whether a should sort before b under the order.
// Date desc, then committer timestamp desc (newest first; zero for tickets
// and undated records falls after timestamped commits on the same date), then
// pointer asc as the final tie-breaker.
func recordRanksBefore(a, b Record, order string) bool {
	if order == "relevance" && a.Score != b.Score {
		return a.Score > b.Score
	}
	if a.Date != b.Date {
		return a.Date > b.Date
	}
	if a.committerUnix != b.committerUnix {
		return a.committerUnix > b.committerUnix
	}
	return a.Pointer() < b.Pointer()
}

// allPathsOwnTicketDoc reports whether every path is a ticket document under
// ai-docs/tickets/ whose basename is exactly <exclude>.md, so a move commit's
// old and new status paths both match while a prefix-only collision
// (<exclude>-extra.md) does not.
func allPathsOwnTicketDoc(paths []string, exclude string) bool {
	want := exclude + ".md"
	for _, p := range paths {
		p = filepath.ToSlash(p)
		if !strings.HasPrefix(p, "ai-docs/tickets/") || path.Base(p) != want {
			return false
		}
	}
	return true
}

func kindSet(kinds []string) map[string]bool {
	out := map[string]bool{}
	for _, k := range kinds {
		switch k {
		case "commit", "ticket":
			out[k] = true
		}
	}
	if len(out) == 0 {
		return map[string]bool{"commit": true, "ticket": true}
	}
	return out
}

func stringSet(values []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out[v] = true
		}
	}
	return out
}
