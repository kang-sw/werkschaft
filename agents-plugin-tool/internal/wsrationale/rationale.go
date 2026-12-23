// Package wsrationale implements the read-only rationale.query MCP tool: a
// lexical search over recorded rationale — commit `## AI Context` and
// `## Ticket Updates` bullets and ticket decision sections — addressed by path
// globs, a code site (git log -L), a pickaxe string (git log -S), or a text
// query. It writes nothing: every source it reads (commit bodies, ticket files)
// is ground truth that does not rot. An optional CommitSource (implemented by
// the SQLite-backed internal/wsrationalecache; this package stays SQLite-free)
// may supply immutable commit records for pathless and literal-prefix scans.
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
	// defaultLimit counts threads in both detail modes; detail "full" restores
	// fields and byte budgets, never the implicit limit.
	defaultLimit    = 12
	maxLimit        = 100
	noTicket        = "(no ticket)"
	pastLimitSuffix = " threads past limit"

	// maxQuotesPerThread caps the records a compact thread renders; hidden
	// records still count as visited by their page (see jsonThread.TotalRecords).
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
	// IncludeMerges overrides the mode default: paths exclude merges; other modes include them.
	IncludeMerges *bool
	Limit         int // distinct threads in a contiguous prefix of ranked records

	// Before filters candidates before ranking in both orders. A date alone
	// keeps older dates. A date|seconds|pointer cursor resumes in time order.
	// Legacy date|pointer cursors compare only the date and pointer.
	Before string
	// Detail is "" / DetailCompact (default) or DetailFull.
	Detail string

	// CommitSource supplies pathless history. Literal pathspecs can reuse
	// complete history with Git selecting the matching OIDs. Failure falls
	// back to bounded Git scanning. Pickaxe and site scans ignore it.
	CommitSource CommitSource

	// CorpusCache optionally retains the built records (and BM25 statistics
	// once a text query has built them) for the acquired corpus, keyed by
	// (root, scanSince, effective sinceUnix, scanPathspecs, scanCap) and
	// validated against the freshly acquired commits and exact live ticket
	// bytes on every query. Nil means uncached (the legacy path). Pickaxe
	// and site scans ignore it.
	CorpusCache *CorpusCache
}

// Record is one bullet or paragraph of rationale with a pointer back to its
// source.
type Record struct {
	// Provenance is filled by the caller for commit records only.
	Provenance *wsprovenance.Provenance `json:"provenance,omitempty"`
	Kind       string                   `json:"kind"`
	Hash       string                   `json:"-"`
	// ParentCount comes from git's parent header; tickets leave it zero.
	ParentCount int    `json:"-"`
	Stem        string `json:"-"`
	Section     string `json:"-"`
	Status      string `json:"-"`
	Date        string `json:"date"`
	// committerUnix is the commit's committer timestamp in seconds (%ct);
	// zero for tickets and undated records. Same-day ordering breaks ties
	// with it before Pointer, newest committer timestamp first.
	committerUnix int64
	Subject       string   `json:"subject,omitempty"`
	Text          string   `json:"text"`
	Paths         []string `json:"paths,omitempty"`
	// Stems is in canonical priority order for commit records (touched
	// ticket documents, then `## Ticket Updates` mentions, then first
	// mention; see prioritizeStems); the primary thread is the first stem
	// allowed by the active stems / exclude_stem filters.
	Stems []string `json:"stems,omitempty"`
	// OtherStems lists the record's stems other than the canonical primary
	// thread it is grouped under. Shared read-only by a commit's bullets.
	OtherStems []string `json:"other_stems,omitempty"`
	Score      float64  `json:"score"`

	// groupThreads stores each record's rank after relevance grouping in seq.
	// Byte bounds trim the highest seq first.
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

// threadKeys returns every thread stem a record matches for the stems filter.
// A commit with no stem matches the (no ticket) thread. Grouping uses only one
// of them (primaryKey).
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
	// match the query's paths filter first. Compact and JSON views sample them.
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
	// NextBefore is the `<date>|<ts>|<pointer>` cursor of the last retained
	// record when an older page remains (order "time" only). Readers also
	// accept legacy `<date>` and `<date>|<pointer>` cursors, and old readers
	// can parse the new form only as text; see parseBefore.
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
	if _, err := parseBefore(opts.Before); err != nil {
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
	const advice = `narrow paths. The since filter reduces commit scanning only without a tokenized text query. For paths, also exclude ticket from kinds (use kinds: ["commit"])`
	if errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("rationale scan exceeded deadline. %s: %w", advice, context.DeadlineExceeded)
	}
	if errors.Is(scanCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("rationale scan timed out after %s. %s: %w", timeout, advice, context.DeadlineExceeded)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("rationale scan timed out. %s: %w", advice, err)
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
	switch opts.Detail {
	case "", DetailCompact, DetailFull:
	default:
		return fmt.Errorf("detail must be %q or %q: %q", DetailCompact, DetailFull, opts.Detail)
	}
	return nil
}

// effectiveDetail normalizes Options.Detail; "" means compact.
func effectiveDetail(detail string) string {
	if detail == DetailFull {
		return DetailFull
	}
	return DetailCompact
}

// effectiveIncludeMerges resolves the merge policy: an explicit *bool wins;
// otherwise paths modes (even combined with query/since/kinds) exclude merges
// and every other mode (query-only, site, pickaxe, unscoped) includes them.
func effectiveIncludeMerges(opts Options) bool {
	if opts.IncludeMerges != nil {
		return *opts.IncludeMerges
	}
	return len(opts.Paths) == 0
}

// isMergeRecord reports whether a record comes from a merge commit
// (parent_count >= 2 from the git header). Ticket records carry 0.
func isMergeRecord(rec Record) bool {
	return rec.ParentCount >= 2
}

// partitionMergeRecords stably partitions records into non-merge records
// first, then merge records, preserving relative order within each part.
// It returns a copy so callers' record slices (and their seq/rank indexes)
// are never reordered in place.
func partitionMergeRecords(records []Record) []Record {
	if len(records) == 0 {
		return records
	}
	out := make([]Record, 0, len(records))
	for _, rec := range records {
		if !isMergeRecord(rec) {
			out = append(out, rec)
		}
	}
	for _, rec := range records {
		if isMergeRecord(rec) {
			out = append(out, rec)
		}
	}
	return out
}

// mergeExcludedNote is the Result.Omitted hint emitted when the merge
// policy excluded at least one distinct merge commit.
func mergeExcludedNote(count int) string {
	return fmt.Sprintf("%d merge commits excluded; re-query with include_merges: true", count)
}

// isMergeExcludedNote recognizes mergeExcludedNote notes so byte-budget
// floors can preserve the count and re-query hint instead of dropping them.
func isMergeExcludedNote(note string) bool {
	return strings.Contains(note, "merge commits excluded")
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

const ctxCheckStride = 256

// queryScan handles default, path, and text-query modes: scan all of HEAD plus
// every ticket, filter, rank, and group. The effective since boundary and
// the scan cap are resolved once here and shared by CommitSource
// acquisition, Git OID selection/fallback, and the corpus-cache key.
// Pickaxe and site scans are separate and resolve their own.
func queryScan(ctx context.Context, runner wsgit.Runner, root string, opts Options, since, until string) (Result, error) {
	scanFrom := scanSince(opts, since, true)
	pathspecs := scanPathspecs(opts)
	capN := scanCap
	q, err := commitQueryForScan(scanFrom)
	if err != nil {
		return Result{}, err
	}
	var (
		commits     []rawCommit
		truncatedAt int
		served      bool
	)
	if opts.CommitSource != nil {
		commits, truncatedAt, served = sourceCommitsQuery(ctx, opts.CommitSource, runner, root, q, pathspecs, capN)
	}
	if !served {
		// A source that failed because ctx ended must not start the git
		// fallback on a done context; Query classifies ctx's error.
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		var truncated bool
		commits, truncated, err = scanCommitsQuery(ctx, runner, root, q, pathspecs, capN)
		if truncated {
			truncatedAt = capN
		}
		if err != nil {
			return Result{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	finish := func(res Result) Result {
		res.ScannedCommits = len(commits)
		// Truncated ORs the scan window with assemble's limit cut; NextBefore never
		// derives from either flag.
		res.Truncated = res.Truncated || truncatedAt > 0
		if truncatedAt > 0 {
			res.Omitted = append(res.Omitted, fmt.Sprintf("truncated at %d", truncatedAt))
		}
		return res
	}

	if opts.CorpusCache == nil {
		tickets, err := scanTickets(ctx, root)
		if err != nil {
			return Result{}, err
		}
		records, err := buildRecords(ctx, commits, tickets)
		if err != nil {
			return Result{}, err
		}
		res, err := assemble(ctx, records, opts, since, until)
		if err != nil {
			return Result{}, err
		}
		return finish(res), nil
	}
	return queryScanCached(ctx, root, opts, since, until, commits, truncatedAt,
		corpusCacheKey{root: root, scanSince: scanFrom, sinceUnix: q.SinceUnix, pathspecs: encodeScanPathspecs(pathspecs), scanCap: capN}, finish)
}

// queryScanCached is queryScan with a corpus cache. Commits were already
// acquired by the caller (the cache never skips acquisition); tickets are
// live-read here so a hit can be validated against exact current bytes
// while skipping ticket parsing and record/BM25 construction. A miss
// preflights admission from lengths alone, then parses and builds records
// once over an owned commit snapshot (detached from caller/git backing)
// and the owned live ticket files, so the built records are retained
// as-is with their shared slices intact. No lock is held across reads,
// validation, sizing, snapshot, or assembly, and assemblePage never
// mutates its input records, so hits assemble lock-free on the retained
// records and only the returned page's slices are detached afterwards.
func queryScanCached(ctx context.Context, root string, opts Options, since, until string, commits []rawCommit, truncatedAt int, key corpusCacheKey, finish func(Result) Result) (Result, error) {
	cache := opts.CorpusCache
	candidate := cache.lookup(key)
	liveTickets, err := readTicketFiles(ctx, root)
	if err != nil {
		return Result{}, err
	}
	if candidate != nil {
		if validateCorpus(ctx, candidate, commits, truncatedAt, liveTickets) {
			cache.recordHit()
			var preset *bm25
			if stats, ok := cache.statsSnapshot(candidate); ok {
				preset = stats
			}
			var built *bm25
			res, err := assemblePage(ctx, candidate.records, opts, since, until, nil, preset, func(stats bm25) {
				cp := stats
				built = &cp
			})
			if err != nil {
				return Result{}, err
			}
			detachPageRecords(&res)
			if built != nil {
				cache.putStats(candidate, *built)
			}
			return finish(res), nil
		}
		// A validation miss caused by cancellation is an error, never a
		// fallthrough into the miss parse/build path.
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
	}
	cache.recordMiss()
	admit, err := cache.preflight(ctx, key, commits, liveTickets)
	if err != nil {
		return Result{}, err
	}
	tickets, err := parseLiveTicketsCtx(ctx, liveTickets)
	if err != nil {
		return Result{}, err
	}
	srcCommits := commits
	if admit {
		srcCommits, err = snapshotRawCommits(ctx, commits)
		if err != nil {
			return Result{}, err
		}
	} else {
		cache.recordBypass()
	}
	records, err := buildRecords(ctx, srcCommits, tickets)
	if err != nil {
		return Result{}, err
	}
	var captured *bm25
	res, err := assemblePage(ctx, records, opts, since, until, nil, nil, func(stats bm25) {
		cp := stats
		captured = &cp
	})
	if err != nil {
		return Result{}, err
	}
	detachPageRecords(&res)
	if admit {
		entry := &corpusCacheEntry{
			key:         key,
			commits:     srcCommits,
			truncatedAt: truncatedAt,
			tickets:     liveTickets,
			records:     records,
			stats:       captured,
		}
		entry.size = corpusEntrySize(key, srcCommits, liveTickets, records, captured)
		cache.put(entry)
	}
	return finish(res), nil
}

// queryPickaxe handles pickaxe mode: a `git log -S` scan, commit records only.
func queryPickaxe(ctx context.Context, runner wsgit.Runner, root string, opts Options, since, until string) (Result, error) {
	commits, truncated, err := scanCommits(ctx, runner, root, opts.Pickaxe, scanSince(opts, since, false), nil)
	if err != nil {
		return Result{}, err
	}
	res, err := assembleProjected(ctx, runner, root, commits, opts, since, until)
	if err != nil {
		return Result{}, err
	}
	res.ScannedCommits = len(commits)
	res.Truncated = res.Truncated || truncated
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
	res, err := assembleProjected(ctx, runner, root, commits, opts, since, until)
	if err != nil {
		return Result{}, err
	}
	res.ScannedCommits = len(commits)
	res.isSite = true
	res.Truncated = res.Truncated || chainTruncated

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

// buildRecords turns raw commits and tickets into the flat record list, wiring
// per-stem commit-path unions into ticket records so a ticket record matches a
// path filter through a commit in its thread. It also copies the ticket title
// into Record.Subject so the ranking document is uniform.
func buildRecords(ctx context.Context, commits []rawCommit, tickets []rawTicket) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var commitRecs []Record
	stemCommitPaths := map[string]map[string]bool{}
	for i, c := range commits {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		recs := commitRecords(c)
		for j := range recs {
			recs[j].ParentCount = c.parentCount
		}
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
	for i, t := range tickets {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		recs := ticketRecords(t)
		extra := stemCommitPaths[t.stem]
		var merged []string
		if len(extra) > 0 && len(recs) > 0 {
			merged = mergePaths(t.paths, extra)
		}
		for j := range recs {
			recs[j].Subject = t.title // ranking document carries the title
			if merged != nil {
				recs[j].Paths = merged
			}
		}
		ticketRecs = append(ticketRecs, recs...)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append(commitRecs, ticketRecs...), nil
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
