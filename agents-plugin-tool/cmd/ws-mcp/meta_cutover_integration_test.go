//go:build heavy

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wskey"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wstrackerhook"
	_ "modernc.org/sqlite"
)

const (
	pinnedPreCutoverCommit  = "b118102ab"
	pinnedPreCutoverVersion = "0.53.0-precutover"
	postCutoverVersion      = "0.53.1-postcutover"
)

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

type cutoverDaemon struct {
	cmd *exec.Cmd
	ep  wsdashboard.Endpoint
	out *lockedBuffer
	dir string
}

func startCutoverDaemon(t *testing.T, bin string, env []string, dir, wantVersion string, extraArgs ...string) *cutoverDaemon {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	hasPort := false
	for _, a := range extraArgs {
		if a == "--port" || strings.HasPrefix(a, "--port=") {
			hasPort = true
			break
		}
	}
	args := []string{"dashboard"}
	if !hasPort {
		args = append(args, "--port", "0")
	}
	args = append(args, extraArgs...)
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	out := &lockedBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", bin, err)
	}
	d := &cutoverDaemon{cmd: cmd, out: out, dir: dir}
	t.Cleanup(func() {
		if d.cmd.ProcessState == nil && d.cmd.Process != nil {
			if ep, err := wsdashboard.ReadEndpoint(dir); err == nil && ep.PID == d.cmd.Process.Pid {
				_ = wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual})
			}
			done := make(chan error, 1)
			go func() { done <- d.cmd.Wait() }()
			timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
			defer timer.Stop()
			select {
			case <-done:
			case <-timer.C:
				_ = d.cmd.Process.Kill()
				<-done
			}
		}
	})
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("daemon output (%s):\n%s", wantVersion, out.String())
		}
	})
	d.ep = waitForEndpoint(t, dir, wantVersion, 0)
	if d.ep.PID != cmd.Process.Pid {
		t.Fatalf("started daemon pid=%d, endpoint pid=%d (log:\n%s)", cmd.Process.Pid, d.ep.PID, out.String())
	}
	return d
}

func (d *cutoverDaemon) stop(t *testing.T) {
	t.Helper()
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, d.ep, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual}); err != nil {
		t.Fatalf("shutdown %s: %v\nlog:\n%s", d.ep.Version, err, d.out.String())
	}
	if err := waitExit(t, d.cmd, 0); err != nil {
		t.Fatalf("daemon exit (%s): %v\nlog:\n%s", d.ep.Version, err, d.out.String())
	}
}

func daemonCookie(t *testing.T, ep wsdashboard.Endpoint) *http.Cookie {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/auth/cookie", ep.Port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := dashboardTestClient.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/cookie: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/cookie status=%d body=%s", resp.StatusCode, body)
	}
	var payload struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Name == "" || payload.Value == "" {
		t.Fatalf("decode /auth/cookie: %v (%s)", err, body)
	}
	return &http.Cookie{Name: payload.Name, Value: payload.Value}
}

func daemonJSON(t *testing.T, ep wsdashboard.Endpoint, cookie *http.Cookie, method, path string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", ep.Port)
	req, err := http.NewRequest(method, origin+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	if method == http.MethodPost {
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := dashboardTestClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s: %v", method, path, err)
	}
	return resp.StatusCode, raw
}

func runWSMCP(t *testing.T, bin string, env []string, cwd string, args ...string) (string, string, error) {
	t.Helper()
	return runWSMCPWithStdin(t, bin, env, cwd, "", args...)
}

func runWSMCPWithStdin(t *testing.T, bin string, env []string, cwd, stdin string, args ...string) (string, string, error) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Dir = cwd
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func cutoverProxyHello(env []string, root, version, mode string, argv ...string) wsdashboard.ProxyHello {
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	return wsdashboard.ProxyHello{
		Protocol:    wsdashboard.ProxyProtocol,
		Mode:        mode,
		Argv:        argv,
		Cwd:         root,
		ProjectRoot: root,
		Env:         envMap,
		OwnerPID:    os.Getpid(),
		Version:     version,
	}
}

func runHostedCLICall(t *testing.T, ep wsdashboard.Endpoint, env []string, cwd string, args ...string) (string, string, int) {
	t.Helper()
	conn := connectHosted(t, ep, cutoverProxyHello(env, cwd, ep.Version, wsdashboard.ProxyModeCLI, args...))
	defer conn.conn.Close()
	var stderr bytes.Buffer
	for {
		frame, ok := conn.readLine(0)
		if !ok {
			t.Fatalf("hosted CLI %v ended without final frame (stderr=%q)", args, stderr.String())
		}
		if stream, _ := frame["stream"].(string); stream == "stderr" {
			if data, _ := frame["data"].(string); data != "" {
				stderr.WriteString(data)
			}
			continue
		}
		if final, _ := frame["final"].(bool); final {
			data, _ := frame["data"].(string)
			exitCode, _ := frame["exit_code"].(float64)
			return data, stderr.String(), int(exitCode)
		}
	}
}

func initCutoverGitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
		{"commit", "--allow-empty", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

func writeFakeClaudeOnPath(t *testing.T, env []string) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake claude wrapper script")
	}
	binDir := t.TempDir()
	script := `#!/usr/bin/env python3
import json, os, sys, time, queue, threading

if "--version" in sys.argv:
    print("2.1.326 (fake)")
    sys.exit(0)

init = {
    "type": "system",
    "subtype": "init",
    "session_id": "fake-claude-sess-1",
    "permissionMode": "dontAsk",
    "claude_code_version": "2.1.326",
    "tools": [],
    "slash_commands": ["compact"],
}
print(json.dumps(init), flush=True)

# A reader observes EOF even while the main loop is waiting on a turn gate.
lines = queue.Queue()
eof = threading.Event()
def read_input():
    try:
        for line in sys.stdin:
            lines.put(line)
    finally:
        eof.set()
        lines.put(None)
threading.Thread(target=read_input, daemon=True).start()
for line in iter(lines.get, None):
    line = line.strip()
    if not line:
        continue
    try:
        msg = json.loads(line)
    except Exception:
        continue
    t = msg.get("type")
    if t == "control_request":
        req_id = msg.get("request_id", "")
        print(json.dumps({"type": "control_response", "response": {"subtype": "success", "request_id": req_id, "response": {}}}), flush=True)
        continue
    if t == "user":
        raw_text = json.dumps(msg)
        marker = "WAIT_UNTIL_FILE:"
        if marker in raw_text:
            after = raw_text.split(marker, 1)[1]
            gate = ""
            for ch in after:
                if ch in '"\\\n\r\t ':
                    break
                gate += ch
            if gate:
                deadline = time.time() + 180
                while time.time() < deadline and not os.path.exists(gate):
                    if eof.wait(0.05):
                        sys.exit(0)
        print(json.dumps({"type": "assistant", "message": {"role": "assistant", "content": [{"type": "text", "text": "ack"}]}}), flush=True)
        print(json.dumps({"type": "result", "subtype": "success", "session_id": "fake-claude-sess-1", "result": "ack", "duration_ms": 5}), flush=True)
`
	claudePath := filepath.Join(binDir, "claude")
	if err := os.WriteFile(claudePath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			out = append(out, "PATH="+binDir+string(os.PathListSeparator)+strings.TrimPrefix(entry, "PATH="))
			replaced = true
		} else {
			out = append(out, entry)
		}
	}
	if !replaced {
		out = append(out, "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return out
}

var (
	cutoverHolderPythonOnce sync.Once
	cutoverHolderPythonPath string
)

func cutoverHolderPython(env []string) string {
	for _, entry := range env {
		if strings.HasPrefix(entry, wsholder.PythonEnv+"=") {
			if p := strings.TrimPrefix(entry, wsholder.PythonEnv+"="); p != "" {
				return p
			}
		}
	}
	cutoverHolderPythonOnce.Do(func() {
		pathEnv := ""
		for _, entry := range env {
			if strings.HasPrefix(entry, "PATH=") {
				pathEnv = strings.TrimPrefix(entry, "PATH=")
				break
			}
		}
		names := []string{"python3", "python"}
		if runtime.GOOS == "windows" {
			names = []string{"python3.exe", "python.exe", "python3", "python"}
		}
		for _, dir := range filepath.SplitList(pathEnv) {
			if dir == "" {
				continue
			}
			for _, name := range names {
				cand := filepath.Join(dir, name)
				info, err := os.Stat(cand)
				if err != nil || info.IsDir() {
					continue
				}
				out, err := exec.Command(cand, "-c", "import sys; print(sys.version_info >= (3, 10))").Output()
				if err == nil && strings.TrimSpace(string(out)) == "True" {
					cutoverHolderPythonPath = cand
					return
				}
			}
		}
	})
	return cutoverHolderPythonPath
}

func envWithManifest(t *testing.T, dashboardEnabled bool) ([]string, string) {
	t.Helper()
	env, dir := dashboardTestEnv(t)
	env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, dashboardEnabled))
	if py := cutoverHolderPython(env); py != "" {
		env = setEnvKey(env, wsholder.PythonEnv, py)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupMetaHolders(t, dir) })
	return env, dir
}

func setEnvKey(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			out = append(out, prefix+value)
			replaced = true
		} else {
			out = append(out, entry)
		}
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}

// mintKeyWithEnv seeds a legacy split-layout key fixture (<cache>/sessions/<key>/key.json)
// directly without opening sessions.db, so pinned pre-cutover binaries and pre-cutover
// import fixtures work without touching daemon-exclusive SQLite.
func mintKeyWithEnv(t *testing.T, env []string, root string, lead bool) string {
	t.Helper()
	cacheHome := envValue(t, env, "WS_CACHE_HOME")
	scope := "delegate"
	canonical := root
	if lead {
		scope = "lead"
		cmd := exec.Command("git", "-C", root, "rev-parse", "--show-toplevel")
		if out, err := cmd.Output(); err == nil {
			if top := strings.TrimSpace(string(out)); top != "" {
				canonical = top
			}
		}
		if evaluated, err := filepath.EvalSymlinks(canonical); err == nil {
			canonical = evaluated
		}
		canonical = filepath.Clean(canonical)
	}
	sessionsDir := filepath.Join(cacheHome, "sessions")
	if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
		t.Fatalf("create sessions dir %s: %v", sessionsDir, err)
	}
	payload, err := json.Marshal(struct {
		SchemaVersion int    `json:"schema_version"`
		Root          string `json:"root"`
		Scope         string `json:"scope"`
	}{
		SchemaVersion: 2,
		Root:          canonical,
		Scope:         scope,
	})
	if err != nil {
		t.Fatal(err)
	}
	const maxAttempts = 64
	for i := 0; i < maxAttempts; i++ {
		key, err := wskey.Generate()
		if err != nil {
			t.Fatalf("wskey.Generate: %v", err)
		}
		if _, err := os.Stat(filepath.Join(cacheHome, "keys", key+".json")); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		keyDir := filepath.Join(sessionsDir, key)
		if err := os.Mkdir(keyDir, 0o755); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			t.Fatalf("create key dir %s: %v", keyDir, err)
		}
		if err := os.WriteFile(filepath.Join(keyDir, "key.json"), payload, 0o644); err != nil {
			t.Fatalf("write key.json for %s: %v", key, err)
		}
		return key
	}
	t.Fatalf("could not mint unique legacy split key fixture under %s", sessionsDir)
	return ""
}

func triggerOldPrune(t *testing.T, oldBin string, env []string, repo, leadKey string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	// Invoke todo.list through the pinned b118102ab binary with a fresh unregistered
	// lead key. On first dashboard registration, b118102ab's dashboardTouch
	// invokes wsdashboard.PruneRegistrations(dir, now, RegistryRetention).
	if leadKey == "" {
		leadKey = mintKeyWithEnv(t, env, repo, true)
	}
	argsJSON, _ := json.Marshal(map[string]any{"session_key": leadKey})
	// Direct call in b118102ab calls dashboardTouch when dashboard is enabled in config.
	stdout, stderr, err := runWSMCP(t, oldBin, env, repo, "call", "todo.list", string(argsJSON))
	if err != nil {
		t.Fatalf("oldBin todo.list failed: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
}

func waitHeldTurnDone(t *testing.T, ep wsdashboard.Endpoint, cookie *http.Cookie, dir, replyID string, deadline time.Duration) wsagent.State {
	t.Helper()
	ringDir := filepath.Join(wsdashboard.SessionDir(dir, replyID), "ring")
	return waitAgentState(t, ep, cookie, replyID, deadline, func(s wsagent.State) bool {
		if !s.Process || s.Status != wsagent.StatusIdle {
			return false
		}
		entries, err := os.ReadDir(ringDir)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if raw, err := os.ReadFile(filepath.Join(ringDir, e.Name())); err == nil && strings.Contains(string(raw), "ack") {
				return true
			}
		}
		return false
	})
}

func waitAgentState(t *testing.T, ep wsdashboard.Endpoint, cookie *http.Cookie, replyID string, _ time.Duration, pred func(wsagent.State) bool) wsagent.State {
	t.Helper()
	var matched wsagent.State
	wstestutil.Wait(t, "agent "+replyID+" state", func() (bool, string) {
		st, body := daemonJSON(t, ep, cookie, http.MethodGet, "/agents/"+replyID, nil)
		if st != http.StatusOK {
			return false, fmt.Sprintf("status=%d body=%s", st, body)
		}
		var cur wsagent.State
		if err := json.Unmarshal(body, &cur); err != nil {
			return false, fmt.Sprintf("status=%d decode=%v body=%s", st, err, body)
		}
		if !pred(cur) {
			return false, fmt.Sprintf("status=%d parsed=%+v", st, cur)
		}
		matched = cur
		return true, ""
	})
	return matched
}

func writeConfigJSON(t *testing.T, env []string, doc map[string]any) {
	t.Helper()
	cfgDir := envValue(t, env, "WS_CONFIG_HOME")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeLegacyAgentRecord(t *testing.T, dir string, rec wsagent.Record) {
	t.Helper()
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = 1
	}
	sessDir := wsdashboard.SessionDir(dir, rec.ReplyID)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, wsdashboard.AgentRecordFileName), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeLegacyFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestMetaCutoverInterruptedWithPinnedOldDaemonIntervening covers interrupted
// import and fencing, historical permission lowering and pruning, and recovery
// while preserving adjacent files.

func TestMetaCutoverInterruptedWithPinnedOldDaemonIntervening(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	oldBin, newBin := cutoverTestBins(t)

	t.Run("interrupted-before-fence-with-real-old-daemon-and-prune", func(t *testing.T) {
		env, dir := envWithManifest(t, true)
		env = writeFakeClaudeOnPath(t, env)
		repo := initCutoverGitRepo(t, filepath.Join(t.TempDir(), "repo"))
		leadKey := mintKeyWithEnv(t, env, repo, true)
		leadID := wsmailbox.ReplyID(leadKey)
		nowStr := time.Now().UTC().Format(time.RFC3339)

		// Active hosted lead with workdir-write permission.
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
			SchemaVersion: 1, ReplyID: leadID, Project: repo, Harness: wsagent.BackendClaude,
			Hosted: true, RegisteredAt: nowStr, HeartbeatAt: nowStr,
		}); err != nil {
			t.Fatal(err)
		}
		writeLegacyAgentRecord(t, dir, wsagent.Record{
			ReplyID: leadID, Profile: wsagent.LeadProfileClaude, Backend: wsagent.BackendClaude,
			Root: repo, WSKey: leadKey, Lead: true, CreatedAt: nowStr,
		})
		leadDir := wsdashboard.SessionDir(dir, leadID)
		writeLegacyFile(t, filepath.Join(leadDir, "permission.json"), []byte(`{"permission_level":"workdir-write"}`+"\n"))
		writeLegacyFile(t, filepath.Join(leadDir, "label.json"), []byte(`{"label":"Intervened Lead"}`+"\n"))

		// Expired non-hosted session with a label so old prune removes it.
		const expiredID = "expiredbeforefence01"
		oldStamp := time.Now().Add(-wsdashboard.RegistryRetention - 48*time.Hour).UTC().Format(time.RFC3339)
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
			SchemaVersion: 1, ReplyID: expiredID, Project: repo, Harness: wsagent.BackendClaude,
			RegisteredAt: oldStamp, HeartbeatAt: oldStamp, EndedAt: oldStamp,
		}); err != nil {
			t.Fatal(err)
		}
		writeLegacyFile(t, filepath.Join(wsdashboard.SessionDir(dir, expiredID), "label.json"), []byte(`{"label":"Should Be Pruned"}`+"\n"))

		// Protected adjacent files that cutover must never alter or remove.
		// Place live snapshot/ring files under an active terminal (non-hosted) session
		// so the runner's hosted-lead startup snapshot refresh does not touch them, while
		// also asserting leadID's own inbox, visibility, registration, and root files stay intact.
		const terminalID = "terminaladjacent01"
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
			SchemaVersion: 1, ReplyID: terminalID, Project: repo, Harness: wsagent.BackendClaude,
			RegisteredAt: nowStr, HeartbeatAt: nowStr,
		}); err != nil {
			t.Fatal(err)
		}
		termDir := wsdashboard.SessionDir(dir, terminalID)
		adjacent := map[string][]byte{
			filepath.Join(termDir, "snapshot.json"):        []byte(`{"schema":1,"marker":"keep-snap"}` + "\n"),
			filepath.Join(termDir, "ring", "000001.jsonl"): []byte(`{"k":"keep-ring"}` + "\n"),
			filepath.Join(leadDir, "inbox", "000001.json"): []byte(`{"id":"keep-inbox"}` + "\n"),
			filepath.Join(dir, "hire-proposals.json"):      []byte(`[]` + "\n"),
			filepath.Join(dir, "workspace-admission.json"): []byte(`{"version":1,"entries":[]}` + "\n"),
			filepath.Join(leadDir, "visibility.json"):      []byte(`{"hidden":false}` + "\n"),
		}
		for p, b := range adjacent {
			writeLegacyFile(t, p, b)
		}
		regBefore, err := os.ReadFile(wsdashboard.RegistrationPath(dir, terminalID))
		if err != nil {
			t.Fatal(err)
		}

		// 1. Interrupt cutover right after Stage, BEFORE any fence is applied.
		st, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		stopErr := errors.New("injected crash before fencing")
		_, err = st.Cutover(context.Background(), wsmeta.CutoverOptions{
			Validate: map[string]wsmeta.LegacyValidator{
				wsmeta.StoreAgentRecord:       wsagent.ValidateLegacyRecord,
				wsmeta.StoreUsageHistory:      wsdashboard.ValidateLegacyUsageHistory,
				wsmeta.StoreUsageHistoryCodex: wsdashboard.ValidateLegacyUsageHistory,
				wsmeta.StoreUsageHistoryAgy:   wsdashboard.ValidateLegacyUsageHistory,
			},
			BeforeFence: func(int, []wsmeta.Capture) error { return stopErr },
		})
		if !errors.Is(err, stopErr) {
			st.Close()
			t.Fatalf("expected injected pre-fence error, got %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}

		// 2. Intervene with the REAL pinned b118102ab daemon: lower leadID's
		// permission to read-only, and trigger b118102ab's real PruneRegistrations
		// to prune expiredID.
		oldD := startCutoverDaemon(t, oldBin, env, dir, pinnedPreCutoverVersion)
		cookie := daemonCookie(t, oldD.ep)
		status, body := daemonJSON(t, oldD.ep, cookie, http.MethodPost, "/agents/"+leadID+"/settings/permission", map[string]any{
			"permission_level": "read-only",
		})
		if status != http.StatusOK {
			t.Fatalf("old daemon lower permission status=%d body=%s", status, body)
		}
		permOnDisk, err := os.ReadFile(filepath.Join(leadDir, "permission.json"))
		if err != nil || !strings.Contains(string(permOnDisk), `"read-only"`) {
			t.Fatalf("old daemon did not persist lowered permission.json: %q (%v)", permOnDisk, err)
		}
		triggerOldPrune(t, oldBin, env, repo, "")
		if _, err := os.Stat(wsdashboard.SessionDir(dir, expiredID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("pinned old binary did not prune expired session %s: %v", expiredID, err)
		}
		oldD.stop(t)

		// 3. Retry cutover by starting the NEW daemon.
		newD := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion)
		newCookie := daemonCookie(t, newD.ep)
		got := waitAgentState(t, newD.ep, newCookie, leadID, 5*time.Second, func(s wsagent.State) bool {
			return s.PermissionLevel == wsagent.PermissionReadOnly
		})
		if got.PermissionSource != "explicit" {
			t.Fatalf("expected explicit lowered permission after retry, got %+v", got)
		}
		newD.stop(t)

		// Verify pruned session was neither recreated on disk nor imported into SQLite.
		if _, err := os.Stat(wsdashboard.SessionDir(dir, expiredID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("pruned session %s was recreated during cutover retry: %v", expiredID, err)
		}
		verifyStore, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer verifyStore.Close()
		snap, err := verifyStore.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := snap.Labels[expiredID]; ok {
			t.Fatalf("pruned session %s was imported into labels", expiredID)
		}
		if _, ok := snap.Records[expiredID]; ok {
			t.Fatalf("pruned session %s was imported into agent_records", expiredID)
		}
		// Protected adjacent files must remain untouched.
		for p, want := range adjacent {
			gotBytes, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(gotBytes, want) {
				t.Fatalf("protected adjacent file %s changed: got=%q want=%q err=%v", p, gotBytes, want, err)
			}
		}
		if regAfter, err := os.ReadFile(wsdashboard.RegistrationPath(dir, terminalID)); err != nil || !bytes.Equal(regAfter, regBefore) {
			t.Fatalf("registration.json changed across cutover: err=%v", err)
		}
	})

	t.Run("interrupted-after-partial-fence-and-both-sides-of-commit", func(t *testing.T) {
		validators := map[string]wsmeta.LegacyValidator{
			wsmeta.StoreAgentRecord:       wsagent.ValidateLegacyRecord,
			wsmeta.StoreUsageHistory:      wsdashboard.ValidateLegacyUsageHistory,
			wsmeta.StoreUsageHistoryCodex: wsdashboard.ValidateLegacyUsageHistory,
			wsmeta.StoreUsageHistoryAgy:   wsdashboard.ValidateLegacyUsageHistory,
		}
		seedDir := func(t *testing.T) (string, string) {
			t.Helper()
			dir := t.TempDir()
			const rid = "faultlead01"
			sessDir := wsdashboard.SessionDir(dir, rid)
			writeLegacyFile(t, filepath.Join(sessDir, "permission.json"), []byte(`{"permission_level":"workdir-write"}`+"\n"))
			writeLegacyFile(t, filepath.Join(sessDir, "label.json"), []byte(`{"label":"Original Label"}`+"\n"))
			writeLegacyFile(t, filepath.Join(dir, wsmeta.LegacyTrackerHooksConfigName), []byte(`{"hooks":[]}`+"\n"))
			return dir, rid
		}

		// Case 1: kill after fence replacement on disk, BEFORE its journal mark (fence-replaced).
		dir1, rid1 := seedDir(t)
		fenceFault := errors.New("crash after fence replacement before mark")
		hitCount := 0
		st1, err := wsmeta.Open(dir1, wsmeta.Options{
			CheckpointIdle: -1,
			Fault: func(stage string) error {
				if stage == "fence-replaced" {
					hitCount++
					if hitCount == 2 { // 1st is tracker-hooks removal, 2nd is permission.json replacement
						return fenceFault
					}
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = st1.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: validators})
		if !errors.Is(err, fenceFault) {
			st1.Close()
			t.Fatalf("expected fence-replaced fault, got %v", err)
		}
		st1.Close()
		// Legacy permission.json on disk is ALREADY replaced by the fence bytes!
		if raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir1, rid1), "permission.json")); err != nil || !strings.Contains(string(raw), wsmeta.PermissionCutoverFencedLevel) {
			t.Fatalf("expected fenced permission.json on disk before crash recovery, got %q (%v)", raw, err)
		}
		// Retry without fault: must recover ORIGINAL staged bytes ("workdir-write"), never "!cutover-fenced".
		st1Retry, err := wsmeta.Open(dir1, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer st1Retry.Close()
		if done, err := st1Retry.ImportComplete(context.Background()); err != nil || done {
			t.Fatalf("ImportComplete before retry = (%v, %v), want false", done, err)
		}
		if _, err := st1Retry.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: validators}); err != nil {
			t.Fatalf("retry after fence-replaced crash: %v", err)
		}
		snap1, err := st1Retry.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if gotPerm := snap1.Permissions[rid1].Level; gotPerm != "workdir-write" {
			t.Fatalf("recovery lost original staged permission: got %+v", snap1.Permissions[rid1])
		}
		if snap1.Labels[rid1] != "Original Label" {
			t.Fatalf("recovery label = %q, want Original Label", snap1.Labels[rid1])
		}

		// Case 2: interrupt on BOTH sides of the import commit (commit-imported = rolled back; commit-done = committed).
		dir2, rid2 := seedDir(t)
		preCommitFault := errors.New("crash inside tx before marker")
		st2, err := wsmeta.Open(dir2, wsmeta.Options{
			CheckpointIdle: -1,
			Fault: func(stage string) error {
				if stage == "commit-imported" {
					return preCommitFault
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = st2.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: validators})
		if !errors.Is(err, preCommitFault) {
			st2.Close()
			t.Fatalf("expected commit-imported fault, got %v", err)
		}
		st2.Close()
		// Neither imported rows nor marker may be visible after rollback.
		db, err := sql.Open("sqlite", filepath.Join(dir2, wsmeta.DBName))
		if err != nil {
			t.Fatal(err)
		}
		var labelCount int
		if err := db.QueryRow(`SELECT COUNT(*) FROM labels`).Scan(&labelCount); err != nil {
			db.Close()
			t.Fatal(err)
		}
		db.Close()
		if labelCount != 0 {
			t.Fatalf("rolled-back commit left %d visible rows in labels", labelCount)
		}

		// Now crash AFTER commit tx committed (commit-done): both import and marker MUST be visible together.
		postCommitFault := errors.New("crash right after commit tx")
		st2Post, err := wsmeta.Open(dir2, wsmeta.Options{
			CheckpointIdle: -1,
			Fault: func(stage string) error {
				if stage == "commit-done" {
					return postCommitFault
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = st2Post.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: validators})
		if !errors.Is(err, postCommitFault) {
			st2Post.Close()
			t.Fatalf("expected commit-done fault, got %v", err)
		}
		st2Post.Close()

		st2Verify, err := wsmeta.Open(dir2, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer st2Verify.Close()
		if done, err := st2Verify.ImportComplete(context.Background()); err != nil || !done {
			t.Fatalf("ImportComplete after post-commit crash = (%v, %v), want true", done, err)
		}
		snap2, err := st2Verify.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if snap2.Labels[rid2] != "Original Label" || snap2.Permissions[rid2].Level != "workdir-write" {
			t.Fatalf("import not visible with completion marker: labels=%v perms=%+v", snap2.Labels, snap2.Permissions)
		}
	})
}

func findTrackerStoreDir(t *testing.T, env []string, storeID string) string {
	t.Helper()
	// Check both WS_CONFIG_HOME/tracker and WS_CACHE_HOME/tracker for registry.json.
	candidates := []string{
		filepath.Join(envValue(t, env, "WS_CONFIG_HOME"), "tracker", "stores.json"),
		filepath.Join(envValue(t, env, "WS_CONFIG_HOME"), "tracker", "registry.json"),
		filepath.Join(envValue(t, env, "WS_CACHE_HOME"), "tracker", "stores.json"),
		filepath.Join(envValue(t, env, "WS_CACHE_HOME"), "tracker", "registry.json"),
	}
	for _, p := range candidates {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var doc struct {
			Stores []struct {
				ID  string `json:"id"`
				Dir string `json:"dir"`
			} `json:"stores"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			for _, s := range doc.Stores {
				if s.ID == storeID && s.Dir != "" {
					if real, err := filepath.EvalSymlinks(s.Dir); err == nil {
						return real
					}
					return s.Dir
				}
			}
		}
	}
	// Fallback: walk WS_CONFIG_HOME and WS_CACHE_HOME for stores.json/registry.json.
	for _, root := range []string{envValue(t, env, "WS_CONFIG_HOME"), envValue(t, env, "WS_CACHE_HOME")} {
		var found string
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".json") {
				return nil
			}
			raw, err := os.ReadFile(p)
			if err != nil || !bytes.Contains(raw, []byte(`"`+storeID+`"`)) {
				return nil
			}
			var doc struct {
				Stores []struct {
					ID  string `json:"id"`
					Dir string `json:"dir"`
				} `json:"stores"`
			}
			if json.Unmarshal(raw, &doc) == nil {
				for _, s := range doc.Stores {
					if s.ID == storeID && s.Dir != "" {
						found = s.Dir
						return fs.SkipAll
					}
				}
			}
			return nil
		})
		if found != "" {
			if real, err := filepath.EvalSymlinks(found); err == nil {
				return real
			}
			return found
		}
	}
	t.Fatalf("could not locate tracker store %q directory", storeID)
	return ""
}

func relocateRegisteredStoreDir(t *testing.T, env []string, storeID, destDir string) {
	t.Helper()
	regPath := filepath.Join(envValue(t, env, "WS_CONFIG_HOME"), "tracker", "stores.json")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	stores, _ := doc["stores"].([]any)
	moved := false
	for _, entry := range stores {
		m, _ := entry.(map[string]any)
		if m["id"] != storeID {
			continue
		}
		srcDir, _ := m["dir"].(string)
		if srcDir == "" {
			t.Fatalf("store %q has empty dir in %s", storeID, regPath)
		}
		if err := os.RemoveAll(destDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(srcDir, destDir); err != nil {
			t.Fatalf("relocate store %q %s -> %s: %v", storeID, srcDir, destDir, err)
		}
		m["dir"] = destDir
		moved = true
		break
	}
	if !moved {
		t.Fatalf("store %q not found in %s", storeID, regPath)
	}
	updated, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(regPath, append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitForFileContains(t *testing.T, path, substr string, _ time.Duration) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("%s to contain %q", path, substr), func() (bool, string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return false, err.Error()
		}
		if strings.Contains(string(raw), substr) {
			return true, ""
		}
		return false, fmt.Sprintf("current content:\n%s", raw)
	})
}

// TestMetaCutoverDirectCallsStdioBarrierAndRecovery verifies:
//   - direct ws-mcp call and serve --stdio are refused both without and with a
//     running daemon, while hosted MCP (serve --stdio) and CLI (call) succeed
//     through the daemon /mcp proxy;
//   - (2122) prestarted successor (including Support) reads metadata only after
//     acquiring dashboard.lock while predecessor drains and closes SQLite before unlock;
//   - (1985) schema/error protection (newer schema_version refused) and the
//     documented offline SQLite recovery path (stop -> inspect/repair -> restart).
func TestMetaCutoverDirectCallsStdioBarrierAndRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	_, newBin := cutoverTestBins(t)
	env, dir := envWithManifest(t, true)
	env = writeFakeClaudeOnPath(t, env)
	repo := initCutoverGitRepo(t, filepath.Join(t.TempDir(), "repo"))

	assertDirectRefused := func(label string, runEnv []string, args []string, stdin string) {
		t.Helper()
		out, errOut, err := runWSMCPWithStdin(t, newBin, runEnv, repo, stdin, args...)
		if err == nil {
			t.Fatalf("%s unexpectedly succeeded: stdout=%q stderr=%q", label, out, errOut)
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			t.Fatalf("%s err = %v, want exit code 1 (stderr=%q)", label, err, errOut)
		}
		if out != "" {
			t.Fatalf("%s wrote to stdout on refusal: %q", label, out)
		}
		for _, want := range []string{
			"direct execution without the dashboard daemon is no longer supported",
			"bin/ws-mcp-launcher.py",
		} {
			if !strings.Contains(errOut, want) {
				t.Fatalf("%s stderr %q missing %q", label, errOut, want)
			}
		}
	}

	// 1. Direct ws-mcp call and serve --stdio WITHOUT a running daemon MUST fail cleanly.
	dummyQArgs, _ := json.Marshal(map[string]any{"session_key": "amber-tide-fox"})
	assertDirectRefused("direct call without daemon", env, []string{"call", "tracker.query", string(dummyQArgs)}, "")

	offEnv := setEnvKey(env, "WS_MCP_CONFIG_MANIFESTS", writeProxyTestManifest(t, false))
	stdioIn := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{}}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"tracker.query\",\"arguments\":{\"session_key\":\"amber-tide-fox\"}}}\n"
	assertDirectRefused("direct serve --stdio without daemon", offEnv, []string{"serve", "--stdio", "--root", repo}, stdioIn)

	// 2. Start new daemon -> direct raw calls STILL refuse, while hosted MCP & CLI
	// calls succeed through the real /mcp proxy!
	d1 := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion)
	assertDirectRefused("direct call with daemon running", env, []string{"call", "tracker.query", string(dummyQArgs)}, "")
	assertDirectRefused("direct serve --stdio with daemon running", env, []string{"serve", "--stdio", "--root", repo}, stdioIn)

	mcpConn := connectHosted(t, d1.ep, cutoverProxyHello(env, repo, d1.ep.Version, wsdashboard.ProxyModeMCP, "serve", "--stdio"))
	topLeadKey := mcpConn.login(repo)
	leadID := wsmailbox.ReplyID(topLeadKey)
	regResp := mcpConn.tool("tracker.update", map[string]any{
		"session_key": topLeadKey,
		"commands":    `<tk:register store="me" member="ada" given="Ada"/>`,
	})
	if res, _ := regResp["result"].(map[string]any); res["isError"] == true {
		t.Fatalf("hosted MCP tracker.update failed: %s", toolText(t, regResp))
	}
	qResp := mcpConn.tool("tracker.query", map[string]any{"session_key": topLeadKey})
	if res, _ := qResp["result"].(map[string]any); res["isError"] == true || !strings.Contains(toolText(t, qResp), "me") {
		t.Fatalf("hosted MCP tracker.query failed: %v", qResp)
	}
	_ = mcpConn.conn.Close()

	qArgs, _ := json.Marshal(map[string]any{"session_key": topLeadKey})
	cliOut, cliErr, cliCode := runHostedCLICall(t, d1.ep, env, repo, "call", "tracker.query", string(qArgs))
	if cliCode != 0 || !strings.Contains(cliOut, "me") {
		t.Fatalf("hosted CLI call tracker.query failed: code=%d stdout=%q stderr=%q", cliCode, cliOut, cliErr)
	}

	// 4. Prestarted successor (including Support) blocks on dashboard.lock until
	// predecessor mutates Support state, drains SQLite users, and closes metadata.sqlite
	// before unlock (2122).
	cookie1 := daemonCookie(t, d1.ep)
	if code, body := daemonJSON(t, d1.ep, cookie1, http.MethodPost, "/support/stores/me/select", map[string]any{
		"harness": wsagent.BackendClaude, "model": "haiku", "effort": "low",
	}); code != http.StatusOK {
		t.Fatalf("predecessor support select failed: %d %s", code, body)
	}
	succCmd := exec.Command(newBin, "dashboard", "--port", "0", "--lock-wait", "10s")
	succCmd.Env = env
	var succOut bytes.Buffer
	succCmd.Stdout = &succOut
	succCmd.Stderr = &succOut
	if err := succCmd.Start(); err != nil {
		t.Fatalf("start prestarted successor: %v", err)
	}
	t.Cleanup(func() {
		if succCmd.ProcessState == nil && succCmd.Process != nil {
			_ = succCmd.Process.Kill()
			_, _ = succCmd.Process.Wait()
		}
	})
	// Give successor time to block on dashboard.lock, then update Support once more
	// right before shutting down predecessor so successor MUST observe the final write!
	// testwait:allow-negative external successor process emits no signal before flock blocks on dashboard.lock
	time.Sleep(150 * time.Millisecond)
	if code, body := daemonJSON(t, d1.ep, cookie1, http.MethodPost, "/support/stores/me/select", map[string]any{
		"harness": wsagent.BackendClaude, "model": "opus", "effort": "high",
	}); code != http.StatusOK {
		t.Fatalf("predecessor final support select failed: %d %s", code, body)
	}
	d1.stop(t)
	// Successor must now acquire the lock cleanly without SQLITE_BUSY and see model="opus"!
	var succEP wsdashboard.Endpoint
	wstestutil.Wait(t, "prestarted successor endpoint", func() (bool, string) {
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			return false, err.Error()
		}
		if ep.PID != succCmd.Process.Pid {
			return false, fmt.Sprintf("endpoint pid=%d want %d", ep.PID, succCmd.Process.Pid)
		}
		if _, err := wsdashboard.Health(context.Background(), dashboardTestClient, ep); err != nil {
			return false, err.Error()
		}
		succEP = ep
		return true, ""
	})
	succCookie := daemonCookie(t, succEP)
	code, body := daemonJSON(t, succEP, succCookie, http.MethodGet, "/support/stores/me", nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"opus"`) {
		t.Fatalf("prestarted successor Support state = (%d, %s), want opus", code, body)
	}
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, succEP, wsdashboard.ShutdownMetadata{CallerVersion: "0.0.0", Intent: wsdashboard.ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
	if err := waitExit(t, succCmd, 0); err != nil {
		t.Fatal(err)
	}

	// 5. Schema protection (newer schema_version refuses start) + documented offline
	// SQLite recovery path (1985): stop daemon -> inspect/repair metadata.sqlite -> restart.
	dbPath := filepath.Join(dir, wsmeta.DBName)
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`UPDATE meta SET value = '999' WHERE key = 'schema_version'`); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	_ = rawDB.Close()

	refused := exec.Command(newBin, "dashboard", "--port", "0", "--lock-wait", "2s")
	refused.Env = env
	refusedOut, refusedErr := refused.CombinedOutput()
	if refusedErr == nil {
		t.Fatalf("daemon started against newer schema_version=999:\n%s", refusedOut)
	}
	if !strings.Contains(string(refusedOut), "newer schema") {
		t.Fatalf("expected newer schema refusal, got:\n%s", refusedOut)
	}

	// Offline recovery: run PRAGMA integrity_check, repair schema_version & insert a repaired label.
	rawDB, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var integrity string
	if err := rawDB.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		rawDB.Close()
		t.Fatalf("PRAGMA integrity_check = (%q, %v), want ok", integrity, err)
	}
	if _, err := rawDB.Exec(`UPDATE meta SET value = '1' WHERE key = 'schema_version'`); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`INSERT INTO labels(reply_id, label, body_json) VALUES(?, ?, ?) ON CONFLICT(reply_id) DO UPDATE SET label = excluded.label, body_json = excluded.body_json`, leadID, "Recovered Offline", `{"label":"Recovered Offline"}`); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	_ = rawDB.Close()

	dRecovered := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion)
	dRecovered.stop(t)
	checkStore, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer checkStore.Close()
	snap, err := checkStore.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Labels[leadID] != "Recovered Offline" {
		t.Fatalf("offline recovery label = %q, want Recovered Offline", snap.Labels[leadID])
	}
}

// TestMetaCutoverMixedVersionPruneReproduction reproduces the documented (2125)
// same-root downgrade residual: when a session that was closed and expired in
// legacy agent.json is revived in SQLite after cutover, a pinned pre-cutover
// binary's PruneRegistrations still reads the stale expired agent.json on disk
// and deletes the session directory.
func TestMetaCutoverMixedVersionPruneReproduction(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	oldBin, newBin := cutoverTestBins(t)
	env, dir := envWithManifest(t, true)
	repo := initCutoverGitRepo(t, filepath.Join(t.TempDir(), "repo"))
	revivedKey := mintKeyWithEnv(t, env, repo, true)
	pruneKey := mintKeyWithEnv(t, env, repo, true)
	revivedID := wsmailbox.ReplyID(revivedKey)
	oldStamp := time.Now().Add(-wsdashboard.RegistryRetention - 48*time.Hour).UTC().Format(time.RFC3339)

	// Seed a closed, retention-expired hosted session before cutover.
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: revivedID, Project: repo, Harness: wsagent.BackendClaude,
		Hosted: true, RegisteredAt: oldStamp, HeartbeatAt: oldStamp, EndedAt: oldStamp,
	}); err != nil {
		t.Fatal(err)
	}
	writeLegacyAgentRecord(t, dir, wsagent.Record{
		ReplyID: revivedID, Profile: wsagent.LeadProfileClaude, Backend: wsagent.BackendClaude,
		Root: repo, WSKey: revivedKey, Lead: true, CreatedAt: oldStamp, ClosedAt: oldStamp,
	})

	// Cut over to SQLite, then revive the session in SQLite (POST /agents/<id>/reopen)
	// while legacy on-disk agent.json remains untouched with stale expired closed_at.
	d := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion)
	cookie := daemonCookie(t, d.ep)
	if code, body := daemonJSON(t, d.ep, cookie, http.MethodPost, "/agents/"+revivedID+"/reopen", map[string]any{}); code != http.StatusOK {
		t.Fatalf("reopen in SQLite failed: %d %s", code, body)
	}
	waitAgentState(t, d.ep, cookie, revivedID, 5*time.Second, func(s wsagent.State) bool {
		return s.Status != wsagent.StatusClosed && s.ClosedAt == ""
	})
	d.stop(t)

	// Confirm legacy on-disk agent.json still carries the stale expired closed_at.
	if raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir, revivedID), wsdashboard.AgentRecordFileName)); err != nil || !strings.Contains(string(raw), oldStamp) {
		t.Fatalf("expected stale closed_at on disk, got %q (%v)", raw, err)
	}

	// Re-age registration.json (reopen refreshed it on disk) to simulate a
	// revived session whose on-disk registration also fell past retention while
	// SQLite keeps it open, OR verify the exact condition under which old prune
	// deletes it. Wait: old PruneRegistrations checks BOTH LastSeen(reg) and
	// agentRecordEnd(agent.json). Both expired -> old binary prunes it even
	// though SQLite has the session open (closed_at == "").
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: revivedID, Project: repo, Harness: wsagent.BackendClaude,
		Hosted: true, RegisteredAt: oldStamp, HeartbeatAt: oldStamp, EndedAt: oldStamp,
	}); err != nil {
		t.Fatal(err)
	}
	// Run pinned oldBin -> its PruneRegistrations reads stale agent.json and deletes the directory!
	triggerOldPrune(t, oldBin, env, repo, pruneKey)
	if _, err := os.Stat(wsdashboard.SessionDir(dir, revivedID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected mixed-version old prune to delete %s based on stale agent.json, stat err=%v", revivedID, err)
	}
}

// TestMetaCutoverHardKillRejoinHeldLeadAndWorker verifies (2122) hard-kill/rejoin
// and graceful replacement for BOTH a held lead and a held worker: holder cursor
// deltas persist in SQLite without creating or rewriting legacy agent.json, and
// a successor daemon after SIGKILL cleanly rejoins both live holders and finishes
// an in-flight turn plus queued follow-up input.
func TestMetaCutoverHardKillRejoinHeldLeadAndWorker(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	_, newBin := cutoverTestBins(t)
	env, dir := envWithManifest(t, true)
	env = writeFakeClaudeOnPath(t, env)
	repo := initCutoverGitRepo(t, filepath.Join(t.TempDir(), "repo"))
	writeConfigJSON(t, env, map[string]any{
		"schema_version": 1,
		"structured_overrides": map[string]any{
			wsagent.ProfilePrefix + "held-worker": map[string]any{
				"backend":  wsagent.BackendClaude,
				"ws_tools": []string{"playbook.read"},
			},
		},
	})
	daemonPort := strconv.Itoa(freeLoopbackPort(t))

	d1 := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion, "--port", daemonPort)
	cookie1 := daemonCookie(t, d1.ep)

	// 1. Create a held lead and complete one turn.
	stCode, body := daemonJSON(t, d1.ep, cookie1, http.MethodPost, "/agents/leads/permission", map[string]any{
		"root":             repo,
		"harness":          wsagent.BackendClaude,
		"permission_level": "workdir-write",
	})
	if stCode != http.StatusCreated {
		t.Fatalf("create lead: %d %s", stCode, body)
	}
	var leadSt wsagent.State
	if err := json.Unmarshal(body, &leadSt); err != nil {
		t.Fatal(err)
	}
	leadID := leadSt.ID
	if code, resp := daemonJSON(t, d1.ep, cookie1, http.MethodPost, "/agents/"+leadID+"/send", map[string]any{"text": "lead turn 1"}); code != http.StatusOK {
		t.Fatalf("lead send 1: %d %s", code, resp)
	}
	waitHeldTurnDone(t, d1.ep, cookie1, dir, leadID, 15*time.Second)

	// 2. Create a held worker and start a gated mid-turn plus a queued follow-up input.
	gateFile := filepath.Join(t.TempDir(), "worker-release-gate")
	t.Cleanup(func() { _ = os.WriteFile(gateFile, []byte("go\n"), 0o600) })
	stCode, body = daemonJSON(t, d1.ep, cookie1, http.MethodPost, "/agents", map[string]any{
		"profile": "held-worker",
		"root":    repo,
	})
	if stCode != http.StatusCreated {
		t.Fatalf("create worker: %d %s", stCode, body)
	}
	var workerSt wsagent.State
	if err := json.Unmarshal(body, &workerSt); err != nil {
		t.Fatal(err)
	}
	workerID := workerSt.ID
	if code, resp := daemonJSON(t, d1.ep, cookie1, http.MethodPost, "/agents/"+workerID+"/send", map[string]any{"text": "WAIT_UNTIL_FILE:" + gateFile}); code != http.StatusOK {
		t.Fatalf("worker send 1: %d %s", code, resp)
	}
	waitAgentState(t, d1.ep, cookie1, workerID, 15*time.Second, func(s wsagent.State) bool {
		return s.Process && s.Status == wsagent.StatusRunning
	})
	// Queue a second input while the first turn is still running.
	if code, resp := daemonJSON(t, d1.ep, cookie1, http.MethodPost, "/agents/"+workerID+"/send", map[string]any{"text": "follow-up after hard kill"}); code != http.StatusOK {
		t.Fatalf("worker queued send: %d %s", code, resp)
	}

	// Verify NO legacy agent.json was written for either post-cutover session.
	for _, id := range []string{leadID, workerID} {
		if _, err := os.Stat(filepath.Join(wsdashboard.SessionDir(dir, id), wsdashboard.AgentRecordFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("post-cutover session %s unexpectedly created legacy agent.json: %v", id, err)
		}
	}

	// 3. Hard-kill d1 (SIGKILL — no graceful shutdown/drain) so the live holders
	// keep running across an abrupt daemon crash!
	if err := d1.cmd.Process.Kill(); err != nil {
		t.Fatalf("hard-kill d1: %v", err)
	}
	_, _ = d1.cmd.Process.Wait()

	// 4. Start successor d2 on the same port: must recover SQLite WAL, rejoin BOTH
	// held lead and held worker, finish the gated turn + queued follow-up, and
	// still never write legacy agent.json.
	d2 := startCutoverDaemon(t, newBin, env, dir, postCutoverVersion, "--port", daemonPort)
	cookie2 := daemonCookie(t, d2.ep)
	waitAgentState(t, d2.ep, cookie2, leadID, 15*time.Second, func(s wsagent.State) bool {
		return s.Process
	})
	waitAgentState(t, d2.ep, cookie2, workerID, 15*time.Second, func(s wsagent.State) bool {
		return s.Process && s.Status == wsagent.StatusRunning
	})
	// Release the worker's turn gate; both turn 1 and queued follow-up must complete!
	if err := os.WriteFile(gateFile, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitAgentState(t, d2.ep, cookie2, workerID, 15*time.Second, func(s wsagent.State) bool {
		return s.Process && s.Status == wsagent.StatusIdle && s.Held == 0
	})
	// Send another turn to the rejoined lead to confirm interactive continuity.
	if code, resp := daemonJSON(t, d2.ep, cookie2, http.MethodPost, "/agents/"+leadID+"/send", map[string]any{"text": "lead turn 2 after kill"}); code != http.StatusOK {
		t.Fatalf("lead send 2 after hard kill: %d %s", code, resp)
	}
	waitHeldTurnDone(t, d2.ep, cookie2, dir, leadID, 15*time.Second)

	// Graceful stop of d2 -> verify SQLite recorded holder cursor progress and
	// zero legacy agent.json files were written.
	d2.stop(t)
	for _, id := range []string{leadID, workerID} {
		if _, err := os.Stat(filepath.Join(wsdashboard.SessionDir(dir, id), wsdashboard.AgentRecordFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("after hard-kill/rejoin session %s created legacy agent.json: %v", id, err)
		}
	}
	verifyStore, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer verifyStore.Close()
	snap, err := verifyStore.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{leadID, workerID} {
		rec, ok := snap.Records[id]
		if !ok {
			t.Fatalf("SQLite missing record for %s after hard-kill/rejoin", id)
		}
		maxCur := uint64(0)
		for _, seq := range rec.HolderCursors {
			if seq > maxCur {
				maxCur = seq
			}
		}
		if maxCur == 0 {
			t.Fatalf("session %s holder cursor did not advance in SQLite: %+v", id, rec.HolderCursors)
		}
	}
}

var _ = wstrackerhook.WitnessFileName

var _ = wsstate.EnvCacheHome
