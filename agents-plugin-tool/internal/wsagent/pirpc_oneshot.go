package wsagent

import "strings"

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
// lookup. One-shot dispatches through the builtin registration, which has no
// account-slot resolver, so it always runs on the host's default home.
func pirpcOneShotEnv(env []string) []string {
	out := pirpcEnv(StartSpec{Env: env})
	for _, kv := range out {
		if val, ok := strings.CutPrefix(kv, pirpcOneShotEnvHome+"="); ok && strings.TrimSpace(val) != "" {
			return out
		}
	}
	if home := normalizePiRPCHomeKey(""); home != "" {
		out = append(out, pirpcOneShotEnvHome+"="+home)
	}
	return out
}
