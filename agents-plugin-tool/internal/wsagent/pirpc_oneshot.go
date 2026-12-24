package wsagent

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// pirpcOneShotEnvHome is the env var Pi reads its agent directory from.
const pirpcOneShotEnvHome = "PI_CODING_AGENT_DIR"

// pirpcThinkingAlias maps effort spellings other harnesses use to Pi's
// thinking levels (off, minimal, low, medium, high, xhigh, max); every Pi
// level passes through unchanged.
var pirpcThinkingAlias = map[string]string{"none": "off"}

// pirpcOneShotArgs is the isolated one-shot command line: Pi print mode with
// the prompt on stdin and the reply text on stdout, in-memory session only,
// no extensions (and with them the built-in MCP bridge), tools, skills, prompt
// templates, themes, project-local files, or AGENTS.md/CLAUDE.md context.
//
// `-p` is followed by a flag on purpose: print mode takes the next argument
// that does not start with "-" as the message, and the prompt is on stdin.
// `--no-mcp` is redundant with `-ne` (the MCP client is a built-in extension)
// and kept so MCP stays off even if `-ne` ever stopped covering it.
//
// A model of the form `<provider>/<model>` is split on the first "/" like
// SetModel does, so nested ids (openrouter/anthropic/claude-3.7-sonnet) reach
// Pi losslessly as `--provider openrouter --model anthropic/claude-3.7-sonnet`.
// The caller's system prompt has no slot in OneShotSupport.Args, so Pi's
// default prompt applies.
func pirpcOneShotArgs(model, effort string) []string {
	args := []string{
		"-p", "--no-session",
		"-ne", "--no-mcp", "-nt",
		"-ns", "-np", "--no-themes", "-na", "-nc",
	}
	if model = strings.TrimSpace(model); model != "" {
		if provider, modelID, ok := parsePiRPCModelSpec(model); ok {
			args = append(args, "--provider", provider, "--model", modelID)
		} else {
			args = append(args, "--model", model)
		}
	}
	if effort = strings.TrimSpace(effort); effort != "" {
		level := strings.ToLower(effort)
		if alias, ok := pirpcThinkingAlias[level]; ok {
			level = alias
		}
		args = append(args, "--thinking", level)
	}
	return args
}

// pirpcOneShotEnv is the child's environment: the daemon's without parent
// harness identities, ws variables (wsharnessenv.Drop, so WS_MCP_SESSION_TOKEN
// and the like never leak), or telemetry/version checks (pirpcEnv). The host's
// PI_CODING_AGENT_DIR is kept, and when it is unset the resolved default home
// is bound explicitly so the call never depends on a stray working-directory
// lookup. A backend bound to an account slot (PiRPCBackend.ResolveHome, reached
// through Runner.RunOneShot) then overrides that home with the active slot's in
// bindOneShotEnv; the package-level RunOneShot has no slot and keeps the host's.
func pirpcOneShotEnv(env []string) []string {
	return pirpcEnv(StartSpec{Env: env})
}

// --print retains native Pi slot/env auth only: no --mux or private stdin
// open frame, and no shared key in --api-key or cmd.Env.
func (b PiRPCBackend) oneShotCommand(ctx context.Context, args, env []string) (*exec.Cmd, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	home, err := pirpcAbsoluteHome(pirpcHomeFromEnv(env))
	if err != nil {
		return nil, err
	}
	st, err := b.resolveRuntime()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, st.BinaryPath, append(pirpcHostArgs(st, "--print"), args...)...)
	cmd.Env = st.Env(harnessEnv(env, nil, nil, map[string]string{pirpcOneShotEnvHome: home}))
	return cmd, nil
}

var _ oneShotEnvBinder = PiRPCBackend{}

// bindOneShotEnv points the one-shot child at the active account slot's Pi
// home, where the slot's credentials (a managed login included) live. A backend
// with no slot resolver, or a slot that resolves to no home, leaves env as the
// host's. The replacement matches the variable's name the way the platform's
// environment does (case-insensitively on Windows).
func (b PiRPCBackend) bindOneShotEnv(env []string) []string {
	if b.ResolveHome == nil {
		return env
	}
	home := strings.TrimSpace(b.ResolveHome())
	if home == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name == pirpcOneShotEnvHome || runtime.GOOS == "windows" && strings.EqualFold(name, pirpcOneShotEnvHome) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, pirpcOneShotEnvHome+"="+filepath.Clean(home))
}
