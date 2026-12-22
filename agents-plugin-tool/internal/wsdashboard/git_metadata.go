package wsdashboard

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const gitSafetyInterval = 5 * time.Minute
const gitStampCacheTTL = 2 * time.Second

// A suppression hint, never admission authority. The owning reader serializes
// it; failed probes/reads are not cached. Metadata cannot see every worktree
// edit, so successful complete reads have an independent hard safety deadline.
type gitReadGate struct {
	stamp string
	at    time.Time
}

func (g gitReadGate) needed(stamp string, now time.Time, force bool) bool {
	return force || stamp == "" || g.at.IsZero() || stamp != g.stamp || now.Before(g.at) || now.Sub(g.at) >= gitSafetyInterval
}

func (g *gitReadGate) complete(stamp string, now time.Time, success bool) {
	if !success || stamp == "" {
		*g = gitReadGate{}
		return
	}
	g.stamp, g.at = stamp, now
}

func (g gitReadGate) delay(now time.Time, interval time.Duration) time.Duration {
	if !g.at.IsZero() {
		return min(interval, max(time.Nanosecond, g.at.Add(gitSafetyInterval).Sub(now)))
	}
	return interval
}

func writeGitMetadata(w io.Writer, path string, info fs.FileInfo) {
	var size, modified int64
	// Directory size is undefined in Windows enumeration, and directory times
	// can settle independently of file contents. WalkDir fingerprints child
	// names and file metadata, so neither directory field adds a useful hint.
	if !info.IsDir() {
		size = info.Size()
		modified = info.ModTime().UnixNano()
	}
	fmt.Fprintf(w, "%q:%d:%d:%d\n", path, info.Mode(), size, modified)
}

type resolvedGitDirs struct {
	admin      string
	common     string
	localStamp string
}

var gitCommonMetadataFiles = []string{"commondir", "gitdir", "config", "config.worktree", "packed-refs", "shallow"}
var gitMetadataSubdirs = []string{"refs", "worktrees", "reftable"}

// gitAdminDir is one worktree's own git directories: worktree is the
// canonical top-level directory holding .git, and admin is its real
// (symlink-resolved) admin directory. admin is per-worktree even for
// linked worktrees, unlike the shared common directory.
type gitAdminDir struct {
	worktree string
	admin    string
}

// lookupGitAdminDir finds root's own git admin directory by ascending from
// the symlink-resolved root to the first .git directory or pointer file.
// It is the lightweight shared lookup behind resolveGitDirs and
// gitBadgeWorktree: the custom-GIT_* guards, pointer handling and admin
// resolution only — no commondir resolution, no HEAD/index fingerprinting,
// no metadata walks, and no git process. When h is non-nil it also writes
// the .git entry and pointer contents to h, in the order resolveGitDirs
// has always fingerprinted them.
func lookupGitAdminDir(root string, h io.Writer) (gitAdminDir, error) {
	for _, name := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		if os.Getenv(name) != "" {
			return gitAdminDir{}, fmt.Errorf("custom %s", name)
		}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return gitAdminDir{}, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return gitAdminDir{}, err
	}
	if !info.IsDir() {
		return gitAdminDir{}, fmt.Errorf("git root is not a directory")
	}
	// Resolve symlinks before ascending: a link to a nested directory must
	// still reach the top level that holds .git.
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return gitAdminDir{}, err
	}
	var admin, worktree string
	for dir := root; ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ".git")
		info, err := os.Lstat(path)
		if err == nil {
			if h != nil {
				writeGitMetadata(h, path, info)
			}
			switch {
			case info.IsDir():
				admin = path
			case info.Mode().IsRegular():
				raw, err := os.ReadFile(path)
				if err != nil {
					return gitAdminDir{}, err
				}
				text := strings.TrimSpace(string(raw))
				if !strings.HasPrefix(text, "gitdir:") {
					return gitAdminDir{}, fmt.Errorf("invalid git pointer")
				}
				admin = strings.TrimSpace(strings.TrimPrefix(text, "gitdir:"))
				if admin == "" {
					return gitAdminDir{}, fmt.Errorf("empty git pointer")
				}
				if h != nil {
					fmt.Fprintf(h, "pointer:%q\n", raw)
				}
				if !filepath.IsAbs(admin) {
					admin = filepath.Join(dir, admin)
				}
			default:
				return gitAdminDir{}, fmt.Errorf("unsupported git pointer")
			}
			worktree = dir
			break
		}
		if !os.IsNotExist(err) {
			return gitAdminDir{}, err
		}
		if filepath.Dir(dir) == dir {
			return gitAdminDir{}, fmt.Errorf("no git directory")
		}
	}
	admin = filepath.Clean(admin)
	realAdmin, err := filepath.EvalSymlinks(admin)
	if err != nil {
		return gitAdminDir{}, err
	}
	return gitAdminDir{worktree: worktree, admin: filepath.Clean(realAdmin)}, nil
}

// gitBadgeWorktree resolves root to the badge watcher's per-worktree
// identity: the symlink-resolved admin directory of root's own worktree —
// never the shared common dir, so linked worktrees stay distinct — folded
// for Windows case-insensitivity exactly as admissionPathKey folds
// workspace paths, plus the canonical worktree top-level directory that
// probe/read calls operate on. The lookup is lightweight (see
// lookupGitAdminDir): no metadata fingerprinting, no git process. On any
// failure it returns an empty admin key and gitKey(root) as the worktree
// fallback; mapping or hashing the identity further is the caller's job.
func gitBadgeWorktree(root string) (admin, worktree string) {
	if root == "" {
		return "", gitKey(root)
	}
	found, err := lookupGitAdminDir(root, nil)
	if err != nil {
		return "", gitKey(root)
	}
	return admissionPathKey(found.admin), found.worktree
}

// resolveGitDirs resolves root's admin and common directories and fingerprints
// the caller's uncached local metadata: the .git pointer, commondir, caller's
// own admin/HEAD and admin/index (even when admin == common), and for linked
// worktrees admin's own files and metadata subdirs.
func resolveGitDirs(root string) (resolvedGitDirs, error) {
	h := sha256.New()
	found, err := lookupGitAdminDir(root, h)
	if err != nil {
		return resolvedGitDirs{}, err
	}
	admin := found.admin
	common := admin
	if raw, err := os.ReadFile(filepath.Join(admin, "commondir")); err == nil {
		common = strings.TrimSpace(string(raw))
		if common == "" {
			return resolvedGitDirs{}, fmt.Errorf("empty common directory")
		}
		fmt.Fprintf(h, "commondir:%q\n", raw)
		if !filepath.IsAbs(common) {
			common = filepath.Join(admin, common)
		}
		common = filepath.Clean(common)
	} else if !os.IsNotExist(err) {
		return resolvedGitDirs{}, err
	}
	for _, dir := range []string{admin, common} {
		info, err := os.Stat(dir)
		if err != nil {
			return resolvedGitDirs{}, err
		}
		if !info.IsDir() {
			return resolvedGitDirs{}, fmt.Errorf("invalid git directory")
		}
	}
	localFiles := []string{
		filepath.Join(admin, "HEAD"),
		filepath.Join(admin, "index"),
	}
	if admin != common {
		for _, name := range gitCommonMetadataFiles {
			localFiles = append(localFiles, filepath.Join(admin, name))
		}
		if err := walkGitMetadataDirs(h, admin, gitMetadataSubdirs); err != nil {
			return resolvedGitDirs{}, err
		}
	}
	if err := hashGitMetadataFiles(h, localFiles); err != nil {
		return resolvedGitDirs{}, err
	}
	return resolvedGitDirs{
		admin:      admin,
		common:     common,
		localStamp: fmt.Sprintf("%x", h.Sum(nil)),
	}, nil
}

// commonGitMetadataStamp fingerprints shared files and directories under common,
// excluding HEAD and index so each worktree's checkout/staging changes stay
// uncached in resolveGitDirs.
func commonGitMetadataStamp(common string) (string, error) {
	common = filepath.Clean(common)
	h := sha256.New()
	if err := walkGitMetadataDirs(h, common, gitMetadataSubdirs); err != nil {
		return "", err
	}
	files := make([]string, 0, len(gitCommonMetadataFiles))
	for _, name := range gitCommonMetadataFiles {
		files = append(files, filepath.Join(common, name))
	}
	if err := hashGitMetadataFiles(h, files); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func walkGitMetadataDirs(h io.Writer, root string, names []string) error {
	for _, name := range names {
		path := filepath.Join(root, name)
		err := filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
			if os.IsNotExist(err) {
				fmt.Fprintf(h, "missing:%q\n", path)
				return nil
			}
			if err != nil {
				return err
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlink in git metadata")
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			writeGitMetadata(h, path, info)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func hashGitMetadataFiles(h io.Writer, paths []string) error {
	// Map/slice ordering must not make an unchanged root look changed.
	sorted := append([]string(nil), paths...)
	sort.Strings(sorted)
	for _, path := range sorted {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			fmt.Fprintf(h, "missing:%q\n", path)
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink in git metadata")
		}
		writeGitMetadata(h, path, info)
	}
	return nil
}

// gitMetadataStamp reads only Git administration metadata, never worktree
// contents or objects. The old status/list commands read these and much more;
// a stable hint suppresses their process launches until the safety deadline.
// Unsupported layouts, symlinks and errors fail open to the existing reader.
func gitMetadataStamp(root string) (string, error) {
	dirs, err := resolveGitDirs(root)
	if err != nil {
		return "", err
	}
	commonStamp, err := commonGitMetadataStamp(dirs.common)
	if err != nil {
		return "", err
	}
	return dirs.localStamp + ":" + commonStamp, nil
}

type gitStampEntry struct {
	stamp string
	at    time.Time
}

type gitStampInFlight struct {
	done  chan struct{}
	gen   uint64
	stamp string
	err   error
}

// gitStampCache shares commonGitMetadataStamp walks across linked worktrees
// and both gitWatcher and railLister for gitStampCacheTTL (2 s). Callers'
// own HEAD/index stay uncached in resolveGitDirs.
type gitStampCache struct {
	now        func() time.Time
	readCommon func(string) (string, error)
	onWait     func()

	mu       sync.Mutex
	entries  map[string]gitStampEntry
	gen      map[string]uint64
	inflight map[string]*gitStampInFlight
}

func newGitStampCache() *gitStampCache {
	return &gitStampCache{
		now:        time.Now,
		readCommon: commonGitMetadataStamp,
		entries:    map[string]gitStampEntry{},
		gen:        map[string]uint64{},
		inflight:   map[string]*gitStampInFlight{},
	}
}

func (c *gitStampCache) clock() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *gitStampCache) fetchCommon(common string) (string, error) {
	if c != nil && c.readCommon != nil {
		return c.readCommon(common)
	}
	return commonGitMetadataStamp(common)
}

func (c *gitStampCache) invalidateCommon(common string) {
	if c == nil || common == "" {
		return
	}
	key := admissionPathKey(common)
	c.mu.Lock()
	c.gen[key]++
	delete(c.entries, key)
	delete(c.inflight, key)
	c.mu.Unlock()
}

func (c *gitStampCache) probe(root string) (string, error) {
	return c.probeWithMode(root, false)
}

func (c *gitStampCache) probeFresh(root string) (string, error) {
	return c.probeWithMode(root, true)
}

func (c *gitStampCache) probeWithMode(root string, fresh bool) (string, error) {
	dirs, err := resolveGitDirs(root)
	if err != nil {
		return "", err
	}
	commonStamp, err := c.getCommon(dirs.common, fresh)
	if err != nil {
		return "", err
	}
	return dirs.localStamp + ":" + commonStamp, nil
}

func (c *gitStampCache) getCommon(common string, fresh bool) (string, error) {
	if c == nil {
		return commonGitMetadataStamp(common)
	}
	key := admissionPathKey(common)
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]gitStampEntry{}
	}
	if c.gen == nil {
		c.gen = map[string]uint64{}
	}
	if c.inflight == nil {
		c.inflight = map[string]*gitStampInFlight{}
	}
	if !fresh {
		if entry, ok := c.entries[key]; ok {
			elapsed := c.clock().Sub(entry.at)
			if elapsed >= 0 && elapsed < gitStampCacheTTL {
				c.mu.Unlock()
				return entry.stamp, nil
			}
		}
		if flight := c.inflight[key]; flight != nil {
			done := flight.done
			onWait := c.onWait
			c.mu.Unlock()
			if onWait != nil {
				onWait()
			}
			<-done
			return flight.stamp, flight.err
		}
	} else {
		c.gen[key]++
		delete(c.entries, key)
	}
	flight := &gitStampInFlight{done: make(chan struct{}), gen: c.gen[key]}
	c.inflight[key] = flight
	c.mu.Unlock()

	var (
		stamp string
		err   error
		done  bool
	)
	defer func() {
		if done {
			return
		}
		c.mu.Lock()
		if c.inflight[key] == flight {
			delete(c.inflight, key)
		}
		flight.err = fmt.Errorf("git metadata probe aborted")
		close(flight.done)
		c.mu.Unlock()
	}()

	stamp, err = c.fetchCommon(filepath.Clean(common))
	now := c.clock()

	c.mu.Lock()
	if c.inflight[key] == flight {
		delete(c.inflight, key)
	}
	if err == nil && c.gen[key] == flight.gen {
		for k, entry := range c.entries {
			elapsed := now.Sub(entry.at)
			if elapsed < 0 || elapsed >= gitStampCacheTTL {
				delete(c.entries, k)
			}
		}
		c.entries[key] = gitStampEntry{stamp: stamp, at: now}
	}
	flight.stamp, flight.err = stamp, err
	done = true
	close(flight.done)
	c.mu.Unlock()
	return stamp, err
}
