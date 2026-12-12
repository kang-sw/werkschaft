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

// Linux limits instances per user, across processes. Reserve headroom for
// other daemon subsystems and concurrent processes independently of the RAM
// snapshot capacity; excess directories keep the bounded revalidation lease.
const maxLinuxConfigWatchers = 32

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
}
type configDirectory struct {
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
	d.attempted = now
	if runtime.GOOS == "linux" {
		active := 0
		for _, other := range snapshots.dirs {
			if other.stop != nil {
				active++
			}
		}
		if active >= maxLinuxConfigWatchers {
			d.healthy.Store(false)
			d.revision.Add(1)
			return
		}
	}
	d.healthy.Store(true)
	// Missing optional directories are covered by their nearest existing parent.
	// A creation/rename of the next path component re-arms the more specific
	// watch before the next read, so absence also has zero steady-state stats.
	watched := dir
	for {
		info, err := wsstate.Stat(watched)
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
		d.healthy.Store(false)
		d.revision.Add(1)
		return
	}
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
	if next != "" {
		// Creation can race the initial parent watch arm. If the next component
		// already exists, descend before trusting future nested file edits.
		if info, err := wsstate.Stat(filepath.Join(watched, next)); err == nil && info.IsDir() {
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

// InvalidatePath synchronously reloads an already accessed config after a
// successful write or authenticated cross-process notification. Unknown paths
// are not admitted by notifications. The next hot read sees this revision.
func InvalidatePath(path string) {
	path = filepath.Clean(path)
	wsstate.InvalidateReadCache(path)
	snapshots.Lock()
	defer snapshots.Unlock()
	if _, known := snapshots.files[path]; !known {
		return
	}
	delete(snapshots.files, path)
	_, _ = configSnapshotLocked(path)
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

// Atomic writers already own the committed bytes: publish them without an
// extra open/read. Any later OS event can only cause a conservative reload.
type configPublication struct {
	directory *configDirectory
	revision  uint64
}

// Capture before the atomic rename. A later event (including an un-flocked
// editor write) must never be attributed to the writer's older payload.
func captureConfigPublication(path string) configPublication {
	snapshots.Lock()
	defer snapshots.Unlock()
	d := snapshots.dirs[filepath.Dir(filepath.Clean(path))]
	if d == nil {
		return configPublication{}
	}
	return configPublication{d, d.revision.Load()}
}

func publishConfigPath(path string, raw []byte, publication configPublication) {
	path = filepath.Clean(path)
	wsstate.InvalidateReadCache(path)
	snapshots.Lock()
	defer snapshots.Unlock()
	previous := snapshots.files[path]
	directory := snapshots.dirs[filepath.Dir(path)]
	if previous == nil || directory == nil || directory != publication.directory {
		return
	}
	snapshots.clock++
	snap := &fileSnapshot{checked: time.Now(), used: snapshots.clock, dirRevision: publication.revision, untracked: previous.untracked}
	snap.err = json.Unmarshal(raw, &snap.cfg)
	snapshots.files[path] = snap
}

func configWatchNameEqual(a, b string) bool {
	// Darwin commonly runs on case-insensitive APFS, whose events retain the
	// entry's spelling even when the caller used a different case.
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
