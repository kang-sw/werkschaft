package main

import (
	"bufio"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeProxyTestManifest is writeDashboardTestManifest with the LAN key.
func writeProxyTestManifest(t *testing.T, enabled bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dashboard-config-manifest.json")
	body := `{"schema_version": 1, "namespace": "dashboard.", "keys": [
  {"key": "dashboard.enabled", "type": "boolean", "default": ` + strconv.FormatBool(enabled) + `, "description": "test"},
  {"key": "dashboard.port", "type": "integer", "minimum": 0, "maximum": 65535, "default": 0, "description": "test"},
  {"key": "dashboard.lan_enabled", "type": "boolean", "default": false, "description": "test"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type hostedDaemon struct {
	bin, version, dir, cache, configHome, project string
	env                                           []string
	ep                                            wsdashboard.Endpoint
}

// startHostedDaemon builds the binary and runs its daemon-start on a scratch
// cache root, with a port-0 dashboard manifest declared in the environment.
func startHostedDaemon(t *testing.T) *hostedDaemon {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildDashboardTestBin(t, "")
	env, dir := dashboardTestEnv(t)
	versionCmd := exec.Command(bin, "version")
	versionCmd.Env = env
	versionOut, err := versionCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	rsrc, err := filepath.Abs(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, "ai-docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "ai-docs", "_index.md"), []byte("# Index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An explicit branch: the slow git.status check expects "master", and a
	// system gitconfig (Xcode's on macOS) may default to "main".
	if out, err := exec.Command("git", "init", "-q", "-b", "master", project).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	env = append(env,
		"WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true),
		"WS_RSRC_ROOT="+rsrc,
		"WS_SKILLS_ROOT="+filepath.Join(t.TempDir(), "missing-skills"),
		"WS_MCP_ALLOWED_TOOLS=",
	)
	h := &hostedDaemon{bin: bin, version: strings.TrimSpace(string(versionOut)), dir: dir, cache: cacheHomeFromEnv(t, env), configHome: envValue(t, env, "WS_CONFIG_HOME"), project: project, env: env}
	start := exec.Command(bin, "daemon-start")
	start.Env = env
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("daemon-start: %v\n%s", err, out)
	}
	h.ep = waitForEndpoint(t, dir, h.version, 10*time.Second)
	return h
}

// helloEnv is the daemon's test environment as a hello env map, with
// overrides on top.
func (h *hostedDaemon) helloEnv(overrides map[string]string) map[string]string {
	out := map[string]string{}
	for _, kv := range h.env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

func (h *hostedDaemon) hello(mode string, argv []string, ownerPID int, overrides map[string]string) wsdashboard.ProxyHello {
	return wsdashboard.ProxyHello{Protocol: wsdashboard.ProxyProtocol, Mode: mode, Argv: argv, Cwd: h.project, ProjectRoot: h.project, Env: h.helloEnv(overrides), OwnerPID: ownerPID, Version: h.version}
}

type hostedConn struct {
	t      *testing.T
	conn   net.Conn
	r      *bufio.Reader
	nextID int
}

// connect upgrades to the daemon at ep and sends hello; the accept line
// must be ok.
func connectHosted(t *testing.T, ep wsdashboard.Endpoint, hello wsdashboard.ProxyHello) *hostedConn {
	t.Helper()
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(ep.Port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(wstestutil.WaitDeadline(t))
	req := "GET " + wsdashboard.ProxyPath + " HTTP/1.1\r\nHost: 127.0.0.1:" + strconv.Itoa(ep.Port) + "\r\nUpgrade: " + wsdashboard.ProxyUpgrade + "\r\nConnection: Upgrade\r\nAuthorization: Bearer " + ep.Token + "\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	status, err := r.ReadString('\n')
	if err != nil || !strings.Contains(status, " 101 ") {
		t.Fatalf("upgrade status %q: %v", status, err)
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	raw, _ := json.Marshal(hello)
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("accept line: %v", err)
	}
	var accept wsdashboard.ProxyAccept
	if err := json.Unmarshal(line, &accept); err != nil || !accept.OK {
		t.Fatalf("hello refused: %s (%v)", line, err)
	}
	_ = conn.SetDeadline(time.Time{})
	return &hostedConn{t: t, conn: conn, r: r}
}

func (c *hostedConn) send(msg map[string]any) {
	c.t.Helper()
	raw, _ := json.Marshal(msg)
	if _, err := c.conn.Write(append(raw, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

// readLine reads one line within the unified wait budget; ok is false at EOF.
func (c *hostedConn) readLine(_ time.Duration) (map[string]any, bool) {
	c.t.Helper()
	deadline := wstestutil.WaitDeadline(c.t)
	_ = c.conn.SetReadDeadline(deadline)
	defer c.conn.SetReadDeadline(time.Time{})
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			c.t.Fatalf("no line before wait deadline (%s)", deadline.Format(time.RFC3339))
		}
		return nil, false
	}
	var msg map[string]any
	if err := json.Unmarshal(line, &msg); err != nil {
		c.t.Fatalf("line %q: %v", line, err)
	}
	return msg, true
}

func (c *hostedConn) call(method string, params any) map[string]any {
	c.t.Helper()
	c.nextID++
	msg := map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method}
	if params != nil {
		msg["params"] = params
	}
	c.send(msg)
	for {
		resp, ok := c.readLine(30 * time.Second)
		if !ok {
			c.t.Fatalf("%s: stream ended", method)
		}
		if id, _ := resp["id"].(float64); int(id) == c.nextID {
			return resp
		}
	}
}

// login runs initialize as a Claude client and ferrule at the project
// root; it returns the top-level lead session key.
func (c *hostedConn) login(root string) string {
	c.t.Helper()
	if init := c.call("initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "claude-code", "version": "0"}}); init["result"] == nil {
		c.t.Fatalf("initialize = %v", init)
	}
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	resp := c.call("tools/call", map[string]any{"name": "ferrule", "arguments": map[string]any{"root": root}})
	for _, segment := range strings.Split(toolText(c.t, resp), "\n") {
		if key, ok := strings.CutPrefix(strings.TrimSpace(segment), "session_key:"); ok {
			return strings.TrimSpace(key)
		}
	}
	c.t.Fatalf("ferrule answered no session key: %v", resp)
	return ""
}

func (c *hostedConn) tool(name string, args map[string]any) map[string]any {
	c.t.Helper()
	resp := c.call("tools/call", map[string]any{"name": name, "arguments": args})
	if resp["error"] != nil {
		c.t.Fatalf("%s: %v", name, resp["error"])
	}
	return resp
}

// ownerProcess is a stand-in launcher: a process whose PID the hello
// names as owner, and which the test ends when that launcher would exit.
func ownerProcess(t *testing.T) *exec.Cmd {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if goruntime.GOOS == "windows" {
		t.Skip("the stand-in owner process is sleep(1)")
	}
	owner := exec.Command("sleep", "120")
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Process.Kill(); _ = owner.Wait() })
	return owner
}

func waitUntil(t *testing.T, _ time.Duration, what string, cond func() bool) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		return cond(), what + " pending"
	})
}

// A Linux zombie has exited even if its supervisor has not reaped it yet.
// Unknown or unreadable status falls back to the ordinary liveness check.
func predecessorExited(pid int) bool {
	if !wsstate.ProcessAlive(pid) {
		return true
	}
	if goruntime.GOOS == "linux" {
		status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
		return err == nil && procStatusZombie(string(status))
	}
	return false
}

func procStatusZombie(status string) bool {
	for _, line := range strings.Split(status, "\n") {
		if key, value, ok := strings.Cut(line, ":"); ok && key == "State" {
			fields := strings.Fields(value)
			return len(fields) == 2 && fields[0] == "Z" && fields[1] == "(zombie)"
		}
	}
	return false
}

func TestProcStatusZombie(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		want         bool
	}{
		{"zombie", "Name:\tws-mcp\nState:\tZ (zombie)\n", true},
		{"running", "State:\tR (running)\n", false},
		{"unknown", "State:\t? (unknown)\n", false},
		{"missing", "Name:\tws-mcp\n", false},
		{"empty state", "State:\t\n", false},
		{"malformed", "State Z (zombie)\n", false},
		{"incomplete zombie", "State:\tZ\n", false},
		{"not a state code", "State:\tZombie\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := procStatusZombie(tc.status); got != tc.want {
				t.Fatalf("procStatusZombie(%q) = %v, want %v", tc.status, got, tc.want)
			}
		})
	}
}

// slowGitDir is a directory with a git that, for the given subcommand,
// creates the directory's "started" file, sleeps delay, then waits (up to
// 30 s) for its "release" file before running the real git with the same
// arguments, marking its stderr so a caller can tell it ran. On Windows the
// script cannot run and the result is "", which a caller treats as no slow
// git (the POSIX script is the only shim; a .cmd shim has no portable
// sleep or file wait).
func slowGitDir(t *testing.T, subcommand string, delay time.Duration) string {
	t.Helper()
	if goruntime.GOOS == "windows" {
		return ""
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(dir, "release"), nil, 0o644) })
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do if [ \"$a\" = " + subcommand + " ]; then\n" +
		"  : > \"" + filepath.Join(dir, "started") + "\"\n" +
		"  sleep " + strconv.FormatFloat(delay.Seconds(), 'f', 1, 64) + "\n" +
		"  i=0; while [ ! -e \"" + filepath.Join(dir, "release") + "\" ] && [ $i -lt 300 ]; do sleep 0.1; i=$((i+1)); done\n" +
		"  echo SLOW-GIT-DONE >&2; break\n" +
		"fi; done\n" +
		"exec " + realGit + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}
