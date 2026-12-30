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

// watchedDirLimit bounds live directory watchers. It is a package variable so
// tests can lower it. It sits clearly above the hot working set (global config,
// clone proj/<rootID> dirs and currently leased worktrees per ticket decision
// (8501)) while bounding watcher chains, FDs and goroutines well below
// snapshotLimit.
var watchedDirLimit = 64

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
	canonicalDir string         // Empty for retargetable ancestors or unverified direct watches.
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
var startConfigWatch = wsdirwatch.StartFile

func (d *configDirectory) start(dir string, now time.Time, probedID *wsstate.FileID) {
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
	// The watch names one entry of watched: the next missing path component, or
	// the config file itself once its directory exists.
	next, target := "", "config.json"
	if watched != dir {
		rel, _ := filepath.Rel(watched, dir)
		next = strings.Split(rel, string(filepath.Separator))[0]
		target = next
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
	stop, err := startConfigWatch(filepath.Join(watched, target), func() {
		if next != "" {
			d.rearm.Store(true)
		}
		d.revision.Add(1)
	}, func() { d.healthy.Store(false); d.recover.Store(true); d.revision.Add(1) })
	if err != nil || stop == nil {
		d.healthy.Store(false)
	}
	d.stop = stop
	if next == "" && d.healthy.Load() {
		if probedID != nil {
			d.watchedID = *probedID
		} else {
			d.watchedID = nativeConfigPathProbe().directoryID(dir)
		}
		if d.watchedID == (wsstate.FileID{}) {
			// An unverified direct watch must admit alias identity probes even
			// with a different hint. Keep missing parent-watch hints intact.
			d.canonicalDir = ""
		}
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
	return configSnapshotWithIDLocked(path, nil)
}

// A mutation supplies its unlocked directory probe, even when the result
// is unknown (zero). Only ordinary watch admission needs a fresh StatPath.
func configSnapshotWithIDLocked(path string, probedID *wsstate.FileID) (*fileSnapshot, error) {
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
		for len(snapshots.dirs) >= watchedDirLimit && evictLRUConfigDirLocked() {
		}
		d = &configDirectory{}
		snapshots.dirs[dir] = d
		d.start(dir, now, probedID)
	} else {
		// Permit prompt recovery once, then retain the bounded retry interval if
		// native admission succeeds but immediately fails again under a burst.
		recovery := d.recover.Swap(false) && (d.lastRecovery.IsZero() || now.Sub(d.lastRecovery) >= configRevalidate)
		if d.rearm.Swap(false) || recovery || (!d.healthy.Load() && now.Sub(d.attempted) >= configRevalidate) {
			if recovery {
				d.lastRecovery = now
			}
			d.start(dir, now, probedID)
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

// dropConfigDirectoryLocked removes every cached file of dir, stops its
// watcher (under the snapshots lock, like CloseWatchers) and forgets the dir.
func dropConfigDirectoryLocked(dir string) {
	for path := range snapshots.files {
		if filepath.Dir(path) == dir {
			delete(snapshots.files, path)
		}
	}
	clear(snapshots.merged)
	stopConfigDirectoryLocked(dir)
}

func stopConfigDirectoryLocked(dir string) {
	if d := snapshots.dirs[dir]; d != nil {
		if d.stop != nil {
			d.stop()
			d.stop = nil
		}
		delete(snapshots.dirs, dir)
	}
}

// evictLRUConfigDirLocked drops the least recently used watched directory.
// Recency is the newest used stamp among its cached files; a directory with no
// files counts as 0. The directory being created is not yet in the map.
func evictLRUConfigDirLocked() bool {
	recency := make(map[string]uint64, len(snapshots.dirs))
	for dir := range snapshots.dirs {
		recency[dir] = 0
	}
	for path, snap := range snapshots.files {
		dir := filepath.Dir(path)
		if cur, ok := recency[dir]; ok && snap.used > cur {
			recency[dir] = snap.used
		}
	}
	victim, oldest, found := "", ^uint64(0), false
	for dir, used := range recency {
		if used < oldest || (used == oldest && dir < victim) {
			victim, oldest, found = dir, used, true
		}
	}
	if !found {
		return false
	}
	dropConfigDirectoryLocked(victim)
	return true
}

// ForgetRoot is a best-effort, idempotent cache trim for a worktree root that
// is being released or removed. It drops every cached config file entry and
// directory watcher at or beneath root, joining watcher goroutines and closing
// their OS handles; a later read transparently re-arms. It is safe to call
// while the caller holds unrelated (non-wsconfig) locks, and must never be
// called from a wsdirwatch callback.
func ForgetRoot(root string) {
	if strings.TrimSpace(root) == "" {
		return
	}
	// Spelling variants touch the filesystem; compute them outside the lock.
	raw := notifyRawPath(root)
	variants := []string{raw}
	if canonical := resolveCanonicalNotifyKey(raw); canonical != "" && canonical != raw {
		variants = append(variants, canonical)
	}
	p := nativeConfigPathProbe()
	beneath := func(path string) bool {
		for _, v := range variants {
			if p.withinRoot(path, v) {
				return true
			}
		}
		return false
	}
	snapshots.Lock()
	defer snapshots.Unlock()
	removed := false
	for path := range snapshots.files {
		if beneath(path) {
			delete(snapshots.files, path)
			removed = true
		}
	}
	for dir := range snapshots.dirs {
		if beneath(dir) {
			stopConfigDirectoryLocked(dir)
			removed = true
		}
	}
	if removed {
		clear(snapshots.merged)
	}
}

// withinRoot reports whether path equals root or lies beneath it. It walks
// ancestors, so /x/wt never matches /x/wt2.
func (p configPathProbe) withinRoot(path, root string) bool {
	path, root = filepath.Clean(path), filepath.Clean(root)
	for {
		if p.watchNameEqual(path, root) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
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
	configCandidate
	writer    *configWriter
	target    wsstate.FileID
	uncertain bool
}

// Outside snapshots.Mutex the pointers are identity tokens only. Even a
// directory with just a sibling file can supply the writer's leased hint.
type configCandidate struct {
	key          string
	directory    *configDirectory
	snapshot     *fileSnapshot
	revision     uint64
	watchedID    wsstate.FileID
	canonicalDir string
	healthy      bool
}

type configWriter struct {
	dir, hint         string
	direct, canonical configCandidate
}

func configCandidateLocked(dir, key string) configCandidate {
	d := snapshots.dirs[dir]
	if d == nil {
		return configCandidate{}
	}
	snap := snapshots.files[key]
	if snap == nil {
		key = "" // Only a sibling holds this watch.
	}
	return configCandidate{
		key: key, directory: d, snapshot: snap,
		revision: d.revision.Load(), watchedID: d.watchedID,
		canonicalDir: d.canonicalDir, healthy: d.healthy.Load(),
	}
}

func configCandidates(base string) map[string]configCandidate {
	snapshots.Lock()
	defer snapshots.Unlock()
	var candidates map[string]configCandidate
	for key := range snapshots.files {
		if filepath.Base(key) != base {
			continue
		}
		if candidates == nil {
			candidates = make(map[string]configCandidate, len(snapshots.dirs))
		}
		dir := filepath.Dir(key)
		candidates[dir] = configCandidateLocked(dir, key)
	}
	if candidates == nil {
		return nil
	}
	// The leased hint is only known after unlocking. Include watches held
	// by siblings, without probing or matching those files.
	for dir := range snapshots.dirs {
		if _, ok := candidates[dir]; !ok {
			candidates[dir] = configCandidateLocked(dir, "")
		}
	}
	return candidates
}

// Keep injected filesystem and name policies local to a single operation.
type configPathProbe struct {
	statPath func(string) (wsstate.FileStamp, error)
	goos     string
}

func nativeConfigPathProbe() configPathProbe {
	return configPathProbe{statPath: wsstate.StatPath, goos: runtime.GOOS}
}

func (p configPathProbe) directoryID(dir string) wsstate.FileID {
	stamp, err := p.statPath(dir)
	if err != nil {
		return wsstate.FileID{}
	}
	return stamp.ID
}

// Reuse a leased name only after checking its current ID. A directory can
// move with its watch intact, and the new path may only have a parent watch.
func (p configPathProbe) writerHint(writer string, target wsstate.FileID, candidates map[string]configCandidate) (hint string, verified bool) {
	if target != (wsstate.FileID{}) {
		hint = normalizeNotifyKey(canonicalNotifyKey(writer), p.goos)
		if d := candidates[writer]; d.healthy && d.watchedID == target &&
			d.canonicalDir != "" && p.watchNameEqual(d.canonicalDir, hint) {
			// The ID was checked only for the preserved writer spelling.
			return hint, hint == writer
		}
		if d := candidates[hint]; d.healthy && d.watchedID == target &&
			(hint == writer || p.directoryID(hint) == target) {
			return hint, true
		}
	}
	return normalizeNotifyKey(resolveCanonicalNotifyKey(notifyRawPath(writer)), p.goos), false
}

// Match directories only. Resolving the leaf would follow a file symlink that
// the writer's rename replaces. A leased name can suggest a candidate but can
// neither prove identity nor exclude a retargeted alias.
func (p configPathProbe) matches(path string) configPublication {
	writer, base := filepath.Dir(path), filepath.Base(path)
	candidates := configCandidates(base)
	matches := make(configPublication)
	if candidates == nil {
		return matches
	}
	if p.statPath == nil {
		p.statPath = wsstate.StatPath
	}
	if p.goos == "" {
		p.goos = runtime.GOOS
	}
	target := p.directoryID(writer)
	hint, verified := p.writerHint(writer, target, candidates)
	source := &configWriter{writer, hint, candidates[writer], candidates[hint]}
	for dir, d := range candidates {
		if d.snapshot == nil {
			continue
		}
		id := target
		if dir != writer && !(verified && dir == hint) {
			// Always probe known aliases, even during their lease. If a missing
			// canonical directory appears as a symlink, its parent watch or
			// fallback revalidation discovers it. A previously direct canonical
			// directory replaced by a symlink reports removal/rename through its
			// direct watch (failed, recovery); the next read revalidates it.
			// Probing every missing or unrelated direct directory here would add
			// a stat per unrelated optional config to each mutation.
			if d.canonicalDir != "" && !p.watchNameEqual(d.canonicalDir, hint) &&
				(target == (wsstate.FileID{}) || d.watchedID != target) {
				continue
			}
			stamp, err := p.statPath(dir)
			// A missing alias cannot name an existing writer directory. Avoid
			// resolving its ancestors, but keep the fallback for other errors.
			if d.canonicalDir == "" && target != (wsstate.FileID{}) && os.IsNotExist(err) {
				continue
			}
			if err != nil || stamp.ID == (wsstate.FileID{}) || target == (wsstate.FileID{}) {
				if d.canonicalDir == "" && !p.watchNameEqual(resolveCanonicalNotifyKey(notifyRawPath(dir)), hint) {
					continue
				}
				id = wsstate.FileID{} // Uncertain matches must reload.
			} else if stamp.ID != target {
				continue
			}
		}
		matches[d.key] = configMatch{configCandidate: d, writer: source, target: id}
	}
	return matches
}

// Validate the entire batch before replacing any snapshots. Updating the
// writer first would otherwise invalidate its own evidence for later aliases.
// Retain uncertain keys for own-path reload, even across the rename.
func (matches configPublication) revalidateLocked(path string) {
	base := filepath.Base(path)
	var writer *configWriter
	var stable bool
	for key, m := range matches {
		if writer == nil {
			writer = m.writer
			stable = configCandidateLocked(writer.dir, path) == writer.direct &&
				(writer.hint == writer.dir || configCandidateLocked(writer.hint, filepath.Join(writer.hint, base)) == writer.canonical)
		}
		if !stable || configCandidateLocked(filepath.Dir(key), key) != m.configCandidate ||
			(writer.direct.watchedID != (wsstate.FileID{}) && writer.direct.watchedID != m.target) ||
			(m.watchedID != (wsstate.FileID{}) && m.watchedID != m.target) {
			m.uncertain = true
			matches[key] = m
		}
	}
}

func (m configMatch) canPublish(before configMatch) bool {
	return !m.uncertain && !before.uncertain &&
		m.target != (wsstate.FileID{}) && m.target == before.target &&
		m.configCandidate == before.configCandidate && *m.writer == *before.writer
}

// Capture before the atomic rename. A later event (including an un-flocked
// editor write) must never be attributed to the writer's older payload.
func captureConfigPublication(path string) configPublication {
	return nativeConfigPathProbe().capture(path)
}

func (p configPathProbe) capture(path string) configPublication {
	path = filepath.Clean(path)
	matches := p.matches(path)
	snapshots.Lock()
	defer snapshots.Unlock()
	matches.revalidateLocked(path)
	return matches
}

func publishConfigPath(path string, raw []byte, publication configPublication) {
	nativeConfigPathProbe().publish(path, raw, publication)
}

func (p configPathProbe) publish(path string, raw []byte, publication configPublication) {
	path = filepath.Clean(path)
	wsstate.InvalidateReadCache(path)
	current := p.matches(path)
	snapshots.Lock()
	defer snapshots.Unlock()
	current.revalidateLocked(path)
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
			continue // Evicted since capture or while probing.
		}
		if d := match.directory; d != nil && d == snapshots.dirs[filepath.Dir(key)] && d.healthy.Load() && d.watchedID != match.target {
			// A missing directory can appear before its parent event arrives.
			d.rearm.Store(true)
		}
		before := publication[key]
		if !match.canPublish(before) {
			id := match.target
			if match.uncertain {
				id = wsstate.FileID{}
			}
			delete(snapshots.files, key)
			_, _ = configSnapshotWithIDLocked(key, &id)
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
	return nativeConfigPathProbe().watchNameEqual(a, b)
}

func (p configPathProbe) watchNameEqual(a, b string) bool {
	// Darwin commonly runs on case-insensitive APFS, whose events retain the
	// entry's spelling even when the caller used a different case.
	if p.goos == "darwin" {
		return strings.EqualFold(a, b)
	}
	return normalizeNotifyKey(a, p.goos) == normalizeNotifyKey(b, p.goos)
}
