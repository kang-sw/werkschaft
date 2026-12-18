package wsholdergo

import (
	"context"
	"encoding/json"
)

func (c *Client) requireMultiTenantShards() error {
	if !c.Supports(FeatureMultiTenantShards) {
		return refusal("unsupported_feature", "holder does not support "+FeatureMultiTenantShards)
	}
	return nil
}

// ShardLaunch reserves a child under an existing or newly allocated tenant and
// returns the actual qualified child identity. A lost or malformed reply is
// reported as uncertain; callers must not replay the launch as a fresh one.
func (c *Client) ShardLaunch(ctx context.Context, o ShardLaunchOptions) (string, error) {
	if err := c.requireMultiTenantShards(); err != nil {
		return "", err
	}
	if err := validateShardLaunchOptions(o); err != nil {
		return "", err
	}
	var raw json.RawMessage
	if err := c.call(ctx, request{Op: "shard_launch", ShardLaunch: &o}, &raw, true); err != nil {
		return "", err
	}
	childID, err := decodeShardLaunchResult(raw)
	if err != nil {
		return "", uncertain("outcome_unknown", "shard_launch reply is uncertain: "+err.Error(), "")
	}
	return childID, nil
}

// ShardDrain drains matching tenants for one daemon boot nonce without
// detaching active children. A lost or cancelled reply is uncertain.
func (c *Client) ShardDrain(ctx context.Context, o ShardDrainOptions) error {
	if err := c.requireMultiTenantShards(); err != nil {
		return err
	}
	if err := validateShardDrainOptions(o); err != nil {
		return err
	}
	return c.call(ctx, request{Op: "shard_drain", ShardDrain: &o}, nil, true)
}

// ShardInventory lists tenant membership. A missing or malformed inventory
// result is an error, never an empty complete inventory.
func (c *Client) ShardInventory(ctx context.Context, o ShardInventoryOptions) (ShardInventory, error) {
	if err := c.requireMultiTenantShards(); err != nil {
		return ShardInventory{}, err
	}
	if err := validateShardInventoryOptions(o); err != nil {
		return ShardInventory{}, err
	}
	var raw json.RawMessage
	if err := c.call(ctx, request{Op: "shard_inventory", ShardInventory: &o}, &raw, false); err != nil {
		return ShardInventory{}, err
	}
	return decodeShardInventory(raw)
}
