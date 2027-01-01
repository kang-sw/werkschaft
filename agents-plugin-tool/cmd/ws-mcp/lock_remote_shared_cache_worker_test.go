package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestSharedCachePruneLauncherWire(t *testing.T) {
	o := pruneFixture(t)
	want := []wslockremote.SharedCacheBudget{{Path: filepath.Join(o.Root, "cache"), MaxBytes: 7}}
	s := wslockremote.Control{RemoteRoot: o.Root, PruneTTLHours: 168, DiskGuard: &wslockremote.DiskGuard{SharedCacheBudgets: want}}
	var diagnostic bytes.Buffer
	launches := 0
	startRemotePruneWith(s, o.LockRoot, &diagnostic, func(cmd *exec.Cmd) error {
		launches++
		if cmd.Dir != o.Root || len(cmd.Args) != 3 || cmd.Args[1] != "lock-remote-prune" {
			t.Fatalf("launcher=%+v", cmd)
		}
		calls := 0
		if code := lockRemotePruneWith(cmd.Args[2:], func(got remotePruneOptions) error {
			calls++
			if got.Root != o.Root || got.LockRoot != o.LockRoot || got.TTLHours != 168 || !reflect.DeepEqual(got.SharedCacheBudgets, want) {
				t.Fatalf("decoded=%+v", got)
			}
			return nil
		}); code != 0 || calls != 1 {
			t.Fatalf("code=%d calls=%d", code, calls)
		}
		return nil
	})
	if launches != 1 || diagnostic.Len() != 0 {
		t.Fatalf("launches=%d diagnostic=%s", launches, &diagnostic)
	}
	startRemotePruneWith(s, o.LockRoot, &diagnostic, func(*exec.Cmd) error { return errors.New("fixture launch failure") })
	if !strings.Contains(diagnostic.String(), "fixture launch failure") {
		t.Fatal(diagnostic.String())
	}
}

func TestSharedCachePruneDecodeIsolation(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		count     int
		failure   bool
	}{
		{"omitted", "", 0, false},
		{"empty", "[]", 0, false},
		{"valid", `[{"path":"/caches/build","max_bytes":7}]`, 1, false},
		{"null", "null", 0, true},
		{"object", "{}", 0, true},
		{"malformed", "[", 0, true},
		{"bad_cap", `[{"path":"/caches/build","max_bytes":"7"},{"path":"/caches/good","max_bytes":2}]`, 2, true},
		{"missing_path", `[{"max_bytes":1}]`, 1, true},
		{"missing_cap", `[{"path":"/caches/build"}]`, 1, true},
		{"null_entry", `[null]`, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := remoteDecodePruneSharedCaches(json.RawMessage(tc.raw))
			if len(got) != tc.count || (err != nil) != tc.failure {
				t.Fatalf("budgets=%+v err=%v", got, err)
			}
			if tc.name == "bad_cap" && (got[0].Path != "/caches/build" || got[0].MaxBytes != 0 || got[1].MaxBytes != 2) {
				t.Fatalf("lost invalid overlap path or good sibling: %+v", got)
			}
			o := pruneFixture(t)
			// The actual CLI decoder must still call independent maintenance.
			payload := map[string]any{"Root": o.Root, "LockRoot": o.LockRoot, "TTLHours": 168}
			if tc.raw != "" {
				if !json.Valid([]byte(tc.raw)) {
					return
				}
				payload["SharedCacheBudgets"] = json.RawMessage(tc.raw)
			}
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			lockRemotePruneWith([]string{string(raw)}, func(got remotePruneOptions) error {
				calls++
				if (got.sharedCachePayloadError != nil) != tc.failure || got.TTLHours != 168 {
					t.Fatalf("payload=%+v", got)
				}
				return nil
			})
			if calls != 1 {
				t.Fatalf("independent sweep calls=%d", calls)
			}
		})
	}
	for _, count := range []int{64, 65} {
		raw, _ := json.Marshal(make([]wslockremote.SharedCacheBudget, count))
		got, err := remoteDecodePruneSharedCaches(raw)
		if count == 64 && (err != nil || len(got) != 64) {
			t.Fatalf("64=%+v %v", got, err)
		}
		if count == 65 && (err == nil || len(got) != 0 || !strings.Contains(err.Error(), "64")) {
			t.Fatalf("65=%+v %v", got, err)
		}
	}
	if _, err := remoteDecodePruneSharedCaches(bytes.Repeat([]byte(" "), remoteSharedCacheJSONLimit+1)); err == nil {
		t.Fatal("oversized cache JSON accepted")
	}
}

func TestSharedCacheCleanupNegotiation(t *testing.T) {
	for _, cleanupOnly := range []bool{false, true} {
		for _, supported := range []bool{false, true} {
			for _, required := range []bool{false, true} {
				t.Run(strings.Join([]string{map[bool]string{false: "cache", true: "cleanup"}[cleanupOnly], map[bool]string{false: "legacy", true: "capable"}[supported], map[bool]string{false: "optional", true: "required"}[required]}, "/"), func(t *testing.T) {
					f := newControllerFixture(t)
					policy := &wslockremote.DiskGuard{PostFetchCleanup: cleanupOnly, RequireGuard: required}
					if !cleanupOnly {
						policy.SharedCacheBudgets = []wslockremote.SharedCacheBudget{{Path: filepath.Join(f.remote, "build-cache"), MaxBytes: 7}}
					}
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
					if required && !supported {
						if starts != 0 || !strings.Contains(a.stderr.String(), "require_guard") {
							t.Fatalf("starts=%d stderr=%s", starts, a.stderr.String())
						}
						return
					}
					var want *wslockremote.DiskGuard
					if supported {
						want = policy
					}
					if starts != 1 || !reflect.DeepEqual(forwarded, want) {
						t.Fatalf("starts=%d forwarded=%+v want=%+v", starts, forwarded, want)
					}
					if warned := strings.Contains(a.stderr.String(), "unsupported/not enforced"); warned == supported {
						t.Fatalf("supported=%v stderr=%s", supported, a.stderr.String())
					}
				})
			}
		}
	}
	empty := wslockremote.Control{DiskGuard: &wslockremote.DiskGuard{}}
	if warning, err := negotiateRemoteDiskGuard(nil, &empty); err != nil || warning != "" || empty.DiskGuard != nil {
		t.Fatalf("unconfigured negotiation=%q %v %+v", warning, err, empty)
	}
}

func TestSharedCacheWorkerConsumerAndTransferLeases(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold} {
		t.Run(mode, func(t *testing.T) {
			s := diskGuardWorkerStart(t)
			o := pruneFixture(t)
			o.Root = s.RemoteRoot
			root := sharedCacheEnroll(t, o, "build-cache")
			s.DiskGuard = &wslockremote.DiskGuard{SharedCacheBudgets: []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: 1}}}
			s.Mode = mode
			p := directGuardWorker(t, remoteGuardDeps{})
			if mode == wslockremote.ModeHold {
				s.Argv = nil
			}
			s.StdinOpen = mode == wslockremote.ModeRun
			if mode == wslockremote.ModeRun {
				s.Fetch = []string{"tree/result"}
			}
			p.send(t, s)
			if mode == wslockremote.ModeHold {
				p.state(t, "held")
				sharedCacheBusy(t, o, root)
			} else {
				state := p.state(t, "syncing")
				sharedCacheBusy(t, o, root)
				controllerPut(t, filepath.Join(state.WorkDir, "tree", "input"), "input")
				controllerPut(t, filepath.Join(state.WorkDir, "tree", "result"), "artifact")
				p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				p.state(t, "running")
				sharedCacheBusy(t, o, root)
				if err := p.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
					t.Fatal(err)
				}
				p.state(t, "fetching")
				sharedCacheBusy(t, o, root)
				if err := wslockremote.FetchPaths(p.ctx, remoteProcessOpener{t, p}, t.TempDir(), s.Fetch); err != nil {
					t.Fatal(err)
				}
				sharedCacheBusy(t, o, root)
			}
			p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			p.control(t, wslockremote.ControlExit)
			diskGuardWorkerJoined(t, p, false)
			sharedCacheTrimLease(t, o, root)
		})
	}
}

func TestSharedCachePayloadAdapterAndPrivateEnvironment(t *testing.T) {
	o := pruneFixture(t)
	root := sharedCacheEnroll(t, o, "cache")
	s := wslockremote.Control{RemoteRoot: o.Root, DiskGuard: &wslockremote.DiskGuard{SharedCacheBudgets: []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: 1}}}}
	set, err := acquireRemoteSharedCaches(s, o.LockRoot, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := set.PayloadEnv(o.Root, o.LockRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := set.Release(); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(o.Root, "payload")
	controllerPut(t, filepath.Join(work, "tree", "input"), "input")
	env := append(remoteWithoutPayloadPrivateEnv(os.Environ()), remotePayloadSharedCachesEnv+"="+raw, "WS_SYS_LOCK_WORK_DIR="+work)
	code, out, diagnostic := claimTestAdapter(t, work, work, env, os.Args[0], "claim-fixture")
	if code != 0 {
		t.Fatalf("adapter code=%d out=%s diagnostic=%s", code, out, diagnostic)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	for key := range got {
		if remotePayloadPrivateKey(key) {
			t.Fatalf("private key leaked to payload: %s", key)
		}
	}
	for _, p := range remoteEnv([]string{remotePayloadSharedCachesEnv + "=forged"}, map[string]string{strings.ToLower(remotePayloadSharedCachesEnv): "forged"}, o.Root, o.Root, work) {
		key, _, _ := strings.Cut(p, "=")
		if remotePayloadPrivateKey(key) {
			t.Fatalf("caller injected private env: %s", p)
		}
	}
	exclusive := sharedCacheTrimLease(t, o, root)
	_ = exclusive
	code, out, diagnostic = claimTestAdapter(t, work, work, env, os.Args[0], "claim-fixture")
	if code != 126 || out != "" || !strings.Contains(diagnostic, "busy") {
		t.Fatalf("busy adapter code=%d out=%q diagnostic=%s", code, out, diagnostic)
	}
}
