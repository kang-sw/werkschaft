package mcp

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
)

// readManifestJSON decodes a shipped manifest into generic JSON so synthetic
// fixtures preserve fields without naming each one here.
func readManifestJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}

func manifestKeyObjects(t *testing.T, path string, manifest map[string]any) []map[string]any {
	t.Helper()
	raw, ok := manifest["keys"].([]any)
	if !ok {
		t.Fatalf("%s: keys is not an array", path)
	}
	out := make([]map[string]any, 0, len(raw))
	for i, entry := range raw {
		obj, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("%s: keys[%d] is not an object", path, i)
		}
		out = append(out, obj)
	}
	return out
}

// claudePackageDefaults pins the retained package's conservative defaults.
var claudePackageDefaults = []struct {
	key   string
	value any
	optIn string
	tuned any
}{
	{"claude.compaction_advisory_enabled", false, "true", true},
	{"claude.manual_injection_enabled", true, "false", false},
	{"claude.mailbox_drain", "notice", "direct", "direct"},
	{"claude.display_summary_enabled", false, "true", true},
	{"claude.status_band_enabled", false, "true", true},
	{"claude.mcp_watchdog_enabled", false, "true", true},
	{"claude.dashboard_enabled", true, "false", false},
}

// TestShippedClaudePackageDefaults pins the shipped knob defaults, both as
// loaded and as a keyless config.get answers them on an untuned server.
func TestShippedClaudePackageDefaults(t *testing.T) {
	t.Parallel()
	for _, pkg := range []struct {
		name string
		path string
	}{
		{"wsflow", claudeManifestPath},
	} {
		t.Run(pkg.name, func(t *testing.T) {
			declared := loadDeclaredConfig(pkg.path)
			server, _, sessionKey := newParallelManifestServer(t, pkg.path)
			for i, want := range claudePackageDefaults {
				key, ok := declared.lookup(want.key)
				if !ok {
					t.Fatalf("%s does not declare %s", pkg.path, want.key)
				}
				if key.DefaultValue != want.value {
					t.Errorf("%s default = %v, want %v", want.key, key.DefaultValue, want.value)
				}
				got := configGetJSON(t, server, 931000+i, map[string]any{"key": want.key})
				if got.Value != want.value || got.Scope != "builtin" {
					t.Errorf("config.get(%s) = %+v, want %v from builtin", want.key, got, want.value)
				}
				if resp := keyedCall(t, server, 931010+i, sessionKey, "config.tune", map[string]any{"key": want.key, "value": want.optIn}); toolIsError(t, resp) {
					t.Fatalf("config.tune(%s=%s) = %s", want.key, want.optIn, resp)
				}
				if got := configGetJSON(t, server, 931020+i, map[string]any{"key": want.key, "session_key": sessionKey}); got.Value != want.tuned || got.Scope != "project" {
					t.Errorf("config.get(%s) after tune = %+v, want %v from project", want.key, got, want.tuned)
				}
			}
			// The drain is an enum: a value outside direct and notice is refused.
			if resp := keyedCall(t, server, 931100, sessionKey, "config.tune", map[string]any{"key": "claude.mailbox_drain", "value": "push"}); !toolIsError(t, resp) {
				t.Fatalf("config.tune(mailbox_drain=push) = %s, want a rejection", resp)
			}
			if resp := keyedCall(t, server, 931101, sessionKey, "config.tune", map[string]any{"key": "claude.mailbox_drain", "value": "notice"}); toolIsError(t, resp) {
				t.Fatalf("config.tune(mailbox_drain=notice) = %s", resp)
			}
		})
	}
}

// TestShippedClaudeWatchdogInterval pins the watchdog interval: a
// positive-integer default of 10 minutes, as loaded and as a
// keyless config.get answers it, and a tune below 1 refused.
func TestShippedClaudeWatchdogInterval(t *testing.T) {
	t.Parallel()
	const key = "claude.mcp_watchdog_interval_minutes"
	for _, path := range []string{claudeManifestPath} {
		t.Run(path, func(t *testing.T) {
			declared := loadDeclaredConfig(path)
			k, ok := declared.lookup(key)
			if !ok {
				t.Fatalf("%s does not declare %s", path, key)
			}
			if k.DefaultValue != int64(10) {
				t.Errorf("%s default = %v (%T), want 10", key, k.DefaultValue, k.DefaultValue)
			}
			server, _, sessionKey := newParallelManifestServer(t, path)
			if got := configGetJSON(t, server, 932000, map[string]any{"key": key}); got.Value != float64(10) || got.Scope != "builtin" {
				t.Errorf("config.get(%s) = %+v, want 10 from builtin", key, got)
			}
			if resp := keyedCall(t, server, 932001, sessionKey, "config.tune", map[string]any{"key": key, "value": "0"}); !toolIsError(t, resp) {
				t.Fatalf("config.tune(%s=0) = %s, want a rejection", key, resp)
			}
			if resp := keyedCall(t, server, 932002, sessionKey, "config.tune", map[string]any{"key": key, "value": "1"}); toolIsError(t, resp) {
				t.Fatalf("config.tune(%s=1) = %s", key, resp)
			}
		})
	}
}

// TestShippedAgyStallCutoffConfig pins the log-confirmed cutoff on, HTTP/2
// frame trace off, and ACP multiplexer off. All are booleans, and a
// non-boolean tune is refused.
func TestShippedAgyStallCutoffConfig(t *testing.T) {
	t.Parallel()
	defaults := map[string]bool{
		"agy.stall_log_check":   true,
		"agy.http2_frame_trace": false,
		"agy.acp_multiplexer":   false,
	}
	for _, pkg := range []struct {
		name string
		path string
	}{{"wsflow", agyManifestPath}} {
		t.Run(pkg.name, func(t *testing.T) {
			declared := loadDeclaredConfig(pkg.path)
			if len(declared.rejected) != 0 {
				t.Fatalf("%s rejected %v", pkg.path, declared.rejected)
			}
			server, _, sessionKey := newParallelManifestServer(t, pkg.path)
			callID := 934000
			for key, want := range defaults {
				k, ok := declared.lookup(key)
				if !ok {
					t.Fatalf("%s does not declare %s", pkg.path, key)
				}
				if k.Type != declaredTypeBoolean || k.DefaultValue != want {
					t.Fatalf("%s contract = %+v, want boolean with default %v", key, k, want)
				}
				if got := configGetJSON(t, server, callID, map[string]any{"key": key}); got.Value != want || got.Scope != "builtin" {
					t.Fatalf("config.get(%s) = %+v", key, got)
				}
				callID++
				if resp := keyedCall(t, server, callID, sessionKey, "config.tune", map[string]any{"key": key, "value": "maybe"}); !toolIsError(t, resp) {
					t.Fatalf("config.tune(%s=maybe) = %s, want a rejection", key, resp)
				}
				callID++
				if resp := keyedCall(t, server, callID, sessionKey, "config.tune", map[string]any{"key": key, "value": strconv.FormatBool(!want)}); toolIsError(t, resp) {
					t.Fatalf("config.tune(%s=%v) = %s", key, !want, resp)
				}
				callID++
			}
		})
	}
}

// TestShippedAgyModelWaitConfig pins the package-local agy watchdog manifest:
// waiting stays off, retries default to three, and both keys are
// non-negative integers with explicit opt-in available through config.tune.
func TestShippedAgyModelWaitConfig(t *testing.T) {
	t.Parallel()
	defaults := map[string]int64{
		"agy.model_wait_timeout_seconds": 0,
		"agy.model_wait_retries":         3,
	}
	for _, pkg := range []struct {
		name string
		path string
	}{{"wsflow", agyManifestPath}} {
		t.Run(pkg.name, func(t *testing.T) {
			declared := loadDeclaredConfig(pkg.path)
			if len(declared.rejected) != 0 {
				t.Fatalf("%s rejected %v", pkg.path, declared.rejected)
			}
			server, _, sessionKey := newParallelManifestServer(t, pkg.path)
			callID := 933000
			for key, want := range defaults {
				k, ok := declared.lookup(key)
				if !ok {
					t.Fatalf("%s does not declare %s", pkg.path, key)
				}
				if k.Type != declaredTypeInteger || k.Minimum == nil || *k.Minimum != 0 || k.DefaultValue != want {
					t.Fatalf("%s contract = %+v, want integer >= 0 with default %d", key, k, want)
				}
				if got := configGetJSON(t, server, callID, map[string]any{"key": key}); got.Value != float64(want) || got.Scope != "builtin" {
					t.Fatalf("config.get(%s) = %+v", key, got)
				}
				callID++
				if resp := keyedCall(t, server, callID, sessionKey, "config.tune", map[string]any{"key": key, "value": "-1"}); !toolIsError(t, resp) {
					t.Fatalf("config.tune(%s=-1) = %s, want a rejection", key, resp)
				}
				callID++
				if resp := keyedCall(t, server, callID, sessionKey, "config.tune", map[string]any{"key": key, "value": "0"}); toolIsError(t, resp) {
					t.Fatalf("config.tune(%s=0) = %s", key, resp)
				}
				callID++
				if resp := keyedCall(t, server, callID, sessionKey, "config.tune", map[string]any{"key": key, "value": "120"}); toolIsError(t, resp) {
					t.Fatalf("config.tune(%s=120) = %s", key, resp)
				}
				callID++
				if got := configGetJSON(t, server, callID, map[string]any{"key": key, "session_key": sessionKey}); got.Value != float64(120) || got.Scope != "project" {
					t.Fatalf("config.get(%s) after tune = %+v", key, got)
				}
				callID++
			}
		})
	}
}
