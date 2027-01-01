package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func manifestReloadWrite(t *testing.T, path string, manifest configManifestFile) {
	t.Helper()
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func manifestReloadServer(t *testing.T, paths ...string) (*Server, *bytes.Buffer) {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	diag := new(bytes.Buffer)
	server := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Diag: diag,
		Env: []string{
			"WS_CACHE_HOME=" + filepath.Join(root, "cache"),
			"WS_CONFIG_HOME=" + filepath.Join(root, "config"),
			"WS_MCP_NAMESPACE=",
			"WS_RSRC_DEV_CHECKOUT=",
			envConfigManifests + "=" + strings.Join(paths, ";"),
		},
	})
	t.Cleanup(server.Close)
	return server, diag
}

func manifestReloadString(key, pattern, value string) configManifestKey {
	data, _ := json.Marshal(value)
	return configManifestKey{
		Key: key, Type: declaredTypeString, Pattern: pattern,
		Default: data, Description: "Fixture string.",
	}
}

func TestManifestPatternCacheShippedWorkingSet(t *testing.T) {
	cache := newManifestPatternCache(0, 0)
	calls := map[string]int{}
	cache.compiler = func(pattern string) (*regexp.Regexp, error) {
		calls[pattern]++
		return regexp.Compile(pattern)
	}
	useManifestPatternCache(t, cache)
	base := filepath.Join("..", "..", "..", "agents-plugin-wsflow")
	paths := []string{
		filepath.Join(base, "config-manifest.json"),
		filepath.Join(base, "agy-config-manifest.json"),
		filepath.Join(base, "dashboard-config-manifest.json"),
	}
	expected := map[string]string{}
	unique := map[string]bool{}
	var expectedBytes int64
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var manifest configManifestFile
		if err := json.Unmarshal(data, &manifest); err != nil {
			t.Fatal(err)
		}
		for _, key := range manifest.Keys {
			if key.Pattern == "" {
				continue
			}
			pattern := "^(?:" + key.Pattern + ")$"
			expected[key.Key] = pattern
			if unique[pattern] {
				continue
			}
			unique[pattern] = true
			charge, admitted := manifestPatternCharge(pattern)
			if !admitted {
				t.Fatalf("shipped pattern not admitted: %s: %s", path, key.Key)
			}
			expectedBytes += charge
		}
	}
	if len(unique) != 10 || expectedBytes > 4<<20 {
		t.Fatalf("shipped working set: %d patterns, %d bytes", len(unique), expectedBytes)
	}
	for _, name := range []string{
		"dashboard.voice_model", "dashboard.voice_openrouter_model",
		"dashboard.companion_attachments", "dashboard.companion_palette",
	} {
		if expected[name] == "" {
			t.Fatalf("missing required shipped pattern %s", name)
		}
	}
	first, firstDiag := manifestReloadServer(t, paths...)
	if len(first.declared.rejected) != 0 || firstDiag.Len() != 0 {
		t.Fatalf("first load rejected: %v diagnostics=%s", first.declared.rejected, firstDiag)
	}
	refs := map[string]*regexp.Regexp{}
	for name, pattern := range expected {
		key, ok := first.declared.lookup(name)
		if !ok || key.patternRE == nil || key.patternRE.String() != pattern {
			t.Fatalf("first server did not load %s: %+v", name, key)
		}
		if previous := refs[pattern]; previous != nil && key.patternRE != previous {
			t.Fatalf("identical expressions on different keys have different pointers: %s", name)
		}
		refs[pattern] = key.patternRE
	}
	checkManifestPatternAccounting(t, cache)
	cache.mu.Lock()
	firstEntries, firstBytes := len(cache.items), cache.total
	cache.mu.Unlock()
	if firstEntries != len(unique) || firstBytes != expectedBytes || len(calls) != len(unique) {
		t.Fatalf("first load: retained=%d bytes=%d compiler keys=%d, want %d/%d/%d",
			firstEntries, firstBytes, len(calls), len(unique), expectedBytes, len(unique))
	}
	second, secondDiag := manifestReloadServer(t, paths...)
	if len(second.declared.rejected) != 0 || secondDiag.Len() != 0 {
		t.Fatalf("second load rejected: %v diagnostics=%s", second.declared.rejected, secondDiag)
	}
	for name, pattern := range expected {
		key, ok := second.declared.lookup(name)
		if !ok || key.patternRE != refs[pattern] {
			t.Fatalf("second server pointer changed: %s: %p, want %p", name, key.patternRE, refs[pattern])
		}
	}
	voice, _ := second.declared.lookup("dashboard.voice_model")
	openrouter, _ := second.declared.lookup("dashboard.voice_openrouter_model")
	if voice.patternRE != openrouter.patternRE {
		t.Fatal("voice models with identical patterns did not share their pointer")
	}
	checkManifestPatternAccounting(t, cache)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.items) != firstEntries || cache.total != firstBytes {
		t.Fatalf("second load evicted working set: entries=%d bytes=%d", len(cache.items), cache.total)
	}
	for pattern, pointer := range refs {
		el := cache.items[pattern]
		if el == nil || el.Value.(*manifestPatternEntry).re != pointer || calls[pattern] != 1 {
			t.Fatalf("second load recompiled or evicted %q: calls=%d", pattern, calls[pattern])
		}
	}
	t.Logf("all three shipped manifests: %d unique patterns, %d estimated bytes, zero second-load compiles/evictions", len(unique), firstBytes)
}

func TestManifestPatternCacheManifestBudgetBypass(t *testing.T) {
	for _, tc := range []struct {
		name, pattern, value string
		budget               int64
	}{
		{"aggregate_bytes", "[a-z]+", "abc", 1},
		{"anchored_length", strings.Repeat("a", 16384-5), strings.Repeat("a", 16384-5), 0},
		{"expanded_cost", strings.Repeat("[ab]{1000}", 21) + "[ab]{845}", strings.Repeat("a", 21845), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := newManifestPatternCache(0, tc.budget)
			calls := 0
			cache.compiler = func(pattern string) (*regexp.Regexp, error) {
				calls++
				return regexp.Compile(pattern)
			}
			useManifestPatternCache(t, cache)
			path := filepath.Join(wstestutil.CanonicalTempDir(t), "bypass.json")
			manifestReloadWrite(t, path, configManifestFile{
				SchemaVersion: 1, Namespace: "bypass.",
				Keys: []configManifestKey{manifestReloadString("bypass.value", tc.pattern, tc.value)},
			})
			oracle := regexp.MustCompile("^(?:" + tc.pattern + ")$")
			var previous *regexp.Regexp
			for i := 0; i < 2; i++ {
				server, diag := manifestReloadServer(t, path)
				key, ok := server.declared.lookup("bypass.value")
				if !ok || len(server.declared.rejected) != 0 || diag.Len() != 0 || key.DefaultValue != tc.value {
					t.Fatalf("valid over-budget manifest rejected: %v diagnostics=%s", server.declared.rejected, diag)
				}
				if key.patternRE == nil || key.patternRE == previous {
					t.Fatal("over-budget pattern was not freshly compiled")
				}
				previous = key.patternRE
				for _, value := range []string{tc.value, "!" + tc.value, tc.value + "!", ""} {
					_, err := key.parse(value)
					if (err == nil) != oracle.MatchString(value) {
						t.Fatalf("manifest bypass changed matching for value length %d: %v", len(value), err)
					}
				}
				checkManifestPatternAccounting(t, cache)
			}
			cache.mu.Lock()
			entries, pending, bytes := len(cache.items), len(cache.pending), cache.total
			cache.mu.Unlock()
			if calls != 2 || entries != 0 || pending != 0 || bytes != 0 {
				t.Fatalf("bypass retained state: calls=%d entries=%d pending=%d bytes=%d", calls, entries, pending, bytes)
			}
		})
	}
}

func TestManifestPatternCacheInvalidDiagnosticsAndOrder(t *testing.T) {
	cache := newManifestPatternCache(0, 0)
	calls := map[string]int{}
	cache.compiler = func(pattern string) (*regexp.Regexp, error) {
		calls[pattern]++
		return regexp.Compile(pattern)
	}
	useManifestPatternCache(t, cache)
	root := wstestutil.CanonicalTempDir(t)
	var paths, rejected []string
	for i, pattern := range []string{"(", "(?=a)a", "["} {
		path := filepath.Join(root, fmt.Sprintf("invalid-%d.json", i))
		manifestReloadWrite(t, path, configManifestFile{
			SchemaVersion: 1, Namespace: "diagnostic.",
			Keys: []configManifestKey{
				manifestReloadString("diagnostic.valid_before_error", "[a-z]+", "abc"),
				manifestReloadString("diagnostic.invalid", pattern, "abc"),
				manifestReloadString("diagnostic.unvisited", "[", "abc"),
			},
		})
		paths = append(paths, path)
		_, err := regexp.Compile("^(?:" + pattern + ")$")
		if err == nil {
			t.Fatal("invalid fixture compiled")
		}
		rejected = append(rejected, fmt.Sprintf("%s: key %q: pattern %q does not compile: %v",
			path, "diagnostic.invalid", pattern, err))
	}
	// Rejected manifests must not reserve their namespace or leak earlier keys.
	validPath := filepath.Join(root, "valid.json")
	manifestReloadWrite(t, validPath, configManifestFile{
		SchemaVersion: 1, Namespace: "diagnostic.",
		Keys: []configManifestKey{manifestReloadString("diagnostic.kept", "[a-z]+", "abc")},
	})
	paths = append(paths, validPath)
	wantDiag := ""
	for _, rejection := range rejected {
		wantDiag += "ws-mcp: config manifest rejected: " + rejection + "\n"
	}
	for i := 0; i < 2; i++ {
		server, diag := manifestReloadServer(t, paths...)
		if !reflect.DeepEqual(server.declared.rejected, rejected) || diag.String() != wantDiag {
			t.Fatalf("rejection diagnostics/order differ:\ngot %q\nwant %q", diag.String(), wantDiag)
		}
		if len(server.declared.keys) != 1 {
			t.Fatalf("rejected manifest leaked keys: %+v", server.declared.keys)
		}
		if _, ok := server.declared.lookup("diagnostic.kept"); !ok {
			t.Fatal("rejected manifest reserved its namespace")
		}
	}
	for _, pattern := range []string{"(", "(?=a)a", "["} {
		anchored := "^(?:" + pattern + ")$"
		if calls[anchored] != 2 {
			t.Fatalf("invalid result cached or later key evaluated: %q calls=%d", pattern, calls[anchored])
		}
	}
	if calls["^(?:[a-z]+)$"] != 1 {
		t.Fatalf("valid pattern not reused across rejected manifests: %v", calls)
	}
	checkManifestPatternAccounting(t, cache)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.items) != 1 || len(cache.pending) != 0 || cache.pendingBytes != 0 {
		t.Fatalf("invalid patterns retained: items=%d pending=%d/%d", len(cache.items), len(cache.pending), cache.pendingBytes)
	}
}

func TestManifestReloadFreshMetadataAndSnapshot(t *testing.T) {
	cache := newManifestPatternCache(0, 0)
	calls := map[string]int{}
	cache.compiler = func(pattern string) (*regexp.Regexp, error) {
		calls[pattern]++
		return regexp.Compile(pattern)
	}
	useManifestPatternCache(t, cache)
	root := wstestutil.CanonicalTempDir(t)
	path, badPath := filepath.Join(root, "reload.json"), filepath.Join(root, "rejected.json")
	fixture := func(revised bool) configManifestFile {
		lo, hi, def, description := int64(1), int64(9), "2", "Original description."
		members, mode, pattern, value := []string{"fast", "safe"}, "fast", "[a-z]+", "abc"
		if revised {
			lo, hi, def, description = 10, 20, "12", "Revised description."
			members, mode, pattern, value = []string{"slow", "steady"}, "steady", "[0-9]+", "123"
		}
		modeJSON, _ := json.Marshal(mode)
		code := manifestReloadString("reload.code", pattern, value)
		code.Description = description
		stable := manifestReloadString("reload.stable", "[a-z]+", "def")
		stable.Description = description
		return configManifestFile{SchemaVersion: 1, Namespace: "reload.", Keys: []configManifestKey{
			{Key: "reload.limit", Type: declaredTypeInteger, Minimum: &lo, Maximum: &hi, Default: json.RawMessage(def), Description: description},
			{Key: "reload.mode", Type: declaredTypeEnum, Enum: members, Default: modeJSON, Description: description},
			code, stable,
		}}
	}
	writeBad := func(pattern string) {
		manifestReloadWrite(t, badPath, configManifestFile{SchemaVersion: 1, Namespace: "broken.",
			Keys: []configManifestKey{manifestReloadString("broken.code", pattern, "abc")}})
	}
	manifestReloadWrite(t, path, fixture(false))
	writeBad("(")
	first, firstDiag := manifestReloadServer(t, path, badPath)
	before, err := json.Marshal(first.declared.keys)
	if err != nil {
		t.Fatal(err)
	}
	beforeRejected := append([]string(nil), first.declared.rejected...)
	if len(beforeRejected) != 1 || !strings.Contains(beforeRejected[0], `pattern "("`) {
		t.Fatalf("first rejection missing: %v", beforeRejected)
	}
	check := func(server *Server, revised bool) {
		t.Helper()
		want := fixture(revised)
		for _, raw := range want.Keys {
			key, ok := server.declared.lookup(raw.Key)
			if !ok || key.Description != raw.Description || key.Pattern != raw.Pattern ||
				!reflect.DeepEqual(key.Minimum, raw.Minimum) || !reflect.DeepEqual(key.Maximum, raw.Maximum) ||
				!reflect.DeepEqual(key.Enum, raw.Enum) || key.Manifest != path {
				t.Fatalf("fresh metadata mismatch for %s: %+v; want %+v", raw.Key, key, raw)
			}
			switch raw.Type {
			case declaredTypeInteger:
				wantDefault := int64(2)
				accepted, rejected := "2", "12"
				if revised {
					wantDefault, accepted, rejected = 12, "12", "2"
				}
				if key.DefaultValue != wantDefault || key.Default != fmt.Sprint(wantDefault) {
					t.Fatalf("integer default: %+v", key)
				}
				if _, err := key.parse(accepted); err != nil {
					t.Fatalf("fresh bounds rejected %s: %v", accepted, err)
				}
				if _, err := key.parse(rejected); err == nil {
					t.Fatalf("fresh bounds accepted %s", rejected)
				}
				if _, err := key.parse(fmt.Sprint(*raw.Maximum + 1)); err == nil {
					t.Fatal("maximum bound not enforced")
				}
			case declaredTypeEnum:
				var value string
				if err := json.Unmarshal(raw.Default, &value); err != nil {
					t.Fatal(err)
				}
				if key.Default != value || key.DefaultValue != value {
					t.Fatalf("enum default: %+v", key)
				}
				for _, member := range raw.Enum {
					if _, err := key.parse(member); err != nil {
						t.Fatalf("fresh enum rejected member %q: %v", member, err)
					}
				}
				oldMember := "slow"
				if revised {
					oldMember = "fast"
				}
				if _, err := key.parse(oldMember); err == nil {
					t.Fatalf("fresh enum accepted %q", oldMember)
				}
			case declaredTypeString:
				var value string
				if err := json.Unmarshal(raw.Default, &value); err != nil {
					t.Fatal(err)
				}
				if key.DefaultValue != value || key.Default != value || key.patternRE == nil {
					t.Fatalf("string default/pattern: %+v", key)
				}
				if _, err := key.parse(value); err != nil {
					t.Fatal(err)
				}
				if _, err := key.parse("!" + value); err == nil {
					t.Fatal("pattern lost full-value anchoring")
				}
			}
		}
	}
	check(first, false)
	manifestReloadWrite(t, path, fixture(true))
	writeBad("[")
	second, secondDiag := manifestReloadServer(t, path, badPath)
	check(second, true)
	check(first, false)
	after, err := json.Marshal(first.declared.keys)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !reflect.DeepEqual(first.declared.rejected, beforeRejected) ||
		firstDiag.String() == secondDiag.String() || len(second.declared.rejected) != 1 ||
		!strings.Contains(second.declared.rejected[0], `pattern "["`) {
		t.Fatalf("snapshot or fresh rejection changed incorrectly: old=%v new=%v", first.declared.rejected, second.declared.rejected)
	}
	oldCode, _ := first.declared.lookup("reload.code")
	newCode, _ := second.declared.lookup("reload.code")
	oldStable, _ := first.declared.lookup("reload.stable")
	newStable, _ := second.declared.lookup("reload.stable")
	if oldCode.patternRE == newCode.patternRE || oldStable.patternRE != newStable.patternRE {
		t.Fatal("cache did not distinguish changed pattern from fresh metadata with unchanged pattern")
	}
	for _, value := range []string{"abc", "123"} {
		_, oldErr := oldCode.parse(value)
		_, newErr := newCode.parse(value)
		if (oldErr == nil) == (newErr == nil) {
			t.Fatalf("pattern snapshot not distinct for %q", value)
		}
	}
	// Repair the previously rejected file. A new load must accept it, while both
	// earlier servers retain their independent startup rejection snapshots.
	writeBad("[a-z]+")
	third, thirdDiag := manifestReloadServer(t, path, badPath)
	check(third, true)
	if len(third.declared.rejected) != 0 || thirdDiag.Len() != 0 || len(third.declared.keys) != 5 {
		t.Fatalf("repaired manifest not re-read: rejected=%v diagnostics=%s keys=%d", third.declared.rejected, thirdDiag, len(third.declared.keys))
	}
	if len(first.declared.rejected) != 1 || len(second.declared.rejected) != 1 {
		t.Fatal("repair changed earlier rejection snapshots")
	}
	for pattern, count := range calls {
		if count != 1 {
			t.Fatalf("reload compiler calls for %q=%d, want 1", pattern, count)
		}
	}
	if len(calls) != 4 {
		t.Fatalf("reload compiled unexpected patterns: %v", calls)
	}
	checkManifestPatternAccounting(t, cache)
}
