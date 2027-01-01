package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func diskGuardStoreRaw(t *testing.T, raw string) {
	t.Helper()
	path, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		SchemaVersion int               `json:"schema_version"`
		Overrides     map[string]string `json:"overrides"`
	}
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	config.Overrides[wslockremote.DiskGuardsConfigKey] = raw
	body, err = json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

func diskGuardStorePolicy(t *testing.T, p *wslockremote.DiskGuard) {
	t.Helper()
	body, err := json.Marshal(map[string]*wslockremote.DiskGuard{"build": p})
	if err != nil {
		t.Fatal(err)
	}
	diskGuardStoreRaw(t, string(body))
}

func TestDiskGuardControllerPrepare(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold, wslockremote.ModeProbe} {
		for _, configured := range []bool{false, true} {
			t.Run(mode+"/"+strconv.FormatBool(configured), func(t *testing.T) {
				f := newControllerFixture(t)
				policy := diskGuardPolicy(100, filepath.Join(f.remote, "backing"))
				if configured {
					diskGuardStorePolicy(t, policy)
				}
				opts := f.opts
				opts.Remote.Hold, opts.Remote.Probe = mode == wslockremote.ModeHold, mode == wslockremote.ModeProbe
				_, start, err := prepareLockRemote(&opts)
				if err != nil {
					t.Fatal(err)
				}
				want := (*wslockremote.DiskGuard)(nil)
				if configured {
					want = policy
				}
				if !reflect.DeepEqual(start.DiskGuard, want) {
					t.Fatalf("forwarded policy=%+v want=%+v", start.DiskGuard, want)
				}
			})
		}
	}
}

func TestDiskGuardControllerRuntimeConfig(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		valid     bool
	}{
		{"malformed_json", "{", false},
		{"array", "[]", false},
		{"null_policy", `{"build":null}`, false},
		{"fractional_floor", `{"build":{"min_free_bytes":1.5}}`, false},
		{"zero_floor", `{"build":{"min_free_bytes":0}}`, false},
		{"missing_mount_floor", `{"build":{"backing_mounts":[{"path":"/backing"}]}}`, false},
		{"invalid_require_guard", `{"build":{"require_guard":"yes"}}`, false},
		{"unknown_fields", `{"build":{"min_free_bytes":100,"future_policy":{"x":1}}}`, true},
		{"other_profile", `{"other":{"min_free_bytes":100}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			diskGuardStoreRaw(t, tc.raw)
			opts := f.opts
			_, start, err := prepareLockRemote(&opts)
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
				if tc.name == "unknown_fields" {
					if !reflect.DeepEqual(start.DiskGuard, diskGuardPolicy(100, "")) {
						t.Fatalf("unknown field altered known policy: %+v", start.DiskGuard)
					}
				} else if start.DiskGuard != nil {
					t.Fatalf("another profile's policy leaked: %+v", start.DiskGuard)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), wslockremote.DiskGuardsConfigKey) {
				t.Fatalf("invalid runtime policy accepted or unidentified: %v", err)
			}
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 2)
			if !strings.Contains(a.stderr.String(), wslockremote.DiskGuardsConfigKey) {
				t.Fatal(a.stderr.String())
			}
			if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
				t.Fatalf("malformed runtime policy reached fake transport: %v", err)
			}
		})
	}
}

// The SSH program is the local test binary, using the existing native-exit
// protocol fake. It never resolves or starts a real SSH client.
func TestDiskGuardControllerLegacyNegotiation(t *testing.T) {
	for _, supported := range []bool{false, true} {
		for _, required := range []bool{false, true} {
			t.Run("supported_"+strconv.FormatBool(supported)+"/required_"+strconv.FormatBool(required), func(t *testing.T) {
				f := newControllerFixture(t)
				policy := diskGuardPolicy(100, "")
				policy.RequireGuard = required
				diskGuardStorePolicy(t, policy)
				opts := f.opts
				features := wslockremote.FeatureGuard
				if supported {
					features += "," + wslockremote.FeatureDiskGuard
				}
				opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_CODE=0", "LOCK_REMOTE_TEST_FEATURES="+features)
				starts := 0
				var forwarded *wslockremote.DiskGuard
				a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlStart {
						starts++
						forwarded = m.DiskGuard
					}
					return c.SendControl(m)
				}})
				wantCode := 0
				if required && !supported {
					wantCode = 3
				}
				a.wait(t, wantCode)
				diagnostic := a.stderr.String()
				if required && !supported {
					if starts != 0 || !strings.Contains(diagnostic, "require_guard") || !strings.Contains(diagnostic, "disk_guard") {
						t.Fatalf("required unsupported policy: starts=%d stderr=%s", starts, diagnostic)
					}
				} else {
					want := (*wslockremote.DiskGuard)(nil)
					if supported {
						want = policy
					}
					if starts != 1 || !reflect.DeepEqual(forwarded, want) {
						t.Fatalf("starts=%d forwarded=%+v want=%+v", starts, forwarded, want)
					}
					warned := strings.Contains(diagnostic, "disk guard configured but unsupported/not enforced")
					if warned == supported {
						t.Fatalf("legacy warning=%v supported=%v stderr=%s", warned, supported, diagnostic)
					}
				}
			})
		}
	}
}

func TestDiskGuardControllerRefusalReachesCaller(t *testing.T) {
	for _, targetKind := range []string{"root", "backing", "missing_backing"} {
		t.Run(targetKind, func(t *testing.T) {
			f := newControllerFixture(t)
			target, floor := f.remote, int64(math.MaxInt64)
			policy := diskGuardPolicy(floor, "")
			if targetKind != "root" {
				target = filepath.Join(f.remote, targetKind)
				if targetKind == "backing" {
					if err := os.Mkdir(target, 0700); err != nil {
						t.Fatal(err)
					}
				}
				policy = &wslockremote.DiskGuard{BackingMounts: []wslockremote.BackingMount{{Path: target, MinFreeBytes: floor}}}
			}
			diskGuardStorePolicy(t, policy)
			// f.opts.SSHProgram points to f.self; the fake transports the real worker.
			a := f.start(t, f.opts, lockRemoteControllerDeps{})
			a.wait(t, 3)
			diagnostic := a.stderr.String()
			for _, part := range []string{"remote worker disk_guard", "entry", strconv.Quote(target), strconv.FormatInt(floor, 10)} {
				if !strings.Contains(diagnostic, part) {
					t.Fatalf("caller diagnostic %q omits %q", diagnostic, part)
				}
			}
			if targetKind == "missing_backing" && !strings.Contains(diagnostic, "available bytes unknown") {
				t.Fatal(diagnostic)
			}
		})
	}
}

func TestDiskGuardWorkerCapability(t *testing.T) {
	if wslockremote.ProtocolVersion != 1 {
		t.Fatalf("disk guard changed protocol: %d", wslockremote.ProtocolVersion)
	}
	for _, goos := range []string{"linux", "windows", "darwin"} {
		if !wslockremote.HasFeature(remoteWorkerFeatures(goos), wslockremote.FeatureDiskGuard) {
			t.Fatalf("%s worker does not advertise disk_guard", goos)
		}
	}
}
