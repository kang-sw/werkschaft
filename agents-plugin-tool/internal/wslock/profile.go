package wslock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	// MaxLaneSlots is the maximum number of concurrent slots a lane profile may
	// configure (matching 64-bit slot bitmasks).
	MaxLaneSlots = 64

	// CPUAffinityAuto confines locked Windows workloads to hybrid P-cores when
	// detected, silently omitting affinity on homogeneous CPUs.
	CPUAffinityAuto = "auto"
	// CPUAffinityPCores forces a hybrid P-core affinity attempt on Windows and
	// emits a notice when P-core affinity is unavailable.
	CPUAffinityPCores = "p_cores"
	// CPUAffinityAll disables automatic hybrid P-core affinity confinement.
	CPUAffinityAll = "all"

	maxLaneNice = 19
)

// defaultLaneNice preserves Windows QoS while leaving Unix payload priority unchanged.
func defaultLaneNice(goos string) int {
	if goos == "windows" {
		return 10
	}
	return 0
}

// LaneProfile configures per-lane concurrency, OS QoS, and Windows JobObject
// breakaway behavior. Reserved controls (max_cores, priority) are parsed so
// notices can be emitted without failing profile load.
type LaneProfile struct {
	MaxConcurrent int             `json:"max_concurrent"`
	CPUAffinity   string          `json:"cpu_affinity,omitempty"`
	Nice          *int            `json:"nice,omitempty"`
	JobBreakaway  bool            `json:"job_breakaway,omitempty"`
	MaxCores      json.RawMessage `json:"max_cores,omitempty"`
	Priority      json.RawMessage `json:"priority,omitempty"`
	// Elastic optionally expands admission above max_concurrent (the
	// guaranteed base) up to elastic.max_slots under host headroom guards.
	Elastic *ElasticProfile `json:"elastic,omitempty"`
}

// EffectiveConfig is the normalized, validated lane configuration resolved from
// a Profile for one lane.
type EffectiveConfig struct {
	MaxConcurrent int
	CPUAffinity   string
	Nice          int
	JobBreakaway  bool
	// Elastic is nil for static lanes; see EffectiveElastic.
	Elastic *EffectiveElastic
}

type Profile struct {
	Lanes map[string]LaneProfile `json:"lanes"`
}

// DeclaredLane is one lane's declared lock capacity as a host's profile
// resolves it: Capacity is EffectiveConfig.Capacity() (elastic.max_slots for an
// elastic lane, else max_concurrent) and BaseCapacity is max_concurrent for an
// elastic lane only (zero, and omitted on the wire, for a static lane).
type DeclaredLane struct {
	// CapacityKnown is nil for legacy workers; false explicitly rejects fallback capacity.
	CapacityKnown *bool `json:"capacity_known,omitempty"`
	Capacity      int   `json:"capacity"`
	BaseCapacity  int   `json:"base_capacity,omitempty"`
}

// DeclaredLanes resolves every lane the profile declares plus the built-in
// "default" lane, keyed by canonical (NormalizeLane) name. It is the single
// source of lane canonicalization and the Capacity()/base rule shared by the
// local Locks view and the remote declared-lane relay. Names that fail
// normalization are skipped; equivalent spellings collapse onto one entry.
func (p Profile) DeclaredLanes() map[string]DeclaredLane {
	out := map[string]DeclaredLane{}
	add := func(lane string) {
		if _, ok := out[lane]; ok {
			return
		}
		cfg, _ := p.EffectiveLane(lane)
		d := DeclaredLane{Capacity: cfg.Capacity()}
		if cfg.Elastic != nil {
			d.BaseCapacity = cfg.MaxConcurrent
		}
		out[lane] = d
	}
	add("default")
	for name := range p.Lanes {
		if norm, err := NormalizeLane(name); err == nil {
			add(norm)
		}
	}
	return out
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

func hasReservedControl(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// EffectiveLane resolves the normalized concurrency, OS QoS, and Windows
// JobObject breakaway settings for lane, returning any aggregated validation
// or reserved-field notice.
func (p Profile) EffectiveLane(lane string) (cfg EffectiveConfig, notice string) {
	cfg = EffectiveConfig{
		MaxConcurrent: 1,
		CPUAffinity:   CPUAffinityAuto,
		Nice:          defaultLaneNice(runtime.GOOS),
		JobBreakaway:  false,
	}
	normalized, err := NormalizeLane(lane)
	if err != nil {
		return cfg, err.Error()
	}
	// Inspect all equivalent spellings in deterministic order so case aliases
	// cannot silently shadow a configuration or reserved-control notice.
	keys := make([]string, 0, len(p.Lanes))
	for key := range p.Lanes {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var notices []string
	reservedNoticed := false
	for _, key := range keys {
		candidate, err := NormalizeLane(key)
		if err != nil || candidate != normalized {
			continue
		}
		entry := p.Lanes[key]
		switch {
		case entry.MaxConcurrent < 0:
			cfg.MaxConcurrent = 1
			notices = append(notices, fmt.Sprintf("wslock: lane %q max_concurrent=%d is invalid; clamping to 1", normalized, entry.MaxConcurrent))
		case entry.MaxConcurrent > MaxLaneSlots:
			cfg.MaxConcurrent = MaxLaneSlots
			notices = append(notices, fmt.Sprintf("wslock: lane %q max_concurrent=%d exceeds cap %d; clamping to %d", normalized, entry.MaxConcurrent, MaxLaneSlots, MaxLaneSlots))
		case entry.MaxConcurrent > 0:
			cfg.MaxConcurrent = entry.MaxConcurrent
		}

		cfg.Elastic = nil
		if e := entry.Elastic; e != nil {
			clampInt := func(field string, value, low, high int) int {
				if value < low {
					notices = append(notices, fmt.Sprintf("wslock: lane %q elastic.%s=%d is below %d; clamping to %d", normalized, field, value, low, low))
					return low
				}
				if value > high {
					notices = append(notices, fmt.Sprintf("wslock: lane %q elastic.%s=%d exceeds %d; clamping to %d", normalized, field, value, high, high))
					return high
				}
				return value
			}
			intValue := func(field string, ptr *int, fallback, low, high int) int {
				if ptr == nil {
					return fallback
				}
				return clampInt(field, *ptr, low, high)
			}
			floatValue := func(field string, ptr *float64, fallback, low, high float64) float64 {
				if ptr == nil {
					return fallback
				}
				value := *ptr
				if value < low {
					notices = append(notices, fmt.Sprintf("wslock: lane %q elastic.%s=%g is below %g; clamping to %g", normalized, field, value, low, low))
					return low
				}
				if value > high {
					notices = append(notices, fmt.Sprintf("wslock: lane %q elastic.%s=%g exceeds %g; clamping to %g", normalized, field, value, high, high))
					return high
				}
				return value
			}
			window := DefaultElasticSampleWindowSec
			if e.SampleWindowSec != nil {
				window = *e.SampleWindowSec
				if window <= 0 {
					notices = append(notices, fmt.Sprintf("wslock: lane %q elastic.sample_window_sec=%g is invalid; clamping to %g", normalized, window, DefaultElasticSampleWindowSec))
					window = DefaultElasticSampleWindowSec
				} else if minimum := (2 * elasticSampleInterval).Seconds(); window < minimum {
					notices = append(notices, fmt.Sprintf("wslock: lane %q elastic.sample_window_sec=%g is below %g; clamping to %g", normalized, window, minimum, minimum))
					window = minimum
				} else if window > MaxElasticDurationSec {
					notices = append(notices, fmt.Sprintf("wslock: lane %q elastic.sample_window_sec=%g exceeds %g; clamping to %g", normalized, window, MaxElasticDurationSec, MaxElasticDurationSec))
					window = MaxElasticDurationSec
				}
			}
			elastic := &EffectiveElastic{
				MaxSlots:            clampInt("max_slots", e.MaxSlots, cfg.MaxConcurrent, MaxLaneSlots),
				MinFreeCPUPct:       floatValue("min_free_cpu_pct", e.MinFreeCPUPct, DefaultElasticMinFreeCPUPct, 0, 100),
				MinFreeRAMGB:        floatValue("min_free_ram_gb", e.MinFreeRAMGB, DefaultElasticMinFreeRAMGB, 0, math.Inf(1)),
				SampleWindow:        time.Duration(window * float64(time.Second)),
				Cooldown:            time.Duration(floatValue("cooldown_sec", e.CooldownSec, DefaultElasticCooldownSec, 0, MaxElasticDurationSec) * float64(time.Second)),
				NiceStep:            intValue("nice_step", e.NiceStep, DefaultElasticNiceStep, 0, 19),
				WinBaseCPUWeight:    intValue("win_base_cpu_weight", e.WinBaseCPUWeight, DefaultElasticWinBaseCPUWeight, 1, 9),
				WinElasticCPUWeight: intValue("win_elastic_cpu_weight", e.WinElasticCPUWeight, DefaultElasticWinElasticCPUWeight, 1, 9),
				WinBurstCPUPct:      floatValue("win_burst_cpu_pct", e.WinBurstCPUPct, DefaultElasticWinBurstCPUPct, 1, 100),
				WinBurstHardCapPct:  intValue("win_burst_hard_cap_pct", e.WinBurstHardCapPct, DefaultElasticWinBurstHardCapPct, 1, 100),
			}
			if elastic.MaxSlots > cfg.MaxConcurrent {
				cfg.Elastic = elastic
			}
		}

		if entry.CPUAffinity != "" {
			switch entry.CPUAffinity {
			case CPUAffinityAuto, CPUAffinityPCores, CPUAffinityAll:
				cfg.CPUAffinity = entry.CPUAffinity
			default:
				cfg.CPUAffinity = CPUAffinityAuto
				notices = append(notices, fmt.Sprintf("wslock: lane %q cpu_affinity=%q is invalid; clamping to %q", normalized, entry.CPUAffinity, CPUAffinityAuto))
			}
		}

		if entry.Nice != nil {
			n := *entry.Nice
			switch {
			case n < 0:
				cfg.Nice = 0
				notices = append(notices, fmt.Sprintf("wslock: lane %q nice=%d is below 0; clamping to 0", normalized, n))
			case n > maxLaneNice:
				cfg.Nice = maxLaneNice
				notices = append(notices, fmt.Sprintf("wslock: lane %q nice=%d exceeds %d; clamping to %d", normalized, n, maxLaneNice, maxLaneNice))
			default:
				cfg.Nice = n
			}
		}

		if entry.JobBreakaway {
			cfg.JobBreakaway = true
		}

		if !reservedNoticed && (hasReservedControl(entry.MaxCores) || hasReservedControl(entry.Priority)) {
			reservedNoticed = true
			notices = append(notices, fmt.Sprintf("wslock: lane %q requests reserved resource controls; ignoring reserved fields", normalized))
		}
	}
	return cfg, strings.Join(notices, "; ")
}

// DefaultLane is the lane an undeclared CLI lane falls back to when the profile
// declares it.
const DefaultLane = "default"

// LaneResolution names the physical lock pool a requested lane resolves to.
type LaneResolution struct {
	// Requested is the caller's lane after NormalizeLane (verbatim up to case).
	Requested string
	// Lane is the effective pool lane: the lock directory, the capacity source,
	// and the value of every existing `lane` field (lock wake, remote state,
	// history, /api/locks). It equals Requested unless Fallback is set.
	Lane string
	// Fallback reports that Requested has no declared spelling while the
	// profile declares DefaultLane, so Lane is DefaultLane and shares its pool.
	Fallback bool
	// Config is Lane's effective configuration (EffectiveLane(Lane)).
	Config EffectiveConfig
}

// Declares reports whether the profile has a lane key whose NormalizeLane
// spelling equals lane's. Invalid lane names declare nothing.
func (p Profile) Declares(lane string) bool {
	normalized, err := NormalizeLane(lane)
	if err != nil {
		return false
	}
	for key := range p.Lanes {
		if candidate, err := NormalizeLane(key); err == nil && candidate == normalized {
			return true
		}
	}
	return false
}

// ResolveLane selects the pool for a requested lane. A lane without a declared
// spelling falls back to the declared DefaultLane's whole configuration and lock
// directory; a profile that is missing, empty, malformed, or lacks DefaultLane
// never falls back, so every lane keeps its own exclusive pool. The notice joins
// the fallback notice with Lane's validation notices.
func (p Profile) ResolveLane(lane string) (LaneResolution, string) {
	requested, err := NormalizeLane(lane)
	if err != nil {
		cfg, notice := p.EffectiveLane(lane)
		return LaneResolution{Requested: lane, Lane: lane, Config: cfg}, notice
	}
	res := LaneResolution{Requested: requested, Lane: requested}
	var notices []string
	if requested != DefaultLane && !p.Declares(requested) && p.Declares(DefaultLane) {
		res.Lane, res.Fallback = DefaultLane, true
		notices = append(notices, fmt.Sprintf("wslock: lane %q is not declared in the lane profile; using lane %q", requested, DefaultLane))
	}
	cfg, notice := p.EffectiveLane(res.Lane)
	res.Config = cfg
	if notice != "" {
		notices = append(notices, notice)
	}
	return res, strings.Join(notices, "; ")
}

// Effective resolves the effective slot concurrency and any validation notice
// for lane. Callers that also need QoS or JobObject settings should use
// EffectiveLane.
func (p Profile) Effective(lane string) (maxConcurrent int, notice string) {
	cfg, notice := p.EffectiveLane(lane)
	return cfg.MaxConcurrent, notice
}
