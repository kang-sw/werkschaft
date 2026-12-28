package wscodeindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// snapshotTTL bounds how long a snapshot answers without git status:
	// unstaged edits change neither HEAD nor the index file.
	snapshotTTL = 2 * time.Second
	// maxOverlayPaths bounds the indexable status paths a snapshot remembers
	// and the union of previous and current status paths an incremental
	// refresh revisits. Past it the overlay keeps only a bounded subset of
	// dirty-file fingerprints, and the next refresh lists the whole tree.
	maxOverlayPaths  = 4096
	maxSnapshotNotes = 8

	// Snapshot status values beyond the grammar loader's.
	snapshotDisabled = "disabled"
)

// snapshotNow is the clock seam for the TTL. Tests replace it; the racy
// content check of dirty files always uses the wall clock, since it compares
// file system timestamps.
var snapshotNow = time.Now

// snapshotConfig is the part of Options a snapshot depends on. Env and
// OpenDirty are request capabilities and are never retained.
type snapshotConfig struct {
	disabled                       bool
	localDir, cacheRoot, mirrorURL string
}

func configOf(opts Options) snapshotConfig {
	return snapshotConfig{disabled: opts.Disabled, localDir: opts.LocalDir, cacheRoot: opts.CacheRoot, mirrorURL: opts.MirrorURL}
}

// fileStamp identifies one version of the git index file.
type fileStamp struct {
	modNs, size int64
	exists      bool
}

func statStamp(p string) fileStamp {
	fi, err := wsstate.Stat(p)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{modNs: fi.ModTime().UnixNano(), size: fi.Size(), exists: true}
}

// overlayEntry remembers one status path. A read entry that was mapped
// keeps its content oid and the file's size and mtime, so an unchanged
// dirty file is not read again. untracked marks a "??" status path (absent
// from git's index); an unmapped read entry records why when the reason is
// transient: pending names the language whose grammar was unavailable,
// failed marks a read error, and denied marks a file that existed but the
// request's OpenDirty refused as not found, a verdict of that request's host
// guard only. A path-targeted refresh carries these entries forward
// verbatim, and with them the degradation or denial they report.
type overlayEntry struct {
	action      overlayAction
	mapped      bool
	untracked   bool
	failed      bool
	denied      bool
	pending     string
	oid         string
	size, modNs int64
	hashedNs    int64 // wall clock before the read
}

// snapshot is an immutable record of one refreshed worktree mapping. It
// holds no file handle, request environment, or callback. The manager keeps
// the latest per worktree and passes it back as previous.
//
// Fields:
//   - root: the cleaned absolute Options.Root, which is the worktrees.root
//     key search scopes by; toplevel and commonDir are git's spelling of
//     the worktree and of the clone's shared git dir.
//   - worktreeID, revision: the worktrees row id (0 while disabled) and
//     the revision this refresh committed or observed. A query answers
//     from the snapshot only while the row still holds both and the head
//     marker; an incremental refresh needs the same revision, so another
//     writer's mapping or a sweep forces a full listing.
//   - invalid: a query found the row changed. The snapshot only lends its
//     dirty-file fingerprints to the next refresh, which lists the whole
//     tree and is never served warm.
//   - head, objectFormat, index: the warm key observed before git status
//     ran (head is "" while HEAD is unborn); checkedAt is snapshotNow() at
//     the same moment, and config is the request configuration. A refresh
//     returns this same pointer while all are unchanged and checkedAt is
//     younger than snapshotTTL, or older while a healthy watcher vouches
//     for it (see vouched). A path-targeted refresh keeps checkedAt, so it
//     never extends the TTL without a git status.
//   - detachedReadyAt: snapshotNow() when the git status refresh of a
//     detached refresh completed (zero otherwise). Synchronous callers keep
//     checkedAt; bounded searches measure the TTL from detachedReadyAt once
//     observeWorktree confirms HEAD and .git/index, so a refresh slower than
//     snapshotTTL still leaves the root warm. The accepted trade-off: an
//     un-hinted external edit to a tracked file made mid-refresh may stay
//     unobserved for up to the refresh duration plus snapshotTTL. Like
//     checkedAt, only a git status refresh sets it; a warm hit or a
//     path-targeted refresh carries it forward unchanged.
//   - gitDir, indexPath, staticAt, heads: the static metadata git rev-parse
//     last confirmed at staticAt and the HEAD ref stamps (see headStamps).
//     While heads is valid and staticAt is younger than
//     staticRevalidateInterval, the next refresh resolves HEAD in process
//     with one to three lstat calls (HEAD; the loose ref; packed-refs only
//     while the loose ref is absent) plus the index stat, and no git
//     process; otherwise it runs rev-parse.
//   - status: "" when every indexable file is mapped; otherwise
//     disabled, downloading, offline, or partial, and notes explains each
//     degradation for this request's own settings.
//   - pending: languages whose grammar was unavailable, with the count of
//     clean files left unmapped; once one loads, the next refresh lists the
//     whole tree again.
//   - overlay, overlayComplete: the indexable status paths of this refresh,
//     at most maxOverlayPaths of them. Only a complete overlay lets an
//     incremental refresh at the same HEAD restore files that became clean
//     again; a partial one (more paths than the bound) keeps the first
//     mapped entries in path order, then unmapped ones, and only lends its
//     dirty-file fingerprints to the next full listing.
//   - needsFull: a mapping could not be written; the next refresh lists the
//     whole tree.
//   - retry: a dirty file is unmapped for a transient reason (its grammar
//     was unavailable or its read failed, or a denied entry did not fit in
//     the overlay bound), so a watcher never vouches for the snapshot past
//     snapshotTTL and the TTL refresh retries it.
//   - denied: the sorted overlay paths whose entry is denied, nil when none
//     (the common case, which costs a search one length check). The
//     snapshot answers every caller, so a denial by one request's guard
//     must not hide the file from a later one: a foreground search whose
//     Query.Include admits one of these paths forces a git status refresh
//     that reads it again through that search's own OpenDirty (see
//     deniedAdmitted). At most maxOverlayPaths; a denied entry the bound
//     dropped sets retry instead.
//   - parseFailed, recoverableErrors: how many mapped files of the worktree
//     have a blob whose parse had an error, without any symbol and with at
//     least one, whichever refresh parsed the blob. Unlike the parse-failure
//     note, they persist while the files stay mapped.
//   - failed: the paths parseFailed counts, shared read-only with every
//     result. Once it overflows it stays so through incremental refreshes,
//     which cannot name the dropped paths, until a full one lists them.
//   - truncatedPaths: the mapped files whose extraction hit a bound, kept and
//     shared like failed but apart from it, since parseFailed does not count
//     them. A result gets only those its own query admits (see annotate).
type snapshot struct {
	root, toplevel, commonDir string
	gitDir, indexPath         string
	staticAt                  time.Time
	heads                     headStamps
	worktreeID                int64
	revision                  string
	invalid                   bool
	head, objectFormat        string
	index                     fileStamp
	checkedAt                 time.Time
	detachedReadyAt           time.Time
	config                    snapshotConfig
	status                    string
	notes                     []string
	pending                   map[string]int
	overlay                   map[string]overlayEntry
	overlayComplete           bool
	needsFull                 bool
	retry                     bool
	denied                    []string
	parseFailed               int
	recoverableErrors         int
	failed, truncatedPaths    failedPaths
}

// headMarker is stored in worktrees.head_oid once a mapping is complete for
// head under the current parser versions. NULL marks a partial mapping.
func headMarker(head string) string { return parserVersionPrefix + " " + head }

// ref is the worktree state a query must find to answer from s.
func (s *snapshot) ref() worktreeRef {
	return worktreeRef{root: s.root, id: s.worktreeID, revision: s.revision, marker: headMarker(s.head)}
}

// invalidated returns a copy of s that is neither reused warm nor refreshed
// incrementally.
func (s *snapshot) invalidated() *snapshot {
	c := *s
	c.invalid = true
	return &c
}

// scoped returns q with s's truncated paths, whose matched lines the pager
// then records. The paths are not filtered: the pager sees only rows that
// q.Scope and q.Include admit.
func (s *snapshot) scoped(q Query) Query {
	q.truncated = s.truncatedPaths
	return q
}

// annotate completes q's result with s's status, notes, parse counts, and
// failed paths, the truncated paths q.Scope and q.Include admit, and the
// request's own grammar notes. It calls q.Include, so only the Search that
// supplied q may call it; ctx ending returns its cause.
func (s *snapshot) annotate(ctx context.Context, res Result, q Query, grammarNotes []string) (Result, error) {
	truncated, err := s.truncatedPaths.inScope(ctx, q)
	if err != nil {
		return Result{}, err
	}
	res.truncated = truncated
	res.Status = s.status
	res.ParseFailures, res.RecoverableErrors, res.failed = s.parseFailed, s.recoverableErrors, s.failed
	res.Notes = mergeNotes(s.notes, grammarNotes, res.Notes)
	return res, nil
}

// withHeadMetadata keeps a warm hit's HEAD metadata current: after a
// rev-parse revalidation or a re-read of racy stamps the observation holds
// newer staticAt and heads than s, and returning s unchanged would repeat
// that work on every later refresh. Unchanged metadata returns s itself;
// otherwise a shallow copy carries the new metadata and keeps checkedAt and
// the mapping, so s stays immutable.
func (s *snapshot) withHeadMetadata(obs worktreeState, info gitWorktreeInfo) *snapshot {
	if s.staticAt.Equal(obs.staticAt) && s.heads == obs.heads && s.gitDir == info.gitDir && s.indexPath == info.indexPath {
		return s
	}
	c := *s
	c.staticAt, c.heads, c.gitDir, c.indexPath = obs.staticAt, obs.heads, info.gitDir, info.indexPath
	return &c
}

// refresh returns a snapshot of the worktree at opts.Root whose mapping is
// committed to db. A warm hit reuses the mapping and updates only HEAD metadata.
// Otherwise git status is overlaid on HEAD: at the same HEAD only the paths
// in the previous and current status are revisited; else all of HEAD is
// listed and diffed against the stored mapping. Missing blobs are read with
// git cat-file (clean) or through opts.OpenDirty (dirty), parsed under
// slots, and committed with their mapping in bounded transactions.
//
// The caller serializes refresh and GC per clone, and supplies one
// process-wide empty buffered slots channel; a parse holds a slot by sending
// to it. On error the caller must drop previous: the store may hold a
// partial mapping, marked by a NULL head_oid and a new revision, that the
// next full refresh repairs. errWorktreeChanged means another writer or a
// sweep changed the row mid-refresh; nothing was written after that point.
// Cancellation stops git, parsing, and the open transaction; committed
// batches stay.
func refresh(ctx context.Context, db *sql.DB, loader *grammarLoader, slots chan struct{}, opts Options, previous *snapshot) (*snapshot, error) {
	return refreshWith(ctx, db, loader, slots, opts, previous, refreshProbe{})
}

// refreshWith is refresh reporting git starts and in-process HEAD fallbacks
// to probe; the manager supplies its own.
func refreshWith(ctx context.Context, db *sql.DB, loader *grammarLoader, slots chan struct{}, opts Options, previous *snapshot, probe refreshProbe) (*snapshot, error) {
	return refreshWithHints(ctx, db, loader, slots, opts, previous, probe, refreshHints{})
}

// vouched reports whether s still answers warm for this observation without
// git status: the same config, clone, HEAD, and index stamp, a clock that
// has not moved backwards, and either a checkedAt younger than snapshotTTL
// or a healthy watcher. A watcher never vouches for a snapshot that waits
// on something no file event reports: a lost mapping (needsFull), a
// pending grammar, or a transient dirty-file failure (retry). Those keep
// the TTL, whose refresh repairs them. A query that found the row changed
// (invalid) is never vouched for.
func (s *snapshot) vouched(cfg snapshotConfig, info gitWorktreeInfo, stamp fileStamp, now time.Time, watching bool) bool {
	return s.vouchedAt(cfg, info, stamp, now, watching, false)
}

// vouchedAt is vouched with the TTL measured from ttlAnchor(useDetached).
func (s *snapshot) vouchedAt(cfg snapshotConfig, info gitWorktreeInfo, stamp fileStamp, now time.Time, watching, useDetached bool) bool {
	if s.config != cfg || s.commonDir != info.commonDir || s.objectFormat != info.objectFormat ||
		s.head != info.head || s.index != stamp {
		return false
	}
	return s.canVouch(now, watching, useDetached)
}

// canVouch is the part of vouched that needs no worktree observation: false
// means no observation could make s warm at now.
func (s *snapshot) canVouch(now time.Time, watching, useDetached bool) bool {
	if s.invalid || now.Before(s.checkedAt) {
		return false
	}
	if s.ttlFresh(now, useDetached) {
		return true
	}
	return watching && !s.needsFull && !s.retry && len(s.pending) == 0
}

// ttlAnchor is the instant snapshotTTL counts from: detachedReadyAt for a
// bounded search (useDetached) when set, else checkedAt.
func (s *snapshot) ttlAnchor(useDetached bool) time.Time {
	if useDetached && !s.detachedReadyAt.IsZero() {
		return s.detachedReadyAt
	}
	return s.checkedAt
}

func (s *snapshot) ttlFresh(now time.Time, useDetached bool) bool {
	anchor := s.ttlAnchor(useDetached)
	return !now.Before(anchor) && now.Sub(anchor) < snapshotTTL
}

// refreshWithHints is refreshWith given what the manager knows since
// previous (see refreshHints). Without paths or full it is the warm hit or
// the git status refresh of refreshWith, except that hints.watching lets a
// vouched snapshot answer past snapshotTTL. With paths, a refresh that
// would be warm and incremental re-reads just those paths with no git
// process (see targetedChanges); anything it cannot prove falls back to
// git status. Either way a hinted path's previous fingerprint is never
// trusted.
func refreshWithHints(ctx context.Context, db *sql.DB, loader *grammarLoader, slots chan struct{}, opts Options,
	previous *snapshot, probe refreshProbe, hints refreshHints) (*snapshot, error) {
	if db == nil || loader == nil {
		return nil, errors.New("wscodeindex: refresh needs a store and a grammar loader")
	}
	if !filepath.IsAbs(opts.Root) {
		return nil, fmt.Errorf("wscodeindex: worktree root %q is not absolute", opts.Root)
	}
	root, cfg, now := filepath.Clean(opts.Root), configOf(opts), snapshotNow()
	if cfg.disabled {
		if previous != nil && previous.root == root && previous.config == cfg {
			return previous, nil
		}
		return &snapshot{root: root, config: cfg, checkedAt: now, status: snapshotDisabled, notes: mirrorNotes(cfg)}, nil
	}
	g := newCodeGit(root, opts.Env)
	g.spawn = probe.spawn
	obs, err := observeWorktree(ctx, g, previous, root, now, probe)
	if err != nil {
		return nil, err
	}
	info, stamp := obs.info, obs.index
	known := previous != nil && previous.root == root && previous.toplevel == info.toplevel
	if !known && !sameDir(root, info.toplevel) {
		return nil, fmt.Errorf("wscodeindex: %s is not a worktree root (top level %s)", root, info.toplevel)
	}
	hinted := hints.full || len(hints.paths) > 0
	vouched := known && previous.vouched(cfg, info, stamp, now, hints.watching)
	if vouched && !hinted {
		return previous.withHeadMetadata(obs, info), nil
	}
	r := &refresher{
		ctx: ctx, db: db, loader: loader, slots: slots, opts: opts, git: g, info: info, root: root,
		langs: map[string]*langState{},
	}
	defer r.releaseLanguages()
	defer r.flushPhases(probe) // the parse workers have joined on every path
	if r.slots == nil {
		r.slots = make(chan struct{}, min(4, runtime.NumCPU()))
	}
	if err := r.attachWorktree(); err != nil {
		return nil, err
	}
	incremental := known && !previous.invalid && previous.config == cfg && previous.commonDir == info.commonDir &&
		previous.objectFormat == info.objectFormat && previous.head == info.head &&
		previous.worktreeID == r.worktreeID && previous.revision == r.revision &&
		r.marker.Valid && r.marker.String == headMarker(info.head) &&
		previous.overlayComplete && !previous.needsFull && !r.pendingLoaded(previous.pending)
	if known {
		r.distrust = distrustedPaths(previous.overlay, hints.paths, hints.distrustAll)
	}
	if vouched && incremental && !hints.full {
		changes, carry, ok, err := r.targetedChanges(previous, hints.paths)
		if err != nil {
			return nil, err
		}
		if ok {
			r.carry = carry
			if err := r.runIncremental(changes, previous); err != nil {
				return nil, err
			}
			// No git status ran, so checkedAt and detachedReadyAt stay the
			// previous ones.
			snap := r.snapshot(obs, stamp, previous.checkedAt, cfg)
			snap.detachedReadyAt = previous.detachedReadyAt
			return snap, nil
		}
		r.existing = nil
	}
	if hints.admitStatus != nil && !hints.admitStatus() {
		return nil, errStatusDeferred
	}
	statusStart := time.Now()
	changes, untracked, err := g.status(ctx)
	r.phases.observe(&r.phases.stats.GitStatus, statusStart)
	if err != nil {
		return nil, err
	}
	r.untracked = untracked
	if incremental {
		incremental = overlayUnion(changes, previous.overlay) <= maxOverlayPaths
	}
	var prevOverlay map[string]overlayEntry
	if known {
		prevOverlay = previous.overlay // dirty-file fingerprints only
	}
	if incremental {
		err = r.runIncremental(changes, previous)
	} else {
		err = r.runFull(changes, prevOverlay)
	}
	if err != nil {
		return nil, err
	}
	snap := r.snapshot(obs, stamp, now, cfg)
	if hints.detached {
		if ready := snapshotNow(); !ready.Before(snap.checkedAt) {
			snap.detachedReadyAt = ready
		}
	}
	return snap, nil
}

// snapshot records the refresh's committed mapping, observed at checkedAt.
func (r *refresher) snapshot(obs worktreeState, stamp fileStamp, checkedAt time.Time, cfg snapshotConfig) *snapshot {
	info := r.info
	s := &snapshot{
		root: r.root, toplevel: info.toplevel, commonDir: info.commonDir, worktreeID: r.worktreeID, revision: r.revision,
		gitDir: info.gitDir, indexPath: info.indexPath, staticAt: obs.staticAt, heads: obs.heads,
		head: info.head, objectFormat: info.objectFormat, index: stamp, checkedAt: checkedAt, config: cfg,
		pending: r.pending, overlay: r.overlay, overlayComplete: !r.overlayDropped, needsFull: r.lost > 0,
		retry:       len(r.dirtyPending) > 0 || r.readFailures > 0,
		parseFailed: r.parseFailed, recoverableErrors: r.recoverableErrors,
		failed: r.failed, truncatedPaths: r.truncatedPaths,
	}
	if r.deniedSeen > 0 {
		for p, e := range r.overlay {
			if e.denied {
				s.denied = append(s.denied, p)
			}
		}
		sort.Strings(s.denied)
		// A denied path the overlay bound dropped is remembered nowhere, so
		// no later search could recheck it; the TTL refresh reads it again.
		if len(s.denied) < r.deniedSeen {
			s.retry = true
		}
	}
	s.status, s.notes = r.summary(cfg)
	return s
}

// deniedAdmitted reports whether include, a foreground search's
// Query.Include (nil admits every path), admits a path of s that an earlier
// refresh's OpenDirty denied. Such a search must refresh with git status,
// so the path is read again through its own OpenDirty instead of staying
// hidden by another request's guard. A caller whose include rejects every
// denied path keeps the warm or targeted refresh. include is called in
// path order and only from the Search that supplied it; cancellation stops
// the walk with ctx's cause.
func (s *snapshot) deniedAdmitted(ctx context.Context, include func(string) bool) (bool, error) {
	if s == nil || s.invalid || len(s.denied) == 0 {
		return false, nil
	}
	if include == nil {
		return true, nil
	}
	for _, p := range s.denied {
		if err := context.Cause(ctx); err != nil {
			return false, err
		}
		if include(p) {
			return true, nil
		}
	}
	return false, nil
}

// overlayUnion counts the paths an incremental refresh revisits: the
// current status paths plus the previous ones no longer listed. It stops
// counting once the bound is exceeded.
func overlayUnion(changes map[string]overlayAction, previous map[string]overlayEntry) int {
	n := len(changes)
	for p := range previous {
		if n > maxOverlayPaths {
			break
		}
		if _, ok := changes[p]; !ok {
			n++
		}
	}
	return n
}

func sameDir(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// mirrorNotes reports an unusable mirror on every snapshot of that config,
// whether or not this refresh needed a grammar.
func mirrorNotes(cfg snapshotConfig) []string {
	if cfg.mirrorURL == "" {
		return nil
	}
	if err := ValidateMirrorURL(cfg.mirrorURL); err != nil {
		return []string{"grammar mirror skipped: " + err.Error()}
	}
	return nil
}

// pendingLoaded reports whether any pending grammar of the previous snapshot
// is now available, so its unmapped clean files need a full listing.
func (r *refresher) pendingLoaded(pending map[string]int) bool {
	names := make([]string, 0, len(pending))
	for name := range pending {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if r.language(name).lang != nil {
			return true
		}
	}
	return false
}

// summary folds the refresh's degradations into a status and notes, built
// only from this refresh's own failures so no other request's notes leak.
func (r *refresher) summary(cfg snapshotConfig) (string, []string) {
	notes := mirrorNotes(cfg)
	status := ""
	raise := func(s string) {
		rank := map[string]int{"": 0, grammarPartial: 1, grammarOffline: 2, grammarDownloading: 3}
		if rank[s] > rank[status] {
			status = s
		}
	}
	names := make([]string, 0, len(r.pending)+len(r.dirtyPending))
	seen := map[string]bool{}
	for _, m := range []map[string]int{r.pending, r.dirtyPending} {
		for name := range m {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	for _, name := range names {
		st := r.language(name)
		s := st.status
		if s == "" {
			s = grammarPartial
		}
		raise(s)
		notes = append(notes, fmt.Sprintf("%s grammar %s (%d files use text search): %v",
			name, s, r.pending[name]+r.dirtyPending[name], st.err))
	}
	partial := func(n int, format string, args ...any) {
		if n > 0 {
			raise(grammarPartial)
			notes = append(notes, fmt.Sprintf(format, args...))
		}
	}
	partial(r.missing, "%d blobs are not in the local object store; their files use text search", r.missing)
	// The snapshot outlives this request and answers other callers warm, so
	// the note names no path, count, or error text from one caller's opener.
	partial(r.readFailures, "some changed files could not be read; they use text search")
	partial(r.lost, "%d mappings lost their blob to a concurrent sweep; the next query re-indexes", r.lost)
	partial(boolInt(r.truncated), "more than %d indexable files; the rest use text search", maxTreeEntries)
	if r.parseFailures > 0 {
		notes = append(notes, fmt.Sprintf("%d"+parseFailedNoteSuffix, r.parseFailures))
	}
	if len(notes) > maxSnapshotNotes {
		notes = append(notes[:maxSnapshotNotes-1], fmt.Sprintf("%d more notes omitted", len(notes)-maxSnapshotNotes+1))
	}
	return status, notes
}
