//go:build timing

package wsdashboard

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

// This source is copied unchanged into archived before/after trees. Reflection
// selects the additive PTY manager field only; consumer requests are identical.
// Detached services execute the supplied revision's real ws-mcp binary.
func TestHolderPTYProductionTiming(t *testing.T) {
	child, image, output := os.Getenv("WS_PTY_CHILD"), os.Getenv("WS_PTY_SERVICE"), os.Getenv("WS_PTY_OUTPUT")
	if child == "" || image == "" || output == "" {
		t.Skip("set WS_PTY_CHILD, WS_PTY_SERVICE and WS_PTY_OUTPUT")
	}
	revision := os.Getenv("WS_PTY_REVISION")
	python := os.Getenv("WS_PTY_PYTHON")
	stateRoot, vfsScript := os.Getenv("WS_PTY_STATE"), os.Getenv("WS_PTY_VFS_SCRIPT")
	count := 12
	if v := os.Getenv("WS_PTY_COUNT"); v != "" {
		var err error
		count, err = strconv.Atoi(v)
		if err != nil || count < 1 {
			t.Fatal("invalid sample count")
		}
	}
	cwd := os.Getenv("WS_PTY_CWD")
	if cwd == "" {
		t.Fatal("WS_PTY_CWD must be identical across revisions")
	}
	// Measurement controls must not leak revision-specific paths into Pi's
	// inherited child environment. The actual staging path stays unmodified.
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "WS_PTY_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	identity, err := core.HashExecutable(image, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	childHash := sha256.Sum256(raw)
	rows := []map[string]any{}
	emit := func(v map[string]any) { v["at"] = time.Now().UTC().Format(time.RFC3339Nano); rows = append(rows, v) }
	defer func() {
		raw, err := json.MarshalIndent(rows, "", "  ")
		if err == nil {
			err = os.WriteFile(output, raw, 0600)
		}
		if err != nil {
			t.Error(err)
		}
	}()
	cache := stateRoot
	if cache == "" {
		cache = t.TempDir()
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	operations := map[string]int{}
	observe := func(op core.FileOperation) { mu.Lock(); operations[op.Category+"/"+op.Operation]++; mu.Unlock() }
	snapshot := func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		v := map[string]int{}
		for k, n := range operations {
			v[k] = n
		}
		return v
	}
	var vfs *exec.Cmd
	var vfsIn *json.Encoder
	var vfsOut *bufio.Scanner
	if script := vfsScript; script != "" {
		vfs = exec.Command("python3", script, cache)
		in, err := vfs.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := vfs.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		vfs.Stderr = os.Stderr
		if err = vfs.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			in.Close()
			if err := vfs.Wait(); err != nil {
				t.Error(err)
			}
		}()
		vfsIn = json.NewEncoder(in)
		vfsOut = bufio.NewScanner(out)
		if !vfsOut.Scan() {
			t.Fatal("VFS observer did not become ready")
		}
		emit(map[string]any{"action": "vfs_ready", "observation": vfsOut.Text()})
	}
	record := func(action string, fn func()) {
		t.Helper()
		before := snapshot()
		started := time.Now()
		fn()
		elapsed := time.Since(started)
		delta := snapshot()
		for k, n := range before {
			delta[k] -= n
		}
		v := map[string]any{"action": action, "started": started.UTC().Format(time.RFC3339Nano), "elapsed_ms": float64(elapsed) / float64(time.Millisecond), "manager_wrapper_delta": delta}
		if vfsIn != nil {
			if err := vfsIn.Encode(map[string]string{"label": action}); err != nil {
				t.Fatal(err)
			}
			if !vfsOut.Scan() {
				t.Fatal("VFS observer lost boundary")
			}
			v["vfs_cumulative"] = append(json.RawMessage(nil), vfsOut.Bytes()...)
		}
		emit(v)
	}
	options := core.EnsureOptions{CacheDir: cache, Executable: identity, Observe: observe}
	coreManager, err := core.NewManager(options)
	if err != nil {
		t.Fatal(err)
	}
	legacy := wsholder.New(wsholder.Options{Dir: filepath.Join(cache, wsholder.DirName), Python: python})
	hubOptions := holderhub.Options{Legacy: legacy, Core: coreManager}
	field := reflect.ValueOf(&hubOptions).Elem().FieldByName("PTY")
	var ptyManager *core.Manager
	after := field.IsValid()
	if after {
		ptyOptions := options
		reflect.ValueOf(&ptyOptions).Elem().FieldByName("Kind").SetString("pty")
		ptyManager, err = core.NewManager(ptyOptions)
		if err != nil {
			t.Fatal(err)
		}
		field.Set(reflect.ValueOf(ptyManager))
	}
	hub := holderhub.New(hubOptions)
	defer hub.Close()
	defer func() {
		r, release := hub.StopAllFenced()
		release()
		if len(r.Remaining) > 0 {
			t.Errorf("measurement survivors %+v", r)
		}
	}()
	// Child fixture requests use a small explicit environment. Pi's controller
	// intentionally inherits its scrubbed parent environment and its unique stage.
	shell := terminalShell{Argv: []string{child}, Env: map[string]string{"SYSTEMROOT": os.Getenv("SYSTEMROOT"), "TERM": "xterm-256color", "TERM_FIXTURE": "kept"}}
	envBytes, _ := json.Marshal(shell.Env)
	envHash := sha256.Sum256(envBytes)
	emit(map[string]any{"action": "metadata", "controller_pid": os.Getpid(), "revision": revision, "service": identity, "child_sha256": hex.EncodeToString(childHash[:]), "argv": shell.Argv, "terminal_env": shell.Env, "terminal_env_sha256": hex.EncodeToString(envHash[:]), "cwd": cwd, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "pty_manager": after, "legacy_python": python, "samples": count, "image_cache": "uncontrolled; no cache flush or AV changes"})
	record("first_core_service_ensure", func() {
		c, e := coreManager.Ensure(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		_ = c
	})
	if after {
		record("first_pty_service_ensure", func() {
			if _, e := ptyManager.Ensure(context.Background()); e != nil {
				t.Fatal(e)
			}
		})
	}
	// Mixed Core pressure remains live across every terminal and login request.
	for _, kind := range []string{"lead", "worker", "exec"} {
		session, _ := json.Marshal(map[string]string{"kind": kind})
		id, err := hub.LaunchWith(wsholder.LaunchSpec{Session: session})
		if err != nil {
			t.Fatal(err)
		}
		status, err := hub.Spawn(id, wsholder.SpawnSpec{Argv: shell.Argv, Cwd: cwd, Env: shell.Env, Mode: "pipe"})
		if err != nil {
			t.Fatal(err)
		}
		emit(map[string]any{"action": "core_child", "kind": kind, "id": id, "pid": status.PID})
	}
	piRuntime := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	seedInstalledPiRuntime(t, piRuntime)
	registry := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	defer registry.Close()
	page := startPageFixture(t, withHolders(hub), func(o *DaemonOptions) {
		o.PiRuntime = piRuntime
		o.AccountSlots = registry
		o.terminalShell = func() terminalShell { return shell }
		o.piLoginCommand = func(string) (string, []string, error) { return child, nil, nil }
	})
	f := &termFixture{pageFixture: page}
	// Use authenticated HTTP for terminal creation, including both revisions'
	// existing page-cookie contract; do not call consumer internals to launch.
	create := func() TerminalInfo {
		body, _ := json.Marshal(map[string]any{"folder": "path", "path": cwd, "rows": 31, "cols": 97})
		code, answer := piLoginHTTPDo(t, page, "POST", "/s/livesession/terminals", string(body))
		var info TerminalInfo
		if code != 201 || json.Unmarshal([]byte(answer), &info) != nil {
			t.Fatalf("terminal create %d %s", code, answer)
		}
		return info
	}
	send := func(c *termClient, line string) {
		b := []byte(line + "\n")
		if runtime.GOOS == "windows" {
			b = []byte(line + "\r")
		}
		raw, _ := json.Marshal(termInput{T: "in", Bin: b})
		if err := websocket.Message.Send(c.conn, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	childStatus := func(id string) wsholder.Info {
		for _, info := range hub.List().Holders {
			if info.ID == id {
				cachedPID := 0
				if info.Child != nil {
					cachedPID = info.Child.PID
				}
				status, err := hub.Status(id)
				if err != nil {
					t.Fatal(err)
				}
				emit(map[string]any{"action": "pid_status_observation", "id": id, "cached_listing_pid": cachedPID, "direct_status_pid": status.Child.PID})
				info.Child = &status.Child
				return info
			}
		}
		t.Fatalf("missing measured child %s", id)
		return wsholder.Info{}
	}
	var held TerminalInfo
	var heldClient *termClient
	record("first_terminal_request_to_ready", func() {
		held = create()
		heldClient = f.open(t, held.ID, 0)
		heldClient.waitText(t, "READY")
	})
	var printedPID int
	wstestutil.Wait(t, "shared native child printed PID", func() (bool, string) {
		_, rest, ok := strings.Cut(heldClient.text(), "PID[")
		value, _, complete := strings.Cut(rest, "]")
		if ok && complete {
			printedPID, _ = strconv.Atoi(value)
		}
		return printedPID > 0, heldClient.text()
	})
	observed := childStatus(held.ID)
	emit(map[string]any{"action": "held_pid_probe", "printed_pid": printedPID, "direct_status_pid": observed.Child.PID})
	if observed.Child.PID != printedPID {
		t.Fatal("direct holder status disagrees with native child PID")
	}
	for i := 0; i < 7; i++ {
		info := create()
		client := f.open(t, info.ID, 0)
		client.waitText(t, "READY")
		client.conn.Close()
	}
	for i := 0; i < count; i++ {
		var info TerminalInfo
		var client *termClient
		record("terminal_warm_request_to_ready", func() { info = create(); client = f.open(t, info.ID, 0); client.waitText(t, "READY") })
		status := childStatus(info.ID)
		emit(map[string]any{"action": "terminal_sample_child", "id": info.ID, "pid": status.Child.PID, "holder_pid": status.PID})
		record("terminal_warm_input", func() { send(client, "payload-42"); client.waitText(t, "REPLY[payload-42]") })
		record("terminal_warm_resize", func() {
			raw, _ := json.Marshal(termInput{T: "size", Rows: 42, Cols: 110})
			if err := websocket.Message.Send(client.conn, string(raw)); err != nil {
				t.Fatal(err)
			}
			send(client, "size")
			client.waitText(t, "SIZE[42,110]")
		})
		record("terminal_warm_list", func() {
			if hub.List().Incomplete {
				t.Fatal("incomplete warm census")
			}
		})
		var replayClient *termClient
		record("terminal_warm_replay", func() {
			replayClient = f.open(t, info.ID, 0)
			replayClient.waitText(t, "REPLY[payload-42]")
		})
		replayClient.conn.Close()
		record("terminal_warm_stop", func() {
			if err := hub.Stop(info.ID); err != nil {
				t.Fatal(err)
			}
		})
		var login piLoginStatus
		var loginClient *termClient
		record("pi_login_request_to_ready", func() {
			code, answer := piLoginHTTPDo(t, page, "POST", accountPrefix+"pi/login/start", fmt.Sprintf("{\"slot_id\":\"sample-%d\",\"rows\":32,\"cols\":99}", i))
			if code != 200 || json.Unmarshal([]byte(answer), &login) != nil {
				t.Fatalf("login %d %s", code, answer)
			}
			loginClient = dialPiLoginWS(t, page.base, page.d, login.WSPath)
			loginClient.waitText(t, "READY")
		})
		att := page.d.piLogin.activeByAttempt(login.Attempt)
		if att == nil {
			t.Fatal("login attempt absent")
		}
		status = childStatus(att.holderID)
		// Keep actual staging paths. Hash the environment after removing ONLY its
		// documented per-attempt staging path; no environment values enter evidence.
		// The authenticated fixture also exports WS_DASHBOARD_TEST_COOKIES with
		// its random listener/cookie. Retain that difference in the aggregate hash.
		env := piLoginEnv(att.dir)
		stage := env["PI_CODING_AGENT_DIR"]
		delete(env, "PI_CODING_AGENT_DIR")
		raw, _ := json.Marshal(env)
		hash := sha256.Sum256(raw)
		emit(map[string]any{"action": "pi_sample_child", "pid": status.Child.PID, "holder_pid": status.PID, "staging_cwd": att.dir, "PI_CODING_AGENT_DIR": stage, "scrubbed_env_sha256_without_stage": hex.EncodeToString(hash[:]), "ephemeral_environment_keys": []string{"PI_CODING_AGENT_DIR", "WS_DASHBOARD_TEST_COOKIES"}})
		if i == 0 {
			record("held_mixed_census", func() {
				for _, listed := range hub.List().Holders {
					v := childStatus(listed.ID)
					kind := map[string]string{}
					_ = json.Unmarshal(v.Session, &kind)
					pid := 0
					if v.Child != nil {
						pid = v.Child.PID
					}
					emit(map[string]any{"action": "census_child", "id": v.ID, "session": kind, "holder_pid": v.PID, "child_pid": pid})
				}
				for _, kind := range []string{"core", "pty"} {
					o := core.DiscoveryOptions{CacheDir: cache}
					if f := reflect.ValueOf(&o).Elem().FieldByName("Kind"); f.IsValid() {
						f.SetString(kind)
					} else if kind == "pty" {
						continue
					}
					records, e := core.Discover(context.Background(), o)
					if e != nil {
						t.Fatal(e)
					}
					for _, r := range records {
						emit(map[string]any{"action": "census_service", "kind": kind, "pid": r.Record.PID, "binary_hash": r.Record.BinaryHash, "generation_label": "current"})
					}
				}
			})
		}
		record("pi_login_cancel", func() {
			code, answer := piLoginHTTPDo(t, page, "POST", accountPrefix+"pi/login/cancel", fmt.Sprintf("{\"attempt\":%q}", login.Attempt))
			if code != 200 {
				t.Fatalf("cancel %d %s", code, answer)
			}
		})
		// Close outside both measurements; keep the viewer through cancellation.
		loginClient.conn.Close()
	}
	// Close the actual holder transport and explicitly reconnect the same hub.
	// This is distinct from first ensure and connected spawn.
	original := childStatus(held.ID).Child.PID
	if original != printedPID {
		t.Fatal("held PID changed before transport disconnect")
	}
	record("terminal_transport_reconnect_to_replay", func() {
		if after {
			c, e := ptyManager.Ensure(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			c.Close()
		} else {
			c := legacy.Client(held.ID)
			if c == nil {
				t.Fatal("legacy client absent")
			}
			c.Close()
		}
		hub.Scan()
		wstestutil.Wait(t, "same terminal PID after reconnect", func() (bool, string) {
			v := childStatus(held.ID)
			return v.Child != nil && v.Child.PID == original && v.Attached, fmt.Sprint(v)
		})
		f.open(t, held.ID, 0).waitText(t, "READY")
	})
	emit(map[string]any{"action": "finished", "state_root": cache, "omitted": "AV scans, OS image cache control and complete file syscalls are outside this driver"})
}
