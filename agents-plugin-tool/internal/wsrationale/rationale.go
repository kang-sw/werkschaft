// Package wsrationale implements the read-only rationale.query MCP tool: a
// lexical search over recorded rationale — commit `## AI Context` and
// `## Ticket Updates` bullets and ticket decision sections — addressed by path
// globs, a code site (git log -L), a pickaxe string (git log -S), or a text
// query. It writes nothing: every source it reads (commit bodies, ticket files)
// is ground truth that does not rot. An optional CommitSource (implemented by
// the SQLite-backed internal/wsrationalecache; this package stays SQLite-free)
// may serve pathless scans from immutable per-commit records.
package wsrationale

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsprovenance"
)

const (
	// defaultLimit applies in both detail modes; detail "full" restores
	// fields and byte budgets, never the implicit limit.
	defaultLimit = 12
	maxLimit     = 100
	noTicket     = "(no ticket)"

	// maxQuotesPerThread caps the records a compact thread renders; hidden
	// records still count as visited by their page (see Thread.TotalRecords).
	maxQuotesPerThread = 3

	// highFanoutPaths: a commit touching more paths than this (integration
	// merges, mechanical sweeps) donates none of them to stemCommitPaths.
	highFanoutPaths = 50

	// CompactByteCeiling bounds compact text and compact JSON output in both
	// direct MCP calls and ws/do inner calls.
	CompactByteCeiling = 4096

	// DetailCompact and DetailFull are the accepted Options.Detail values;
	// empty means compact.
	DetailCompact = "compact"
	DetailFull    = "full"
)

// Options is the parsed rationale.query input. All fields are optional unless a
// mode requires one.
type Options struct {
	Query       string
	Paths       []string
	Site        string
	Occurrence  int
	Pickaxe     string
	Since       string
	Until       string
	Stems       []string
	ExcludeStem string
	Kinds       []string
	Order       string
	Limit       int

	// Before is a backward-pagination cursor: `YYYY-MM-DD` (records strictly
	// older than the date) or `<YYYY-MM-DD>|<pointer>` (records strictly after
	// the cursor in (Date desc, Pointer asc) order). Applied as a candidate
	// filter before ranking in both orders.
	Before string
	// Detail is "" / DetailCompact (default) or DetailFull.
	Detail string

	// CommitSource, when set, serves pathless queryScan commits (no scan cap)
	// instead of a git walk; on any failure queryScan falls back to the
	// bounded git scan. Pickaxe, site, and literal-pathspec scans ignore it.
	CommitSource CommitSource
}

// Record is one bullet or paragraph of rationale with a pointer back to its
// source.
type Record struct {
	// Provenance is filled by the caller for commit records only.
	Provenance *wsprovenance.Provenance `json:"provenance,omitempty"`
	Kind       string                   `json:"kind"`
	Hash       string                   `json:"-"`
	Stem       string                   `json:"-"`
	Section    string                   `json:"-"`
	Status     string                   `json:"-"`
	Date       string                   `json:"date"`
	Subject    string                   `json:"subject,omitempty"`
	Text       string                   `json:"text"`
	Paths      []string                 `json:"paths,omitempty"`
	Stems      []string                 `json:"stems,omitempty"`
	// OtherStems lists the record's stems other than the canonical primary
	// thread it is grouped under (commit records only).
	OtherStems []string `json:"other_stems,omitempty"`
	Score      float64  `json:"score"`

	// seq is the record's position in the page's global active sort order
	// (sortRecords), set by assemble; byte bounds trim the highest seq first.
	seq int
}

// Pointer returns the record's addressable pointer: the full hash for a commit,
// `<stem>#<section>` for a ticket.
func (r Record) Pointer() string {
	if r.Kind == "commit" {
		return r.Hash
	}
	return r.Stem + "#" + r.Section
}

// docTokens returns the ranking document: the record text plus the commit
// subject or ticket title (carried on Subject for both — see buildRecords).
func (r Record) docTokens() []string {
	return tokenize(r.Text + " " + r.Subject)
}

// threadKeys returns the thread stems a record belongs to. A commit with no
// stem belongs to the (no ticket) thread.
func (r Record) threadKeys() []string {
	if r.Kind == "ticket" {
		return []string{r.Stem}
	}
	if len(r.Stems) == 0 {
		return []string{noTicket}
	}
	return r.Stems
}

// Thread is one ticket stem plus every record grouped under it.
type Thread struct {
	Stem    string   `json:"stem"`
	Status  string   `json:"status"`
	Title   string   `json:"title"`
	Records []Record `json:"records"`
	// Paths is the distinct union of the thread's record paths, paths that
	// match the query's paths filter first. Formatters render a capped sample.
	Paths []string `json:"paths,omitempty"`
}

// SiteSummary is the git log -L chain summary returned in site mode.
type SiteSummary struct {
	Introduced  *ChainPoint `json:"introduced"`
	LastChanged *ChainPoint `json:"last_changed"`
	Changes     int         `json:"changes"`
	Truncated   bool        `json:"truncated"`
}

// ChainPoint is one end of the site chain.
type ChainPoint struct {
	Hash string `json:"hash"`
	Date string `json:"date"`
}

// Result is the whole query result.
type Result struct {
	Threads        []Thread     `json:"threads"`
	Site           *SiteSummary `json:"site"`
	ScannedCommits int          `json:"scanned_commits"`
	Truncated      bool         `json:"truncated"`
	Omitted        []string     `json:"omitted"`
	// NextBefore is the `<date>|<pointer>` cursor of the last retained record
	// when an older page remains (order "time" only).
	NextBefore string `json:"next_before,omitempty"`

	// isSite drives the compact `site:` line and is not serialized.
	isSite bool
	// detail and order carry the effective Options.Detail / order to the
	// formatters; pathFilter carries Options.Paths for thread path samples.
	detail     string
	order      string
	pathFilter []string
}

// Query executes a rationale search over root. runner defaults to real git.
func Query(ctx context.Context, runner wsgit.Runner, root string, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if runner == nil {
		runner = wsgit.ExecRunner{}
	}
	if err := validateOptions(opts); err != nil {
		return Result{}, err
	}

	since, until, err := parseDateBounds(opts.Since, opts.Until)
	if err != nil {
		return Result{}, err
	}

	parentCtx := ctx
	timeout := scanTimeout
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parentCtx, timeout)
		defer cancel()
	}

	var res Result
	switch {
	case opts.Site != "":
		res, err = querySite(ctx, runner, root, opts, since, until)
	case opts.Pickaxe != "":
		res, err = queryPickaxe(ctx, runner, root, opts, since, until)
	default:
		res, err = queryScan(ctx, runner, root, opts, since, until)
	}
	if err != nil {
		return Result{}, classifyScanError(parentCtx, ctx, timeout, err)
	}
	return res, nil
}

// classifyScanError distinguishes caller cancellation, caller deadline expiry,
// and the internal scan timeout so cancellations are never misreported as
// timeouts and timeouts advise narrowing the query.
func classifyScanError(parentCtx, scanCtx context.Context, timeout time.Duration, err error) error {
	if errors.Is(parentCtx.Err(), context.Canceled) {
		if !errors.Is(err, context.Canceled) {
			return fmt.Errorf("%w: %w", err, context.Canceled)
		}
		return err
	}
	if errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("rationale scan exceeded deadline; narrow the query with since or paths: %w", context.DeadlineExceeded)
	}
	if errors.Is(scanCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("rationale scan timed out after %s; narrow the query with since or paths: %w", timeout, context.DeadlineExceeded)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("rationale scan timed out; narrow the query with since or paths: %w", err)
	}
	return err
}

// validateOptions enforces the mutually exclusive addressing modes and glob
// syntax up front, so a malformed request is an error rather than an empty
// result.
func validateOptions(opts Options) error {
	modes := 0
	if len(opts.Paths) > 0 {
		modes++
	}
	if opts.Site != "" {
		modes++
	}
	if opts.Pickaxe != "" {
		modes++
	}
	if modes > 1 {
		return fmt.Errorf("paths, site, and pickaxe are mutually exclusive; pass at most one")
	}
	for _, p := range opts.Paths {
		if err := validateGlob(p); err != nil {
			return err
		}
	}
	if opts.Site != "" && strings.TrimSpace(opts.Site) == "" {
		return fmt.Errorf("site may not be blank")
	}
	if opts.Pickaxe != "" && strings.TrimSpace(opts.Pickaxe) == "" {
		return fmt.Errorf("pickaxe may not be blank")
	}
	return nil
}

// scanSince preserves historical inputs that can affect surviving records:
// ticket path inheritance and corpus-wide BM25 statistics. Thread linking and
// title/status come from each surviving record and need no historical commits.
func scanSince(opts Options, since string, tickets bool) string {
	if len(tokenize(opts.Query)) > 0 || (tickets && len(opts.Paths) > 0 && kindSet(opts.Kinds)["ticket"]) {
		return ""
	}
	return since
}

// queryScan handles default, path, and text-query modes: scan all of HEAD plus
// every ticket, filter, rank, and group.
func queryScan(ctx context.Context, runner wsgit.Runner, root string, opts Options, since, until string) (Result, error) {
	scanFrom := scanSince(opts, since, true)
	pathspecs := scanPathspecs(opts)
	var (
		commits   []rawCommit
		truncated bool
		served    bool
	)
	if opts.CommitSource != nil && len(pathspecs) == 0 {
		commits, served = sourceCommits(ctx, opts.CommitSource, root, scanFrom)
	}
	if !served {
		// A source that failed because ctx ended must not start the git
		// fallback on a done context; Query classifies ctx's error.
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		var err error
		commits, truncated, err = scanCommits(ctx, runner, root, "", scanFrom, pathspecs)
		if err != nil {
			return Result{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	tickets, err := scanTickets(root)
	if err != nil {
		return Result{}, err
	}
	records := buildRecords(commits, tickets)
	res := assemble(records, opts, since, until)
	res.ScannedCommits = len(commits)
	res.Truncated = truncated
	if truncated {
		res.Omitted = append(res.Omitted, fmt.Sprintf("truncated at %d", scanCap))
	}
	return res, nil
}

// queryPickaxe handles pickaxe mode: a `git log -S` scan, commit records only.
func queryPickaxe(ctx context.Context, runner wsgit.Runner, root string, opts Options, since, until string) (Result, error) {
	commits, truncated, err := scanCommits(ctx, runner, root, opts.Pickaxe, scanSince(opts, since, false), nil)
	if err != nil {
		return Result{}, err
	}
	records := buildRecords(commits, nil)
	res := assemble(records, opts, since, until)
	res.ScannedCommits = len(commits)
	res.Truncated = truncated
	if truncated {
		res.Omitted = append(res.Omitted, fmt.Sprintf("truncated at %d", scanCap))
	}
	return res, nil
}

// querySite handles site mode: resolve the address, walk the `git log -L`
// chain, build commit records only, and attach the chain summary.
func querySite(ctx context.Context, runner wsgit.Runner, root string, opts Options, since, until string) (Result, error) {
	site, err := parseSite(ctx, runner, root, opts.Site, opts.Occurrence)
	if err != nil {
		return Result{}, err
	}
	commits, chainTruncated, err := scanSiteChain(ctx, runner, root, site)
	if err != nil {
		return Result{}, err
	}
	records := buildRecords(commits, nil)
	res := assemble(records, opts, since, until)
	res.ScannedCommits = len(commits)
	res.isSite = true

	summary := &SiteSummary{Changes: len(commits), Truncated: chainTruncated}
	if len(commits) > 0 {
		newest := commits[0]
		summary.LastChanged = &ChainPoint{Hash: newest.hash, Date: newest.date}
		if !chainTruncated {
			oldest := commits[len(commits)-1]
			summary.Introduced = &ChainPoint{Hash: oldest.hash, Date: oldest.date}
		}
	}
	res.Site = summary

	if site.regexForm && opts.Occurrence < 1 && site.matchCount > 1 {
		res.Omitted = append(res.Omitted, fmt.Sprintf("site matched %d locations; used occurrence 1", site.matchCount))
	}
	if chainTruncated {
		res.Omitted = append(res.Omitted, fmt.Sprintf("site chain truncated at %d", siteChainCap))
	}
	res.Omitted = append(res.Omitted, "renames not followed")
	return res, nil
}

// buildRecords turns raw commits and tickets into the flat record list, wiring
// per-stem commit-path unions into ticket records so a ticket record matches a
// path filter through a commit in its thread. It also copies the ticket title
// into Record.Subject so the ranking document is uniform.
func buildRecords(commits []rawCommit, tickets []rawTicket) []Record {
	var commitRecs []Record
	stemCommitPaths := map[string]map[string]bool{}
	for _, c := range commits {
		recs := commitRecords(c)
		commitRecs = append(commitRecs, recs...)
		if len(c.paths) > highFanoutPaths {
			continue
		}
		for _, stem := range extractStems(c.body) {
			if stemCommitPaths[stem] == nil {
				stemCommitPaths[stem] = map[string]bool{}
			}
			for _, p := range c.paths {
				stemCommitPaths[stem][p] = true
			}
		}
	}

	var ticketRecs []Record
	for _, t := range tickets {
		recs := ticketRecords(t)
		extra := stemCommitPaths[t.stem]
		var merged []string
		if len(extra) > 0 && len(recs) > 0 {
			merged = mergePaths(t.paths, extra)
		}
		for i := range recs {
			recs[i].Subject = t.title // ranking document carries the title
			if merged != nil {
				recs[i].Paths = merged
			}
		}
		ticketRecs = append(ticketRecs, recs...)
	}

	return append(commitRecs, ticketRecs...)
}

func mergePaths(existing []string, extra map[string]bool) []string {
	seen := map[string]bool{}
	out := append([]string(nil), existing...)
	for _, p := range existing {
		seen[p] = true
	}
	keys := make([]string, 0, len(extra))
	for p := range extra {
		if !seen[p] {
			keys = append(keys, p)
		}
	}
	sort.Strings(keys)
	return append(out, keys...)
}

// assemble applies every post-scan filter, ranks, caps at limit, and groups the
// surviving records into ordered threads. It sets Omitted's records-past-limit
// note and leaves scan-count/truncation to the caller.
func assemble(records []Record, opts Options, since, until string) Result {
	hasQuery := strings.TrimSpace(opts.Query) != ""
	var queryTokens []string
	var stats bm25
	if hasQuery {
		queryTokens = tokenize(opts.Query)
		if len(queryTokens) == 0 {
			return Result{Threads: []Thread{}}
		}
		stats = newBM25(records)
	}

	kinds := kindSet(opts.Kinds)
	stemFilter := stringSet(opts.Stems)
	compiledPaths := compileGlobs(opts.Paths)

	// Filter.
	candidates := records[:0:0]
	for _, rec := range records {
		if !kinds[rec.Kind] {
			continue
		}
		if !dateInBounds(rec.Date, since, until) {
			continue
		}
		if len(stemFilter) > 0 && !recordInStems(rec, stemFilter) {
			continue
		}
		if opts.ExcludeStem != "" && recordExcluded(rec, opts.ExcludeStem) {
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
		candidates = append(candidates, rec)
	}

	order := effectiveOrder(opts.Order, opts.Query)
	sortRecords(candidates, order)

	limit := effectiveLimit(opts.Limit)
	matched := len(candidates)
	if matched > limit {
		candidates = candidates[:limit]
	}

	res := Result{Threads: groupThreads(candidates, order)}
	if matched > limit {
		res.Omitted = append(res.Omitted, fmt.Sprintf("%d records past limit", matched-limit))
	}
	return res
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

// sortRecords orders records by relevance (score desc, then date desc, then
// hash) or time (date desc, then hash). Pointer breaks final ties for stability.
func sortRecords(records []Record, order string) {
	sort.SliceStable(records, func(i, j int) bool {
		a, b := records[i], records[j]
		if order == "relevance" && a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Date != b.Date {
			return a.Date > b.Date
		}
		return a.Pointer() < b.Pointer()
	})
}

// groupThreads assembles the capped record list into threads. A record appears
// under each of its thread keys but was counted once against the limit. Threads
// are ordered by their best record; records within a thread are date descending.
func groupThreads(records []Record, order string) []Thread {
	index := map[string]*Thread{}
	var keysInOrder []string
	best := map[string]Record{}
	for _, rec := range records {
		for _, key := range rec.threadKeys() {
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
	}

	threads := make([]Thread, 0, len(keysInOrder))
	for _, key := range keysInOrder {
		th := index[key]
		sortRecords(th.Records, "time") // within a thread, always date descending
		threads = append(threads, *th)
	}
	sort.SliceStable(threads, func(i, j int) bool {
		return recordRanksBefore(best[threadKey(threads[i])], best[threadKey(threads[j])], order)
	})
	return threads
}

func threadKey(t Thread) string {
	if t.Stem == "" {
		return noTicket
	}
	return t.Stem
}

// recordRanksBefore reports whether a should sort before b under the order.
func recordRanksBefore(a, b Record, order string) bool {
	if order == "relevance" && a.Score != b.Score {
		return a.Score > b.Score
	}
	if a.Date != b.Date {
		return a.Date > b.Date
	}
	return a.Pointer() < b.Pointer()
}

func recordInStems(rec Record, stems map[string]bool) bool {
	for _, key := range rec.threadKeys() {
		if stems[key] {
			return true
		}
	}
	return false
}

// recordExcluded drops the excluded ticket's own records, commits naming only
// that stem, and commits touching only that ticket's document.
func recordExcluded(rec Record, exclude string) bool {
	if rec.Kind == "ticket" {
		return rec.Stem == exclude
	}
	if len(rec.Stems) == 1 && rec.Stems[0] == exclude {
		return true
	}
	// Drafting and move commits belong to their own ticket even when their
	// messages cite related stems. Mixed ticket-and-code paths remain eligible.
	return len(rec.Paths) > 0 && allPathsOwnTicketDoc(rec.Paths, exclude)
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
