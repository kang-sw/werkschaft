//go:build heavy

package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestHostedSessionReleasesItsDashboardSessionAndPresenceWhenItCloses(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	h := startHostedDaemon(t)
	owner := ownerProcess(t)

	first := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, owner.Process.Pid, map[string]string{"WS_MAILBOX": "amber@machine"}))
	key := first.login(h.project)
	first.tool("todo.list", map[string]any{"session_key": key})
	reg, err := wsdashboard.ReadRegistration(h.dir, wsmailbox.ReplyID(key))
	if err != nil || !reg.Live(time.Now()) || reg.Harness != "claude" {
		t.Fatalf("registration after the keyed call = %+v, %v", reg, err)
	}

	// Presence names the owner (the launcher), not the daemon or this test.
	t.Setenv("WS_CONFIG_HOME", h.configHome)
	storePath, err := wsmailbox.MachinePath()
	if err != nil {
		t.Fatal(err)
	}
	daemonStore := (wsmailbox.Paths{State: wsstate.Options{CacheHome: h.cache}}).Store()
	presence := func() (wsmailbox.Presence, bool) {
		store, err := daemonStore.Load(storePath)
		if err != nil {
			return wsmailbox.Presence{}, false
		}
		p, ok := store.Presence["amber"]
		return p, ok
	}
	p, ok := presence()
	if !ok || p.PID != owner.Process.Pid {
		t.Fatalf("presence = %+v (%v), want the owner pid %d (daemon %d, test %d)", p, ok, owner.Process.Pid, h.ep.PID, os.Getpid())
	}

	// A second connection claiming the name while the first is live is a
	// conflict, not a takeover.
	second := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), map[string]string{"WS_MAILBOX": "amber@machine"}))
	second.login(h.project)
	p, _ = presence()
	if p.PID != owner.Process.Pid || !p.Conflict {
		t.Fatalf("presence after the second claim = %+v, want the first owner flagged conflict", p)
	}

	// A session whose dashboard is off registers nothing.
	off := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), map[string]string{"WS_MCP_CONFIG_MANIFESTS": writeProxyTestManifest(t, false)}))
	offKey := off.login(h.project)
	off.tool("todo.list", map[string]any{"session_key": offKey})
	if _, err := wsdashboard.ReadRegistration(h.dir, wsmailbox.ReplyID(offKey)); !os.IsNotExist(err) {
		t.Fatalf("a dashboard-off session was registered: %v", err)
	}
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, h.ep); err != nil || info.PID != h.ep.PID {
		t.Fatalf("the settings difference replaced the daemon: %+v, %v", info, err)
	}

	// The first launcher goes: its session ends and its presence is stale.
	first.conn.Close()
	_ = owner.Process.Kill()
	_ = owner.Wait()
	waitUntil(t, 5*time.Second, "registration marked ended", func() bool {
		reg, err := wsdashboard.ReadRegistration(h.dir, wsmailbox.ReplyID(key))
		return err == nil && reg.EndedAt != ""
	})
	if p, ok := presence(); !ok || wsstate.ProcessAlive(p.PID) {
		t.Fatalf("presence after the owner went = %+v (%v), want a stale record", p, ok)
	}
	// The daemon is untouched by the session's end.
	second.tool("todo.list", map[string]any{"session_key": key})
}

func TestHostedMailboxWaitEndsWithItsConnection(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	h := startHostedDaemon(t)
	// The daemon holds the mailbox ring; this process reads it lock-free.
	daemonMail := wsmailbox.Paths{State: wsstate.Options{CacheHome: h.cache}}
	exists := func() bool { _, ok, err := daemonMail.ReadListeningMarker("amber-tide-fox"); return err == nil && ok }
	argv := []string{"mailbox", "wait", "--session-key", "amber-tide-fox", "--timeout", "60s", "--format", "json"}

	first := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeCLI, argv, os.Getpid(), nil))
	waitUntil(t, 5*time.Second, "listening marker written", exists)

	// A replacement wait on the same key (another launcher, so another
	// owner pid: the daemon's stands in) takes the marker over; the old
	// wait's end must not remove it.
	second := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeCLI, argv, h.ep.PID, nil))
	markerPID := func() int {
		m, _, _ := daemonMail.ReadListeningMarker("amber-tide-fox")
		return m.PID
	}
	waitUntil(t, 5*time.Second, "the replacement wait owns the marker", func() bool { return markerPID() == h.ep.PID })
	// EOF on the launcher's write side cancels the command while preserving
	// the read side for its final frame: that frame follows deferred cleanup.
	if err := first.conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	for {
		frame, ok := first.readLine(5 * time.Second)
		if !ok {
			t.Fatal("first wait ended before cancellation acknowledgement")
		}
		if frame["final"] == true {
			if code, _ := frame["exit_code"].(float64); int(code) != mailboxWaitExitInterrupted {
				t.Fatalf("cancelled wait = %v", frame)
			}
			break
		}
	}
	if markerPID() != h.ep.PID {
		t.Fatal("old wait cleanup removed replacement marker")
	}
	first.conn.Close()

	// The remaining wait ends with its connection, clearing its marker; no
	// final frame reaches a launcher that is gone, so the stream just ends.
	second.conn.Close()
	waitUntil(t, 3*time.Second, "listening marker cleared", func() bool { return !exists() })

	// A wait that times out answers through frames with the CLI's code.
	timed := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeCLI, []string{"mailbox", "wait", "--session-key", "amber-tide-fox", "--timeout", "1s", "--format", "json"}, os.Getpid(), nil))
	var final map[string]any
	for {
		frame, ok := timed.readLine(10 * time.Second)
		if !ok {
			t.Fatal("stream ended before the final frame")
		}
		if frame["final"] == true {
			final = frame
			break
		}
	}
	if code, _ := final["exit_code"].(float64); int(code) != mailboxWaitExitTimeout || !strings.Contains(final["data"].(string), `"timed_out":true`) {
		t.Fatalf("final frame = %v", final)
	}
	if _, ok := timed.readLine(5 * time.Second); ok {
		t.Fatal("a line after the final frame")
	}
}

func TestHostedConnectionSeeingALANChangeReplacesTheDaemon(t *testing.T) {
	if runtime.GOOS == "windows" {
		// The isolated daemon may remain inside GitHub Actions' job object.
		t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
	}
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	h := startHostedDaemon(t)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		for _, path := range []string{
			filepath.Join("/proc", strconv.Itoa(h.ep.PID), "status"),
			filepath.Join(h.dir, "dashboard.log"),
		} {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Logf("diagnostic %s: %v", path, err)
			} else {
				if len(data) > 16*1024 {
					data = data[len(data)-16*1024:]
				}
				t.Logf("diagnostic %s (last 16 KiB):\n%s", path, strings.ReplaceAll(string(data), "\x00", ""))
			}
		}
	})
	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, h.ep); err != nil || info.LAN {
		t.Fatalf("health before the change = %+v, %v", info, err)
	}
	before := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), nil))
	before.call("initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}})

	// A CLI wait blocked on mail, and a tool call that outlives the drain
	// budget: the fake git holds `status` for longer than the budget, then
	// until the test releases it. On Windows the fake git is unavailable
	// (a POSIX script) and only the slow-call assertions are skipped.
	waiting := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeCLI, []string{"mailbox", "wait", "--session-key", "drain-wait-key", "--timeout", "60s", "--format", "json"}, os.Getpid(), nil))
	slowGit := slowGitDir(t, "status", 3*wsdashboard.DefaultLockWait/2)
	var slow *hostedConn
	var slowKey string
	if slowGit != "" {
		slow = connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), map[string]string{"PATH": slowGit + string(os.PathListSeparator) + os.Getenv("PATH")}))
		slowKey = slow.login(h.project)
	}

	setHostedDashboardLAN(t, before, true)

	// The slow call starts before the trigger; its answer must still come.
	var slowCallID int
	var slowSentAt time.Time
	if slow != nil {
		slow.nextID++
		slowCallID = slow.nextID
		slow.send(map[string]any{"jsonrpc": "2.0", "id": slowCallID, "method": "tools/call", "params": map[string]any{"name": "git.status", "arguments": map[string]any{"session_key": slowKey}}})
		slowSentAt = time.Now()
		waitUntil(t, 10*time.Second, "the slow git to start", func() bool {
			_, err := os.Stat(filepath.Join(slowGit, "started"))
			return err == nil
		})
	}

	// The next session sees the new global value; the daemon replaces
	// itself and drains the sessions it hosts.
	trigger := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), nil))
	// Accept itself triggers replacement. The stream may already be draining
	// when its hello is acknowledged; initialize is not guaranteed to survive.
	triggeredAt := time.Now()

	// The blocked CLI wait is cancelled at once: its final frame carries
	// the interrupted code well inside the drain budget.
	var final map[string]any
	for final == nil {
		frame, ok := waiting.readLine(wsdashboard.DefaultLockWait)
		if !ok {
			t.Fatal("the waiting stream ended without a final frame")
		}
		if frame["final"] == true {
			final = frame
		}
	}
	if code, _ := final["exit_code"].(float64); int(code) != mailboxWaitExitInterrupted {
		t.Fatalf("drained wait's final frame = %v", final)
	}
	if time.Since(triggeredAt) > wsdashboard.DefaultLockWait {
		t.Fatalf("the drained wait ended %v after the trigger", time.Since(triggeredAt))
	}

	var successor wsdashboard.Endpoint
	waitUntil(t, 30*time.Second, "a LAN daemon with a new pid", func() bool {
		ep, err := wsdashboard.ReadEndpoint(h.dir)
		if err != nil || ep.PID == h.ep.PID {
			return false
		}
		info, err := wsdashboard.Health(context.Background(), dashboardTestClient, ep)
		if err != nil || !info.LAN || info.PID != ep.PID {
			return false
		}
		successor = ep
		return true
	})
	diagnostics, err := os.ReadFile(filepath.Join(h.dir, "dashboard.log"))
	if err != nil || !strings.Contains(string(diagnostics), "preflight admitted; requesting shutdown of daemon "+version) {
		t.Fatalf("LAN change did not report successor readiness before requesting drain: %v", err)
	}
	for name, c := range map[string]*hostedConn{"before": before, "trigger": trigger} {
		if _, ok := c.readLine(wsdashboard.DefaultLockWait); ok {
			t.Fatalf("%s: a line instead of the drained stream's end", name)
		}
	}
	// The successor serves while the predecessor still runs the slow call:
	// the lock and endpoint were released before that call ended. The fake
	// git holds the call until the release file exists, so a slow runner
	// cannot end the call before this check.
	if slow != nil {
		if !wsstate.ProcessAlive(h.ep.PID) {
			t.Fatal("the predecessor exited before its slow call ended")
		}
		if err := os.WriteFile(filepath.Join(slowGit, "release"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	after := connectHosted(t, successor, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), nil))
	init := after.call("initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}})
	if init["result"] == nil {
		t.Fatalf("initialize on the successor = %v", init)
	}
	// ... and the slow call's answer is delivered before its stream ends.
	if slow != nil {
		for {
			resp, ok := slow.readLine(3 * wsdashboard.DefaultLockWait)
			if !ok {
				t.Fatal("the slow session's stream ended before its call was answered")
			}
			if id, _ := resp["id"].(float64); int(id) == slowCallID {
				if resp["error"] != nil || !strings.Contains(toolText(t, resp), "master") {
					t.Fatalf("slow git.status answer = %v", resp)
				}
				if held := time.Since(slowSentAt); held < 3*wsdashboard.DefaultLockWait/2-500*time.Millisecond {
					t.Fatalf("the slow call answered after %v; the fake git did not hold it", held)
				}
				break
			}
		}
		if _, ok := slow.readLine(wsdashboard.DefaultLockWait); ok {
			t.Fatal("a line after the slow session's answer")
		}
	}
	waitUntil(t, 10*time.Second, "the predecessor to exit", func() bool { return predecessorExited(h.ep.PID) })

	// A hello whose session the dashboard does not apply to, or whose
	// global config is another one, never triggers a replacement: it
	// declares no dashboard manifest, sets WS_MCP_NO_DASHBOARD=1, or
	// carries a WS_CONFIG_HOME other than the daemon's. Each resolves
	// lan_enabled=false against the LAN successor (the global file now says
	// false too), so only the guards keep the successor in place.
	setHostedDashboardLAN(t, after, false)
	for name, overrides := range map[string]map[string]string{
		"no manifest":       {"WS_MCP_CONFIG_MANIFESTS": ""},
		"dashboard off":     {"WS_MCP_NO_DASHBOARD": "1"},
		"other config home": {"WS_CONFIG_HOME": t.TempDir()},
	} {
		c := connectHosted(t, successor, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), overrides))
		if init := c.call("initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}}); init["result"] == nil {
			t.Fatalf("%s: initialize = %v", name, init)
		}
		c.conn.Close()
	}
	// initialize has completed after Accept's synchronous configuration guard.
	// A replacement intent is logged synchronously before its goroutine starts,
	// so this also catches a scheduled replacement that has not published yet.
	ignoredLog, err := os.ReadFile(filepath.Join(h.dir, "dashboard.log"))
	if err != nil || strings.Contains(string(ignoredLog), "global dashboard.lan_enabled is now false; replacing this daemon") {
		t.Fatalf("ignored hellos scheduled a replacement: %v", err)
	}
	ep, err := wsdashboard.ReadEndpoint(h.dir)
	if err != nil || ep.PID != successor.PID {
		t.Fatalf("ignored hellos replaced daemon: %+v, %v", ep, err)
	}

	if info, err := wsdashboard.Health(context.Background(), dashboardTestClient, successor); err != nil || !info.LAN {
		t.Fatalf("health after the ignored hellos = %+v, %v", info, err)
	}
}

func setHostedDashboardLAN(t *testing.T, c *hostedConn, enabled bool) {
	t.Helper()
	resp := c.call("tools/call", map[string]any{
		"name": "config.tune",
		"arguments": map[string]any{
			"key":   "dashboard.lan_enabled",
			"value": strconv.FormatBool(enabled),
			"scope": "global",
		},
	})
	if errValue, ok := resp["error"]; ok {
		t.Fatalf("config.tune dashboard.lan_enabled=%t: %v", enabled, errValue)
	}
	result, _ := resp["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("config.tune dashboard.lan_enabled=%t returned an error: %v", enabled, resp)
	}
}

// TestHostedMailboxWaitResolvesARelativeRootAgainstTheHelloCwd: a relative
// --root names a directory under the launcher's cwd, not the daemon's. The
// worktree-scope slug makes the root matter: the wait resolves that store
// under the root, which exists only under the project.
func TestHostedMailboxWaitResolvesARelativeRootAgainstTheHelloCwd(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	h := startHostedDaemon(t)
	if err := os.MkdirAll(filepath.Join(h.project, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("sub"); err == nil {
		t.Fatal("the daemon's cwd has a sub directory too; the test cannot tell the roots apart")
	}
	argv := []string{"mailbox", "wait", "--session-key", "relative-root-key", "--root", "sub", "--slug", "amber@worktree", "--timeout", "1s", "--format", "json"}
	c := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeCLI, argv, os.Getpid(), nil))
	var final map[string]any
	var stderr strings.Builder
	for final == nil {
		frame, ok := c.readLine(10 * time.Second)
		if !ok {
			t.Fatalf("stream ended before the final frame; stderr: %s", stderr.String())
		}
		if frame["final"] == true {
			final = frame
		} else if data, _ := frame["data"].(string); frame["stream"] == "stderr" {
			stderr.WriteString(data)
		}
	}
	if code, _ := final["exit_code"].(float64); int(code) != mailboxWaitExitTimeout {
		t.Fatalf("final frame = %v; stderr: %s", final, stderr.String())
	}
}

// TestHostedMailboxWaitWokenByMailExitsZeroOnTheStream pins the final frame
// of a wait a mail wakes: exit_code is present and zero. The field used to
// be omitted when zero, and the launcher read a missing code as 1, so a
// delivered mail looked like a failed wait to the mod and the Pi waiter and
// the mail push never fired.
func TestHostedMailboxWaitWokenByMailExitsZeroOnTheStream(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	h := startHostedDaemon(t)
	const waitKey = "amber-tide-fox"
	daemonMail := wsmailbox.Paths{State: wsstate.Options{CacheHome: h.cache}}
	wait := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeCLI, []string{"mailbox", "wait", "--session-key", waitKey, "--timeout", "30s", "--format", "json"}, os.Getpid(), nil))
	waitUntil(t, 5*time.Second, "listening marker written", func() bool {
		_, ok, err := daemonMail.ReadListeningMarker(waitKey)
		return err == nil && ok
	})

	sender := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), nil))
	key := sender.login(h.project)
	sender.tool("mailbox.send", map[string]any{"session_key": key, "to": wsmailbox.ReplyIDPrefix + wsmailbox.ReplyID(waitKey), "content": "wake up"})

	var final map[string]any
	for {
		frame, ok := wait.readLine(15 * time.Second)
		if !ok {
			t.Fatal("stream ended before the final frame")
		}
		if frame["final"] == true {
			final = frame
			break
		}
	}
	code, present := final["exit_code"]
	if !present {
		t.Fatalf("the final frame carries no exit_code (the launcher would read 1): %v", final)
	}
	if code.(float64) != 0 || !strings.Contains(final["data"].(string), `"timed_out":false`) {
		t.Fatalf("final frame = %v, want exit_code 0 with the mail", final)
	}
}

// TestHostedMailboxWaitWakesOnNamedMail pins the wake for named-store mail:
// a hosted wait on a named address returns within about a second of a send
// to it, well inside its 10 s backstop. Mail written outside the daemon
// (what a /nudge used to announce) no longer exists: the daemon holds the
// mailbox ring, so an outside write is refused, and an unregistered nudge
// is still answered 404.
func TestHostedMailboxWaitWakesOnNamedMail(t *testing.T) {
	testHostedNamedMail(t, nil)
}

func testHostedNamedMail(t *testing.T, checkLatency func(time.Time)) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	h := startHostedDaemon(t)
	owner := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), map[string]string{"WS_MAILBOX": "alice@machine"}))
	waitKey := owner.login(h.project)
	owner.tool("todo.list", map[string]any{"session_key": waitKey})
	daemonMail := wsmailbox.Paths{
		Config: wsconfig.Options{ConfigHome: h.configHome, CacheHome: h.cache},
		State:  wsstate.Options{CacheHome: h.cache},
	}
	store, err := daemonMail.Machine()
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "alice registered to the owner", func() bool {
		p, ok, _, err := daemonMail.Store().NamedQueue(store, "alice")
		return err == nil && ok && p.Owner == waitKey
	})
	wait := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeCLI, []string{"mailbox", "wait", "--session-key", waitKey, "--slug", "alice@machine", "--timeout", "30s", "--format", "json"}, os.Getpid(), nil))
	waitUntil(t, 5*time.Second, "listening marker written", func() bool {
		_, ok, err := daemonMail.ReadListeningMarker(waitKey)
		return err == nil && ok
	})
	// The listening marker establishes that the hosted wait is registered.

	if err := daemonMail.Store().WithLock(store, func(s *wsmailbox.StoreFile) error {
		s.Queues = wsmailbox.AppendQueue(s.Queues, "alice", wsmailbox.Envelope{Content: "outside mail"})
		return nil
	}); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("an outside write while the daemon runs: err = %v, want the unsupported refusal", err)
	}
	if err := wsdashboard.SendNudge(context.Background(), dashboardTestClient, h.ep, wsdashboard.NudgeBody{ReplyID: "unregistered", Project: h.project}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("unregistered nudge err = %v, want 404", err)
	}

	sender := connectHosted(t, h.ep, h.hello(wsdashboard.ProxyModeMCP, []string{"serve", "--stdio"}, os.Getpid(), nil))
	key := sender.login(h.project)
	start := time.Now()
	sender.tool("mailbox.send", map[string]any{"session_key": key, "to": "alice@machine", "content": "named mail"})
	var final map[string]any
	for final == nil {
		frame, ok := wait.readLine(15 * time.Second)
		if !ok {
			t.Fatal("stream ended before the final frame")
		}
		if frame["final"] == true {
			final = frame
		}
	}
	if checkLatency != nil {
		checkLatency(start)
	}
	if code, _ := final["exit_code"].(float64); code != 0 || !strings.Contains(final["data"].(string), "named mail") {
		t.Fatalf("final frame = %v, want exit_code 0 with the named mail", final)
	}
}
