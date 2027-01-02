package wscodeindex

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"sort"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/regexcache"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/odvcencio/gotreesitter"
)

// usage.go is the Slice 2 hybrid path for Group B (usage and call sites)
// and Group C (lexical zones) kinds: a fast text prefilter over the live
// worktree files, then bounded on-demand AST classification of each match.
// Nothing is written to the code index store.

// Group B (usage) and Group C (lexical zone) query and row kinds. A Group B
// hit carries exactly one canonical kind, by priority KindPossibleCall >
// KindImport > KindTypeRef > KindRef; the query kind KindRef is the Group B
// umbrella that matches all four, while the narrower ones match only their
// own canonical kind. A Group C hit carries the zone of the byte the match
// is classified at (qualifiedFinal). The two groups are independent: one
// match can yield one Group B row and one Group C row, never two rows of one
// group.
const (
	KindPossibleCall = "possible_call"
	KindImport       = "import"
	KindTypeRef      = "type_ref"
	KindRef          = "ref"
	KindCode         = "code"
	KindComment      = "comment"
	KindString       = "string"
)

// Meta flags on KindPossibleCall rows: a Tier 1 syntactic call expression,
// or a Tier 2 heuristic candidate (indirect callee, callback argument, macro
// invocation or macro body, or ERROR/MISSING-touching AST).
const (
	MetaSyntacticCall = "syntactic-call"
	MetaPossibleCall  = "possible-call"
)

// UsageFileCap bounds the candidate files (classifiable code files with at
// least one line matching the pattern, taken in path order) one SearchUsage
// classifies.
const UsageFileCap = 200

// Lower-bound notice prefixes of SearchUsage; LowerBoundNote recognizes
// them. Each note starts with its prefix and states that counts and pages
// are lower bounds.
const (
	// usageFileCapNotePrefix starts the note added when more than
	// UsageFileCap files matched; it also hints how to narrow.
	usageFileCapNotePrefix = "candidate file cap "
	// usageEarlyExitNotePrefix starts the note added when classification
	// stopped once Tier 1 rows alone reached Offset+Limit+1.
	usageEarlyExitNotePrefix = "classification stopped early "
	// usageRowCapNotePrefix starts the note added when a tier's retained
	// rows reached RowCap.
	usageRowCapNotePrefix = "usage row cap "
)

// UsageNotePossibleCall is the honest caveat SearchUsage adds whenever
// KindPossibleCall (directly or through KindRef) is requested.
const UsageNotePossibleCall = "possible_call is syntactic, not LSP-resolved: indirect/callback/macro calls may be missed or over-reported"

// UsageNoteAnchored is added when a line-anchored pattern, other than an
// exact-name one, found no Tier 1 or Tier 2 row at all (whatever q.Offset is).
const UsageNoteAnchored = `no usage or zone rows for this anchored pattern: these kinds match source lines, not symbol names, so ^ and $ are line ends; use \bName\b, or ^Name$ with usage kinds for an exact name`

// UsageKind reports whether k is a Group B or Group C query kind.
func UsageKind(k string) bool {
	switch k {
	case KindPossibleCall, KindImport, KindTypeRef, KindRef, KindCode, KindComment, KindString:
		return true
	}
	return false
}

// UsageResult is SearchUsage's answer. Rows hold the first Offset+Limit
// Tier 1 rows followed by the first Offset+Limit Tier 2 rows (not paged: the
// caller merges, sorts by (tier, path, start, end, kind) and windows), each
// tier already in that order and deduplicated on (path, start, end, kind).
// Every row has Start == End (the match's one-based line), Sig is the
// trimmed line (clipped as Tier 3 lines are), QName and Name are the
// syntactic callee or target identifier for Group B rows and empty for Group
// C rows. Confirmed and Candidates count every Tier 1 and Tier 2 row found
// (lower bounds when Notes carries a LowerBoundNote). Status is "",
// downloading, offline, partial or disabled when some candidate files could
// not be classified for want of a grammar; their matches are left to the
// caller's Tier 3 text fill. Notes lists lower-bound notices first.
// Incomplete reports that some in-scope candidate file may not have been
// classified: a disabled search, a lower bound, a grammar status, or a
// candidate that was skipped, oversize, past the scan budget, left to text
// search, or failed to parse.
type UsageResult struct {
	Rows                  []Row
	Confirmed, Candidates int
	Status                string
	Notes                 []string
	Incomplete            bool
	// failed holds the candidates that failed to parse, for
	// Result.WithUsageFailures.
	failed failedPaths
}

// SearchUsage answers the Group B/C kinds in q.Kinds (Group A kinds there
// are ignored; q.MatchIn is ignored) over the live files of the worktree at
// opts.Root, listing and guarding files exactly as SearchText does (git grep
// --untracked prefilter narrowed by q.Scope, respectIgnore, the
// textBinaryExts exclusion with q.OnBinaryExclusion, q.Include,
// opts.OpenDirty, symlink and .git guards, NUL sniff, 256 MiB scan budget;
// q.SkipIndexed is ignored). Only classifiable code files are read: those
// with a Core98 code grammar outside extractSkipGrammars and at most
// maxExtractSourceBytes. Candidate files are processed in path order up to
// UsageFileCap; each candidate whose grammar is available is parsed on
// demand, holding one of the manager's shared parse slots, and each RE2
// match on each line is classified by the smallest named node enclosing its
// first byte after leading spaces and tabs, or its final identifier for a
// dotted match (qualifiedFinal). Classification stops early at the next
// candidate once Tier 1 rows alone reach q.Offset+q.Limit+1. opts.SharedDir
// is not used and nothing is written to any store. opts.Disabled classifies
// nothing and reports status disabled.
//
// Details callers and docs rely on:
//   - An exact-name pattern (^Name$, ^(A|B)$; see usageNamePattern) selects
//     Group B rows by callee or target name anywhere in a line. Every other
//     pattern, and every Group C kind, matches source lines, where ^ and $
//     are the line's ends.
//   - A non-positive q.Limit means defaultQueryLimit; each tier retains at
//     most min(q.Offset+q.Limit, RowCap) rows.
//   - Files are listed by git, then sorted by path; a code file is a
//     candidate only when one of its lines matches the RE2 pattern. Parses
//     run on at most cap(m.slots) workers while files are read serially, and
//     their rows merge in path order, so the answer does not depend on timing.
//   - Every other listed file (no such grammar, or too large) is only
//     counted, never read, so it takes nothing from UsageFileCap or the scan
//     budget. It still passes every guard, opts.OpenDirty included, so a
//     denied file is not counted. Files without a grammar come after all code
//     files, and neither an early exit nor the file cap reaches them.
//   - Status is the worst grammar status among candidates left to text
//     search, ranked partial < offline < downloading as a refresh ranks
//     them; each status adds one note counting its files.
//   - The unread files, which git's prefilter lists but no RE2 match
//     confirms, and candidates whose parse failed add one note each; skipped,
//     unreadable, oversize, or budget-stopped files add one partial note.
//     None of these is a LowerBoundNote, and none changes Status.
//   - Notes are ordered: lower-bound notes, status and partial notes, the
//     mirror and grammar notes of this request's settings, UsageNoteAnchored
//     when it applies, then UsageNotePossibleCall when KindPossibleCall or
//     KindRef is requested.
//
// Kinds outside Group B/C are ignored; with none left the result is empty.
// Cancellation, or Close, returns an error and no rows.
func (m *Manager) SearchUsage(ctx context.Context, opts Options, q Query, respectIgnore bool) (UsageResult, error) {
	return m.searchUsage(ctx, opts, q, respectIgnore, defaultTextLimits)
}

// errUsageEarlyExit is the cancellation cause of a search whose page filled.
var errUsageEarlyExit = errors.New("wscodeindex: usage classification stopped early")

// The lower-bound notes SearchUsage emits, verbatim.
var (
	usageFileCapNote = fmt.Sprintf("%s%d reached: counts and pages are lower bounds; narrow pattern, path, or glob",
		usageFileCapNotePrefix, UsageFileCap)
	usageEarlyExitNote = usageEarlyExitNotePrefix + "after the page filled: counts are lower bounds; next_offset continues"
	usageRowCapNote    = fmt.Sprintf("%s%d reached: rows past it are not returned; counts and pages are lower bounds",
		usageRowCapNotePrefix, RowCap)
)

// usageWant is the requested Group B/C kinds.
type usageWant struct {
	b, c map[string]bool
	ref  bool // the Group B umbrella
}

func usageWantOf(kinds []string) usageWant {
	w := usageWant{b: map[string]bool{}, c: map[string]bool{}}
	for _, k := range kinds {
		switch k {
		case KindRef:
			w.ref = true
			w.b[k] = true
		case KindPossibleCall, KindImport, KindTypeRef:
			w.b[k] = true
		case KindCode, KindComment, KindString:
			w.c[k] = true
		}
	}
	return w
}

func (w usageWant) empty() bool { return len(w.b) == 0 && len(w.c) == 0 }

// wantB reports whether a Group B hit of canonical kind k is requested.
func (w usageWant) wantB(k string) bool { return k != "" && (w.ref || w.b[k]) }

func (w usageWant) wantC(zone string) bool { return w.c[zone] }

// usageLine is one matching line of a candidate: its one-based number and
// the byte range of its text (without the line terminator) in the file.
type usageLine struct {
	no       int
	off, end int
}

// usageItem carries one candidate file (or the end of the listing) from the
// serial reader through an optional parse worker to the in-order merger.
type usageItem struct {
	seq int
	rel string

	// final marks the end of the listing; capHit and budgetHit say why it
	// ended early.
	final, capHit, budgetHit bool
	// skipped, oversize and textOnly are the reader's running tallies when
	// the item was emitted, covering every code path read so far.
	skipped, oversize, textOnly int

	status  string // grammar status that left the file to text search
	grammar string
	failed  bool // parse failed

	// Parse input, dropped once classified.
	lang     string
	language *gotreesitter.Language
	data     []byte
	lines    []usageLine

	rows   [2][]Row // per tier, the file's first retained rows
	counts [2]int   // per tier, all of the file's rows
}

// usageRun is one SearchUsage call.
type usageRun struct {
	m         *Manager
	ctx       context.Context // canceled with errUsageEarlyExit once the page fills
	cancel    context.CancelCauseFunc
	opts      Options
	re        *regexp.Regexp // selects a file's lines; every pass matches only lines it selects
	passes    []usagePass
	anchored  bool // UsageNoteAnchored applies when no row is found
	want      usageWant
	retain    int // rows kept per tier
	threshold int // Tier 1 rows that stop classification
	loader    *grammarLoader
	langs     map[string]*langState
	ts        *textScan
	paths     []string   // the sorted listing; produce overwrites its visited prefix
	textPaths []string   // that prefix: paths without a classifiable grammar, for countTextOnly
	cur       *usageItem // set by visit for a matching file

	// Merged state, in path order.
	rows                     [2][]Row
	counts                   [2]int
	skipped, oversize        int
	capHit, budgetHit, early bool
	textOnly                 int // files counted but not read
	failed                   int
	failedPaths              failedPaths               // the candidates failed counts
	pending                  map[string]map[string]int // status -> grammar -> files
	stopped                  bool
}

func (m *Manager) searchUsage(ctx context.Context, opts Options, q Query, respectIgnore bool, lim textLimits) (UsageResult, error) {
	if ctx == nil {
		return UsageResult{}, errors.New("wscodeindex: nil context")
	}
	if err := m.enter(); err != nil {
		return UsageResult{}, err
	}
	defer m.wg.Done()
	if q.Offset < 0 {
		return UsageResult{}, fmt.Errorf("wscodeindex: negative offset %d", q.Offset)
	}
	tp, err := compileText(q)
	if err != nil {
		return UsageResult{}, err
	}
	if opts.Disabled {
		return UsageResult{Status: snapshotDisabled, Notes: mergeNotes(mirrorNotes(configOf(opts))), Incomplete: true}, nil
	}
	if opts.Root == "" || !filepath.IsAbs(opts.Root) {
		return UsageResult{}, fmt.Errorf("wscodeindex: root %q is not an absolute path", opts.Root)
	}
	for _, p := range []struct{ name, path string }{
		{"cache root", opts.CacheRoot}, {"grammar local directory", opts.LocalDir},
	} {
		if p.path != "" && !filepath.IsAbs(p.path) {
			return UsageResult{}, fmt.Errorf("wscodeindex: %s %q is not an absolute path", p.name, p.path)
		}
	}
	want := usageWantOf(q.Kinds)
	if want.empty() {
		return UsageResult{}, nil
	}
	// An exact-name pattern matches names for Group B only; Group C keeps the
	// caller's line pattern. Any line that pattern matches holds one of the
	// names, so names selects the lines of both passes, and tp's prefilter,
	// derived from the same literals, still lists every candidate file.
	lineRE, passes := tp.re, []usagePass{{re: tp.re, b: true, c: true}}
	var names *regexp.Regexp
	if len(want.b) > 0 {
		names = usageNamePattern(q)
	}
	if names != nil {
		lineRE, passes = names, []usagePass{{re: names, name: tp.re, b: true}}
		if len(want.c) > 0 {
			passes = append(passes, usagePass{re: tp.re, c: true})
		}
	}
	anchored := names == nil && usageLineAnchored(q)
	if tp.impossible {
		return UsageResult{Notes: usageTailNotes(want, anchored)}, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}

	ctx, cancel := context.WithCancelCause(ctx)
	stopAfter := context.AfterFunc(m.stop, func() { cancel(ErrClosed) })
	defer func() {
		stopAfter()
		cancel(nil)
	}()
	runCtx, runCancel := context.WithCancelCause(ctx)
	defer runCancel(nil)

	u := &usageRun{
		m: m, ctx: runCtx, cancel: runCancel, opts: opts, re: lineRE, passes: passes, anchored: anchored, want: want,
		retain: min(q.Offset+limit, RowCap), threshold: q.Offset + limit + 1,
		loader: m.grammarLoader(), langs: map[string]*langState{}, pending: map[string]map[string]int{},
	}
	// Registered after runCancel, so it runs before it; pipeline joins every
	// parse worker before returning, so no parse still uses a language.
	defer u.releaseLanguages()
	u.ts = &textScan{
		ctx: runCtx, root: filepath.Clean(opts.Root), re: lineRE, include: q.Include, open: opts.OpenDirty,
		lim: lim, dirs: map[string]bool{}, visit: u.visit,
		unread: func(rel string, size int64) bool { return size > maxExtractSourceBytes || usageGrammar(rel) == "" },
	}
	if u.ts.open == nil {
		u.ts.open = os.Open
	}
	if err := runTextGrep(ctx, u.ts.root, opts.Env, tp, respectIgnore, q, u.list, func() bool { return len(u.paths) > 0 }); err != nil {
		return UsageResult{}, err
	}
	sort.Strings(u.paths)
	if err := u.pipeline(); err != nil {
		return UsageResult{}, err
	}
	if !u.early && !u.capHit {
		if err := u.countTextOnly(); err != nil {
			return UsageResult{}, err
		}
	}
	if err := context.Cause(ctx); err != nil {
		return UsageResult{}, fmt.Errorf("wscodeindex: usage search: %w", err)
	}
	return u.result(), nil
}

// list collects git's listing; the files are read only once it is sorted.
func (u *usageRun) list(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		rel, err := readRecord(br, 0)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", errTextScan, err)
		}
		u.paths = append(u.paths, rel)
	}
}

// usageGrammar is the code grammar that classifies rel, or "" when it has
// none or only a data grammar.
func usageGrammar(rel string) string {
	name := grammarName(rel)
	if extractSkipGrammars[name] {
		return ""
	}
	return name
}

// visit reads one guarded code file whole and records its matching lines in
// u.cur. A file over the bound, unreadable, or binary is not a candidate.
func (u *usageRun) visit(rel string, f *os.File) error {
	s := u.ts
	data, err := io.ReadAll(io.LimitReader(f, min(s.lim.fileBytes, maxExtractSourceBytes)+1))
	s.scanned += int64(len(data))
	if err != nil || len(data) > maxExtractSourceBytes {
		s.skipped++ // unreadable, or grew past the parse bound after the check
		return nil
	}
	if int64(len(data)) > s.lim.fileBytes {
		s.oversize++ // grew past the bound after the check
		return nil
	}
	if bytes.IndexByte(data[:min(len(data), textBinarySniff)], 0) >= 0 {
		return nil // turned binary after git listed it
	}
	var lines []usageLine
	for off, no := 0, 1; off < len(data); no++ {
		end := len(data)
		next := end
		if i := bytes.IndexByte(data[off:], '\n'); i >= 0 {
			end, next = off+i, off+i+1
		}
		text := bytes.TrimRight(data[off:end], "\r")
		if u.re.Match(text) {
			lines = append(lines, usageLine{no: no, off: off, end: off + len(text)})
		}
		if no%textCancelLines == 0 && u.ctx.Err() != nil {
			return context.Cause(u.ctx)
		}
		off = next
	}
	if len(lines) > 0 {
		u.cur = &usageItem{rel: rel, data: data, lines: lines}
	}
	return nil
}

// language returns name's grammar for this search, loading it once. The
// lease it takes is held until releaseLanguages, because classification
// jobs carry the language to the parse workers. A transient refusal (such
// as another SQL grammar being resident) is a nil language with status
// partial: that grammar's files are left to the text tier, never an error.
func (u *usageRun) language(name string) *langState {
	if st, ok := u.langs[name]; ok {
		return st
	}
	lang, release, status, err := u.loader.lease(u.ctx, u.opts, name)
	if lang == nil && status == "" {
		status = grammarPartial
	}
	st := &langState{lang: lang, release: release, status: status, err: err}
	u.langs[name] = st
	return st
}

// releaseLanguages drops every lease the search took. SearchUsage defers it,
// so it runs on every path after pipeline has joined its parse workers.
func (u *usageRun) releaseLanguages() {
	for _, st := range u.langs {
		if st.release != nil {
			st.release()
			st.release = nil
		}
	}
}

// pipeline runs the serial reader, at most cap(m.slots) parse workers that
// each hold one shared parse slot while parsing, and the calling goroutine
// as the in-order merger. window bounds the items between the reader and
// the merger, so at most that many files are resident.
func (u *usageRun) pipeline() error {
	workers := max(cap(u.m.slots), 1)
	jobs := make(chan *usageItem, workers)
	results := make(chan *usageItem, workers)
	window := make(chan struct{}, 2*workers)
	var produceErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(jobs)
		produceErr = u.produce(jobs, results, window)
	}()
	var parsers sync.WaitGroup
	for i := 0; i < workers; i++ {
		parsers.Add(1)
		go func() {
			defer parsers.Done()
			u.work(jobs, results)
		}()
	}
	go func() {
		wg.Wait()
		parsers.Wait()
		close(results)
	}()
	pending := map[int]*usageItem{}
	next := 0
	for it := range results {
		pending[it.seq] = it
		for {
			cur, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			next++
			<-window
			u.merge(cur)
		}
	}
	if produceErr != nil && !errors.Is(produceErr, errUsageEarlyExit) {
		return produceErr
	}
	return nil
}

// produce reads the code files of the sorted listing serially (OpenDirty is
// never called concurrently) and emits one item per candidate, then a final
// item. It leaves the paths without a grammar to countTextOnly untouched: the
// reader runs ahead of the merger, so here it could open many of them after
// the page filled. Those paths are compacted, in order, into the already
// visited prefix of u.paths; produce owns both slices until pipeline joins it.
func (u *usageRun) produce(jobs, results chan<- *usageItem, window chan struct{}) error {
	seq := 0
	emit := func(it *usageItem, ch chan<- *usageItem) error {
		select {
		case window <- struct{}{}:
		case <-u.ctx.Done():
			return context.Cause(u.ctx)
		}
		it.seq = seq
		seq++
		it.skipped, it.oversize, it.textOnly = u.ts.skipped, u.ts.oversize, u.ts.unreadCount
		return send(u.ctx, ch, it)
	}
	final := &usageItem{final: true}
	candidates := 0
	u.textPaths = u.paths[:0] // never outgrows the entries already visited
	for _, rel := range u.paths {
		name := usageGrammar(rel)
		if name == "" {
			if u.ctx.Err() != nil {
				return context.Cause(u.ctx) // no file() call checks it here
			}
			u.textPaths = append(u.textPaths, rel)
			continue
		}
		u.cur = nil
		err := u.ts.file(rel)
		if errors.Is(err, wsgit.ErrStopStream) {
			final.budgetHit = true
			break
		}
		if err != nil {
			return err
		}
		it := u.cur
		u.cur = nil
		if it == nil {
			continue
		}
		if candidates++; candidates > UsageFileCap {
			final.capHit = true
			break
		}
		if st := u.language(name); st.lang == nil {
			it.status, it.grammar = st.status, name
		} else {
			it.lang, it.language = name, st.lang
		}
		ch := results
		if it.language != nil {
			ch = jobs
		} else {
			it.data, it.lines = nil, nil
		}
		if err := emit(it, ch); err != nil {
			return err
		}
	}
	return emit(final, results)
}

// countTextOnly counts the guarded files among textPaths without reading
// them. It runs once pipeline has joined the reader, so OpenDirty stays
// serial.
func (u *usageRun) countTextOnly() error {
	for _, rel := range u.textPaths {
		if err := u.ts.file(rel); err != nil {
			return err
		}
	}
	u.skipped, u.oversize, u.textOnly = u.ts.skipped, u.ts.oversize, u.ts.unreadCount
	return nil
}

// work classifies jobs, holding one of the manager's parse slots per file.
func (u *usageRun) work(jobs <-chan *usageItem, results chan<- *usageItem) {
	for it := range jobs {
		if u.ctx.Err() != nil {
			continue // drain so the reader never blocks
		}
		select {
		case u.m.slots <- struct{}{}:
		case <-u.ctx.Done():
			continue
		}
		beforeParse(u.ctx, it.rel)
		err := u.classify(it)
		<-u.m.slots
		it.data, it.lines, it.language = nil, nil, nil
		if err != nil {
			it.rows, it.counts, it.failed = [2][]Row{}, [2]int{}, true
		}
		select {
		case results <- it:
		case <-u.ctx.Done():
		}
	}
}

// merge folds one item into the result in path order. Once Tier 1 rows alone
// exceed the page, the next candidate stops the search, as does a reader that
// ended before its last code path; without either the counts are exact.
func (u *usageRun) merge(it *usageItem) {
	if u.stopped {
		return
	}
	if u.counts[0] >= u.threshold && (!it.final || it.capHit || it.budgetHit) {
		u.early, u.stopped = true, true
		u.cancel(errUsageEarlyExit)
		return
	}
	u.skipped, u.oversize, u.textOnly = it.skipped, it.oversize, it.textOnly
	if it.final {
		u.capHit, u.budgetHit, u.stopped = it.capHit, it.budgetHit, true
		return
	}
	switch {
	case it.status != "":
		if u.pending[it.status] == nil {
			u.pending[it.status] = map[string]int{}
		}
		u.pending[it.status][it.grammar]++
	case it.failed:
		u.failed++
		u.failedPaths.add(it.rel)
	}
	for t := range it.rows {
		u.counts[t] += it.counts[t]
		if room := u.retain - len(u.rows[t]); room > 0 {
			u.rows[t] = append(u.rows[t], it.rows[t][:min(room, len(it.rows[t]))]...)
		}
	}
}

// usageStatusRank orders grammar statuses as a refresh summary does.
var usageStatusRank = map[string]int{"": 0, grammarPartial: 1, grammarOffline: 2, grammarDownloading: 3}

func (u *usageRun) result() UsageResult {
	res := UsageResult{Confirmed: u.counts[0], Candidates: u.counts[1], failed: u.failedPaths}
	res.Rows = append(append(res.Rows, u.rows[0]...), u.rows[1]...)
	var lower, partial []string
	if u.capHit {
		lower = append(lower, usageFileCapNote)
	}
	if u.early {
		lower = append(lower, usageEarlyExitNote)
	}
	if u.retain == RowCap && max(u.counts[0], u.counts[1]) > RowCap {
		lower = append(lower, usageRowCapNote)
	}
	statuses := make([]string, 0, len(u.pending))
	for s := range u.pending {
		statuses = append(statuses, s)
	}
	sort.Slice(statuses, func(i, j int) bool { return usageStatusRank[statuses[i]] > usageStatusRank[statuses[j]] })
	for _, s := range statuses {
		if usageStatusRank[s] > usageStatusRank[res.Status] {
			res.Status = s
		}
		names := sortedKeys(u.pending[s])
		files := 0
		for _, n := range names {
			files += u.pending[s][n]
		}
		partial = append(partial, fmt.Sprintf("grammar %s for %s: %d candidate files left to text search",
			s, strings.Join(names, ", "), files))
	}
	if u.textOnly > 0 {
		partial = append(partial, fmt.Sprintf("Files not read for classification (%d) may hold matches. They lack a code grammar or exceed %d MiB and are left to text search",
			u.textOnly, maxExtractSourceBytes>>20))
	}
	if u.failed > 0 {
		partial = append(partial, fmt.Sprintf("%d"+usageParseFailedNoteSuffix, u.failed))
	}
	var parts []string
	if u.skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d files unreadable, denied, or changed during the search", u.skipped))
	}
	if u.oversize > 0 {
		parts = append(parts, fmt.Sprintf("%d files over %d MiB skipped", u.oversize, u.ts.lim.fileBytes>>20))
	}
	if u.budgetHit {
		parts = append(parts, fmt.Sprintf("scan stopped at the %d MiB read budget", u.ts.lim.scanBytes>>20))
	}
	if len(parts) > 0 {
		partial = append(partial, fmt.Sprintf("usage search incomplete (%s); usage counts are lower bounds", strings.Join(parts, ", ")))
	}
	res.Notes = mergeNotes(lower, partial, mirrorNotes(configOf(u.opts)), u.loader.grammarNotes(u.opts),
		usageTailNotes(u.want, u.anchored && res.Confirmed+res.Candidates == 0))
	res.Incomplete = u.capHit || u.early || (u.retain == RowCap && max(u.counts[0], u.counts[1]) > RowCap) ||
		res.Status != "" || u.failed > 0 || u.skipped > 0 || u.oversize > 0 || u.budgetHit || u.textOnly > 0
	return res
}

// usageTailNotes is the notes that end every answer; anchored adds
// UsageNoteAnchored.
func usageTailNotes(w usageWant, anchored bool) []string {
	var notes []string
	if anchored {
		notes = append(notes, UsageNoteAnchored)
	}
	if w.ref || w.b[KindPossibleCall] {
		notes = append(notes, UsageNotePossibleCall)
	}
	return notes
}

// usagePass is one matching pass over a candidate's lines: the matches of re
// give Group B rows (b), Group C rows (c), or both. A non-nil name keeps only
// Group B hits whose callee or target name it matches.
type usagePass struct {
	re, name *regexp.Regexp
	b, c     bool
}

// usageExactNames matches an exact-name pattern: one identifier, or a group
// of alternative identifiers, between ^ and $. An identifier holds letters,
// digits, _ and an escaped $. The alternatives need the group, because
// ^A|B$ anchors each side once.
var usageExactNames = func() *regexp.Regexp {
	const ident = `(?:[\p{L}_]|\\\$)(?:[\p{L}\p{M}\p{Nd}_]|\\\$)*`
	return regexp.MustCompile(`^\^(?:(` + ident + `)|\((?:\?:)?(` + ident + `(?:\|` + ident + `)*)\))\$$`)
}()

// usageNamePattern returns the matcher that finds the names of an exact-name
// pattern anywhere in a line, or nil when q.Pattern is not one or is literal.
// It only over-selects: the caller still compares each classified name with
// the pattern itself, which carries q.CaseInsensitive. A name's ASCII word
// ends sit at word boundaries, so files holding only longer names do not use
// up UsageFileCap.
func usageNamePattern(q Query) *regexp.Regexp {
	if q.Literal {
		return nil
	}
	m := usageExactNames.FindStringSubmatch(q.Pattern)
	if m == nil {
		return nil
	}
	boundary := func(b byte) string {
		if b != '$' && b != '\\' && b < 0x80 {
			return `\b`
		}
		return ""
	}
	names := strings.Split(m[1]+m[2], "|")
	for i, n := range names {
		names[i] = boundary(n[0]) + n + boundary(n[len(n)-1])
	}
	expr := strings.Join(names, "|")
	if q.CaseInsensitive {
		expr = "(?i)" + expr
	}
	re, err := regexcache.Compile(expr)
	if err != nil {
		return nil // fall back to plain line matching
	}
	return re
}

// usageLineAnchored reports whether q.Pattern anchors to a line's start or
// end anywhere.
func usageLineAnchored(q Query) bool {
	if q.Literal {
		return false
	}
	tree, err := syntax.Parse(q.Pattern, syntax.Perl)
	return err == nil && holdsLineAnchor(tree)
}

func holdsLineAnchor(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText:
		return true
	}
	for _, sub := range re.Sub {
		if holdsLineAnchor(sub) {
			return true
		}
	}
	return false
}
