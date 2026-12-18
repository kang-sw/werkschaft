package wsholdergo

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestTenantFlatWireAndPresence(t *testing.T) {
	empty, zero := "", uint64(0)
	id := tenantTestID(tenantTestBoot, 1)
	cases := []struct {
		name string
		req  request
		want string
	}{
		{"launch", request{Op: "shard_launch", RequestID: 7, Authorization: "Bearer fixture", ProtocolVersion: 1,
			ShardLaunch: &ShardLaunchOptions{ShardKey: ShardKey{Harness: "agy"}, CandidateInstanceID: id, Session: json.RawMessage(`{}`), RingBytes: 64, RingCeilingBytes: 128, RingSkip: "skip", RingPulse: "pulse", ExitCopy: "copy"}},
			fmt.Sprintf(`{"op":"shard_launch","request_id":7,"authorization":"Bearer fixture","protocol_version":1,"harness":"agy","slot":"","profile":"","cred_gen":0,"candidate_instance_id":%q,"session":{},"ring_bytes":64,"ring_ceiling_bytes":128,"ring_skip":"skip","ring_pulse":"pulse","exit_copy":"copy"}`, id)},
		{"drain-empty-profile", request{Op: "shard_drain", RequestID: 8, ShardDrain: &ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", Profile: &empty}},
			`{"op":"shard_drain","request_id":8,"daemon_boot_nonce":"aaaabbbbccccdddd","harness":"agy","profile":""}`},
		{"drain-all-profiles", request{Op: "shard_drain", RequestID: 9, ShardDrain: &ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy"}},
			`{"op":"shard_drain","request_id":9,"daemon_boot_nonce":"aaaabbbbccccdddd","harness":"agy"}`},
		{"inventory-empty-filters", request{Op: "shard_inventory", RequestID: 10, ShardInventory: &ShardInventoryOptions{Slot: &empty, Profile: &empty, CredGen: &zero}},
			`{"op":"shard_inventory","request_id":10,"slot":"","profile":"","cred_gen":0}`},
		{"inventory-omitted", request{Op: "shard_inventory", RequestID: 11, ShardInventory: &ShardInventoryOptions{}},
			`{"op":"shard_inventory","request_id":11}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.req)
			if err != nil {
				t.Fatal(err)
			}
			var got, want map[string]any
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("wire=%s want=%s", b, tc.want)
			}
			var decoded request
			if err := json.Unmarshal(b, &decoded); err != nil {
				t.Fatal(err)
			}
			if err := decoded.shardValidation(); err != nil {
				t.Fatal(err)
			}
			if decoded.ShardInventory != nil && !reflect.DeepEqual(decoded.ShardInventory, tc.req.ShardInventory) {
				t.Fatalf("presence lost: %+v", decoded.ShardInventory)
			}
			if decoded.ShardDrain != nil && !reflect.DeepEqual(decoded.ShardDrain, tc.req.ShardDrain) {
				t.Fatalf("profile presence lost: %+v", decoded.ShardDrain)
			}
		})
	}
}

func TestTenantInventoryRequiredShape(t *testing.T) {
	id := tenantTestID(tenantTestBoot, 1)
	v := ShardInventory{State: "accepting", Tenants: []ShardTenant{{TenantID: id, Key: ShardKey{Harness: "agy"}, State: "accepting"}}}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`{"tenants":[{"tenant_id":%q,"key":{"harness":"agy","slot":"","profile":"","cred_gen":0},"state":"accepting","children":[]}],"next":"","state":"accepting"}`, id)
	if string(b) != want {
		t.Fatalf("inventory=%s want=%s", b, want)
	}
	empty, err := json.Marshal(ShardInventory{State: "accepting"})
	if err != nil || string(empty) != `{"tenants":[],"next":"","state":"accepting"}` {
		t.Fatalf("empty=%s %v", empty, err)
	}
	if _, err := decodeShardInventory(b); err != nil {
		t.Fatal(err)
	}

	base := tenantTestFields(t, v)
	row := base["tenants"].([]any)[0].(map[string]any)
	for _, field := range []string{"tenant_id", "key", "state", "children"} {
		t.Run("missing-tenant-"+field, func(t *testing.T) {
			m := tenantTestFields(t, row)
			delete(m, field)
			outer := tenantTestFields(t, v)
			outer["tenants"] = []any{m}
			raw, _ := json.Marshal(outer)
			if _, err := decodeShardInventory(raw); err == nil {
				t.Fatalf("accepted %s", raw)
			}
		})
	}
	for _, field := range []string{"harness", "slot", "profile", "cred_gen"} {
		t.Run("missing-key-"+field, func(t *testing.T) {
			m := tenantTestFields(t, v)
			key := m["tenants"].([]any)[0].(map[string]any)["key"].(map[string]any)
			delete(key, field)
			raw, _ := json.Marshal(m)
			if _, err := decodeShardInventory(raw); err == nil {
				t.Fatalf("accepted %s", raw)
			}
		})
	}
	for _, raw := range []string{
		`{}`, `{"tenants":null,"next":"","state":"accepting"}`,
		`{"tenants":[],"state":"accepting"}`, `{"tenants":[],"next":null,"state":"accepting"}`,
		`{"tenants":[],"next":"","state":"quarantined"}`,
		strings.Replace(want, `"children":[]`, `"children":null`, 1),
		strings.Replace(want, `"cred_gen":0`, `"cred_gen":1.5`, 1),
		strings.Replace(want, `"cred_gen":0`, `"cred_gen":-1`, 1),
		strings.Replace(want, `"cred_gen":0`, `"cred_gen":"0"`, 1),
		strings.Replace(want, `"key":{`, `"key":null,"ignored":{`, 1),
	} {
		if _, err := decodeShardInventory([]byte(raw)); err == nil {
			t.Errorf("accepted malformed inventory %s", raw)
		}
	}
}

func TestTenantMalformedControlsAndLimits(t *testing.T) {
	f := newTenantTestFixture(t)
	ctx := testContext(t)
	seq := uint64(1)
	validLaunch := func() map[string]any {
		o := tenantTestLaunch(seq, ShardKey{Harness: "agy"})
		seq++
		m := tenantTestFields(t, o)
		m["op"] = "shard_launch"
		return m
	}
	cases := []struct {
		name, op, field string
		value           any
		remove          bool
	}{
		{"missing-harness", "shard_launch", "harness", nil, true},
		{"missing-candidate", "shard_launch", "candidate_instance_id", nil, true},
		{"zero-incarnation", "shard_launch", "candidate_instance_id", tenantTestID(tenantTestBoot, 0), false},
		{"uppercase-id", "shard_launch", "candidate_instance_id", strings.ToUpper(tenantTestID(tenantTestBoot, 1)), false},
		{"null-slot", "shard_launch", "slot", nil, false},
		{"null-generation", "shard_launch", "cred_gen", nil, false},
		{"missing-session", "shard_launch", "session", nil, true},
		{"array-session", "shard_launch", "session", []any{}, false},
		{"null-session", "shard_launch", "session", nil, false},
		{"oversize-session", "shard_launch", "session", map[string]any{"x": strings.Repeat("x", 16<<10)}, false},
		{"negative-ring", "shard_launch", "ring_bytes", -1, false},
		{"huge-ring", "shard_launch", "ring_bytes", maxShardRing + 1, false},
		{"negative-ceiling", "shard_launch", "ring_ceiling_bytes", -1, false},
		{"huge-ceiling", "shard_launch", "ring_ceiling_bytes", maxShardRing + 1, false},
		{"bad-filter", "shard_launch", "ring_skip", "[", false},
		{"huge-filter", "shard_launch", "ring_pulse", strings.Repeat("x", maxTenantFilterBytes+1), false},
		{"huge-key", "shard_launch", "profile", strings.Repeat("x", maxTenantKeyBytes+1), false},
		{"missing-boot", "shard_drain", "daemon_boot_nonce", nil, true},
		{"bad-boot", "shard_drain", "daemon_boot_nonce", "wrong", false},
		{"null-profile", "shard_drain", "profile", nil, false},
		{"missing-drain-harness", "shard_drain", "harness", nil, true},
		{"zero-limit", "shard_inventory", "limit", 0, false},
		{"large-limit", "shard_inventory", "limit", 129, false},
		{"negative-limit", "shard_inventory", "limit", -1, false},
		{"null-filter", "shard_inventory", "profile", nil, false},
		{"null-after", "shard_inventory", "after", nil, false},
		{"bad-after", "shard_inventory", "after", "bad/cursor", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]any{"op": tc.op}
			if tc.op == "shard_launch" {
				m = validLaunch()
			}
			if tc.op == "shard_drain" {
				m["daemon_boot_nonce"] = tenantTestBoot
				m["harness"] = "agy"
			}
			if tc.remove {
				delete(m, tc.field)
			} else {
				m[tc.field] = tc.value
			}
			rep := tenantTestConnect(t, f.s.Endpoint(), true).send(t, m)
			assertWireErrorCode(t, rep.Error, "validation", true)
		})
	}
	v, err := f.c.ShardInventory(ctx, ShardInventoryOptions{})
	if err != nil || len(v.Tenants) != 0 {
		t.Fatalf("invalid requests admitted tenants: %+v %v", v, err)
	}
	f.factory.mu.Lock()
	defer f.factory.mu.Unlock()
	if len(f.factory.starters) != 0 {
		t.Fatal("invalid launch reached adapter factory")
	}
}

func TestTenantAuthenticationAndFeatureRefusal(t *testing.T) {
	f := newTenantTestFixture(t)
	for _, op := range []string{"shard_launch", "shard_drain", "shard_inventory"} {
		t.Run(op, func(t *testing.T) {
			m := tenantTestFields(t, tenantTestLaunch(1, ShardKey{Harness: "agy"}))
			m["op"] = op
			m["daemon_boot_nonce"] = tenantTestBoot
			rep := tenantTestConnect(t, f.s.Endpoint(), false).send(t, m)
			assertWireErrorCode(t, rep.Error, "authentication", true)
		})
	}
	e := f.s.Endpoint()
	e.Token = strings.Repeat("f", 64)
	if c, err := Dial(testContext(t), e); err == nil {
		c.Close()
		t.Fatal("wrong token authenticated")
	}
	f.s.mu.Lock()
	if len(f.s.tenantBoots) != 0 || f.s.tenantPins != 0 {
		t.Error("unauthenticated request mutated registry")
	}
	f.s.mu.Unlock()
	plain := testService(t, Options{})
	c := testClient(t, plain)
	_, err := c.ShardLaunch(testContext(t), tenantTestLaunch(1, ShardKey{Harness: "agy"}))
	assertWireErrorCode(t, err, "unsupported_feature", true)
	rep := tenantTestConnect(t, plain.Endpoint(), true).send(t, map[string]any{"op": "shard_inventory"})
	assertWireErrorCode(t, rep.Error, "unsupported_operation", true)
}

func TestTenantMalformedTypedAndOversizeFrames(t *testing.T) {
	f := newTenantTestFixture(t)
	for name, frame := range map[string][]byte{
		"fractional-limit":      []byte(`{"op":"shard_inventory","request_id":2,"limit":1.5}` + "\n"),
		"string-limit":          []byte(`{"op":"shard_inventory","request_id":2,"limit":"1"}` + "\n"),
		"negative-generation":   []byte(`{"op":"shard_launch","request_id":2,"cred_gen":-1}` + "\n"),
		"overflow-generation":   []byte(`{"op":"shard_launch","request_id":2,"cred_gen":18446744073709551616}` + "\n"),
		"fractional-generation": []byte(`{"op":"shard_launch","request_id":2,"cred_gen":0.5}` + "\n"),
		"typed-profile":         []byte(`{"op":"shard_drain","request_id":2,"profile":[]}` + "\n"),
		"multiple-values":       []byte(`{"op":"shard_inventory","request_id":2} {}` + "\n"),
		"oversize":              []byte(`{"op":"shard_inventory","request_id":2,"after":"` + strings.Repeat("x", MaxFrameBytes) + `"}` + "\n"),
		"utf8":                  append([]byte(`{"op":"shard_inventory","request_id":2,"after":"`), 0xff, '"', '}', '\n'),
	} {
		t.Run(name, func(t *testing.T) {
			w := tenantTestConnect(t, f.s.Endpoint(), true)
			// Malformed v1 frames close the peer rather than fabricating a
			// correlated successful result. A closed socket also bounds writes.
			writeFull(w.conn, frame)
			var rep reply
			if err := readFrame(w.reader, &rep); err == nil {
				t.Fatalf("malformed frame replied: %+v", rep)
			}
		})
	}
	v, err := f.c.ShardInventory(testContext(t), ShardInventoryOptions{})
	if err != nil || len(v.Tenants) != 0 {
		t.Fatalf("malformed peer affected Core: %+v %v", v, err)
	}
}

func TestTenantInventoryChildRequiredFields(t *testing.T) {
	id := tenantTestID(tenantTestBoot, 1)
	page := ShardInventory{State: "accepting", Tenants: []ShardTenant{{
		TenantID: id, Key: ShardKey{Harness: "agy"}, State: "accepting",
		Children: []Status{{ChildID: id + ":1", Kind: "worker", State: "reserved", FirstSeq: 1, NextSeq: 1}},
	}}}
	for _, field := range []string{"child_id", "kind", "state", "pid", "attachment_epoch", "input_closed", "first_seq", "next_seq", "totals"} {
		for _, null := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-null-%v", field, null), func(t *testing.T) {
				m := tenantTestFields(t, page)
				child := m["tenants"].([]any)[0].(map[string]any)["children"].([]any)[0].(map[string]any)
				if null {
					child[field] = nil
				} else {
					delete(child, field)
				}
				b, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := decodeShardInventory(b); err == nil {
					t.Fatalf("accepted incomplete child: %s", b)
				}
			})
		}
	}
	for _, field := range []string{"stdout", "stderr", "combined"} {
		t.Run("total-"+field, func(t *testing.T) {
			m := tenantTestFields(t, page)
			totals := m["tenants"].([]any)[0].(map[string]any)["children"].([]any)[0].(map[string]any)["totals"].(map[string]any)
			delete(totals, field)
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeShardInventory(b); err == nil {
				t.Fatalf("accepted incomplete totals: %s", b)
			}
		})
	}
}
