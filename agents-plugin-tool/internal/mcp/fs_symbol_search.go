package mcp

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// fs_symbol_search.go runs fs.grep's symbol mode: Tier 1 and 2 definitions
// from the code index and Tier 1 and 2 usage and zone rows from
// wscodeindex.SearchUsage, then, when they do not fill the page, Tier 3
// text hits from wscodeindex.SearchText in the same scope ((41)b).

const (
	fsSymbolNoteNoManager   = "code index is not available in this server process"
	fsSymbolNoteManagerDown = "code index is shutting down"
	fsSymbolNoteManagerErr  = "code index search failed; definitions were not searched"
	fsSymbolNoteSettings    = "code index settings could not be read; the index was not used"
	fsSymbolNoteTextSkipped = "text matches not counted: definitions filled the page"
	fsSymbolNoteTextFailed  = "text search failed; text matches were not counted"
	fsSymbolNoteTextPartial = "text search incomplete: some files were skipped (unreadable, changed, or over the size bound) or the scan budget was reached; text counts and rows are lower bounds"
	fsSymbolNoteNoIgnore    = "respect_gitignore=false widens the text tier only; definitions follow git's tracked and untracked-not-ignored files"

	// Group B/C (usage and zone kinds) notes.
	fsSymbolNoteUsageErr        = "code index usage search failed; usage and zone kinds were not classified"
	fsSymbolNoteRowsTextSkipped = "text matches not counted: classified rows filled the page"
	fsSymbolNoteNoIgnoreMixed   = "respect_gitignore=false widens the text tier and usage and zone kinds only; definitions follow git's tracked and untracked-not-ignored files"
	// fsSymbolNoteMatchInDefsOnly is the (50) note of a kind array mixing
	// definition kinds with usage or zone kinds.
	fsSymbolNoteMatchInDefsOnly = "match_in applied to definition kinds only"
)

// fsGrepSymbol answers fs.grep with kind set. Every argument is validated
// before any file, git, config, or index access.
func (s *Server) fsGrepSymbol(ctx context.Context, entry sessionEntry, grepRoot, target string, guard *fsCacheGuard, lim fsLimits, args map[string]any) (string, error) {
	a, err := parseFSSymbolArgs(args)
	if err != nil {
		return "", err
	}
	if entry.companionRole == CompanionRoleRigStudio {
		return "", errors.New("kind is not available in a Rig Studio session; drop kind for raw text")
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
	}
	usage := len(a.usageKinds) > 0
	var res wscodeindex.Result
	if usage {
		var extra []string
		res, extra, err = s.fsSymbolUsage(ctx, sc, settings, a, q)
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
	// tier3 holds the text tier's own completeness notices, which follow
	// the index's lower-bound notes ahead of incidental ones.
	var tier3 []string
	if defs >= a.limit {
		// (41)b: definitions fill the page; the text tier is not searched.
		if res.NextOffset == 0 {
			res.NextOffset = a.offset + defs
		}
		if usage {
			tier3 = append(tier3, fsSymbolNoteRowsTextSkipped)
		} else {
			tier3 = append(tier3, fsSymbolNoteTextSkipped)
		}
	} else {
		textOffset := max(0, a.offset-(res.Confirmed+res.Candidates))
		rows, count, textErr := wscodeindex.SearchText(ctx,
			wscodeindex.Options{Root: sc.root, Env: fsSymbolGitEnv(s.environ(), sc.root), OpenDirty: sc.openText},
			wscodeindex.Query{
				Pattern: a.pattern, Literal: a.literal, CaseInsensitive: a.insensitive,
				Offset: textOffset, Limit: a.limit - defs, Include: sc.include,
			}, a.respectIgnore)
		if err := sc.err(); err != nil {
			return "", err
		}
		switch {
		case textErr == nil, errors.Is(textErr, wscodeindex.ErrTextIncomplete):
			page.TextCounted, page.TextCount = true, count
			res.Rows = append(res.Rows, rows...)
			res.NextOffset = 0
			if textOffset+len(rows) < count {
				res.NextOffset = a.offset + defs + len(rows)
			}
			if textErr != nil {
				tier3 = append(tier3, fsSymbolNoteTextPartial)
			}
		case ctx.Err() != nil:
			return "", context.Cause(ctx)
		default:
			// The error text can name paths; only the fact is reported.
			tier3 = append(tier3, fsSymbolNoteTextFailed)
		}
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
	for i := range res.Rows {
		res.Rows[i].Path = sc.display(res.Rows[i].Path)
	}
	res.Notes = fsSymbolOrderNotes(res.Notes, tier3, notes)
	page.Result = res
	return formatFSSymbolPage(page, a.jsonFormat, lim)
}

// fsSymbolOrderNotes puts the index's lower-bound notes first (for usage
// and zone kinds, index holds both the definition search's and SearchUsage's
// notes), then the text tier's completeness notices, then this call's
// settings and other incidental notes, then the index's remaining notes, so
// bounded direct text, which drops later notes, keeps every note that
// qualifies a count.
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
// behind the index's remaining notes.
func (s *Server) fsSymbolUsage(ctx context.Context, sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, a fsSymbolArgs, q wscodeindex.Query) (wscodeindex.Result, []string, error) {
	var defs wscodeindex.Result
	if len(a.defKinds) > 0 {
		dq := q
		dq.Kinds, dq.Offset, dq.Limit = a.defKinds, 0, wscodeindex.RowCap
		var err error
		if defs, err = s.fsSymbolDefinitions(ctx, sc, settings, dq); err != nil {
			return wscodeindex.Result{}, nil, err
		}
	}
	uq := q
	uq.Kinds, uq.MatchIn = a.usageKinds, ""
	use, err := s.fsSymbolUsageRows(ctx, sc, settings, uq, a.respectIgnore)
	if err != nil {
		return wscodeindex.Result{}, nil, err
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

	var extra []string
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
	return wscodeindex.Result{
		Rows:       window,
		Confirmed:  defs.Confirmed + use.Confirmed,
		Exact:      defs.Exact,
		Candidates: defs.Candidates + use.Candidates,
		Status:     fsSymbolWorseStatus(defs.Status, use.Status),
		Notes:      fsSymbolUnionNotes(defs.Notes, useNotes),
	}, extra, nil
}

// fsSymbolUsageRows runs SearchUsage. Like fsSymbolDefinitions, anything
// short of the caller's own cancellation degrades to a visible offline
// status with a generic note; the manager's error text is never shown.
// Files are opened through the text tier's guarded opener: the classifier
// reads live worktree files as the text tier does.
func (s *Server) fsSymbolUsageRows(ctx context.Context, sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, q wscodeindex.Query, respectIgnore bool) (wscodeindex.UsageResult, error) {
	m := s.codeIndexManager()
	if m == nil {
		return wscodeindex.UsageResult{Status: "offline", Notes: []string{fsSymbolNoteNoManager}}, nil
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
	return wscodeindex.UsageResult{Status: "offline", Notes: []string{note}}, nil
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
