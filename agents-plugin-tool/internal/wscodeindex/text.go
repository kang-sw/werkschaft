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
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/regexcache"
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
	// textCancelLines is how often SearchUsage's line scan of one file
	// rechecks cancellation.
	textCancelLines = 4096
	// textCancelBytes is how many bytes of one file SearchText reads between
	// two checks for cancellation and its time limit.
	textCancelBytes = 64 << 10
)

// TextTimeLimit is the longest one SearchText runs, git's listing included,
// before it stops and answers with what it has.
const TextTimeLimit = 3 * time.Second

// textLimits are the scan bounds of one text search. Tests shrink them.
type textLimits struct {
	fileBytes int64 // a file larger than this is skipped
	scanBytes int64 // bytes read across all files before the scan stops
	// wall bounds a SearchText from before git starts; zero sets no bound.
	// SearchUsage shares the byte bounds only and ignores it.
	wall time.Duration
	// after runs expire once d has passed, unless stop is called first; nil
	// is time.AfterFunc. Tests set it to expire a search at a chosen point.
	after func(d time.Duration, expire func()) (stop func() bool)
}

var defaultTextLimits = textLimits{fileBytes: 8 << 20, scanBytes: 256 << 20, wall: TextTimeLimit}

// ErrTextIncomplete marks a text search whose rows and count are lower
// bounds: some candidate files were skipped (unreadable, denied by the file
// guard, changed during the search, or over the size bound) or the scan
// stopped at its byte budget or time limit. SearchText returns it wrapped,
// together with the rows and count it did collect.
var ErrTextIncomplete = errors.New("wscodeindex: text search incomplete")

// ErrTextTimeLimit marks an incomplete text search that stopped at
// TextTimeLimit: files git had yet to list or SearchText had yet to read may
// hold more matches. An error wrapping it also wraps ErrTextIncomplete. The
// caller's own cancellation or deadline never does.
var ErrTextTimeLimit = errors.New("scan stopped at its time limit")

// SearchText is the Tier 3 raw-text fallback over the worktree at
// opts.Root: tracked and untracked text files that git grep --untracked
// lists (standard excludes apply when respectIgnore is set), with every
// line matched in Go by q's RE2 pattern (q.Literal and q.CaseInsensitive
// honored exactly as in raw fs.grep). Git only prefilters candidate files
// with fixed strings of which every match must contain one; it never decides
// a match.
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
// pathspec. Files with an extension in textBinaryExts are never listed, even
// if they hold text, unless q.Scope is itself such a file; q.OnBinaryExclusion
// reports that. q.SkipIndexed leaves out every Indexable regular file the
// index would read (at most maxExtractSourceBytes), uncounted and unread,
// except the failed or truncated files Result.TextQuery put in q. Those are
// read only when git lists them, through the same Include and guards as any
// other. Lines that Result.TextQuery left out of q, because a classified row
// already shows them, are neither counted nor returned. With q.ExactName and
// q.SkipIndexed, an exact-name pattern matches as a word-bounded name in
// Indexable files; every other file still matches it against the whole line.
//
// An error wrapping ErrTextIncomplete comes with the rows and count
// collected so far, which are then lower bounds; it also wraps
// ErrTextTimeLimit when the search stopped at TextTimeLimit. Any other error
// returns no rows, and ctx ending is always such an error, even after the
// time limit. Either way git has exited before SearchText returns. The limit
// is checked between files and reads, so one opts.OpenDirty call or one line's
// match can overrun it.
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
	// The prefilter stays tp's: its literals are the names themselves.
	var names *regexp.Regexp
	if q.ExactName && q.SkipIndexed {
		names = usageNamePattern(q)
	}
	s := &textScan{
		names: names,
		root:  filepath.Clean(opts.Root), re: tp.re, include: q.Include, open: opts.OpenDirty,
		skipIndexed: q.SkipIndexed, failed: q.failed, excluded: q.textExcluded,
		offset: q.Offset, limit: min(max(q.Limit, 0), maxTextLimit), lim: lim,
		br: bufio.NewReaderSize(nil, 64<<10), dirs: map[string]bool{},
	}
	if s.open == nil {
		s.open = os.Open
	}
	runCtx, stop := lim.start(ctx)
	defer stop()
	s.ctx = runCtx
	err = runTextGrep(runCtx, s.root, opts.Env, tp, respectIgnore, q, s.consume, func() bool { return s.listed > 0 })
	if ctx.Err() != nil {
		return nil, 0, fmt.Errorf("wscodeindex: text search: %w", context.Cause(ctx))
	}
	if s.timeHit = errors.Is(err, ErrTextTimeLimit); err != nil && !s.timeHit {
		return nil, 0, err
	}
	return s.rows, s.count, s.incomplete()
}

// start returns a child of ctx that ends with the cause ErrTextTimeLimit
// once l.wall has passed. stop releases it.
func (l textLimits) start(ctx context.Context) (_ context.Context, stop func()) {
	runCtx, cancel := context.WithCancelCause(ctx)
	if l.wall <= 0 {
		return runCtx, func() { cancel(nil) }
	}
	after := l.after
	if after == nil {
		after = func(d time.Duration, expire func()) func() bool { return time.AfterFunc(d, expire).Stop }
	}
	stopTimer := after(l.wall, func() { cancel(ErrTextTimeLimit) })
	return runCtx, func() {
		stopTimer()
		cancel(nil)
	}
}

// runTextGrep streams git grep's NUL-separated listing of the text files
// holding tp's prefilter to consume, and maps its failures: a cancellation
// (wrapping the context's cause), a malformed listing (errTextScan), or a
// failed git run (textGitError). listed reports whether consume saw a file,
// since git grep exits 1 when it lists none. A consume error of
// wsgit.ErrStopStream stops the listing without an error. A non-empty q.Scope
// (already validated) narrows the listing to that file or directory, and
// q.OnBinaryExclusion runs just before a git that excludes binaries starts.
func runTextGrep(ctx context.Context, root string, env []string, tp textPattern, respectIgnore bool, q Query,
	consume func(io.Reader) error, listed func() bool) error {
	g := newTextGrepGit(root, env)
	if q.OnBinaryExclusion != nil && ctx.Err() == nil && excludesTextBinaries(q) {
		q.OnBinaryExclusion()
	}
	err := g.stream(ctx, nil, consume, textGrepArgs(tp, respectIgnore, q)...)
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

// textBinaryExts are the lowercase extensions git grep leaves out of its
// listing. Its -I must open a file to see that it is binary, which is slow for
// large files and for scanned ones, so these are dropped by name. Extensions
// that also name text formats (.obj, .ts, .svg, .xml, .json) stay out of it.
var textBinaryExts = []string{
	// Native binaries, debug data, and objects.
	".dll", ".exe", ".lib", ".pdb", ".so", ".dylib", ".a", ".o", ".bin", ".wasm",
	// Model weights.
	".onnx", ".pt", ".pth", ".safetensors", ".gguf",
	// Archives.
	".zip", ".tar", ".gz", ".7z", ".rar",
	// Media, documents, and fonts.
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".bmp", ".pdf", ".mp3", ".mp4", ".wav",
	".ttf", ".otf", ".woff", ".woff2",
}

// excludesTextBinaries reports whether q's listing leaves out textBinaryExts:
// always, unless q names one file with such an extension.
func excludesTextBinaries(q Query) bool {
	return q.Scope == "" || !q.ScopeFile || !slices.Contains(textBinaryExts, strings.ToLower(path.Ext(q.Scope)))
}

// gitPathspecVars change how git reads every pathspec of a run.
var gitPathspecVars = map[string]bool{
	"GIT_LITERAL_PATHSPECS": true, "GIT_GLOB_PATHSPECS": true,
	"GIT_NOGLOB_PATHSPECS": true, "GIT_ICASE_PATHSPECS": true,
}

// newTextGrepGit is newCodeGit with git's default pathspec parsing, so that
// textGrepArgs can give each pathspec its own magic. Other code-index runs
// keep literal pathspecs.
func newTextGrepGit(root string, env []string) *codeGit {
	g := newCodeGit(root, env)
	base := slices.DeleteFunc(g.runner.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return gitPathspecVars[strings.ToUpper(name)]
	})
	g.runner.Environ = func() []string { return base }
	return g
}

// textGrepArgs returns runTextGrep's git argv after the global options.
func textGrepArgs(tp textPattern, respectIgnore bool, q Query) []string {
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
	// -e keeps a literal that starts with '-' an operand, several -e list a
	// file holding any of them, and -- ends options; -z output needs no
	// unquoting.
	for _, lit := range tp.prefilter {
		args = append(args, "-e", lit)
	}
	if len(tp.prefilter) == 0 {
		args = append(args, "-e", "")
	}
	args = append(args, "--")
	if q.Scope != "" {
		// newTextGrepGit enables pathspec magic, and :(literal) turns it off
		// again for the scope: * ? [ and a leading ':' are plain runes. It is
		// relative to the working directory, which is Root, the worktree's
		// top level. git matches a pathspec as the whole path or a leading
		// directory, so one spelling serves a file and a directory, and dir
		// never matches dir2.
		args = append(args, ":(literal)"+q.Scope)
	}
	if excludesTextBinaries(q) {
		// With no scope, git reads exclusions alone as everything else.
		// * also crosses '/', so each rule covers every depth, and it must
		// reach the end of the path, so a directory named x.bin stays in.
		for _, ext := range textBinaryExts {
			args = append(args, ":(exclude,icase)*"+ext)
		}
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
// strings git prefilters files with (a file holding any of them is listed;
// none lists every text file), and whether that prefilter needs git's ASCII
// case folding.
type textPattern struct {
	re         *regexp.Regexp
	prefilter  []string
	fold       bool
	impossible bool // every alternative spans lines, so no line can match
}

// compileText builds the matcher exactly as raw fs.grep and the symbol
// query do, then derives the prefilter from the pattern's required branches
// (requiredBranches: no NUL, no U+FFFD, and folded runes only with all-ASCII
// fold orbits), one run per branch. A folded pattern keeps only all-ASCII
// runs, which git -F -i folds byte for byte as RE2 does; otherwise git -F
// compares the literals' UTF-8 bytes exactly. Either way every file holding an
// RE2 match holds one of them, so git can only over-list.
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
	re, err := regexcache.Compile(expr)
	if err != nil {
		return textPattern{}, fmt.Errorf("wscodeindex: pattern: %w", err)
	}
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return textPattern{}, fmt.Errorf("wscodeindex: pattern: %w", err)
	}
	tp := textPattern{re: re, fold: hasFoldedLiteral(tree)}
	tp.prefilter, tp.impossible = gitPrefilter(requiredBranches(tree), tp.fold)
	if len(tp.prefilter) == 0 {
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

// BinaryHead reports whether the file open returns for abs is binary, as
// SearchText judges it: a NUL byte within its first textBinarySniff bytes. It
// opens the file once, and an error from the open or the read is no verdict.
func BinaryHead(open func(string) (*os.File, error), abs string) (bool, error) {
	f, err := open(abs)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, textBinarySniff))
	if err != nil {
		return false, err
	}
	return bytes.IndexByte(head, 0) >= 0, nil
}

// textScan matches the files git lists, one at a time while git streams.
type textScan struct {
	ctx  context.Context
	root string
	re   *regexp.Regexp
	// names, when non-nil, replaces re for Indexable files.
	names   *regexp.Regexp
	include func(string) bool
	// skipIndexed leaves out every Indexable regular file of at most
	// maxExtractSourceBytes, before any byte of it is read, as if Include
	// excluded it. A larger one is never extracted, so the text tier keeps
	// it, and the index lacks some or all symbols of one in failed (it failed
	// to parse or its extraction was truncated), so that is kept too.
	skipIndexed bool
	failed      failedPaths
	excluded    map[rowLine]struct{} // lines hit leaves out; read-only
	open        func(string) (*os.File, error)
	offset      int
	limit       int
	lim         textLimits
	// visit, when set, replaces scan for a file that passed every guard;
	// SearchUsage reads files through the same guards with it.
	visit func(rel string, f *os.File) error
	// unread, when set, picks by path and size the files to count in
	// unreadCount instead of reading. They pass the same guards, opening
	// included, but no byte of them is read or held to lim.
	unread func(rel string, size int64) bool

	br   *bufio.Reader
	line []byte          // reused buffer for a line longer than br's buffer
	dirs map[string]bool // verified parent directories (true: real directory)

	listed      int // files git listed
	scanned     int64
	count       int
	rows        []Row
	skipped     int // unreadable, denied, changed, or unsafe
	oversize    int
	unreadCount int
	budgetHit   bool
	timeHit     bool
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
// Only the end of s.ctx or the scan budget stops the listing.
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
	if s.unread == nil || !s.unread(rel, li.Size()) {
		if ok, err := s.fits(li.Size()); !ok {
			return err
		}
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
	if s.unread != nil {
		// The file can have grown or shrunk since the Lstat, so the size of
		// the opened one decides.
		if s.unread(rel, fi.Size()) {
			s.unreadCount++
			return nil
		}
		if ok, err := s.fits(fi.Size()); !ok {
			return err
		}
	}
	if s.visit != nil {
		return s.visit(rel, f)
	}
	return s.scan(rel, f)
}

// fits holds a file of size bytes to the file bound, which skips it, and to
// the scan budget, which stops the listing with the error it returns.
func (s *textScan) fits(size int64) (bool, error) {
	if size > s.lim.fileBytes {
		s.oversize++
		return false, nil
	}
	if s.scanned+size > s.lim.scanBytes {
		s.budgetHit = true
		return false, wsgit.ErrStopStream
	}
	return true, nil
}

// scan matches every line of f, stopping at the file bound or, keeping the
// lines already matched, once s.ctx ends. A line cut by the bound is never
// matched.
func (s *textScan) scan(rel string, f *os.File) error {
	if s.ctx.Err() != nil {
		return context.Cause(s.ctx) // ended while the file was opened
	}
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
	re := s.re
	if s.names != nil && Indexable(rel) {
		re = s.names
	}
	unchecked := 0 // bytes read since s.ctx was last checked
	for lineNo := 1; ; lineNo++ {
		line, err := s.br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			s.line = append(s.line[:0], line...)
			for err == bufio.ErrBufferFull {
				if s.ctx.Err() != nil {
					return context.Cause(s.ctx)
				}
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
		if unchecked += len(line); unchecked >= textCancelBytes {
			unchecked = 0
			if s.ctx.Err() != nil {
				return context.Cause(s.ctx)
			}
		}
		if re.Match(bytes.TrimRight(line, "\r\n")) {
			s.hit(rel, lineNo, bytes.TrimRight(line, "\r\n"))
		}
		if err == io.EOF {
			return nil
		}
	}
}

func (s *textScan) hit(rel string, lineNo int, text []byte) {
	if _, ok := s.excluded[rowLine{rel, lineNo}]; ok {
		return
	}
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
	if s.timeHit {
		parts = append([]string{fmt.Sprintf("after %s", s.lim.wall)}, parts...)
		return fmt.Errorf("%w: %w (%s); text counts are lower bounds", ErrTextIncomplete, ErrTextTimeLimit, strings.Join(parts, ", "))
	}
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("%w (%s); text counts are lower bounds", ErrTextIncomplete, strings.Join(parts, ", "))
}
