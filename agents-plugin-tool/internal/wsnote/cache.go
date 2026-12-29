package wsnote

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// ReadPaths resolves note stores without Ensure's directory/metadata writes.
// Callers retain these paths rather than resolve the Git identity on each open.
// An empty root resolves only the machine layer (matching ComputeIn); layer
// resolution failures are collected independently so surviving layers stay usable.
func ReadPaths(root string, config wsconfig.Options, state wsstate.Options) (map[Layer]string, error) {
	paths := map[Layer]string{}
	var errs []error
	if machine, err := MachinePath(config); err != nil {
		errs = append(errs, err)
	} else {
		paths[LayerMachine] = machine
	}
	if root != "" {
		paths[LayerRepo] = RepoDir(root)
		if layout, _, _, err := wsstate.NewManager(state).Resolve(root); err != nil {
			errs = append(errs, err)
		} else {
			paths[LayerClone] = filepath.Join(layout.SharedDir, "notes.json")
			paths[LayerWorktree] = filepath.Join(layout.WorktreeDir, "notes.json")
		}
	}
	return paths, errors.Join(errs...)
}

// Cache is the daemon's memory-only presentation store. There is no timer:
// files load once, explicit refresh rereads, and only a repo drawer-open checks
// directory-entry fingerprints. Writers publish their already-read committed
// records under the same entry lock, never by rereading the note files.
type Cache struct {
	mu       sync.Mutex
	entries  map[string]*cacheEntry
	contexts map[string]readContext
	paths    map[string]map[Layer]string
	// Test seams count actual layer reads independently from metadata checks.
	loadFile func(string) (map[string]Record, error)
	loadRepo func(string) (map[string]Record, error)
}

type readContext struct {
	Root   string
	Config wsconfig.Options
	State  wsstate.Options
}

// Bind retains an authenticated session's caller environment in memory. The
// dashboard must not substitute the daemon's stores for a hosted caller's.
func (c *Cache) Bind(id, root string, config wsconfig.Options, state wsstate.Options) {
	if c == nil {
		return
	}
	context := readContext{root, config, state}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.contexts == nil {
		c.contexts = map[string]readContext{}
	}
	if old, ok := c.contexts[id]; ok && reflect.DeepEqual(old, context) {
		return
	}
	c.contexts[id] = context
	delete(c.paths, id)
}

// Paths resolves once per session store identity, outside the cache lock.
func (c *Cache) Paths(id, root string, refresh bool) (map[Layer]string, error) {
	c.mu.Lock()
	context, bound := c.contexts[id]
	if !bound || context.Root != root {
		context = readContext{Root: root}
		if c.contexts == nil {
			c.contexts = map[string]readContext{}
		}
		c.contexts[id] = context
		delete(c.paths, id)
	}
	if paths := c.paths[id]; paths != nil && !refresh {
		c.mu.Unlock()
		return paths, nil
	}
	c.mu.Unlock()
	paths, err := ReadPaths(root, context.Config, context.State)
	c.mu.Lock()
	if reflect.DeepEqual(c.contexts[id], context) {
		if c.paths == nil {
			c.paths = map[string]map[Layer]string{}
		}
		c.paths[id] = paths
	}
	c.mu.Unlock()
	return paths, err
}

// PathsFor resolves and caches layer paths keyed by root plus a fingerprint of
// config and state, so spawns on the same root with different options keep
// independent cached paths without evicting each other or leaking per-child IDs.
func (c *Cache) PathsFor(root string, config wsconfig.Options, state wsstate.Options, refresh bool) (map[Layer]string, error) {
	if c == nil {
		return ReadPaths(root, config, state)
	}
	stateCopy := wsstate.Options{
		CacheHome: state.CacheHome,
		Env:       append([]string(nil), state.Env...),
	}
	id := optionsContextID(root, config, stateCopy)
	c.Bind(id, root, config, stateCopy)
	return c.Paths(id, root, refresh)
}

func optionsContextID(root string, config wsconfig.Options, state wsstate.Options) string {
	h := sha256.New()
	writeStr := func(s string) {
		var lenBuf [8]byte
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(s)))
		h.Write(lenBuf[:])
		h.Write([]byte(s))
	}
	writeStr(root)
	writeStr(config.CacheHome)
	writeStr(config.ConfigHome)
	writeStr(config.RepoRoot)
	writeStr(state.CacheHome)
	var envLen [8]byte
	binary.LittleEndian.PutUint64(envLen[:], uint64(len(state.Env)))
	h.Write(envLen[:])
	for _, kv := range state.Env {
		writeStr(kv)
	}
	return "worker-notes:" + hex.EncodeToString(h.Sum(nil))
}

// SetLoaders replaces the file and repo load functions used by Read on cache
// misses, primarily so tests outside package wsnote can count layer reads.
// Passing nil for either function restores the default loader.
func (c *Cache) SetLoaders(loadFile, loadRepo func(string) (map[string]Record, error)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadFile = loadFile
	c.loadRepo = loadRepo
}

type noteStamp struct {
	Size int64
	Mod  int64
}
type cacheEntry struct {
	mu      sync.Mutex
	ready   bool
	records map[string]Record
	stamps  map[string]noteStamp
}

func NewCache() *Cache { return &Cache{} }

func (c *Cache) entry(path string) *cacheEntry {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*cacheEntry{}
	}
	if c.entries[path] == nil {
		c.entries[path] = &cacheEntry{}
	}
	return c.entries[path]
}

func lockCache(caches []*Cache, path string) (*cacheEntry, func()) {
	if len(caches) == 0 || caches[0] == nil {
		return nil, func() {}
	}
	e := caches[0].entry(path)
	e.mu.Lock()
	return e, e.mu.Unlock
}

func (e *cacheEntry) replace(records map[string]Record) {
	if e == nil {
		return
	}
	e.records, e.ready = records, true
}

func (e *cacheEntry) putRepo(dir string, rec Record) {
	if e == nil || !e.ready {
		return
	}
	e.records[rec.Key] = rec
	name := repoKeyFilename(rec.Key)
	if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
		e.stamps[name] = noteStamp{info.Size(), info.ModTime().UnixNano()}
	}
}

func (e *cacheEntry) eraseRepo(key string) {
	if e == nil || !e.ready {
		return
	}
	delete(e.records, key)
	delete(e.stamps, repoKeyFilename(key))
}

func repoFingerprint(dir string) (map[string]noteStamp, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]noteStamp{}, nil
	}
	if err != nil {
		return nil, err
	}
	stamps := map[string]noteStamp{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		stamps[entry.Name()] = noteStamp{info.Size(), info.ModTime().UnixNano()}
	}
	return stamps, nil
}

func (c *Cache) entryAndLoaders(path string) (*cacheEntry, func(string) (map[string]Record, error), func(string) (map[string]Record, error)) {
	if c == nil {
		return nil, nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*cacheEntry{}
	}
	if c.entries[path] == nil {
		c.entries[path] = &cacheEntry{}
	}
	return c.entries[path], c.loadFile, c.loadRepo
}

// Read runs off the interactive request path. For repo, even an in-place file
// edit changes its directory fingerprint; local-layer files are never statted
// on ordinary opens. force is only the explicit refresh action.
func (c *Cache) Read(path string, repo, force bool) ([]Record, error) {
	e, loadFile, loadRepo := c.entryAndLoaders(path)
	e.mu.Lock()
	defer e.mu.Unlock()
	var stamps map[string]noteStamp
	if repo {
		var err error
		stamps, err = repoFingerprint(path)
		if err != nil {
			return nil, err
		}
	}
	if !e.ready || force || (repo && !reflect.DeepEqual(stamps, e.stamps)) {
		load := loadFile
		if load == nil {
			load = Load
		}
		if repo {
			load = loadRepo
			if load == nil {
				load = RepoLoad
			}
		}
		records, err := load(path)
		if err != nil {
			return nil, err
		}
		e.replace(records)
		e.stamps = stamps
	}
	out := make([]Record, 0, len(e.records))
	for _, rec := range e.records {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return CompareRecords(out[i], out[j]) })
	return out, nil
}

// WorkerNotesBlock renders the "# Worker Notes" block for a spawned child's
// root by reading visible notes flagged expose_to_workers from cache without
// forcing a re-read of local layer files. Machine notes render first in
// CompareRecords order, followed by worktree, clone, and repo notes merged in
// one CompareRecords order, all with bodies (no tiering). Zero matching notes
// returns "". Resolution or read failures degrade to surviving layers and are
// returned joined so the caller can log them without failing the spawn.
// machineOnly retains exposed machine notes and the ordinary overflow warning.
func WorkerNotesBlock(cache *Cache, root string, config wsconfig.Options, state wsstate.Options, machineOnly ...bool) (string, error) {
	if cache == nil {
		return "", nil
	}
	paths, pathErr := cache.PathsFor(root, config, state, false)
	var errs []error
	if pathErr != nil {
		errs = append(errs, pathErr)
	}

	var machine, rest []layeredRecord
	readLayer := func(layer Layer, dest *[]layeredRecord) {
		path := paths[layer]
		if path == "" {
			return
		}
		records, err := cache.Read(path, layer == LayerRepo, false)
		if err != nil {
			errs = append(errs, fmt.Errorf("read %s notes: %w", layer, err))
			return
		}
		for _, rec := range records {
			if rec.Visible && rec.ExposeToWorkers {
				*dest = append(*dest, layeredRecord{Record: rec, Layer: layer})
			}
		}
	}

	readLayer(LayerMachine, &machine)
	readLayer(LayerWorktree, &rest)
	readLayer(LayerClone, &rest)
	readLayer(LayerRepo, &rest)

	if len(machine) == 0 && len(rest) == 0 {
		return "", errors.Join(errs...)
	}
	sort.SliceStable(rest, func(i, j int) bool {
		return CompareRecords(rest[i].Record, rest[j].Record)
	})

	lines, hidden := boundedWorkerNotes(rest)
	narrow := len(machineOnly) > 0 && machineOnly[0]
	if narrow && len(machine) == 0 && hidden == 0 {
		return "", errors.Join(errs...)
	}
	var sb strings.Builder
	sb.WriteString("# Worker Notes\n")
	sb.WriteString("Binding operating rules exposed to spawned workers. An agent you spawn receives this block too.\n")
	for _, note := range machine {
		fmt.Fprintf(&sb, "- [%s] %s: %s\n", note.Layer, note.Key, note.Value)
	}
	if !narrow {
		sb.WriteString(lines)
	}
	if hidden > 0 {
		fmt.Fprintf(&sb, "+%d more — call ws/note.query\n", hidden)
	}
	return strings.TrimRight(sb.String(), "\n"), errors.Join(errs...)
}
