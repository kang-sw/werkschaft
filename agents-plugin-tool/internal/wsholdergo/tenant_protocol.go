package wsholdergo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// mergeFlatJSON copies a flat option object's encoded fields into the request
// frame. The shard control operations keep all arguments at the frame top
// level, matching the existing spawn wire shape.
func mergeFlatJSON(m map[string]json.RawMessage, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(b, &fields); err != nil {
		return err
	}
	for k, raw := range fields {
		m[k] = raw
	}
	return nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func rejectNullFields(raw map[string]json.RawMessage, fields ...string) error {
	for _, field := range fields {
		if v, ok := raw[field]; ok && isJSONNull(v) {
			return bad("%s must not be null", field)
		}
	}
	return nil
}

// decodeShardRequest completes flat shard_* frame decoding after the common
// request fields have been decoded. Explicit null fields and limit=0 are valid
// JSON but invalid arguments: keep them as a deferred validation error so the
// server can answer with the normal validation reply instead of silently
// treating them as omitted.
func decodeShardRequest(r *request, b []byte) error {
	if r.Op != "shard_launch" && r.Op != "shard_drain" && r.Op != "shard_inventory" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	switch r.Op {
	case "shard_launch":
		o := new(ShardLaunchOptions)
		if err := json.Unmarshal(b, o); err != nil {
			return err
		}
		r.ShardLaunch = o
		if err := rejectNullFields(raw, "harness", "slot", "profile", "cred_gen", "candidate_instance_id", "ring_bytes", "ring_ceiling_bytes", "ring_skip", "ring_pulse", "exit_copy"); err != nil {
			r.shardErr = err
		}
	case "shard_drain":
		o := new(ShardDrainOptions)
		if err := json.Unmarshal(b, o); err != nil {
			return err
		}
		r.ShardDrain = o
		if err := rejectNullFields(raw, "daemon_boot_nonce", "harness", "slot", "profile", "cred_gen"); err != nil {
			r.shardErr = err
		}
	case "shard_inventory":
		o := new(ShardInventoryOptions)
		if err := json.Unmarshal(b, o); err != nil {
			return err
		}
		r.ShardInventory = o
		if err := rejectNullFields(raw, "daemon_boot_nonce", "harness", "slot", "profile", "cred_gen", "after", "limit"); err != nil {
			r.shardErr = err
		} else if rawLimit, ok := raw["limit"]; ok {
			var limit int
			if err := json.Unmarshal(rawLimit, &limit); err != nil {
				return err
			}
			if limit < 1 || limit > 128 {
				r.shardErr = bad("list limit must be 1..128")
			}
		}
	}
	return nil
}

// shardValidation returns the deferred frame-shape validation error or the
// argument validation error for a flat shard control request. Non-shard
// operations return nil.
func (r request) shardValidation() error {
	if r.shardErr != nil {
		return r.shardErr
	}
	switch r.Op {
	case "shard_launch":
		if r.ShardLaunch == nil {
			return bad("shard_launch options are required")
		}
		return validateShardLaunchOptions(*r.ShardLaunch)
	case "shard_drain":
		if r.ShardDrain == nil {
			return bad("shard_drain options are required")
		}
		return validateShardDrainOptions(*r.ShardDrain)
	case "shard_inventory":
		if r.ShardInventory == nil {
			return bad("shard_inventory options are required")
		}
		return validateShardInventoryOptions(*r.ShardInventory)
	}
	return nil
}

func validateShardLaunchOptions(o ShardLaunchOptions) error {
	if o.Harness == "" {
		return bad("harness is required")
	}
	if o.CandidateInstanceID == "" {
		return bad("candidate_instance_id is required")
	}
	_, _, err := parseTenantInstanceID(o.CandidateInstanceID)
	return err
}

func validateShardDrainOptions(o ShardDrainOptions) error {
	if !validHex(o.DaemonBootNonce, 16) {
		return bad("daemon_boot_nonce must be 16 lowercase hex")
	}
	if o.Harness == "" {
		return bad("harness is required")
	}
	return nil
}

func validateShardInventoryOptions(o ShardInventoryOptions) error {
	if o.DaemonBootNonce != nil && !validHex(*o.DaemonBootNonce, 16) {
		return bad("daemon_boot_nonce must be 16 lowercase hex")
	}
	if o.Limit != 0 && (o.Limit < 1 || o.Limit > 128) {
		return bad("list limit must be 1..128")
	}
	if o.After != "" {
		if _, _, err := parseShardCursor(o.After); err != nil {
			return err
		}
	}
	return nil
}

func validDecimalAllocation(s string) bool {
	if s == "" || s[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == s
}

func parseQualifiedShardChild(tenantID, childID string) bool {
	prefix := tenantID + ":"
	if !strings.HasPrefix(childID, prefix) {
		return false
	}
	return validDecimalAllocation(strings.TrimPrefix(childID, prefix))
}

func validShardChildID(id string) bool {
	tenantID, rest, ok := strings.Cut(id, ":")
	_, _, err := parseTenantInstanceID(tenantID)
	return ok && err == nil && validDecimalAllocation(rest)
}

// parseShardCursor validates the exclusive inventory position encoded as
// <tenant_id>/<child_id>, with an empty child_id for an empty tenant.
func parseShardCursor(cursor string) (tenantID, childID string, err error) {
	if cursor == "" {
		return "", "", nil
	}
	tenantID, childID, ok := strings.Cut(cursor, "/")
	_, _, identityErr := parseTenantInstanceID(tenantID)
	if !ok || identityErr != nil || strings.Contains(childID, "/") {
		return "", "", bad("malformed shard inventory cursor")
	}
	if childID != "" && !parseQualifiedShardChild(tenantID, childID) {
		return "", "", bad("malformed shard inventory cursor")
	}
	return tenantID, childID, nil
}

func malformedReply(format string, args ...any) *Error {
	return uncertain("malformed", "invalid shard reply: "+fmt.Sprintf(format, args...), "")
}

func decodeJSONArray(raw json.RawMessage, what string) ([]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, malformedReply("%s must be an array", what)
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(trimmed, &arr); err != nil {
		return nil, malformedReply("%s must be an array", what)
	}
	if arr == nil {
		arr = []json.RawMessage{}
	}
	return arr, nil
}

func decodeRequiredString(m map[string]json.RawMessage, key, what string) (string, error) {
	raw, ok := m[key]
	if !ok || isJSONNull(raw) {
		return "", malformedReply("%s requires %s", what, key)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", malformedReply("%s has invalid %s", what, key)
	}
	return s, nil
}

func decodeRequiredUint64(m map[string]json.RawMessage, key, what string) (uint64, error) {
	raw, ok := m[key]
	if !ok || isJSONNull(raw) {
		return 0, malformedReply("%s requires %s", what, key)
	}
	var n uint64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, malformedReply("%s has invalid %s", what, key)
	}
	return n, nil
}

func decodeJSONObject(raw json.RawMessage, what string) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, malformedReply("%s must be an object", what)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &m); err != nil || m == nil {
		return nil, malformedReply("%s must be an object", what)
	}
	return m, nil
}

func validServiceState(s string) bool {
	return s == "accepting" || s == "draining" || s == "closed"
}

func validTenantState(s string) bool {
	return validServiceState(s) || s == "quarantined"
}

// UnmarshalJSON rejects missing arrays, metadata, or cursors so a partial
// inventory reply can never be mistaken for complete membership.
func (t *ShardTenant) UnmarshalJSON(b []byte) error {
	m, err := decodeJSONObject(b, "tenant")
	if err != nil {
		return err
	}
	tenantID, err := decodeRequiredString(m, "tenant_id", "tenant")
	if err != nil {
		return err
	}
	if _, _, err := parseTenantInstanceID(tenantID); err != nil {
		return malformedReply("tenant_id must have a valid nonzero incarnation")
	}
	rawKey, ok := m["key"]
	if !ok || isJSONNull(rawKey) {
		return malformedReply("tenant requires key")
	}
	keyMap, err := decodeJSONObject(rawKey, "tenant key")
	if err != nil {
		return err
	}
	harness, err := decodeRequiredString(keyMap, "harness", "tenant key")
	if err != nil {
		return err
	}
	if harness == "" {
		return malformedReply("tenant key requires nonempty harness")
	}
	slot, err := decodeRequiredString(keyMap, "slot", "tenant key")
	if err != nil {
		return err
	}
	profile, err := decodeRequiredString(keyMap, "profile", "tenant key")
	if err != nil {
		return err
	}
	credGen, err := decodeRequiredUint64(keyMap, "cred_gen", "tenant key")
	if err != nil {
		return err
	}
	state, err := decodeRequiredString(m, "state", "tenant")
	if err != nil {
		return err
	}
	if !validTenantState(state) {
		return malformedReply("invalid tenant state")
	}
	rawChildren, ok := m["children"]
	if !ok {
		return malformedReply("tenant requires children")
	}
	children, err := decodeJSONArray(rawChildren, "tenant children")
	if err != nil {
		return err
	}
	statuses := make([]Status, 0, len(children))
	for _, rawChild := range children {
		childMap, err := decodeJSONObject(rawChild, "tenant child")
		if err != nil {
			return err
		}
		childID, err := decodeRequiredString(childMap, "child_id", "tenant child")
		if err != nil {
			return err
		}
		if !parseQualifiedShardChild(tenantID, childID) {
			return malformedReply("tenant child_id is not qualified by tenant_id")
		}
		for _, field := range []string{"kind", "state", "pid", "attachment_epoch", "input_closed", "first_seq", "next_seq", "totals"} {
			if raw, ok := childMap[field]; !ok || isJSONNull(raw) {
				return malformedReply("tenant child requires %s", field)
			}
		}
		totals, err := decodeJSONObject(childMap["totals"], "tenant child totals")
		if err != nil {
			return err
		}
		for _, field := range []string{"stdout", "stderr", "combined"} {
			if _, err := decodeRequiredUint64(totals, field, "tenant child totals"); err != nil {
				return err
			}
		}
		var status Status
		if err := json.Unmarshal(rawChild, &status); err != nil {
			return malformedReply("invalid tenant child status")
		}
		statuses = append(statuses, status)
	}
	*t = ShardTenant{TenantID: tenantID, Key: ShardKey{Harness: harness, Slot: slot, Profile: profile, CredGen: credGen}, State: state, Children: statuses}
	return nil
}

// MarshalJSON keeps children as an array even when the slice is nil.
func (t ShardTenant) MarshalJSON() ([]byte, error) {
	type plain ShardTenant
	p := plain(t)
	if p.Children == nil {
		p.Children = []Status{}
	}
	return json.Marshal(p)
}

// UnmarshalJSON validates the complete shard_inventory result shape.
func (v *ShardInventory) UnmarshalJSON(b []byte) error {
	if len(b) > shardInventoryFrameBudget {
		return malformedReply("inventory exceeds frame budget")
	}
	m, err := decodeJSONObject(b, "shard_inventory reply")
	if err != nil {
		return err
	}
	rawTenants, ok := m["tenants"]
	if !ok {
		return malformedReply("shard_inventory reply requires tenants")
	}
	tenantRows, err := decodeJSONArray(rawTenants, "tenants")
	if err != nil {
		return err
	}
	next, err := decodeRequiredString(m, "next", "shard_inventory reply")
	if err != nil {
		return err
	}
	if next != "" {
		if _, _, err := parseShardCursor(next); err != nil {
			return malformedReply("invalid next cursor")
		}
	}
	state, err := decodeRequiredString(m, "state", "shard_inventory reply")
	if err != nil {
		return err
	}
	if !validServiceState(state) {
		return malformedReply("invalid service state")
	}
	tenants := make([]ShardTenant, 0, len(tenantRows))
	for _, rawTenant := range tenantRows {
		var t ShardTenant
		if err := t.UnmarshalJSON(rawTenant); err != nil {
			return err
		}
		tenants = append(tenants, t)
	}
	page := ShardInventory{Tenants: tenants, Next: next, State: state}
	if err := validateShardInventoryPage(page, ShardInventoryOptions{}); err != nil {
		return err
	}
	*v = page
	return nil
}

// MarshalJSON keeps tenants as an array even when the slice is nil.
func (v ShardInventory) MarshalJSON() ([]byte, error) {
	type plain ShardInventory
	p := plain(v)
	if p.Tenants == nil {
		p.Tenants = []ShardTenant{}
	}
	return json.Marshal(p)
}

func decodeShardInventory(raw json.RawMessage) (ShardInventory, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ShardInventory{}, malformedReply("missing shard_inventory result")
	}
	var v ShardInventory
	if err := json.Unmarshal(raw, &v); err != nil {
		if e, ok := err.(*Error); ok {
			return ShardInventory{}, e
		}
		return ShardInventory{}, malformedReply("invalid shard_inventory result")
	}
	return v, nil
}

func decodeShardLaunchResult(raw json.RawMessage) (string, error) {
	m, err := decodeJSONObject(raw, "shard_launch reply")
	if err != nil {
		return "", err
	}
	childID, err := decodeRequiredString(m, "child_id", "shard_launch reply")
	if err != nil {
		return "", err
	}
	if !validShardChildID(childID) {
		return "", malformedReply("child_id must be <tenant_id>:<allocation>")
	}
	return childID, nil
}

func validateShardInventoryPage(v ShardInventory, o ShardInventoryOptions) error {
	limit := o.Limit
	if limit == 0 {
		limit = 128
	}
	lastTenant, lastChild, err := parseShardCursor(o.After)
	if err != nil {
		return err
	}
	count := 0
	for i, tenant := range v.Tenants {
		if i > 0 && tenant.TenantID <= v.Tenants[i-1].TenantID {
			return malformedReply("tenants must be strictly sorted")
		}
		if (o.DaemonBootNonce != nil && tenant.TenantID[:16] != *o.DaemonBootNonce) ||
			(o.Harness != nil && tenant.Key.Harness != *o.Harness) ||
			(o.Slot != nil && tenant.Key.Slot != *o.Slot) ||
			(o.Profile != nil && tenant.Key.Profile != *o.Profile) ||
			(o.CredGen != nil && tenant.Key.CredGen != *o.CredGen) {
			return malformedReply("tenant does not match inventory filters")
		}
		advance := func(childID string) error {
			if tenant.TenantID < lastTenant || (tenant.TenantID == lastTenant && childID <= lastChild) {
				return malformedReply("inventory pairs must advance in strict order")
			}
			lastTenant, lastChild = tenant.TenantID, childID
			count++
			return nil
		}
		if len(tenant.Children) == 0 {
			if err := advance(""); err != nil {
				return err
			}
		}
		for _, child := range tenant.Children {
			if err := advance(child.ChildID); err != nil {
				return err
			}
		}
	}
	if count > limit {
		return malformedReply("inventory exceeds requested limit")
	}
	if v.Next != "" && (count == 0 || v.Next != lastTenant+"/"+lastChild) {
		return malformedReply("next must equal the final emitted pair")
	}
	return nil
}
