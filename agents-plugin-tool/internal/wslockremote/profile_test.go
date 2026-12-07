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
