package mcp

import (
	"context"
	"errors"
	"os"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// fs_symbol_search.go runs fs.grep's symbol mode: Tier 1 and 2 definitions
// from the code index, then, when they do not fill the page, Tier 3 text
// hits from wscodeindex.SearchText in the same scope ((41)b).

const (
	fsSymbolNoteNoManager   = "code index is not available in this server process"
	fsSymbolNoteManagerDown = "code index is shutting down"
	fsSymbolNoteManagerErr  = "code index search failed; definitions were not searched"
	fsSymbolNoteSettings    = "code index settings could not be read; the index was not used"
	fsSymbolNoteTextSkipped = "text matches not counted: definitions filled the page"
	fsSymbolNoteTextFailed  = "text search failed; text matches were not counted"
	fsSymbolNoteTextPartial = "text search incomplete: some files were skipped (unreadable, changed, or over the size bound) or the scan budget was reached; text counts and rows are lower bounds"
	fsSymbolNoteNoIgnore    = "respect_gitignore=false widens the text tier only; definitions follow git's tracked and untracked-not-ignored files"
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
	res, err := s.fsSymbolDefinitions(ctx, sc, settings, q)
	if err != nil {
		return "", err
	}
	if err := sc.err(); err != nil {
		return "", err
	}

	page := fsSymbolPage{Query: q}
	defs := len(res.Rows)
	// tier3 holds the text tier's own completeness notices, which follow
	// the index's lower-bound notes ahead of incidental ones.
	var tier3 []string
	if defs >= a.limit {
		// (41)b: definitions fill the page; the text tier is not searched.
		if res.NextOffset == 0 {
			res.NextOffset = a.offset + defs
		}
		tier3 = append(tier3, fsSymbolNoteTextSkipped)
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
		if !a.respectIgnore {
			notes = append(notes, fsSymbolNoteNoIgnore)
		}
	}
	for i := range res.Rows {
		res.Rows[i].Path = sc.display(res.Rows[i].Path)
	}
	res.Notes = fsSymbolOrderNotes(res.Notes, tier3, notes)
	page.Result = res
	return formatFSSymbolPage(page, a.jsonFormat, lim)
}

// fsSymbolOrderNotes puts the index's lower-bound notes first, then the
// text tier's completeness notices, then this call's settings and other
// incidental notes, then the index's remaining notes, so bounded direct
// text, which drops later notes, keeps every note that qualifies a count.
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
