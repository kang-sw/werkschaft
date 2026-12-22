// Package wsfs implements the daemon's filesystem mutation and recovery rules.
package wsfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Authority is a worker's permission level, in the daemon's spelling.
type Authority string

const (
	AuthorityReadOnly     Authority = "read-only"
	AuthorityWorkdirWrite Authority = "workdir-write"
	AuthorityFull         Authority = "full"
)

// Valid reports whether a is one of the three levels.
func (a Authority) Valid() bool {
	switch a {
	case AuthorityReadOnly, AuthorityWorkdirWrite, AuthorityFull:
		return true
	}
	return false
}

// Files serves the file tools for one session.
type Files struct {
	// Root is the session's worktree root, the confinement of workdir-write.
	Root string
	// Cwd is the directory a relative path resolves against.
	Cwd       string
	Authority Authority
	// ExtraWriteRoots are canonical directories outside Root that a parent
	// granted this session write access to; workdir-write accepts a target
	// whose resolved path lies inside any of them, compared as stored.
	ExtraWriteRoots []string
	// ScratchWriteRoot is the session scratchpad write boundary the daemon
	// chose for this call from its admitted authority
	// (ScratchBinding.WriteRoot); "" is none. It is built lexically under
	// ScratchBase and compared as stored, never re-resolved. A read-only
	// session may write strictly inside it and nowhere else; workdir-write
	// accepts it beside Root and ExtraWriteRoots. Any existing component of
	// it below ScratchBase that is a link or other reparse point refuses the
	// write.
	ScratchWriteRoot string
	// ScratchBase is the canonical cache root ScratchWriteRoot was built
	// under; a ScratchWriteRoot not inside it is ignored.
	ScratchBase string
	// ApprovedOutsideTarget is the one canonical target the operator approved
	// for this call outside every write root (FileWriteSession.ApproveOutside);
	// "" is none. It admits only a workdir-write call whose target resolves
	// to exactly this path: never a sibling, parent or child, and never past
	// the Git metadata, Protection or link guards, which run first. It is
	// call-scoped and never stored as a write root.
	ApprovedOutsideTarget string
	// Written, when set, receives each committed mutation's canonical target
	// and net byte delta (new size minus prior size, prior absent as zero).
	Written func(target string, delta int64)
	// Protection gives the caller a fresh path and handle policy for each
	// inspection and again immediately before mutation.
	Protection func() FileProtection
	// RecordMutation persists the admitted target and content states before
	// the file is touched.
	RecordMutation         func(context.Context, FileIntent) error
	beforeReplacementWrite func(*os.File)
}

// FileProtection checks the selected path and the actual handles used for it.
type FileProtection interface {
	CheckPath(string) error
	CheckOpened(*os.File, os.FileInfo) error
}

// ResolvePath normalizes a path relative to the caller's working directory.
func (f *Files) ResolvePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("path is required")
	}
	if !filepath.IsAbs(path) {
		base := f.Cwd
		if base == "" {
			base = f.Root
		}
		path = filepath.Join(base, path)
	}
	return filepath.Clean(path), nil
}

// realPath resolves symbolic links of the deepest existing ancestor of p and
// appends the rest, so a path that does not exist yet is judged where it
// would land. Link targets are never cleaned lexically here: EvalSymlinks
// resolves them as the operating system does, so a relative link through a
// directory link followed by ".." is judged where it really lands. A symbolic
// link whose target is missing (dangling, or a loop) is refused: a write
// through it would create the target where the link points, and judging that
// place would mean re-implementing the resolver.
func realPath(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	var rest []string
	cur := p
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				real = filepath.Join(real, rest[i])
			}
			return real, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		// EvalSymlinks reports a link with a missing target as a missing
		// path; the link itself is there.
		if info, lerr := os.Lstat(cur); lerr == nil && info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a symbolic link whose target does not exist; it is not followed for a write", cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		rest = append(rest, filepath.Base(cur))
		cur = parent
	}
}

// WriteTargetClass is where a write's resolved target stands against the
// call's authority and write roots (Files.ClassifyWrite).
type WriteTargetClass int

const (
	// WriteTargetDenied: refused whatever the operator answers: no write
	// authority, a read-only call outside its scratch folder, Git metadata, a
	// Protection-refused path, a path that does not resolve (a dangling or
	// looping link among them), or a workdir-write call with no root.
	WriteTargetDenied WriteTargetClass = iota
	// WriteTargetInBoundary: the target lies where the call may write: any
	// target under full authority, the scratch folder, the worktree root, or
	// a granted write root.
	WriteTargetInBoundary
	// WriteTargetOutside: a workdir-write call whose target passed every hard
	// guard but lies outside every write root. Only a one-shot operator
	// approval of exactly that target (Files.ApprovedOutsideTarget) admits it.
	WriteTargetOutside
)

// ClassifyWrite resolves path for a write and places it against f's
// authority and write roots with the guard order every write uses: Git
// metadata (lexical), Protection, link resolution, Git metadata (canonical),
// Protection (canonical), then the root comparison. It ignores
// ApprovedOutsideTarget. The canonical target is returned for
// WriteTargetInBoundary and WriteTargetOutside; err is nil for
// WriteTargetInBoundary, and otherwise the refusal a write without an
// approval returns. It takes a fresh Protection policy, as each write does.
func (f *Files) ClassifyWrite(path string) (string, WriteTargetClass, error) {
	var protection FileProtection
	if f.Protection != nil {
		protection = f.Protection()
	}
	return f.classifyWrite(path, protection)
}

// LexicallyInBoundary reports, without touching the filesystem, whether path
// as written (ResolvePath) lies under Root, a granted write root, or the
// scratch write root. A caller may skip ClassifyWrite for such a path: the
// mutation's own check still resolves it, so a path that leaves those roots
// only through a link stays refused there and is never offered for approval.
func (f *Files) LexicallyInBoundary(path string) bool {
	p, err := f.ResolvePath(path)
	if err != nil || !filepath.IsAbs(p) {
		return false
	}
	if filepath.IsAbs(f.Root) && within(filepath.Clean(f.Root), p) {
		return true
	}
	for _, root := range f.ExtraWriteRoots {
		if filepath.IsAbs(root) && within(filepath.Clean(root), p) {
			return true
		}
	}
	scratch := filepath.Clean(f.ScratchWriteRoot)
	return filepath.IsAbs(f.ScratchWriteRoot) && filepath.IsAbs(f.ScratchBase) &&
		strictlyWithin(filepath.Clean(f.ScratchBase), scratch) && strictlyWithin(scratch, p)
}

// writable resolves path for a write and enforces the authority. It shares
// classifyWrite with ClassifyWrite, so a pre-approval check and the
// mutation-time check cannot drift apart.
func (f *Files) writable(path string, protection FileProtection) (string, error) {
	target, class, err := f.classifyWrite(path, protection)
	switch class {
	case WriteTargetInBoundary:
		return target, nil
	case WriteTargetOutside:
		// The operator approved this one canonical target for this one call;
		// any other resolution, a sibling or a swapped parent included, stays
		// outside.
		if f.Authority == AuthorityWorkdirWrite && f.ApprovedOutsideTarget != "" && target == f.ApprovedOutsideTarget {
			return target, nil
		}
	}
	return "", err
}

func (f *Files) classifyWrite(path string, protection FileProtection) (string, WriteTargetClass, error) {
	scratch := ""
	if filepath.IsAbs(f.ScratchWriteRoot) && filepath.IsAbs(f.ScratchBase) && strictlyWithin(filepath.Clean(f.ScratchBase), filepath.Clean(f.ScratchWriteRoot)) {
		scratch = filepath.Clean(f.ScratchWriteRoot)
	}
	denied := func(err error) (string, WriteTargetClass, error) { return "", WriteTargetDenied, err }
	switch f.Authority {
	case AuthorityReadOnly:
		if scratch == "" {
			return denied(errors.New("this session is read-only: it may not edit or write files"))
		}
	case AuthorityWorkdirWrite, AuthorityFull:
	default:
		return denied(fmt.Errorf("this session has no write authority (%q)", string(f.Authority)))
	}
	p, err := f.ResolvePath(path)
	if err != nil {
		return denied(err)
	}
	if err := checkGitMetadata(p); err != nil {
		return denied(err)
	}
	if protection != nil {
		if err := protection.CheckPath(p); err != nil {
			return denied(err)
		}
	}
	realTarget, err := realPath(p)
	if err != nil {
		return denied(fmt.Errorf("resolve %s: %v", path, err))
	}
	if err := checkGitMetadata(realTarget); err != nil {
		return denied(err)
	}
	if protection != nil && realTarget != p {
		if err := protection.CheckPath(realTarget); err != nil {
			return denied(err)
		}
	}
	if f.Authority == AuthorityFull {
		return realTarget, WriteTargetInBoundary, nil
	}
	if scratch != "" && strictlyWithin(scratch, realTarget) && checkScratchBoundary(f.ScratchBase, scratch) == nil {
		return realTarget, WriteTargetInBoundary, nil
	}
	if f.Authority == AuthorityReadOnly {
		return denied(fmt.Errorf("this session is read-only: it may write only inside its own scratch folder %s", scratch))
	}
	root := f.Root
	if root == "" {
		return denied(errors.New("workdir-write needs the session's worktree root, and none is set"))
	}
	realRoot, err := realPath(root)
	if err != nil {
		return denied(fmt.Errorf("resolve the worktree root: %v", err))
	}
	if within(realRoot, realTarget) {
		return realTarget, WriteTargetInBoundary, nil
	}
	// Extra roots are the canonical boundaries stored at grant time; they are
	// compared as stored, never re-resolved, so replacing a granted directory
	// with a link cannot move the boundary.
	for _, root := range f.ExtraWriteRoots {
		if filepath.IsAbs(root) && within(filepath.Clean(root), realTarget) {
			return realTarget, WriteTargetInBoundary, nil
		}
	}
	outside := fmt.Errorf("%s is outside the session's worktree; workdir-write may write inside it only", path)
	switch {
	case scratch != "" && len(f.ExtraWriteRoots) > 0:
		outside = fmt.Errorf("%s is outside the session worktree, granted write roots, and scratch folder %s", path, scratch)
	case scratch != "":
		outside = fmt.Errorf("%s is outside the session's worktree and scratch folder %s; workdir-write may write inside them only", path, scratch)
	case len(f.ExtraWriteRoots) > 0:
		outside = fmt.Errorf("%s is outside the session worktree and granted write roots", path)
	}
	return realTarget, WriteTargetOutside, f.withSplitCwdDiagnostic(outside, realRoot)
}

// withSplitCwdDiagnostic appends the dual-base recovery guidance to an
// outside-worktree refusal when the session cwd differs from its root, so a
// caller can tell the two bases apart in one turn. Relative paths under a
// split session are refused before this diagnostic is reached; this suffix
// serves absolute targets that passed the gate. Same-root sessions keep the
// single-root error unchanged.
func (f *Files) withSplitCwdDiagnostic(err error, realRoot string) error {
	cwd := strings.TrimSpace(f.Cwd)
	if cwd == "" || !filepath.IsAbs(cwd) || f.Root == "" {
		return err
	}
	display := filepath.Clean(cwd)
	if display == filepath.Clean(f.Root) {
		return err
	}
	if real, rerr := realPath(display); rerr == nil && (real == realRoot || (runtime.GOOS == "windows" && strings.EqualFold(real, realRoot))) {
		return err
	}
	return fmt.Errorf("%w; session root: %s; cwd: %s: in a split session relative fs.write/fs.edit paths are refused before this check; retry with an explicit absolute path. Workdir-write is confined to the session root; if %s is a Git checkout root, respawn with worktree: %s (without cwd) so the session root and cwd coincide; otherwise ask the spawning session for a write ws/agent.grant for the target", err, filepath.Clean(f.Root), display, display, display)
}

// within reports whether target is root or lies under it.
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

// IsBinary reports whether the first 8 KiB contain a NUL byte.
func IsBinary(b []byte) bool {
	head := b
	if len(head) > 8192 {
		head = head[:8192]
	}
	return bytes.IndexByte(head, 0) >= 0
}

func checkGitMetadata(path string) error {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.EqualFold(part, ".git") {
			return fmt.Errorf("%s is inside Git metadata (.git); fs.write/fs.edit never modify it", path)
		}
	}
	return nil
}

func checkExpectedHash(expected *string, data []byte, exists bool) error {
	if expected == nil {
		return nil
	}
	actual := fmt.Sprintf("%x", sha256.Sum256(data))
	if !exists {
		return fmt.Errorf("conflict: expected sha256 %s, actual missing target", *expected)
	}
	if !strings.EqualFold(*expected, actual) {
		return fmt.Errorf("conflict: expected sha256 %s, actual %s", *expected, actual)
	}
	return nil
}

// Edit applies unique, non-overlapping replacements to one text file.
func (f *Files) Edit(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Path     string  `json:"path"`
		Expected *string `json:"expected_sha256"`
		Format   string  `json:"format"`
		Edits    []struct {
			Old        string  `json:"oldText"`
			ReplaceAll bool    `json:"replace_all"`
			New        *string `json:"newText"`
		} `json:"edits"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("edit arguments: %v", err)
	}
	if a.Format != "" && a.Format != "text" && a.Format != "json" {
		return "", errors.New("format must be text or json")
	}
	if len(a.Edits) == 0 {
		return "", errors.New("edits is empty")
	}
	target, protection, err := f.pinForWrite(a.Path)
	if err != nil {
		return "", err
	}
	defer target.close()
	display := displayPath(a.Path)
	prior, data, err := target.inspect(true, protection)
	if err != nil {
		return "", err
	}
	if err := checkExpectedHash(a.Expected, data, prior.info != nil); err != nil {
		return "", err
	}
	if prior.info == nil {
		return "", &os.PathError{Op: "read", Path: target.path, Err: fs.ErrNotExist}
	}
	if IsBinary(data) {
		return "", fmt.Errorf("%s is a binary file", display)
	}
	orig := string(data)
	text, crlfOffsets := editMatchText(orig)
	type span struct{ start, end, edit int }
	var spans []span
	for i, e := range a.Edits {
		if e.New == nil {
			return "", fmt.Errorf("edit %d/%d (1-based): newText is required", i+1, len(a.Edits))
		}
		old := e.Old
		if len(crlfOffsets) != 0 {
			old = strings.ReplaceAll(old, "\r\n", "\n")
		}
		if old == "" {
			return "", fmt.Errorf("edit %d/%d (1-based): oldText is empty", i+1, len(a.Edits))
		}
		at := strings.Index(text, old)
		if at < 0 {
			return "", fmt.Errorf("edit %d/%d (1-based): oldText %s was not found in %s; it must match the file exactly, whitespace included", i+1, len(a.Edits), previewEditText(e.Old, 80), display)
		}
		if n := countMatches(text[at:], old); !e.ReplaceAll && n > 1 {
			return "", fmt.Errorf("edit %d/%d (1-based): oldText matches %d places in %s; add surrounding text so it matches exactly one", i+1, len(a.Edits), n, display)
		}
		for {
			spans = append(spans, span{at, at + len(old), i})
			if !e.ReplaceAll {
				break
			}
			next := at + len(old)
			n := strings.Index(text[next:], old)
			if n < 0 {
				break
			}
			at = next + n
		}
	}
	order := make([]int, len(spans))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(x, y int) bool { return spans[order[x]].start < spans[order[y]].start })
	for k := 1; k < len(order); k++ {
		if spans[order[k]].start < spans[order[k-1]].end {
			return "", fmt.Errorf("edits %d and %d of %d (1-based) overlap; merge them into one edit", spans[order[k-1]].edit+1, spans[order[k]].edit+1, len(a.Edits))
		}
	}
	var out strings.Builder
	last := 0
	for _, i := range order {
		match := spans[i]
		start := match.start + sort.SearchInts(crlfOffsets, match.start)
		end := match.end + sort.SearchInts(crlfOffsets, match.end)
		out.WriteString(orig[last:start])
		replacement := *a.Edits[match.edit].New
		if len(crlfOffsets) != 0 {
			replacement = strings.ReplaceAll(replacement, "\r\n", "\n")
			if replacement == text[match.start:match.end] {
				replacement = orig[start:end]
			} else if editLineUsesCRLF(orig, start) {
				replacement = strings.ReplaceAll(replacement, "\n", "\r\n")
			}
		}
		out.WriteString(replacement)
		last = end
	}
	out.WriteString(orig[last:])
	result := out.String()
	diff := unifiedDiff(display, orig, result)
	if err := f.commitFile(ctx, target, prior, []byte(result)); err != nil {
		return "", err
	}
	if f.Written != nil {
		var priorSize int64
		if prior.info != nil {
			priorSize = prior.info.Size()
		}
		f.Written(target.path, int64(len(result))-priorSize)
	}
	if a.Format == "json" {
		raw, err := json.Marshal(struct {
			Path         string `json:"path"`
			Changed      bool   `json:"changed"`
			Replacements int    `json:"replacements"`
			SHA256       string `json:"sha256"`
			Diff         string `json:"diff"`
		}{display, orig != result, len(spans), fmt.Sprintf("%x", sha256.Sum256([]byte(result))), diff})
		return string(raw), err
	}
	if diff == "" {
		return fmt.Sprintf("edited %s (no change)", display), nil
	}
	return diff, nil
}

// displayPath normalizes a caller-supplied path for diffs, JSON responses, and
// diagnostics while keeping relative paths relative.
func displayPath(path string) string {
	return filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
}

// editMatchText normalizes CRLF for matching and records each removed CR at
// its corresponding LF's offset in the normalized text. The number of removed
// CRs strictly before a match boundary maps it back to the original bytes.
func editMatchText(orig string) (string, []int) {
	var offsets []int
	for start := 0; ; {
		index := strings.Index(orig[start:], "\r\n")
		if index < 0 {
			break
		}
		index += start
		offsets = append(offsets, index-len(offsets))
		start = index + 2
	}
	if len(offsets) == 0 {
		return orig, nil
	}
	return strings.ReplaceAll(orig, "\r\n", "\n"), offsets
}

// New lines use the edited line's terminator, or the preceding one for an
// unterminated last line.
func editLineUsesCRLF(orig string, start int) bool {
	end := strings.IndexByte(orig[start:], '\n')
	if end >= 0 {
		end += start
	} else {
		end = strings.LastIndexByte(orig[:start], '\n')
	}
	return end > 0 && orig[end-1] == '\r'
}

// previewEditText returns a bounded, single-line quoted preview of oldText for diagnostics.
func previewEditText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return `""`
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			return strconv.Quote(s[:idx]) + "..."
		}
		count++
	}
	return strconv.Quote(s)
}

func countMatches(text, match string) int {
	count := 0
	for {
		i := strings.Index(text, match)
		if i < 0 {
			return count
		}
		count++
		text = text[i+1:]
	}
}

// Write creates or replaces one file, creating missing parent directories.
func (f *Files) Write(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Path     string  `json:"path"`
		Content  string  `json:"content"`
		Expected *string `json:"expected_sha256"`
		Format   string  `json:"format"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("write arguments: %v", err)
	}
	target, protection, err := f.pinForWrite(a.Path)
	if err != nil {
		return "", err
	}
	defer target.close()
	display := displayPath(a.Path)
	prior, data, err := target.inspect(a.Expected != nil, protection)
	if err != nil {
		return "", err
	}
	if a.Format != "" && a.Format != "text" && a.Format != "json" {
		return "", errors.New("format must be text or json")
	}
	if err := checkExpectedHash(a.Expected, data, prior.info != nil); err != nil {
		return "", err
	}
	if err := f.commitFile(ctx, target, prior, []byte(a.Content)); err != nil {
		return "", err
	}
	if f.Written != nil {
		var priorSize int64
		if prior.info != nil {
			priorSize = prior.info.Size()
		}
		f.Written(target.path, int64(len(a.Content))-priorSize)
	}
	if a.Format == "json" {
		raw, err := json.Marshal(struct {
			Path    string `json:"path"`
			Created bool   `json:"created"`
			Bytes   int    `json:"bytes"`
			SHA256  string `json:"sha256"`
		}{display, prior.info == nil, len(a.Content), fmt.Sprintf("%x", sha256.Sum256([]byte(a.Content)))})
		return string(raw), err
	}
	verb := "created"
	if prior.info != nil {
		verb = "overwrote"
	}
	return fmt.Sprintf("%s %s (%d bytes)", verb, display, len(a.Content)), nil
}
