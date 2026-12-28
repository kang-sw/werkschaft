package mcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// fs_symbol_search.go runs code.symbols: Tier 1 and 2 definitions
// from the code index and Tier 1 and 2 usage and zone rows from
// wscodeindex.SearchUsage, then, when they do not fill the page, Tier 3
// text hits from wscodeindex.SearchText in the same scope ((41)b).
//
// Tier 3 is gated per path ((9123), (9787)): while the index is healthy
// (status "", no lower-bound note, every file that failed to parse or whose
// extraction was truncated known by path) and respect_gitignore holds, it
// reads only in-scope files the index does not fully serve (Result.TextQuery:
// other languages, files over 2 MiB, and those known files); otherwise it
// keeps the full text fallback; an outline (empty pattern) never runs it.
// Whenever Tier 3 is narrowed or skipped by that policy a note points to
// fs.grep for raw text. So does fsSymbolNoteBinaryExcluded, which a call
// carries once when a usage or text listing ran without the binary
// extensions ((9921)). SearchText stops at wscodeindex.TextTimeLimit; the page
// then keeps the rows and count found so far with fsSymbolNoteTextTimeLimit
// ((9789)).
// The refresh wait and usage classification are not under that limit. The
// static text-mode tip also names fs.grep, but JSON replies carry no tip, so
// the note is the pointer both formats share.

const (
	fsSymbolNoteNoManager   = "code index is not available in this server process"
	fsSymbolNoteManagerDown = "code index is shutting down"
	fsSymbolNoteManagerErr  = "code index search failed; definitions were not searched"
	fsSymbolNoteSettings    = "code index settings could not be read; the index was not used"
	fsSymbolNoteTextSkipped = "text matches not counted: definitions filled the page"
	fsSymbolNoteTextFailed  = "text search failed; text matches were not counted"
	fsSymbolNoteTextPartial = "text search incomplete: some files were skipped (unreadable, changed, or over the size bound) or the scan budget was reached; text counts and rows are lower bounds"
	fsSymbolNoteNoIgnore    = "respect_gitignore=false widens the text tier only; definitions follow git's tracked and untracked-not-ignored files"
	// fsSymbolNoteOutline and fsSymbolNoteTextNarrowed are the (9123)
	// fs.grep pointers of a skipped or narrowed text tier.
	fsSymbolNoteOutline      = "outline lists definitions only, with no text tier; raw text: fs.grep"
	fsSymbolNoteTextNarrowed = "text tier skips indexed files up to 2 MiB except for parse failures and, in definition searches, files with truncated extraction. Use fs.grep for raw text"
	// fsSymbolNoteBinaryExcluded states the listing policy, not that any
	// such file exists.
	fsSymbolNoteBinaryExcluded = "text and usage listings exclude common binary extensions such as .dll, .png and .zip. fs.grep searches such a file only if it holds text, not binary data"
	// fsSymbolNoteBinaryFile answers a path that names one binary file. No
	// completeness note accompanies it ((9994)).
	fsSymbolNoteBinaryFile = "file is binary; not searched"

	// Group B/C (usage and zone kinds) notes.
	fsSymbolNoteUsageErr        = "code index usage search failed; usage and zone kinds were not classified"
	fsSymbolNoteRowsTextSkipped = "text matches not counted: classified rows filled the page"
	fsSymbolNoteNoIgnoreMixed   = "respect_gitignore=false widens the text tier and usage and zone kinds only; definitions follow git's tracked and untracked-not-ignored files"
	// fsSymbolNoteMatchInDefsOnly is the (50) note of a kind array mixing
	// definition kinds with usage or zone kinds.
	fsSymbolNoteMatchInDefsOnly = "match_in applied to definition kinds only"

	// fsSymbolNoteOutlineRefreshing replaces "no matches." for an outline
	// whose index refresh is still running or has failed.
	fsSymbolNoteOutlineRefreshing = "index refreshing; retry outline"

	// The completeness notes. Each is emitted only when everything it names
	// was served, and none claims anything about raw text occurrences.
	fsSymbolNoteCompleteDefs             = "complete: matching definitions counted in indexed files; raw text in them requires fs.grep"
	fsSymbolNoteCompleteDefsRecoverable  = "complete: matching definitions counted in indexed files (some files had recoverable syntax errors); raw text in them requires fs.grep"
	fsSymbolNoteCompleteUsage            = "complete: all in-scope candidate files classified (syntactic AST match only, not semantic receiver resolution)"
	fsSymbolNoteCompleteMixed            = "complete: matching definitions counted in indexed files and all in-scope candidate files classified (syntactic AST match only, not semantic receiver resolution); raw text requires fs.grep"
	fsSymbolNoteCompleteMixedRecoverable = "complete: matching definitions counted in indexed files (some files had recoverable syntax errors) and all in-scope candidate files classified (syntactic AST match only, not semantic receiver resolution); raw text requires fs.grep"
)

// fsSymbolNoteTextTimeLimit replaces fsSymbolNoteTextPartial when the text
// tier ran out of time. It must read correctly on an empty page too: the
// requested offset may simply not have been reached (9805).
var fsSymbolNoteTextTimeLimit = fmt.Sprintf("text search stopped at its %s time limit; text counts and rows are lower bounds, and more matches may follow even on an empty or last page; narrow pattern, path or glob", wscodeindex.TextTimeLimit)

// The longest a code.symbols call waits for the index refresh before it
// answers partial and leaves the refresh running. An outline has no text
// tier to fall back on, so it waits longer.
var (
	fsSymbolPatternRefreshWait = 3 * time.Second
	fsSymbolOutlineRefreshWait = 15 * time.Second
)

// fsSymbolRefreshFactory builds a search's detached refresh factory; tests
// replace it to hold or fail that refresh.
var fsSymbolRefreshFactory = fsSymbolRefreshFactoryFor

// fsSymbolCompleteNote is the completeness note res has earned, or "".
// usageComplete is read only for usage and zone kinds.
func fsSymbolCompleteNote(res wscodeindex.Result, usage, defs, usageComplete bool) string {
	if !res.ServedAll() || usage && !usageComplete {
		return ""
	}
	recoverable := res.RecoverableErrors > 0
	switch {
	case usage && !defs:
		return fsSymbolNoteCompleteUsage
	case usage && recoverable:
		return fsSymbolNoteCompleteMixedRecoverable
	case usage:
		return fsSymbolNoteCompleteMixed
	case recoverable:
		return fsSymbolNoteCompleteDefsRecoverable
	default:
		return fsSymbolNoteCompleteDefs
	}
}

// fsSymbolSniffBinary judges the head of sc's single target file through the
// text tier's guarded opener. withhold reports that the call may not claim
// completeness: the file is binary, or a visible error left it unread. A
// denied file reads as missing and changes nothing, so it stays undisclosed.
// err is the scope's own failure, which ends the call.
func fsSymbolSniffBinary(sc *fsSymbolScope) (binary, withhold bool, err error) {
	binary, openErr := wscodeindex.BinaryHead(sc.openText, filepath.Join(sc.root, filepath.FromSlash(sc.prefix)))
	if err := sc.err(); err != nil {
		return false, true, err
	}
	return binary, binary || openErr != nil && !errors.Is(openErr, fs.ErrNotExist), nil
}

// codeSymbols answers code.symbols. Every argument is validated before any
// file, git, config, or index access.
func (s *Server) codeSymbols(ctx context.Context, entry sessionEntry, grepRoot, target string, guard *fsCacheGuard, lim fsLimits, args map[string]any) (string, error) {
	a, err := parseFSSymbolArgs(args)
	if err != nil {
		return "", err
	}
	if entry.companionRole == CompanionRoleRigStudio {
		return "", errors.New("not available in a Rig Studio session; use fs.grep for raw text")
	}
	protection := newFSProtection(guard)
	if err := protection.CheckPath(target); err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	sc, err := s.newFSSymbolScope(grepRoot, target, info.IsDir(), a.glob, protection)
	if err != nil {
		return "", err
	}
	// A hard link or alias of a provider credential inside the worktree
	// cannot be told apart by name; refuse as git.search does.
	if err := wsdashboard.NewProviderCredentialProtection().CheckGitWorktreeCredentials(); err != nil {
		return "", err
	}

	var notes []string
	resolver := wsconfig.NewResolver(s.configOptions(), builtinConfigDefaults(), nil, nil)
	settings, err := wsconfig.ReadCodeIndexSettings(&resolver)
	if err != nil {
		settings = wsconfig.CodeIndexSettings{}
		notes = append(notes, fsSymbolNoteSettings)
	}
	notes = append(notes, settings.Notes...)

	q := wscodeindex.Query{
		Pattern: a.pattern, MatchIn: a.matchIn, Kinds: a.kinds,
		Literal: a.literal, CaseInsensitive: a.insensitive,
		Offset: a.offset, Limit: a.limit, Include: sc.include,
		// A definition-name search lets the text tier read an exact-name
		// pattern as a name in files the index did not fully serve.
		ExactName: len(a.defKinds) > 0 && (a.matchIn == "" || a.matchIn == "name"),
	}
	// Scope narrows what the index and git read (SQL path predicate,
	// literal pathspec); Include stays the protection and glob authority.
	// The root ("") is no scope.
	if wscodeindex.LocalPath(sc.prefix) {
		q.Scope, q.ScopeFile = sc.prefix, sc.file
	}
	// Both listings, SearchUsage's and SearchText's, report here before they
	// return, so one note covers the call.
	binaryExcluded := false
	q.OnBinaryExclusion = func() { binaryExcluded = true }
	usage := len(a.usageKinds) > 0
	var res wscodeindex.Result
	usageComplete := false
	if usage {
		var extra []string
		res, extra, usageComplete, err = s.fsSymbolUsage(ctx, sc, settings, a, q)
		notes = append(extra, notes...)
	} else {
		res, err = s.fsSymbolDefinitions(ctx, sc, settings, q)
	}
	if err != nil {
		return "", err
	}
	if err := sc.err(); err != nil {
		return "", err
	}

	page := fsSymbolPage{Query: q, Usage: usage}
	defs := len(res.Rows)
	// tier3 holds the truncation disclosure and the text tier's own
	// completeness notices, which follow the index's lower-bound notes ahead
	// of incidental ones. The truncation leads ((9924)): it is why the
	// completeness note is missing. Usage-only results never carry one.
	var tier3 []string
	truncationNote := res.TruncationNoteFor(sc.display)
	if truncationNote != "" {
		tier3 = append(tier3, truncationNote)
	}
	// (9123): a healthy index serves every indexed-language path, so the
	// text tier reads only the rest; a degraded one keeps the full fallback.
	// A stream cut short (a lower-bound note: the scoped row cap, or the
	// usage candidate-file cap) did not serve every path either, so it keeps
	// the full fallback rather than answer a silent zero. (9787), (9898): files
	// that failed to parse or were truncated are read as text beside the rest,
	// and only more of them than the index tracks by path keep the full
	// fallback. Ignored files are never indexed, so respect_gitignore=false
	// keeps it too (git's listing cannot tell an ignored path from an indexed
	// one). SearchText itself keeps files too large for the index to extract.
	text := res.TextQuery(wscodeindex.Query{
		Pattern: a.pattern, Literal: a.literal, CaseInsensitive: a.insensitive,
		Include: sc.include, Scope: q.Scope, ScopeFile: q.ScopeFile,
		OnBinaryExclusion: q.OnBinaryExclusion, ExactName: q.ExactName,
	}, a.respectIgnore)
	narrowed := text.SkipIndexed
	switch {
	case a.outline:
		// The index pages an outline itself (NextOffset zero at its end);
		// no text tier follows it.
		tier3 = append(tier3, fsSymbolNoteOutline)
	case defs >= a.limit:
		// (41)b: definitions fill the page; the text tier is not searched.
		if res.NextOffset == 0 {
			res.NextOffset = a.offset + defs
		}
		if usage {
			tier3 = append(tier3, fsSymbolNoteRowsTextSkipped)
		} else {
			tier3 = append(tier3, fsSymbolNoteTextSkipped)
		}
		if narrowed {
			// Later pages reach the narrowed text tier.
			tier3 = append(tier3, fsSymbolNoteTextNarrowed)
		}
	default:
		text.Offset, text.Limit = max(0, a.offset-(res.Confirmed+res.Candidates)), a.limit-defs
		rows, count, textErr := wscodeindex.SearchText(ctx,
			wscodeindex.Options{Root: sc.root, Env: fsSymbolGitEnv(s.environ(), sc.root), OpenDirty: sc.openText},
			text, a.respectIgnore)
		if err := sc.err(); err != nil {
			return "", err
		}
		counted, textNotes := fsSymbolTextOutcome(textErr, narrowed)
		switch {
		case counted:
			page.TextCounted, page.TextCount = true, count
			res.Rows = append(res.Rows, rows...)
			// Read the rows before their paths are rewritten for display.
			// These follow the notes that make a count a lower bound.
			textNotes = append(textNotes, text.TextFallbackNotes(res.Rows, truncationNote != "")...)
			res.NextOffset = fsSymbolTextNext(a.offset+defs, text.Offset, len(rows), count)
		case ctx.Err() != nil:
			return "", context.Cause(ctx)
		}
		tier3 = append(tier3, textNotes...)
		// Usage and zone kinds read the same widened file set as the text
		// tier, so only definitions are left out by respect_gitignore=false.
		if !a.respectIgnore {
			switch {
			case !usage:
				notes = append(notes, fsSymbolNoteNoIgnore)
			case len(a.defKinds) > 0:
				notes = append(notes, fsSymbolNoteNoIgnoreMixed)
			}
		}
	}
	// An outline has no text tier, so an unfinished or failed refresh must
	// not read as an outline with nothing in it.
	if a.outline && (res.RefreshPending || res.RefreshFailed) {
		page.EmptyMessage = fsSymbolNoteOutlineRefreshing
		tier3 = append(tier3, fsSymbolNoteOutlineRefreshing)
	}
	complete := fsSymbolCompleteNote(res, usage, len(a.defKinds) > 0, usageComplete)
	// git's listing silently drops a binary file, so a call naming one would
	// read as a complete search without matches. Text rows prove it is not.
	if sc.file && info.Mode().IsRegular() && !wscodeindex.Indexable(sc.prefix) && page.TextCount == 0 {
		binary, withhold, err := fsSymbolSniffBinary(sc)
		if err != nil {
			return "", err
		}
		if binary {
			tier3 = append(tier3, fsSymbolNoteBinaryFile)
		}
		if withhold {
			complete = ""
		}
	}
	if complete != "" {
		tier3 = append(tier3, complete)
	}
	if binaryExcluded {
		tier3 = append(tier3, fsSymbolNoteBinaryExcluded)
	}
	for i := range res.Rows {
		res.Rows[i].Path = sc.display(res.Rows[i].Path)
	}
	res.Notes = fsSymbolOrderNotes(res.Notes, tier3, notes)
	page.Result = res
	return formatFSSymbolPage(page, a.jsonFormat, lim)
}

// fsSymbolTextOutcome reports whether a SearchText that returned err has rows
// and a count to show, and the text tier's notes in order: first the one
// that makes the count a lower bound, whatever the page holds. The error text
// can name paths, so a failure is reported only as a fact.
func fsSymbolTextOutcome(err error, narrowed bool) (counted bool, notes []string) {
	switch {
	case err == nil:
	case errors.Is(err, wscodeindex.ErrTextTimeLimit):
		notes = append(notes, fsSymbolNoteTextTimeLimit)
	case errors.Is(err, wscodeindex.ErrTextIncomplete):
		notes = append(notes, fsSymbolNoteTextPartial)
	default:
		return false, []string{fsSymbolNoteTextFailed}
	}
	if narrowed {
		notes = append(notes, fsSymbolNoteTextNarrowed)
	}
	return true, notes
}

// fsSymbolTextNext is the combined offset after a page whose text rows start
// at combined offset start and text offset textOffset, or 0 when none of the
// count matching lines follows them.
func fsSymbolTextNext(start, textOffset, rows, count int) int {
	if textOffset+rows < count {
		return start + rows
	}
	return 0
}

// fsSymbolOrderNotes puts the index's lower-bound notes first (for usage
// and zone kinds, index holds both the definition search's and SearchUsage's
// notes), then the truncation, text tier and listing notices, then this
// call's settings and other incidental notes, then the index's remaining
// notes, so bounded direct text, which drops later notes, keeps every note
// that qualifies a count.
func fsSymbolOrderNotes(index, tier3, incidental []string) []string {
	out := make([]string, 0, len(index)+len(tier3)+len(incidental))
	var rest []string
	for _, n := range index {
		if wscodeindex.LowerBoundNote(n) {
			out = append(out, n)
		} else {
			rest = append(rest, n)
		}
	}
	out = append(out, tier3...)
	out = append(out, incidental...)
	return append(out, rest...)
}

// fsSymbolDefinitions runs the Tier 1 and 2 search. Anything short of the
// caller's own cancellation degrades to a visible offline status instead of
// failing the call or answering a silent zero; manager error text, which can
// name paths, is never shown.
func (s *Server) fsSymbolDefinitions(ctx context.Context, sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, q wscodeindex.Query) (wscodeindex.Result, error) {
	m := s.codeIndexManager()
	if m == nil {
		return wscodeindex.Result{Status: "offline", Notes: []string{fsSymbolNoteNoManager}}, nil
	}
	opts := wscodeindex.Options{
		Root: sc.root, SharedDir: sc.layout.SharedDir, CacheRoot: sc.layout.CacheRoot,
		Disabled: !settings.Enabled, MirrorURL: settings.MirrorURL, LocalDir: settings.LocalDir,
		Env: fsSymbolGitEnv(s.environ(), sc.root), OpenDirty: sc.openIndexed,
	}
	wait := fsSymbolPatternRefreshWait
	if q.Pattern == "" {
		wait = fsSymbolOutlineRefreshWait
	}
	opts.RefreshWait = wait
	opts.RefreshFactory = fsSymbolRefreshFactory(sc, settings, opts.Env)
	// Windows only: the subtree watcher refreshes in the background with a
	// detached copy of this call's binding (fs_symbol_prefetch.go).
	opts.WatchPrefetch = fsSymbolWatchPrefetchFor(sc, settings, opts.Env)
	res, err := m.Search(ctx, opts, q)
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return wscodeindex.Result{}, context.Cause(ctx)
	}
	// A refused worktree credential check fails the call, as the check
	// before the search does.
	var credErr *fsSymbolCredError
	if errors.As(err, &credErr) {
		return wscodeindex.Result{}, credErr.err
	}
	note := fsSymbolNoteManagerErr
	if errors.Is(err, wscodeindex.ErrClosed) {
		note = fsSymbolNoteManagerDown
	}
	return wscodeindex.Result{Status: "offline", Notes: []string{note}}, nil
}

// fsSymbolUsage answers a kind set holding usage or zone kinds (Group B/C),
// with or without definition kinds (Group A). SearchUsage returns unpaged
// per-tier prefixes; definitions, when requested, are fetched whole (offset
// 0, RowCap rows) so the union can be sorted by (tier, path, start, end,
// kind), deduplicated on (path, start, end, kind), and windowed at
// [offset, offset+limit) exactly. extra holds the incidental notes the
// call adds ahead of the settings notes: the (50) match_in note on a mixed
// set and the possible_call caveat, which bounded direct text must not drop
// behind the index's remaining notes. usageComplete reports that SearchUsage
// classified every in-scope candidate file.
func (s *Server) fsSymbolUsage(ctx context.Context, sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, a fsSymbolArgs, q wscodeindex.Query) (res wscodeindex.Result, extra []string, usageComplete bool, err error) {
	var defs wscodeindex.Result
	if len(a.defKinds) > 0 {
		dq := q
		dq.Kinds, dq.Offset, dq.Limit = a.defKinds, 0, wscodeindex.RowCap
		if defs, err = s.fsSymbolDefinitions(ctx, sc, settings, dq); err != nil {
			return wscodeindex.Result{}, nil, false, err
		}
	}
	uq := q
	uq.Kinds, uq.MatchIn = a.usageKinds, ""
	use, err := s.fsSymbolUsageRows(ctx, sc, settings, uq, a.respectIgnore)
	if err != nil {
		return wscodeindex.Result{}, nil, false, err
	}

	rows := make([]wscodeindex.Row, 0, len(defs.Rows)+len(use.Rows))
	rows = append(append(rows, defs.Rows...), use.Rows...)
	slices.SortStableFunc(rows, func(x, y wscodeindex.Row) int {
		return cmp.Or(cmp.Compare(x.Tier, y.Tier), cmp.Compare(x.Path, y.Path),
			cmp.Compare(x.Start, y.Start), cmp.Compare(x.End, y.End), cmp.Compare(x.Kind, y.Kind))
	})
	rows = slices.CompactFunc(rows, func(x, y wscodeindex.Row) bool {
		return x.Path == y.Path && x.Start == y.Start && x.End == y.End && x.Kind == y.Kind
	})
	var window []wscodeindex.Row
	if a.offset < len(rows) {
		window = rows[a.offset:min(len(rows), a.offset+a.limit)]
	}

	if len(a.defKinds) > 0 {
		extra = append(extra, fsSymbolNoteMatchInDefsOnly)
	}
	caveat := false
	for _, k := range a.usageKinds {
		caveat = caveat || k == wscodeindex.KindPossibleCall || k == wscodeindex.KindRef
	}
	if caveat {
		extra = append(extra, wscodeindex.UsageNotePossibleCall)
	}
	useNotes := slices.DeleteFunc(slices.Clone(use.Notes), func(n string) bool { return n == wscodeindex.UsageNotePossibleCall })
	// Start from defs: its exact count, parse counts, refresh state, and
	// failed files carry over. Its paging does not: the window is paged here.
	res = defs.WithUsageFailures(use)
	res.Rows, res.NextOffset = window, 0
	res.Confirmed += use.Confirmed
	res.Candidates += use.Candidates
	res.Status = fsSymbolWorseStatus(defs.Status, use.Status)
	res.Notes = fsSymbolUnionNotes(defs.Notes, useNotes)
	return res, extra, !use.Incomplete, nil
}

// fsSymbolUsageRows runs SearchUsage. Like fsSymbolDefinitions, anything
// short of the caller's own cancellation degrades to a visible offline
// status with a generic note; the manager's error text is never shown.
// Files are opened through the text tier's guarded opener: the classifier
// reads live worktree files as the text tier does.
func (s *Server) fsSymbolUsageRows(ctx context.Context, sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, q wscodeindex.Query, respectIgnore bool) (wscodeindex.UsageResult, error) {
	m := s.codeIndexManager()
	if m == nil {
		return wscodeindex.UsageResult{Status: "offline", Notes: []string{fsSymbolNoteNoManager}, Incomplete: true}, nil
	}
	res, err := m.SearchUsage(ctx, wscodeindex.Options{
		Root: sc.root, CacheRoot: sc.layout.CacheRoot,
		Disabled: !settings.Enabled, MirrorURL: settings.MirrorURL, LocalDir: settings.LocalDir,
		Env: fsSymbolGitEnv(s.environ(), sc.root), OpenDirty: sc.openText,
	}, q, respectIgnore)
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return wscodeindex.UsageResult{}, context.Cause(ctx)
	}
	note := fsSymbolNoteUsageErr
	if errors.Is(err, wscodeindex.ErrClosed) {
		note = fsSymbolNoteManagerDown
	}
	return wscodeindex.UsageResult{Status: "offline", Notes: []string{note}, Incomplete: true}, nil
}

// fsSymbolStatusRank orders index statuses by how much they withhold:
// disabled answers nothing, then a refresh's downloading > offline >
// partial ranking.
var fsSymbolStatusRank = map[string]int{"": 0, "partial": 1, "offline": 2, "downloading": 3, "disabled": 4}

// fsSymbolWorseStatus is the more degraded of two index statuses.
func fsSymbolWorseStatus(x, y string) string {
	if fsSymbolStatusRank[y] > fsSymbolStatusRank[x] {
		return y
	}
	return x
}

// fsSymbolUnionNotes is the notes of both lists in order, each once.
func fsSymbolUnionNotes(lists ...[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, list := range lists {
		for _, n := range list {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}
