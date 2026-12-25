package wsdevassets

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Live-source guard (ticket 261225-feat-live-source-git-state-conflict-guard).
//
// A mounted root is "held" while its worktree has a Git operation in progress
// (one of gitOpMarkers in the per-worktree gitdir) or a watched asset file
// carries a column-0 conflict marker. While held the watcher withholds
// publication (Current stays on the last clean Snapshot), Cache.Load serves
// only memoized or same-root last-good output and otherwise returns a
// *HoldError, and lazy live reads outside a build consult Snapshot.HoldErr.
// Hold state is read lock-free through the snapshot's per-mount liveState; it
// never touches disk on a request path.

// ErrHeld matches (errors.Is) every *HoldError.
var ErrHeld = errors.New("dev assets: live source held")

// HoldError reports a refused live build or read while the mount is held.
type HoldError struct{ Reason string }

func (e *HoldError) Error() string        { return "dev assets: live source held: " + e.Reason }
func (e *HoldError) Is(target error) bool { return target == ErrHeld }

// gitOpMarkers are the per-worktree gitdir entries that mean a Git operation
// is in progress, in hold-reason priority order.
var gitOpMarkers = []struct{ name, op string }{
	{"MERGE_HEAD", "merge"},
	{"REBASE_HEAD", "rebase"},
	{"rebase-merge", "rebase"},
	{"rebase-apply", "rebase"},
	{"CHERRY_PICK_HEAD", "cherry-pick"},
	{"REVERT_HEAD", "revert"},
	{"BISECT_LOG", "bisect"},
}

// liveState is one mount's guard state, shared by every Snapshot published
// for that mount (explicit publication and watcher edits alike). A new mount
// (root switch or watcher reinstall) gets a fresh liveState, so a hold never
// carries over to another root.
type liveState struct {
	// hold is nil while clean, else the current hold reason.
	hold atomic.Pointer[string]
	// seq bumps on every raw native event and every poll-detected change,
	// before debounce; settled is the seq the watcher last finished
	// evaluating (publish, hold, or confirm clean). Cache.Load memoizes and
	// promotes a build only when seq == settled at start and seq is
	// unchanged at completion.
	seq     atomic.Uint64
	settled atomic.Uint64
	// applied is the newest watcher verdict id applied; guarded by
	// publication. Older verdicts delivered out of order are dropped.
	applied uint64
	// gitDir is the per-worktree gitdir resolved once at mount; "" means
	// the root is not inside a Git worktree (the Git probe is then clean).
	gitDir string
	// armed, set once by the real watcher before the mount is published, is
	// closed after its arming verdict has been delivered (applied or
	// fenced) or the watcher exited first. nil means no arming to wait for.
	armed chan struct{}
}

// waitArmed blocks until the mount's arming verdict has been delivered or
// its watcher exited. Call it without holding publication: the arming
// verdict takes that lock.
func (l *liveState) waitArmed() {
	if l != nil && l.armed != nil {
		<-l.armed
	}
}

func (l *liveState) holdReason() (string, bool) {
	if l == nil {
		return "", false
	}
	if p := l.hold.Load(); p != nil {
		return *p, true
	}
	return "", false
}

func (l *liveState) setHold(reason string) {
	if reason == "" {
		l.hold.Store(nil)
		return
	}
	l.hold.Store(&reason)
}

// settle raises settled to seq (never lowers it).
func (l *liveState) settle(seq uint64) {
	for {
		cur := l.settled.Load()
		if seq <= cur || l.settled.CompareAndSwap(cur, seq) {
			return
		}
	}
}

// HoldReason reports whether s's mount is currently held and why. It is
// lock-free and performs no I/O. Inactive snapshots are never held.
func (s *Snapshot) HoldReason() (string, bool) {
	if s == nil || s.Root == nil {
		return "", false
	}
	return s.live.holdReason()
}

// HoldErr returns a *HoldError while s's mount is held, else nil.
func (s *Snapshot) HoldErr() error {
	if reason, held := s.HoldReason(); held {
		return &HoldError{Reason: reason}
	}
	return nil
}

// Preflight is a one-off Git-operation probe plus full conflict scan of a
// candidate root. Only the explicit swap route and env-driven startup run it
// (the named request-path exemption); its gitdir and per-file scan memo seed
// the mount so the watcher does not recompute them.
type Preflight struct {
	root   *Root
	gitDir string
	scan   scanMemo
	reason string
}

// Probe runs the preflight for root: it resolves the per-worktree gitdir by
// walking up from the root, stats the Git operation markers, and scans every
// watched asset for conflict markers. It spawns no process and takes no
// publication lock. A nil root yields a nil (clean) result.
func Probe(root *Root) *Preflight {
	if root == nil {
		return nil
	}
	p := &Preflight{root: root, scan: scanMemo{}}
	if root.real == "" {
		// Synthetic in-memory roots (tests) have no tree to probe.
		return p
	}
	p.gitDir = resolveGitDir(root.real)
	var files []fileMeta
	sourceStateCollect(root, assetPaths(root), nil, filepath.WalkDir, &files)
	var conflicts []string
	p.scan, conflicts = p.scan.update(root, files, readScanFile)
	p.reason = holdReason(gitOpReason(p.gitDir), conflicts)
	return p
}

// Root is the probed root.
func (p *Preflight) Root() *Root {
	if p == nil {
		return nil
	}
	return p.root
}

// Clean reports that neither a Git operation nor a conflict marker was found.
func (p *Preflight) Clean() bool { return p == nil || p.reason == "" }

// HoldReason is the deterministic hold reason ("" when clean). A Git
// operation is reported before conflict markers when both apply.
func (p *Preflight) HoldReason() string {
	if p == nil {
		return ""
	}
	return p.reason
}

// SwapProbed publishes p's root with p's verdict as the mount's initial hold
// state, like SwapWithStatus. The verdict is computed outside the
// publication lock; the watcher re-checks once armed. A nil p reverts.
// p's scan memo is handed to the new watcher; do not reuse p afterwards.
//
// A freshly installed watcher starts its mount unsettled, so builds before
// its arming verdict are neither memoized nor promoted. SwapProbed returns
// only after that verdict was delivered (or the watcher exited), after
// releasing publication, so callers that warm caches right after a swap
// memoize normally. The returned status is the publication instant.
func SwapProbed(p *Preflight) PublicationStatus {
	publication.Lock()
	publishLocked(p.Root(), p)
	st := statusLocked()
	publication.Unlock()
	st.Snapshot.live.waitArmed()
	return st
}

// resolveGitDir walks up from dir to the nearest directory holding ".git"
// and returns that worktree's own gitdir: the ".git" directory itself, or
// the target of a linked worktree's "gitdir:" pointer file (a relative
// target resolves against the directory holding the pointer). It returns ""
// when no ancestor has ".git" or the nearest one is unusable. No process is
// spawned; each level costs one counted stat.
func resolveGitDir(dir string) string {
	if dir == "" {
		return ""
	}
	for {
		gitPath := filepath.Join(dir, ".git")
		if info, err := wsstate.Stat(gitPath); err == nil {
			if info.IsDir() {
				return gitPath
			}
			if !info.Mode().IsRegular() {
				return ""
			}
			raw, err := wsstate.ReadFile(gitPath)
			if err != nil {
				return ""
			}
			return parseGitDirFile(dir, raw)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// parseGitDirFile parses a ".git" pointer file found in worktree.
func parseGitDirFile(worktree string, raw []byte) string {
	line, _, _ := strings.Cut(string(raw), "\n")
	target, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	if !ok {
		return ""
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	target = filepath.FromSlash(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(worktree, target)
	}
	return filepath.Clean(target)
}

// gitOpReason stats the operation markers in gitDir and names the first one
// present, or "" when none is (or gitDir is "").
func gitOpReason(gitDir string) string {
	if gitDir == "" {
		return ""
	}
	for _, m := range gitOpMarkers {
		if _, err := wsstate.Stat(filepath.Join(gitDir, m.name)); err == nil {
			return fmt.Sprintf("git %s in progress (%s)", m.op, m.name)
		}
	}
	return ""
}

// holdReason joins the Git operation reason and the sorted conflicted
// root-relative paths into the deterministic hold reason.
func holdReason(git string, conflicts []string) string {
	var conflict string
	if len(conflicts) > 0 {
		conflict = "conflict markers in " + conflicts[0]
		if n := len(conflicts) - 1; n > 0 {
			conflict += fmt.Sprintf(" (+%d more)", n)
		}
	}
	switch {
	case git != "" && conflict != "":
		return git + "; " + conflict
	case git != "":
		return git
	default:
		return conflict
	}
}

// fileMeta is one regular file found by the metadata walk.
type fileMeta struct {
	path    string
	mtimeNs int64
	size    int64
	mode    uint32
}

// scanMemo maps a watched file path to its last conflict-scan result keyed
// by metadata fingerprint, so unchanged files are never re-read.
type scanMemo map[string]scanEntry

type scanEntry struct {
	mtimeNs  int64
	size     int64
	mode     uint32
	conflict bool
}

// update scans files against m and returns the pruned successor memo (only
// paths present in files) plus the sorted, de-duplicated root-relative slash
// paths of conflicted files. Only files whose fingerprint changed (or that
// are new) are read, through read. A read failure is not memoized, so the
// file is retried on the next evaluation. m itself is not modified.
func (m scanMemo) update(root *Root, files []fileMeta, read func(string) ([]byte, error)) (scanMemo, []string) {
	next := make(scanMemo, len(files))
	var conflicts []string
	for _, f := range files {
		if _, done := next[f.path]; done {
			continue
		}
		entry, ok := m[f.path]
		if !ok || entry.mtimeNs != f.mtimeNs || entry.size != f.size || entry.mode != f.mode {
			conflict := false
			if !binaryAssetExt(f.path) {
				raw, err := read(f.path)
				if err != nil {
					continue
				}
				conflict = !binaryContent(raw) && hasConflictMarker(raw)
			}
			entry = scanEntry{mtimeNs: f.mtimeNs, size: f.size, mode: f.mode, conflict: conflict}
		}
		next[f.path] = entry
		if entry.conflict {
			conflicts = append(conflicts, rootRelative(root, f.path))
		}
	}
	sort.Strings(conflicts)
	return next, conflicts
}

func rootRelative(root *Root, path string) string {
	if rel, err := filepath.Rel(root.real, path); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(path)
}

// readScanFile reads a watched file for the conflict scan (counted).
func readScanFile(path string) ([]byte, error) { return wsstate.ReadFile(path) }

// binaryAssetExts are asset extensions never scanned for conflict markers.
var binaryAssetExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true,
	".bmp": true, ".avif": true, ".tif": true, ".tiff": true, ".psd": true, ".exr": true,
	".hdr": true, ".ktx2": true, ".basis": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
	".mp3": true, ".wav": true, ".ogg": true, ".oga": true, ".flac": true, ".m4a": true,
	".aac": true, ".opus": true,
	".mp4": true, ".m4v": true, ".webm": true, ".mov": true, ".avi": true, ".mkv": true,
	".wasm": true, ".zip": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true,
	".zst": true, ".br": true, ".7z": true, ".tar": true, ".rar": true,
	".vrm": true, ".vrma": true, ".glb": true, ".fbx": true, ".bin": true, ".onnx": true,
	".pdf": true,
}

func binaryAssetExt(path string) bool {
	return binaryAssetExts[strings.ToLower(filepath.Ext(path))]
}

// binarySniffBytes is the prefix checked for a NUL byte.
const binarySniffBytes = 8 << 10

func binaryContent(raw []byte) bool {
	if len(raw) > binarySniffBytes {
		raw = raw[:binarySniffBytes]
	}
	return bytes.IndexByte(raw, 0) >= 0
}

// hasConflictMarker reports a line starting at column 0 with "<<<<<<<" or
// ">>>>>>>" followed by a space, tab, CR, LF, or end of input. "=======" alone
// never matches (decorative comment dividers use it).
func hasConflictMarker(raw []byte) bool {
	for pos := 0; pos < len(raw); {
		if conflictMarkerAt(raw[pos:]) {
			return true
		}
		nl := bytes.IndexByte(raw[pos:], '\n')
		if nl < 0 {
			return false
		}
		pos += nl + 1
	}
	return false
}

func conflictMarkerAt(line []byte) bool {
	const width = 7
	if len(line) < width || (line[0] != '<' && line[0] != '>') {
		return false
	}
	for i := 1; i < width; i++ {
		if line[i] != line[0] {
			return false
		}
	}
	if len(line) == width {
		return true
	}
	switch line[width] {
	case ' ', '\t', '\r', '\n':
		return true
	}
	return false
}

// verdict is one watcher evaluation of the mount. id orders verdicts per
// watcher; seq is the change sequence read when the evaluation started.
type verdict struct {
	id      uint64
	seq     uint64
	reason  string
	publish bool
}

// watchMount carries one mount's guard wiring into its watcher.
type watchMount struct {
	root *Root
	live *liveState
	// memo seeds the watcher's scan memo (from the preflight). Ownership
	// transfers to the watcher; nil means scan from scratch.
	memo  scanMemo
	apply func(verdict)
	ids   atomic.Uint64
}

// deliver stamps v with the next verdict id and applies it.
func (m *watchMount) deliver(v verdict) {
	v.id = m.ids.Add(1)
	m.apply(v)
}

// applyVerdict applies a watcher verdict under publication, fenced to the
// mount's epoch and ordered by verdict id. Dirty verdicts set the hold and
// publish nothing (Gen and Revision stay); clean verdicts clear the hold and
// publish an edit revision when asked. settled advances only after the
// publication or hold is in place.
func applyVerdict(root *Root, epoch uint64, live *liveState, v verdict) {
	publication.Lock()
	defer publication.Unlock()
	prev := current.Load()
	if prev.Root != root || publication.epoch != epoch || prev.live != live || v.id <= live.applied {
		return
	}
	live.applied = v.id
	live.setHold(v.reason)
	if v.reason == "" && v.publish {
		// Advancing Gen also invalidates existing entry caches and wakes
		// every stream. Revision distinguishes edits from explicit source
		// publications.
		next := &Snapshot{Root: root, Gen: prev.Gen + 1, Revision: prev.Revision + 1, live: live, changed: make(chan struct{})}
		current.Store(next)
		close(prev.changed)
	}
	live.settle(v.seq)
}
