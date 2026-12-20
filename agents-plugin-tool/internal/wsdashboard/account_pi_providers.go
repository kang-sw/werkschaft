package wsdashboard

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// pi_providers.json is the built-in provider catalog of the pinned Pi runtime
// (Pi v1.5.2: 43 providers, 42 with an API-key flow, 9 with an OAuth flow). It
// is parsed once at init; request handlers read memory only.
//
//go:embed pi_providers.json
var piProvidersJSON []byte

type piProviderOAuth struct {
	Name         string `json:"name"`
	LoginLabel   string `json:"login_label,omitempty"`
	Subscription bool   `json:"subscription,omitempty"`
}

type piProviderAPIKey struct {
	Name string `json:"name"`
}

type piProviderInfo struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	OAuth  *piProviderOAuth  `json:"oauth,omitempty"`
	APIKey *piProviderAPIKey `json:"api_key,omitempty"`
}

type piProviderCatalog struct {
	Version   string           `json:"version"`
	Providers []piProviderInfo `json:"providers"`
}

var (
	piCatalog     piProviderCatalog
	piCatalogByID map[string]*piProviderInfo
)

func init() {
	if err := json.Unmarshal(piProvidersJSON, &piCatalog); err != nil {
		panic("wsdashboard: invalid embedded pi_providers.json: " + err.Error())
	}
	sort.Slice(piCatalog.Providers, func(i, j int) bool { return piCatalog.Providers[i].ID < piCatalog.Providers[j].ID })
	piCatalogByID = make(map[string]*piProviderInfo, len(piCatalog.Providers))
	for i := range piCatalog.Providers {
		piCatalogByID[piCatalog.Providers[i].ID] = &piCatalog.Providers[i]
	}
}

// supports reports whether the provider offers the login method
// ("oauth" or "api_key").
func (p *piProviderInfo) supports(method string) bool {
	switch method {
	case "oauth":
		return p.OAuth != nil
	case "api_key":
		return p.APIKey != nil
	}
	return false
}

// piSlotProvidersCache is a memory-first summary of the providers stored in each
// slot's auth.json (Performance Rule 4: status builds do no disk I/O). A slot is
// read from disk once on its first (cold) get; afterwards the in-memory list is
// authoritative until a state transition invalidates it: native login/logout
// completion, PTY login completion, slot add/remove and opening the picker.
// Edits made outside the dashboard therefore show up at the next of those
// events, not on every poll. It holds no secret material.
type piSlotProvidersCache struct {
	mu        sync.Mutex
	m         map[string]wscred.PiSlotSnapshot
	reads     int    // cold disk reads, for tests
	epoch     uint64 // increments on every invalidation
	listeners map[uint64]func()
	nextID    uint64
}

var piSlotProviders piSlotProvidersCache

const piSlotProvidersCacheMax = 128

func (c *piSlotProvidersCache) key(dir string) string { return filepath.Clean(dir) }

func piSlotSnapshotWithNames(snap wscred.PiSlotSnapshot) wscred.PiSlotSnapshot {
	out := snap
	out.Providers = append([]wscred.PiSlotProvider(nil), snap.Providers...)
	for i := range out.Providers {
		if info := piCatalogByID[out.Providers[i].ID]; info != nil {
			out.Providers[i].Name = info.Name
		}
	}
	return out
}

// snapshot loads one slot's provider list and literal OpenRouter fingerprint
// once per cache generation. Unreadable files are not cached, and a miss whose
// generation changes while reading is discarded instead of resurrecting an
// invalidated credential.
func (c *piSlotProvidersCache) snapshot(dir string) (wscred.PiSlotSnapshot, bool) {
	if dir == "" {
		return wscred.PiSlotSnapshot{}, false
	}
	k := c.key(dir)
	c.mu.Lock()
	snap, ok := c.m[k]
	epoch := c.epoch
	c.mu.Unlock()
	if ok {
		return snap, true
	}
	raw, err := wscred.ReadPiSlotSnapshot(dir)
	if err != nil {
		return wscred.PiSlotSnapshot{}, false
	}
	snap = piSlotSnapshotWithNames(raw)
	c.mu.Lock()
	c.reads++
	if c.epoch != epoch {
		c.mu.Unlock()
		return wscred.PiSlotSnapshot{}, false
	}
	if c.m == nil || len(c.m) >= piSlotProvidersCacheMax {
		c.m = map[string]wscred.PiSlotSnapshot{}
	}
	c.m[k] = snap
	c.mu.Unlock()
	return snap, true
}

// peekWithEpoch returns a cached snapshot together with the cache generation it
// was read under, so callers can reject probe state that predates an invalidation.
func (c *piSlotProvidersCache) peekWithEpoch(dir string) (wscred.PiSlotSnapshot, bool, uint64) {
	if dir == "" {
		return wscred.PiSlotSnapshot{}, false, 0
	}
	c.mu.Lock()
	snap, ok := c.m[c.key(dir)]
	epoch := c.epoch
	c.mu.Unlock()
	return snap, ok, epoch
}

// primeAtEpoch stores an already-read fresh snapshot only when the cache
// generation is still the one the snapshot was read under. A concurrent
// invalidation discards the stale snapshot instead of resurrecting it.
func (c *piSlotProvidersCache) primeAtEpoch(dir string, snap wscred.PiSlotSnapshot, epoch uint64) bool {
	if dir == "" {
		return false
	}
	snap = piSlotSnapshotWithNames(snap)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch != epoch {
		return false
	}
	if c.m == nil || len(c.m) >= piSlotProvidersCacheMax {
		c.m = map[string]wscred.PiSlotSnapshot{}
	}
	c.m[c.key(dir)] = snap
	return true
}

// get returns a copy of the slot's stored providers (with catalog display names).
func (c *piSlotProvidersCache) get(dir string) []wscred.PiSlotProvider {
	snap, ok := c.snapshot(dir)
	if !ok {
		return nil
	}
	return append([]wscred.PiSlotProvider(nil), snap.Providers...)
}

func (c *piSlotProvidersCache) currentEpoch() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epoch
}

// addListener registers a non-blocking invalidation notification callback and
// returns an unregister function.
func (c *piSlotProvidersCache) addListener(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	c.mu.Lock()
	if c.listeners == nil {
		c.listeners = map[uint64]func(){}
	}
	c.nextID++
	id := c.nextID
	c.listeners[id] = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		delete(c.listeners, id)
		c.mu.Unlock()
	}
}

func (c *piSlotProvidersCache) notifyLocked() []func() {
	if len(c.listeners) == 0 {
		return nil
	}
	out := make([]func(), 0, len(c.listeners))
	for _, fn := range c.listeners {
		out = append(out, fn)
	}
	return out
}

// invalidate forgets one slot's list so the next get re-reads auth.json.
func (c *piSlotProvidersCache) invalidate(dir string) {
	if dir == "" {
		return
	}
	c.mu.Lock()
	delete(c.m, c.key(dir))
	c.epoch++
	listeners := c.notifyLocked()
	c.mu.Unlock()
	for _, fn := range listeners {
		fn()
	}
}

// invalidateAll forgets every slot (slot add/remove, runtime changes).
func (c *piSlotProvidersCache) invalidateAll() {
	c.mu.Lock()
	c.m = nil
	c.epoch++
	listeners := c.notifyLocked()
	c.mu.Unlock()
	for _, fn := range listeners {
		fn()
	}
}

func (c *piSlotProvidersCache) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

// piSlotDir resolves the credential directory of a pi-rpc slot without
// creating it: the implicit default slot maps to the Pi home, others to the
// registry's config dir.
func (d *Daemon) piSlotDir(slotID string) (string, bool) {
	slotID = wscred.NormalizeAccountSlotID(slotID)
	if slotID == wscred.DefaultAccountSlotID {
		explicitHome := d.home
		if d.planUsage != nil && d.planUsage.explicitHome != "" {
			explicitHome = d.planUsage.explicitHome
		}
		dir := wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{Harness: piRPCHarnessName, ExplicitHome: explicitHome})
		return dir, dir != ""
	}
	if d.accountSlots == nil {
		return "", false
	}
	slot, ok := d.accountSlots.ResolveSlot(piRPCHarnessName, slotID)
	if !ok || slot.ConfigDir == "" {
		return "", false
	}
	return slot.ConfigDir, true
}

func normalizeActivePiOpenRouterSlot(reg *wscred.AccountSlotRegistry) (string, bool) {
	if reg == nil {
		return "", false
	}
	if active, _ := reg.ActiveSlotState(piRPCHarnessName); active != "" {
		return wscred.NormalizeAccountSlotID(active), true
	}
	return "", false
}

func activePiOpenRouterSlotFor(reg *wscred.AccountSlotRegistry) string {
	if active, ok := normalizeActivePiOpenRouterSlot(reg); ok {
		return active
	}
	return wscred.DefaultAccountSlotID
}

func (d *Daemon) activePiOpenRouterSlot() string {
	if d == nil {
		return wscred.DefaultAccountSlotID
	}
	if active, ok := normalizeActivePiOpenRouterSlot(d.accountSlots); ok {
		return active
	}
	if d.planUsage != nil {
		return activePiOpenRouterSlotFor(d.planUsage.accountSlots)
	}
	return wscred.DefaultAccountSlotID
}

func (d *Daemon) piOpenRouterDiscovery() piOpenRouterDiscovery {
	if d == nil {
		return piOpenRouterDiscovery{}
	}
	ids := []string{wscred.DefaultAccountSlotID}
	if d.accountSlots != nil {
		views := d.accountSlots.Slots(piRPCHarnessName)
		if len(views) > 0 {
			ids = ids[:0]
			for _, v := range views {
				ids = append(ids, v.ID)
			}
		}
	}
	sort.Strings(ids)
	seen := map[string]bool{}
	var out piOpenRouterDiscovery
	for _, id := range ids {
		id = wscred.NormalizeAccountSlotID(id)
		if seen[id] {
			continue
		}
		seen[id] = true
		if dir, ok := d.piSlotDir(id); ok && dir != "" {
			out.slots = append(out.slots, piOpenRouterSlotTarget{slotID: id, dir: dir})
		}
	}
	return out
}

// piSlotsWithProviders returns the pi-rpc slot views with the non-secret
// stored-provider summary attached.
func (d *Daemon) piSlotsWithProviders() []wscred.AccountSlotView {
	if d.accountSlots == nil {
		return nil
	}
	views := d.accountSlots.Slots(piRPCHarnessName)
	for i := range views {
		dir, ok := d.piSlotDir(views[i].ID)
		if !ok {
			continue
		}
		snap, ok := piSlotProviders.snapshot(dir)
		if !ok {
			views[i].PiProviders = nil
			continue
		}
		list := append([]wscred.PiSlotProvider(nil), snap.Providers...)
		// The cached snapshot carries the OAuth expiry, so warm reads
		// re-evaluate eligibility at the current clock with no file I/O:
		// an elapsed/malformed expiry (or empty literal) keeps the provider
		// present with an unverified summary instead of a stale live one.
		hasProvider := piSnapshotHasOpenRouterProvider(snap)
		now := time.Now()
		if d.planUsage != nil {
			now = d.planUsage.nowTime()
		}
		var summary *wscred.PiOpenRouterSummary
		if hasProvider {
			if piSnapshotOpenRouterEligible(snap, now) {
				summary = d.piOpenRouterSummaryForFingerprint(snap.Fingerprint, true)
			} else {
				summary = &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
			}
		}
		for j := range list {
			if list[j].ID == string(wscred.ProviderOpenRouter) {
				list[j].OpenRouter = clonePiOpenRouterSummary(summary)
			}
		}
		views[i].PiProviders = list
	}
	return views
}
