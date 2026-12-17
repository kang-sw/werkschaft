package wsholder

import "errors"

// ErrShardCloseExpired means the virtual close deadline actually fired while
// disposal was unconfirmed. It does not release capacity or prove disposal;
// callers may gracefully drain the shard, preserving its healthy siblings.
var ErrShardCloseExpired = errors.New("shard session close expired")

// ShardKey identifies a sharing boundary within one daemon boot. Profile
// fingerprints the resolved command, account home and shared environment.
// A credential refresh fences every profile for that harness and slot.
type ShardKey struct {
	Harness, Slot, Profile string
	CredGen                uint64
}

// ShardHost is optional. LaunchShard reserves a virtual child for the
// ordinary Spawn, Input, Stop and recovery paths. DrainShards fences older
// credentials without interrupting active children.
type ShardHost interface {
	LaunchShard(LaunchSpec, ShardKey) (string, error)
	DrainShards(harness, slot string, credGen uint64)
}
