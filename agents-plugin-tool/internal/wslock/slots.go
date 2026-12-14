package wslock

import "fmt"

const (
	PriorityNormal          = "normal"
	PriorityUser            = "user"
	normalTicketBase uint64 = 1_000_000_000_000
)

// AcquireOptions describes this contender's view of the operator-managed lane.
type AcquireOptions struct {
	// Capacity is the lane's slot count; for an elastic lane it is
	// Elastic.MaxSlots (EffectiveConfig.Capacity).
	Capacity  int
	Exclusive bool
	Priority  string
	// Owner groups queued work for fair admission. Empty preserves FIFO order.
	Owner string
	// Elastic enables guard-path admission above BaseSlots up to Capacity.
	// Nil keeps static admission.
	Elastic *EffectiveElastic
	// BaseSlots is the guaranteed base (max_concurrent). Ignored when Elastic
	// is nil; normalized to 1..Capacity, and Elastic is dropped when
	// BaseSlots >= Capacity.
	BaseSlots int
}

func (o AcquireOptions) normalized() (AcquireOptions, error) {
	if o.Capacity < 1 {
		o.Capacity = 1
	}
	if o.Capacity > MaxLaneSlots {
		o.Capacity = MaxLaneSlots
	}
	if o.Priority == "" {
		o.Priority = PriorityNormal
	}
	if o.Priority != PriorityNormal && o.Priority != PriorityUser {
		return o, fmt.Errorf("wslock: invalid priority %q", o.Priority)
	}
	if o.Elastic == nil {
		o.BaseSlots = o.Capacity
	} else {
		o.BaseSlots = max(1, min(o.BaseSlots, o.Capacity))
		if o.BaseSlots >= o.Capacity {
			o.Elastic = nil
		}
	}
	return o, nil
}

type slotMeta struct {
	Legacy    bool
	Slot      int
	Slots     []int
	Exclusive bool
	Priority  string
	Owner     string
	Capacity  int
	// AcquiredAt is the held record's acquired_at (Unix ms); 0 on waiting and
	// legacy records.
	AcquiredAt int64
	Tier       string
}

func fullSlotMask(capacity int) uint64 {
	if capacity == 64 {
		return ^uint64(0)
	}
	return uint64(1)<<uint(capacity) - 1
}

func slotsMask(slots []int, capacity int) uint64 {
	var mask uint64
	for _, slot := range slots {
		if slot >= 0 && slot < capacity {
			mask |= uint64(1) << uint(slot)
		}
	}
	return mask
}

// laneOccupancy counts even slots outside a shrunken capacity.
// Missing slot metadata cannot authorize gate progression.
type laneOccupancy struct {
	mask                 uint64
	count                int
	ahead                int
	unknown              bool
	smallerMask          uint64
	smallerCount         int
	smallerUnknown       bool
	maxAcquiredAt        int64
	smallerMaxAcquiredAt int64
}

func (o *laneOccupancy) addHeld(meta slotMeta, capacity int, smaller bool) {
	// Zero is legacy/past cooldown; heartbeat mtimes never participate.
	o.maxAcquiredAt = max(o.maxAcquiredAt, meta.AcquiredAt)
	if smaller {
		o.smallerMaxAcquiredAt = max(o.smallerMaxAcquiredAt, meta.AcquiredAt)
	}
	if meta.Legacy || meta.Exclusive {
		o.mask |= fullSlotMask(capacity)
		o.count += capacity
	} else if len(meta.Slots) == 0 {
		o.count++
		o.unknown = true
	} else {
		o.count += len(meta.Slots)
		o.mask |= slotsMask(meta.Slots, capacity)
	}
	if smaller {
		if meta.Legacy || meta.Exclusive {
			o.smallerMask |= fullSlotMask(capacity)
			o.smallerCount += capacity
		} else if len(meta.Slots) == 0 {
			o.smallerUnknown = true
			o.smallerCount++
		} else {
			o.smallerMask |= slotsMask(meta.Slots, capacity)
			o.smallerCount += len(meta.Slots)
		}
	}
}

// A lower-ticket holder on an unrelated slot must not cause both colliding
// contenders to withdraw together. Only the lower conflicting claim wins.
func (o laneOccupancy) conflictsWithSmaller(slots []int, capacity int, exclusive bool) bool {
	return o.smallerUnknown || o.smallerMask&slotsMask(slots, capacity) != 0 ||
		(exclusive || len(slots)+o.count > capacity) && o.smallerCount > 0
}

func (o laneOccupancy) conflicts(slots []int, capacity int, exclusive bool) bool {
	return o.unknown || len(slots)+o.count > capacity ||
		o.mask&slotsMask(slots, capacity) != 0 || exclusive && o.count > 0
}
