// Package wscodeindex indexes immutable Git blobs and scopes search to one
// worktree snapshot. It does not grant filesystem access to callers.
package wscodeindex

import (
	"os"
	"slices"
	"strings"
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

// ServedAll reports whether r answered for every in-scope file the index
// maps: Status "", no LowerBoundNote, and no parse-failure note. Only then
// may a caller narrow the text fallback with Query.SkipIndexed. SearchUsage
// parses its candidates on every search, so its parse-failure note is
// exact; a refresh notes only the files it parsed itself, since a failed
// blob is stored and never parsed again.
func (r Result) ServedAll() bool {
	return r.Status == "" && !slices.ContainsFunc(r.Notes, func(n string) bool {
		return LowerBoundNote(n) || parseFailureNote(n)
	})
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
	// SkipIndexed, honored by SearchText only, leaves out every regular
	// file Indexable reports true that is small enough for the index to
	// extract (maxExtractSourceBytes), so the text tier answers only files
	// the index does not extract definitions from. It does not tell mapped
	// from unmapped paths: a caller sets it only for a file set the index
	// maps (never respectIgnore false) and only while Result.ServedAll
	// holds. Other searches ignore it.
	SkipIndexed bool
}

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
}
