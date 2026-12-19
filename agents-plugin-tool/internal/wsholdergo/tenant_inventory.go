package wsholdergo

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

const shardInventoryFrameBudget = MaxFrameBytes / 2

// shardInventory returns a position-paginated view of the Core-owned tenants.
// The shared lifecycle lock is held while statuses are copied so a page never
// combines a tenant's metadata with a child from a later lifecycle state.
func (s *Service) shardInventory(o ShardInventoryOptions) (ShardInventory, error) {
	if err := validateShardInventoryOptions(o); err != nil {
		return ShardInventory{}, err
	}
	if o.Limit == 0 {
		o.Limit = 128
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if holderKind(s.endpoint.Kind) != holderCore {
		return ShardInventory{}, refusal("identity", "shard inventory requires Core holder")
	}
	s.ensureTenantMapsLocked()

	afterTenant, afterChild, err := parseShardCursor(o.After)
	if err != nil {
		return ShardInventory{}, err
	}
	ids := make([]string, 0, len(s.tenants))
	for id, entry := range s.tenants {
		if entry == nil || entry.service == nil || entry.id != id {
			return ShardInventory{}, uncertain("inventory_incomplete", "shard inventory tenant service is inconsistent", "")
		}
		if boot, _, err := parseTenantInstanceID(id); err != nil || boot != entry.boot {
			return ShardInventory{}, uncertain("inventory_incomplete", "shard inventory tenant identity is inconsistent", "")
		}
		if afterTenant != "" && id < afterTenant {
			continue
		}
		if o.DaemonBootNonce != nil && entry.boot != *o.DaemonBootNonce {
			continue
		}
		if o.Harness != nil && entry.key.Harness != *o.Harness {
			continue
		}
		if o.Slot != nil && entry.key.Slot != *o.Slot {
			continue
		}
		if o.Profile != nil && entry.key.Profile != *o.Profile {
			continue
		}
		if o.CredGen != nil && entry.key.CredGen != *o.CredGen {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)

	// The fixed framing and top-level state are counted before admitting rows.
	// Reserve the largest valid cursor because next is only known after a row
	// has been rejected by the limit or frame budget.
	stateJSON, _ := json.Marshal(s.state)
	maxCursor, _ := json.Marshal(strings.Repeat("f", 32) + "/" + strings.Repeat("f", 32) + ":" + strconv.FormatUint(^uint64(0), 10))
	baseBytes := len(`{"tenants":[`) + len(`],"next":`) + len(maxCursor) + len(`,"state":`) + len(stateJSON) + len(`}`)
	result := ShardInventory{Tenants: []ShardTenant{}, State: s.state}
	used := baseBytes
	lastTenant, lastChild := "", ""
	rowCount := 0
	for _, id := range ids {
		entry := s.tenants[id]
		childIDs := make([]string, 0, len(entry.service.children))
		for childID, child := range entry.service.children {
			if child == nil || child.id != childID || !parseQualifiedShardChild(id, childID) {
				return ShardInventory{}, uncertain("inventory_incomplete", "shard inventory child is inconsistent", childID)
			}
			if id == afterTenant && childID <= afterChild {
				continue
			}
			childIDs = append(childIDs, childID)
		}
		sort.Strings(childIDs)
		if len(childIDs) == 0 && (len(entry.service.children) != 0 || id <= afterTenant) {
			continue
		}

		metadata := shardTenantMetadata(entry)
		metadataBytes := len(metadata) - len(`]}`)
		if metadataBytes < 0 {
			return ShardInventory{}, refusal("capacity", "shard inventory metadata is invalid")
		}
		row := ShardTenant{TenantID: id, Key: entry.key, State: entry.service.tenantStateLocked(), Children: []Status{}}
		if len(childIDs) == 0 {
			rowCost := metadataBytes + len(`]}`)
			if len(result.Tenants) > 0 {
				rowCost++
			}
			if rowCount >= o.Limit || used+rowCost > shardInventoryFrameBudget {
				if lastTenant == "" {
					return ShardInventory{}, refusal("capacity", "shard inventory row exceeds frame budget")
				}
				result.Next = lastTenant + "/" + lastChild
				break
			}
			result.Tenants = append(result.Tenants, row)
			used += rowCost
			rowCount++
			lastTenant, lastChild = id, ""
			continue
		}

		for childIndex, childID := range childIDs {
			if rowCount >= o.Limit {
				result.Next = lastTenant + "/" + lastChild
				break
			}
			child := entry.service.children[childID]
			status := entry.service.statusLocked(child)
			statusJSON, err := json.Marshal(status)
			if err != nil {
				return ShardInventory{}, refusal("capacity", "shard inventory child encoding failed")
			}
			rowCost := len(statusJSON) + 1
			if childIndex == 0 || len(result.Tenants) == 0 || result.Tenants[len(result.Tenants)-1].TenantID != id {
				// The metadata and object/children closing bytes are emitted once
				// for each page-local tenant row.
				rowCost = metadataBytes + len(statusJSON) + len(`]}`)
				if len(result.Tenants) > 0 {
					rowCost++
				}
			}
			if used+rowCost > shardInventoryFrameBudget {
				if lastTenant == "" {
					return ShardInventory{}, refusal("capacity", "shard inventory row exceeds frame budget")
				}
				result.Next = lastTenant + "/" + lastChild
				break
			}
			if len(result.Tenants) == 0 || result.Tenants[len(result.Tenants)-1].TenantID != id {
				result.Tenants = append(result.Tenants, row)
			}
			result.Tenants[len(result.Tenants)-1].Children = append(result.Tenants[len(result.Tenants)-1].Children, status)
			used += rowCost
			rowCount++
			lastTenant, lastChild = id, childID
		}
		if result.Next != "" {
			break
		}
	}
	return result, nil
}

// shardTenantMetadata encodes the tenant envelope once. Its children array is
// replaced by the caller with incrementally encoded statuses.
func shardTenantMetadata(entry *tenantEntry) []byte {
	row := struct {
		TenantID string   `json:"tenant_id"`
		Key      ShardKey `json:"key"`
		State    string   `json:"state"`
		Children []Status `json:"children"`
	}{TenantID: entry.id, Key: entry.key, State: entry.service.tenantStateLocked(), Children: []Status{}}
	b, _ := json.Marshal(row)
	return b
}
