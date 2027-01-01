package wslockremote

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDiskGuardCleanupConfig(t *testing.T) {
	for _, tc := range []struct {
		name, policy string
		read, write  bool
	}{
		{"defaults", `{}`, true, true},
		{"enabled", `{"post_fetch_cleanup":true,"shared_cache_budgets":[{"path":"/cache/build","max_bytes":7}]}`, true, true},
		{"disabled", `{"post_fetch_cleanup":false,"shared_cache_budgets":[]}`, true, true},
		{"future_policy", `{"post_fetch_cleanup":true,"future_cleanup":true}`, true, false},
		{"future_budget", `{"shared_cache_budgets":[{"path":"/cache/build","max_bytes":7,"future":true}]}`, true, false},
		{"null_cleanup", `{"post_fetch_cleanup":null}`, false, false},
		{"text_cleanup", `{"post_fetch_cleanup":"true"}`, false, false},
		{"null_budgets", `{"shared_cache_budgets":null}`, false, false},
		{"object_budgets", `{"shared_cache_budgets":{}}`, false, false},
		{"null_entry", `{"shared_cache_budgets":[null]}`, false, false},
		{"null_path", `{"shared_cache_budgets":[{"path":null,"max_bytes":1}]}`, false, false},
		{"null_cap", `{"shared_cache_budgets":[{"path":"/cache/build","max_bytes":null}]}`, false, false},
		{"missing_cap", `{"shared_cache_budgets":[{"path":"/cache/build"}]}`, false, false},
		{"zero_cap", `{"shared_cache_budgets":[{"path":"/cache/build","max_bytes":0}]}`, false, false},
		{"negative_cap", `{"shared_cache_budgets":[{"path":"/cache/build","max_bytes":-1}]}`, false, false},
		{"fractional_cap", `{"shared_cache_budgets":[{"path":"/cache/build","max_bytes":1.5}]}`, false, false},
		{"overflow_cap", `{"shared_cache_budgets":[{"path":"/cache/build","max_bytes":9223372036854775808}]}`, false, false},
		{"text_cap", `{"shared_cache_budgets":[{"path":"/cache/build","max_bytes":"7"}]}`, false, false},
		{"missing_path", `{"shared_cache_budgets":[{"max_bytes":1}]}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guards, err := ParseDiskGuards(`{"build":` + tc.policy + `}`)
			if (err == nil) != tc.read {
				t.Fatalf("runtime=%v accepted=%v", err, tc.read)
			}
			if err := ValidateDiskGuardsJSON(`{"build":` + tc.policy + `}`); (err == nil) != tc.write {
				t.Fatalf("strict=%v accepted=%v", err, tc.write)
			}
			var wire Control
			if err := json.Unmarshal([]byte(`{"type":"start","disk_guard":`+tc.policy+`}`), &wire); (err == nil) != tc.read {
				t.Fatalf("wire=%v accepted=%v", err, tc.read)
			}
			if tc.read {
				policy := guards["build"]
				if !reflect.DeepEqual(wire.DiskGuard, &policy) {
					t.Fatalf("wire=%+v runtime=%+v", wire.DiskGuard, policy)
				}
				if tc.name == "defaults" && (policy.PostFetchCleanup || len(policy.SharedCacheBudgets) != 0) {
					t.Fatal("cleanup enabled by default")
				}
			}
		})
	}
}

func TestDiskGuardCleanupPathsAndRootLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		paths []string
		valid bool
	}{
		{"dedicated", []string{"/caches/a", "/caches/b"}, true},
		{"windows", []string{"C:/caches/a", "D:/caches/b"}, true},
		{"root", []string{"/"}, false},
		{"drive_root", []string{"C:/"}, false},
		{"storage", []string{"/storage"}, false},
		{"shared_storage", []string{"/storage/shared"}, false},
		{"relative", []string{"cache"}, false},
		{"traversal", []string{"/caches/../cache"}, false},
		{"same", []string{"/caches/a", "/caches/a"}, false},
		{"nested", []string{"/caches/a", "/caches/a/child"}, false},
		{"reverse_nested", []string{"/caches/a/child", "/caches/a"}, false},
		{"case_alias", []string{"/caches/A", "/caches/a"}, false},
		{"drive_alias", []string{"C:/caches/a", "c:/CACHES/a/child"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := DiskGuard{PostFetchCleanup: true}
			for _, p := range tc.paths {
				policy.SharedCacheBudgets = append(policy.SharedCacheBudgets, SharedCacheBudget{Path: p, MaxBytes: 1})
			}
			raw, err := json.Marshal(map[string]DiskGuard{"build": policy})
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidateDiskGuardsJSON(string(raw)); (err == nil) != tc.valid {
				t.Fatalf("strict=%v valid=%v", err, tc.valid)
			}
			if _, err := ParseDiskGuards(string(raw)); (err == nil) != tc.valid {
				t.Fatalf("runtime=%v valid=%v", err, tc.valid)
			}
		})
	}
	for _, count := range []int{64, 65} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			g := DiskGuard{}
			for i := 0; i < count; i++ {
				g.SharedCacheBudgets = append(g.SharedCacheBudgets, SharedCacheBudget{Path: fmt.Sprintf("/caches/cache-%02d", i), MaxBytes: 1})
			}
			raw, _ := json.Marshal(map[string]DiskGuard{"build": g})
			_, readErr := ParseDiskGuards(string(raw))
			for _, err := range []error{ValidateDiskGuardsJSON(string(raw)), readErr, validateDiskGuard(g, "")} {
				if (err == nil) != (count == 64) {
					t.Fatalf("count=%d: %v", count, err)
				}
				if err != nil && !strings.Contains(err.Error(), "64") {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestDiskGuardCleanupProtectedNamespaces(t *testing.T) {
	base := t.TempDir()
	root, locks := filepath.Join(base, "remote"), filepath.Join(base, "control")
	for _, p := range []string{
		root, base, filepath.Join(root, "Projects"), filepath.Join(root, "Projects", "p", "workspace"),
		filepath.Join(root, "Common", "p"), locks, filepath.Join(locks, "lane"),
		filepath.Join(base, ".ws-prune-trash"), filepath.Join(base, ".ws", "cache"),
		filepath.Join(base, ".werkschaft", "cache"), filepath.Join(base, "ws@user", "cache"),
	} {
		t.Run(filepath.ToSlash(p), func(t *testing.T) {
			if err := ValidateSharedCacheRoot(p, root, locks); err == nil {
				t.Fatalf("unsafe cache accepted: %s", p)
			}
		})
	}
	for _, p := range []string{filepath.Join(base, "dedicated"), filepath.Join(root, "build-cache")} {
		if err := ValidateSharedCacheRoot(p, root, locks); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiskGuardCleanupWireDefaultsAndAcknowledgement(t *testing.T) {
	for _, m := range []Control{
		{Type: ControlStart},
		{Type: ControlStart, DiskGuard: &DiskGuard{}},
		{Type: ControlStart, DiskGuard: &DiskGuard{PostFetchCleanup: true, SharedCacheBudgets: []SharedCacheBudget{{Path: "/caches/build", MaxBytes: 7}}}},
		{Type: ControlFinish},
		{Type: ControlFinish, FetchSucceeded: true},
	} {
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var got Control
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, m) {
			t.Fatalf("roundtrip=%+v want=%+v", got, m)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if !m.FetchSucceeded && fields["fetch_succeeded"] != nil {
			t.Fatal("default finish grants acknowledgement")
		}
		if m.DiskGuard != nil {
			var policy map[string]json.RawMessage
			if err := json.Unmarshal(fields["disk_guard"], &policy); err != nil {
				t.Fatal(err)
			}
			if !m.DiskGuard.PostFetchCleanup && (policy["post_fetch_cleanup"] != nil || policy["shared_cache_budgets"] != nil) {
				t.Fatalf("opt-in fields emitted by default: %s", raw)
			}
		}
		var legacy struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &legacy); err != nil || legacy.Type != m.Type {
			t.Fatalf("legacy envelope=%+v err=%v", legacy, err)
		}
	}
	if ProtocolVersion != 1 {
		t.Fatalf("protocol=%d", ProtocolVersion)
	}
}

func TestDiskGuardCleanupStartPolicy(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "remote")
	start := func(policy *DiskGuard) Control {
		return Control{Type: ControlStart, Mode: ModeRun, Lane: "build", Domain: "00000000-0000-4000-8000-000000000001", Project: "sample", WorktreeKey: "wt-1", RemoteRoot: root, Argv: []string{"fixture"}, DiskGuard: policy}
	}
	for _, count := range []int{64, 65} {
		policy := &DiskGuard{PostFetchCleanup: true}
		for i := 0; i < count; i++ {
			policy.SharedCacheBudgets = append(policy.SharedCacheBudgets, SharedCacheBudget{Path: filepath.Join(base, fmt.Sprintf("cache-%02d", i)), MaxBytes: 1})
		}
		s := start(policy)
		if err := ValidateStart(&s); (err == nil) != (count == 64) {
			t.Fatalf("native start roots=%d: %v", count, err)
		}
	}
	for _, p := range []string{root, base, filepath.Join(root, "Projects", "p"), filepath.Join(root, "Common"), filepath.Join(base, ".ws-control", "cache")} {
		s := start(&DiskGuard{SharedCacheBudgets: []SharedCacheBudget{{Path: p, MaxBytes: 1}}})
		if err := ValidateStart(&s); err == nil {
			t.Fatalf("wire start admitted protected root: %s", p)
		}
	}
	for _, policy := range []*DiskGuard{nil, {}, {PostFetchCleanup: true}} {
		s := start(policy)
		if err := ValidateStart(&s); err != nil {
			t.Fatal(err)
		}
	}
	if got := (Profile{}).EffectivePruneTTLHours(); got != 168 {
		t.Fatalf("default prune TTL=%d", got)
	}
}
