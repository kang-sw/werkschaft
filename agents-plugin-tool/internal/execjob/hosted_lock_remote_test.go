package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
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
			want := []string{"/native/ws-mcp", "lock", "--cancel-address", session.CancelAddress, "--cancel-token", session.CancelToken, "--domain", v.LockDomain, "--lane", "heavy", "--owner", "lead", "--sync-mode", "ephemeral", "--profile", "builder", "--project", "Project Name", "--worktree", root, "--cwd", "src", "--timeout-sec", "0", "--sync", "src", "--sync-exclude", "cache/", "--sync-exclude", "*.o", "--fetch-dest", "copies", "--fetch", "out/bin"}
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
		"--exclusive", "--priority", "user", "--owner", "lead", "--job-breakaway",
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

type remoteNoticeProjector struct {
	testLockProjector
	mu             sync.Mutex
	notice         string
	clearOnUntrack bool
}

func (p *remoteNoticeProjector) Notice(string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.notice
}

func (p *remoteNoticeProjector) Untrack(domain string) {
	p.testLockProjector.Untrack(domain)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clearOnUntrack {
		p.notice = ""
	}
}

func TestMergeLockNotice(t *testing.T) {
	for _, tc := range []struct {
		name            string
		stored, runtime string
		want            string
	}{
		{"both_empty", "", "", ""},
		{"stored_empty", "", "worker notice", "worker notice"},
		{"runtime_empty", "stored notice", "", "stored notice"},
		{"duplicate_exact", "worker notice", "worker notice", "worker notice"},
		{"duplicate_substring", "stored notice; worker notice", "worker notice", "stored notice; worker notice"},
		{"merge_distinct", "stored notice", "worker notice", "stored notice; worker notice"},
		{"duplicate_leading_segment", "worker notice; stored notice", "worker notice", "worker notice; stored notice"},
		{"duplicate_middle_segment", "a; worker notice; b", "worker notice", "a; worker notice; b"},
		{"substring_is_distinct", "nothing was synced here", "synced", "nothing was synced here; synced"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeLockNotice(tc.stored, tc.runtime); got != tc.want {
				t.Fatalf("mergeLockNotice(%q, %q) = %q, want %q", tc.stored, tc.runtime, got, tc.want)
			}
		})
	}
}

func TestHostedRemoteLockSyncSelectionAndEmptySyncNotice(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	root := t.TempDir()

	// Run mode without sync_mode or sync_dirs discards caller notice and sets EmptySyncNotice.
	runEmpty := &HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
		Lock: &LockSpec{Profile: "builder", TimeoutSet: true, Notice: "caller-supplied"},
	}
	if _, err := fx.h.prepareLock(runEmpty); err != nil {
		t.Fatalf("prepareLock empty remote run: %v", err)
	}
	if runEmpty.Lock.Notice != wslockremote.EmptySyncNotice {
		t.Fatalf("spec.Notice = %q, want %q", runEmpty.Lock.Notice, wslockremote.EmptySyncNotice)
	}

	// Run mode with non-empty Sync keeps Notice empty.
	runSynced := &HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
		Lock: &LockSpec{Profile: "builder", Sync: []string{"src"}, TimeoutSet: true, Notice: "caller-supplied"},
	}
	if _, err := fx.h.prepareLock(runSynced); err != nil {
		t.Fatalf("prepareLock synced remote run: %v", err)
	}
	if runSynced.Lock.Notice != "" {
		t.Fatalf("synced spec.Notice = %q, want empty", runSynced.Lock.Notice)
	}

	// Hold mode keeps Notice empty even without Sync.
	hold := &HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
		Lock: &LockSpec{Profile: "builder", Mode: wslockremote.ModeHold, Notice: "caller-supplied"},
	}
	if _, err := fx.h.prepareLock(hold); err != nil {
		t.Fatalf("prepareLock hold: %v", err)
	}
	if hold.Lock.Notice != "" {
		t.Fatalf("hold spec.Notice = %q, want empty", hold.Lock.Notice)
	}

	// Explicit sync_mode with empty sync_dirs is refused.
	for _, syncMode := range []string{"incremental", "ephemeral"} {
		_, err := fx.h.prepareLock(&HostedLaunch{
			Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
			Lock: &LockSpec{Profile: "builder", SyncMode: syncMode, TimeoutSet: true},
		})
		if !errors.Is(err, wslockremote.ErrExplicitSyncModeWithoutDirs) {
			t.Fatalf("sync_mode=%q err = %v, want ErrExplicitSyncModeWithoutDirs", syncMode, err)
		}
	}

	// Existing hold, read-only, and invalid sync_mode refusals retain precedence.
	if _, err := fx.h.prepareLock(&HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
		Lock: &LockSpec{Profile: "builder", Mode: wslockremote.ModeHold, SyncMode: "incremental"},
	}); err == nil || !strings.Contains(err.Error(), "hold does not permit") {
		t.Fatalf("hold+sync_mode err = %v", err)
	}
	if _, err := fx.h.prepareLock(&HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root, ReadOnly: true,
		Lock: &LockSpec{Profile: "builder", SyncMode: "incremental", TimeoutSet: true},
	}); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only+sync_mode err = %v", err)
	}
	if _, err := fx.h.prepareLock(&HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
		Lock: &LockSpec{Profile: "builder", SyncMode: "bogus", TimeoutSet: true},
	}); err == nil || !strings.Contains(err.Error(), "incremental or ephemeral") {
		t.Fatalf("invalid sync_mode err = %v", err)
	}

	// End-to-end Launch stores EmptySyncNotice in HostedJobRow.LockNotice.
	req := HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
		Argv: []string{"remote-tool"}, Display: "remote-tool", Async: true,
		Lock: &LockSpec{Profile: "builder", Lane: "heavy", Project: "Project", TimeoutSet: true},
	}
	req.ApproveModel = func(_ context.Context, _ HostedCall, _ bool) (bool, error) { return true, nil }
	req.BindJob = func(string) error { return nil }
	v, err := fx.h.Launch(context.Background(), make(chan struct{}), req)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if v.LockNotice != wslockremote.EmptySyncNotice {
		t.Fatalf("view.LockNotice = %q, want %q", v.LockNotice, wslockremote.EmptySyncNotice)
	}
	if stored, ok := fx.store.row(v.ID); !ok || stored.LockNotice != wslockremote.EmptySyncNotice {
		t.Fatalf("stored.LockNotice = %q (ok=%v), want %q", stored.LockNotice, ok, wslockremote.EmptySyncNotice)
	}
	fx.holders.exit(v.HolderID, 0)
}

func TestHostedRemoteLockNoticeMergeViewSettlementAndCompletionNotice(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	p := &remoteNoticeProjector{clearOnUntrack: true}
	fx.h.opts.Locks = p
	root := t.TempDir()

	launchRemote := func(syncDirs []string, cmd string) HostedView {
		t.Helper()
		req := HostedLaunch{
			Owner: "lead", Tool: "exec.locked", Root: root, Cwd: root,
			Argv: []string{cmd}, Display: cmd, Async: true,
			Lock: &LockSpec{Profile: "builder", Lane: "heavy", Project: "Project", Sync: syncDirs, TimeoutSet: true},
		}
		req.ApproveModel = func(_ context.Context, _ HostedCall, _ bool) (bool, error) { return true, nil }
		req.BindJob = func(string) error { return nil }
		v, err := fx.h.Launch(context.Background(), make(chan struct{}), req)
		if err != nil {
			t.Fatalf("Launch(%q): %v", cmd, err)
		}
		return v
	}

	// 1. Empty sync_dirs job gets EmptySyncNotice at launch; empty runtime notice preserves it.
	emptySync := launchRemote(nil, "remote-empty-sync")
	if emptySync.LockNotice != wslockremote.EmptySyncNotice {
		t.Fatalf("initial view.LockNotice = %q", emptySync.LockNotice)
	}
	gotEmptyRuntime, err := fx.h.Get("lead", emptySync.ID)
	if err != nil || gotEmptyRuntime.LockNotice != wslockremote.EmptySyncNotice {
		t.Fatalf("Get with empty runtime notice = %q (err=%v)", gotEmptyRuntime.LockNotice, err)
	}

	// 2. Non-empty runtime projector notice merges with stored notice in lockView and summaryLockView.
	const workerNotice = "worker lane notice"
	wantMerged := wslockremote.EmptySyncNotice + "; " + workerNotice
	p.mu.Lock()
	p.notice = workerNotice
	p.mu.Unlock()

	gotMergedView, err := fx.h.Get("lead", emptySync.ID)
	if err != nil || gotMergedView.LockNotice != wantMerged {
		t.Fatalf("lockView merged LockNotice = %q, want %q (err=%v)", gotMergedView.LockNotice, wantMerged, err)
	}
	var sumNotice string
	for _, s := range fx.h.Jobs("lead") {
		if s.ID == emptySync.ID {
			sumNotice = s.LockNotice
		}
	}
	if sumNotice != wantMerged {
		t.Fatalf("summaryLockView merged LockNotice = %q, want %q", sumNotice, wantMerged)
	}

	// 3. Terminal settlement persists the merged notice before Untrack clears the projector,
	//    and async completion notification includes `lock_notice: ` after `command:`.
	fx.holders.exit(emptySync.HolderID, 0)
	settledView, err := fx.h.Get("lead", emptySync.ID)
	if err != nil || settledView.LockNotice != wantMerged {
		t.Fatalf("settled view LockNotice = %q, want %q (err=%v)", settledView.LockNotice, wantMerged, err)
	}
	if stored, ok := fx.store.row(emptySync.ID); !ok || stored.LockNotice != wantMerged {
		t.Fatalf("settled stored LockNotice = %q (ok=%v), want %q", stored.LockNotice, ok, wantMerged)
	}
	eventuallyExec(t, "empty-sync completion notice", func() bool { return len(fx.sessions.noticeList()) == 1 })
	n1 := fx.sessions.noticeList()[0]
	wantCmdAndNotice := "command: remote-empty-sync\nlock_notice: " + wantMerged + "\n"
	if !strings.Contains(n1.text, wantCmdAndNotice) {
		t.Fatalf("completion notice missing command/lock_notice block:\n%s", n1.text)
	}

	// 4. Async job without LockNotice omits `lock_notice:` in its completion notice.
	p.mu.Lock()
	p.notice = ""
	p.mu.Unlock()
	synced := launchRemote([]string{"src"}, "remote-synced")
	if synced.LockNotice != "" {
		t.Fatalf("synced LockNotice = %q, want empty", synced.LockNotice)
	}
	fx.holders.exit(synced.HolderID, 0)
	eventuallyExec(t, "synced completion notice", func() bool { return len(fx.sessions.noticeList()) == 2 })
	n2 := fx.sessions.noticeList()[1]
	if strings.Contains(n2.text, "lock_notice:") {
		t.Fatalf("unexpected lock_notice in synced completion notice:\n%s", n2.text)
	}
}
