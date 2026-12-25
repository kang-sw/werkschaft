package mcp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// fs_symbol_scope.go parses fs.grep's symbol mode (kind set) arguments and
// builds one call's scope: the authorized worktree, the search target inside
// it, and the per-caller path filter and file opener the code index applies.

const (
	fsSymbolDefaultLimit = 20
	fsSymbolMaxLimit     = 1000
	// fsSymbolMaxOffset keeps offset+limit inside int on every platform.
	fsSymbolMaxOffset = 1 << 30
	// fsSymbolIncludeMemo bounds the per-call path verdict memo; paths past
	// it are judged again (lexically) on every row.
	fsSymbolIncludeMemo = 1 << 16
)

// fsSymbolKindValues is Group A, the definition kinds the code index
// answers; fsSymbolKindAccepted adds the Group B/C usage and zone kinds
// wscodeindex.SearchUsage answers.
var fsSymbolKindValues = map[string]bool{
	"def": true, "fn": true, "method": true, "type": true,
	"const": true, "var": true, "macro": true, "test": true,
}

func fsSymbolKindAccepted(k string) bool {
	return fsSymbolKindValues[k] || wscodeindex.UsageKind(k)
}

var fsSymbolMatchInValues = map[string]bool{"name": true, "signature": true, "all": true}

// errFSSymbolMatchInDefsOnly is the (50) refusal of a non-default match_in
// without any definition kind.
var errFSSymbolMatchInDefsOnly = errors.New(`match_in "signature" and "all" apply to definition kinds (def, fn, method, type, const, var, macro, test) only; drop match_in or add a definition kind`)

// errFSSymbolRawOnly is the (36)/(45) refusal of raw-only arguments.
var errFSSymbolRawOnly = errors.New(`mode, before, after and context_lines apply to raw text search only; with kind they must stay at their defaults (mode "content", 0) — drop them or drop kind`)

// fsSymbolArgs is one validated symbol mode request.
type fsSymbolArgs struct {
	pattern, glob, matchIn string
	kinds                  []string
	// defKinds and usageKinds split kinds into Group A and Group B/C, each
	// in request order.
	defKinds, usageKinds                            []string
	literal, insensitive, respectIgnore, jsonFormat bool
	offset, limit                                   int
}

// fsSymbolRequested reports whether args select symbol mode (a non-null
// kind). Without kind, match_in is ignored as documented, but a value outside
// its enum is still a visible argument error.
func fsSymbolRequested(args map[string]any) (bool, error) {
	if v, ok := args["kind"]; ok && v != nil {
		return true, nil
	}
	if v, ok := args["match_in"]; ok && v != nil {
		if _, err := parseFSSymbolMatchIn(v); err != nil {
			return false, err
		}
	}
	return false, nil
}

func parseFSSymbolMatchIn(v any) (string, error) {
	s, ok := v.(string)
	if !ok || !fsSymbolMatchInValues[s] {
		return "", errors.New(`match_in must be "name", "signature" or "all"`)
	}
	return s, nil
}

func parseFSSymbolKinds(v any) ([]string, error) {
	bad := errors.New(`kind must be one of def, fn, method, type, const, var, macro, test, possible_call, import, type_ref, ref, code, comment, string, or a non-empty array of them`)
	var raw []any
	switch typed := v.(type) {
	case string:
		raw = []any{typed}
	case []any:
		raw = typed
	case []string:
		for _, s := range typed {
			raw = append(raw, s)
		}
	default:
		return nil, bad
	}
	if len(raw) == 0 {
		return nil, bad
	}
	kinds := make([]string, 0, len(raw))
	for _, item := range raw {
		s, ok := item.(string)
		if !ok || !fsSymbolKindAccepted(s) {
			return nil, bad
		}
		kinds = append(kinds, s)
	}
	return kinds, nil
}

// fsSymbolBool reads an optional boolean argument strictly.
func fsSymbolBool(args map[string]any, key string, fallback bool) (bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return fallback, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be a boolean", key)
	}
	return b, nil
}

// parseFSSymbolArgs validates every symbol mode argument before any side
// effect: the kinds, match_in, raw-only arguments ((36)/(45)), booleans,
// format, paging bounds and the pattern itself.
func parseFSSymbolArgs(args map[string]any) (fsSymbolArgs, error) {
	var a fsSymbolArgs
	var err error
	if a.kinds, err = parseFSSymbolKinds(args["kind"]); err != nil {
		return a, err
	}
	for _, k := range a.kinds {
		if fsSymbolKindValues[k] {
			a.defKinds = append(a.defKinds, k)
		} else {
			a.usageKinds = append(a.usageKinds, k)
		}
	}
	a.matchIn = "name"
	if v, ok := args["match_in"]; ok && v != nil {
		if a.matchIn, err = parseFSSymbolMatchIn(v); err != nil {
			return a, err
		}
		// (50): without a definition kind an explicit "name" is a no-op,
		// but signature and all would silently do nothing.
		if len(a.defKinds) == 0 && a.matchIn != "name" {
			return a, errFSSymbolMatchInDefsOnly
		}
	}
	if v, ok := args["mode"]; ok && v != nil {
		if s, isString := v.(string); !isString || s != "content" {
			return a, errFSSymbolRawOnly
		}
	}
	for _, key := range []string{"before", "after", "context_lines"} {
		if v, ok := args[key]; ok && v != nil {
			n, err := exactIntegerArgument(args, key, 0)
			if err != nil {
				return a, err
			}
			if n != 0 {
				return a, errFSSymbolRawOnly
			}
		}
	}
	if a.literal, err = fsSymbolBool(args, "literal", false); err != nil {
		return a, err
	}
	if a.insensitive, err = fsSymbolBool(args, "case_insensitive", false); err != nil {
		return a, err
	}
	if a.respectIgnore, err = fsSymbolBool(args, "respect_gitignore", true); err != nil {
		return a, err
	}
	if v, ok := args["format"]; ok && v != nil {
		s, isString := v.(string)
		if !isString || (s != "text" && s != "json") {
			return a, errors.New(`format must be "text" or "json"`)
		}
		a.jsonFormat = s == "json"
	}
	if v, ok := args["glob"]; ok && v != nil {
		if a.glob, ok = v.(string); !ok {
			return a, errors.New("glob must be a string")
		}
	}
	if a.offset, err = exactIntegerArgument(args, "offset", 0); err != nil {
		return a, err
	}
	if a.offset < 0 {
		return a, errors.New("offset must not be negative")
	}
	if a.offset > fsSymbolMaxOffset {
		return a, fmt.Errorf("offset must be at most %d", fsSymbolMaxOffset)
	}
	if a.limit, err = exactIntegerArgument(args, "limit", fsSymbolDefaultLimit); err != nil {
		return a, err
	}
	if a.limit <= 0 {
		a.limit = fsSymbolDefaultLimit
	}
	a.limit = min(a.limit, fsSymbolMaxLimit)
	v := args["pattern"]
	pattern, isString := v.(string)
	if v != nil && !isString {
		return a, errors.New("pattern must be a string")
	}
	if pattern == "" {
		return a, errors.New("pattern is required")
	}
	a.pattern = pattern
	// The same expression the index and the text tier compile.
	expr := a.pattern
	if a.literal {
		expr = regexp.QuoteMeta(expr)
	}
	if a.insensitive {
		expr = "(?i)" + expr
	}
	if _, err := regexp.Compile(expr); err != nil {
		return a, fmt.Errorf("bad pattern: %w", err)
	}
	return a, nil
}

// fsSymbolScope is one symbol mode call's reach: the git worktree resolved
// from the authorized session root, the search target inside it, and the
// caller's own path verdicts. Include and the openers run only inside this
// call, never retained by the index manager.
type fsSymbolScope struct {
	// root is the canonical worktree top level the index and the text tier
	// search; layout is its clone's state layout (SharedDir, CacheRoot).
	root   string
	layout wsstate.Layout
	// sessionRoot is the canonical session root display paths are relative
	// to; equal to root in the common case.
	sessionRoot string
	// prefix is the target's slash path relative to root ("" for root);
	// file marks a single-file target, which ignores glob as raw mode does.
	prefix     string
	file       bool
	glob       *fsGrepGlobMatcher
	protection *fsProtection

	mu   sync.Mutex
	memo map[string]bool
	// protectionErr is the first incomplete credential identity scan an
	// opener met; the call fails with it rather than drop the file.
	protectionErr error
}

// newFSSymbolScope resolves the clone layout from the authorized session
// root (never from the requested path), then requires the target to lie in
// that worktree, outside .git and outside any nested repository, so the
// index of one clone never answers for another root.
func (s *Server) newFSSymbolScope(grepRoot, target string, isDir bool, glob string, protection *fsProtection) (*fsSymbolScope, error) {
	matcher, err := compileFSGrepGlobMatcher(glob)
	if err != nil {
		return nil, fmt.Errorf("bad glob %q: %v", glob, err)
	}
	state := s.stateOptions()
	state.Env = fsSymbolGitEnv(s.environ(), "")
	layout, _, worktree, err := wsstate.NewManager(state).Resolve(grepRoot)
	if err != nil {
		return nil, fmt.Errorf("kind needs the session root's git worktree: %w", err)
	}
	if layout.Plain || worktree.WorktreePath == "" {
		return nil, errors.New("kind searches a git worktree's code index and the session root is not in one; drop kind for raw text")
	}
	root := filepath.Clean(worktree.WorktreePath)
	sessionRoot := root
	if real, err := filepath.EvalSymlinks(grepRoot); err == nil {
		sessionRoot = filepath.Clean(real)
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, fmt.Errorf("kind searches the session's git worktree %s and path %s is outside it; drop kind for raw text", root, target)
	}
	rel = filepath.ToSlash(rel)
	if rel == "." {
		rel = ""
	}
	if fsSymbolGitSegment(rel) {
		return nil, errors.New("kind does not search inside .git; drop kind for raw text")
	}
	// A nested repository's files are not in this worktree's index or its
	// git grep; refuse rather than answer with an empty page.
	dir := real
	if !isDir {
		dir = filepath.Dir(real)
	}
	for dir != root && len(dir) > len(root) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return nil, fmt.Errorf("path %s is inside a nested git repository the session worktree's index does not cover; drop kind for raw text", target)
		}
		dir = filepath.Dir(dir)
	}
	// Include and the openers judge root-joined names lexically, so the
	// credential bases are also spelled as they resolve and as they lie under
	// root: a base configured through a symlinked spelling of the worktree,
	// or through a link that points into it, is otherwise missed by name.
	if protection != nil {
		protection.cred.AliasNamesUnder(root)
	}
	return &fsSymbolScope{
		root: root, layout: layout, sessionRoot: sessionRoot, prefix: rel, file: !isDir,
		glob: matcher, protection: protection, memo: map[string]bool{},
	}, nil
}

// fsSymbolGitEnv is environ without any GIT_* variable, so the caller's
// environment can never point git (or the index's git runs) at another
// repository, index, object store or config. A non-empty root also stops
// repository discovery above it.
func fsSymbolGitEnv(environ []string, root string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if len(kv) >= 4 && strings.EqualFold(kv[:4], "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	if root != "" {
		env = append(env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(root))
	}
	return env
}

func fsSymbolGitSegment(rel string) bool {
	if rel == "" {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.EqualFold(seg, ".git") {
			return true
		}
	}
	return false
}

// include is the code index's Query.Include for this caller: the target
// prefix, the glob relative to the target (raw mode's semantics, including
// pruned directories), no .git segment, and the caller's credential and
// cache-guard name verdict. It never opens or stats a file, so a warm hit
// costs one lexical verdict per distinct path; aliases that a name cannot
// reveal are refused up front by the worktree credential link check and
// through the guarded openers.
func (sc *fsSymbolScope) include(rel string) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if v, ok := sc.memo[rel]; ok {
		return v
	}
	v := sc.decide(rel)
	if len(sc.memo) < fsSymbolIncludeMemo {
		sc.memo[rel] = v
	}
	return v
}

// decide rejects any path that is not clean, relative, slash-separated, and
// outside .git (a corrupt stored path, say) before the ancestor walk below,
// which would otherwise never reach "." from an absolute path.
func (sc *fsSymbolScope) decide(rel string) bool {
	if !wscodeindex.LocalPath(rel) {
		return false
	}
	inner := rel
	switch {
	case sc.file:
		if rel != sc.prefix {
			return false
		}
	case sc.prefix != "":
		if !strings.HasPrefix(rel, sc.prefix+"/") {
			return false
		}
		inner = rel[len(sc.prefix)+1:]
	}
	if !sc.file {
		for d := path.Dir(inner); d != "."; d = path.Dir(d) {
			if sc.glob.pruneDir(d) {
				return false
			}
		}
		if !sc.glob.MatchString(inner) {
			return false
		}
	}
	return !sc.protection.DeniesName(filepath.Join(sc.root, filepath.FromSlash(rel)))
}

// openGuarded opens abs under the caller's credential and cache guard: the
// name first, then the opened handle (hard-link and handle-path aliases).
func (sc *fsSymbolScope) openGuarded(abs string) (*os.File, bool, error) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.protection.DeniesName(abs) {
		return nil, true, nil
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, false, err
	}
	if _, err := fsCheckOpened(f, sc.protection); err != nil {
		f.Close()
		// An incomplete identity scan is no verdict on the file: as in raw
		// fs.grep, the call fails instead of silently dropping it.
		if errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
			if sc.protectionErr == nil {
				sc.protectionErr = err
			}
			return nil, false, err
		}
		return nil, true, nil
	}
	return f, false, nil
}

// err is the first credential scan budget error an opener met, if any.
func (sc *fsSymbolScope) err() error {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.protectionErr
}

// openIndexed is the index's OpenDirty. A denied file reads as not found,
// which the indexer skips without reading it, counting it, or naming it in
// a note the shared snapshot could later show another caller.
func (sc *fsSymbolScope) openIndexed(abs string) (*os.File, error) {
	f, denied, err := sc.openGuarded(abs)
	if denied {
		return nil, fs.ErrNotExist
	}
	return f, err
}

// openText is the text tier's opener. A denied file reads as not found,
// which SearchText skips without counting it as skipped, so a partial-scan
// note never reveals that a protected path exists.
func (sc *fsSymbolScope) openText(abs string) (*os.File, error) {
	f, denied, err := sc.openGuarded(abs)
	if denied {
		return nil, fs.ErrNotExist
	}
	return f, err
}

// display maps a root-relative row path to the session's convention:
// relative inside the session root, absolute outside it.
func (sc *fsSymbolScope) display(rel string) string {
	if sc.sessionRoot == sc.root {
		return rel
	}
	return fsDisplayPath(sc.sessionRoot, filepath.Join(sc.root, filepath.FromSlash(rel)))
}
