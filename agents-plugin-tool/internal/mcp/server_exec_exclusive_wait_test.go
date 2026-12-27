package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// Trigger the same synchronous-to-async conversion as the launch window
// by signaling drain after the holder accepts the spawn.
type exclusiveWaitHolders struct {
	lifecycleHolders
	convert func()
}

func (exclusiveWaitHolders) LaunchWith(wsholder.LaunchSpec) (string, error) { return "holder", nil }
func (exclusiveWaitHolders) Replay(string) error                            { return nil }
func (h exclusiveWaitHolders) Spawn(string, wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	if h.convert != nil {
		h.convert()
	}
	return wsholder.ChildStatus{PID: 123}, nil
}

// Feed the real projector the controller's queued wake. Advance the cache
// just after the launch observation so only the Tail preview sees the change.
type exclusiveWaitProjection struct {
	*wslockview.Projector
	t             *testing.T
	beforePreview string
}

func (p *exclusiveWaitProjection) Track(domain string, meta execjob.LockMeta) {
	p.Projector.Track(domain, meta)
	if err := p.Wake(wslockview.WakeMeta{Domain: domain, Profile: meta.Profile, Lane: meta.Lane, Event: "queued", Remote: json.RawMessage(`{"state":"queued","position":4}`)}); err != nil {
		p.t.Error(err)
	}
}

func (p *exclusiveWaitProjection) CachedLockQueue(profile, lane, domain string) execjob.LockQueueObservation {
	q := p.Projector.CachedLockQueue(profile, lane, domain)
	if p.beforePreview != "" {
		if !q.ObservedWaiting || q.State != "queued" {
			p.t.Errorf("expected queued launch before preview, got %+v", q)
		}
		if err := p.Wake(wslockview.WakeMeta{Domain: domain, Profile: profile, Lane: lane, Event: p.beforePreview}); err != nil {
			p.t.Error(err)
		}
	}
	return q
}

func TestExclusiveWaitLaunchAndTailPreview(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		async                    bool
		beforePreview, wantState string
	}{
		{"immediate", true, "", "queued"},
		{"converted", false, "", "queued"},
		{"admitted before preview", true, "acquired", "running"},
		{"released before preview", false, "released", "done"},
		{"canceled before preview", true, "canceled", "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateFSProviderEnv(t)
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			t.Setenv(wsagent.EnvPermissionLevel, "")
			t.Setenv("WS_LOCK_HOLD_CONTEXT", "")
			setupRemoteLockProfiles(t, `{"target":{"host":"build-host","remote_root":"/work"}}`)
			root := t.TempDir()
			s := NewServer(root, "test")
			key, _ := parseLoginResponse(t, callLogin(t, s, 900013, root, nil))
			holders := exclusiveWaitHolders{}
			header := "started async"
			if !tc.async {
				holders.convert = s.drainCancel
				header = "converted to async"
			}
			projection, err := wslockview.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer projection.Close()
			projection.Track("pending", execjob.LockMeta{Profile: "target"})
			projection.Track("pending-two", execjob.LockMeta{Profile: "target"})
			for _, w := range []wslockview.WakeMeta{
				{Domain: "active", Profile: "target", Event: "running"},
				{Domain: "ahead", Profile: "target", Event: "queued", Exclusive: true, Remote: json.RawMessage(`{"state":"queued","position":1}`)},
			} {
				if err := projection.Wake(w); err != nil {
					t.Fatal(err)
				}
			}
			store, err := execjob.OpenHostedStore(filepath.Join(t.TempDir(), "jobs.db"))
			if err != nil {
				t.Fatal(err)
			}
			hosted, err := execjob.NewHosted(execjob.HostedOptions{
				Holders: holders, Store: store, Sessions: &execTestSessions{seen: map[string]bool{}}, ExitDir: t.TempDir(),
				LockHosts:  func() []execjob.LockHost { return []execjob.LockHost{{Profile: "local"}, {Profile: "target"}} },
				LockBinary: "controller", Locks: &exclusiveWaitProjection{Projector: projection, t: t, beforePreview: tc.beforePreview},
			})
			if err != nil {
				store.Close()
				t.Fatal(err)
			}
			defer func() {
				if err := hosted.Close(); err != nil {
					t.Error(err)
				}
			}()
			s.exec, s.conversation = func() *execjob.Hosted { return hosted }, "lead"
			const hosts = "lock_hosts: local unknown, target unknown\n"
			checkList := func() {
				t.Helper()
				list, bad := callExecTool(t, s, key, "exec.list", map[string]any{})
				if bad || !strings.HasSuffix(list, hosts) || strings.Count(list, "lock_hosts:") != 1 {
					t.Fatalf("list: %q", list)
				}
			}
			checkList()
			out, bad := callExecTool(t, s, key, "exec.locked", map[string]any{
				"exe": "payload", "profile": "target", "async": tc.async, "exclusive": true, "reason": "verify queue",
			})
			if bad || !strings.HasPrefix(out, header) || !strings.Contains(out, "lock_state: "+tc.wantState+"\n") {
				t.Fatalf("launch error=%t, expected %s and %s:\n%s", bad, header, tc.wantState, out)
			}
			checkList()
			if strings.Contains(out, hosts) != (tc.wantState == "queued") {
				t.Fatalf("launch: %q", out)
			}
			if tc.beforePreview != "" {
				if strings.Contains(out, "queue_position:") || strings.Contains(out, "exclusive_wait:") || strings.Contains(out, "ws/exec.stop") {
					t.Fatalf("preview retained stale advice:\n%s", out)
				}
				return
			}
			if strings.Count(out, "exclusive_wait:") != 1 {
				t.Fatalf("expected one wait notice:\n%s", out)
			}
			for _, part := range []string{
				"queue_position: 4\n",
				"exclusive_wait: non-exclusive active=1, non-exclusive queued=2, exclusive ahead=1.",
				"upgraded queues", "yield indefinitely", "eligible non-exclusive", "ws/exec.stop", "rerun without exclusive: true",
			} {
				if !strings.Contains(out, part) {
					t.Errorf("missing %q in launch reply:\n%s", part, out)
				}
			}
		})
	}
}

// The async holder may return before or after the controller publishes its
// waiter. Both surfaces count only the attempts in a successful lane scan.
func TestExecLockHostsLocalLaunch(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(fmt.Sprintf("published_before_reply=%t", before), func(t *testing.T) {
			isolateFSProviderEnv(t)
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			t.Setenv(wsagent.EnvPermissionLevel, "")
			t.Setenv("WS_LOCK_HOLD_CONTEXT", "")
			root, lockRoot := t.TempDir(), t.TempDir()
			s := NewServer(root, "test")
			key, _ := parseLoginResponse(t, callLogin(t, s, 900013, root, nil))
			p, err := wslockview.New(lockRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			p.SetConfiguredProfiles([]string{"target"})
			var hosted *execjob.Hosted
			publish := func() {
				t.Helper()
				views, _ := hosted.List("lead")
				if len(views) != 1 || views[0].LockDomain == "" {
					t.Fatal(views)
				}
				dir := filepath.Join(lockRoot, wslock.DefaultLane)
				l, err := wslock.New(dir, wslock.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
				snap, err := l.Snapshot(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				// A protocol waiter with unknown liveness needs no real process.
				name := fmt.Sprintf("v1_%s_%020d_%s_%020d_waiting", snap.Boot, 1, views[0].LockDomain, 1)
				if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			holders := exclusiveWaitHolders{}
			if before {
				holders.convert = publish
			}
			store, err := execjob.OpenHostedStore(filepath.Join(t.TempDir(), "jobs.db"))
			if err != nil {
				t.Fatal(err)
			}
			hosted, err = execjob.NewHosted(execjob.HostedOptions{
				Holders: holders, Store: store, Sessions: &execTestSessions{seen: map[string]bool{}}, ExitDir: t.TempDir(),
				LockBinary: "controller", LockRoot: lockRoot, Locks: p,
				LockHosts: func() []execjob.LockHost { return p.CachedLockHosts([]string{"target"}, time.Now) },
			})
			if err != nil {
				store.Close()
				t.Fatal(err)
			}
			defer hosted.Close()
			s.exec, s.conversation = func() *execjob.Hosted { return hosted }, "lead"
			launch, bad := callExecTool(t, s, key, "exec.locked", map[string]any{"cmd": "echo payload", "async": true, "reason": "check queue"})
			const idle = "lock_hosts: local 0 running / 0 waiting, target unknown\n"
			const waiting = "lock_hosts: local 0 running / 1 waiting, target unknown\n"
			want := idle
			if before {
				want = waiting
			}
			if bad || !strings.Contains(launch, "lock_state: queued\n") || !strings.Contains(launch, want) {
				t.Fatalf("launch: %q", launch)
			}
			checkList := func(want string) {
				t.Helper()
				list, bad := callExecTool(t, s, key, "exec.list", nil)
				if bad || !strings.HasSuffix(list, want) {
					t.Fatalf("list: %q", list)
				}
			}
			checkList(want)
			if !before {
				publish()
				checkList(waiting)
			}
		})
	}
}
