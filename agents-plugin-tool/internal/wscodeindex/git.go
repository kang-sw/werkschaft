package wscodeindex

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

const (
	// maxCatFileBatch caps objects requested from one git cat-file process,
	// so a cold index restarts git (and drops its buffers) periodically.
	maxCatFileBatch = 2048
	// maxPathspecBytes keeps one ls-tree pathspec list far below the
	// Windows command-line limit.
	maxPathspecBytes = 16 << 10
	// maxTreeEntries bounds the indexable files of one snapshot; the rest
	// use the text fallback and the snapshot reports partial.
	maxTreeEntries = 500_000
	// maxGitRecordBytes rejects a malformed or hostile record rather than
	// buffering it.
	maxGitRecordBytes = 64 << 10
)

// gitRedirectVars would point git at another repository, index, or object
// store than the worktree root names. They are dropped from every run.
var gitRedirectVars = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_COMMON_DIR": true, "GIT_NAMESPACE": true, "GIT_EXTERNAL_DIFF": true,
	"GIT_OPTIONAL_LOCKS": true, "GIT_NO_LAZY_FETCH": true, "GIT_LITERAL_PATHSPECS": true,
	"GIT_TERMINAL_PROMPT": true,
}

// gitSafeEnv adds these after filtering: no index refresh writes, no
// partial-clone fetches, no prompts, and literal pathspecs.
var gitSafeEnv = []string{
	"GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_LITERAL_PATHSPECS=1",
}

// gitGlobalArgs disable an external or builtin fsmonitor for every run.
// cat-file never applies textconv or filters without --textconv/--filters.
var gitGlobalArgs = []string{"-c", "core.fsmonitor=false"}

// codeGit runs read-only git plumbing for one worktree. It holds a copy of
// the filtered environment only for the duration of one refresh. spawn, when
// set, observes the subcommand of every git process about to start.
type codeGit struct {
	root   string
	runner wsgit.ExecRunner
	spawn  func(sub string)
}

// newCodeGit builds a runner over env (nil means this process's
// environment) with the redirect variables removed and gitSafeEnv added.
func newCodeGit(root string, env []string) *codeGit {
	if env == nil {
		env = os.Environ()
	}
	base := make([]string, 0, len(env)+len(gitSafeEnv))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if gitRedirectVars[strings.ToUpper(name)] {
			continue
		}
		base = append(base, kv)
	}
	base = append(base, gitSafeEnv...)
	return &codeGit{root: root, runner: wsgit.ExecRunner{Environ: func() []string { return base }}}
}

func (g *codeGit) args(args ...string) []string {
	return append(append([]string(nil), gitGlobalArgs...), args...)
}

func (g *codeGit) stream(ctx context.Context, stdin io.Reader, consume func(io.Reader) error, args ...string) error {
	if g.spawn != nil {
		g.spawn(gitSubcommand(args))
	}
	return g.runner.StreamGitStdin(ctx, g.root, stdin, consume, g.args(args...)...)
}

// gitSubcommand returns the first argument that is neither an option nor
// the value of a leading -c.
func gitSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-c":
			i++
		case !strings.HasPrefix(args[i], "-"):
			return args[i]
		}
	}
	return ""
}

// gitWorktreeInfo is what one rev-parse reports about a worktree. gitDir
// is the worktree's own git dir (it holds HEAD); commonDir holds the shared
// refs and equals gitDir outside linked worktrees.
type gitWorktreeInfo struct {
	objectFormat string // sha1 or sha256
	toplevel     string
	commonDir    string
	gitDir       string
	indexPath    string
	head         string // "" while HEAD is unborn
}

// worktreeInfo runs a single rev-parse. A warm snapshot hit runs it only
// when the cached metadata is due for revalidation or the in-process HEAD
// resolution fell back (see observeWorktree).
func (g *codeGit) worktreeInfo(ctx context.Context) (gitWorktreeInfo, error) {
	var out bytes.Buffer
	err := g.stream(ctx, nil, func(r io.Reader) error {
		_, err := io.Copy(&out, io.LimitReader(r, maxGitRecordBytes))
		return err
	}, "rev-parse", "--path-format=absolute", "--show-object-format", "--show-toplevel",
		"--git-common-dir", "--absolute-git-dir", "--git-path", "index", "--verify", "-q", "HEAD")
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	unborn := false
	if err != nil {
		// rev-parse prints the paths, then exits 1 for an unborn HEAD.
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(lines) != 5 || context.Cause(ctx) != nil {
			return gitWorktreeInfo{}, fmt.Errorf("wscodeindex: %s is not a git worktree: %w", g.root, err)
		}
		unborn = true
	} else if len(lines) != 6 {
		return gitWorktreeInfo{}, fmt.Errorf("wscodeindex: unexpected rev-parse output for %s", g.root)
	}
	info := gitWorktreeInfo{
		objectFormat: lines[0],
		toplevel:     filepath.Clean(filepath.FromSlash(lines[1])),
		commonDir:    filepath.Clean(filepath.FromSlash(lines[2])),
		gitDir:       filepath.Clean(filepath.FromSlash(lines[3])),
		indexPath:    filepath.Clean(filepath.FromSlash(lines[4])),
	}
	if !unborn {
		info.head = lines[5]
	}
	if info.objectFormat != "sha1" && info.objectFormat != "sha256" {
		return gitWorktreeInfo{}, fmt.Errorf("wscodeindex: unsupported object format %q", info.objectFormat)
	}
	if !validOID(info.head, info.objectFormat) && info.head != "" {
		return gitWorktreeInfo{}, fmt.Errorf("wscodeindex: unexpected HEAD %q", info.head)
	}
	return info, nil
}

func validOID(oid, format string) bool {
	want := 40
	if format == "sha256" {
		want = 64
	}
	if len(oid) != want {
		return false
	}
	for i := 0; i < len(oid); i++ {
		if c := oid[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// treeEntry is one indexable regular file of HEAD.
type treeEntry struct {
	oid, lang string
}

// lsTree streams HEAD's regular files, keeping those indexablePath accepts
// whose size is within the extraction bound. With paths it lists only those
// literal paths, in bounded chunks. It reports whether maxTreeEntries cut
// the listing short.
func (g *codeGit) lsTree(ctx context.Context, format string, paths []string, emit func(path string, e treeEntry)) (bool, error) {
	n, truncated := 0, false
	consume := func(r io.Reader) error {
		br := bufio.NewReaderSize(r, 64<<10)
		for {
			rec, err := readRecord(br, 0)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			meta, p, ok := strings.Cut(rec, "\t")
			f := strings.Fields(meta)
			if !ok || len(f) != 4 || !validOID(f[2], format) {
				return fmt.Errorf("wscodeindex: malformed ls-tree record %q", rec)
			}
			if f[1] != "blob" || (f[0] != "100644" && f[0] != "100755") {
				continue // links, gitlinks, and trees
			}
			size, err := strconv.ParseInt(f[3], 10, 64)
			if err != nil || size > maxExtractSourceBytes {
				continue
			}
			lang, ok := indexablePath(p)
			if !ok {
				continue
			}
			if n >= maxTreeEntries {
				truncated = true
				return wsgit.ErrStopStream
			}
			n++
			emit(p, treeEntry{oid: f[2], lang: lang})
		}
	}
	base := []string{"ls-tree", "-r", "-z", "-l", "--full-tree", "HEAD"}
	if paths == nil {
		return truncated, g.stream(ctx, nil, consume, base...)
	}
	for len(paths) > 0 && !truncated {
		args, size := append(append([]string(nil), base...), "--"), 0
		for len(paths) > 0 && (size == 0 || size+len(paths[0]) < maxPathspecBytes) {
			args = append(args, paths[0])
			size += len(paths[0]) + 1
			paths = paths[1:]
		}
		if err := g.stream(ctx, nil, consume, args...); err != nil {
			return false, err
		}
	}
	return truncated, nil
}

// readRecord reads one NUL-terminated record of at most maxGitRecordBytes.
func readRecord(br *bufio.Reader, delim byte) (string, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice(delim)
		buf = append(buf, chunk...)
		if len(buf) > maxGitRecordBytes {
			return "", errors.New("wscodeindex: git record exceeds the size bound")
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF && len(buf) > 0 {
			return "", io.ErrUnexpectedEOF
		}
		if err != nil {
			return "", err
		}
		return string(buf[:len(buf)-1]), nil
	}
}

// overlayAction says what a status entry means for the working file.
type overlayAction uint8

const (
	overlayRead  overlayAction = iota + 1 // content differs from HEAD; read the working file
	overlayUnmap                          // the working file is gone
)

// status runs status --porcelain=v1 -z -uall and returns the action of each
// listed indexable path; other paths are never mapped, so they are skipped.
// A rename source is gone; a path listed as both gone and present (a staged
// delete with a new untracked file) is read. untracked holds the indexable
// paths listed as "??": they are absent from git's index, so ignore rules
// apply to them and a path-targeted refresh never treats them as tracked.
func (g *codeGit) status(ctx context.Context) (out map[string]overlayAction, untracked map[string]bool, err error) {
	out, untracked = map[string]overlayAction{}, map[string]bool{}
	set := func(p string, a overlayAction) {
		if _, ok := indexablePath(p); ok && out[p] != overlayRead {
			out[p] = a
		}
	}
	err = g.stream(ctx, nil, func(r io.Reader) error {
		br := bufio.NewReaderSize(r, 64<<10)
		for {
			rec, err := readRecord(br, 0)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if len(rec) < 4 || rec[2] != ' ' {
				return fmt.Errorf("wscodeindex: malformed status record %q", rec)
			}
			x, y, p := rec[0], rec[1], rec[3:]
			if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
				from, err := readRecord(br, 0)
				if err != nil {
					return fmt.Errorf("wscodeindex: status rename source: %w", err)
				}
				if x == 'R' || y == 'R' {
					set(from, overlayUnmap)
				}
			}
			switch {
			case x == '!':
			case y == 'D' || (x == 'D' && y == ' '):
				set(p, overlayUnmap)
			default:
				set(p, overlayRead)
				if _, ok := out[p]; ok && x == '?' {
					untracked[p] = true
				}
			}
			if len(out) > maxTreeEntries {
				return errors.New("wscodeindex: git status lists too many paths")
			}
		}
	}, "status", "--porcelain=v1", "-z", "-uall", "--ignore-submodules=all")
	if err != nil {
		return nil, nil, err
	}
	return out, untracked, nil
}

// catFile streams the contents of oids through one git cat-file --batch per
// maxCatFileBatch objects. emit receives a fresh slice per blob, or nil when
// the object is missing or larger than the extraction bound. No object is
// fetched: GIT_NO_LAZY_FETCH keeps partial clones local.
func (g *codeGit) catFile(ctx context.Context, oids []string, emit func(oid string, data []byte) error) error {
	for len(oids) > 0 {
		batch := oids[:min(len(oids), maxCatFileBatch)]
		oids = oids[len(batch):]
		var stdin bytes.Buffer
		for _, oid := range batch {
			stdin.WriteString(oid + "\n")
		}
		err := g.stream(ctx, &stdin, func(r io.Reader) error {
			br := bufio.NewReaderSize(r, 64<<10)
			for _, want := range batch {
				header, err := readRecord(br, '\n')
				if err != nil {
					return fmt.Errorf("wscodeindex: cat-file header: %w", err)
				}
				f := strings.Fields(header)
				if len(f) == 2 && f[0] == want && f[1] == "missing" {
					if err := emit(want, nil); err != nil {
						return err
					}
					continue
				}
				if len(f) != 3 || f[0] != want {
					return fmt.Errorf("wscodeindex: unexpected cat-file header %q", header)
				}
				size, err := strconv.ParseInt(f[2], 10, 64)
				if err != nil || size < 0 {
					return fmt.Errorf("wscodeindex: unexpected cat-file header %q", header)
				}
				var data []byte
				if f[1] == "blob" && size <= maxExtractSourceBytes {
					data = make([]byte, size)
					_, err = io.ReadFull(br, data)
				} else {
					_, err = br.Discard(int(size))
				}
				if err == nil {
					_, err = br.Discard(1)
				}
				if err != nil {
					return fmt.Errorf("wscodeindex: cat-file body: %w", err)
				}
				if err := emit(want, data); err != nil {
					return err
				}
			}
			return nil
		}, "cat-file", "--batch")
		if err != nil {
			return err
		}
	}
	return nil
}

// liveWorktrees lists the clone's worktree roots containing root, as
// cleaned native paths in git's own spelling (the paths recorded when each
// worktree was added). Bare and prunable entries are omitted. The process
// environment is used, filtered like every other run.
func liveWorktrees(ctx context.Context, root string) ([]string, error) {
	return liveWorktreesWith(ctx, root, nil)
}

// liveWorktreesWith is liveWorktrees reporting its git start to spawn.
func liveWorktreesWith(ctx context.Context, root string, spawn func(string)) ([]string, error) {
	g := newCodeGit(root, nil)
	g.spawn = spawn
	var roots []string
	err := g.stream(ctx, nil, func(r io.Reader) error {
		roots = parseWorktreeList(r, roots)
		return nil
	}, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return roots, nil
}

// parseWorktreeList reads NUL-separated attribute lines; an empty line ends
// one worktree.
func parseWorktreeList(r io.Reader, roots []string) []string {
	br := bufio.NewReaderSize(r, 16<<10)
	cur, skip := "", false
	flush := func() {
		if cur != "" && !skip {
			roots = append(roots, filepath.Clean(filepath.FromSlash(cur)))
		}
		cur, skip = "", false
	}
	for {
		rec, err := readRecord(br, 0)
		if err != nil {
			flush()
			return roots
		}
		switch {
		case rec == "":
			flush()
		case strings.HasPrefix(rec, "worktree "):
			flush()
			cur = strings.TrimPrefix(rec, "worktree ")
		case rec == "bare" || rec == "prunable" || strings.HasPrefix(rec, "prunable "):
			skip = true
		}
	}
}

// vendorDirs are path segments whose files are third-party copies.
var vendorDirs = map[string]bool{
	"vendor": true, "node_modules": true, "bower_components": true, "third_party": true, ".yarn": true,
}

// Indexable reports whether the index extracts definitions for the
// root-relative slash path rel: its language has a definition extractor and
// it is not a minified, bundled or vendored file. A caller gating the text
// tier treats every other path as one the index does not serve.
func Indexable(rel string) bool {
	_, ok := indexablePath(rel)
	return ok
}

// indexablePath returns the grammar for a '/'-separated worktree path, or
// false for paths without a definition grammar, vendored copies, and
// minified bundles. It never touches the file.
func indexablePath(p string) (string, bool) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", false
	}
	base := path.Base(p)
	if strings.Contains(base, ".min.") || strings.HasSuffix(base, "-min.js") || strings.HasSuffix(base, ".bundle.js") {
		return "", false
	}
	for rest := p; ; {
		seg, tail, more := strings.Cut(rest, "/")
		if !more {
			break
		}
		if vendorDirs[seg] {
			return "", false
		}
		rest = tail
	}
	lang := grammarName(p)
	if lang == "" || extractSkipGrammars[lang] {
		return "", false
	}
	return lang, true
}
