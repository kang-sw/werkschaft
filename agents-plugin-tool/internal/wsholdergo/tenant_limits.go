package wsholdergo

// These bounds apply to retained metadata, independently of the sharing index.
// Boot highwater and credential floors are never evicted: admitting beyond the
// outer bounds fails closed for the remaining lifetime of this Core.
const (
	maxTenantBoots        = 128
	maxTenantFloors       = 128 // per boot
	maxTenantResidents    = maxShardBuckets * maxShardsPerKey
	tenantReplayWindow    = 1024
	maxTenantKeyBytes     = 1024 // per harness, slot or profile
	maxTenantFilterBytes  = 4 << 10
	maxTenantSessionBytes = 16 << 10
	// Eight live slots bound reservation residency even before Spawn. Reserve
	// this headroom permanently so expiry/drain need no separate byte ledger.
	tenantReservationHeadroom = 8 * (maxTenantSessionBytes + 2*maxTenantFilterBytes + 512)
)

func validateTenantKey(harness, slot string, profile *string) error {
	if harness == "" {
		return bad("harness is required")
	}
	if len(harness) > maxTenantKeyBytes || len(slot) > maxTenantKeyBytes ||
		(profile != nil && len(*profile) > maxTenantKeyBytes) {
		return bad("shard key fields must not exceed 1024 bytes")
	}
	return nil
}

func validateTenantLaunch(o ShardLaunchOptions) error {
	if err := validateTenantKey(o.Harness, o.Slot, &o.Profile); err != nil {
		return err
	}
	if len(o.RingSkip) > maxTenantFilterBytes || len(o.RingPulse) > maxTenantFilterBytes {
		return bad("shard output filters must not exceed 4 KiB")
	}
	return nil
}
