// Package wsgocache trims a Go build cache (GOCACHE) directory by evicting
// regular files oldest-mtime first. It never runs "go clean -cache": eviction
// is per file, skips entries inside a protect window, and rechecks no-follow
// identities of the cache root and parent directory immediately before each
// removal, so concurrent builds, renames, and directory swaps fail closed.
//
// The cache is modified by Go toolchains outside the caller's control, so Trim
// keeps no index: each call measures the tree once and evicts from that
// snapshot.
package wsgocache

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrStopped reports that Options.Stop closed before Trim finished. Trim joins
// it with any accumulated entry errors, so test it with errors.Is.
var ErrStopped = errors.New("go cache trim stopped")

const (
	maxReportedErrors = 16
	readDirBatch      = 512
)

// Options configures one Trim call.
type Options struct {
	// MaxBytes is the trim threshold. Trim evicts only while the measured
	// total exceeds it, and then down to Target(MaxBytes). Must be positive.
	MaxBytes int64
	// Protect is the mtime protect window: files modified at or after
	// Now-Protect are never evicted. Must be non-negative.
	Protect time.Duration
	// Now anchors the protect window; the zero value uses time.Now().
	Now time.Time
	// RemoveFile unlinks one regular file; nil uses os.Remove. A not-exist
	// error counts as already removed.
	RemoveFile func(string) error
	// Include, when non-nil, filters traversal by absolute path. An entry it
	// rejects is neither sized nor evicted, and a rejected directory is not
	// descended. The root itself is never passed.
	Include func(path string, isDir bool) bool
	// ParentMtime, when non-nil, reports by absolute path whether a regular
	// file's parent directory mtime also protects it: such a file is evicted
	// only when both its own and its parent's mtime are before the cutoff, and
	// it sorts by the later of the two. Ordinary files are not charged an
	// extra stat.
	ParentMtime func(path string) bool
	// ValidateRoot, when non-nil, runs after Trim captures the root's
	// no-follow identity and confirms it is a real directory, and before any
	// traversal. Its error aborts Trim and is returned unchanged. Every
	// eviction rechecks the captured identity, so a root swapped after
	// validation fails closed.
	ValidateRoot func(root string) error
	// ConfineDir, when non-nil, replaces the default confinement of each
	// eviction candidate's parent directory other than root. It must verify
	// that dir is a real directory confined under root and return dir's
	// no-follow identity, which is captured once per directory and rechecked
	// before each eviction in it. resolvedRoot is root with symlinks evaluated
	// once at trim start. A not-exist error skips the candidate as gone; any
	// other error marks dir unsafe for the rest of the call.
	ConfineDir func(root, resolvedRoot, dir string) (FileID, error)
	// Stop, when non-nil, aborts traversal and eviction promptly once closed.
	Stop <-chan struct{}
}

// Stats summarizes one Trim call.
type Stats struct {
	// Before is the byte total of the regular files traversal measured.
	Before int64
	// After is Before minus the bytes of entries evicted or found already gone.
	After int64
	// Removed counts files this call unlinked.
	Removed int
	// Errors counts traversal and eviction errors, including those deduplicated
	// or omitted from the returned bounded error.
	Errors int
}

// Target returns the post-trim size goal, 80% of maxBytes without overflow.
func Target(maxBytes int64) int64 {
	return (maxBytes/5)*4 + ((maxBytes%5)*4)/5
}

// Trim measures the Go build cache at root, an absolute clean path, and when it
// exceeds opts.MaxBytes evicts eligible regular files oldest-mtime first until
// the total reaches Target(opts.MaxBytes). README and trim.txt directly under
// root are sized but never evicted. A missing root is a no-op. Entry errors
// are accumulated into a bounded joined error while the trim continues; setup
// errors return immediately with zero Stats.
func Trim(root string, opts Options) (Stats, error) {
	if opts.MaxBytes <= 0 || opts.Protect < 0 {
		return Stats{}, errors.New("invalid go cache trim limits")
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return Stats{}, fmt.Errorf("unsafe go cache directory: %q", root)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	t := trimmer{
		cutoff:  now.Add(-opts.Protect),
		include: opts.Include,
		parent:  opts.ParentMtime,
		stop:    opts.Stop,
	}
	if t.stopped() {
		return Stats{}, ErrStopped
	}
	rootInfo, rootID, err := LstatIdentity(root)
	if os.IsNotExist(err) {
		return Stats{}, nil
	}
	if err != nil {
		return Stats{}, err
	}
	if rootInfo.Mode().Type() != fs.ModeDir {
		return Stats{}, fmt.Errorf("unsafe go cache directory: %q", root)
	}
	if opts.ValidateRoot != nil {
		if err := opts.ValidateRoot(root); err != nil {
			return Stats{}, err
		}
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Stats{}, err
	}
	if !t.walk(root, true) {
		return Stats{Errors: t.errs.count}, t.errs.stopped()
	}
	st := Stats{Before: t.total, After: t.total}
	if t.total <= opts.MaxBytes {
		st.Errors = t.errs.count
		return st, t.errs.err()
	}
	remove := opts.RemoveFile
	if remove == nil {
		remove = os.Remove
	}
	confine := opts.ConfineDir
	if confine == nil {
		confine = confineDir
	}
	target := Target(opts.MaxBytes)
	eligible := t.eligible
	t.eligible = nil
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].mtime.Equal(eligible[j].mtime) {
			return eligible[i].path < eligible[j].path
		}
		return eligible[i].mtime.Before(eligible[j].mtime)
	})
	verifiedParents := map[string]FileID{root: rootID}
	unsafeParents := map[string]bool{}
	finish := func(err error) (Stats, error) {
		st.After = t.total
		st.Errors = t.errs.count
		return st, err
	}
	for _, e := range eligible {
		if t.total <= target {
			break
		}
		if t.stopped() {
			return finish(t.errs.stopped())
		}
		parent := filepath.Dir(e.path)
		if unsafeParents[parent] {
			continue
		}
		parentID, ok := verifiedParents[parent]
		if !ok {
			parentID, err = confine(root, resolvedRoot, parent)
			if os.IsNotExist(err) {
				t.total -= e.size
				continue
			}
			if err != nil {
				unsafeParents[parent] = true
				t.errs.add(err)
				continue
			}
			verifiedParents[parent] = parentID
		}
		curRoot, err := os.Lstat(root)
		if os.IsNotExist(err) {
			return finish(t.errs.err())
		}
		if err != nil {
			t.errs.add(err)
			break
		}
		if curRoot.Mode().Type() != fs.ModeDir || !SameIdentity(root, curRoot, rootID) {
			t.errs.add(fmt.Errorf("unsafe go cache directory: %q", root))
			break
		}
		var curParent os.FileInfo
		if parent != root {
			curParent, err = os.Lstat(parent)
			if os.IsNotExist(err) {
				t.total -= e.size
				continue
			}
			if err != nil {
				unsafeParents[parent] = true
				t.errs.add(err)
				continue
			}
			if curParent.Mode().Type() != fs.ModeDir || !SameIdentity(parent, curParent, parentID) {
				unsafeParents[parent] = true
				t.errs.add(fmt.Errorf("unsafe go cache directory: %q", parent))
				continue
			}
		}
		path := e.path
		curInfo, err := os.Lstat(path)
		if os.IsNotExist(err) {
			t.total -= e.size
			continue
		}
		if err != nil {
			t.errs.add(err)
			continue
		}
		if !curInfo.Mode().IsRegular() {
			t.errs.add(fmt.Errorf("unsafe go cache entry: %q", path))
			continue
		}
		if !curInfo.ModTime().Before(t.cutoff) {
			continue
		}
		if t.parent != nil && parent != root && t.parent(path) && !curParent.ModTime().Before(t.cutoff) {
			continue
		}
		if err := remove(path); err == nil {
			t.total -= e.size
			st.Removed++
		} else if os.IsNotExist(err) {
			t.total -= e.size
		} else {
			t.errs.add(err)
		}
	}
	return finish(t.errs.err())
}

type trimmer struct {
	cutoff   time.Time
	include  func(string, bool) bool
	parent   func(string) bool
	stop     <-chan struct{}
	total    int64
	eligible []entry
	errs     errSet
}

func (t *trimmer) stopped() bool {
	if t.stop == nil {
		return false
	}
	select {
	case <-t.stop:
		return true
	default:
		return false
	}
}

// walk sizes dir and collects eviction candidates without following links:
// only entries whose directory-entry type is exactly a directory are
// descended, and only regular files are sized. It reads in batches and
// descends after closing dir, holding one directory handle at a time. It
// returns false once Stop closes.
func (t *trimmer) walk(dir string, top bool) bool {
	f, err := os.Open(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			t.errs.add(err)
		}
		return !t.stopped()
	}
	var subdirs []string
	for {
		batch, err := f.ReadDir(readDirBatch)
		for _, d := range batch {
			if t.stopped() {
				f.Close()
				return false
			}
			t.visit(dir, d, top, &subdirs)
		}
		if err != nil {
			if err != io.EOF && !os.IsNotExist(err) {
				t.errs.add(err)
			}
			break
		}
	}
	f.Close()
	for _, name := range subdirs {
		if !t.walk(filepath.Join(dir, name), false) {
			return false
		}
	}
	return !t.stopped()
}

func (t *trimmer) visit(dir string, d fs.DirEntry, top bool, subdirs *[]string) {
	name := d.Name()
	path := filepath.Join(dir, name)
	if d.IsDir() {
		if d.Type() != fs.ModeDir {
			return
		}
		if t.include != nil && !t.include(path, true) {
			return
		}
		*subdirs = append(*subdirs, name)
		return
	}
	if !d.Type().IsRegular() {
		return
	}
	if t.include != nil && !t.include(path, false) {
		return
	}
	info, err := d.Info()
	if err != nil {
		if !os.IsNotExist(err) {
			t.errs.add(err)
		}
		return
	}
	if !info.Mode().IsRegular() {
		return
	}
	t.total += info.Size()
	if top && (name == "README" || name == "trim.txt") {
		return
	}
	mt := info.ModTime()
	if t.parent != nil && t.parent(path) {
		// A cached executable's use marks only its directory.
		pi, err := os.Lstat(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				t.errs.add(err)
			}
			return
		}
		if pi.ModTime().After(mt) {
			mt = pi.ModTime()
		}
	}
	if mt.Before(t.cutoff) {
		t.eligible = append(t.eligible, entry{path: path, mtime: mt, size: info.Size()})
	}
}

// confineDir is the default ConfineDir: every component from root to dir is a
// real directory by Lstat, and dir resolves inside resolvedRoot.
func confineDir(root, resolvedRoot, dir string) (FileID, error) {
	rel, err := filepath.Rel(root, dir)
	if err != nil || outsideRel(rel) || rel == "." {
		return FileID{}, fmt.Errorf("unsafe go cache directory: %q", dir)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	cur := root
	var id FileID
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		var info os.FileInfo
		if i == len(parts)-1 {
			info, id, err = LstatIdentity(cur)
		} else {
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return FileID{}, err
		}
		if info.Mode().Type() != fs.ModeDir {
			return FileID{}, fmt.Errorf("unsafe go cache directory: %q", cur)
		}
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return FileID{}, err
	}
	rel, err = filepath.Rel(resolvedRoot, resolvedDir)
	if err != nil || outsideRel(rel) {
		return FileID{}, fmt.Errorf("go cache directory outside root: %q", dir)
	}
	return id, nil
}

func outsideRel(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel)
}

// errSet bounds the joined error: identical messages collapse, at most
// maxReportedErrors distinct errors are kept, and the rest are counted.
type errSet struct {
	errs    []error
	omitted int
	count   int
}

func (s *errSet) add(err error) {
	s.count++
	msg := err.Error()
	for _, existing := range s.errs {
		if existing.Error() == msg {
			return
		}
	}
	if len(s.errs) < maxReportedErrors {
		s.errs = append(s.errs, err)
	} else {
		s.omitted++
	}
}

func (s *errSet) err() error {
	if s.omitted > 0 {
		return errors.Join(append(s.errs, fmt.Errorf("%d additional go cache errors omitted", s.omitted))...)
	}
	return errors.Join(s.errs...)
}

func (s *errSet) stopped() error {
	if err := s.err(); err != nil {
		return errors.Join(ErrStopped, err)
	}
	return ErrStopped
}

// entry is one eviction candidate.
type entry struct {
	path  string
	mtime time.Time
	size  int64
}
