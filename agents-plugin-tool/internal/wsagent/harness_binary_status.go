package wsagent

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
)

// Discovery still runs through the resolver on every read so its input keys,
// TTL and non-cacheable PATH rules remain authoritative. Only the expensive
// read-only projection is memoized; launch and save validation stay live.
var binaryStatuses = &harnessBinaryStatusCache{now: time.Now}

type harnessBinaryStatusKey struct {
	resolver   *wsexec.HarnessResolver
	name       string
	override   string
	discovery  string
	generation uint64
	windows    bool
}

type harnessBinaryStatusEntry struct {
	status     wsdashboard.HarnessBinaryStatus
	identities []string // aligned with status.DiscoveredBinaries
	selected   string
	expires    time.Time
}

type harnessBinaryStatusCache struct {
	mu     sync.Mutex
	epoch  uint64
	values map[harnessBinaryStatusKey]harnessBinaryStatusEntry
	now    func() time.Time
}

func (c *harnessBinaryStatusCache) invalidate() {
	c.mu.Lock()
	c.epoch++
	clear(c.values)
	c.mu.Unlock()
}

func (c *harnessBinaryStatusCache) generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epoch
}

func (c *harnessBinaryStatusCache) get(key harnessBinaryStatusKey, epoch uint64, now time.Time) (harnessBinaryStatusEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.values[key]
	return entry, ok && c.epoch == epoch && now.Before(entry.expires)
}

func (c *harnessBinaryStatusCache) put(key harnessBinaryStatusKey, epoch uint64, entry harnessBinaryStatusEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch != epoch {
		return
	}
	if c.values == nil || len(c.values) >= 64 {
		c.values = make(map[harnessBinaryStatusKey]harnessBinaryStatusEntry)
	}
	c.values[key] = entry
}

func harnessBinaryStatusInputs(resolver *wsexec.HarnessResolver, discovery wsexec.DiscoverResult) string {
	var key strings.Builder
	key.WriteString(discovery.Resolved.Path)
	key.WriteByte(0)
	key.WriteString(string(discovery.Resolved.Source))
	shim := func(path string) bool {
		ext := strings.ToLower(filepath.Ext(path))
		return ext == ".cmd" || ext == ".bat"
	}
	hasShim := shim(discovery.Resolved.Path)
	for _, candidate := range discovery.Candidates {
		key.WriteByte(0)
		key.WriteString(candidate.Path)
		key.WriteByte(0)
		key.WriteString(string(candidate.Source))
		key.WriteByte(0)
		key.WriteString(strconv.FormatBool(candidate.Recommended))
		hasShim = hasShim || shim(candidate.Path)
	}
	if hostWindows && hasShim {
		// The CLI discovery can be unchanged while the shim's fallback Node
		// changes with PATH, Registry Path, or expanded environment inputs.
		// Let the resolver track those inputs even on projection cache hits.
		node, err := resolver.ResolveNode(nil)
		key.WriteByte(0)
		key.WriteString(node.Path)
		key.WriteByte(0)
		key.WriteString(string(node.Source))
		if err != nil {
			key.WriteByte(0)
			key.WriteString(err.Error())
		}
	}
	return key.String()
}

func harnessBinaryStatus(name string, reg BackendRegistration, cfg wsconfig.Options, versions *harnessVersions) wsdashboard.HarnessBinaryStatus {
	cache, resolver := binaryStatuses, harnessBinaryResolver
	// Capture before any I/O: neither a slow fill nor a hit extends the lease,
	// and invalidation during config, discovery or projection rejects the fill.
	now, epoch := cache.now(), cache.generation()
	generation := binaryGeneration.Load()
	override := configuredHarnessBinary(cfg, reg.Binary.ConfigKey)
	discovery := resolver.Discover(wsexec.HarnessOptions{Command: name, Override: override, Directories: reg.Binary.Directories})
	key := harnessBinaryStatusKey{
		resolver: resolver, name: name, override: override,
		discovery:  harnessBinaryStatusInputs(resolver, discovery),
		generation: generation, windows: hostWindows,
	}
	entry, hit := cache.get(key, epoch, now)
	if !hit {
		entry = prepareHarnessBinaryStatus(name, override, resolver, discovery)
		entry.expires = now.Add(wsexec.DefaultHarnessCacheTTL)
		cache.put(key, epoch, entry)
	}

	// Reports and explicit probes can arrive while projection metadata is
	// cached (including Rescan's own first status read). Never cache versions
	// or lend the cached candidate slice to a caller.
	status := entry.status
	status.DiscoveredBinaries = slices.Clone(status.DiscoveredBinaries)
	seen := versions.get(name)
	binaryVersions.Lock()
	defer binaryVersions.Unlock()
	versionFor := func(identity string) string {
		if identity != "" && seen.Binary == identity && seen.Version != "" {
			return seen.Version
		}
		return binaryVersions.values[identity]
	}
	for i := range status.DiscoveredBinaries {
		status.DiscoveredBinaries[i].Version = versionFor(entry.identities[i])
	}
	if status.BinaryPath != "" {
		status.Version = versionFor(entry.selected)
	}
	return status
}

func prepareHarnessBinaryStatus(name, override string, resolver *wsexec.HarnessResolver, discovery wsexec.DiscoverResult) harnessBinaryStatusEntry {
	res := discovery.Resolved
	if override != "" && validateHarnessBinaryOverrideFor(override, nil, resolver) != nil {
		res.Path, res.Source = "", wsexec.BinarySourceMissingOverride
	}
	entry := harnessBinaryStatusEntry{
		status: wsdashboard.HarnessBinaryStatus{
			ConfiguredOverride: override, BinaryPath: res.Path, BinarySource: string(res.Source),
			DiscoveredBinaries: make([]wsdashboard.HarnessBinaryCandidate, 0, len(discovery.Candidates)),
		},
		identities: make([]string, 0, len(discovery.Candidates)),
	}
	// Reuse command parsing and fingerprints when the winner is also a
	// discovered candidate. All file work is outside the cache mutex.
	identities := make(map[string]string, len(discovery.Candidates)+1)
	identity := func(path string) string {
		if v, ok := identities[path]; ok {
			return v
		}
		prog, pre, err := harnessCommandFor(path, name, nil, resolver)
		v := ""
		if err == nil {
			v = harnessBinaryFingerprint(prog, pre)
		} else if path == res.Path {
			entry.status.BinaryError = err.Error()
		}
		identities[path] = v
		return v
	}
	if res.Path != "" {
		entry.selected = identity(res.Path)
	}
	for _, candidate := range discovery.Candidates {
		entry.identities = append(entry.identities, identity(candidate.Path))
		entry.status.DiscoveredBinaries = append(entry.status.DiscoveredBinaries, wsdashboard.HarnessBinaryCandidate{
			Path: candidate.Path, Source: string(candidate.Source), Recommended: candidate.Recommended,
		})
	}
	return entry
}
