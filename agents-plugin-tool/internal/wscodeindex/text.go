package wscodeindex

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// Tier 3 text rows.
const (
	kindText = "text"
	tierText = 3
)

const (
	// maxTextLimit bounds one text page, so retained rows stay bounded.
	maxTextLimit = 1000
	// maxTextSigBytes bounds one retained line; a longer one is cut on a
	// UTF-8 rune boundary and marked. Matching always sees the whole line.
	maxTextSigBytes = 1024
	// textBinarySniff is the head a NUL byte in marks a binary file, as git
	// grep -I judges it.
	textBinarySniff = 8000
	// maxTextDirCache bounds the verified-directory cache of one search.
	maxTextDirCache = 4096
	// textCancelLines is how often a long file rechecks cancellation.
	textCancelLines = 4096
)

// textLimits are the scan bounds of one text search. Tests shrink them.
type textLimits struct {
	fileBytes int64 // a file larger than this is skipped
	scanBytes int64 // bytes read across all files before the scan stops
}

var defaultTextLimits = textLimits{fileBytes: 8 << 20, scanBytes: 256 << 20}

// ErrTextIncomplete marks a text search whose rows and count are lower
// bounds: some candidate files were skipped (unreadable, denied by the file
// guard, changed during the search, or over the size bound) or the scan
// stopped at its byte budget. SearchText returns it wrapped, together with
// the rows and count it did collect.
var ErrTextIncomplete = errors.New("wscodeindex: text search incomplete")

// SearchText is the Tier 3 raw-text fallback over the worktree at
// opts.Root: tracked and untracked text files that git grep --untracked
// lists (standard excludes apply when respectIgnore is set), with every
// line matched in Go by q's RE2 pattern (q.Literal and q.CaseInsensitive
// honored exactly as in raw fs.grep). Git only prefilters candidate files
// with a fixed string every match must contain; it never decides a match.
//
// q.Include is applied to each root-relative slash path, and opts.OpenDirty
// (os.Open when nil) to each file, before any byte of it is read or counted.
// Symlinks, paths under a symlinked directory, .git segments, and paths
// that leave the root are skipped. count is the exact number of matching
// lines before paging; rows hold lines q.Offset through q.Offset+q.Limit-1
// in git's file order and line order, with Kind "text", Tier 3, and
// Start = End = the one-based line number. A non-positive q.Limit counts
// without rows; a larger one is clamped to maxTextLimit. q.MatchIn and
// q.Kinds are ignored. q.Scope narrows git's listing through a literal
// pathspec, and q.SkipIndexed leaves out every Indexable regular file the
// index would read (at most maxExtractSourceBytes), uncounted and unread,
// except the failed files Result.TextQuery put in q. Those are read only
// when git lists them, through the same Include and guards as any other.
//
// An error wrapping ErrTextIncomplete comes with the rows and count
// collected so far, which are then lower bounds. Any other error returns
// no rows. Cancellation stops git before SearchText returns.
func SearchText(ctx context.Context, opts Options, q Query, respectIgnore bool) (rows []Row, count int, err error) {
	return searchText(ctx, opts, q, respectIgnore, defaultTextLimits)
}

func searchText(ctx context.Context, opts Options, q Query, respectIgnore bool, lim textLimits) ([]Row, int, error) {
	if opts.Root == "" || !filepath.IsAbs(opts.Root) {
		return nil, 0, errors.New("wscodeindex: text search needs an absolute worktree root")
	}
	if q.Offset < 0 {
		return nil, 0, fmt.Errorf("wscodeindex: negative offset %d", q.Offset)
	}
	tp, err := compileText(q)
	if err != nil {
		return nil, 0, err
	}
	if tp.impossible {
		return nil, 0, nil
	}
	s := &textScan{
		ctx: ctx, root: filepath.Clean(opts.Root), re: tp.re, include: q.Include, open: opts.OpenDirty,
		skipIndexed: q.SkipIndexed, failed: q.failed,
		offset: q.Offset, limit: min(max(q.Limit, 0), maxTextLimit), lim: lim,
		br: bufio.NewReaderSize(nil, 64<<10), dirs: map[string]bool{},
	}
	if s.open == nil {
		s.open = os.Open
	}
	if err := runTextGrep(ctx, s.root, opts.Env, tp, respectIgnore, q.Scope, s.consume, func() bool { return s.listed > 0 }); err != nil {
		return nil, 0, err
	}
	return s.rows, s.count, s.incomplete()
}

// runTextGrep streams git grep's NUL-separated listing of the text files
// holding tp's prefilter to consume, and maps its failures: a cancellation
// (wrapping the context's cause), a malformed listing (errTextScan), or a
// failed git run (textGitError). listed reports whether consume saw a file,
// since git grep exits 1 when it lists none. A consume error of
// wsgit.ErrStopStream stops the listing without an error. A non-empty scope
// (a validated Query.Scope) narrows the listing to that file or directory.
func runTextGrep(ctx context.Context, root string, env []string, tp textPattern, respectIgnore bool, scope string,
	consume func(io.Reader) error, listed func() bool) error {
	g := newCodeGit(root, env)
	err := g.stream(ctx, nil, consume, textGrepArgs(tp, respectIgnore, scope)...)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("wscodeindex: text search: %w", context.Cause(ctx))
	}
	if err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(err, errTextScan):
			return err
		case errors.As(err, &exit) && exit.ExitCode() == 1 && !listed():
			// git grep exits 1 when it lists nothing.
		case errors.As(err, &exit):
			return &textGitError{code: exit.ExitCode(), err: err}
		default:
			return &textGitError{code: -1, err: err}
		}
	}
	return nil
}

// textGrepArgs returns runTextGrep's git argv after the global options.
func textGrepArgs(tp textPattern, respectIgnore bool, scope string) []string {
	args := []string{
		"-c", "grep.fallbackToNoIndex=false", "-c", "grep.fullName=false",
		"grep", "--untracked", "--no-recurse-submodules", "--no-textconv", "--no-color",
		"-l", "-z", "-I", "-F",
	}
	if !respectIgnore {
		args = append(args, "--no-exclude-standard")
	}
	if tp.fold {
		args = append(args, "-i")
	}
	// -e keeps a literal that starts with '-' an operand, and -- ends
	// options (a bare -- when unscoped); -z output needs no unquoting.
	args = append(args, "-e", tp.prefilter, "--")
	if scope != "" {
		// gitSafeEnv sets GIT_LITERAL_PATHSPECS=1, so the scope is matched
		// literally (* ? [ and a leading ':' are plain runes, and no magic
		// such as :(top) is parsed) and relative to the working directory,
		// which is Root, the worktree's top level. git matches a pathspec as
		// the whole path or a leading directory, so one spelling serves a
		// file and a directory, and dir never matches dir2.
		args = append(args, scope)
	}
	return args
}

// textGitError reports a failed git grep without echoing its arguments or
// stderr, which can carry absolute paths, into the caller's reply. Unwrap
// keeps the full error for logs.
type textGitError struct {
	code int
	err  error
}

func (e *textGitError) Error() string {
	if e.code < 0 {
		return "wscodeindex: text search: git grep could not run"
	}
	return fmt.Sprintf("wscodeindex: text search: git grep failed with exit status %d", e.code)
}

func (e *textGitError) Unwrap() error { return e.err }

// errTextScan marks a malformed git grep listing.
var errTextScan = errors.New("wscodeindex: text search: malformed git grep listing")

// textPattern is the compiled text query: the RE2 matcher, the fixed
// string git prefilters files with ("" lists every text file), and whether
// that prefilter needs git's ASCII case folding.
type textPattern struct {
	re         *regexp.Regexp
	prefilter  string
	fold       bool
	impossible bool // a required literal spans lines, so no line can match
}

// compileText builds the matcher exactly as raw fs.grep and the symbol
// query do, then derives the prefilter from the literals every match must
// contain (requiredLiterals: no NUL, no U+FFFD, and folded runes only with
// all-ASCII fold orbits). A folded pattern keeps only all-ASCII runs, which
// git -F -i folds byte for byte as RE2 does; otherwise git -F compares the
// literal's UTF-8 bytes exactly. Either way every file holding an RE2 match
// holds the prefilter, so git can only over-list.
func compileText(q Query) (textPattern, error) {
	if q.Pattern == "" {
		return textPattern{}, errors.New("wscodeindex: text search needs a pattern")
	}
	if err := validScope(q.Scope); err != nil {
		return textPattern{}, err
	}
	expr := q.Pattern
	if q.Literal {
		expr = regexp.QuoteMeta(expr)
	}
	if q.CaseInsensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return textPattern{}, fmt.Errorf("wscodeindex: pattern: %w", err)
	}
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return textPattern{}, fmt.Errorf("wscodeindex: pattern: %w", err)
	}
	tp := textPattern{re: re, fold: hasFoldedLiteral(tree)}
	for _, lit := range requiredLiterals(tree) {
		if strings.ContainsRune(lit, '\n') {
			// Lines never contain a newline.
			return textPattern{re: re, impossible: true}, nil
		}
		runs := []string{lit}
		if tp.fold {
			runs = asciiRuns(lit)
		}
		for _, run := range runs {
			if len(run) > len(tp.prefilter) {
				tp.prefilter = run
			}
		}
	}
	if tp.prefilter == "" {
		tp.fold = false
	}
	return tp, nil
}

// hasFoldedLiteral reports whether any literal of re matches case-folded.
func hasFoldedLiteral(re *syntax.Regexp) bool {
	if re.Op == syntax.OpLiteral && re.Flags&syntax.FoldCase != 0 {
		return true
	}
	for _, sub := range re.Sub {
		if hasFoldedLiteral(sub) {
			return true
		}
	}
	return false
}

// asciiRuns splits s into its maximal runs of ASCII bytes.
func asciiRuns(s string) []string {
	var out []string
	start := -1
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] < utf8.RuneSelf {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, s[start:i])
			start = -1
		}
	}
	return out
}

// textScan matches the files git lists, one at a time while git streams.
type textScan struct {
	ctx     context.Context
	root    string
	re      *regexp.Regexp
	include func(string) bool
	// skipIndexed leaves out every Indexable regular file of at most
	// maxExtractSourceBytes, before any byte of it is read, as if Include
	// excluded it. A larger one is never extracted, so the text tier keeps
	// it, and one in failed has no symbols, so it is kept too.
	skipIndexed bool
	failed      failedPaths
	open        func(string) (*os.File, error)
	offset      int
	limit       int
	lim         textLimits
	// visit, when set, replaces scan for a file that passed every guard;
	// SearchUsage reads files through the same guards with it.
	visit func(rel string, f *os.File) error

	br   *bufio.Reader
	line []byte          // reused buffer for a line longer than br's buffer
	dirs map[string]bool // verified parent directories (true: real directory)

	listed    int // files git listed
	scanned   int64
	count     int
	rows      []Row
	skipped   int // unreadable, denied, changed, or unsafe
	oversize  int
	budgetHit bool
}

func (s *textScan) consume(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		rel, err := readRecord(br, 0)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", errTextScan, err)
		}
		s.listed++
		if err := s.file(rel); err != nil {
			return err
		}
	}
}

// file applies the scope and the guards to one listed path, then scans it.
// Only a cancellation or the scan budget stops the listing.
func (s *textScan) file(rel string) error {
	if err := s.ctx.Err(); err != nil {
		return context.Cause(s.ctx)
	}
	if !textLocalPath(rel) {
		s.skipped++
		return nil
	}
	if s.include != nil && !s.include(rel) {
		return nil
	}
	if !s.parentsReal(rel) {
		return nil // reached through a symlinked or vanished directory
	}
	abs := filepath.Join(s.root, filepath.FromSlash(rel))
	li, err := os.Lstat(abs)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.skipped++
		}
		return nil
	}
	if !li.Mode().IsRegular() {
		return nil
	}
	// The size test mirrors the index's own (lsTree, readChanged), which
	// never maps a larger file.
	if s.skipIndexed && li.Size() <= maxExtractSourceBytes && Indexable(rel) && !s.failed.has(rel) {
		return nil
	}
	if li.Size() > s.lim.fileBytes {
		s.oversize++
		return nil
	}
	if s.scanned+li.Size() > s.lim.scanBytes {
		s.budgetHit = true
		return wsgit.ErrStopStream
	}
	f, err := s.open(abs)
	if err != nil || f == nil {
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			s.skipped++
		}
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(li, fi) {
		s.skipped++ // replaced between the check and the open
		return nil
	}
	if s.visit != nil {
		return s.visit(rel, f)
	}
	return s.scan(rel, f)
}

// scan matches every line of f, stopping at the file bound. A line cut by
// the bound is never matched.
func (s *textScan) scan(rel string, f *os.File) error {
	lr := &io.LimitedReader{R: f, N: s.lim.fileBytes}
	defer func() { s.scanned += s.lim.fileBytes - lr.N }()
	s.br.Reset(lr)
	defer s.br.Reset(nil)
	head, _ := s.br.Peek(textBinarySniff)
	if bytes.IndexByte(head, 0) >= 0 {
		return nil // turned binary after git listed it
	}
	defer func() {
		if cap(s.line) > 1<<20 {
			s.line = nil
		}
	}()
	for lineNo := 1; ; lineNo++ {
		line, err := s.br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			s.line = append(s.line[:0], line...)
			for err == bufio.ErrBufferFull {
				line, err = s.br.ReadSlice('\n')
				s.line = append(s.line, line...)
			}
			line = s.line
		}
		if err != nil && err != io.EOF {
			s.skipped++
			return nil
		}
		if err == io.EOF {
			if lr.N == 0 && textMoreToRead(f) {
				s.oversize++ // grew past the bound; its cut tail is not matched
				return nil
			}
			if len(line) == 0 {
				return nil
			}
		}
		if s.re.Match(bytes.TrimRight(line, "\r\n")) {
			s.hit(rel, lineNo, bytes.TrimRight(line, "\r\n"))
		}
		if err == io.EOF {
			return nil
		}
		if lineNo%textCancelLines == 0 && s.ctx.Err() != nil {
			return context.Cause(s.ctx)
		}
	}
}

func (s *textScan) hit(rel string, lineNo int, text []byte) {
	idx := s.count
	s.count++
	if idx < s.offset || idx >= s.offset+s.limit {
		return
	}
	s.rows = append(s.rows, Row{Path: rel, Symbol: Symbol{
		Kind: kindText, Sig: clipTextLine(text), Start: lineNo, End: lineNo, Tier: tierText,
	}})
}

// clipTextLine copies text, cut on a rune boundary past maxTextSigBytes.
func clipTextLine(text []byte) string {
	if len(text) <= maxTextSigBytes {
		return string(text)
	}
	end := maxTextSigBytes
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return string(text[:end]) + "…"
}

func textMoreToRead(f *os.File) bool {
	var b [1]byte
	n, _ := f.Read(b[:])
	return n > 0
}

// textLocalPath accepts a clean, relative, slash-separated path that stays
// beneath the root and names nothing inside a .git directory (in any case,
// for case-insensitive filesystems).
func textLocalPath(rel string) bool {
	if rel == "" || strings.ContainsRune(rel, 0) || path.Clean(rel) != rel {
		return false
	}
	native := filepath.FromSlash(rel)
	if !filepath.IsLocal(native) || filepath.ToSlash(native) != rel {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.EqualFold(seg, ".git") {
			return false
		}
	}
	return true
}

// parentsReal reports whether every directory between the root and rel is
// a real directory, not a symlink, checking each at most once per search.
func (s *textScan) parentsReal(rel string) bool {
	var pending []string
	ok := true
	for d := path.Dir(rel); d != "."; d = path.Dir(d) {
		if v, seen := s.dirs[d]; seen {
			ok = v
			break
		}
		pending = append(pending, d)
	}
	if len(s.dirs)+len(pending) > maxTextDirCache {
		clear(s.dirs)
	}
	// Check from the top down, so a failed ancestor marks its descendants.
	for i := len(pending) - 1; i >= 0; i-- {
		if ok {
			fi, err := os.Lstat(filepath.Join(s.root, filepath.FromSlash(pending[i])))
			ok = err == nil && fi.IsDir()
		}
		s.dirs[pending[i]] = ok
	}
	return ok
}

// incomplete wraps ErrTextIncomplete with what the search skipped, or
// returns nil when every listed file in scope was fully matched.
func (s *textScan) incomplete() error {
	var parts []string
	if s.skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d files unreadable, denied, or changed during the search", s.skipped))
	}
	if s.oversize > 0 {
		parts = append(parts, fmt.Sprintf("%d files over %d MiB skipped", s.oversize, s.lim.fileBytes>>20))
	}
	if s.budgetHit {
		parts = append(parts, fmt.Sprintf("scan stopped at the %d MiB read budget", s.lim.scanBytes>>20))
	}
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("%w (%s); text counts are lower bounds", ErrTextIncomplete, strings.Join(parts, ", "))
}
