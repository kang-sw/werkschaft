package wsholdergo

import (
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func tenantTestPairs(v ShardInventory) []string {
	pairs := []string{}
	for _, tenant := range v.Tenants {
		if len(tenant.Children) == 0 {
			pairs = append(pairs, tenant.TenantID+"/")
		}
		for _, child := range tenant.Children {
			pairs = append(pairs, tenant.TenantID+"/"+child.ChildID)
		}
	}
	return pairs
}

func TestTenantCursorBoundaryCases(t *testing.T) {
	f := newTenantTestFixture(t)
	ctx := testContext(t)
	// Create the lexicographically later tenant first and expire its reservation.
	// The replay window must allow the earlier incarnation to arrive afterward.
	emptyID := f.launch(t, 2, ShardKey{Harness: "agy", Profile: "empty"})
	f.clock.Advance(20 * time.Second)
	first := f.launch(t, 1, ShardKey{Harness: "agy", Profile: "nonempty"})
	second := f.launch(t, 3, ShardKey{Harness: "agy", Profile: "nonempty"})
	tenant := tenantTestPrefix(first)
	emptyTenant := tenantTestPrefix(emptyID)
	want := []string{tenant + "/" + first, tenant + "/" + second, emptyTenant + "/"}
	after := ""
	for page := 0; page < len(want); page++ {
		v, err := f.c.ShardInventory(ctx, ShardInventoryOptions{ListOptions: ListOptions{After: after, Limit: 1}})
		if err != nil {
			t.Fatalf("page %d after %q: %v", page, after, err)
		}
		if got := tenantTestPairs(v); !reflect.DeepEqual(got, []string{want[page]}) {
			t.Fatalf("page %d=%v want=%s", page, got, want[page])
		}
		expectedNext := want[page]
		if page == len(want)-1 {
			expectedNext = ""
		}
		if v.Next != expectedNext {
			t.Fatalf("page %d next=%q want=%q", page, v.Next, expectedNext)
		}
		if v.Next != "" && v.Next <= after {
			t.Fatal("cursor failed to advance")
		}
		after = v.Next
	}
	// Starting at tenant/ includes its first child; empty tenant/ is exclusive.
	v, err := f.c.ShardInventory(ctx, ShardInventoryOptions{ListOptions: ListOptions{After: tenant + "/", Limit: 1}})
	if err != nil || !reflect.DeepEqual(tenantTestPairs(v), want[:1]) {
		t.Fatalf("tenant/ position=%+v %v", v, err)
	}
	for _, last := range []string{emptyTenant + "/", emptyTenant + "/" + emptyTenant + ":99"} {
		v, err := f.c.ShardInventory(ctx, ShardInventoryOptions{ListOptions: ListOptions{After: last, Limit: 1}})
		if err != nil || len(v.Tenants) != 0 || v.Tenants == nil || v.Next != "" {
			t.Fatalf("exhausted after %q=%+v %v", last, v, err)
		}
	}
	// Removing the later empty row must stop at the final child with next="".
	filter := "nonempty"
	v, err = f.c.ShardInventory(ctx, ShardInventoryOptions{Profile: &filter, ListOptions: ListOptions{After: want[0], Limit: 1}})
	if err != nil || !reflect.DeepEqual(tenantTestPairs(v), want[1:2]) || v.Next != "" {
		t.Fatalf("final pair=%+v %v", v, err)
	}
}

func TestTenantInventoryByteCapAndSplitTenant(t *testing.T) {
	f := newTenantTestFixture(t)
	ctx := testContext(t)
	expected := []string{}
	for n := uint64(1); n <= 64; n++ {
		o := tenantTestLaunch(n, ShardKey{Harness: "agy"})
		o.Session = json.RawMessage(`{"large":"` + strings.Repeat("x", 15000) + `"}`)
		id, err := f.c.ShardLaunch(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		expected = append(expected, tenantTestPrefix(id)+"/"+id)
	}
	sort.Strings(expected)
	seen := []string{}
	metadata := map[string]ShardKey{}
	after := ""
	split := false
	pages := 0
	for {
		w := tenantTestConnect(t, f.s.Endpoint(), true)
		rep := w.send(t, map[string]any{"op": "shard_inventory", "limit": 128, "after": after})
		if !rep.OK {
			t.Fatal(rep.Error)
		}
		if len(rep.Result) > MaxFrameBytes/2 {
			t.Fatalf("inventory bytes=%d", len(rep.Result))
		}
		v, err := decodeShardInventory(rep.Result)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateShardInventoryPage(v, ShardInventoryOptions{ListOptions: ListOptions{After: after, Limit: 128}}); err != nil {
			t.Fatal(err)
		}
		pairs := tenantTestPairs(v)
		if len(pairs) == 0 {
			t.Fatal("byte limit produced an empty intermediate page")
		}
		for _, tenant := range v.Tenants {
			if prior, ok := metadata[tenant.TenantID]; ok {
				split = true
				if prior != tenant.Key {
					t.Fatal("split metadata changed")
				}
			}
			metadata[tenant.TenantID] = tenant.Key
		}
		for _, pair := range pairs {
			if len(seen) > 0 && pair <= seen[len(seen)-1] {
				t.Fatalf("pair repeated/regressed: %s", pair)
			}
			seen = append(seen, pair)
		}
		pages++
		if v.Next == "" {
			break
		}
		if v.Next != pairs[len(pairs)-1] || v.Next <= after || pages > 64 {
			t.Fatalf("bad byte cursor=%q", v.Next)
		}
		after = v.Next
		w.conn.Close()
	}
	if pages < 2 || !split || !reflect.DeepEqual(seen, expected) {
		t.Fatalf("pagination pages=%d split=%v got=%d want=%d", pages, split, len(seen), len(expected))
	}
}

func TestTenantExactFiltersDrainAndCredentialFloor(t *testing.T) {
	f := newTenantTestFixture(t)
	ctx := testContext(t)
	type record struct {
		id   string
		key  ShardKey
		boot string
	}
	records := []record{}
	for i, key := range []ShardKey{
		{Harness: "agy"}, {Harness: "agy", Profile: "p"}, {Harness: "agy", Slot: "s"},
		{Harness: "codex"}, {Harness: "agy", CredGen: 8},
	} {
		id := f.launch(t, uint64(i+1), key)
		tenantTestSpawn(t, f.c, id)
		records = append(records, record{id, key, tenantTestBoot})
	}
	boot2 := "eeeeffff00001111"
	o := tenantTestLaunch(1, ShardKey{Harness: "agy"})
	o.CandidateInstanceID = tenantTestID(boot2, 1)
	id, err := f.c.ShardLaunch(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	tenantTestSpawn(t, f.c, id)
	records = append(records, record{id, o.ShardKey, boot2})
	empty, agy, zero := "", "agy", uint64(0)
	boot := tenantTestBoot
	cases := []struct {
		name string
		opts ShardInventoryOptions
		want int
	}{
		{"all", ShardInventoryOptions{}, 6},
		{"exact-empty-slot", ShardInventoryOptions{Slot: &empty}, 5},
		{"exact-empty-profile", ShardInventoryOptions{Profile: &empty}, 5},
		{"exact-zero-generation", ShardInventoryOptions{CredGen: &zero}, 5},
		{"exact-boot", ShardInventoryOptions{DaemonBootNonce: &boot2}, 1},
		{"combined", ShardInventoryOptions{DaemonBootNonce: &boot, Harness: &agy, Slot: &empty, Profile: &empty, CredGen: &zero}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := f.c.ShardInventory(ctx, tc.opts)
			if err != nil || len(v.Tenants) != tc.want {
				t.Fatalf("filter=%+v count=%d want=%d err=%v", tc.opts, len(v.Tenants), tc.want, err)
			}
		})
	}
	if err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", Profile: &empty, CredGen: 7}); err != nil {
		t.Fatal(err)
	}
	v, err := f.c.ShardInventory(ctx, ShardInventoryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, tenant := range v.Tenants {
		states[tenant.TenantID] = tenant.State
	}
	for i, r := range records {
		want := "accepting"
		if i == 0 {
			want = "draining"
		}
		if states[tenantTestPrefix(r.id)] != want {
			t.Fatalf("isolation[%d]=%s want=%s", i, states[tenantTestPrefix(r.id)], want)
		}
		st, err := f.c.Status(ctx, r.id)
		if err != nil || st.State != "running" {
			t.Fatalf("drain stopped live child %+v %v", st, err)
		}
	}
	// The floor applies to all profiles in exactly this boot/harness/slot.
	newID := f.launch(t, 7, ShardKey{Harness: "agy", Profile: "new"})
	newBoot := boot2
	v, err = f.c.ShardInventory(ctx, ShardInventoryOptions{DaemonBootNonce: &newBoot})
	if err != nil || v.Tenants[0].Key.CredGen != 0 {
		t.Fatalf("floor crossed boot: %+v %v", v, err)
	}
	owner := tenantTestOwner(t, f.s, newID)
	f.s.mu.Lock()
	actual := f.s.tenants[tenantTestPrefix(newID)].key.CredGen
	f.s.mu.Unlock()
	if actual != 7 || owner.State() != "accepting" {
		t.Fatalf("new profile floor=%d", actual)
	}
	if err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy"}); err != nil {
		t.Fatal(err)
	}
	for i, r := range records {
		want := "accepting"
		if i == 0 || i == 1 || i == 4 {
			want = "draining"
		}
		if got := tenantTestOwner(t, f.s, r.id).State(); got != want {
			t.Fatalf("all-profile exact-slot[%d]=%s want=%s", i, got, want)
		}
	}
	if f.s.State() != "accepting" {
		t.Fatal("drain changed Core state")
	}
}

func TestTenantInventoryInconsistencyIsUncertain(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	f.s.mu.Lock()
	entry := f.s.tenants[tenantTestPrefix(id)]
	original := entry.boot
	entry.boot = "eeeeffff00001111"
	f.s.mu.Unlock()
	_, err := f.c.ShardInventory(testContext(t), ShardInventoryOptions{})
	var failure *Error
	if !errors.As(err, &failure) || !failure.Uncertain || failure.Code != "inventory_incomplete" {
		t.Fatalf("inconsistent inventory=%v", err)
	}
	f.s.mu.Lock()
	entry.boot = original
	f.s.mu.Unlock()
}
