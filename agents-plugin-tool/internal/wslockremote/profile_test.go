package wslockremote

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestProfileValidation(t *testing.T) {
	base := map[string]any{"host": "build-host", "remote_root": "/srv/build"}
	cases := []struct {
		field string
		value any
	}{
		{"host", ""}, {"host", "-oProxyCommand=evil"}, {"user", "-oProxyCommand=evil"}, {"identity_file", "-oProxyCommand=evil"},
		{"host", "build host"}, {"host", "host;echo"}, {"user", "a\nb"}, {"identity_file", "/tmp/a$HOME"},
		{"port", -1}, {"port", 65536}, {"port", 1.5}, {"keepalive_sec", 4}, {"keepalive_sec", 3601},
		{"remote_root", "relative"}, {"remote_root", "/srv/../tmp"}, {"remote_root", "C:\\\\build\\\\..\\\\tmp"},
		{"remote_root", "/srv/$(echo)"}, {"remote_bin_path", "bin/ws-mcp"}, {"os_hint", "freebsd"},
		{"sync_excludes", []string{""}}, {"sync_excludes", []string{"a\nb"}}, {"sync_excludes", []string{strings.Repeat("a", 257)}},
		{"sync_excludes", make([]string, 129)}, {"host", nil},
	}
	for _, tc := range cases {
		t.Run(tc.field+"/"+stringify(tc.value), func(t *testing.T) {
			fields := map[string]any{}
			for k, v := range base {
				fields[k] = v
			}
			fields[tc.field] = tc.value
			raw, _ := json.Marshal(map[string]any{"build": fields})
			if _, err := ParseProfiles(string(raw)); err == nil {
				t.Fatalf("read accepted %s", raw)
			}
			if err := ValidateProfilesJSON(string(raw)); err == nil {
				t.Fatalf("write accepted %s", raw)
			}
		})
	}
	for _, raw := range []string{"null", "[]", "true", "", "{", `{"build":null}`, `{"build":[]}`, `{} {}`} {
		if _, err := ParseProfiles(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, name := range []string{"", "-a", ".a", "a/b", "a b", strings.Repeat("a", 65)} {
		if ValidateProfileName(name) == nil {
			t.Errorf("accepted name %q", name)
		}
	}
	for _, name := range []string{"a", "_build", "Build-1.test_2", strings.Repeat("a", 64)} {
		if err := ValidateProfileName(name); err != nil {
			t.Fatal(err)
		}
	}
}
func stringify(v any) string { b, _ := json.Marshal(v); return string(b) }
func TestProfilesForwardCompatibility(t *testing.T) {
	raw := `{"build":{"host":"build-host","remote_root":"/srv/build","future":{"value":true}}}`
	if _, err := ParseProfiles(raw); err != nil {
		t.Fatal(err)
	}
	if err := ValidateProfilesJSON(raw); err == nil {
		t.Fatal("write accepted unknown field")
	}
	for _, root := range []string{"/srv/build", "C:/build", `C:\build`} {
		raw, _ := json.Marshal(map[string]Profile{"build": {Host: "build-host", RemoteRoot: root, IdentityFile: `C:\keys\id_ed25519`, Port: 65535, KeepaliveSec: 3600, OSHint: "windows", SyncExcludes: []string{"*.tmp"}}})
		if err := ValidateProfilesJSON(string(raw)); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSSHArgs(t *testing.T) {
	p := Profile{Host: "build-host", Port: 22, User: "builder", IdentityFile: "/keys/id", KeepaliveSec: 60}
	want := []string{"-T", "-o", "BatchMode=yes", "-o", "ServerAliveInterval=20", "-o", "ServerAliveCountMax=3", "-p", "22", "-i", "/keys/id", "-l", "builder", "--", "build-host", "ws-mcp", "lock"}
	if got := p.SSHArgs("ws-mcp", "lock"); !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	if (Profile{}).Keepalive() != 60*time.Second {
		t.Fatal("default")
	}
	p.KeepaliveSec = 5
	if p.Keepalive() != 5*time.Second {
		t.Fatal("explicit")
	}
	got := (Profile{Host: "build-host"}).SSHArgs()
	if !reflect.DeepEqual(got[len(got)-2:], []string{"--", "build-host"}) {
		t.Fatal(got)
	}
}

func TestSSHProfileRejectsMetacharacters(t *testing.T) {
	for _, field := range []string{"host", "user", "identity_file"} {
		for _, c := range "; &|" + string(rune(96)) + "$()<>\"'\\*?[]{}!#~\n\r\t\x00" {
			// Backslash is the Windows separator for identity_file.
			if field == "identity_file" && c == 92 {
				continue
			}
			fields := map[string]any{"host": "build-host", "remote_root": "/srv/build", field: "a" + string(c) + "b"}
			raw, _ := json.Marshal(map[string]any{"build": fields})
			if err := ValidateProfilesJSON(string(raw)); err == nil {
				t.Errorf("%s accepted %q", field, c)
			}
		}
	}
}

func TestProfileDefaultTimeout(t *testing.T) {
	for _, sec := range []int{0, 1, 604800} {
		raw, _ := json.Marshal(map[string]Profile{"build": {Host: "host", RemoteRoot: "/build", DefaultTimeoutSec: sec}})
		if err := ValidateProfilesJSON(string(raw)); err != nil {
			t.Fatal(err)
		}
		profiles, err := ParseProfiles(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		if profiles["build"].EffectiveTimeoutSec(0) != sec || profiles["build"].EffectiveTimeoutSec(5) != 5 {
			t.Fatal(profiles)
		}
		var old map[string]struct {
			Host string `json:"host"`
		}
		if err := json.Unmarshal(raw, &old); err != nil || old["build"].Host != "host" {
			t.Fatal(old, err)
		}
	}
	for _, v := range []string{"-1", "604801", "1.5", "null"} {
		raw := `{"build":{"host":"host","remote_root":"/build","default_timeout_sec":` + v + `}}`
		if err := ValidateProfilesJSON(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func wave2bProfileJSON(fields map[string]any) string {
	profile := map[string]any{"host": "build-host", "remote_root": "/srv/build"}
	for field, value := range fields {
		profile[field] = value
	}
	raw, _ := json.Marshal(map[string]any{"build": profile})
	return string(raw)
}

func assertWave2bProfileRejected(t *testing.T, fields map[string]any) {
	t.Helper()
	raw := wave2bProfileJSON(fields)
	if _, err := ParseProfiles(raw); err == nil {
		t.Fatalf("lenient read accepted %s", raw)
	}
	if err := ValidateProfilesJSON(raw); err == nil {
		t.Fatalf("strict read accepted %s", raw)
	}
}

func TestWave2bProfileFields(t *testing.T) {
	valid := []struct {
		name   string
		fields map[string]any
	}{
		{"sync driver auto", map[string]any{"sync_driver": SyncDriverAuto}},
		{"sync driver rsync", map[string]any{"sync_driver": SyncDriverRsync}},
		{"sync driver sftp", map[string]any{"sync_driver": SyncDriverSftp}},
		{"sync driver tar", map[string]any{"sync_driver": SyncDriverTar}},
		{"sync driver none", map[string]any{"sync_driver": SyncDriverNone}},
		{"sync driver external", map[string]any{"sync_driver": SyncDriverExternal, "sync_external_cmd": "sync-tool push"}},
		{"sync external command", map[string]any{"sync_driver": SyncDriverExternal, "sync_external_cmd": strings.Repeat("x", 4096)}},
		{"symlink policy preserve", map[string]any{"symlink_policy": SymlinkPreserve}},
		{"symlink policy skip", map[string]any{"symlink_policy": SymlinkSkip}},
		{"symlink policy error", map[string]any{"symlink_policy": SymlinkError}},
		{"prune ttl default", map[string]any{"prune_ttl_hours": 0}},
		{"prune ttl minimum", map[string]any{"prune_ttl_hours": 1}},
		{"prune ttl maximum", map[string]any{"prune_ttl_hours": 87600}},
		{"prune max bytes default", map[string]any{"prune_max_bytes": int64(0)}},
		{"prune max bytes maximum", map[string]any{"prune_max_bytes": int64(9223372036854775807)}},
		{"probe cpu percent default", map[string]any{"probe_cpu_percent": 0}},
		{"probe cpu percent minimum", map[string]any{"probe_cpu_percent": 10}},
		{"probe cpu percent maximum", map[string]any{"probe_cpu_percent": 12800}},
		{"probe cpu window default", map[string]any{"probe_cpu_window_sec": 0}},
		{"probe cpu window minimum", map[string]any{"probe_cpu_window_sec": 2}},
		{"probe cpu window maximum", map[string]any{"probe_cpu_window_sec": 600}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			raw := wave2bProfileJSON(tc.fields)
			if _, err := ParseProfiles(raw); err != nil {
				t.Fatalf("lenient read rejected %s: %v", raw, err)
			}
			if err := ValidateProfilesJSON(raw); err != nil {
				t.Fatalf("strict read rejected %s: %v", raw, err)
			}
		})
	}

	invalid := []struct {
		name   string
		fields map[string]any
	}{
		{"sync driver enum", map[string]any{"sync_driver": "bogus"}},
		{"sync driver type", map[string]any{"sync_driver": 1}},
		{"sync driver null", map[string]any{"sync_driver": nil}},
		{"sync external command too long", map[string]any{"sync_driver": SyncDriverExternal, "sync_external_cmd": strings.Repeat("x", 4097)}},
		{"sync external command newline", map[string]any{"sync_driver": SyncDriverExternal, "sync_external_cmd": "sync\n-tool"}},
		{"sync external command type", map[string]any{"sync_driver": SyncDriverExternal, "sync_external_cmd": 1}},
		{"sync external command null", map[string]any{"sync_driver": SyncDriverExternal, "sync_external_cmd": nil}},
		{"sync driver external missing command", map[string]any{"sync_driver": SyncDriverExternal}},
		{"sync external command without external driver", map[string]any{"sync_external_cmd": "sync-tool"}},
		{"symlink policy enum", map[string]any{"symlink_policy": "follow"}},
		{"symlink policy type", map[string]any{"symlink_policy": 1}},
		{"symlink policy null", map[string]any{"symlink_policy": nil}},
		{"prune ttl below minimum", map[string]any{"prune_ttl_hours": -1}},
		{"prune ttl above maximum", map[string]any{"prune_ttl_hours": 87601}},
		{"prune ttl type", map[string]any{"prune_ttl_hours": 1.5}},
		{"prune ttl null", map[string]any{"prune_ttl_hours": nil}},
		{"prune max bytes negative", map[string]any{"prune_max_bytes": -1}},
		{"prune max bytes overflow", map[string]any{"prune_max_bytes": json.Number("9223372036854775808")}},
		{"prune max bytes type", map[string]any{"prune_max_bytes": "1"}},
		{"prune max bytes null", map[string]any{"prune_max_bytes": nil}},
		{"probe cpu percent below minimum", map[string]any{"probe_cpu_percent": 9}},
		{"probe cpu percent above maximum", map[string]any{"probe_cpu_percent": 12801}},
		{"probe cpu percent type", map[string]any{"probe_cpu_percent": 1.5}},
		{"probe cpu percent null", map[string]any{"probe_cpu_percent": nil}},
		{"probe cpu window below minimum", map[string]any{"probe_cpu_window_sec": 1}},
		{"probe cpu window above maximum", map[string]any{"probe_cpu_window_sec": 601}},
		{"probe cpu window type", map[string]any{"probe_cpu_window_sec": 1.5}},
		{"probe cpu window null", map[string]any{"probe_cpu_window_sec": nil}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			assertWave2bProfileRejected(t, tc.fields)
		})
	}
}

func TestWave2bProfileUnknownFieldsStrictVsLenient(t *testing.T) {
	raw := wave2bProfileJSON(map[string]any{
		"sync_driver":         SyncDriverTar,
		"future_wave2b_field": map[string]any{"enabled": true},
	})
	profiles, err := ParseProfiles(raw)
	if err != nil {
		t.Fatalf("lenient read rejected unknown field: %v", err)
	}
	if profiles["build"].SyncDriver != SyncDriverTar {
		t.Fatalf("lenient read lost known field: %#v", profiles["build"])
	}
	if err := ValidateProfilesJSON(raw); err == nil {
		t.Fatal("strict read accepted unknown field")
	}
}

func TestWave2bProfileEffectiveDefaultsAndOverrides(t *testing.T) {
	var zero Profile
	if got := zero.EffectiveSyncDriver(); got != SyncDriverAuto {
		t.Fatalf("default sync driver = %q, want %q", got, SyncDriverAuto)
	}
	if got := (Profile{SyncDriver: SyncDriverSftp}).EffectiveSyncDriver(); got != SyncDriverSftp {
		t.Fatalf("configured sync driver = %q", got)
	}
	if got := zero.EffectiveSymlinkPolicy(); got != SymlinkPreserve {
		t.Fatalf("default symlink policy = %q, want %q", got, SymlinkPreserve)
	}
	if got := (Profile{SymlinkPolicy: SymlinkSkip}).EffectiveSymlinkPolicy(); got != SymlinkSkip {
		t.Fatalf("configured symlink policy = %q", got)
	}
	if got := zero.EffectivePruneTTLHours(); got != DefaultPruneTTLHours {
		t.Fatalf("default prune TTL = %d, want %d", got, DefaultPruneTTLHours)
	}
	if got := (Profile{PruneTTLHours: 24}).EffectivePruneTTLHours(); got != 24 {
		t.Fatalf("configured prune TTL = %d", got)
	}
	if percent, window := zero.EffectiveProbeCPU(); percent != DefaultProbeCPUPercent || window != DefaultProbeCPUWindowSec {
		t.Fatalf("default probe CPU = %d%%/%ds, want %d%%/%ds", percent, window, DefaultProbeCPUPercent, DefaultProbeCPUWindowSec)
	}
	if percent, window := (Profile{ProbeCPUPercent: 300, ProbeCPUWindowSec: 30}).EffectiveProbeCPU(); percent != 300 || window != 30 {
		t.Fatalf("configured probe CPU = %d%%/%ds", percent, window)
	}
	if percent, window := (Profile{ProbeCPUPercent: 300}).EffectiveProbeCPU(); percent != 300 || window != DefaultProbeCPUWindowSec {
		t.Fatalf("partial probe CPU override = %d%%/%ds", percent, window)
	}
	if percent, window := (Profile{ProbeCPUWindowSec: 30}).EffectiveProbeCPU(); percent != DefaultProbeCPUPercent || window != 30 {
		t.Fatalf("partial probe CPU override = %d%%/%ds", percent, window)
	}
}

// TestGocacheProfileFields covers validation of the additive shared Go build
// cache prune fields: a negative cap is the disable sentinel and any int64
// cap is writable, while protect hours must stay in 0 (default) or 1..87600.
// Both readers reject null, wrong types, and overflow.
func TestGocacheProfileFields(t *testing.T) {
	valid := []struct {
		name   string
		fields map[string]any
	}{
		{"gocache max bytes default", map[string]any{"prune_gocache_max_bytes": int64(0)}},
		{"gocache max bytes disable sentinel", map[string]any{"prune_gocache_max_bytes": int64(-1)}},
		{"gocache max bytes minimum sentinel", map[string]any{"prune_gocache_max_bytes": int64(-9223372036854775808)}},
		{"gocache max bytes minimum", map[string]any{"prune_gocache_max_bytes": int64(1)}},
		{"gocache max bytes maximum", map[string]any{"prune_gocache_max_bytes": int64(9223372036854775807)}},
		{"gocache protect hours default", map[string]any{"prune_gocache_protect_hours": 0}},
		{"gocache protect hours minimum", map[string]any{"prune_gocache_protect_hours": 1}},
		{"gocache protect hours maximum", map[string]any{"prune_gocache_protect_hours": 87600}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			raw := wave2bProfileJSON(tc.fields)
			if _, err := ParseProfiles(raw); err != nil {
				t.Fatalf("lenient read rejected %s: %v", raw, err)
			}
			if err := ValidateProfilesJSON(raw); err != nil {
				t.Fatalf("strict read rejected %s: %v", raw, err)
			}
		})
	}

	invalid := []struct {
		name   string
		fields map[string]any
	}{
		{"gocache protect hours below minimum", map[string]any{"prune_gocache_protect_hours": -1}},
		{"gocache protect hours above maximum", map[string]any{"prune_gocache_protect_hours": 87601}},
		{"gocache protect hours type", map[string]any{"prune_gocache_protect_hours": 1.5}},
		{"gocache protect hours null", map[string]any{"prune_gocache_protect_hours": nil}},
		{"gocache max bytes overflow", map[string]any{"prune_gocache_max_bytes": json.Number("9223372036854775808")}},
		{"gocache max bytes type", map[string]any{"prune_gocache_max_bytes": "1"}},
		{"gocache max bytes float", map[string]any{"prune_gocache_max_bytes": 1.5}},
		{"gocache protect hours string", map[string]any{"prune_gocache_protect_hours": "1"}},
		{"gocache max bytes null", map[string]any{"prune_gocache_max_bytes": nil}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			assertWave2bProfileRejected(t, tc.fields)
		})
	}
}

// TestGocacheProfileEffectiveDefaultsAndOverrides pins the effective-value
// contract shared by the controller forwarding path.
func TestGocacheProfileEffectiveDefaultsAndOverrides(t *testing.T) {
	var zero Profile
	if got := zero.EffectivePruneGocacheMaxBytes(); got != DefaultPruneGocacheMaxBytes {
		t.Fatalf("default gocache cap = %d, want %d", got, DefaultPruneGocacheMaxBytes)
	}
	if got := zero.EffectivePruneGocacheProtectHours(); got != DefaultPruneGocacheProtectHours {
		t.Fatalf("default gocache protect hours = %d, want %d", got, DefaultPruneGocacheProtectHours)
	}
	if got := (Profile{PruneGocacheMaxBytes: -1}).EffectivePruneGocacheMaxBytes(); got != -1 {
		t.Fatalf("disable sentinel = %d, want -1", got)
	}
	if got := (Profile{PruneGocacheMaxBytes: 40 << 30}).EffectivePruneGocacheMaxBytes(); got != 40<<30 {
		t.Fatalf("configured gocache cap = %d, want %d", got, 40<<30)
	}
	if got := (Profile{PruneGocacheProtectHours: 12}).EffectivePruneGocacheProtectHours(); got != 12 {
		t.Fatalf("configured gocache protect hours = %d, want 12", got)
	}
}

// TestGocacheProfileJSONCompat pins the T0 additive JSON contract: the new
// fields appear under their names when set, stay omitted when zero, survive
// both readers, and are ignored by older readers that do not know them.
func TestGocacheProfileJSONCompat(t *testing.T) {
	p := Profile{Host: "build-host", RemoteRoot: "/srv/build", PruneGocacheMaxBytes: 4096, PruneGocacheProtectHours: 12}
	raw, err := json.Marshal(map[string]Profile{"build": p})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"prune_gocache_max_bytes":4096`, `"prune_gocache_protect_hours":12`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("missing %s in %s", key, raw)
		}
	}
	profiles, err := ParseProfiles(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := profiles["build"]; got.PruneGocacheMaxBytes != 4096 || got.PruneGocacheProtectHours != 12 {
		t.Fatalf("%+v", got)
	}
	if err := ValidateProfilesJSON(string(raw)); err != nil {
		t.Fatal(err)
	}
	zeroRaw, err := json.Marshal(map[string]Profile{"build": {Host: "build-host", RemoteRoot: "/srv/build"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroRaw), "prune_gocache") {
		t.Fatalf("zero fields emitted: %s", zeroRaw)
	}
	// An older reader that does not know the fields keeps the legacy fields.
	var old map[string]struct {
		Host       string `json:"host"`
		RemoteRoot string `json:"remote_root"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old["build"].Host != "build-host" || old["build"].RemoteRoot != "/srv/build" {
		t.Fatal(old, err)
	}
	// Lenient reads tolerate unknown fields alongside the new ones; strict
	// writes still reject the unknown field.
	mixed := wave2bProfileJSON(map[string]any{"prune_gocache_max_bytes": int64(4096), "future_gocache_field": true})
	got, err := ParseProfiles(mixed)
	if err != nil {
		t.Fatalf("lenient read rejected: %v", err)
	}
	if got["build"].PruneGocacheMaxBytes != 4096 {
		t.Fatalf("%+v", got["build"])
	}
	if err := ValidateProfilesJSON(mixed); err == nil {
		t.Fatal("strict read accepted unknown field")
	}
}
