// claude_carrier.go selects how a Claude launch carries its ws MCP session
// bearer: a private --mcp-config file on a CLI new enough to take one, else
// the child environment.
package wsagent

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
)

// claudeFileCarrierMinimum is the oldest claude given the file carrier.
const claudeFileCarrierMinimum = "2.1.358"

// directClaudeVersions caches probes of starts that no runner supplies with a
// cache.
var directClaudeVersions shardVersionCache

func claudeVersionCacheFor(spec StartSpec) *shardVersionCache {
	if spec.Holder != nil && spec.Holder.shardVersions != nil {
		return spec.Holder.shardVersions
	}
	if spec.shardVersions != nil {
		return spec.shardVersions
	}
	return &directClaudeVersions
}

func claudeVersionLogFor(spec StartSpec) io.Writer {
	if spec.Holder != nil && spec.Holder.shardLog != nil {
		return spec.Holder.shardLog
	}
	return spec.shardLog
}

// claudeNeedsHTTPMCP reports a launch that carries an HTTP session bearer.
func claudeNeedsHTTPMCP(spec StartSpec) bool {
	return !spec.Ephemeral && !spec.WebResearchOnly && spec.MCPSession != nil && (spec.Lead != nil || spec.WSMCP != nil)
}

// claudeFileCarrierVersionOK reads `claude --version` output: one version
// token, optionally suffixed " (Claude Code)", at least
// claudeFileCarrierMinimum.
func claudeFileCarrierVersionOK(out string) bool {
	trimmed := strings.TrimSpace(out)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return false
	}
	ver := strings.TrimSpace(strings.TrimSuffix(trimmed, " (Claude Code)"))
	if ver == "" || strings.ContainsAny(ver, " \t") {
		return false
	}
	return wsdashboard.CompareVersions(ver, claudeFileCarrierMinimum) >= 0
}

// claudeProbeEnv is env without ws session variables and the parent's
// directory, so no session token or URL reaches a version probe.
func claudeProbeEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "WS_MCP_") || strings.HasPrefix(name, "WS_HOSTED_") || strings.HasPrefix(name, "WS_MAILBOX") ||
			name == "PWD" || name == "OLDPWD" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// stripMCPSessionEnv omits the session credentials from env altogether.
func stripMCPSessionEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, EnvMCPSessionToken) || strings.EqualFold(name, EnvMCPSessionURL) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// logClaudeFileCarrierFallback names why the env carrier is used. It never
// carries a token or probe output.
func logClaudeFileCarrierFallback(log io.Writer, argv []string, reason string) {
	if log != nil {
		fmt.Fprintf(log, "claude private --mcp-config carrier: %q needs claude >= %s (%s), falling back to env bearer\n", argv, claudeFileCarrierMinimum, reason)
	}
}

// claudeSupportsMCPConfigFile probes the selected claude's version. An error
// is ctx's; every other doubt answers false.
func claudeSupportsMCPConfigFile(ctx context.Context, spec StartSpec, command string, pre []string, resolvedBinary wsexec.ResolveResult, baseEnv []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	argv := append([]string{command}, pre...)
	log := claudeVersionLogFor(spec)
	if !filepath.IsAbs(command) || len(pre) > 1 || (len(pre) == 1 && !filepath.IsAbs(pre[0])) {
		logClaudeFileCarrierFallback(log, argv, "command path is not absolute")
		return false, nil
	}
	dir := cliProbeWorkDir(spec.workDir())
	if !filepath.IsAbs(dir) {
		logClaudeFileCarrierFallback(log, argv, "unresolved neutral working directory")
		return false, nil
	}
	probeEnv := claudeProbeEnv(harnessBinaryEnvironmentFor(baseEnv, resolvedBinary, spec.binaryResolver))
	identity, valid := cliBinaryIdentity(argv, resolvedBinary.Path)
	return claudeVersionCacheFor(spec).supportsVersion(ctx, "claude:"+identity, argv, probeEnv, dir, valid, claudeFileCarrierVersionOK,
		func(reason string) { logClaudeFileCarrierFallback(log, argv, reason) })
}
