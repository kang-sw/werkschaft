package wscodeindex

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/odvcencio/gotreesitter"
)

const (
	// writeBatchBlobs and writeBatchSymbols bound one write transaction of
	// parsed blobs and their mappings, so a cold index commits progress that
	// survives cancellation and holds the write lock only briefly.
	writeBatchBlobs   = 256
	writeBatchSymbols = 32768
	// racyWindow treats a dirty file modified this close to its last read as
	// possibly changed within one timestamp tick, so it is read again.
	racyWindow = 2 * time.Second
	// lastSeenRefresh rewrites worktrees.last_seen at most this often when
	// nothing else changed.
	lastSeenRefresh = time.Hour
)

// readMappingSQL is the point lookup of one stored path on the
// worktree_files primary key, with its blob's parse outcome from the blobs
// primary key.
const readMappingSQL = `SELECT wf.blob_oid, wf.parser_version, wf.dirty,
  COALESCE(b.has_error, 0), COALESCE(b.tier1, 0), COALESCE(b.tier2, 0), COALESCE(b.truncated, 0)
FROM worktree_files wf LEFT JOIN blobs b ON b.blob_oid = wf.blob_oid AND b.parser_version = wf.parser_version
WHERE wf.worktree_id = ? AND wf.path = ?`

// blobOutcomeSQL reads one blob's outcome; no row means the blob is
// not stored. Args: blob_oid, parser_version.
const blobOutcomeSQL = `SELECT has_error, tier1, tier2, truncated FROM blobs WHERE blob_oid = ? AND parser_version = ?`

// mappedBlobsFromSQL selects one worktree's mapped files with their blobs.
// CROSS JOIN pins the worktree's mapping as the outer loop. Args: worktree_id.
const mappedBlobsFromSQL = `
FROM worktree_files wf CROSS JOIN blobs b ON b.blob_oid = wf.blob_oid AND b.parser_version = wf.parser_version
WHERE wf.worktree_id = ?`

// listBlobIssuesSQL lists the files whose blob had a parse error or was
// truncated, each with its blob's outcome.
const listBlobIssuesSQL = `SELECT wf.path, b.has_error, b.tier1, b.tier2, b.truncated` + mappedBlobsFromSQL +
	` AND (b.has_error = 1 OR b.truncated = 1)`

// countBlobErrorsSQL counts the files whose blob had a parse error, those
// without any symbol first.
// Tests check a refresh's counts against it.
const countBlobErrorsSQL = `SELECT COALESCE(SUM(b.tier1 = 0 AND b.tier2 = 0), 0), COALESCE(SUM(b.tier1 > 0 OR b.tier2 > 0), 0)` +
	mappedBlobsFromSQL + ` AND b.has_error = 1`

// blobErrState classifies a stored blob's parse outcome, a property of its
// bytes and parser version.
type blobErrState uint8

const (
	blobErrNone        blobErrState = iota // parsed without an error
	blobErrNoSymbols                       // has_error and no symbol: the index serves nothing for it
	blobErrRecoverable                     // has_error, but symbols were still extracted
)

func blobErrStateOf(hasError bool, tier1, tier2 int) blobErrState {
	switch {
	case !hasError:
		return blobErrNone
	case tier1 == 0 && tier2 == 0:
		return blobErrNoSymbols
	}
	return blobErrRecoverable
}

// blobOutcome is what a stored blob says about its extraction. truncated
// means that an extraction bound left definitions out. It is independent of
// err: a truncated blob may have parsed cleanly, or have no symbols.
type blobOutcome struct {
	err       blobErrState
	truncated bool
}

// scanBlobOutcome scans dest, then has_error, tier1, tier2, and truncated.
func scanBlobOutcome(scan func(...any) error, dest ...any) (blobOutcome, error) {
	var (
		hasError, truncated bool
		tier1, tier2        int
	)
	if err := scan(append(dest, &hasError, &tier1, &tier2, &truncated)...); err != nil {
		return blobOutcome{}, err
	}
	return blobOutcome{err: blobErrStateOf(hasError, tier1, tier2), truncated: truncated}, nil
}

type mapping struct {
	oid, version string
	dirty        bool
	// outcome is the mapped blob's outcome. Only readMapping sets it; a
	// full refresh counts outcomes in SQL instead.
	outcome blobOutcome
}

// maps reports whether m already maps its path to this blob and dirtiness.
func (m mapping) maps(oid, version string, dirty bool) bool {
	return m.oid == oid && m.version == version && m.dirty == dirty
}

type blobKey struct{ oid, lang string }

type pathRef struct {
	path  string
	dirty bool
}

type parseJob struct {
	key   blobKey
	data  []byte
	lang  *gotreesitter.Language
	paths []pathRef
}

// parseResult reaches the writer. parsed carries a new blob; otherwise the
// paths map to a blob already stored (or, when unchanged, need no write).
type parseResult struct {
	key       blobKey
	parsed    bool
	unchanged bool
	failed    bool
	symbols   []Symbol
	hasError  bool
	truncated bool
	paths     []pathRef
	outcome   blobOutcome // of an already stored blob
}

// finalMap is a mapping finish writes. outcome is the stored blob's,
// unless this refresh parsed the blob itself (see batchOutcome).
type finalMap struct {
	key     blobKey
	path    pathRef
	outcome blobOutcome
}

// refresher is the state of one refresh call. It is discarded afterwards,
// together with the request's Env and OpenDirty.
type refresher struct {
	ctx    context.Context
	db     *sql.DB
	loader *grammarLoader
	slots  chan struct{}
	opts   Options
	git    *codeGit
	info   gitWorktreeInfo
	root   string

	// worktreeID and revision are the row this refresh attached to and
	// the revision it last committed or observed; every write claims them.
	worktreeID int64
	revision   string
	marker     sql.NullString
	lastSeen   int64
	langs      map[string]*langState
	exists     *sql.Stmt

	existing  map[string]mapping
	mapped    map[string]bool
	finalMaps []finalMap

	// untracked holds this refresh's "??" status paths. A path-targeted
	// refresh sets carry, the previous overlay entries it keeps verbatim
	// without touching their files or rows. distrust holds the hinted paths,
	// whose previous fingerprint is never trusted: they are read again
	// whatever their size and mtime.
	untracked map[string]bool
	carry     map[string]overlayEntry
	distrust  map[string]bool

	// Written by the producer while the pipeline runs. overlay holds at
	// most maxOverlayPaths entries; overlayUnmapped lists its entries
	// without a fingerprint, newest last, and overlayDropped records that a
	// status path was left out.
	overlay         map[string]overlayEntry
	overlayUnmapped []string
	overlayDropped  bool
	dirtyPending    map[string]int
	missing         int
	readFailures    int
	// deniedSeen counts the changed paths, read or carried, whose entry is
	// denied, before the overlay bound may have dropped some of them.
	deniedSeen int

	pending       map[string]int
	lost          int
	parseFailures int // blobs this refresh parsed and failed
	truncated     bool

	// parseFailed and recoverableErrors count every mapped file of the
	// worktree by its blob's outcome, whichever refresh parsed it (see
	// snapshot). A full refresh counts them in SQL; an incremental one adds
	// the revisited paths' difference to the previous counts, from
	// finalOutcome (the outcome of each revisited path that ends up mapped)
	// and batchOutcome (the stored outcome of each blob it parsed). Only the
	// writer goroutine touches the maps. failed holds the paths parseFailed
	// counts, and truncatedPaths those whose blob is truncated (unlike
	// truncated, the bound on listed files), both kept the same two ways.
	parseFailed, recoverableErrors int
	failed, truncatedPaths         failedPaths
	finalOutcome                   map[string]blobOutcome
	batchOutcome                   map[blobKey]blobOutcome

	phases refreshPhases

	// full is set by runFull; bulk records that the pipeline flushed a
	// batch on its size threshold. Together they mark a bulk cold index,
	// which checkpoints the WAL once after its final commit.
	full, bulk bool
}

// langState is one grammar's availability for the duration of a refresh.
type langState struct {
	lang    *gotreesitter.Language
	release func() // the loader lease on lang, dropped by releaseLanguages
	status  string
	err     error
}

// language looks a grammar up once per refresh. The lease it takes is held
// until releaseLanguages, because parse jobs carry lang to the workers.
func (r *refresher) language(name string) *langState {
	if st, ok := r.langs[name]; ok {
		return st
	}
	lang, release, status, err := r.loader.lease(r.ctx, r.opts, name)
	st := &langState{lang: lang, release: release, status: status, err: err}
	r.langs[name] = st
	return st
}

// releaseLanguages drops every lease the refresh took. It runs when refresh
// returns, on every path, after the pipeline has joined its parse workers.
func (r *refresher) releaseLanguages() {
	for _, st := range r.langs {
		if st.release != nil {
			st.release()
			st.release = nil
		}
	}
}

// attachWorktree reads, or registers and then reads, the worktree row in one
// statement each, never rewriting an existing row. The (id, revision) read
// here is what every later write of this refresh claims.
func (r *refresher) attachWorktree() error {
	scan := func() error {
		return r.db.QueryRowContext(r.ctx, readWorktreeSQL, r.root).Scan(&r.worktreeID, &r.revision, &r.marker, &r.lastSeen)
	}
	err := scan()
	if errors.Is(err, sql.ErrNoRows) {
		if _, err = r.db.ExecContext(r.ctx, registerWorktreeSQL, r.root, newRevision(), time.Now().Unix()); err == nil {
			err = scan()
		}
	}
	if err != nil {
		return fmt.Errorf("wscodeindex: register worktree: %w", err)
	}
	return nil
}

func (r *refresher) ref() worktreeRef {
	return worktreeRef{root: r.root, id: r.worktreeID, revision: r.revision}
}

// runFull lists all of HEAD and diffs it with the stored mapping.
func (r *refresher) runFull(changes map[string]overlayAction, prevOverlay map[string]overlayEntry) error {
	r.full = true
	clean := map[string]treeEntry{}
	if r.info.head != "" {
		truncated, err := r.lsTree(nil, func(p string, e treeEntry) {
			if _, changed := changes[p]; !changed {
				clean[p] = e
			}
		})
		if err != nil {
			return err
		}
		r.truncated = truncated
	}
	r.existing = map[string]mapping{}
	rows, err := r.db.QueryContext(r.ctx, `SELECT path, blob_oid, parser_version, dirty FROM worktree_files WHERE worktree_id = ?`, r.worktreeID)
	if err != nil {
		return fmt.Errorf("wscodeindex: read mapping: %w", err)
	}
	for rows.Next() {
		var p string
		var m mapping
		if err := rows.Scan(&p, &m.oid, &m.version, &m.dirty); err != nil {
			rows.Close()
			return fmt.Errorf("wscodeindex: read mapping: %w", err)
		}
		r.existing[p] = m
	}
	if err := errors.Join(rows.Close(), rows.Err()); err != nil {
		return fmt.Errorf("wscodeindex: read mapping: %w", err)
	}
	r.pending = map[string]int{}
	if err := r.apply(clean, changes, prevOverlay); err != nil {
		return err
	}
	return r.recountOutcomes()
}

// recountOutcomes sets the worktree's parse-error counts and its failed and
// truncated paths from its whole mapping. Only this recovers a set that
// overflowed.
func (r *refresher) recountOutcomes() error {
	r.parseFailed, r.recoverableErrors = 0, 0
	r.failed, r.truncatedPaths = failedPaths{}, failedPaths{}
	rows, err := r.db.QueryContext(r.ctx, listBlobIssuesSQL, r.worktreeID)
	if err != nil {
		return fmt.Errorf("wscodeindex: count blob outcomes: %w", err)
	}
	for rows.Next() {
		var p string
		o, err := scanBlobOutcome(rows.Scan, &p)
		if err != nil {
			rows.Close()
			return fmt.Errorf("wscodeindex: count blob outcomes: %w", err)
		}
		r.countErrState(o.err, 1)
		if o.err == blobErrNoSymbols {
			r.failed.add(p)
		}
		if o.truncated {
			r.truncatedPaths.add(p)
		}
	}
	if err := errors.Join(rows.Close(), rows.Err()); err != nil {
		return fmt.Errorf("wscodeindex: count blob outcomes: %w", err)
	}
	return nil
}

// lsTree is codeGit.lsTree on HEAD, timed as the ls_tree phase.
func (r *refresher) lsTree(paths []string, emit func(path string, e treeEntry)) (bool, error) {
	defer r.phases.observe(&r.phases.stats.LsTree, time.Now())
	return r.git.lsTree(r.ctx, r.info.objectFormat, paths, emit)
}

// runIncremental revisits only the previous and current status paths: at
// the same HEAD every other path keeps its clean mapping. A path-targeted
// refresh passes every previous overlay path in changes, so nothing is
// restored; its carried paths are neither looked up nor revisited, and
// mappings already read into existing are not read again.
func (r *refresher) runIncremental(changes map[string]overlayAction, previous *snapshot) error {
	var restore []string
	for p := range previous.overlay {
		if _, ok := changes[p]; !ok {
			restore = append(restore, p)
		}
	}
	sort.Strings(restore)
	clean := map[string]treeEntry{}
	if r.info.head != "" && len(restore) > 0 {
		if _, err := r.lsTree(restore, func(p string, e treeEntry) { clean[p] = e }); err != nil {
			return err
		}
	}
	stmt, err := r.db.PrepareContext(r.ctx, readMappingSQL)
	if err != nil {
		return fmt.Errorf("wscodeindex: read mapping: %w", err)
	}
	defer stmt.Close()
	if r.existing == nil {
		r.existing = map[string]mapping{}
	}
	lookup := func(p string) error {
		if _, carried := r.carry[p]; carried {
			return nil
		}
		if _, read := r.existing[p]; read {
			return nil
		}
		m, found, err := readMapping(r.ctx, stmt, r.worktreeID, p)
		if found {
			r.existing[p] = m
		}
		return err
	}
	for _, p := range restore {
		if err := lookup(p); err != nil {
			return err
		}
	}
	for p := range changes {
		if err := lookup(p); err != nil {
			return err
		}
	}
	r.pending = make(map[string]int, len(previous.pending))
	for name, n := range previous.pending {
		r.pending[name] = n
	}
	r.finalOutcome = map[string]blobOutcome{}
	r.batchOutcome = map[blobKey]blobOutcome{}
	if err := r.apply(clean, changes, previous.overlay); err != nil {
		return err
	}
	// Every path whose mapping may have changed was looked up into existing;
	// all others, carried paths included, keep the outcome previous counted.
	r.parseFailed, r.recoverableErrors = previous.parseFailed, previous.recoverableErrors
	var repaired, failed, whole, truncated []string
	for p, m := range r.existing {
		final := r.finalOutcome[p] // zero when p is no longer mapped
		r.countErrState(m.outcome.err, -1)
		if m.outcome.err == blobErrNoSymbols && final.err != blobErrNoSymbols {
			repaired = append(repaired, p)
		}
		if m.outcome.truncated && !final.truncated {
			whole = append(whole, p)
		}
	}
	for p, o := range r.finalOutcome {
		r.countErrState(o.err, 1)
		if o.err == blobErrNoSymbols {
			failed = append(failed, p)
		}
		if o.truncated {
			truncated = append(truncated, p)
		}
	}
	r.failed = previous.failed.update(repaired, failed)
	r.truncatedPaths = previous.truncatedPaths.update(whole, truncated)
	return nil
}

func (r *refresher) countErrState(st blobErrState, n int) {
	switch st {
	case blobErrNoSymbols:
		r.parseFailed += n
	case blobErrRecoverable:
		r.recoverableErrors += n
	}
}

// markMapped records that p ends this refresh mapped to a blob with outcome
// o. Only an incremental refresh keeps the outcome.
func (r *refresher) markMapped(p string, o blobOutcome) {
	r.mapped[p] = true
	if r.finalOutcome != nil {
		r.finalOutcome[p] = o
	}
}

// readMapping reads one stored path with a statement prepared from
// readMappingSQL.
func readMapping(ctx context.Context, stmt *sql.Stmt, worktreeID int64, p string) (mapping, bool, error) {
	var m mapping
	outcome, err := scanBlobOutcome(stmt.QueryRowContext(ctx, worktreeID, p).Scan, &m.oid, &m.version, &m.dirty)
	if errors.Is(err, sql.ErrNoRows) {
		return mapping{}, false, nil
	}
	if err != nil {
		return mapping{}, false, fmt.Errorf("wscodeindex: read mapping: %w", err)
	}
	m.outcome = outcome
	return m, true, nil
}

// apply plans the mapping of clean and changed paths, parses missing blobs,
// and commits the result.
func (r *refresher) apply(clean map[string]treeEntry, changes map[string]overlayAction, prevOverlay map[string]overlayEntry) error {
	exists, err := r.db.PrepareContext(r.ctx, blobOutcomeSQL)
	if err != nil {
		return fmt.Errorf("wscodeindex: prepare: %w", err)
	}
	defer exists.Close()
	r.exists = exists
	r.mapped = make(map[string]bool, len(clean))
	missing := map[blobKey][]pathRef{}
	var order []blobKey
	for _, p := range sortedKeys(clean) {
		e := clean[p]
		version := parserVersion(e.lang)
		if old := r.existing[p]; old.maps(e.oid, version, false) {
			r.markMapped(p, old.outcome)
			continue
		}
		key := blobKey{oid: e.oid, lang: e.lang}
		if _, scheduled := missing[key]; !scheduled {
			o, ok, err := r.blobExists(r.ctx, key)
			if err != nil {
				return err
			}
			if ok {
				r.markMapped(p, o)
				r.finalMaps = append(r.finalMaps, finalMap{key: key, path: pathRef{path: p}, outcome: o})
				continue
			}
			order = append(order, key)
		}
		missing[key] = append(missing[key], pathRef{path: p})
	}
	kept := order[:0]
	for _, key := range order {
		if r.language(key.lang).lang == nil {
			r.pending[key.lang] += len(missing[key])
			delete(missing, key)
			continue
		}
		kept = append(kept, key)
	}
	r.overlay = make(map[string]overlayEntry, min(len(changes), maxOverlayPaths))
	r.overlayUnmapped = nil
	r.overlayDropped = false
	r.dirtyPending = map[string]int{}
	if err := r.pipeline(changes, prevOverlay, missing, kept); err != nil {
		return err
	}
	if err := r.finish(); err != nil {
		return err
	}
	// Only a bulk full refresh pays for the checkpoint; incremental and
	// small refreshes leave the WAL to SQLite's automatic checkpoints.
	if r.full && r.bulk {
		checkpointStore(r.ctx, r.db)
	}
	return nil
}

// blobExists reports whether key's blob is stored, and its outcome.
func (r *refresher) blobExists(ctx context.Context, key blobKey) (blobOutcome, bool, error) {
	return readBlobOutcome(ctx, r.exists, key)
}

// readBlobOutcome looks key's blob up with a statement prepared from
// blobOutcomeSQL.
func readBlobOutcome(ctx context.Context, stmt *sql.Stmt, key blobKey) (blobOutcome, bool, error) {
	o, err := scanBlobOutcome(stmt.QueryRowContext(ctx, key.oid, parserVersion(key.lang)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return blobOutcome{}, false, nil
	}
	if err != nil {
		return blobOutcome{}, false, fmt.Errorf("wscodeindex: blob lookup: %w", err)
	}
	return o, true, nil
}

// pipeline runs one serial producer (dirty reads, then git cat-file), a
// bounded pool of parse workers that each hold a slot while parsing, and
// the calling goroutine as the single writer. Channels hold at most one job
// or result per worker, so at most about 3x workers blobs are resident.
func (r *refresher) pipeline(changes map[string]overlayAction, prevOverlay map[string]overlayEntry, missing map[blobKey][]pathRef, order []blobKey) error {
	ctx, cancel := context.WithCancelCause(r.ctx)
	defer cancel(nil)
	workers := max(cap(r.slots), 1)
	jobs := make(chan parseJob, workers)
	results := make(chan parseResult, workers)
	var producers, parsers sync.WaitGroup
	var produceErr error
	producers.Add(1)
	go func() {
		defer producers.Done()
		defer close(jobs)
		if produceErr = r.produce(ctx, jobs, results, changes, prevOverlay, missing, order); produceErr != nil {
			cancel(produceErr)
		}
	}()
	for i := 0; i < workers; i++ {
		parsers.Add(1)
		go func() {
			defer parsers.Done()
			r.work(ctx, jobs, results)
		}()
	}
	go func() {
		producers.Wait()
		parsers.Wait()
		close(results)
	}()
	var (
		batch    []parseResult
		symbols  int
		writeErr error
	)
	for res := range results {
		if writeErr != nil || ctx.Err() != nil {
			continue
		}
		switch {
		case res.unchanged:
			for _, p := range res.paths {
				r.markMapped(p.path, res.outcome)
			}
		case !res.parsed:
			for _, p := range res.paths {
				r.markMapped(p.path, res.outcome)
				r.finalMaps = append(r.finalMaps, finalMap{key: res.key, path: p, outcome: res.outcome})
			}
		default:
			batch = append(batch, res)
			symbols += len(res.symbols)
			if len(batch) >= writeBatchBlobs || symbols >= writeBatchSymbols {
				r.bulk = true
				if writeErr = r.commitBatch(ctx, batch); writeErr != nil {
					cancel(writeErr)
				}
				batch, symbols = nil, 0
			}
		}
	}
	if writeErr != nil {
		return writeErr
	}
	if produceErr != nil {
		return produceErr
	}
	if err := context.Cause(r.ctx); err != nil {
		return err
	}
	if len(batch) > 0 {
		return r.commitBatch(r.ctx, batch)
	}
	return nil
}

func (r *refresher) work(ctx context.Context, jobs <-chan parseJob, results chan<- parseResult) {
	for job := range jobs {
		if ctx.Err() != nil {
			continue // drain so the producer never blocks
		}
		select {
		case r.slots <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		beforeParse(ctx, job.key.oid)
		start := time.Now()
		syms, hasError, truncated, err := extract(job.key.lang, job.lang, job.data)
		r.phases.observe(&r.phases.stats.Parse, start)
		<-r.slots
		res := parseResult{key: job.key, parsed: true, symbols: syms, hasError: hasError, truncated: truncated, paths: job.paths}
		if err != nil {
			// The failure is a property of these bytes under this parser
			// version; storing it keeps the blob from being parsed again.
			res.symbols, res.hasError, res.failed = nil, true, true
		}
		select {
		case results <- res:
		case <-ctx.Done():
		}
	}
}

type parseHookKey struct{}

// withParseHook is a causal test seam: a refresh under ctx calls fn with a
// blob's oid while its worker holds a parse slot, just before extracting it.
func withParseHook(ctx context.Context, fn func(oid string)) context.Context {
	return context.WithValue(ctx, parseHookKey{}, fn)
}

func beforeParse(ctx context.Context, oid string) {
	if fn, ok := ctx.Value(parseHookKey{}).(func(string)); ok && fn != nil {
		fn(oid)
	}
}

func send[T any](ctx context.Context, ch chan<- T, v T) error {
	select {
	case ch <- v:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// produce reads changed files serially (OpenDirty is never called
// concurrently), then streams the missing clean blobs from git.
func (r *refresher) produce(ctx context.Context, jobs chan<- parseJob, results chan<- parseResult,
	changes map[string]overlayAction, prevOverlay map[string]overlayEntry, missing map[blobKey][]pathRef, order []blobKey) error {
	scheduled := map[blobKey]bool{}
	for _, p := range sortedKeys(changes) {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		entry, res, job, err := r.readChanged(ctx, p, changes[p], prevOverlay[p], missing, scheduled)
		if err != nil {
			return err
		}
		r.keepOverlay(p, entry)
		if job != nil {
			if err := send(ctx, jobs, *job); err != nil {
				return err
			}
		} else if res != nil {
			if err := send(ctx, results, *res); err != nil {
				return err
			}
		}
	}
	byOID := map[string][]blobKey{}
	var oids []string
	for _, key := range order {
		if _, ok := missing[key]; !ok {
			continue // a changed file supplied the bytes
		}
		if byOID[key.oid] == nil {
			oids = append(oids, key.oid)
		}
		byOID[key.oid] = append(byOID[key.oid], key)
	}
	return r.git.catFile(ctx, oids, func(oid string, data []byte) error {
		for _, key := range byOID[oid] {
			if data == nil {
				r.missing += len(missing[key])
				continue
			}
			job := parseJob{key: key, data: data, lang: r.language(key.lang).lang, paths: missing[key]}
			if err := send(ctx, jobs, job); err != nil {
				return err
			}
		}
		return nil
	})
}

// readChanged decides one status path. Only regular indexable files are
// read, through OpenDirty when set; an unchanged dirty file is recognized by
// size and mtime and not read again, unless the path is distrusted. A
// carried path keeps its previous entry, and its stored row, untouched.
func (r *refresher) readChanged(ctx context.Context, p string, action overlayAction, prev overlayEntry,
	missing map[blobKey][]pathRef, scheduled map[blobKey]bool) (overlayEntry, *parseResult, *parseJob, error) {
	if carried, ok := r.carry[p]; ok {
		if carried.pending != "" {
			r.dirtyPending[carried.pending]++
		}
		if carried.failed {
			r.readFailures++
		}
		if carried.denied {
			r.deniedSeen++
		}
		return carried, nil, nil, nil
	}
	if r.distrust[p] {
		prev = overlayEntry{}
	}
	entry := overlayEntry{action: action, untracked: r.untracked[p]}
	if action != overlayRead {
		return entry, nil, nil, nil
	}
	lang, ok := indexablePath(p)
	if !ok {
		return entry, nil, nil, nil
	}
	abs := filepath.Join(r.root, filepath.FromSlash(p))
	fi, err := os.Lstat(abs)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.readFailures++
			entry.failed = true
		}
		return entry, nil, nil, nil
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxExtractSourceBytes {
		return entry, nil, nil, nil
	}
	ref := []pathRef{{path: p, dirty: true}}
	version := parserVersion(lang)
	settle := func(oid string) (*parseResult, bool, error) {
		key := blobKey{oid: oid, lang: lang}
		if old := r.existing[p]; old.maps(oid, version, true) {
			return &parseResult{key: key, unchanged: true, paths: ref, outcome: old.outcome}, true, nil
		}
		if scheduled[key] {
			return &parseResult{key: key, paths: ref}, true, nil // mapped after its batch commits
		}
		o, ok, err := r.blobExists(ctx, key)
		if err != nil || !ok {
			return nil, false, err
		}
		return &parseResult{key: key, paths: ref, outcome: o}, true, nil
	}
	if prev.mapped && prev.size == fi.Size() && prev.modNs == fi.ModTime().UnixNano() &&
		prev.modNs < prev.hashedNs-int64(racyWindow) {
		res, ok, err := settle(prev.oid)
		if err != nil {
			return entry, nil, nil, err
		}
		if ok {
			entry.mapped, entry.oid, entry.size, entry.modNs, entry.hashedNs = true, prev.oid, prev.size, prev.modNs, prev.hashedNs
			return entry, res, nil, nil
		}
	}
	hashedNs := time.Now().UnixNano()
	data, info, err := r.readFile(abs)
	if err != nil {
		// fs.ErrNotExist is also how OpenDirty denies a path: skip it
		// without counting, like a file removed since git status. The
		// file existed a moment ago, so a host guard may have hidden it
		// from this request only; denied lets a later search whose own
		// verdict admits the path read it again (see snapshot.denied).
		if !errors.Is(err, fs.ErrNotExist) {
			r.readFailures++
			entry.failed = true
		} else if r.opts.OpenDirty != nil {
			entry.denied = true
			r.deniedSeen++
		}
		return entry, nil, nil, nil
	}
	if data == nil {
		return entry, nil, nil, nil // grew beyond the bound
	}
	oid := gitBlobOID(r.info.objectFormat, data)
	key := blobKey{oid: oid, lang: lang}
	set := func() {
		entry.mapped, entry.oid, entry.size, entry.modNs, entry.hashedNs = true, oid, info.Size(), info.ModTime().UnixNano(), hashedNs
	}
	res, ok, err := settle(oid)
	if err != nil {
		return entry, nil, nil, err
	}
	if ok {
		set()
		return entry, res, nil, nil
	}
	language := r.language(lang).lang
	if language == nil {
		r.dirtyPending[lang]++
		entry.pending = lang
		return entry, nil, nil, nil
	}
	set()
	scheduled[key] = true
	paths := append(ref, missing[key]...)
	delete(missing, key)
	return entry, nil, &parseJob{key: key, data: data, lang: language, paths: paths}, nil
}

// keepOverlay records one status path's entry within maxOverlayPaths. Paths
// arrive in sorted order; once the bound is reached, a mapped entry, whose
// fingerprint spares the next refresh a read, replaces the newest unmapped
// one, so a partial overlay holds the first mapped paths deterministically.
func (r *refresher) keepOverlay(p string, e overlayEntry) {
	if len(r.overlay) < maxOverlayPaths {
		r.overlay[p] = e
		if !e.mapped {
			r.overlayUnmapped = append(r.overlayUnmapped, p)
		}
		return
	}
	r.overlayDropped = true
	if !e.mapped || len(r.overlayUnmapped) == 0 {
		return
	}
	last := len(r.overlayUnmapped) - 1
	delete(r.overlay, r.overlayUnmapped[last])
	r.overlayUnmapped = r.overlayUnmapped[:last]
	r.overlay[p] = e
}

// readFile opens abs through the host guard and returns its bytes, or nil
// bytes when the file is not regular or exceeds the extraction bound.
func (r *refresher) readFile(abs string) ([]byte, os.FileInfo, error) {
	open := r.opts.OpenDirty
	if open == nil {
		open = os.Open
	}
	f, err := open(abs)
	if err != nil {
		return nil, nil, err
	}
	if f == nil {
		return nil, nil, fmt.Errorf("open %s: no file", abs)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, info, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxExtractSourceBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > maxExtractSourceBytes {
		return nil, info, nil
	}
	if data == nil {
		data = []byte{}
	}
	return data, info, nil
}

// gitBlobOID is git's object id of data as a blob, so dirty content shares
// rows with an identical committed blob.
func gitBlobOID(format string, data []byte) string {
	var h hash.Hash
	if format == "sha256" {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	h.Write([]byte("blob " + strconv.Itoa(len(data)) + "\x00"))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// commitBatch stores parsed blobs together with the mappings that reference
// them in one transaction. Its claim clears the head marker, so an
// interrupted refresh is repaired by the next full one, and fails with
// errWorktreeChanged when another writer or a sweep changed the row.
func (r *refresher) commitBatch(ctx context.Context, batch []parseResult) error {
	beforeWrite(ctx, writeStageBatch)
	defer r.phases.observe(&r.phases.stats.Write, time.Now())
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("wscodeindex: write batch: %w", err)
	}
	defer tx.Rollback()
	next := newRevision()
	if err := claimWorktree(ctx, tx, r.ref(), next); err != nil {
		return err
	}
	mapStmt, err := tx.PrepareContext(ctx, mapFileSQL)
	if err != nil {
		return fmt.Errorf("wscodeindex: write batch: %w", err)
	}
	defer mapStmt.Close()
	var outcome *sql.Stmt
	if r.batchOutcome != nil {
		if outcome, err = tx.PrepareContext(ctx, blobOutcomeSQL); err != nil {
			return fmt.Errorf("wscodeindex: write batch: %w", err)
		}
		defer outcome.Close()
	}
	for _, res := range batch {
		if err := insertBlob(ctx, tx, res.key.oid, res.key.lang, res.symbols, res.hasError, res.truncated); err != nil {
			return err
		}
		if res.failed {
			r.parseFailures++
		}
		var o blobOutcome
		if outcome != nil {
			// Read the row back: another process may have stored the blob
			// first, and insertBlob keeps its row.
			if o, _, err = readBlobOutcome(ctx, outcome, res.key); err != nil {
				return err
			}
			r.batchOutcome[res.key] = o
		}
		for _, p := range res.paths {
			if _, err := mapStmt.ExecContext(ctx, r.worktreeID, p.path, res.key.oid, parserVersion(res.key.lang), boolInt(p.dirty)); err != nil {
				return fmt.Errorf("wscodeindex: map %s: %w", p.path, err)
			}
			r.markMapped(p.path, o)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("wscodeindex: write batch: %w", err)
	}
	r.revision, r.marker = next, sql.NullString{}
	return nil
}

// finish maps paths to stored blobs, unmaps stored paths that are gone, and
// records the head marker, in one transaction that first claims the row. An
// unchanged state writes nothing, and a last_seen-only update keeps the
// revision.
func (r *refresher) finish() error {
	var unmaps []string
	for p := range r.existing {
		if !r.mapped[p] {
			unmaps = append(unmaps, p)
		}
	}
	sort.Strings(unmaps)
	want := headMarker(r.info.head)
	now := time.Now().Unix()
	if len(unmaps) == 0 && len(r.finalMaps) == 0 && r.marker.Valid && r.marker.String == want &&
		now-r.lastSeen < int64(lastSeenRefresh/time.Second) {
		return nil
	}
	beforeWrite(r.ctx, writeStageFinish)
	defer r.phases.observe(&r.phases.stats.Write, time.Now())
	tx, err := r.db.BeginTx(r.ctx, nil)
	if err != nil {
		return fmt.Errorf("wscodeindex: write mapping: %w", err)
	}
	defer tx.Rollback()
	next := r.revision
	if len(unmaps) > 0 || len(r.finalMaps) > 0 || !r.marker.Valid || r.marker.String != want {
		next = newRevision()
	}
	if err := claimWorktree(r.ctx, tx, r.ref(), next); err != nil {
		return err
	}
	mapStmt, err := tx.PrepareContext(r.ctx, mapFileSQL)
	if err != nil {
		return fmt.Errorf("wscodeindex: write mapping: %w", err)
	}
	defer mapStmt.Close()
	for _, m := range r.finalMaps {
		if o, ok := r.batchOutcome[m.key]; ok {
			r.markMapped(m.path.path, o)
		}
		version := parserVersion(m.key.lang)
		res, err := mapStmt.ExecContext(r.ctx, r.worktreeID, m.path.path, m.key.oid, version, boolInt(m.path.dirty))
		if err != nil {
			return fmt.Errorf("wscodeindex: map %s: %w", m.path.path, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			continue
		}
		var one int
		err = tx.QueryRowContext(r.ctx, blobExistsSQL, m.key.oid, version).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			// A sweep in another process removed the blob; drop the stale
			// mapping and re-index on the next refresh.
			r.lost++
			unmaps = append(unmaps, m.path.path)
			delete(r.finalOutcome, m.path.path)
		} else if err != nil {
			return fmt.Errorf("wscodeindex: map %s: %w", m.path.path, err)
		}
	}
	for _, p := range unmaps {
		if _, err := tx.ExecContext(r.ctx, unmapFileSQL, r.worktreeID, p); err != nil {
			return fmt.Errorf("wscodeindex: unmap %s: %w", p, err)
		}
	}
	if _, err := tx.ExecContext(r.ctx, `UPDATE worktrees SET head_oid = ?, last_seen = ? WHERE id = ?`, want, now, r.worktreeID); err != nil {
		return fmt.Errorf("wscodeindex: write head: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("wscodeindex: write mapping: %w", err)
	}
	r.revision, r.marker, r.lastSeen = next, sql.NullString{String: want, Valid: true}, now
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
