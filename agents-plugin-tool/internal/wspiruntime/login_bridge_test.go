//go:build browser

package wspiruntime

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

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

const ctx = {
  ui: {
    notify: (m) => frames.push(m),
    input: (title, ph, opts) => new Promise((res) => {
      frames.push("INPUT " + title);
      if (opts && opts.signal) opts.signal.addEventListener("abort", () => res(undefined), { once: true });
      if (scenario === "cancel") res(undefined);
      else if (scenario === "apikey") res("sk-very-secret");
      else if (scenario === "empty") res("");
    }),
  },
  modelRegistry: { runtime: {
    getProviders: () => [{ id: "openai" }, { id: "anthropic" }],
    listCredentials: async () => [{ providerId: "openai", type: "api_key", key: "sk-leak-check" }],
    logout: async () => {},
    login: async (id, method, inter, options) => {
      const device = options.getDeviceId();
      if (device !== options.getDeviceId() || !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(device)) {
        throw Error("invalid OpenAI device id");
      }
      inter.notify({ type: "progress", message: "starting" });
      if (scenario === "race") {
        const ac = new AbortController();
        const p = inter.prompt({ type: "manual_code", message: "paste", signal: ac.signal });
        const pend = p.catch((e) => "rejected:" + e.message);
        ac.abort();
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
	bridge, err := filepath.Abs("pi_login_bridge.mjs")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, harness, bridge, scenario)
	cmd.Dir = dir
	cmd.Env = append([]string{"HOME=" + dir, "USERPROFILE=" + dir, "PI_CODING_AGENT_DIR=" + dir}, env...)
	stdin, err := cmd.StdinPipe() // held open: stdin EOF is a cancel
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	line, err := cmd.Output()
	if ctx.Err() != nil || (err != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1)) {
		t.Fatalf("bridge harness: %v, context: %v, stderr: %s", err, ctx.Err(), stderr.String())
	}
	var res struct {
		Exit   int      `json:"exit"`
		Frames []string `json:"frames"`
	}
	if err := json.Unmarshal(line, &res); err != nil {
		t.Fatalf("harness output %q: %v; stderr: %s", line, err, stderr.String())
	}
	if len(res.Frames) == 0 || res.Exit != cmd.ProcessState.ExitCode() {
		t.Fatalf("invalid harness result for exit %d: %s", cmd.ProcessState.ExitCode(), line)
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
