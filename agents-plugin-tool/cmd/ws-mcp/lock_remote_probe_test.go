package main

import (
	"bytes"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Probe completion uses payload exit classification even when the program itself
// returns 124: only the worker's own caller deadline means outcome timeout.
func TestProbeCompletionStreamsAndNeverCreatesWorkspace(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return
	}
	for _, code := range []int{0, 17, 124} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			locks := filepath.Join(root, "locks")
			p := startRemoteWorker(t, locks, filepath.Join(root, "profile"), false)
			s := remoteStart(t, root, "key", "lane", "hold-env", code)
			s.Mode, s.StdinOpen = wslockremote.ModeProbe, false
			p.send(t, s)
			p.state(t, "running")
			exit := p.control(t, wslockremote.ControlExit)
			if exit.Code != float64(code) || exit.Outcome != wslock.OutcomeFromExit(code) {
				t.Fatal(exit)
			}
			out, stderr := remoteOutput(t, p)
			if !strings.Contains(out, "REMOTE_OVERRIDE") || stderr != "" {
				t.Fatalf("%s %s", out, stderr)
			}
			p.wait(t, 0)
			for _, dir := range []string{locks, filepath.Join(root, "Projects"), filepath.Join(root, "Common")} {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("probe created directory", dir, err)
				}
			}
		})
	}
}

func TestProbeCLIRejectsLockFlags(t *testing.T) {
	for _, flag := range []string{"--hold=false", "--sync=src", "--fetch=out", "--sync-mode=incremental", "--job-breakaway=false", "--exclusive=false", "--priority=normal", "--timeout=1s", "--lock-root=locks", "--profile-file=config"} {
		t.Run(flag, func(t *testing.T) {
			var output bytes.Buffer
			code := lockMain([]string{"probe", "--profile", "remote", flag, "--", "status"}, nil, &output, &output)
			if code != 2 || !strings.Contains(output.String(), "rejects") {
				t.Fatalf("%d %s", code, &output)
			}
		})
	}
	for _, argv := range [][]string{{"probe", "--", "status"}, {"probe", "--profile", "remote", "--timeout-sec=-1", "--", "status"}, {"probe", "--profile", "remote", "--timeout-sec=9223372037", "--", "status"}} {
		var output bytes.Buffer
		if code := lockMain(argv, nil, &output, &output); code != 2 {
			t.Fatalf("%d %s", code, &output)
		}
	}
}

func TestProbeControllerPreparationAndHoldContext(t *testing.T) {
	f := newControllerFixture(t)
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, DefaultTimeoutSec: 45, ProbeCPUPercent: 175, ProbeCPUWindowSec: 12, SyncExcludes: []string{"**/ignored/"}}})
	opts := f.opts
	opts.Remote.Probe = true
	opts.Remote.Sync, opts.Remote.Fetch = nil, nil
	opts.Timeout = 0
	// Malformed hold state blocks a locking run but never an unlocked probe.
	opts.Env = append(opts.Env, wslockremote.HoldContextEnv+"=malformed")
	_, s, err := prepareLockRemote(&opts)
	if err != nil || s.Mode != wslockremote.ModeProbe || s.TimeoutSec != 0 || s.ProbeCPUPercent != 175 || s.ProbeCPUWindowSec != 12 || s.SyncDriver != wslockremote.SyncDriverNone || len(s.Excludes) != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	opts.Timeout = 604801 * time.Second
	if _, _, err := prepareLockRemote(&opts); err != nil {
		t.Fatal(err)
	}
}

func TestProbeCwdExistingOnly(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	s := wslockremote.Control{RemoteRoot: root, Project: "p", WorktreeKey: "k", Lane: "lane"}
	_, work, cwd, err := remoteProbeCwd(s)
	if err != nil || work != root || cwd != root {
		t.Fatalf("%s %s %v", work, cwd, err)
	}
	if _, err := os.Stat(filepath.Join(root, "Projects")); !os.IsNotExist(err) {
		t.Fatal("created workspace", err)
	}
	s.Cwd = "logs"
	if _, _, _, err := remoteProbeCwd(s); err == nil {
		t.Fatal("missing workspace with cwd accepted")
	}
	work = filepath.Join(root, "Projects", "p", "k__lane")
	if err := os.MkdirAll(filepath.Join(work, "logs"), 0755); err != nil {
		t.Fatal(err)
	}
	_, got, cwd, err := remoteProbeCwd(s)
	if err != nil || got != work || cwd != filepath.Join(work, "logs") {
		t.Fatalf("%s %s %v", got, cwd, err)
	}
	s.Cwd = ""
	_, _, cwd, err = remoteProbeCwd(s)
	if err != nil || cwd != work {
		t.Fatalf("%s %v", cwd, err)
	}
	s.Cwd = "missing"
	if _, _, _, err := remoteProbeCwd(s); err == nil {
		t.Fatal("missing cwd accepted")
	}
}

func TestProbeUnsupportedFailsClosed(t *testing.T) {
	for _, goos := range []string{"darwin", "freebsd", "plan9"} {
		if err := probeSamplerSupported(goos); err == nil || !strings.Contains(err.Error(), "no payload started") {
			t.Fatalf("%s: %v", goos, err)
		}
	}
	for _, goos := range []string{"linux", "windows"} {
		if err := probeSamplerSupported(goos); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProbeControllerRequiresFeature(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Remote.Probe = true
	opts.Remote.Sync, opts.Remote.Fetch = nil, nil
	startFile := filepath.Join(wstestutil.CanonicalTempDir(t), "start.json")
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker-no-wave2a", "LOCK_CONTROLLER_START="+startFile)
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 3)
	if msg := a.stderr.String(); !strings.Contains(msg, "probe") || !strings.Contains(msg, "upgrade remote_bin_path") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(startFile); !os.IsNotExist(err) {
		t.Fatal("start sent", err)
	}
}

func TestProbeDurationLimit(t *testing.T) {
	max := time.Duration(1<<63 - 1)
	for _, d := range []time.Duration{0, time.Second, time.Second + 1, max} {
		if err := lockRemoteTimeout(d, true); err != nil {
			t.Fatal(err)
		}
		sec := lockTimeoutSeconds(d)
		if sec < 0 || int64(sec) > 9223372036 {
			t.Fatalf("overflow: %v -> %d", d, sec)
		}
	}
	if lockRemoteTimeout(-1, true) == nil || lockRemoteTimeout(604801*time.Second, false) == nil {
		t.Fatal("invalid timeout accepted")
	}
}
