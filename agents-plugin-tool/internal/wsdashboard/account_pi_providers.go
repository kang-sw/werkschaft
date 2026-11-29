package wsdashboard

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"sort"
	"sync"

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
	mu    sync.Mutex
	m     map[string][]wscred.PiSlotProvider
	reads int // cold disk reads, for tests
}

var piSlotProviders piSlotProvidersCache

const piSlotProvidersCacheMax = 128

func (c *piSlotProvidersCache) key(dir string) string { return filepath.Clean(dir) }

// get returns a copy of the slot's stored providers (with catalog display names).
func (c *piSlotProvidersCache) get(dir string) []wscred.PiSlotProvider {
	if dir == "" {
		return nil
	}
	k := c.key(dir)
	c.mu.Lock()
	list, ok := c.m[k]
	c.mu.Unlock()
	if !ok {
		var err error
		list, err = wscred.ReadPiSlotProviders(dir)
		if err != nil {
			return nil // unreadable: not cached, retried on the next call
		}
		for i := range list {
			if info := piCatalogByID[list[i].ID]; info != nil {
				list[i].Name = info.Name
			}
		}
		c.mu.Lock()
		c.reads++
		if c.m == nil || len(c.m) >= piSlotProvidersCacheMax {
			c.m = map[string][]wscred.PiSlotProvider{}
		}
		c.m[k] = list
		c.mu.Unlock()
	}
	return append([]wscred.PiSlotProvider(nil), list...)
}

// invalidate forgets one slot's list so the next get re-reads auth.json.
func (c *piSlotProvidersCache) invalidate(dir string) {
	if dir == "" {
		return
	}
	c.mu.Lock()
	delete(c.m, c.key(dir))
	c.mu.Unlock()
}

// invalidateAll forgets every slot (slot add/remove, runtime changes).
func (c *piSlotProvidersCache) invalidateAll() {
	c.mu.Lock()
	c.m = nil
	c.mu.Unlock()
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

// piSlotsWithProviders returns the pi-rpc slot views with the non-secret
// stored-provider summary attached.
func (d *Daemon) piSlotsWithProviders() []wscred.AccountSlotView {
	if d.accountSlots == nil {
		return nil
	}
	views := d.accountSlots.Slots(piRPCHarnessName)
	for i := range views {
		if dir, ok := d.piSlotDir(views[i].ID); ok {
			views[i].PiProviders = piSlotProviders.get(dir)
		}
	}
	return views
}
