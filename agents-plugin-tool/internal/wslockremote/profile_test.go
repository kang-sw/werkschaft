package wslockremote

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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

func TestProfileCompression(t *testing.T) {
	for _, value := range []string{"", CompressionAuto, CompressionFastest, CompressionDefault, CompressionBetter, CompressionOff} {
		raw := wave2bProfileJSON(map[string]any{"compression": value})
		profiles, err := ParseProfiles(raw)
		if err != nil {
			t.Fatalf("lenient read rejected compression %q: %v", value, err)
		}
		if got := profiles["build"].EffectiveCompression(); got != CompressionAuto {
			if value == "" {
				t.Fatalf("omitted-equivalent compression %q effective as %q", value, got)
			}
		}
		if value != "" && profiles["build"].EffectiveCompression() != value {
			t.Fatalf("compression %q effective as %q", value, profiles["build"].EffectiveCompression())
		}
		if err := ValidateProfilesJSON(raw); err != nil {
			t.Fatalf("strict write rejected compression %q: %v", value, err)
		}
	}

	omitted, err := ParseProfiles(wave2bProfileJSON(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := omitted["build"].EffectiveCompression(); got != CompressionAuto {
		t.Fatalf("omitted compression effective as %q", got)
	}

	unknown := wave2bProfileJSON(map[string]any{"compression": "future"})
	if err := ValidateProfilesJSON(unknown); err == nil || !strings.Contains(err.Error(), "compression must be auto, fastest, default, better, or off") {
		t.Fatalf("strict write accepted or misreported unknown compression: %v", err)
	}
	profiles, err := ParseProfiles(unknown)
	if err != nil {
		t.Fatalf("lenient read rejected unknown compression: %v", err)
	}
	if got := profiles["build"].EffectiveCompression(); got != CompressionAuto {
		t.Fatalf("unknown compression normalized to %q", got)
	}

	null := wave2bProfileJSON(map[string]any{"compression": nil})
	if _, err := ParseProfiles(null); err == nil || !strings.Contains(err.Error(), "compression must not be null") {
		t.Fatalf("lenient read accepted or misreported null compression: %v", err)
	}
	if err := ValidateProfilesJSON(null); err == nil || !strings.Contains(err.Error(), "compression must not be null") {
		t.Fatalf("strict write accepted or misreported null compression: %v", err)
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

func TestWave2dProfileFields(t *testing.T) {
	valid := []struct {
		name   string
		fields map[string]any
	}{
		{"control_transport empty", map[string]any{"control_transport": ""}},
		{"control_transport stdio", map[string]any{"control_transport": ControlTransportStdio}},
		{"control_transport tunnel", map[string]any{"control_transport": ControlTransportTunnel}},
		{"remote_links posix and windows", map[string]any{"remote_links": map[string]string{
			"deps/sdk":        `C:\Program Files (x86)\SDK`,
			"vcpkg_installed": "E:/cache/vcpkg",
			"opt_cache":       "/opt/sdk/cache",
			"utf8_cache":      "/opt/罹먯떆/sdk",
		}}},
		{"remote_env valid", map[string]any{"remote_env": map[string]string{
			"CC":       "cl.exe",
			"EMPTY_OK": "",
			"LARGE":    strings.Repeat("x", 40000),
		}}},
		{"max_cpu_count zero", map[string]any{"max_cpu_count": 0}},
		{"max_cpu_count positive", map[string]any{"max_cpu_count": 28}},
		{"guard_processes valid", map[string]any{"guard_processes": []string{"render.exe", "My App.exe"}}},
		{"guard_override_file relative", map[string]any{"guard_override_file": ".ws-guard-override"}},
		{"guard_override_file nested relative", map[string]any{"guard_override_file": "state/override.flag"}},
		{"guard_override_file posix abs", map[string]any{"guard_override_file": "/var/run/ws-override"}},
		{"guard_override_file windows abs", map[string]any{"guard_override_file": `C:\ProgramData\ws\override.flag`}},
		{"fetch_excludes valid", map[string]any{"fetch_excludes": []string{"*.pdb", "*.lib", "build/*.ilk"}}},
		{"fetch_includes valid", map[string]any{"fetch_includes": []string{"bin/*.exe", "out/"}}},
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
		{"control_transport bogus", map[string]any{"control_transport": "http"}},
		{"control_transport type", map[string]any{"control_transport": 1}},
		{"control_transport null", map[string]any{"control_transport": nil}},
		{"remote_links null", map[string]any{"remote_links": nil}},
		{"remote_links null value", map[string]any{"remote_links": map[string]any{"deps": nil}}},
		{"remote_links abs key", map[string]any{"remote_links": map[string]string{"/deps": "/opt/deps"}}},
		{"remote_links traversal key", map[string]any{"remote_links": map[string]string{"../deps": "/opt/deps"}}},
		{"remote_links dot key", map[string]any{"remote_links": map[string]string{".": "/opt/deps"}}},
		{"remote_links reserved key", map[string]any{"remote_links": map[string]string{".ws-staging/x": "/opt/deps"}}},
		{"remote_links duplicate normalized key", map[string]any{"remote_links": map[string]string{"deps": "/a", "./deps": "/b"}}},
		{"remote_links overlapping keys", map[string]any{"remote_links": map[string]string{"deps": "/a", "deps/sub": "/b"}}},
		{"remote_links overlapping keys non-adjacent sort", map[string]any{"remote_links": map[string]string{"deps": "/a", "deps-other": "/b", "deps/sub": "/c"}}},
		{"remote_links relative target", map[string]any{"remote_links": map[string]string{"deps": "relative/path"}}},
		{"remote_links unc backslash target", map[string]any{"remote_links": map[string]string{"deps": `\\server\share\sdk`}}},
		{"remote_links unc slash target", map[string]any{"remote_links": map[string]string{"deps": "//server/share/sdk"}}},
		{"remote_links drive relative target", map[string]any{"remote_links": map[string]string{"deps": "C:relative"}}},
		{"remote_links traversal target", map[string]any{"remote_links": map[string]string{"deps": "/opt/../etc"}}},
		{"remote_links control char target", map[string]any{"remote_links": map[string]string{"deps": "/opt/a\nb"}}},
		{"remote_links over 64 quota", func() map[string]any {
			m := make(map[string]string, 65)
			for i := 0; i < 65; i++ {
				m[fmt.Sprintf("link-%02d", i)] = "/opt/sdk"
			}
			return map[string]any{"remote_links": m}
		}()},
		{"remote_env null", map[string]any{"remote_env": nil}},
		{"remote_env null value", map[string]any{"remote_env": map[string]any{"FOO": nil}}},
		{"remote_env empty key", map[string]any{"remote_env": map[string]string{"": "1"}}},
		{"remote_env equals key", map[string]any{"remote_env": map[string]string{"A=B": "1"}}},
		{"remote_env newline key", map[string]any{"remote_env": map[string]string{"A\nB": "1"}}},
		{"remote_env cr key", map[string]any{"remote_env": map[string]string{"A\rB": "1"}}},
		{"remote_env nul key", map[string]any{"remote_env": map[string]string{"A\x00B": "1"}}},
		{"remote_env nul value", map[string]any{"remote_env": map[string]string{"A": "x\x00y"}}},
		{"max_cpu_count negative", map[string]any{"max_cpu_count": -1}},
		{"max_cpu_count float", map[string]any{"max_cpu_count": 1.5}},
		{"max_cpu_count null", map[string]any{"max_cpu_count": nil}},
		{"guard_processes null", map[string]any{"guard_processes": nil}},
		{"guard_processes empty entry", map[string]any{"guard_processes": []string{""}}},
		{"guard_processes untrimmed leading", map[string]any{"guard_processes": []string{" app.exe"}}},
		{"guard_processes untrimmed trailing", map[string]any{"guard_processes": []string{"app.exe "}}},
		{"guard_processes slash", map[string]any{"guard_processes": []string{"bin/app.exe"}}},
		{"guard_processes backslash", map[string]any{"guard_processes": []string{`bin\app.exe`}}},
		{"guard_processes control char", map[string]any{"guard_processes": []string{"app\n.exe"}}},
		{"guard_override_file null", map[string]any{"guard_override_file": nil}},
		{"guard_override_file whitespace", map[string]any{"guard_override_file": "   "}},
		{"guard_override_file dot", map[string]any{"guard_override_file": "."}},
		{"guard_override_file traversal relative", map[string]any{"guard_override_file": "../override"}},
		{"guard_override_file traversal nested", map[string]any{"guard_override_file": "dir/../override"}},
		{"guard_override_file traversal windows", map[string]any{"guard_override_file": `C:\dir\..\override`}},
		{"guard_override_file unc", map[string]any{"guard_override_file": `\\server\share\flag`}},
		{"guard_override_file root backslash", map[string]any{"guard_override_file": `\flag`}},
		{"guard_override_file drive relative", map[string]any{"guard_override_file": "C:flag"}},
		{"guard_override_file control char", map[string]any{"guard_override_file": "flag\n"}},
		{"fetch_excludes null", map[string]any{"fetch_excludes": nil}},
		{"fetch_excludes empty", map[string]any{"fetch_excludes": []string{""}}},
		{"fetch_excludes untrimmed", map[string]any{"fetch_excludes": []string{" *.pdb"}}},
		{"fetch_excludes bad glob", map[string]any{"fetch_excludes": []string{"[unclosed"}}},
		{"fetch_excludes control char", map[string]any{"fetch_excludes": []string{"*.pdb\n"}}},
		{"fetch_includes null", map[string]any{"fetch_includes": nil}},
		{"fetch_includes empty", map[string]any{"fetch_includes": []string{""}}},
		{"fetch_includes untrimmed", map[string]any{"fetch_includes": []string{"*.exe "}}},
		{"fetch_includes bad glob", map[string]any{"fetch_includes": []string{"[unclosed"}}},
		{"fetch_includes control char", map[string]any{"fetch_includes": []string{"*.exe\r"}}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			assertWave2bProfileRejected(t, tc.fields)
		})
	}
}

func TestWave2dProfileCompatibilityAndUnknownFields(t *testing.T) {
	raw := wave2bProfileJSON(map[string]any{
		"control_transport":   ControlTransportTunnel,
		"remote_links":        map[string]string{"deps": `C:\SDK`},
		"remote_env":          map[string]string{"CC": "cl.exe"},
		"max_cpu_count":       28,
		"guard_processes":     []string{"render.exe"},
		"guard_override_file": ".ws-override",
		"fetch_excludes":      []string{"*.pdb"},
		"fetch_includes":      []string{"*.exe"},
		"future_wave3_field":  map[string]any{"enabled": true},
	})
	profiles, err := ParseProfiles(raw)
	if err != nil {
		t.Fatalf("lenient read rejected unknown field: %v", err)
	}
	p := profiles["build"]
	if p.ControlTransport != ControlTransportTunnel || p.MaxCPUCount != 28 || p.RemoteLinks["deps"] != `C:\SDK` || p.RemoteEnv["CC"] != "cl.exe" {
		t.Fatalf("lenient read lost Wave 2d fields: %+v", p)
	}
	if err := ValidateProfilesJSON(raw); err == nil {
		t.Fatal("strict write accepted unknown field")
	}

	// Simulate an older binary's lenient Profile struct decoding a Wave 2d JSON blob.
	validRaw := wave2bProfileJSON(map[string]any{
		"control_transport":   ControlTransportTunnel,
		"remote_links":        map[string]string{"deps": `C:\SDK`},
		"remote_env":          map[string]string{"CC": "cl.exe"},
		"max_cpu_count":       28,
		"guard_processes":     []string{"render.exe"},
		"guard_override_file": ".ws-override",
		"fetch_excludes":      []string{"*.pdb"},
		"fetch_includes":      []string{"*.exe"},
	})
	if err := ValidateProfilesJSON(validRaw); err != nil {
		t.Fatalf("ValidateProfilesJSON rejected valid Wave 2d profile: %v", err)
	}
	var oldDecoder map[string]struct {
		Host       string `json:"host"`
		RemoteRoot string `json:"remote_root"`
	}
	if err := json.Unmarshal([]byte(validRaw), &oldDecoder); err != nil {
		t.Fatalf("old decoder failed on Wave 2d JSON: %v", err)
	}
	if oldDecoder["build"].Host != "build-host" || oldDecoder["build"].RemoteRoot != "/srv/build" {
		t.Fatalf("old decoder lost base fields: %+v", oldDecoder["build"])
	}
}

func TestProfileEffectiveControlTransport(t *testing.T) {
	cases := []struct {
		name     string
		p        Profile
		cachedOS string
		want     string
	}{
		{"windows_os_hint_auto_tunnel", Profile{OSHint: "windows"}, "", ControlTransportTunnel},
		{"windows_cached_os_auto_tunnel", Profile{}, "windows", ControlTransportTunnel},
		{"linux_os_hint_auto_stdio", Profile{OSHint: "linux"}, "", ControlTransportStdio},
		{"empty_hint_and_cache_auto_stdio", Profile{}, "", ControlTransportStdio},
		{"explicit_stdio_overrides_windows", Profile{OSHint: "windows", ControlTransport: ControlTransportStdio}, "windows", ControlTransportStdio},
		{"explicit_tunnel_overrides_linux", Profile{OSHint: "linux", ControlTransport: ControlTransportTunnel}, "linux", ControlTransportTunnel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.EffectiveControlTransport(tc.cachedOS); got != tc.want {
				t.Fatalf("EffectiveControlTransport(%q) = %q, want %q", tc.cachedOS, got, tc.want)
			}
		})
	}
}

func TestRemoteLinkHelpers(t *testing.T) {
	if roots := RemoteLinkRoots(nil); roots != nil {
		t.Fatalf("empty RemoteLinkRoots = %v, want nil", roots)
	}
	if ex, err := RemoteLinkExcludesForSync(nil, "."); err != nil || ex != nil {
		t.Fatalf("empty RemoteLinkExcludesForSync = (%v, %v)", ex, err)
	}
	if _, err := RemoteLinkExcludesForSync(nil, ""); err == nil {
		t.Fatal("RemoteLinkExcludesForSync accepted empty syncDir")
	}

	links := map[string]string{
		"./vcpkg_installed/": `E:\vcpkg`,
		"deps/sdk":           `C:\Program Files (x86)\SDK`,
	}
	roots := RemoteLinkRoots(links)
	wantRoots := []string{"deps/sdk", "vcpkg_installed"}
	if !reflect.DeepEqual(roots, wantRoots) {
		t.Fatalf("RemoteLinkRoots = %v, want %v", roots, wantRoots)
	}

	excludes, err := RemoteLinkExcludesForSync(roots, ".")
	if err != nil {
		t.Fatal(err)
	}
	wantExcludes := []string{"/deps/sdk", "/vcpkg_installed"}
	if !reflect.DeepEqual(excludes, wantExcludes) {
		t.Fatalf("RemoteLinkExcludesForSync = %v, want %v", excludes, wantExcludes)
	}
	if err := ValidateExcludes(excludes); err != nil {
		t.Fatalf("ValidateExcludes(%v) failed: %v", excludes, err)
	}
	// Verify anchored patterns match link roots (even when Windows NTFS junctions report dir=false)
	// and do not match sibling or nested same-basename paths.
	if !excluded("deps/sdk", false, excludes) || !excluded("deps/sdk/include/foo.h", false, excludes) {
		t.Fatal("excluded() missed linked path or child")
	}
	if excluded("deps/sdk2", true, excludes) || excluded("other/deps/sdk", true, excludes) {
		t.Fatal("excluded() over-matched unrelated path")
	}

	subExcludes, err := RemoteLinkExcludesForSync(roots, "deps")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(subExcludes, []string{"/sdk"}) {
		t.Fatalf("RemoteLinkExcludesForSync(roots, deps) = %v, want [/sdk]", subExcludes)
	}
	if _, err := RemoteLinkExcludesForSync(roots, "deps/sdk"); err == nil {
		t.Fatal("RemoteLinkExcludesForSync accepted syncDir == link root")
	}
	if _, err := RemoteLinkExcludesForSync(roots, "deps/sdk/sub"); err == nil {
		t.Fatal("RemoteLinkExcludesForSync accepted syncDir inside link root")
	}

	if err := ValidateFetchPatterns([]string{"*.pdb", "out/"}, "fetch_excludes"); err != nil {
		t.Fatalf("ValidateFetchPatterns valid rejected: %v", err)
	}
	if err := ValidateFetchPatterns([]string{"[unclosed"}, "fetch_includes"); err == nil || !strings.Contains(err.Error(), "fetch_includes") {
		t.Fatalf("ValidateFetchPatterns invalid = %v, want error naming fetch_includes", err)
	}

	if err := ValidateHostAbsPath("/opt/sdk:v1"); err != nil {
		t.Fatalf("ValidateHostAbsPath rejected valid POSIX path with colon: %v", err)
	}
	if err := ValidateHostAbsPath(strings.Repeat("a", 4096)); err == nil {
		t.Fatal("ValidateHostAbsPath accepted relative path")
	}
	if err := ValidateHostAbsPath("/" + strings.Repeat("a", 4096)); err == nil {
		t.Fatal("ValidateHostAbsPath accepted >4096 path")
	}
	normLinks, err := ValidateRemoteLinks(map[string]string{"./deps/sdk/": `C:\SDK`})
	if err != nil || normLinks["deps/sdk"] != `C:\SDK` {
		t.Fatalf("ValidateRemoteLinks = (%v, %v)", normLinks, err)
	}
	if err := ValidateRemoteEnv(map[string]string{"OK": strings.Repeat("v", 40000)}); err != nil {
		t.Fatalf("ValidateRemoteEnv rejected large value: %v", err)
	}
	if err := ValidateGuardProcesses([]string{"render.exe"}); err != nil {
		t.Fatalf("ValidateGuardProcesses rejected valid entry: %v", err)
	}
	if err := ValidateGuardOverrideFile(`state\override.flag`); err != nil {
		t.Fatalf("ValidateGuardOverrideFile rejected relative backslash path: %v", err)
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

func TestPruneWatermarkProfileFields(t *testing.T) {
	for _, field := range []string{"prune_min_free_bytes", "warn_free_bytes"} {
		t.Run(field, func(t *testing.T) {
			for _, value := range []int64{0, 1, 9223372036854775807} {
				raw := wave2bProfileJSON(map[string]any{field: value})
				profiles, err := ParseProfiles(raw)
				if err != nil {
					t.Fatal(err)
				}
				if err := ValidateProfilesJSON(raw); err != nil {
					t.Fatal(err)
				}
				got := profiles["build"].PruneMinFreeBytes
				if field == "warn_free_bytes" {
					got = profiles["build"].WarnFreeBytes
				}
				if got != value {
					t.Fatal(got, value)
				}
			}
			for _, value := range []any{-1, nil, "1", 1.5, json.Number("9223372036854775808")} {
				assertWave2bProfileRejected(t, map[string]any{field: value})
			}
		})
	}
}

func TestPruneWatermarkProfileAndControlJSONCompat(t *testing.T) {
	for _, set := range []bool{false, true} {
		p := Profile{Host: "build-host", RemoteRoot: "/srv/build"}
		s := Control{Type: ControlStart, Lane: "lane"}
		if set {
			p.PruneMinFreeBytes, p.WarnFreeBytes = 123, 456
			s.PruneMinFreeBytes, s.WarnFreeBytes = 123, 456
		}
		for _, value := range []any{p, s} {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"prune_min_free_bytes", "warn_free_bytes"} {
				if strings.Contains(string(raw), field) != set {
					t.Fatal(string(raw), field, set)
				}
			}
			var back Control
			if err := json.Unmarshal(raw, &back); err != nil || back.PruneMinFreeBytes != s.PruneMinFreeBytes || back.WarnFreeBytes != s.WarnFreeBytes {
				t.Fatal(back, err)
			}
			var old struct {
				Host string
				Type string
			}
			if err := json.Unmarshal(raw, &old); err != nil || old.Host != p.Host && old.Type != s.Type {
				t.Fatal(old, err)
			}
		}
	}
}

func TestPruneWatermarkValidateStart(t *testing.T) {
	for _, tc := range []struct {
		min, warn int64
		bad       bool
	}{
		{0, 0, false}, {123, 456, false}, {-1, 0, true}, {0, -1, true},
	} {
		s := Control{Type: ControlStart, Domain: "cbda489f-53f0-4c99-9948-e8058f5f1509", Project: "p", WorktreeKey: "key", Lane: "lane", RemoteRoot: t.TempDir(), Argv: []string{"echo"}, PruneMinFreeBytes: tc.min, WarnFreeBytes: tc.warn}
		if err := ValidateStart(&s); (err != nil) != tc.bad {
			t.Fatal(tc, err)
		}
	}
}

// Shared with start-frame validation so both entry points enforce the same
// portable cache-root contract, independent of the test host's path syntax.
func pruneCacheSubpathCases() []struct {
	name  string
	paths []string
	bad   bool
} {
	many := make([]string, 64)
	for i := range many {
		many[i] = "cache" + strings.Repeat("x", i)
	}
	return []struct {
		name  string
		paths []string
		bad   bool
	}{
		{"disabled", nil, false},
		{"empty", []string{}, false},
		{"normal", []string{"target", ".cache", "build/cache"}, false},
		{"normalized", []string{"./target/", "build//cache"}, false},
		{"max_entries", many, false},
		{"too_many", append(append([]string{}, many...), "extra"), true},
		{"max_bytes", []string{strings.Repeat("x", 256)}, false},
		{"too_long", []string{strings.Repeat("x", 257)}, true},
		{"absolute", []string{"/cache"}, true},
		{"drive", []string{"C:/cache"}, true},
		{"backslash", []string{"build\\cache"}, true},
		{"colon", []string{"build:cache"}, true},
		{"parent", []string{".."}, true},
		{"parent_component", []string{"build/../cache"}, true},
		{"newline", []string{"build\ncache"}, true},
		{"nul", []string{"build\x00cache"}, true},
		{"root", []string{"."}, true},
		{"normalized_root", []string{"./"}, true},
		{"empty_entry", []string{""}, true},
		{"staging", []string{".ws-staging"}, true},
		{"nested_staging", []string{"build/.ws-staging/cache"}, true},
		{"ephemeral", []string{".ws-ephemeral"}, true},
		{"nested_ephemeral", []string{"build/.ws-ephemeral/cache"}, true},
		{"duplicate", []string{"target", "./target/"}, true},
		{"case_folded_duplicate", []string{"Target", "target"}, true},
		{"overlap", []string{"build", "build/cache"}, true},
		{"overlap_reverse", []string{"build/cache", "build"}, true},
		{"case_folded_overlap", []string{"Target", "target/debug"}, true},
		{"prefix_only", []string{"build", "builder/cache"}, false},
	}
}

func TestPruneCacheProfileSubpaths(t *testing.T) {
	for _, tc := range pruneCacheSubpathCases() {
		t.Run(tc.name, func(t *testing.T) {
			// A nil Go list represents the disabled field; explicit JSON null is
			// tested separately, because profile writers must reject it.
			paths := tc.paths
			if paths == nil {
				paths = []string{}
			}
			raw := wave2bProfileJSON(map[string]any{"prune_cache_subpaths": paths})
			profiles, err := ParseProfiles(raw)
			if (err != nil) != tc.bad {
				t.Fatal(err)
			}
			if err := ValidateProfilesJSON(raw); (err != nil) != tc.bad {
				t.Fatal(err)
			}
			if !tc.bad && len(profiles["build"].PruneCacheSubpaths) != len(paths) {
				t.Fatal(profiles)
			}
		})
	}
	got, err := ValidatePruneCacheSubpaths([]string{"Target/Build", "Cache"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Target/Build", "Cache"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ValidatePruneCacheSubpaths = %v, want %v", got, want)
	}
	for _, value := range []any{nil, "target", 1, []any{nil}, []any{1}} {
		assertWave2bProfileRejected(t, map[string]any{"prune_cache_subpaths": value})
	}
}

func TestPruneCacheProfileMaxBytes(t *testing.T) {
	for _, value := range []int64{0, 1, 9223372036854775807} {
		raw := wave2bProfileJSON(map[string]any{"prune_cache_max_bytes": value})
		profiles, err := ParseProfiles(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateProfilesJSON(raw); err != nil {
			t.Fatal(err)
		}
		if profiles["build"].PruneCacheMaxBytes != value {
			t.Fatal(profiles)
		}
	}
	for _, value := range []any{-1, nil, "1", 1.5, json.Number("9223372036854775808")} {
		assertWave2bProfileRejected(t, map[string]any{"prune_cache_max_bytes": value})
	}
}

func TestPruneCacheProfileAndControlJSONCompat(t *testing.T) {
	for _, set := range []bool{false, true} {
		p := Profile{Host: "build-host", RemoteRoot: "/srv/build"}
		s := Control{Type: ControlStart, Lane: "lane"}
		if set {
			p.PruneCacheSubpaths, s.PruneCacheSubpaths = []string{"target", ".cache"}, []string{"target", ".cache"}
			p.PruneCacheMaxBytes, s.PruneCacheMaxBytes = 123, 123
		}
		for _, value := range []any{p, s} {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"prune_cache_subpaths", "prune_cache_max_bytes"} {
				if strings.Contains(string(raw), field) != set {
					t.Fatal(string(raw), field, set)
				}
			}
			var back Control
			if err := json.Unmarshal(raw, &back); err != nil || back.PruneCacheMaxBytes != s.PruneCacheMaxBytes || strings.Join(back.PruneCacheSubpaths, ",") != strings.Join(s.PruneCacheSubpaths, ",") {
				t.Fatal(back, err)
			}
			// Pre-cache readers ignore the additions without losing legacy identity.
			var old struct{ Host, Type, Lane string }
			if err := json.Unmarshal(raw, &old); err != nil || (old.Host != "build-host" && (old.Type != ControlStart || old.Lane != "lane")) {
				t.Fatal(old, err)
			}
		}
		raw, err := json.Marshal(map[string]Profile{"build": p})
		if err != nil {
			t.Fatal(err)
		}
		profiles, err := ParseProfiles(string(raw))
		if err != nil || profiles["build"].PruneCacheMaxBytes != p.PruneCacheMaxBytes || strings.Join(profiles["build"].PruneCacheSubpaths, ",") != strings.Join(p.PruneCacheSubpaths, ",") {
			t.Fatal(profiles, err)
		}
		if err := ValidateProfilesJSON(string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	raw := wave2bProfileJSON(map[string]any{"prune_cache_subpaths": []string{"target"}, "prune_cache_max_bytes": 123, "future_cache_field": true})
	if profiles, err := ParseProfiles(raw); err != nil || profiles["build"].PruneCacheMaxBytes != 123 {
		t.Fatal(profiles, err)
	}
	if err := ValidateProfilesJSON(raw); err == nil {
		t.Fatal("strict reader accepted unknown field")
	}
	var future Control
	if err := json.Unmarshal([]byte(`{"type":"start","prune_cache_subpaths":["target"],"prune_cache_max_bytes":123,"future":true}`), &future); err != nil || future.PruneCacheMaxBytes != 123 {
		t.Fatal(future, err)
	}
}

func TestProfileGuardProcessGlobs(t *testing.T) {
	valid := []struct {
		name     string
		literals []string
		globs    []string
	}{
		{"glob patterns", nil, []string{"inspect*", "tgv-*.exe", "app-?", "[a-z]*", "[*]", "*??", "??*"}},
		{"legacy literal metacharacters", []string{"*", "**", "*.exe", "?", "[", "[unclosed", "inspect*", "[a-z]"}, nil},
		{"literals and globs coexist", []string{"*", "[", "inspect*"}, []string{"tgv-*.exe", "app-?"}},
		{"empty glob list", []string{"render.exe"}, []string{}},
		{"uppercase exe suffix", nil, []string{"INSPECT*.EXE", "APP-?.Exe"}},
		{"non-trailing exe suffix", nil, []string{"app.exe.exe", "app..exe"}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{}
			if tc.literals != nil {
				fields["guard_processes"] = tc.literals
			}
			if tc.globs != nil {
				fields["guard_process_globs"] = tc.globs
			}
			raw := wave2bProfileJSON(fields)
			profiles, err := ParseProfiles(raw)
			if err != nil {
				t.Fatalf("lenient read rejected %s: %v", raw, err)
			}
			if err := ValidateProfilesJSON(raw); err != nil {
				t.Fatalf("strict write rejected %s: %v", raw, err)
			}
			p := profiles["build"]
			if !slices.Equal(p.GuardProcesses, tc.literals) || !slices.Equal(p.GuardProcessGlobs, tc.globs) {
				t.Fatalf("parsed literals=%v globs=%v, want %v %v", p.GuardProcesses, p.GuardProcessGlobs, tc.literals, tc.globs)
			}
		})
	}

	invalid := []struct {
		name   string
		fields map[string]any
	}{
		{"null field", map[string]any{"guard_process_globs": nil}},
		{"wrong type string", map[string]any{"guard_process_globs": "inspect*"}},
		{"wrong type number", map[string]any{"guard_process_globs": 1}},
		{"wrong type object", map[string]any{"guard_process_globs": map[string]any{"pattern": "inspect*"}}},
		{"null element", map[string]any{"guard_process_globs": []any{nil}}},
		{"number element", map[string]any{"guard_process_globs": []any{1}}},
		{"object element", map[string]any{"guard_process_globs": []any{map[string]any{}}}},
		{"bool element", map[string]any{"guard_process_globs": []any{true}}},
		{"empty pattern", map[string]any{"guard_process_globs": []string{""}}},
		{"untrimmed pattern", map[string]any{"guard_process_globs": []string{" inspect*"}}},
		{"control character", map[string]any{"guard_process_globs": []string{"inspect*\n"}}},
		{"too long pattern", map[string]any{"guard_process_globs": []string{strings.Repeat("a", 257)}}},
		{"slash separator", map[string]any{"guard_process_globs": []string{"bin/app*"}}},
		{"backslash separator", map[string]any{"guard_process_globs": []string{`bin\app*`}}},
		{"malformed open class", map[string]any{"guard_process_globs": []string{"inspect["}}},
		{"malformed suffix after wildcard", map[string]any{"guard_process_globs": []string{"inspect*["}}},
		{"malformed class with exe suffix", map[string]any{"guard_process_globs": []string{"inspect[.exe"}}},
		{"malformed range with exe suffix", map[string]any{"guard_process_globs": []string{"app[a-.exe"}}},
		{"empty normalized exe suffix", map[string]any{"guard_process_globs": []string{".exe"}}},
		{"empty normalized upper exe suffix", map[string]any{"guard_process_globs": []string{".EXE"}}},
		{"universal star", map[string]any{"guard_process_globs": []string{"*"}}},
		{"universal double star", map[string]any{"guard_process_globs": []string{"**"}}},
		{"universal star exe suffix", map[string]any{"guard_process_globs": []string{"*.exe"}}},
		{"universal star upper exe suffix", map[string]any{"guard_process_globs": []string{"*.EXE"}}},
		{"universal question star", map[string]any{"guard_process_globs": []string{"?*"}}},
		{"universal star question", map[string]any{"guard_process_globs": []string{"*?"}}},
		{"universal question star exe suffix", map[string]any{"guard_process_globs": []string{"?*.exe"}}},
		{"universal star question exe suffix", map[string]any{"guard_process_globs": []string{"*?.exe"}}},
		{"universal repeated star question", map[string]any{"guard_process_globs": []string{"***?"}}},
		{"universal question repeated star", map[string]any{"guard_process_globs": []string{"?**"}}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			assertWave2bProfileRejected(t, tc.fields)
		})
	}
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"case-folded null field", `{"build":{"host":"build-host","remote_root":"/srv/build","Guard_Process_Globs":null}}`},
		{"invalid raw UTF-8", "{\"build\":{\"host\":\"build-host\",\"remote_root\":\"/srv/build\",\"guard_process_globs\":[\"app-\xff\"]}}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseProfiles(tc.raw); err == nil {
				t.Fatalf("lenient read accepted %s", tc.raw)
			}
			if err := ValidateProfilesJSON(tc.raw); err == nil {
				t.Fatalf("strict write accepted %s", tc.raw)
			}
		})
	}
}

func TestProfileGuardProcessGlobBounds(t *testing.T) {
	literals := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("lit-%d.exe", i)
		}
		return out
	}
	globs := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("app-%d*", i)
		}
		return out
	}
	for _, tc := range []struct {
		name                    string
		literalCount, globCount int
		valid                   bool
	}{
		{"combined 128", 64, 64, true},
		{"literals 128", 128, 0, true},
		{"globs 128", 0, 128, true},
		{"combined 129 literal heavy", 128, 1, false},
		{"combined 129 glob heavy", 1, 128, false},
		{"globs 129", 0, 129, false},
		{"literals 129", 129, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{}
			if tc.literalCount > 0 {
				fields["guard_processes"] = literals(tc.literalCount)
			}
			if tc.globCount > 0 {
				fields["guard_process_globs"] = globs(tc.globCount)
			}
			if !tc.valid {
				assertWave2bProfileRejected(t, fields)
				return
			}
			raw := wave2bProfileJSON(fields)
			profiles, err := ParseProfiles(raw)
			if err != nil {
				t.Fatalf("lenient read rejected: %v", err)
			}
			if err := ValidateProfilesJSON(raw); err != nil {
				t.Fatalf("strict write rejected: %v", err)
			}
			p := profiles["build"]
			if len(p.GuardProcesses) != tc.literalCount || len(p.GuardProcessGlobs) != tc.globCount {
				t.Fatalf("counts = %d+%d, want %d+%d", len(p.GuardProcesses), len(p.GuardProcessGlobs), tc.literalCount, tc.globCount)
			}
		})
	}
}
