package wsdashboard

import (
	_ "embed"
	"encoding/json"
	"os"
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

// piSlotProvidersCache memoizes ReadPiSlotProviders per auth.json, validated by
// a stat of (mtime, size) so a status build costs one stat per slot and a read
// only after the file actually changed. It holds no secret material.
type piSlotProvidersCache struct {
	mu sync.Mutex
	m  map[string]piSlotProvidersEntry
}

type piSlotProvidersEntry struct {
	mod  time.Time
	size int64
	list []wscred.PiSlotProvider
}

var piSlotProviders piSlotProvidersCache

const piSlotProvidersCacheMax = 128

func (c *piSlotProvidersCache) get(dir string) []wscred.PiSlotProvider {
	if dir == "" {
		return nil
	}
	path := filepath.Join(dir, "auth.json")
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		c.mu.Lock()
		delete(c.m, path)
		c.mu.Unlock()
		return nil
	}
	c.mu.Lock()
	if e, ok := c.m[path]; ok && e.size == info.Size() && e.mod.Equal(info.ModTime()) {
		list := append([]wscred.PiSlotProvider(nil), e.list...)
		c.mu.Unlock()
		return list
	}
	c.mu.Unlock()
	list, err := wscred.ReadPiSlotProviders(dir)
	if err != nil {
		return nil
	}
	c.mu.Lock()
	if c.m == nil || len(c.m) >= piSlotProvidersCacheMax {
		c.m = map[string]piSlotProvidersEntry{}
	}
	c.m[path] = piSlotProvidersEntry{mod: info.ModTime(), size: info.Size(), list: list}
	c.mu.Unlock()
	return append([]wscred.PiSlotProvider(nil), list...)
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
