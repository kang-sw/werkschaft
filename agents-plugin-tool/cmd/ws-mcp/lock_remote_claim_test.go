package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This payload reports the real post-gate cwd/env, then remains alive until
// stdin EOF. The report is the event proving that the adapter holds its lock.
func init() {
	if len(os.Args) < 2 || os.Args[1] != "claim-fixture" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		os.Exit(91)
	}
	env := map[string]string{"cwd": cwd}
	for _, pair := range os.Environ() {
		k, v, _ := strings.Cut(pair, "=")
		env[k] = v
	}
	if json.NewEncoder(os.Stdout).Encode(env) != nil {
		os.Exit(92)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	if err := os.WriteFile(filepath.Join(os.Getenv("WS_SYS_LOCK_WORK_DIR"), "tree", "result"), []byte("artifact"), 0600); err != nil {
		os.Exit(93)
	}
	os.Exit(0)
}

func claimTestLock(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := remoteClaimLock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}
func claimTestFree(t *testing.T, s wslockremote.Control) {
	t.Helper()
	claim, payload := remoteClaimPaths(s)
	for _, path := range []string{claim, payload} {
		f, err := remoteClaimLock(path, false)
		if err != nil {
			t.Fatalf("lock remains held at %s: %v", path, err)
		}
		_ = f.Close()
	}
}
func TestRemoteClaimLockRegularBusyAndDirectory(t *testing.T) {
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "claim")
	held := claimTestLock(t, path)
	if info, err := held.Stat(); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("regular=%v err=%v", info, err)
	}
	if f, err := remoteClaimLock(path, false); !errors.Is(err, errRemoteClaimBusy) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("busy=%v", err)
	}
	_ = held.Close()
	f := claimTestLock(t, path)
	_ = f.Close()
	if f, err := remoteClaimLock(filepath.Dir(path), false); err == nil {
		_ = f.Close()
		t.Fatal("accepted directory")
	}
}

func claimTestProfile(t *testing.T, root string) string {
	t.Helper()
	profile := filepath.Join(root, "profile.json")
	if err := os.WriteFile(profile, []byte(`{"lanes":{"lane":{"max_concurrent":3,"max_cores":4}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	return profile
}

// Read every control through syncing so absence of a promotion notice is an
// assertion over a known completed boundary, not a time-based negative check.
func claimTestSyncing(t *testing.T, p *remoteWorkerProcess) (wslockremote.Control, []string) {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	var notices []string
	for {
		select {
		case m, ok := <-p.c.Controls():
			if !ok {
				t.Fatal("worker closed before syncing")
			}
			if m.Type == wslockremote.ControlError {
				t.Fatalf("worker error: %+v", m)
			}
			if m.Type == wslockremote.ControlNotice {
				notices = append(notices, m.Text)
			}
			if m.Type == wslockremote.ControlState && m.State == "syncing" {
				return m, notices
			}
		case <-timer.C:
			t.Fatal("waiting for claim decision")
		}
	}
}
func claimTestMode(t *testing.T, s wslockremote.Control, state wslockremote.Control, notices []string, promotion string) {
	t.Helper()
	has := false
	for _, n := range notices {
		if strings.HasPrefix(n, "sync_mode promoted:") {
			if n != promotion {
				t.Fatalf("promotion notice=%q want=%q", n, promotion)
			}
			has = true
		}
	}
	if has != (promotion != "") {
		t.Fatalf("notices=%q promotion=%q", notices, promotion)
	}
	shared := filepath.Join(s.RemoteRoot, "Projects", s.Project, s.WorktreeKey+"__"+s.Lane)
	if promotion != "" {
		if state.EffectiveSyncMode != "ephemeral" || filepath.Dir(state.WorkDir) != filepath.Join(filepath.Dir(shared), ".ws-ephemeral") || !strings.HasPrefix(filepath.Base(state.WorkDir), s.WorktreeKey+"__"+s.Lane+"__") {
			t.Fatalf("promoted state=%+v", state)
		}
	} else if s.SyncMode != "ephemeral" && (state.WorkDir != shared || state.EffectiveSyncMode != "") {
		t.Fatalf("incremental state=%+v want=%s", state, shared)
	} else if state.EffectiveSyncMode != "" {
		t.Fatalf("unexpected effective mode: %+v", state)
	}
}
func claimTestBegin(t *testing.T, p *remoteWorkerProcess, s wslockremote.Control, state wslockremote.Control) map[string]string {
	t.Helper()
	syncTestPut(t, state.WorkDir, "tree/input", "synced")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	if running := p.state(t, "running"); running.EffectiveSyncMode != "" {
		t.Fatalf("effective mode outside syncing: %+v", running)
	}
	var env map[string]string
	line := spikeResult(t, "post-gate payload environment", p.lines)
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		t.Fatal(line, err)
	}
	wantCwd := state.WorkDir
	if s.Cwd != "" {
		wantCwd = filepath.Join(wantCwd, filepath.FromSlash(s.Cwd))
	}
	got, _ := filepath.EvalSymlinks(env["cwd"])
	want, _ := filepath.EvalSymlinks(wantCwd)
	if got != want || env["WS_SYS_LOCK_WORK_DIR"] != state.WorkDir {
		t.Fatalf("payload env=%v work=%s", env, state.WorkDir)
	}
	for _, key := range remotePayloadPrivateEnv {
		if _, ok := env[key]; ok {
			t.Fatalf("private key leaked: %s", key)
		}
	}
	return env
}
func claimTestFinish(t *testing.T, p *remoteWorkerProcess, work string) {
	t.Helper()
	if err := p.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	m := p.state(t, "fetching")
	if m.EffectiveSyncMode != "" {
		t.Fatalf("effective mode outside syncing: %+v", m)
	}
	if m.Code != float64(0) {
		t.Fatalf("payload failed: %+v", m)
	}
	// Fetch proves the directory survives until the transfer handshake finishes.
	fetch := wstestutil.CanonicalTempDir(t)
	if err := wslockremote.FetchPaths(p.ctx, remoteProcessOpener{t, p}, fetch, []string{"tree/result"}); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(filepath.Join(fetch, "tree", "result")); err != nil || string(body) != "artifact" {
		t.Fatalf("artifact=%q err=%v", body, err)
	}
	pruneExists(t, work, true)
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
}
func claimTestStart(t *testing.T, root, profile string) (*remoteWorkerProcess, wslockremote.Control) {
	t.Helper()
	p := startRemoteWorker(t, filepath.Join(root, "locks"), profile, false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
	s.SyncMode = "incremental"
	s.Argv = []string{s.Argv[0], "claim-fixture"}
	return p, s
}
func TestRemoteClaimSingleIncrementalThroughFetch(t *testing.T) {
	for _, mode := range []string{"", "incremental"} {
		t.Run("mode="+mode, func(t *testing.T) { remoteClaimSingleIncrementalThroughFetch(t, mode) })
	}
}

func remoteClaimSingleIncrementalThroughFetch(t *testing.T, mode string) {
	root := wstestutil.CanonicalTempDir(t)
	profile := claimTestProfile(t, root)
	p, s := claimTestStart(t, root, profile)
	s.SyncMode = mode
	p.send(t, s)
	state, notices := claimTestSyncing(t, p)
	claimTestMode(t, s, state, notices, "")
	claimTestBegin(t, p, s, state)
	claim, payload := remoteClaimPaths(s)
	for _, path := range []string{claim, payload} {
		if f, err := remoteClaimLock(path, false); !errors.Is(err, errRemoteClaimBusy) {
			if f != nil {
				_ = f.Close()
			}
			t.Fatalf("running lock %s: %v", path, err)
		}
	}
	// At fetching the adapter has exited, but the worker still owns the claim.
	if err := p.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	p.state(t, "fetching")
	if f, err := remoteClaimLock(claim, false); !errors.Is(err, errRemoteClaimBusy) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("claim released before fetch: %v", err)
	}
	if err := wslockremote.FetchPaths(p.ctx, remoteProcessOpener{t, p}, wstestutil.CanonicalTempDir(t), []string{"tree/result"}); err != nil {
		t.Fatal(err)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
	claimTestFree(t, s)
	pruneExists(t, state.WorkDir, true)
}

func TestRemoteClaimConcurrentIncrementalPromotion(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	profile := claimTestProfile(t, root)
	var ps []*remoteWorkerProcess
	var starts, states []wslockremote.Control
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		p, s := claimTestStart(t, root, profile)
		s.Cwd = "tree"
		p.send(t, s)
		state, notices := claimTestSyncing(t, p)
		notice := ""
		if i > 0 {
			notice = remotePromotedConcurrent
		}
		claimTestMode(t, s, state, notices, notice)
		if seen[state.WorkDir] {
			t.Fatal("aliased workdir", state.WorkDir)
		}
		seen[state.WorkDir] = true
		claimTestBegin(t, p, s, state)
		syncTestPut(t, state.WorkDir, "owner", fmt.Sprint(i))
		ps = append(ps, p)
		starts = append(starts, s)
		states = append(states, state)
	}
	// All three payloads are live before any finishes. A promoted sync/delete
	// cannot alter the holder's marker, and cleanup must target only its own dir.
	for i := 2; i >= 1; i-- {
		claimTestFinish(t, ps[i], states[i].WorkDir)
		pruneExists(t, states[i].WorkDir, false)
		if body, err := os.ReadFile(filepath.Join(states[0].WorkDir, "owner")); err != nil || string(body) != "0" {
			t.Fatalf("shared changed: %q %v", body, err)
		}
	}
	claimTestFinish(t, ps[0], states[0].WorkDir)
	claimTestFree(t, starts[0])
	// In particular neither promoted job retained the claim it attempted.
	next, s := claimTestStart(t, root, profile)
	next.send(t, s)
	st, ns := claimTestSyncing(t, next)
	claimTestMode(t, s, st, ns, "")
	next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	next.control(t, wslockremote.ControlExit)
	next.wait(t, 0)
	claimTestFree(t, s)
}

func TestRemoteClaimExplicitEphemeralBypassesClaim(t *testing.T) {
	for _, external := range []bool{false, true} {
		t.Run(fmt.Sprint(external), func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			profile := claimTestProfile(t, root)
			p, s := claimTestStart(t, root, profile)
			s.SyncMode = "ephemeral"
			if err := os.MkdirAll(filepath.Join(s.RemoteRoot, "Projects", s.Project), 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := remoteWorkspaceSidecar(s); err != nil {
				t.Fatal(err)
			}
			claim, payload := remoteClaimPaths(s)
			if external {
				claimTestLock(t, claim)
				claimTestLock(t, payload)
			}
			p.send(t, s)
			state, notices := claimTestSyncing(t, p)
			claimTestMode(t, s, state, notices, "")
			claimTestBegin(t, p, s, state)
			if !external {
				claimTestFree(t, s)
			}
			claimTestFinish(t, p, state.WorkDir)
			pruneExists(t, state.WorkDir, false)
		})
	}
}

func TestRemoteClaimCancelAndPrepareFailureRelease(t *testing.T) {
	for _, phase := range []string{"syncing", "running", "prepare-failure"} {
		t.Run(phase, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			profile := claimTestProfile(t, root)
			p, s := claimTestStart(t, root, profile)
			if phase == "prepare-failure" {
				s.Argv = []string{filepath.Join(root, "missing-executable")}
			}
			p.send(t, s)
			state, notices := claimTestSyncing(t, p)
			claimTestMode(t, s, state, notices, "")
			switch phase {
			case "running":
				claimTestBegin(t, p, s, state)
				p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
				p.state(t, "fetching")
				p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				p.control(t, wslockremote.ControlExit)
				p.wait(t, 0)
			case "prepare-failure":
				p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				m := p.control(t, wslockremote.ControlError)
				if m.Code != "payload" {
					t.Fatalf("error=%+v", m)
				}
				p.wait(t, 1)
			default:
				p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
				p.control(t, wslockremote.ControlExit)
				p.wait(t, 0)
			}
			claimTestFree(t, s)
			next, ns := claimTestStart(t, root, profile)
			next.send(t, ns)
			st, nn := claimTestSyncing(t, next)
			claimTestMode(t, ns, st, nn, "")
			next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			next.control(t, wslockremote.ControlExit)
			next.wait(t, 0)
		})
	}
}

func TestPruneRemoteClaimSidecarsExcluded(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprint(held), func(t *testing.T) {
			o := pruneFixture(t)
			o.MaxBytes = 20
			stale := pruneDir(t, o, "Projects/project/key__lane", 200*time.Hour, 5)
			young := pruneDir(t, o, "Projects/project/young__lane", time.Hour, 5)
			ephemeral := pruneDir(t, o, "Projects/project/.ws-ephemeral/key__lane__crashed", 25*time.Hour, 100)
			s := wslockremote.Control{RemoteRoot: o.Root, Project: "project", WorktreeKey: "key", Lane: "lane"}
			if _, err := remoteWorkspaceSidecar(s); err != nil {
				t.Fatal(err)
			}
			claim, payload := remoteClaimPaths(s)
			for _, path := range []string{claim, payload} {
				if err := os.WriteFile(path, make([]byte, 1024*1024), 0600); err != nil {
					t.Fatal(err)
				}
				if held {
					claimTestLock(t, path)
				}
			}
			candidates, _, _, err := remotePruneCandidates(o, &remotePruneNotices{})
			if err != nil {
				t.Fatal(err)
			}
			if len(candidates) != 3 {
				t.Fatalf("candidates=%+v", candidates)
			}
			var accounted int64
			for _, c := range candidates {
				if strings.Contains(c.path, ".ws-prune") {
					t.Fatalf("sidecar counted: %+v", c)
				}
				if !c.auxiliary {
					accounted += c.bytes
				}
			}
			if accounted != 10 {
				t.Fatalf("workspace bytes=%d", accounted)
			}
			o.Snapshot = func() (map[string]bool, error) { return map[string]bool{}, nil }
			if err := remotePrune(o); err != nil {
				t.Fatal(err)
			}
			pruneExists(t, stale, false)
			pruneExists(t, ephemeral, false)
			pruneExists(t, young, true)
			pruneExists(t, claim, true)
			pruneExists(t, payload, true)
		})
	}
}

func TestRemoteClaimAcquisitionOrderAndIOFailure(t *testing.T) {
	for _, tc := range []string{"claim-busy", "claim-directory", "payload-directory"} {
		t.Run(tc, func(t *testing.T) {
			s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "echo", 0)
			if _, _, err := remoteLayout(s); err != nil {
				t.Fatal(err)
			}
			if _, err := remoteWorkspaceSidecar(s); err != nil {
				t.Fatal(err)
			}
			claimPath, payloadPath := remoteClaimPaths(s)
			if tc == "claim-directory" {
				if err := os.Mkdir(claimPath, 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(payloadPath, 0700); err != nil {
					t.Fatal(err)
				}
			}
			var held *os.File
			if tc == "claim-busy" {
				held = claimTestLock(t, claimPath)
			}
			got, notice := acquireRemoteWorkspaceClaim(s, false)
			if got != nil {
				got.release()
				t.Fatal("unsafe workspace was claimed")
			}
			if tc == "claim-busy" {
				// The payload path is invalid, but the first claim's contention wins:
				// a losing worker never opens or probes the payload lock.
				if notice != remotePromotedConcurrent {
					t.Fatal(notice)
				}
				_ = held.Close()
			} else if !strings.HasPrefix(notice, "sync_mode promoted: incremental -> ephemeral (workspace claim unavailable:") {
				t.Fatal(notice)
			}
			if tc != "claim-directory" {
				f := claimTestLock(t, claimPath)
				_ = f.Close()
			}
		})
	}
}
