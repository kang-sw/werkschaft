package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWave2dFeatureGates(t *testing.T) {
	cases := []struct {
		name, goos, token string
		profile           wslockremote.Profile
		start             wslockremote.Control
	}{
		{name: "links", token: wslockremote.FeatureRemoteLinks, start: wslockremote.Control{RemoteLinks: map[string]string{"cache": "/cache"}}},
		{name: "cpu windows", goos: "windows", token: wslockremote.FeatureMaxCPU, start: wslockremote.Control{MaxCPUCount: 4}},
		{name: "cpu linux", goos: "linux", token: wslockremote.FeatureMaxCPU, start: wslockremote.Control{MaxCPUCount: 4}},
		{name: "guard", token: wslockremote.FeatureGuard, start: wslockremote.Control{GuardProcesses: []string{"app"}}},
		{name: "guard literal metachar", token: wslockremote.FeatureGuard, start: wslockremote.Control{GuardProcesses: []string{"inspect*", "*", "["}}},
		{name: "fetch excludes", token: wslockremote.FeatureFetchFilter, profile: wslockremote.Profile{FetchExcludes: []string{"*.pdb"}}},
		{name: "fetch includes", token: wslockremote.FeatureFetchFilter, profile: wslockremote.Profile{FetchIncludes: []string{"*.dll"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hello := wslockremote.Control{OS: tc.goos}
			err := checkWave2dRemoteFeatures(hello, tc.profile, tc.start)
			if err == nil || !strings.Contains(err.Error(), "upgrade remote_bin_path") || !strings.Contains(err.Error(), tc.token) {
				t.Fatalf("gate=%v", err)
			}
			if tc.goos == "linux" && !strings.Contains(err.Error(), "enforced only on Windows") {
				t.Fatal(err)
			}
			hello.Features = []string{tc.token}
			if err := checkWave2dRemoteFeatures(hello, tc.profile, tc.start); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := checkWave2dRemoteFeatures(wslockremote.Control{}, wslockremote.Profile{}, wslockremote.Control{}); err != nil {
		t.Fatal(err)
	}
	for _, goos := range []string{"windows", "linux", "darwin"} {
		features := remoteWorkerFeatures(goos)
		if slices.Contains(features, wslockremote.FeatureMaxCPU) != (goos == "windows") {
			t.Fatal(goos, features)
		}
		for _, token := range []string{wslockremote.FeatureRemoteLinks, wslockremote.FeatureGuard, wslockremote.FeatureGuardWildcards, wslockremote.FeatureFetchFilter, wslockremote.FeatureTransferZstd, wslockremote.FeatureBulkMuxWindow, wslockremote.FeatureTarLazyHash} {
			if !slices.Contains(features, token) {
				t.Fatal(goos, token)
			}
		}
	}
	for _, mode := range []string{wslockremote.ModeHold, wslockremote.ModeProbe} {
		if err := checkWave2dRemoteFeatures(wslockremote.Control{}, wslockremote.Profile{FetchExcludes: []string{"*.pdb"}}, wslockremote.Control{Mode: mode}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWave2dRemoteEnv(t *testing.T) {
	profile, caller := map[string]string{"Path": "profile", "REMOTE_OVERRIDE": "profile", "ONLY_PROFILE": "yes"}, map[string]string{"PATH": "caller", "REMOTE_OVERRIDE": "caller"}
	got := mergeLockRemoteEnv(profile, caller, true)
	want := map[string]string{"PATH": "caller", "REMOTE_OVERRIDE": "caller", "ONLY_PROFILE": "yes"}
	if !reflect.DeepEqual(got, want) || profile["Path"] != "profile" {
		t.Fatal(got, profile)
	}
	if got := mergeLockRemoteEnv(nil, nil, true); got != nil {
		t.Fatal(got)
	}
	if got := mergeLockRemoteEnv(profile, caller, false); len(got) != 4 {
		t.Fatal(got)
	}
	for i := 0; i < 10; i++ {
		if got := mergeLockRemoteEnv(map[string]string{"Path": "upper", "path": "lower"}, nil, true); !reflect.DeepEqual(got, map[string]string{"path": "lower"}) {
			t.Fatal(got)
		}
	}
	got["ws_sys_lock_work_dir"] = "untrusted"
	env := remoteEnv([]string{"PATH=host", "ONLY_PROFILE=host", "WS_SYS_LOCK_WORK_DIR=host"}, got, "root", "common", "work")
	seen := map[string]string{}
	for _, pair := range env {
		key, value, _ := strings.Cut(pair, "=")
		folded := strings.ToUpper(key)
		if _, exists := seen[folded]; exists {
			t.Fatal("duplicate", env)
		}
		seen[folded] = value
	}
	if seen["PATH"] != "caller" || seen["ONLY_PROFILE"] != "yes" || seen["WS_SYS_LOCK_WORK_DIR"] != "work" || seen["GOCACHE"] != remoteGoCacheDir("root") || seen["GOFLAGS"] != "-trimpath" {
		t.Fatal(seen)
	}
}

func TestWave2dPrepareLinksEnvAndGuards(t *testing.T) {
	f := newControllerFixture(t)
	p := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverTar, RemoteLinks: map[string]string{"cache": wstestutil.CanonicalTempDir(t)}, MaxCPUCount: 3, RemoteEnv: map[string]string{"REMOTE_OVERRIDE": "profile", "ONLY_PROFILE": "yes"}, GuardProcesses: []string{"app"}, GuardProcessGlobs: []string{"tool-*", "APP-?"}, GuardOverrideFile: "allow", PruneGocacheMaxBytes: 4096, PruneGocacheProtectHours: 12}
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold, wslockremote.ModeProbe} {
		opts := f.opts
		opts.Remote.Hold, opts.Remote.Probe = mode == wslockremote.ModeHold, mode == wslockremote.ModeProbe
		opts.Remote.Env = map[string]string{"REMOTE_OVERRIDE": "caller"}
		_, start, err := prepareLockRemote(&opts)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(start.GuardProcesses, p.GuardProcesses) || !reflect.DeepEqual(start.GuardProcessGlobs, p.GuardProcessGlobs) || start.GuardOverrideFile != "allow" || start.PruneGocacheMaxBytes != 4096 || start.PruneGocacheProtectHours != 12 {
			t.Fatal(start)
		}
		if mode != wslockremote.ModeHold && (start.Env["REMOTE_OVERRIDE"] != "caller" || start.Env["ONLY_PROFILE"] != "yes") {
			t.Fatal(start.Env)
		}
		if (mode != wslockremote.ModeHold && start.MaxCPUCount != 3) || (mode == wslockremote.ModeRun && !reflect.DeepEqual(start.RemoteLinks, p.RemoteLinks)) {
			t.Fatal(start)
		}
	}
	for _, dir := range []string{"cache", "cache/nested"} {
		controllerPut(t, filepath.Join(f.work, dir, "source"), "data")
		opts := f.opts
		opts.Remote.Sync = []string{dir}
		if _, _, err := prepareLockRemote(&opts); err == nil || !strings.Contains(err.Error(), "overlaps remote_links") {
			t.Fatal(dir, err)
		}
	}
}

func TestWave2dControllerFilteredFetch(t *testing.T) {
	for _, dest := range []string{"", "copies/nested"} {
		name := "default"
		if dest != "" {
			name = "prefixed"
		}
		t.Run(name, func(t *testing.T) {
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverTar, FetchIncludes: []string{"result", "*.pdb"}, FetchExcludes: []string{"*.pdb"}}})
			opts := f.opts
			opts.Remote.Sync, opts.Remote.Fetch = []string{"tree"}, []string{"tree"}
			opts.Remote.FetchDest = dest
			fetchRoot := filepath.Join(f.work, dest)
			controllerPut(t, filepath.Join(fetchRoot, "tree", "result"), "old")
			controllerPut(t, filepath.Join(fetchRoot, "tree", "debug.pdb"), "old symbols")
			controllerPut(t, filepath.Join(fetchRoot, "tree", "unrelated"), "keep")
			controllerPut(t, filepath.Join(f.work, "tree", "result"), "old")
			controllerPut(t, filepath.Join(f.work, "tree", "debug.pdb"), "old symbols")
			controllerPut(t, filepath.Join(f.work, "tree", "unrelated"), "keep")
			a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlRun {
					remote := filepath.Join(f.remote, "Projects", "my-project", wslockremote.WorktreeKey(f.work)+"__heavy", "tree")
					if err := os.WriteFile(filepath.Join(remote, "debug.pdb"), []byte("new symbols"), 0600); err != nil {
						return err
					}
					if err := os.WriteFile(filepath.Join(remote, "unrelated"), []byte("remote unrelated"), 0600); err != nil {
						return err
					}
				}
				return c.SendControl(m)
			}})
			a.wait(t, 0)
			for name, want := range map[string]string{"result": "artifact", "debug.pdb": "old symbols", "unrelated": "keep"} {
				raw, err := os.ReadFile(filepath.Join(fetchRoot, "tree", name))
				if err != nil || string(raw) != want {
					t.Fatalf("%s=%q %v", name, raw, err)
				}
			}
			if dest != "" {
				raw, err := os.ReadFile(filepath.Join(f.work, "tree", "result"))
				if err != nil || string(raw) != "old" {
					t.Fatalf("unprefixed result=%q %v", raw, err)
				}
			}
		})
	}
}

func TestWave2dControllerGuardBlockedAllModes(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeProbe, wslockremote.ModeHold} {
		for _, kind := range []string{"literal", "glob"} {
			t.Run(mode+"/"+kind, func(t *testing.T) {
				f := newControllerFixture(t)
				base := filepath.Base(f.self)
				p := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverTar}
				var process string
				if kind == "literal" {
					process = base
					p.GuardProcesses = []string{process}
				} else {
					process = normalizeGuardProcessName(base) + "*"
					p.GuardProcessGlobs = []string{process}
				}
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
				opts := f.opts
				opts.Remote.Hold, opts.Remote.Probe = mode == wslockremote.ModeHold, mode == wslockremote.ModeProbe
				var final wsdashboard.LockWakeBody
				deps := lockRemoteControllerDeps{Wakes: func(o lockControllerOptions) *lockWakes {
					return newLockWakesSender(o, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
						return func(_ context.Context, b wsdashboard.LockWakeBody) { final = b }
					})
				}}
				a := f.start(t, opts, deps)
				a.wait(t, 75)
				stderr := a.stderr.String()
				if strings.Count(stderr, "guard_blocked: guarded process") != 1 {
					t.Fatal(stderr)
				}
				if mode != wslockremote.ModeProbe && (final.Outcome != wslock.OutcomeFail || final.GuardReason != wslock.GuardReasonBlocked || final.GuardProcess != process) {
					t.Fatalf("wake=%+v stderr=%s", final, stderr)
				}
				if mode == wslockremote.ModeProbe {
					result, ok := wslockremote.ParseProbeResult([]byte(stderr), opts.Domain, 75)
					if !ok || result.GuardReason != wslock.GuardReasonBlocked || result.GuardProcess != process || result.Code != 75 {
						t.Fatal(stderr)
					}
				} else if outcome, _, ok := wslock.ParseResult([]byte(stderr), opts.Domain, 75); !ok || outcome != wslock.OutcomeFail {
					t.Fatal(stderr)
				}
				pruneExists(t, filepath.Join(f.remote, "Projects"), false)
			})
		}
	}
}

func TestWave2dRemoteEnvRemergesFromWindowsHello(t *testing.T) {
	f := newControllerFixture(t)
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone, RemoteEnv: map[string]string{"Path": "profile", "ONLY_PROFILE": "yes"}}})
	opts := f.opts
	opts.Remote.Env = map[string]string{"PATH": "caller"}
	opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_OS=windows", "LOCK_REMOTE_TEST_CODE=0")
	_, prepared, err := prepareLockRemote(&opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared.Env) != 3 {
		t.Fatalf("pre-hello merge should preserve POSIX casing without os_hint: %v", prepared.Env)
	}
	var sent map[string]string
	a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
		if m.Type == wslockremote.ControlStart {
			sent = m.Env
		}
		return c.SendControl(m)
	}})
	a.wait(t, 0)
	if !reflect.DeepEqual(sent, map[string]string{"PATH": "caller", "ONLY_PROFILE": "yes"}) {
		t.Fatalf("Windows hello merge=%v", sent)
	}
}

func TestWave2dControllerRejectsMissingFeaturesBeforeStart(t *testing.T) {
	for _, name := range []string{"links", "cpu windows", "cpu linux", "guard", "fetch"} {
		t.Run(name, func(t *testing.T) {
			f := newControllerFixture(t)
			p := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone}
			goos := "windows"
			switch name {
			case "links":
				p.RemoteLinks = map[string]string{"cache": wstestutil.CanonicalTempDir(t)}
			case "cpu windows":
				p.MaxCPUCount = 2
			case "cpu linux":
				p.MaxCPUCount = 2
				goos = "linux"
			case "guard":
				p.GuardProcesses = []string{"app"}
			case "fetch":
				p.FetchExcludes = []string{"*.pdb"}
			}
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
			opts := f.opts
			opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_OS="+goos, "LOCK_REMOTE_TEST_CODE=0")
			sentStart := false
			a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlStart {
					sentStart = true
				}
				return c.SendControl(m)
			}})
			a.wait(t, 3)
			if sentStart || !strings.Contains(a.stderr.String(), "upgrade remote_bin_path") {
				t.Fatalf("sent=%v stderr=%s", sentStart, a.stderr.String())
			}
		})
	}
}

func TestWave2dControllerSynthesizesGuardNotice(t *testing.T) {
	for _, glob := range []bool{false, true} {
		for _, terminated := range []bool{false, true} {
			name, reason, outcome, code := "guard-blocked", wslock.GuardReasonBlocked, wslock.OutcomeFail, 75
			if terminated {
				name, reason, outcome, code = "guard-terminated", wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76
			}
			subName := name
			if glob {
				subName = "glob-" + name
			}
			t.Run(subName, func(t *testing.T) {
				f := newControllerFixture(t)
				p := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone}
				features := wslockremote.FeatureGuard
				if glob {
					p.GuardProcessGlobs = []string{"app*"}
					features += "," + wslockremote.FeatureGuardWildcards
				} else {
					p.GuardProcesses = []string{"app"}
				}
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
				opts := f.opts
				opts.Env = remoteTestEnv(f, name, "LOCK_REMOTE_TEST_FEATURES="+features)
				var final wsdashboard.LockWakeBody
				a := f.start(t, opts, lockRemoteControllerDeps{Wakes: func(o lockControllerOptions) *lockWakes {
					return newLockWakesSender(o, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
						return func(_ context.Context, b wsdashboard.LockWakeBody) { final = b }
					})
				}})
				a.wait(t, code)
				if strings.Count(a.stderr.String(), reason+": guarded process") != 1 || final.GuardReason != reason || final.GuardProcess != "app" || final.Outcome != outcome {
					t.Fatalf("wake=%+v stderr=%s", final, a.stderr.String())
				}
			})
		}
	}
}

func TestWave2dGuardGlobFeatureGates(t *testing.T) {
	if wslockremote.FeatureGuardWildcards != "guard_wildcards" {
		t.Fatalf("FeatureGuardWildcards = %q, want guard_wildcards", wslockremote.FeatureGuardWildcards)
	}
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold, wslockremote.ModeProbe} {
		t.Run(mode, func(t *testing.T) {
			literal := wslockremote.Control{Mode: mode, GuardProcesses: []string{"inspect*", "*", "["}}
			withEmptyGlobs := wslockremote.Control{Mode: mode, GuardProcesses: []string{"app"}, GuardProcessGlobs: []string{}}
			plainGlobOnly := wslockremote.Control{Mode: mode, GuardProcessGlobs: []string{"app.exe"}}
			globs := wslockremote.Control{Mode: mode, GuardProcesses: []string{"inspect*"}, GuardProcessGlobs: []string{"app-*", "tool-?.exe"}}
			for _, tc := range []struct {
				name     string
				features []string
				start    wslockremote.Control
				want     string
			}{
				{"literal metacharacters use guard only", []string{wslockremote.FeatureGuard}, literal, ""},
				{"empty glob list stays literal-only", []string{wslockremote.FeatureGuard}, withEmptyGlobs, ""},
				{"plain glob only requires guard token", nil, plainGlobOnly, wslockremote.FeatureGuard},
				{"plain glob only requires wildcard token", []string{wslockremote.FeatureGuard}, plainGlobOnly, wslockremote.FeatureGuardWildcards},
				{"plain glob only allowed with both tokens", []string{wslockremote.FeatureGuard, wslockremote.FeatureGuardWildcards}, plainGlobOnly, ""},
				{"globs require guard token", nil, globs, wslockremote.FeatureGuard},
				{"globs require wildcard token", []string{wslockremote.FeatureGuard}, globs, wslockremote.FeatureGuardWildcards},
				{"globs require both tokens in order", []string{wslockremote.FeatureGuardWildcards}, globs, wslockremote.FeatureGuard},
				{"globs allowed with both tokens", []string{wslockremote.FeatureGuard, wslockremote.FeatureGuardWildcards}, globs, ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					err := checkWave2dRemoteFeatures(wslockremote.Control{OS: "windows", Features: tc.features}, wslockremote.Profile{}, tc.start)
					if tc.want == "" {
						if err != nil {
							t.Fatal(err)
						}
						return
					}
					if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "upgrade remote_bin_path") {
						t.Fatalf("gate=%v want token %s", err, tc.want)
					}
				})
			}
		})
	}
}

func TestWave2dGuardGlobControllerNegotiation(t *testing.T) {
	featuresFor := func(mode string, guard, wildcards bool) string {
		var features []string
		if guard {
			features = append(features, wslockremote.FeatureGuard)
		}
		if wildcards {
			features = append(features, wslockremote.FeatureGuardWildcards)
		}
		switch mode {
		case wslockremote.ModeHold:
			features = append(features, wslockremote.FeatureHold)
		case wslockremote.ModeProbe:
			features = append(features, wslockremote.FeatureProbe)
		}
		return strings.Join(features, ",")
	}
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold, wslockremote.ModeProbe} {
		for _, tc := range []struct {
			name, features, wantToken string
		}{
			{"plain-glob-missing-wildcards-before-start", featuresFor(mode, true, false), wslockremote.FeatureGuardWildcards},
			{"plain-glob-missing-guard-before-start", featuresFor(mode, false, true), wslockremote.FeatureGuard},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				f := newControllerFixture(t)
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone, GuardProcessGlobs: []string{"app.exe"}}})
				opts := f.opts
				opts.Remote.Hold, opts.Remote.Probe = mode == wslockremote.ModeHold, mode == wslockremote.ModeProbe
				opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_CODE=0", "LOCK_REMOTE_TEST_FEATURES="+tc.features)
				sentStart := false
				a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlStart {
						sentStart = true
					}
					return c.SendControl(m)
				}})
				a.wait(t, 3)
				if stderr := a.stderr.String(); sentStart || !strings.Contains(stderr, tc.wantToken) || !strings.Contains(stderr, "upgrade remote_bin_path") {
					t.Fatalf("sent=%v stderr=%s", sentStart, stderr)
				}
			})
		}
		t.Run(mode+"/both-tokens-propagate-lists", func(t *testing.T) {
			f := newControllerFixture(t)
			p := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone, GuardProcesses: []string{"inspect*", "*", "["}, GuardProcessGlobs: []string{"app-*", "TOOL-?.EXE"}}
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
			opts := f.opts
			opts.Remote.Hold, opts.Remote.Probe = mode == wslockremote.ModeHold, mode == wslockremote.ModeProbe
			opts.Env = remoteTestEnv(f, "guard-blocked", "LOCK_REMOTE_TEST_FEATURES="+featuresFor(mode, true, true))
			var startRaw []byte
			a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlStart {
					startRaw, _ = json.Marshal(m)
				}
				return c.SendControl(m)
			}})
			a.wait(t, wslock.GuardBlockedExitCode)
			if startRaw == nil {
				t.Fatal("start was not sent")
			}
			var start wslockremote.Control
			if err := json.Unmarshal(startRaw, &start); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(start.GuardProcesses, p.GuardProcesses) || !reflect.DeepEqual(start.GuardProcessGlobs, p.GuardProcessGlobs) || !strings.Contains(string(startRaw), `"guard_process_globs"`) {
				t.Fatalf("start=%+v raw=%s", start, startRaw)
			}
		})
	}
}
