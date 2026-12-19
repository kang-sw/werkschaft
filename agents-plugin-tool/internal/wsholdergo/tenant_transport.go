package wsholdergo

import "strings"

// childServiceLocked resolves only child operations. Global operations always
// use the physical connection's service, regardless of any supplied child_id.
// Tenant services share the Core mutex and keep events on the Core connection.
func (s *Service) childServiceLocked(id string) *Service {
	prefix, _, ok := strings.Cut(id, ":")
	if ok && prefix != s.endpoint.ID {
		if entry := s.tenants[prefix]; entry != nil {
			return entry.service
		}
	}
	return s
}

func (c *serverConn) dispatchShard(r request) bool {
	switch r.Op {
	case "shard_launch", "shard_drain", "shard_inventory":
	default:
		return false
	}
	if err := r.shardValidation(); err != nil {
		c.send(r.RequestID, nil, err, nil)
		return true
	}
	s := c.s
	if holderKind(s.endpoint.Kind) != holderCore || s.opts.ShardAdapters == nil {
		c.send(r.RequestID, nil, refusal("unsupported_operation", "holder does not support multi-tenant shards"), nil)
		return true
	}
	switch r.Op {
	case "shard_launch":
		id, err := s.shardLaunchOnConnection(*r.ShardLaunch, c, r.RequestID)
		c.send(r.RequestID, map[string]string{"child_id": id}, err, nil)
	case "shard_drain":
		err := s.shardDrain(*r.ShardDrain)
		c.send(r.RequestID, struct{}{}, err, nil)
	case "shard_inventory":
		v, err := s.shardInventory(*r.ShardInventory)
		c.send(r.RequestID, v, err, nil)
	}
	return true
}
