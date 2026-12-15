package wslock

import "time"

// Elastic slot tiers recorded on held lock records.
const (
	TierBase    = "base"
	TierElastic = "elastic"
)

// Elastic profile defaults applied when a field is omitted from the lane's
// elastic block in sys_lock_profile.json.
const (
	DefaultElasticMinFreeCPUPct       = 40.0
	DefaultElasticMinFreeRAMGB        = 16.0
	DefaultElasticSampleWindowSec     = 10.0
	DefaultElasticCooldownSec         = 20.0
	DefaultElasticNiceStep            = 2
	DefaultElasticWinBaseCPUWeight    = 8
	DefaultElasticWinElasticCPUWeight = 2
	DefaultElasticWinBurstCPUPct      = 85.0
	DefaultElasticWinBurstHardCapPct  = 25
)

// MaxElasticDurationSec caps elastic.sample_window_sec and elastic.cooldown_sec
// (one day) so the seconds-to-time.Duration conversion cannot overflow into a
// negative duration that would silently disable the window or the cooldown.
const MaxElasticDurationSec = 86400.0

// ElasticProfile is the optional per-lane elastic block of
// sys_lock_profile.json. Pointer fields distinguish an omitted field (default)
// from an explicit zero. Old binaries ignore the whole block and enforce
// max_concurrent only.
type ElasticProfile struct {
	MaxSlots            int      `json:"max_slots"`
	MinFreeCPUPct       *float64 `json:"min_free_cpu_pct,omitempty"`
	MinFreeRAMGB        *float64 `json:"min_free_ram_gb,omitempty"`
	SampleWindowSec     *float64 `json:"sample_window_sec,omitempty"`
	CooldownSec         *float64 `json:"cooldown_sec,omitempty"`
	NiceStep            *int     `json:"nice_step,omitempty"`
	WinBaseCPUWeight    *int     `json:"win_base_cpu_weight,omitempty"`
	WinElasticCPUWeight *int     `json:"win_elastic_cpu_weight,omitempty"`
	WinBurstCPUPct      *float64 `json:"win_burst_cpu_pct,omitempty"`
	WinBurstHardCapPct  *int     `json:"win_burst_hard_cap_pct,omitempty"`
}

// EffectiveElastic is a lane's clamped elastic configuration. A nil
// *EffectiveElastic means static capacity: the block is absent, or max_slots
// does not exceed max_concurrent.
//
// Admission contract (AcquireWithOptions with AcquireOptions.Elastic set):
//   - Base rule: a non-exclusive waiter with active+ahead < BaseSlots claims
//     the lowest free slot with no guard evaluation.
//   - Guard path: otherwise only the queue head (ahead == 0) with
//     active < MaxSlots may claim, and only when the host window is warm (two
//     ok samples spanning >= 500ms after the sampler's discarded baseline),
//     now-max(active acquired_at) >= Cooldown, rolling free CPU >=
//     MinFreeCPUPct and rolling free RAM >= MinFreeRAMGB GiB. Any telemetry
//     failure fails closed to the base rule.
//   - Every held publication carries acquired_at (Unix ms, Options.Clock) and
//     tier (TierBase when slot < BaseSlots, else TierElastic) in the same
//     record write. At every gate scan a guard-path claim, even on a base
//     slot, withdraws if any other held claim (including a tentative one)
//     is within Cooldown. Records without acquired_at count as past cooldown.
//   - Exclusive requests claim slots 0..MaxSlots-1 and never use the guard.
type EffectiveElastic struct {
	MaxSlots            int
	MinFreeCPUPct       float64
	MinFreeRAMGB        float64
	SampleWindow        time.Duration
	Cooldown            time.Duration
	NiceStep            int
	WinBaseCPUWeight    int
	WinElasticCPUWeight int
	WinBurstCPUPct      float64
	WinBurstHardCapPct  int
}

// Capacity returns the lane's lock capacity: max_slots for an elastic lane
// (3291), otherwise max_concurrent.
func (c EffectiveConfig) Capacity() int {
	if c.Elastic != nil && c.Elastic.MaxSlots > c.MaxConcurrent {
		return c.Elastic.MaxSlots
	}
	return c.MaxConcurrent
}

// SlotNice returns the entry-time Unix nice target for a payload admitted on
// slot: min(19, Nice + slot*NiceStep) on elastic lanes, otherwise Nice.
// Windows ignores the value (Job Object QoS governs priority there).
func (c EffectiveConfig) SlotNice(slot int) int {
	if c.Elastic == nil || c.Elastic.NiceStep <= 0 || slot <= 0 {
		return c.Nice
	}
	n := c.Nice + slot*c.Elastic.NiceStep
	if n > maxLaneNice || n < c.Nice {
		return maxLaneNice
	}
	return n
}
