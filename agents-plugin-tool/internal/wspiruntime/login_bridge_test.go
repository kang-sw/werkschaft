package wspiruntime

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoginBridgePathContentHashedAndIdempotent(t *testing.T) {
	m := NewManager(Options{CacheRoot: t.TempDir()})
	p1, err := m.LoginBridgePath()
	if err != nil {
		t.Fatalf("LoginBridgePath 1: %v", err)
	}
	p2, err := m.LoginBridgePath()
	if err != nil || p1 != p2 {
		t.Fatalf("LoginBridgePath not idempotent: %q vs %q (%v)", p1, p2, err)
	}
	base := filepath.Base(p1)
	if !strings.HasPrefix(base, "login-bridge-") || !strings.HasSuffix(base, ".mjs") ||
		len(base) != len("login-bridge-")+16+len(".mjs") {
		t.Fatalf("unexpected content-hashed filename: %q", base)
	}
	raw, err := os.ReadFile(p1)
	if err != nil || !bytes.Equal(raw, LoginBridgeSource()) {
		t.Fatalf("extracted bridge differs from embedded source (%v)", err)
	}
	// A truncated file is rewritten by a fresh manager.
	if err := os.WriteFile(p1, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(Options{CacheRoot: filepath.Dir(filepath.Dir(filepath.Dir(p1)))})
	if _, err := m2.LoginBridgePath(); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(p1); !bytes.Equal(raw, LoginBridgeSource()) {
		t.Fatal("stale bridge file was not rewritten")
	}
	// Independent of the MCP bridge source.
	if bytes.Equal(LoginBridgeSource(), BridgeSource()) {
		t.Fatal("login bridge must be a separate extension")
	}
}

func TestLoginBridgeSourceContract(t *testing.T) {
	src := string(LoginBridgeSource())
	if n := len(src); n < 1500 || n > 8<<10 {
		t.Fatalf("login bridge size %d outside 1.5-8 KiB", n)
	}
	for _, needle := range []string{
		"WSLOGIN ", "setTimeout", "session_start", "prompt_cancel", "listCredentials",
		"type: \"done\"", "type: \"hello\"", "WS_PI_LOGIN_ACTION", "WS_PI_LOGIN_PROVIDER",
		"WS_PI_LOGIN_METHOD", "AbortController", "signal.aborted", "ctx.ui.input", "ctx.ui.notify",
	} {
		if !strings.Contains(src, needle) {
			t.Errorf("login bridge missing %q", needle)
		}
	}
	// Pi persists credentials itself; the bridge must never write auth.json.
	for _, banned := range []string{"writeFile", "appendFile", "node:fs", "createWriteStream"} {
		if strings.Contains(src, banned) {
			t.Errorf("login bridge must not contain %q", banned)
		}
	}
	// session_start must return synchronously: no async handler.
	i := strings.Index(src, `pi.on("session_start"`)
	if i < 0 {
		t.Fatal("no session_start handler")
	}
	if handler := src[i : i+160]; strings.Contains(handler, "async") || strings.Contains(handler, "await") {
		t.Fatalf("session_start handler must not be async/await: %q", handler)
	}
}

// bridgeHarness drives the bridge under node with a fake Pi runtime. The
// bridge path is imported as a file: URL; a bare Windows path (C:\...) is read
// by the ESM loader as a URL with scheme "c:" and rejected.
const bridgeHarness = `
import { pathToFileURL } from "node:url";
const [, , bridge, scenario] = process.argv;
const mod = await import(pathToFileURL(bridge).href);
const frames = [];
let handler;
mod.default({ on: (n, h) => { if (n === "session_start") handler = h; } });
const realExit = process.exit.bind(process);
process.exit = (c) => { console.log(JSON.stringify({ exit: c, frames })); realExit(c); };
const inputs = [];
const ctx = {
  ui: {
    notify: (m) => frames.push(m),
    input: (title, ph, opts) => new Promise((res) => {
      inputs.push(title);
      frames.push("INPUT " + title);
      if (opts && opts.signal) opts.signal.addEventListener("abort", () => res(undefined), { once: true });
      if (scenario === "cancel") setTimeout(() => res(undefined), 30);
      else if (scenario === "apikey") setTimeout(() => res("sk-very-secret"), 30);
      else if (scenario === "empty") setTimeout(() => res(""), 30);
    }),
  },
  modelRegistry: { runtime: {
    getProviders: () => [{ id: "openai" }, { id: "anthropic" }],
    listCredentials: () => [{ providerId: "openai", type: "api_key", key: "sk-leak-check" }],
    logout: async () => {},
    login: async (id, method, inter) => {
      inter.notify({ type: "progress", message: "starting" });
      if (scenario === "race") {
        const ac = new AbortController();
        const p = inter.prompt({ type: "manual_code", message: "paste", signal: ac.signal });
        const pend = p.catch((e) => "rejected:" + e.message);
        setTimeout(() => ac.abort(), 40);
        const r = await pend;
        inter.notify({ type: "progress", message: "Exchanging " + r });
        return { type: "oauth" };
      }
      await inter.prompt({ type: "secret", message: "Enter key" });
      return { type: "api_key" };
    },
  } },
};
handler({}, ctx);
`

func runBridgeHarness(t *testing.T, scenario string, env ...string) (exit int, frames []string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	harness := filepath.Join(dir, "harness.mjs")
	if err := os.WriteFile(harness, []byte(bridgeHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Options{CacheRoot: t.TempDir()})
	bridge, err := m.LoginBridgePath()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, harness, bridge, scenario)
	cmd.Env = append(os.Environ(), env...)
	stdin, err := cmd.StdinPipe() // held open: stdin EOF is a cancel
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	var line string
	go func() {
		defer close(waited)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 1<<16), 1<<20)
		for sc.Scan() {
			line = sc.Text()
		}
		_ = cmd.Wait()
	}()
	select {
	case <-waited:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("bridge harness timed out")
	}
	var res struct {
		Exit   int      `json:"exit"`
		Frames []string `json:"frames"`
	}
	if err := json.Unmarshal([]byte(line), &res); err != nil {
		t.Fatalf("harness output %q: %v; stderr: %s", line, err, stderr.String())
	}
	return res.Exit, res.Frames
}

func frameTypes(t *testing.T, frames []string) []string {
	t.Helper()
	var out []string
	for _, f := range frames {
		f = strings.TrimPrefix(f, "INPUT ")
		if !strings.HasPrefix(f, "WSLOGIN ") {
			continue
		}
		var m struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(f, "WSLOGIN ")), &m); err != nil {
			t.Fatalf("bad frame %q: %v", f, err)
		}
		out = append(out, m.Type)
	}
	return out
}

func TestLoginBridgeAPIKeyFlow(t *testing.T) {
	exit, frames := runBridgeHarness(t, "apikey",
		"WS_PI_LOGIN_ACTION=login", "WS_PI_LOGIN_PROVIDER=openai", "WS_PI_LOGIN_METHOD=api_key")
	if exit != 0 {
		t.Fatalf("exit = %d, frames %v", exit, frames)
	}
	got := strings.Join(frameTypes(t, frames), ",")
	if got != "hello,event,prompt,done" {
		t.Fatalf("frame order = %s", got)
	}
	all := strings.Join(frames, "\n")
	if strings.Contains(all, "sk-very-secret") {
		t.Fatal("prompt answer leaked into a frame")
	}
	if strings.Contains(all, "sk-leak-check") {
		t.Fatal("credential secret leaked into the done frame")
	}
	last := frames[len(frames)-1]
	if !strings.Contains(last, `"providers":[{"providerId":"openai","type":"api_key"}]`) {
		t.Fatalf("done frame = %s", last)
	}
	if !strings.Contains(all, `"kind":"secret"`) || !strings.Contains(all, `"prompt_id":"p1"`) {
		t.Fatalf("prompt frame missing kind/id: %s", all)
	}
}

func TestLoginBridgeEmptyAnswerIsNotCancel(t *testing.T) {
	exit, frames := runBridgeHarness(t, "empty",
		"WS_PI_LOGIN_ACTION=login", "WS_PI_LOGIN_PROVIDER=openai", "WS_PI_LOGIN_METHOD=api_key")
	if exit != 0 || !strings.HasSuffix(strings.Join(frameTypes(t, frames), ","), "done") {
		t.Fatalf("empty answer must continue the login: exit %d frames %v", exit, frames)
	}
}

func TestLoginBridgeManualCodePromptCancelRace(t *testing.T) {
	exit, frames := runBridgeHarness(t, "race",
		"WS_PI_LOGIN_ACTION=login", "WS_PI_LOGIN_PROVIDER=openai", "WS_PI_LOGIN_METHOD=oauth")
	if exit != 0 {
		t.Fatalf("exit = %d frames %v", exit, frames)
	}
	got := strings.Join(frameTypes(t, frames), ",")
	if got != "hello,event,prompt,prompt_cancel,event,done" {
		t.Fatalf("frame order = %s", got)
	}
	if !strings.Contains(strings.Join(frames, "\n"), "Exchanging rejected:") {
		t.Fatalf("the aborted prompt must reject so Pi continues: %v", frames)
	}
}

func TestLoginBridgeCancelClassifiedBySignal(t *testing.T) {
	exit, frames := runBridgeHarness(t, "cancel",
		"WS_PI_LOGIN_ACTION=login", "WS_PI_LOGIN_PROVIDER=openai", "WS_PI_LOGIN_METHOD=api_key")
	if exit != 1 {
		t.Fatalf("exit = %d, want 1; frames %v", exit, frames)
	}
	last := frames[len(frames)-1]
	if !strings.Contains(last, `"type":"error"`) || !strings.Contains(last, `"code":"cancelled"`) {
		t.Fatalf("last frame = %s", last)
	}
	if strings.Contains(strings.Join(frameTypes(t, frames), ","), "done") {
		t.Fatal("a cancelled login must not emit done")
	}
}

func TestLoginBridgeRejectsBadRequests(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		code string
	}{
		{"bad action", []string{"WS_PI_LOGIN_ACTION=wipe", "WS_PI_LOGIN_PROVIDER=openai"}, "bad_action"},
		{"no provider", []string{"WS_PI_LOGIN_ACTION=login", "WS_PI_LOGIN_METHOD=oauth"}, "bad_provider"},
		{"bad method", []string{"WS_PI_LOGIN_ACTION=login", "WS_PI_LOGIN_PROVIDER=openai", "WS_PI_LOGIN_METHOD=magic"}, "bad_method"},
		{"unknown provider", []string{"WS_PI_LOGIN_ACTION=login", "WS_PI_LOGIN_PROVIDER=nope", "WS_PI_LOGIN_METHOD=oauth"}, "unknown_provider"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exit, frames := runBridgeHarness(t, "none", tc.env...)
			last := frames[len(frames)-1]
			if exit != 1 || !strings.Contains(last, `"code":"`+tc.code+`"`) {
				t.Fatalf("exit %d last %s", exit, last)
			}
		})
	}
}

func TestLoginBridgeLogoutAction(t *testing.T) {
	exit, frames := runBridgeHarness(t, "none", "WS_PI_LOGIN_ACTION=logout", "WS_PI_LOGIN_PROVIDER=openai")
	if exit != 0 || strings.Join(frameTypes(t, frames), ",") != "hello,done" {
		t.Fatalf("logout: exit %d frames %v", exit, frames)
	}
}
