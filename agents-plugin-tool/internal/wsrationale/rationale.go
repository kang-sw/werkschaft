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
	"strings"
	"time"
	"unsafe"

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
// timeouts. Timeouts advise narrowing the query, except that one spent waiting
// for other corpus builds advises a retry.
func classifyScanError(parentCtx, scanCtx context.Context, timeout time.Duration, err error) error {
	if errors.Is(parentCtx.Err(), context.Canceled) {
		if !errors.Is(err, context.Canceled) {
			return fmt.Errorf("%w: %w", err, context.Canceled)
		}
		return err
	}
	advice := `narrow paths. The since filter reduces commit scanning only without a tokenized text query. For paths, also exclude ticket from kinds (use kinds: ["commit"])`
	if errors.Is(err, errBuildSlotDeadline) {
		advice = "Other history indexes are being built. Retry shortly"
	}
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

	scanned := len(commits) // finish must not keep the commits alive
	finish := func(res Result) Result {
		res.ScannedCommits = scanned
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
	return queryScanCached(ctx, root, opts, since, until, commits, truncatedAt, pathspecs,
		corpusCacheKey{root: root, scanSince: scanFrom, sinceUnix: q.SinceUnix, pathspecs: encodeScanPathspecs(pathspecs), scanCap: capN}, finish)
}

// queryScanCached is queryScan with a corpus cache. Commits were already
// acquired by the caller (the cache never skips acquisition). Their digest and
// that of the live ticket files, read here without retaining them, validate a
// hit against the exact current content while skipping ticket parsing and
// record/BM25 construction. A miss goes through CorpusCache.acquire, which
// shares one build between concurrent misses, and every build takes the
// cache's build slot. No lock is held across reads, digests, sizing, or
// assembly. A read error or cancellation before the lookup counts nothing.
func queryScanCached(ctx context.Context, root string, opts Options, since, until string, commits []rawCommit, truncatedAt int, pathspecs []string, key corpusCacheKey, finish func(Result) Result) (Result, error) {
	cache := opts.CorpusCache
	commitDig, err := digestCommits(ctx, commits, truncatedAt)
	if err != nil {
		return Result{}, err
	}
	tickets, err := digestTicketFiles(ctx, root)
	if err != nil {
		return Result{}, err
	}
	entry := cache.lookup(key)
	if entry != nil && validateCorpus(ctx, entry, commitDig, tickets.digest) {
		cache.recordHit()
	} else {
		if entry != nil {
			// A validation miss caused by cancellation is an error, never a
			// fallthrough into the miss parse/build path.
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
		}
		in := corpusInputs{
			key:              key,
			commits:          commits,
			truncatedAt:      truncatedAt,
			commitDigest:     commitDig,
			ticketRoot:       root,
			ticketDigest:     tickets.digest,
			ticketCount:      tickets.count,
			ticketTotalBytes: tickets.totalBytes,
			pathspecPrefixes: pathspecLiteralPrefixes(pathspecs),
		}
		needStats := len(tokenize(opts.Query)) > 0
		entry, err = cache.acquire(ctx, in, entry, func(ctx context.Context, retain bool) (*corpusCacheEntry, error) {
			return cache.withBuildSlot(ctx, func() (*corpusCacheEntry, error) {
				return buildCorpus(ctx, in, needStats, retain)
			})
		})
		if err != nil {
			return Result{}, err
		}
	}
	res, err := assembleCorpus(ctx, cache, entry, opts, since, until)
	if err != nil {
		return Result{}, err
	}
	return finish(res), nil
}

// buildCorpus builds the records, plus the BM25 statistics when the query
// needs them. Records own all of their data, so neither the commits nor the
// ticket bytes stay reachable through the entry. Tickets are read again one
// file at a time. With retain set they are digested as they are parsed, so the
// entry carries the digest of the very bytes behind its records. If that is
// not the digest the caller validated with, the entry is unstoreable.
func buildCorpus(ctx context.Context, in corpusInputs, needStats, retain bool) (*corpusCacheEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := newRecordBuilder()
	for i, c := range in.commits {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		b.addCommit(c)
	}
	entry := &corpusCacheEntry{key: in.key, commitDigest: in.commitDigest}
	if in.ticketRoot != "" {
		if err := b.addTicketFiles(ctx, in, entry, retain); err != nil {
			return nil, err
		}
	} else if err := b.addLiveTickets(ctx, in, entry, retain); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entry.records = b.records()
	if needStats {
		stats, err := newBM25(ctx, entry.records)
		if err != nil {
			return nil, err
		}
		entry.stats = &stats
	}
	if retain && !entry.unstoreable {
		entry.size = corpusEntrySize(in.key, entry.records, entry.stats)
	}
	return entry, nil
}

// addTicketFiles streams the live tickets of in.ticketRoot into the builder.
func (b *recordBuilder) addTicketFiles(ctx context.Context, in corpusInputs, entry *corpusCacheEntry, digest bool) error {
	d := newDigestWriter(ticketDigestDomain)
	var count int
	var totalBytes int64
	err := walkTicketFiles(ctx, in.ticketRoot, func(statusDir, status, name, stem string, raw []byte) error {
		if digest {
			writeTicketDigestRecord(d, statusDir, status, name, stem, raw)
			count++
			totalBytes += int64(len(raw))
		}
		// This view spares a copy of every ticket. It is sound because the
		// builder keeps no reference to it, and raw is overwritten only after
		// this call.
		body := unsafe.String(unsafe.SliceData(raw), len(raw))
		b.addTicketBody(stem, status, body, in.pathspecPrefixes)
		return nil
	})
	if err != nil || !digest {
		return err
	}
	entry.ticketDigest = finishTicketDigest(d, count, totalBytes)
	entry.unstoreable = entry.ticketDigest != in.ticketDigest
	return nil
}

// addLiveTickets adds the in-memory tickets of in to the builder.
func (b *recordBuilder) addLiveTickets(ctx context.Context, in corpusInputs, entry *corpusCacheEntry, digest bool) error {
	if digest {
		sum, err := digestLiveTickets(ctx, in.tickets)
		if err != nil {
			return err
		}
		entry.ticketDigest = sum.digest
	}
	for i, t := range in.tickets {
		if i%ticketScanCtxStride == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		b.addTicketBody(t.stem, t.status, t.body, in.pathspecPrefixes)
	}
	return nil
}

// assembleCorpus scores and pages one query over entry, attaching BM25
// statistics to a retained entry that lacked them. assemblePage never mutates
// its input records, so this runs lock-free on shared records and only the
// returned page's slices are detached afterwards.
func assembleCorpus(ctx context.Context, cache *CorpusCache, entry *corpusCacheEntry, opts Options, since, until string) (Result, error) {
	preset, _ := cache.statsSnapshot(entry)
	var built *bm25
	res, err := assemblePage(ctx, entry.records, opts, since, until, nil, preset, func(stats bm25) {
		built = &stats
	})
	if err != nil {
		return Result{}, err
	}
	detachPageRecords(&res)
	if built != nil {
		cache.putStats(entry, *built)
	}
	return res, nil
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
