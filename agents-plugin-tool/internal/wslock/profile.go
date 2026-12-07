package wslock

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// LaneProfile reserves resource controls for later waves. Wave 1 is exclusive.
type LaneProfile struct {
	MaxConcurrent int             `json:"max_concurrent"`
	MaxCores      json.RawMessage `json:"max_cores,omitempty"`
	Priority      json.RawMessage `json:"priority,omitempty"`
}
type Profile struct {
	Lanes map[string]LaneProfile `json:"lanes"`
}

// ProfilePath resolves the per-PC profile from the OS user home, never HOME or
// USERPROFILE. It does not create or read the file.
func ProfilePath() (string, error) {
	home, err := anchoredHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".werkschaft", "sys_lock_profile.json"), nil
}

// LoadProfile reads a type-5, operator-managed configuration blob once per
// controller launch. Unknown fields are intentionally ignored for compatibility.
func LoadProfile(path string) (p Profile, notice string) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Profile{}, ""
	}
	if err != nil {
		return Profile{}, fmt.Sprintf("wslock: cannot read lane profile: %v; using exclusive defaults", err)
	}
	if err = json.Unmarshal(data, &p); err != nil {
		return Profile{}, fmt.Sprintf("wslock: invalid lane profile: %v; using exclusive defaults", err)
	}
	return p, ""
}

// Effective always returns one slot. Resource controls are reserved; requests
// for additional concurrency or max_cores produce a non-fatal notice.
func (p Profile) Effective(lane string) (maxConcurrent int, notice string) {
	normalized, err := NormalizeLane(lane)
	if err != nil {
		return 1, err.Error()
	}
	// Inspect all equivalent spellings, so case aliases cannot hide a request.
	keys := make([]string, 0, len(p.Lanes))
	for key := range p.Lanes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		candidate, err := NormalizeLane(key)
		if err != nil || candidate != normalized {
			continue
		}
		entry := p.Lanes[key]
		if entry.MaxConcurrent > 1 || len(entry.MaxCores) != 0 {
			return 1, fmt.Sprintf("wslock: lane %q requests reserved resource controls; Wave 1 uses max_concurrent=1", normalized)
		}
	}
	return 1, ""
}
