package wsconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Config is Type 5: users and Git own the recovery files. Published maps and
// bytes are immutable; only write/inspection boundaries take mutable copies.
// The bound includes missing paths. Unwatched paths use a bounded lease, never
// an indefinitely trusted snapshot. Watch failure invalidates that trust too.
const snapshotLimit = 256
const configRevalidate = 2 * time.Second

var snapshots struct {
	sync.Mutex
	files  map[string]*fileSnapshot
	dirs   map[string]*configDirectory
	merged map[string]agentSnapshot
	clock  uint64
}

type fileSnapshot struct {
	cfg                       Config
	err                       error
	dirRevision               uint64
	checked                   time.Time
	used                      uint64
	untracked                 bool
	effectiveOnce, globalOnce sync.Once
	effective, global         Config
	harnessMu                 sync.Mutex
	harnessInstructions       map[string]cachedHarnessInstructions
}
type configDirectory struct {
	canonicalDir string         // Empty when an ancestor may retarget outside the watch.
	watchedID    wsstate.FileID // Zero for parent watches and unverified directories.
	revision     atomic.Uint64
	healthy      atomic.Bool
	rearm        atomic.Bool
	recover      atomic.Bool
	lastRecovery time.Time
	stop         func()
	attempted    time.Time
}
type agentSnapshot struct {
	global, project *fileSnapshot
	cfg             Config
}

// Same-package tests inject native startup failure without timing OS resources.
var startConfigWatch = wsdirwatch.Start

func (d *configDirectory) start(dir string, now time.Time) {
	if d.stop != nil {
		d.stop()
		d.stop = nil
	}
	d.watchedID = wsstate.FileID{}
	d.attempted = now
	d.healthy.Store(true)
	// Missing optional directories are covered by their nearest existing parent.
	// A creation/rename of the next path component re-arms the more specific
	// watch before the next read, so absence also has zero steady-state stats.
	watched := dir
	for {
		info, err := wsstate.Lstat(watched)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			// A dangling alias can recover without an event on its parent.
			// Retry resolution under the fallback lease without arming a watch.
			d.canonicalDir = ""
			d.healthy.Store(false)
			d.revision.Add(1)
			return
		}
		if err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(watched)
		if parent == watched {
			break
		}
		watched = parent
	}
	next := ""
	if watched != dir {
		rel, _ := filepath.Rel(watched, dir)
		next = strings.Split(rel, string(filepath.Separator))[0]
	}
	// Alias retargets are outside a target directory's native event stream.
	// Use bounded revalidation without opening an untrustworthy native watch.
	wsstate.CountFileIO("eval_symlinks")
	if real, err := filepath.EvalSymlinks(watched); err != nil || !configWatchNameEqual(filepath.Clean(real), filepath.Clean(watched)) {
		d.canonicalDir = ""
		d.healthy.Store(false)
		d.revision.Add(1)
		return
	}
	// Keep the full spelling even for a missing child or a failed watch.
	d.canonicalDir = notifyRawPath(dir)
	stop, err := startConfigWatch(watched, func(name string) {
		if next != "" {
			if name == "" || configWatchNameEqual(name, next) {
				d.rearm.Store(true)
				d.revision.Add(1)
			}
		} else if name == "" || configWatchNameEqual(name, "config.json") {
			d.revision.Add(1)
		}
	}, func() { d.healthy.Store(false); d.recover.Store(true); d.revision.Add(1) })
	if err != nil || stop == nil {
		d.healthy.Store(false)
	}
	d.stop = stop
	if next == "" && d.healthy.Load() {
		d.watchedID = configDirectoryID(dir)
	}
	if next != "" {
		// Check after arming to catch creation during setup. A dangling link
		// looks absent to Stat, but its target can appear without a parent event.
		info, err := wsstate.Lstat(filepath.Join(watched, next))
		switch {
		case err == nil && info.Mode()&os.ModeSymlink != 0:
			d.canonicalDir = ""
			d.healthy.Store(false)
			if d.stop != nil {
				d.stop()
				d.stop = nil
			}
		case err == nil && info.IsDir():
			d.rearm.Store(true)
		}
	}
	// Revalidate after every recovery, including edits while the watch was down.
	d.revision.Add(1)
}

func configSnapshot(path string) (*fileSnapshot, error) {
	path = filepath.Clean(path)
	snapshots.Lock()
	defer snapshots.Unlock()
	return configSnapshotLocked(path)
}

func configSnapshotLocked(path string) (*fileSnapshot, error) {
	if snapshots.files == nil {
		snapshots.files = make(map[string]*fileSnapshot)
		snapshots.dirs = make(map[string]*configDirectory)
		snapshots.merged = make(map[string]agentSnapshot)
	}
	now := time.Now()
	if snapshots.files[path] == nil && len(snapshots.files) >= snapshotLimit {
		evictConfigSnapshotLocked()
	}
	dir := filepath.Dir(path)
	d := snapshots.dirs[dir]
	if d == nil {
		d = &configDirectory{}
		snapshots.dirs[dir] = d
		d.start(dir, now)
	} else {
		// Permit prompt recovery once, then retain the bounded retry interval if
		// native admission succeeds but immediately fails again under a burst.
		recovery := d.recover.Swap(false) && (d.lastRecovery.IsZero() || now.Sub(d.lastRecovery) >= configRevalidate)
		if d.rearm.Swap(false) || recovery || (!d.healthy.Load() && now.Sub(d.attempted) >= configRevalidate) {
			if recovery {
				d.lastRecovery = now
			}
			d.start(dir, now)
		}
	}
	snapshots.clock++
	revision := d.revision.Load()
	prev := snapshots.files[path]
	if prev != nil && prev.dirRevision == revision && ((d.healthy.Load() && !prev.untracked) || now.Sub(prev.checked) < configRevalidate) {
		prev.used = snapshots.clock
		return prev, prev.err
	}
	// Read after arming the watcher and capturing its revision. An event during
	// this read forces another revision on the next lookup, never stale trust.
	// Share deletion so an atomic writer can hold its replacement handle while
	// this unlocked snapshot reads either committed generation.
	raw, err := wsstate.ReadFileShared(path)
	snap := &fileSnapshot{dirRevision: revision, checked: now, used: snapshots.clock}
	// A file symlink can name a target outside this directory. Native directory
	// events do not cover target writes, so retain bounded disk revalidation.
	if info, linkErr := wsstate.Lstat(path); linkErr == nil && info.Mode()&os.ModeSymlink != 0 {
		snap.untracked = true
	}
	if os.IsNotExist(err) {
		err = nil
	} else if err == nil {
		err = json.Unmarshal(raw, &snap.cfg)
	}
	snap.err = err
	snapshots.files[path] = snap
	return snap, err
}

func evictConfigSnapshotLocked() {
	var victim string
	var oldest uint64 = ^uint64(0)
	for path, snap := range snapshots.files {
		if snap.used < oldest {
			oldest, victim = snap.used, path
		}
	}
	delete(snapshots.files, victim)
	// Merged views reference old revisions. Drop them at eviction to keep both
	// generations and watch handles bounded even across many short-lived roots.
	clear(snapshots.merged)
	dir := filepath.Dir(victim)
	for path := range snapshots.files {
		if filepath.Dir(path) == dir {
			return
		}
	}
	if d := snapshots.dirs[dir]; d != nil {
		if d.stop != nil {
			d.stop()
		}
		delete(snapshots.dirs, dir)
	}
}

// InvalidatePath synchronously reloads known spellings of a config after a
// write or authenticated notification. An empty publication forces a disk read
// through each matching path without admitting the sender's spelling.
func InvalidatePath(path string) {
	publishConfigPath(path, nil, nil)
}

// CloseWatchers releases every OS handle and joins watcher goroutines. The
// cache is reset so a later daemon/test lifecycle can start with fresh watches.
func CloseWatchers() {
	snapshots.Lock()
	defer snapshots.Unlock()
	for _, d := range snapshots.dirs {
		if d.stop != nil {
			d.stop()
		}
	}
	snapshots.files, snapshots.dirs, snapshots.merged = nil, nil, nil
}

var builtin struct {
	sync.Once
	cfg Config
}

func builtinSnapshot() Config {
	builtin.Do(func() { builtin.cfg = effectiveAgentConfig() })
	return builtin.cfg
}

func mergedAgentSnapshot(opts Options) (Config, error) {
	globalPath, err := GlobalPath(opts)
	if err != nil {
		return Config{}, err
	}
	projectPath, err := projectConfigFile(opts)
	if errors.Is(err, ErrNoProjectAnchor) {
		projectPath, err = "", nil
	}
	if err != nil {
		return Config{}, err
	}
	snapshots.Lock()
	defer snapshots.Unlock()
	global, err := configSnapshotLocked(filepath.Clean(globalPath))
	if err != nil {
		return Config{}, err
	}
	var project *fileSnapshot
	if projectPath != "" {
		project, err = configSnapshotLocked(filepath.Clean(projectPath))
		if err != nil {
			return Config{}, err
		}
	}
	key := globalPath + "\x00" + projectPath
	if prev, ok := snapshots.merged[key]; ok && prev.global == global && prev.project == project {
		return prev.cfg, nil
	}
	var projectCfg Config
	if project != nil {
		projectCfg = project.cfg
	}
	cfg := effectiveAgentConfig(global.cfg, projectCfg)
	if len(snapshots.merged) >= snapshotLimit {
		clear(snapshots.merged)
	}
	snapshots.merged[key] = agentSnapshot{global, project, cfg}
	return cfg, nil
}

// Write validation must use the bytes under the writer's lock, independent of
// asynchronous directory delivery. This path deliberately bypasses snapshots.
func readConfigFresh(path string) (Config, error) {
	raw, err := wsstate.ReadFileOnce(path)
	if os.IsNotExist(err) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	err = json.Unmarshal(raw, &cfg)
	return cfg, err
}

// A publication is bounded by the active snapshots. Keep the file pointer too:
// eviction can leave its directory watch alive for a sibling.
type configPublication map[string]configMatch

type configMatch struct {
	directory *configDirectory
	snapshot  *fileSnapshot
	revision  uint64
	target    wsstate.FileID
}

func configDirectoryID(dir string) wsstate.FileID {
	stamp, err := wsstate.StatPath(dir)
	if err != nil {
		return wsstate.FileID{}
	}
	return stamp.ID
}

// Reuse a leased name only after checking its current ID. A directory can
// move with its watch intact, and the new path may only have a parent watch.
func configWriterHintLocked(writer string, target wsstate.FileID) (hint string, verified bool) {
	if target != (wsstate.FileID{}) {
		hint = canonicalNotifyKey(writer)
		if d := snapshots.dirs[writer]; d != nil && d.healthy.Load() && d.watchedID == target &&
			d.canonicalDir != "" && configWatchNameEqual(d.canonicalDir, hint) {
			// The ID was checked only for the preserved writer spelling.
			return hint, hint == writer
		}
		if d := snapshots.dirs[hint]; d != nil && d.healthy.Load() && d.watchedID == target &&
			(hint == writer || configDirectoryID(hint) == target) {
			return hint, true
		}
	}
	return resolveCanonicalNotifyKey(notifyRawPath(writer)), false
}

// Match directories only. Resolving the leaf would follow a file symlink that
// the writer's rename replaces. A leased name can suggest a candidate but can
// neither prove identity nor exclude a retargeted alias.
func configMatchesLocked(path string) configPublication {
	matches := make(configPublication)
	writer, base := filepath.Dir(path), filepath.Base(path)
	var hint string
	var verified bool
	var target wsstate.FileID
	for key, snap := range snapshots.files {
		if filepath.Base(key) != base {
			continue
		}
		if hint == "" {
			target = configDirectoryID(writer)
			hint, verified = configWriterHintLocked(writer, target)
		}
		dir := filepath.Dir(key)
		d := snapshots.dirs[dir]
		id := target
		if dir != writer && !(verified && dir == hint) {
			// Always probe known aliases, even during their lease. If a missing
			// canonical directory appears as a symlink, its parent watch or
			// fallback revalidation discovers it. A previously direct canonical
			// directory replaced by a symlink reports removal/rename through its
			// direct watch (failed, recovery); the next read revalidates it.
			// Probing every missing or unrelated direct directory here would add
			// a stat per unrelated optional config to each mutation.
			if d.canonicalDir != "" && !configWatchNameEqual(d.canonicalDir, hint) &&
				(target == (wsstate.FileID{}) || d.watchedID != target) {
				continue
			}
			stamp, err := wsstate.StatPath(dir)
			// A missing alias cannot name an existing writer directory. Avoid
			// resolving its ancestors, but keep the fallback for other errors.
			if d.canonicalDir == "" && target != (wsstate.FileID{}) && os.IsNotExist(err) {
				continue
			}
			if err != nil || stamp.ID == (wsstate.FileID{}) || target == (wsstate.FileID{}) {
				if d.canonicalDir == "" && !configWatchNameEqual(resolveCanonicalNotifyKey(notifyRawPath(dir)), hint) {
					continue
				}
				id = wsstate.FileID{} // Uncertain matches must reload.
			} else if stamp.ID != target {
				continue
			}
		}
		matches[key] = configMatch{d, snap, d.revision.Load(), id}
	}
	return matches
}

// Capture before the atomic rename. A later event (including an un-flocked
// editor write) must never be attributed to the writer's older payload.
func captureConfigPublication(path string) configPublication {
	snapshots.Lock()
	defer snapshots.Unlock()
	return configMatchesLocked(filepath.Clean(path))
}

func publishConfigPath(path string, raw []byte, publication configPublication) {
	path = filepath.Clean(path)
	wsstate.InvalidateReadCache(path)
	snapshots.Lock()
	defer snapshots.Unlock()
	current := configMatchesLocked(path)
	// A writer can retarget after the rename. Paths that only matched before
	// it may contain the commit, so refresh those from their own files too.
	for key := range publication {
		if _, ok := current[key]; !ok {
			current[key] = configMatch{}
		}
	}
	for key, match := range current {
		if key != path {
			wsstate.InvalidateReadCache(key)
		}
		if snapshots.files[key] == nil {
			continue // Evicted since capture.
		}
		if d := match.directory; d != nil && d.healthy.Load() && d.watchedID != match.target {
			// A missing directory can appear before its parent event arrives.
			d.rearm.Store(true)
		}
		before := publication[key]
		if match.target == (wsstate.FileID{}) || match.target != before.target ||
			match.directory != before.directory || match.snapshot != before.snapshot {
			delete(snapshots.files, key)
			_, _ = configSnapshotLocked(key)
			continue
		}
		snapshots.clock++
		// Never adopt a revision observed after the rename. An intervening
		// event must force a reload on the next lookup.
		snap := &fileSnapshot{
			checked: time.Now(), used: snapshots.clock,
			dirRevision: before.revision, untracked: match.snapshot.untracked,
		}
		snap.err = json.Unmarshal(raw, &snap.cfg)
		snapshots.files[key] = snap
	}
}

func configWatchNameEqual(a, b string) bool {
	// Darwin commonly runs on case-insensitive APFS, whose events retain the
	// entry's spelling even when the caller used a different case.
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
