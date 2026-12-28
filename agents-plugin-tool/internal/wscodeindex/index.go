// Package wscodeindex indexes immutable Git blobs and scopes search to one
// worktree snapshot. It does not grant filesystem access to callers.
package wscodeindex

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// RowCap bounds the scoped SQL candidate stream before RE2 and pagination.
const RowCap = 50000

// rowCapNotePrefix starts the note a search whose scoped rows reached
// RowCap adds to Result.Notes.
const rowCapNotePrefix = "scoped row cap "

// LowerBoundNote reports whether note is a notice that makes a result's
// counts and pages lower bounds: the definition row cap, or a SearchUsage
// candidate file cap, early exit, or usage row cap notice. Result.Notes and
// UsageResult.Notes list them first; a caller that adds, reorders, or
// bounds notes keeps them ahead of the rest.
func LowerBoundNote(note string) bool {
	for _, prefix := range [...]string{rowCapNotePrefix, usageFileCapNotePrefix, usageEarlyExitNotePrefix, usageRowCapNotePrefix} {
		if strings.HasPrefix(note, prefix) {
			return true
		}
	}
	return false
}

// Parse-failure note suffixes: a refresh's count of files whose parse failed
// (stored with no symbols), and SearchUsage's count of candidate files whose
// classification parse failed.
const (
	parseFailedNoteSuffix      = " files failed to parse and have no symbols"
	usageParseFailedNoteSuffix = " candidate files failed to parse; their matches are left to text search"
)

// parseFailureNote reports whether note is a notice that some indexable
// files failed to parse, so the index served no rows for them although
// Status stays "": a refresh's parse-failure note or SearchUsage's.
func parseFailureNote(note string) bool {
	return strings.HasSuffix(note, parseFailedNoteSuffix) || strings.HasSuffix(note, usageParseFailedNoteSuffix)
}

// Notes of a bounded Manager.Search (Options.RefreshWait) that answered
// without rows because the worktree's refresh was not done.
const (
	// RefreshPartialNote accompanies Result.RefreshPending.
	RefreshPartialNote = "code index refreshing in background"
	// RefreshOfflineNote accompanies Result.RefreshFailed.
	RefreshOfflineNote = "code index refresh failed; retrying in background"
)

// ServedAll reports whether r answered for every in-scope file the index
// maps. A nonempty status, parse failures, a lower-bound note or possible
// in-scope truncation rules out completeness. TextQuery can still narrow
// the fallback when the affected paths are known.
// SearchUsage parses its candidates on every search, so its parse-failure
// note is exact; a refresh notes only the files it parsed itself, since a
// failed blob is stored and never parsed again, and ParseFailures keeps
// counting them. RecoverableErrors do not matter: those
// files' extracted definitions are served.
func (r Result) ServedAll() bool {
	return r.Status == "" && r.ParseFailures == 0 && r.TruncationNote() == "" && !slices.ContainsFunc(r.Notes, func(n string) bool {
		return LowerBoundNote(n) || parseFailureNote(n)
	})
}

// truncationBound names the bounds an extraction can stop at. The first is
// maxExtractSymbols.
const truncationBound = "20,000 symbols or nesting/node bound"

// maxTruncationNotePaths is how many files TruncationNoteFor names.
const maxTruncationNotePaths = 3

// TruncationNote is the disclosure for an incomplete definition extraction,
// or "" when there is none. It names no path; TruncationNoteFor does.
func (r Result) TruncationNote() string { return r.TruncationNoteFor(nil) }

// TruncationNoteFor is TruncationNote naming the first truncated files, each
// as display shows its root-relative path. They are files the query's Scope
// and Include admit. An overflowed set knows no path, so its note names none.
// The caller places the note alongside the text-tier notices so it survives
// the direct reply's note budget, and the paths come last because that reply
// cuts a long note at its end.
func (r Result) TruncationNoteFor(display func(string) string) string {
	const lead = "definition extraction was truncated at the per-file bound (" + truncationBound + ")"
	switch {
	case r.truncated.overflow:
		return lead + " and the path tracking limit was exceeded. In-scope definitions may be missing"
	case len(r.truncated.paths) == 0:
		return ""
	case display == nil:
		return lead + ". Some definitions may be missing"
	}
	paths := sortedKeys(r.truncated.paths)
	more := len(paths) - maxTruncationNotePaths
	if more > 0 {
		paths = paths[:maxTruncationNotePaths]
	}
	for i, p := range paths {
		paths[i] = display(p)
	}
	note := lead + ". Some definitions may be missing: " + strings.Join(paths, ", ")
	if more > 0 {
		note += fmt.Sprintf(" (+%d more)", more)
	}
	return note
}

// LocalPath reports whether rel is a clean, relative, slash-separated path
// strictly beneath a root (never ".") that names nothing inside .git: the
// shape every Result row path and Query.Include argument has in an intact
// store. An Include rejects any other spelling, such as one read back from
// a corrupt store, before walking its ancestors.
func LocalPath(rel string) bool { return rel != "." && textLocalPath(rel) }

// Options describes a single request. A manager may serve several clones.
type Options struct {
	Root, SharedDir, CacheRoot string
	Disabled                   bool
	MirrorURL, LocalDir        string
	// Env is the requesting process's environment for Git runs (a hosted
	// server passes its client's); nil means this process's. Variables that
	// redirect Git to another repository or index are always dropped.
	Env []string
	// OpenDirty, when supplied, applies the host's file guard to an absolute
	// path before any bytes enter the shared index. An error matching
	// fs.ErrNotExist skips the file invisibly, as if it were absent: it is
	// neither indexed, counted, nor noted, so a guard denies a path without
	// revealing it. Any other error marks the result partial with a generic
	// note that names no path and carries no error text.
	OpenDirty func(string) (*os.File, error)
	// WatchPrefetch, when supplied, lets a manager whose subtree watcher
	// (Windows only) vouches for Root refresh it in the background after a
	// watcher event, so the next Search answers warm. Search retains it only
	// while that watcher is armed for Root, replaces it with each Search's
	// value, and drops it with the watcher. The manager calls it outside
	// every lock, once per background refresh, which owns the returned
	// Options until it returns; Close joins it. Each call must return
	// independently owned Options for the same Root and SharedDir with a
	// fresh OpenDirty host guard and a cloned Env, built only from detached,
	// immutable inputs: never this request's OpenDirty, Query.Include, or any
	// other request-scoped callback, context, or server object. ok false, a
	// nil OpenDirty, Disabled, or another Root or SharedDir skips the refresh
	// and the root stays dirty for the next Search. Its own WatchPrefetch is
	// ignored. It must return promptly and must not call the manager.
	WatchPrefetch func() (Options, bool)
	// RefreshWait bounds how long Manager.Search waits for the clone queue
	// and a refresh when RefreshFactory is set; past it the Search answers
	// Status partial with RefreshPending while the refresh goes on in the
	// background. Zero, or a nil RefreshFactory, refreshes synchronously
	// inside Search, bounded only by its context.
	RefreshWait time.Duration
	// RefreshFactory supplies the Options of a background refresh a bounded
	// Search starts. Search calls it on its own goroutine, outside every
	// lock, only when it is about to start one (never for a warm answer),
	// and keeps no reference to it. Like WatchPrefetch it must return
	// independently owned Options for the same Root, SharedDir, and grammar
	// settings with a fresh OpenDirty host guard and a cloned Env, never a
	// request-scoped callback; the refresh owns them until it returns, and
	// Close joins it. Its error fails the Search, as do Options that are
	// Disabled, unguarded, or for another worktree or settings; no refresh
	// starts then. The returned Options' own WatchPrefetch, RefreshFactory,
	// and RefreshWait are ignored. It must return promptly and must not call
	// the manager.
	RefreshFactory func() (Options, error)
}

// Query applies Include to slash-separated paths relative to Root, before
// counting or paging. An empty MatchIn means name. Kind def selects all
// definitions, including those with a more specific kind.
//
// An empty Pattern on Manager.Search selects outline mode: every scoped
// definition, ordered by (path, start_line) across both tiers rather than
// tier first, read without a trigram prefilter. Tier counts stay exact.
// SearchText and SearchUsage still require a non-empty Pattern.
type Query struct {
	Pattern, MatchIn         string
	Kinds                    []string
	Literal, CaseInsensitive bool
	Offset, Limit            int
	Include                  func(string) bool
	// Scope, when non-empty, is a LocalPath-shaped root-relative slash path
	// that narrows what is read: ScopeFile selects exactly that file,
	// otherwise the directory and everything beneath it. Manager.Search
	// applies it as a SQL path predicate; SearchText and SearchUsage pass it
	// to git grep as a literal, top-anchored pathspec. It only narrows:
	// Include stays the protection and glob authority, and an empty Scope
	// searches the whole worktree.
	Scope     string
	ScopeFile bool
	// OnBinaryExclusion, if set, runs synchronously when SearchText or
	// SearchUsage invokes git grep with binary extension exclusions. It
	// reports the listing policy regardless of how many paths it excludes.
	OnBinaryExclusion func()
	// SkipIndexed, honored by SearchText only, leaves out every regular
	// file Indexable reports true that is small enough for the index to
	// extract (maxExtractSourceBytes), so the text tier answers only files
	// the index does not extract definitions from. It does not tell mapped
	// from unmapped paths: a caller lets Result.TextQuery set it, together
	// with failed or truncated files, which are still searched. Other
	// searches ignore it.
	SkipIndexed bool
	// ExactName lets SearchText interpret an exact-name pattern as word-bounded
	// text in Indexable files only when SkipIndexed is true. Definition callers
	// set it for name matching; other searches and full fallback ignore it.
	ExactName bool
	// failed is SkipIndexed's exception set, shared read-only.
	failed failedPaths
	// truncated scopes the pager's bounded matched-line tracking.
	truncated failedPaths
	// textExcluded is an immutable, per-query AST/usage line set. SearchText
	// applies it before counting or paging; other searches ignore it.
	textExcluded map[rowLine]struct{}
}

// rowLine identifies one source line before text-tier counting and paging.
type rowLine struct {
	path string
	line int
}

// failedPaths is the exception set for a narrowed text scan. Once a snapshot
// publishes it, all readers share it read-only. Overflow makes the whole set
// unusable until the mapping has been recounted.
type failedPaths struct {
	paths    map[string]struct{}
	bytes    int
	overflow bool
}

// Bound both map overhead and retained path data per snapshot. A usage
// search can contribute up to 200 candidate files on its own.
const (
	maxFailedPaths     = 256
	maxFailedPathBytes = 64 << 10
)

// Symbol holds a body-elided declaration with an inclusive, one-based span.
type Symbol struct {
	Kind, Name, QName, Sig string
	Start, End, Tier       int
	Meta                   map[string]any
}

type Row struct {
	Path string
	Symbol
}

// Result contains only Tier 1 and 2 rows. The caller handles text fallback
// using the same scope and fills the remaining page from Tier 3.
type Result struct {
	Rows                         []Row
	Confirmed, Exact, Candidates int
	NextOffset                   int // zero at end
	Status                       string
	Notes                        []string
	// ParseFailures counts the worktree's mapped files that failed to parse
	// and have no symbols, and RecoverableErrors those with a syntax error
	// whose definitions were still extracted. Both cover every mapped file,
	// not just the query's scope, for as long as it stays mapped.
	ParseFailures, RecoverableErrors int
	// failed holds the paths ParseFailures counts, plus any added by
	// WithUsageFailures. It is shared read-only with the snapshot.
	failed failedPaths
	// truncated records in-scope definition extractions that hit a bound.
	// Overflow is worktree-wide. Keep these separate from failed so they
	// cannot mask an incomplete set of parse failures.
	truncated failedPaths
	// matchedLines holds at most RowCap matched AST/usage source lines from
	// truncated files, including matches outside this result page.
	matchedLines map[rowLine]struct{}
	// RefreshPending reports that Options.RefreshWait expired while a refresh
	// goes on in the background: Status is partial, Notes has
	// RefreshPartialNote, and there are no rows.
	RefreshPending bool
	// RefreshFailed reports that the worktree's last background refresh
	// failed: Status is offline, Notes has RefreshOfflineNote, and there are
	// no rows. The next bounded Search starts one retry when none runs, and
	// answers this way until a refresh succeeds.
	RefreshFailed bool
}
