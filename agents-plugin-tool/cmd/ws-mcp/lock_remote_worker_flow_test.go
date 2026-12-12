package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestRemoteWorkerValidation(t *testing.T) {
	for _, field := range []string{"project", "key", "lane"} {
		for _, unsafe := range []string{"../escape", "a/b", "a\\b", "..", ".hidden", "CON", "aux.txt", "LPT1", "tail.", "name ", "bad:drive", ""} {
			if field == "lane" && unsafe == "" {
				continue
			} // default lane is canonical.
			t.Run(field+"/"+unsafe, func(t *testing.T) {
				root := wstestutil.CanonicalTempDir(t)
				p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
				s := remoteStart(t, root, "key", "lane", "echo", 0)
				switch field {
				case "project":
					s.Project = unsafe
				case "key":
					s.WorktreeKey = unsafe
				case "lane":
					s.Lane = unsafe
				}
				p.send(t, s)
				m := p.control(t, wslockremote.ControlError)
				if m.Code != "protocol" {
					t.Fatalf("error=%+v", m)
				}
				p.wait(t, 1)
			})
		}
	}
	cases := map[string]func(*wslockremote.Control){
		"root-relative": func(s *wslockremote.Control) { s.RemoteRoot = "relative" },
		"root-traversal": func(s *wslockremote.Control) {
			s.RemoteRoot = filepath.Join(s.RemoteRoot, "nested") + string(filepath.Separator) + ".." + string(filepath.Separator) + "escape"
		},
		"cwd":       func(s *wslockremote.Control) { s.Cwd = "../escape" },
		"sync":      func(s *wslockremote.Control) { s.Sync = []string{"a/../../escape"} },
		"fetch":     func(s *wslockremote.Control) { s.Fetch = []string{"../escape"} },
		"both":      func(s *wslockremote.Control) { s.Shell = "true" },
		"neither":   func(s *wslockremote.Control) { s.Argv = nil },
		"domain":    func(s *wslockremote.Control) { s.Domain = "NOT-A-UUID" },
		"keepalive": func(s *wslockremote.Control) { s.KeepaliveSec = -1 },
		"env":       func(s *wslockremote.Control) { s.Env = map[string]string{"BAD=KEY": "value"} },
		"priority":  func(s *wslockremote.Control) { s.Priority = "urgent" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
			s := remoteStart(t, root, "key", "lane", "echo", 0)
			change(&s)
			p.send(t, s)
			m := p.control(t, wslockremote.ControlError)
			if m.Code != "protocol" {
				t.Fatal(m)
			}
			p.wait(t, 1)
		})
	}
}

func TestRemoteWorkerFullRunLayoutAndProfile(t *testing.T) { remoteWorkerLayoutFlow(t, false) }
func TestLockRemoteEphemeralFullRun(t *testing.T)          { remoteWorkerLayoutFlow(t, true) }
func remoteWorkerLayoutFlow(t *testing.T, ephemeral bool) {
	root := wstestutil.CanonicalTempDir(t)
	locks, cache, local := filepath.Join(root, "locks"), filepath.Join(root, "cache"), wstestutil.CanonicalTempDir(t)
	profile := filepath.Join(root, "remote-profile.json")
	if err := os.WriteFile(profile, []byte("{\"lanes\":{\"a\":{\"max_concurrent\":2,\"max_cores\":4},\"b\":{\"max_cores\":8}}}"), 0600); err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(cache, "Common", "project")
	var works []string
	for i, pair := range [][2]string{{"one", "a"}, {"one", "b"}, {"two", "a"}, {"two", "b"}} {
		t.Run(fmt.Sprint(pair), func(t *testing.T) {
			p := startRemoteWorker(t, locks, profile, false)
			code := 0
			if i%2 != 0 {
				code = 17
			}
			s := remoteStart(t, cache, pair[0], pair[1], "echo", code)
			if ephemeral {
				s.SyncMode = "ephemeral"
			}
			s.Cwd = "tree"
			s.KeepaliveSec = 60
			s.Env["WS_SYS_LOCK_COMMON_DIR"] = "ignored override"
			s.Sync = []string{"tree"}
			s.Fetch = []string{"tree/result"}
			// Exercise remote shell construction on a Unix target as well.
			if i == 3 && runtime.GOOS != "windows" {
				s.Shell = fmt.Sprintf("%q remote-fixture echo %d", s.Argv[0], code)
				s.Argv = nil
			}
			p.send(t, s)
			notice := p.control(t, wslockremote.ControlNotice)
			if notice.Text == "" {
				t.Fatal("no remote profile notice")
			}
			state := p.state(t, "syncing")
			if state.QueueID != wslock.QueueID(locks) || state.CapacityKnown != wslock.DeclaredCapacityKnown(state.DeclaredLanes) {
				t.Fatalf("worker queue evidence: %+v", state)
			}

			work := filepath.Join(cache, "Projects", "project", pair[0]+"__"+pair[1])
			if ephemeral {
				work = state.WorkDir
				if !strings.Contains(work, ".ws-ephemeral") {
					t.Fatal(work)
				}
			}
			works = append(works, work)
			if info, err := os.Stat(common); err != nil || !info.IsDir() {
				t.Fatalf("common=%v %v", info, err)
			}
			keep := filepath.Join(common, "persist")
			if i == 0 {
				if err := os.WriteFile(keep, []byte("shared"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if body, err := os.ReadFile(keep); err != nil || string(body) != "shared" {
				t.Fatalf("common not shared %s %v", body, err)
			}
			syncTestPut(t, local, "tree/input", "sync content")
			op := remoteProcessOpener{t, p}
			// The source's absence of 'stale' must delete it only inside this workspace.
			syncTestPut(t, work, "tree/stale", "delete me")
			if err := wslockremote.PushSync(p.ctx, op, wslockremote.SyncOptions{LocalRoot: local, Dirs: s.Sync, Transport: "tar"}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(work, "tree/stale")); !os.IsNotExist(err) {
				t.Fatal("delete missing", err)
			}
			p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
			p.state(t, "running")
			if _, err := io.WriteString(p.c.Channel(wslockremote.ChanStdin), "stdin payload"); err != nil {
				t.Fatal(err)
			}
			if err := p.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
				t.Fatal(err)
			}
			fetching := p.state(t, "fetching")
			if fetching.Code != float64(code) {
				t.Fatalf("fetch code=%v", fetching.Code)
			}
			out, stderr := remoteOutput(t, p)
			first, _, _ := strings.Cut(out, "\n")
			var env map[string]string
			if err := json.Unmarshal([]byte(first), &env); err != nil {
				t.Fatal(out, err)
			}
			// EvalSymlinks accounts for macOS /var -> /private/var.
			cwd, _ := filepath.EvalSymlinks(filepath.Join(work, "tree"))
			gotCwd, _ := filepath.EvalSymlinks(env["cwd"])
			if gotCwd != cwd || env["WS_SYS_LOCK_CACHE_PATH"] != cache || env["WS_SYS_LOCK_COMMON_DIR"] != common ||
				env["WS_SYS_LOCK_WORK_DIR"] != work || env["REMOTE_OVERRIDE"] != "override" || !strings.Contains(out, "INPUT:stdin payload") || stderr != "remote stderr" {
				t.Fatalf("out=%s err=%s env=%v", out, stderr, env)
			}
			fetch := wstestutil.CanonicalTempDir(t)
			if err := wslockremote.FetchPaths(p.ctx, op, fetch, s.Fetch); err != nil {
				t.Fatal(err)
			}
			if body, err := os.ReadFile(filepath.Join(fetch, "tree/result")); err != nil || string(body) != "artifact" {
				t.Fatalf("fetch=%s %v", body, err)
			}
			p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			exit := p.control(t, wslockremote.ControlExit)
			if exit.Code != float64(code) {
				t.Fatal(exit)
			}
			p.wait(t, 0)
			if ephemeral {
				if _, err := os.Stat(filepath.Dir(work)); !os.IsNotExist(err) {
					t.Fatal("ephemeral parent remains", err)
				}
			}
			remoteEmpty(t, locks, pair[1], s.Domain)
		})
	}
	seen := map[string]bool{}
	for _, work := range works {
		if seen[work] {
			t.Fatal("workspace alias", work)
		}
		seen[work] = true
	}
}

func TestRemoteWorkerRsyncOneConn(t *testing.T) {
	rsync := wslockremote.LookRsync()
	if !wslockremote.RemoteHasRsync(runtime.GOOS, wslockremote.LookRsync) {
		t.Skip("remote rsync unavailable")
	}
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 23)
	s.Cwd = "tree"
	s.Sync = []string{"tree"}
	s.Fetch = []string{"tree/result"}
	s.StdinOpen = false
	p.send(t, s)
	p.state(t, "syncing")
	local := wstestutil.CanonicalTempDir(t)
	syncTestPut(t, local, "tree/input", "rsync")
	op := remoteProcessOpener{t, p}
	if err := wslockremote.PushSync(p.ctx, op, wslockremote.SyncOptions{LocalRoot: local, Dirs: s.Sync, Transport: "rsync", Rsync: rsync, BridgeExe: os.Args[0]}); err != nil {
		t.Fatal(err)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	p.state(t, "fetching")
	out, stderr := remoteOutput(t, p)
	if !strings.Contains(out, "INPUT:") || stderr != "remote stderr" {
		t.Fatal(out, stderr)
	}
	if err := wslockremote.FetchPaths(p.ctx, op, wstestutil.CanonicalTempDir(t), s.Fetch); err != nil {
		t.Fatal(err)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	m := p.control(t, wslockremote.ControlExit)
	if m.Code != float64(23) {
		t.Fatal(m)
	}
	p.wait(t, 0)
}

func TestRemoteWorkerErrorMapping(t *testing.T) {
	if remoteLockCode(fmt.Errorf("injected: %w", wslock.ErrAccessDenied)) != "access_denied" {
		t.Fatal("access denial not mapped")
	}
	if remoteLockCode(errors.New("other")) != "lock" {
		t.Fatal("lock error not mapped")
	}
}

func TestRemoteWorkerRsyncAdvertisement(t *testing.T) {
	called := false
	look := func() string { called = true; return "rsync" }
	if wslockremote.RemoteHasRsync("windows", look) || called {
		t.Fatal("Windows consulted rsync")
	}
	if !wslockremote.RemoteHasRsync("linux", look) || !called {
		t.Fatal("Unix rsync not advertised")
	}
	if wslockremote.RemoteHasRsync("darwin", func() string { return "" }) {
		t.Fatal("absent rsync advertised")
	}
}
