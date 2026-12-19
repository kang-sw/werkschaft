package wsholdergo

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
)

func TestTenantClientMalformedRepliesNeverRetry(t *testing.T) {
	id := tenantTestID(tenantTestBoot, 1)
	launch := map[string]any{"child_id": id + ":1"}
	validInventory := ShardInventory{State: "accepting"}
	tests := []struct {
		name, op string
		result   any
		envelope string
	}{
		{"missing-launch-child", "shard_launch", map[string]any{}, ""},
		{"null-launch-child", "shard_launch", map[string]any{"child_id": nil}, ""},
		{"wrong-boot-id", "shard_launch", map[string]any{"child_id": tenantTestID("eeeeffff00001111", 1) + ":1"}, ""},
		{"unqualified-child", "shard_launch", map[string]any{"child_id": "1"}, ""},
		{"zero-allocation", "shard_launch", map[string]any{"child_id": id + ":0"}, ""},
		{"leading-zero-allocation", "shard_launch", map[string]any{"child_id": id + ":01"}, ""},
		{"missing-result", "shard_launch", nil, "missing-result"},
		{"null-result", "shard_launch", nil, ""},
		{"inconsistent-success", "shard_launch", launch, "success-error"},
		{"inconsistent-failure", "shard_launch", launch, "failure-result"},
		{"missing-ok", "shard_launch", launch, "missing-ok"},
		{"null-ok", "shard_launch", launch, "null-ok"},
		{"inconsistent-refusal", "shard_launch", nil, "inconsistent-refusal"},
		{"drain-array", "shard_drain", []any{}, ""},
		{"drain-null", "shard_drain", nil, ""},
		{"drain-extra-member", "shard_drain", map[string]any{"drained": true}, ""},
		{"drain-missing-result", "shard_drain", nil, "missing-result"},
		{"drain-inconsistent-success", "shard_drain", map[string]any{}, "success-error"},
		{"missing-inventory-array", "shard_inventory", map[string]any{"next": "", "state": "accepting"}, ""},
		{"null-inventory-array", "shard_inventory", map[string]any{"tenants": nil, "next": "", "state": "accepting"}, ""},
		{"missing-inventory-cursor", "shard_inventory", map[string]any{"tenants": []any{}, "state": "accepting"}, ""},
		{"invalid-top-level-state", "shard_inventory", map[string]any{"tenants": []any{}, "next": "", "state": "quarantined"}, ""},
		{"inventory-inconsistent-success", "shard_inventory", validInventory, "success-error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, seen := tenantTestPeer(t, []string{FeatureMultiTenantShards}, func(r request) any {
				if r.Op == "status" {
					return response(r.RequestID, Status{ChildID: "sentinel"}, nil)
				}
				m := map[string]any{"request_id": r.RequestID, "ok": true, "result": tc.result}
				switch tc.envelope {
				case "missing-result":
					delete(m, "result")
				case "success-error":
					m["error"] = map[string]any{"code": "fixture", "message": "unexpected"}
				case "failure-result":
					m["ok"] = false
					m["error"] = map[string]any{"code": "fixture", "message": "unexpected", "pre_admission": true}
				case "missing-ok":
					delete(m, "ok")
				case "null-ok":
					m["ok"] = nil
				case "inconsistent-refusal":
					delete(m, "result")
					m["ok"] = false
					m["error"] = map[string]any{"code": "fixture", "message": "unexpected", "pre_admission": true, "uncertain": true}
				}
				return m
			})
			ctx := testContext(t)
			var err error
			switch tc.op {
			case "shard_launch":
				_, err = c.ShardLaunch(ctx, tenantTestLaunch(1, ShardKey{Harness: "agy"}))
			case "shard_drain":
				err = c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy"})
			case "shard_inventory":
				_, err = c.ShardInventory(ctx, ShardInventoryOptions{})
			}
			var e *Error
			if !errors.As(err, &e) || !e.Uncertain || e.PreAdmission {
				t.Fatalf("malformed reply accepted as definite: %v", err)
			}
			// A subsequent request is a causal barrier: any automatic retry would
			// precede this frame on the same connection and increment the counter.
			if _, err := c.Status(ctx, "sentinel"); err != nil {
				t.Fatal(err)
			}
			value, ok := seen.Load(tc.op)
			if !ok || value.(*atomic.Int32).Load() != 1 {
				t.Fatalf("control retried: %v", value)
			}
		})
	}
}

func TestTenantClientExplicitRefusalAndCapability(t *testing.T) {
	for _, supported := range []bool{false, true} {
		t.Run(fmt.Sprintf("supported-%v", supported), func(t *testing.T) {
			features := []string{}
			if supported {
				features = append(features, FeatureMultiTenantShards)
			}
			c, seen := tenantTestPeer(t, features, func(r request) any {
				if r.Op == "status" {
					return response(r.RequestID, Status{}, nil)
				}
				return response(r.RequestID, nil, refusal("capacity", "fixture full"))
			})
			_, err := c.ShardLaunch(testContext(t), tenantTestLaunch(1, ShardKey{Harness: "agy"}))
			want := "unsupported_feature"
			if supported {
				want = "capacity"
			}
			assertWireErrorCode(t, err, want, true)
			if _, err := c.Status(testContext(t), "barrier"); err != nil {
				t.Fatal(err)
			}
			_, sent := seen.Load("shard_launch")
			if sent != supported {
				t.Fatalf("sent=%v supported=%v", sent, supported)
			}
		})
	}
}

type tenantTestLostReply struct {
	net.Conn
	armed *atomic.Bool
}

func (c *tenantTestLostReply) Write(b []byte) (int, error) {
	var rep reply
	if json.Unmarshal(b, &rep) == nil && rep.OK && rep.RequestID > 1 && c.armed.CompareAndSwap(true, false) {
		c.Conn.Close()
		return 0, io.ErrClosedPipe
	}
	return c.Conn.Write(b)
}

func TestTenantLostMutationOutcomeOnAuthenticatedCore(t *testing.T) {
	for _, op := range []string{"shard_launch", "shard_drain"} {
		t.Run(op, func(t *testing.T) {
			var armed atomic.Bool
			f := newTenantTestFixture(t, func(o *Options) {
				o.Hooks.WrapConn = func(c net.Conn) net.Conn { return &tenantTestLostReply{Conn: c, armed: &armed} }
			})
			ctx := testContext(t)
			if op == "shard_drain" {
				f.launch(t, 1, ShardKey{Harness: "agy"})
			}
			armed.Store(true)
			var err error
			if op == "shard_launch" {
				_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(1, ShardKey{Harness: "agy"}))
			} else {
				err = f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", CredGen: 7})
			}
			assertWireErrorCode(t, err, "outcome_unknown", false)
			var failure *Error
			if !errors.As(err, &failure) || !failure.Uncertain {
				t.Fatalf("lost mutation was definite: %v", err)
			}
			observer := testClient(t, f.s)
			inv, err := observer.ShardInventory(ctx, ShardInventoryOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if op == "shard_launch" {
				if len(inv.Tenants) != 1 || len(inv.Tenants[0].Children) != 1 || inv.Tenants[0].Children[0].ChildID != tenantTestID(tenantTestBoot, 1)+":1" {
					t.Fatalf("lost launch not recoverable: %+v", inv)
				}
				f.s.mu.Lock()
				allocated := f.s.tenants[tenantTestID(tenantTestBoot, 1)].service.allocation
				f.s.mu.Unlock()
				if allocated != 1 {
					t.Fatalf("uncertain launch retried: allocation=%d", allocated)
				}
			} else {
				o := tenantTestLaunch(2, ShardKey{Harness: "agy"})
				if _, err := observer.ShardLaunch(ctx, o); err != nil {
					t.Fatal(err)
				}
				inv, err = observer.ShardInventory(ctx, ShardInventoryOptions{})
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, tenant := range inv.Tenants {
					if tenant.TenantID == o.CandidateInstanceID {
						found = true
						if tenant.Key.CredGen != 7 {
							t.Fatalf("lost drain floor=%d", tenant.Key.CredGen)
						}
					}
				}
				if !found {
					t.Fatalf("fresh tenant missing: %+v", inv)
				}
			}
		})
	}
}

func TestTenantClientInventoryPositionsAndMembership(t *testing.T) {
	id := tenantTestID(tenantTestBoot, 1)
	id2 := tenantTestID(tenantTestBoot, 2)
	child := Status{ChildID: id + ":1", Kind: "worker", State: "reserved", FirstSeq: 1, NextSeq: 1}
	row := ShardTenant{TenantID: id, Key: ShardKey{Harness: "agy"}, State: "accepting", Children: []Status{child}}
	second := ShardTenant{TenantID: id2, Key: ShardKey{Harness: "agy"}, State: "accepting"}
	empty := ""
	wrongHarness := "codex"
	base := ShardInventory{State: "accepting", Tenants: []ShardTenant{row}}
	cases := []struct {
		name   string
		modify func(*ShardInventory)
		opts   ShardInventoryOptions
	}{
		{"repeated-tenant", func(v *ShardInventory) { v.Tenants = append(v.Tenants, row) }, ShardInventoryOptions{}},
		{"unsorted-tenants", func(v *ShardInventory) { v.Tenants = []ShardTenant{second, row} }, ShardInventoryOptions{}},
		{"repeated-child", func(v *ShardInventory) { v.Tenants[0].Children = append(v.Tenants[0].Children, child) }, ShardInventoryOptions{}},
		{"foreign-child", func(v *ShardInventory) { v.Tenants[0].Children[0].ChildID = id2 + ":1" }, ShardInventoryOptions{}},
		{"wrong-next", func(v *ShardInventory) { v.Next = id + "/" }, ShardInventoryOptions{}},
		{"empty-page-has-next", func(v *ShardInventory) { v.Tenants = nil; v.Next = id + "/" }, ShardInventoryOptions{}},
		{"wrong-harness-filter", func(*ShardInventory) {}, ShardInventoryOptions{Harness: &wrongHarness}},
		{"wrong-profile-filter", func(v *ShardInventory) { v.Tenants[0].Key.Profile = "other" }, ShardInventoryOptions{Profile: &empty}},
		{"over-requested-limit", func(v *ShardInventory) { v.Tenants = append(v.Tenants, second) }, ShardInventoryOptions{ListOptions: ListOptions{Limit: 1}}},
		{"after-is-exclusive", func(*ShardInventory) {}, ShardInventoryOptions{ListOptions: ListOptions{After: id + "/" + child.ChildID}}},
		{"empty-tenant-cannot-repeat", func(v *ShardInventory) { v.Tenants[0].Children = nil }, ShardInventoryOptions{ListOptions: ListOptions{After: id + "/"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Roundtrip copies nested slices; no table member shares mutable rows.
			raw, _ := json.Marshal(base)
			var page ShardInventory
			if err := json.Unmarshal(raw, &page); err != nil {
				t.Fatal(err)
			}
			tc.modify(&page)
			c, seen := tenantTestPeer(t, []string{FeatureMultiTenantShards}, func(r request) any {
				if r.Op == "status" {
					return response(r.RequestID, Status{}, nil)
				}
				return response(r.RequestID, page, nil)
			})
			if _, err := c.ShardInventory(testContext(t), tc.opts); err == nil {
				t.Fatalf("accepted invalid page: %+v", page)
			}
			if _, err := c.Status(testContext(t), "barrier"); err != nil {
				t.Fatal(err)
			}
			value, _ := seen.Load("shard_inventory")
			if value.(*atomic.Int32).Load() != 1 {
				t.Fatal("invalid inventory retried")
			}
		})
	}
}
