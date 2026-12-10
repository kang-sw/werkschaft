package execjob

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHostedRemoteLockPayloadAndApproval(t *testing.T) {
	for _, shell := range []bool{false, true} {
		t.Run(map[bool]string{false: "exe", true: "cmd"}[shell], func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			root := t.TempDir()
			cwd := filepath.Join(root, "src")
			if err := os.Mkdir(cwd, 0700); err != nil {
				t.Fatal(err)
			}
			profileFile := filepath.Join(root, "profile.json")
			if err := os.WriteFile(profileFile, []byte("{broken"), 0600); err != nil {
				t.Fatal(err)
			}
			fx.h.opts.LockBinary = "/native/ws-mcp"
			fx.h.opts.LockProfileFile = profileFile
			payload := []string{"only-on-target.exe", "literal arg"}
			if shell {
				payload = []string{"printf '%s' \"$VALUE\"; remote-only-tool"}
			}
			spec := &LockSpec{SyncMode: "ephemeral", Lane: "heavy", Profile: "builder", Project: "Project Name", Sync: []string{"src"}, SyncExcludes: []string{"cache/", "*.o"}, Fetch: []string{"out/bin"}, FetchDest: "copies", Shell: shell}
			req := HostedLaunch{Owner: "lead", Tool: "exec.locked", Root: root, Cwd: cwd, Argv: payload, Display: strings.Join(payload, " "), Async: true, Lock: spec}
			if shell {
				req.Command = payload[0]
			}
			var approved HostedCall
			req.ApproveModel = func(_ context.Context, call HostedCall, _ bool) (bool, error) { approved = call; return true, nil }
			req.BindJob = func(string) error { return nil }
			v, err := fx.h.Launch(context.Background(), make(chan struct{}), req)
			if err != nil {
				t.Fatal(err)
			}
			spawn := fx.holders.spawnOf(v.HolderID)
			var session hostedHolderSession
			fx.holders.mu.Lock()
			err = json.Unmarshal(fx.holders.launched[v.HolderID].Session, &session)
			fx.holders.mu.Unlock()
			if err != nil || session.CancelAddress == "" || session.CancelToken == "" || session.LockProfile != "builder" {
				t.Fatalf("cancellation metadata: %+v %v", session, err)
			}
			want := []string{"/native/ws-mcp", "lock", "--cancel-address", session.CancelAddress, "--cancel-token", session.CancelToken, "--domain", v.LockDomain, "--lane", "heavy", "--sync-mode", "ephemeral", "--profile", "builder", "--project", "Project Name", "--worktree", root, "--cwd", "src", "--timeout-sec", "0", "--sync", "src", "--sync-exclude", "cache/", "--sync-exclude", "*.o", "--fetch-dest", "copies", "--fetch", "out/bin"}
			if shell {
				want = append(want, "--shell")
			}
			want = append(append(want, "--"), payload...)
			if !reflect.DeepEqual(want, spawn.Argv) {
				t.Fatalf("argv=%q want=%q", spawn.Argv, want)
			}
			if !reflect.DeepEqual(v.Argv, payload) || v.LockProfile != "builder" || v.LockNotice != "" {
				t.Fatalf("view=%+v", v)
			}
			if !strings.Contains(approved.Command, "[remote profile: builder]") || approved.Program != payload[0] {
				t.Fatalf("approval=%+v", approved)
			}
			if stored, ok := fx.store.row(v.ID); !ok || stored.LockProfile != "builder" {
				t.Fatalf("stored=%+v", stored)
			}
			if spec.Worktree != "" || spec.RemoteCwd != "" {
				t.Fatal("shared spec mutated")
			}
			fx.holders.exit(v.HolderID, 0)
		})
	}
}

func TestHostedRemoteLockCwdAndPaths(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		cwd         string
		sync, fetch []string
	}{
		{cwd: t.TempDir()}, {cwd: root, sync: []string{"../escape"}}, {cwd: root, fetch: []string{"/absolute"}},
	} {
		req := HostedLaunch{Root: root, Cwd: tc.cwd}
		spec := LockSpec{Profile: "builder", Sync: tc.sync, Fetch: tc.fetch}
		if err := prepareRemoteLock(&req, &spec); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	req := HostedLaunch{Root: root, Cwd: root}
	spec := LockSpec{Profile: "builder"}
	if err := prepareRemoteLock(&req, &spec); err != nil || spec.RemoteCwd != "" {
		t.Fatalf("root cwd: %+v %v", spec, err)
	}
}

func TestHostedRemoteLockSyncRoot(t *testing.T) {
	root := t.TempDir()
	req := HostedLaunch{Root: root, Cwd: root}
	spec := LockSpec{Profile: "builder", TimeoutSet: true, Sync: []string{"."}}
	if err := prepareRemoteLock(&req, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Fetch = []string{"."}
	if err := prepareRemoteLock(&req, &spec); err == nil {
		t.Fatal("fetch root accepted")
	}
}

func TestHostedRemoteLockWave2aArgvForwarding(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	root := t.TempDir()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	payload := []string{"remote-tool", "--flag"}
	spec := &LockSpec{
		Lane: "heavy", Profile: "builder", Project: "Project",
		Exclusive: true, Priority: "user", JobBreakaway: true,
	}
	req := HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
		Argv: payload, Display: "remote-tool --flag", Async: true, Lock: spec,
	}
	req.ApproveModel = func(_ context.Context, _ HostedCall, _ bool) (bool, error) { return true, nil }
	req.BindJob = func(string) error { return nil }
	v, err := fx.h.Launch(context.Background(), make(chan struct{}), req)
	if err != nil {
		t.Fatal(err)
	}
	spawn := fx.holders.spawnOf(v.HolderID)
	var session hostedHolderSession
	fx.holders.mu.Lock()
	err = json.Unmarshal(fx.holders.launched[v.HolderID].Session, &session)
	fx.holders.mu.Unlock()
	if err != nil || !session.LockExclusive || session.LockPriority != "user" || !session.LockJobBreakaway {
		t.Fatalf("session=%+v err=%v", session, err)
	}
	want := []string{
		"/native/ws-mcp", "lock",
		"--cancel-address", session.CancelAddress, "--cancel-token", session.CancelToken,
		"--domain", v.LockDomain, "--lane", "heavy",
		"--exclusive", "--priority", "user", "--job-breakaway",
		"--profile", "builder", "--project", "Project", "--worktree", root, "--cwd", "", "--timeout-sec", "0",
		"--", "remote-tool", "--flag",
	}
	if !reflect.DeepEqual(spawn.Argv, want) {
		t.Fatalf("argv=%q want=%q", spawn.Argv, want)
	}
	fx.holders.exit(v.HolderID, 0)
}

func TestHostedRemoteLockHold(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	fx.h.opts.LockProfileFile = filepath.Join(t.TempDir(), "missing")
	root := t.TempDir()
	v, err := fx.h.Launch(context.Background(), make(chan struct{}), HostedLaunch{Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root, Environ: os.Environ(), Argv: []string{"echo", "held"}, Async: true, Lock: &LockSpec{Profile: "builder", Mode: "hold", Lane: "build"}})
	if err != nil {
		t.Fatal(err)
	}
	spawn := fx.holders.spawnOf(v.HolderID)
	if !strings.Contains(strings.Join(spawn.Argv, " "), "--hold") || v.LockMode != "hold" {
		t.Fatalf("%+v %q", v, spawn.Argv)
	}
	if stored, ok := fx.store.row(v.ID); !ok || stored.LockMode != "hold" {
		t.Fatalf("stored=%+v", stored)
	}
	fx.holders.exit(v.HolderID, 0)
}

func TestHostedPrepareLockEtaHint(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	_, err := fx.h.prepareLock(&HostedLaunch{Lock: &LockSpec{ETA: "5-15 minutes"}})
	if err == nil || !strings.Contains(err.Error(), "invalid eta") || !strings.Contains(err.Error(), `expected a Go duration like "15m" or "1h30m"`) {
		t.Fatalf("eta error = %v", err)
	}
}

func TestHostedPrepareLockFetchDestRoot(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	for _, dest := range []string{".", "./"} {
		launch := &HostedLaunch{Lock: &LockSpec{Profile: "builder", Fetch: []string{"out"}, FetchDest: dest, TimeoutSet: true}}
		if _, err := fx.h.prepareLock(launch); err != nil {
			t.Fatalf("%q: %v", dest, err)
		}
		if launch.Lock.FetchDest != "" {
			t.Fatalf("%q normalized to %q", dest, launch.Lock.FetchDest)
		}
	}
	if _, err := fx.h.prepareLock(&HostedLaunch{Lock: &LockSpec{FetchDest: "."}}); err == nil {
		t.Fatal("fetch_dest . without profile and fetch paths accepted")
	}
}

func TestHostedRemoteLockInvalidHold(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	for _, spec := range []*LockSpec{{Mode: "invalid"}, {Mode: "hold"}, {Mode: "hold", Profile: "builder", Sync: []string{"src"}}, {Mode: "hold", Profile: "builder", Fetch: []string{"out"}}, {Mode: "hold", Profile: "builder", JobBreakaway: true}} {
		if _, err := fx.h.prepareLock(&HostedLaunch{Lock: spec}); err == nil {
			t.Fatalf("accepted %+v", spec)
		}
	}
}

func TestHostedRemoteLockSyncExcludes(t *testing.T) {
	root := t.TempDir()
	for _, mode := range []string{"run", "hold", "probe"} {
		req := HostedLaunch{Root: root, Cwd: root}
		spec := LockSpec{Profile: "builder", Mode: mode, TimeoutSet: true, SyncExcludes: []string{"cache/"}}
		err := prepareRemoteLock(&req, &spec)
		if (err != nil) != (mode != "run") {
			t.Fatalf("mode=%s err=%v", mode, err)
		}
	}
	req := HostedLaunch{Root: root, Cwd: root}
	spec := LockSpec{Profile: "builder", TimeoutSet: true, SyncExcludes: []string{"../bad"}}
	if err := prepareRemoteLock(&req, &spec); err == nil {
		t.Fatal("invalid excludes accepted")
	}
}
