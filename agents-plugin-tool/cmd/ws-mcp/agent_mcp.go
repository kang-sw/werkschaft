package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wspackage"
)

// agentMCPCommand uses the configured hosted package, not the daemon's staged
// executable or the worker's project directory. Python is optional for HTTP
// attach; an unavailable interpreter leaves only the hosted metadata.
func agentMCPCommand(root, _ string) (wsagent.MCPCommand, error) {
	cmd, err := hostedMCPCommand(root)
	if err != nil {
		return wsagent.MCPCommand{}, err
	}
	launcher := filepath.Join(cmd.Plugin, "bin", "ws-mcp-launcher.py")
	python, prefix, err := agentMCPPython(os.Getenv(wsholder.PythonEnv), goruntime.GOOS == "windows", exec.LookPath)
	if err != nil {
		return cmd, nil
	}
	cmd.Command = python
	// --root would disable the launcher's exact serve --stdio proxy
	// match. Override the daemon's inherited project root in env instead.
	cmd.Args = append(prefix, launcher, "serve", "--stdio")
	return cmd, nil
}

// agentDaemonMCP supplies the hosted bundle and the daemon's stores.
func agentDaemonMCP(root string) (wsagent.MCPCommand, error) {
	cmd, err := hostedMCPCommand(root)
	if err != nil {
		return wsagent.MCPCommand{}, err
	}
	// Bind the MCP caller to the same stores the runner used to mint the
	// session key and configure its policy.
	for _, key := range []string{"WS_CACHE_HOME", "WS_CONFIG_HOME"} {
		if value := os.Getenv(key); value != "" {
			path, err := filepath.Abs(value)
			if err != nil {
				return wsagent.MCPCommand{}, fmt.Errorf("resolve %s for hosted MCP: %w", key, err)
			}
			cmd.Env[key] = path
		}
	}
	if goruntime.GOOS == "windows" {
		// Hosted exec resolves Git Bash against the MCP caller's search
		// path. Windows has no default shell path for this form of exec.shell.
		for _, key := range []string{"PATH", "PATHEXT"} {
			if value, ok := os.LookupEnv(key); ok {
				cmd.Env[key] = value
			}
		}
	}
	return cmd, nil
}

func hostedMCPCommand(root string) (wsagent.MCPCommand, error) {
	wsexec.RefreshProcessPath()
	name, warning, err := wsagent.ResolveHostedPackage()
	if err != nil {
		return wsagent.MCPCommand{}, fmt.Errorf("cannot resolve ws-mcp launcher: %w", err)
	}
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		return wsagent.MCPCommand{}, err
	}
	plugin, err := wspackage.StageHosted(name, stateDir)
	if err != nil {
		return wsagent.MCPCommand{}, fmt.Errorf("cannot stage ws-mcp launcher: %w", err)
	}
	env, err := wsagent.HostedPluginEnvironment(name, plugin)
	if err != nil {
		return wsagent.MCPCommand{}, err
	}
	env["WS_MCP_PROJECT_ROOT"] = root
	env["WS_MCP_HOSTED_PACKAGE"] = "1"
	return wsagent.MCPCommand{
		PluginWarning: warning,
		Plugin:        plugin,
		Env:           env,
	}, nil
}

// agentMCPPython keeps the launcher's interpreter when known (including on
// Windows, where python3 may be a Store alias), else uses the harness configs'
// python3 command, with the Windows Python launcher as a fallback.
func agentMCPPython(preferred string, windows bool, lookPath func(string) (string, error)) (string, []string, error) {
	if preferred = strings.TrimSpace(preferred); preferred != "" {
		path, err := lookPath(preferred)
		if err != nil {
			return "", nil, fmt.Errorf("ws-mcp launcher Python from %s: %w", wsholder.PythonEnv, err)
		}
		return path, nil, nil
	}
	if path, err := lookPath("python3"); err == nil {
		return path, nil, nil
	}
	if windows {
		if path, err := lookPath("py"); err == nil {
			return path, []string{"-3"}, nil
		}
	}
	return "", nil, fmt.Errorf("no Python interpreter for ws-mcp launcher: %s is unset and python3 (or py on Windows) is not on PATH", wsholder.PythonEnv)
}

// hostedPackageEnv is the configured hosted package's ws-mcp environment
// (wsagent.HostedPluginEnvironment of its staged copy), as
// agentMCPCommand gives it.
func hostedPackageEnv() (map[string]string, error) {
	name, _, err := wsagent.ResolveHostedPackage()
	if err != nil {
		return nil, err
	}
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		return nil, err
	}
	plugin, err := wspackage.StageHosted(name, stateDir)
	if err != nil {
		return nil, err
	}
	return wsagent.HostedPluginEnvironment(name, plugin)
}

// hostedRenderEnv is the environment a hosted lead's ws-mcp serves dir
// under (the daemon's own, the configured hosted package's, and no mailbox
// identity, as agentMCPCommand and the lead's launch give it), resolved
// against dir as a hello from that ws-mcp would be (callerHello).
func hostedRenderEnv(dir string) ([]string, error) {
	wsexec.RefreshProcessPath()
	pkg, err := hostedPackageEnv()
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if name, value, ok := strings.Cut(kv, "="); ok {
			if strings.EqualFold(name, wsagent.EnvAllowedTools) || strings.EqualFold(name, wsagent.EnvPermissionLevel) || strings.EqualFold(name, wsagent.EnvNoDashboard) {
				continue
			}
			env[name] = value
		}
	}
	for name, value := range pkg {
		env[name] = value
	}
	env["WS_MCP_PROJECT_ROOT"] = dir
	env["WS_MAILBOX"], env["WS_MAILBOX_AUTO"] = "", ""
	hello := callerHello(wsdashboard.ProxyHello{Env: env, Cwd: dir})
	return mcp.EnvFromMap(hello.Env), nil
}

// renderWorkerPlaybook uses the daemon's build-owned package and the
// authenticated worker's configuration. It needs no staged package paths.
func renderWorkerPlaybook(render mcp.HostedRender, caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
	name, _, err := wsagent.ResolveHostedPackage()
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	render.PlaybookCommands = false
	allowedTools := caller.AllowedTools
	if allowedTools == "" {
		// A legacy holder may lack its original environment. Keep its
		// wording conservative when the launched allowlist is unknown.
		allowedTools = "compact"
	}
	// Preserve the authenticated caller's subprocess environment, including Git
	// overrides. A nil environment denotes the daemon's environment.
	base := caller.Config.Env
	if base == nil {
		wsexec.RefreshProcessPath()
		base = os.Environ()
	}
	env := workerPlaybookEnv(base, map[string]string{
		"WS_MCP_NAMESPACE": name, "WS_MCP_NO_AGENT": "0",
		wsagent.EnvAllowedTools: allowedTools,
		"WS_CACHE_HOME":         caller.Config.CacheHome, "WS_CONFIG_HOME": caller.Config.ConfigHome,
		"WS_MAILBOX": "", "WS_MAILBOX_AUTO": "",
	})
	hello := callerHello(wsdashboard.ProxyHello{Env: env, Cwd: caller.Root})
	return mcp.RenderAgentPlaybook(mcp.EnvFromMap(hello.Env), render, caller, ref, resolve)
}

// workerPlaybookEnv removes every inherited spelling of renderer-owned keys.
// Windows folds keys after EnvFromMap sorts them, so retaining a lowercase
// alias could otherwise replace the enforced value.
func workerPlaybookEnv(base []string, overrides map[string]string) map[string]string {
	env := map[string]string{}
	for _, kv := range base {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		owned := false
		for override := range overrides {
			if strings.EqualFold(key, override) {
				owned = true
				break
			}
		}
		if !owned {
			env[key] = value
		}
	}
	for key, value := range overrides {
		env[key] = value
	}
	return env
}

// renderLeadManual is the daemon's wsagent.Options.LeadManual: the workflow
// manual of the hosted lead whose key is key, rendered under
// hostedRenderEnv(dir) as render (the lead backend's registration) says.
func renderLeadManual(render mcp.HostedRender, dir, key string) (string, error) {
	env, err := hostedRenderEnv(dir)
	if err != nil {
		return "", err
	}
	return mcp.RenderLeadManual(env, dir, render, key)
}

// renderLeadManualWithMode renders the manual for a launch's captured
// workflow-mode target: the pin rides the render struct, never a
// second config resolution, so the manual and its catalog hash match
// the mode the stamp will publish.
func renderLeadManualWithMode(render mcp.HostedRender, dir, key string, mode wsflowmode.ModeID) (string, error) {
	render.WorkflowMode = mode
	return renderLeadManual(render, dir, key)
}

// renderWorkerToolCatalog uses the worker's exact allowlist, authority, and
// forwarding capability without passing any bearer secret.
func renderWorkerToolCatalog(render mcp.HostedRender, dir, key string, allowedTools []string, permission wsagent.PermissionLevel, workerForwards bool) (string, error) {
	env, err := hostedRenderEnv(dir)
	if err != nil {
		return "", err
	}
	kept := make([]string, 0, len(env)+2)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, wsagent.EnvAllowedTools) || strings.EqualFold(name, wsagent.EnvPermissionLevel) {
			continue
		}
		kept = append(kept, kv)
	}
	kept = append(kept, wsagent.EnvAllowedTools+"="+strings.Join(allowedTools, ","), wsagent.EnvPermissionLevel+"="+string(permission))
	render.WorkerForwards = workerForwards
	return mcp.RenderWorkerToolCatalog(kept, dir, render, key)
}

// renderWorkerRestoreBundle uses the same explicit profile as worker launch.
func renderWorkerRestoreBundle(render mcp.HostedRender, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild, allowed []string, permission wsagent.PermissionLevel, workerForwards bool) (string, error) {
	env, err := hostedRenderEnv(dir)
	if err != nil {
		return "", err
	}
	env = append(env, wsagent.EnvAllowedTools+"="+strings.Join(allowed, ","), wsagent.EnvPermissionLevel+"="+string(permission))
	render.Worker = true
	render.WorkerForwards = workerForwards
	return mcp.RenderHostedRestoreBundle(env, dir, render, key, string(cause), children)
}

// renderHostedRestoreBundle selects the environment for the MCP renderer.
func renderHostedRestoreBundle(render mcp.HostedRender, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild) (string, error) {
	env, err := hostedRenderEnv(dir)
	if err != nil {
		return "", err
	}
	return mcp.RenderHostedRestoreBundle(env, dir, render, key, string(cause), children)
}

// renderLeadPlaybook is the daemon's wsagent.Options.ExpandCommand: the
// body of playbook name for the hosted lead whose key is key, rendered as
// renderLeadManual renders its manual.
func renderLeadPlaybook(render mcp.HostedRender, dir, key, name string) (string, error) {
	env, err := hostedRenderEnv(dir)
	if err != nil {
		return "", err
	}
	return mcp.RenderLeadPlaybook(env, dir, render, key, name)
}

// hostedPlaybookCommands is the daemon's wsagent.Options.PlaybookCommands:
// the lead playbook commands of the configured hosted package.
func hostedPlaybookCommands() ([]wslive.SlashCommand, error) {
	pkg, err := hostedPackageEnv()
	if err != nil {
		return nil, err
	}
	return mcp.HostedPlaybookCommands(mcp.EnvFromMap(pkg))
}

func renderWorkerDirectTools(render mcp.HostedRender, dir, key string, allowedTools []string, permission wsagent.PermissionLevel, workerForwards bool) ([]string, error) {
	projection, err := renderWorkerToolProjection(render, dir, key, allowedTools, permission, workerForwards)
	if allowedTools == nil && projection.DirectTools != nil {
		return []string{}, err
	}
	return projection.DirectTools, err
}

func renderWorkerToolProjection(render mcp.HostedRender, dir, key string, allowedTools []string, permission wsagent.PermissionLevel, workerForwards bool) (wsagent.WorkerToolProjection, error) {
	env, err := hostedRenderEnv(dir)
	if err != nil {
		return wsagent.WorkerToolProjection{}, err
	}
	kept := make([]string, 0, len(env)+2)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, wsagent.EnvAllowedTools) || strings.EqualFold(name, wsagent.EnvPermissionLevel) {
			continue
		}
		kept = append(kept, kv)
	}
	kept = append(kept, wsagent.EnvAllowedTools+"="+strings.Join(allowedTools, ","), wsagent.EnvPermissionLevel+"="+string(permission))
	render.WorkerForwards = workerForwards
	return mcp.RenderWorkerToolProjection(kept, dir, render, key, allowedTools)
}
