package wsholdergo

import (
	"encoding/json"
	"io"
)

// FeatureMultiTenantShards advertises the three shard operations on Core v1.
const FeatureMultiTenantShards = "multi_tenant_shards"

// ShardAdapterFactory creates an independent starter per tenant. The shared
// adapter process runs in neutralDir. Session working directories travel in
// the individual spawn requests.
type ShardAdapterFactory func(adapter, neutralDir string, diagnostics io.Writer) (ShardStarter, error)

// ShardKey is scoped to one daemon boot. Inventory always includes all fields.
type ShardKey struct {
	Harness string `json:"harness"`
	Slot    string `json:"slot"`
	Profile string `json:"profile"`
	CredGen uint64 `json:"cred_gen"`
}

// ShardLaunchOptions reserves a child. Its returned ID may belong to an
// existing tenant, so callers must use the returned ID for Spawn and recovery.
type ShardLaunchOptions struct {
	ShardKey
	CandidateInstanceID string          `json:"candidate_instance_id"`
	Session             json.RawMessage `json:"session,omitempty"`
	RingBytes           int             `json:"ring_bytes,omitempty"`
	RingCeilingBytes    int             `json:"ring_ceiling_bytes,omitempty"`
	RingSkip            string          `json:"ring_skip,omitempty"`
	RingPulse           string          `json:"ring_pulse,omitempty"`
	ExitCopy            string          `json:"exit_copy,omitempty"`
}

// ShardDrainOptions selects exactly one slot. A nil Profile covers all its
// profiles. Only a positive CredGen raises the boot's credential floor.
type ShardDrainOptions struct {
	DaemonBootNonce string  `json:"daemon_boot_nonce"`
	Harness         string  `json:"harness"`
	Slot            string  `json:"slot,omitempty"`
	Profile         *string `json:"profile,omitempty"`
	CredGen         uint64  `json:"cred_gen,omitempty"`
}

// ShardInventoryOptions uses nil for omitted filters. After is an exclusive
// tenant/child position and does not pin a snapshot across calls.
type ShardInventoryOptions struct {
	ListOptions
	DaemonBootNonce *string `json:"daemon_boot_nonce,omitempty"`
	Harness         *string `json:"harness,omitempty"`
	Slot            *string `json:"slot,omitempty"`
	Profile         *string `json:"profile,omitempty"`
	CredGen         *uint64 `json:"cred_gen,omitempty"`
}

type ShardTenant struct {
	TenantID string   `json:"tenant_id"`
	Key      ShardKey `json:"key"`
	State    string   `json:"state"`
	Children []Status `json:"children"`
}

type ShardInventory struct {
	Tenants []ShardTenant `json:"tenants"`
	Next    string        `json:"next"`
	State   string        `json:"state"`
}
