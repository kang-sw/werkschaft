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
	if err == nil && childID[:16] != o.CandidateInstanceID[:16] {
		err = malformedReply("shard_launch returned a child from another daemon boot")
	}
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
	var raw json.RawMessage
	if err := c.call(ctx, request{Op: "shard_drain", ShardDrain: &o}, &raw, true); err != nil {
		return err
	}
	m, err := decodeJSONObject(raw, "shard_drain reply")
	if err != nil || len(m) != 0 {
		return uncertain("outcome_unknown", "shard_drain reply must be an empty object", "")
	}
	return nil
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
		if e, ok := err.(*Error); ok && e.Code == "malformed" {
			return ShardInventory{}, malformedReply("invalid control envelope")
		}
		return ShardInventory{}, err
	}
	v, err := decodeShardInventory(raw)
	if err == nil {
		err = validateShardInventoryPage(v, o)
	}
	if err != nil {
		return ShardInventory{}, err
	}
	return v, nil
}

func isShardControl(op string) bool {
	return op == "shard_launch" || op == "shard_drain" || op == "shard_inventory"
}

// shardReply is shared by the normal and EOF-raced receive paths. Only shard
// controls use strict envelopes; existing v1 calls retain their decoding rules.
func (c *Client) shardReply(req request, rep clientReply, result any, mutation bool) (uint64, error) {
	m, err := decodeJSONObject(rep.raw, "control reply")
	if err != nil {
		return 0, err
	}
	var ok *bool
	if err := json.Unmarshal(m["ok"], &ok); err != nil || ok == nil {
		return 0, malformedReply("control reply requires boolean ok")
	}
	if *ok {
		if _, present := m["error"]; present {
			return 0, malformedReply("successful control reply contains error")
		}
		if len(rep.Result) == 0 || isJSONNull(rep.Result) {
			return 0, malformedReply("successful control reply requires result")
		}
		if result != nil {
			if err := json.Unmarshal(rep.Result, result); err != nil {
				return 0, malformedReply("invalid control result")
			}
		}
		return rep.streamOrder, nil
	}
	if _, present := m["result"]; present {
		return 0, malformedReply("failed control reply contains result")
	}
	errorMap, err := decodeJSONObject(m["error"], "control error")
	if err != nil {
		return 0, err
	}
	code, err := decodeRequiredString(errorMap, "code", "control error")
	if err != nil || code == "" {
		return 0, malformedReply("control error requires nonempty code")
	}
	message, err := decodeRequiredString(errorMap, "message", "control error")
	if err != nil || message == "" {
		return 0, malformedReply("control error requires nonempty message")
	}
	if err := rejectNullFields(errorMap, "pre_admission", "uncertain", "child_id"); err != nil {
		return 0, malformedReply("control error contains null fields")
	}
	if rep.Error == nil || (rep.Error.PreAdmission && rep.Error.Uncertain) {
		return 0, malformedReply("inconsistent control error")
	}
	if mutation && !rep.Error.PreAdmission && !rep.Error.Uncertain {
		return 0, uncertain("outcome_unknown", "control error does not prove pre-admission refusal", req.ChildID)
	}
	return 0, rep.Error
}
