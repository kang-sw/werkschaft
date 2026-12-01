package wsext

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// PythonEnv matches wsholder.PythonEnv / desktop python detection override.
const PythonEnv = "WS_MCP_HOLDER_PYTHON"

// PluginSpec describes one installed extension plugin ready to be supervised.
type PluginSpec struct {
	ID                string
	Dir               string
	Runtime           string   // "python" | "exec"
	Entrypoint        string   // relative path inside Dir when Runtime == "python"
	Command           []string // argv when Runtime == "exec"
	RunMode           string   // manifest default: "background" | "on-demand" | ""
	WebhookIngress    bool
	TrustConsentValid bool     // must be true before spawning any code tree
	SecretConfigKeys  []string // config_schema keys with secret / multiline_secret type
}

// PythonResolver resolves the Python 3 interpreter path and any prefix args
// (such as ["-3"] for the Windows `py` launcher).
type PythonResolver func() (exe string, prefixArgs []string, err error)

type launchEnvOptions struct {
	goos           string
	getenv         func(string) string
	lookPath       func(string) (string, error)
	pythonResolver PythonResolver
	baseEnv        []string
}

func (o launchEnvOptions) osName() string {
	if o.goos != "" {
		return o.goos
	}
	return runtime.GOOS
}

func (o launchEnvOptions) envGet(k string) string {
	if o.getenv != nil {
		return o.getenv(k)
	}
	return os.Getenv(k)
}

func (o launchEnvOptions) findExe(name string) (string, error) {
	if o.lookPath != nil {
		return o.lookPath(name)
	}
	return exec.LookPath(name)
}

func (o launchEnvOptions) resolvePython() (string, []string, error) {
	if o.pythonResolver != nil {
		return o.pythonResolver()
	}
	return ResolvePython(o.osName(), o.envGet, o.findExe)
}

// ResolvePython discovers a Python 3 interpreter matching Phase 1's discovery
// order: WS_MCP_HOLDER_PYTHON, python3, and on Windows `py -3` then `python`.
func ResolvePython(goos string, getenv func(string) string, lookPath func(string) (string, error)) (string, []string, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if explicit := strings.TrimSpace(getenv(PythonEnv)); explicit != "" {
		return explicit, nil, nil
	}
	if path, err := lookPath("python3"); err == nil {
		return path, nil, nil
	}
	if goos == "windows" {
		if pyPath, err := lookPath("py"); err == nil {
			return pyPath, []string{"-3"}, nil
		}
		if path, err := lookPath("python"); err == nil {
			return path, nil, nil
		}
		return "", nil, fmt.Errorf("no Python 3 interpreter found: %s is unset and none of python3, py, or python is on PATH", PythonEnv)
	}
	return "", nil, fmt.Errorf("no Python 3 interpreter found: %s is unset and python3 is not on PATH", PythonEnv)
}

// NormalizeNetworkConfig fills unspecified proxy fields from the host
// environment while preserving explicit config values and TLSVerify.
func NormalizeNetworkConfig(cfg NetworkConfig, getenv func(string) string) NetworkConfig {
	if getenv == nil {
		getenv = os.Getenv
	}
	firstEnv := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(getenv(k)); v != "" {
				return v
			}
		}
		return ""
	}
	if strings.TrimSpace(cfg.HTTPProxy) == "" {
		cfg.HTTPProxy = firstEnv("HTTP_PROXY", "http_proxy")
	}
	if strings.TrimSpace(cfg.HTTPSProxy) == "" {
		cfg.HTTPSProxy = firstEnv("HTTPS_PROXY", "https_proxy")
	}
	if strings.TrimSpace(cfg.NoProxy) == "" {
		cfg.NoProxy = firstEnv("NO_PROXY", "no_proxy")
	}
	if strings.TrimSpace(cfg.CABundlePath) == "" {
		cfg.CABundlePath = firstEnv("SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS")
	}
	return cfg
}

// BuildAdapterEnv constructs the subprocess environment for an adapter.
// For Python adapters it injects PYTHONUTF8=1 and PYTHONUNBUFFERED=1; when
// proxy or CA bundle settings are present it injects standard proxy/CA vars.
// It never places config_secrets or runtime_session into the environment.
func BuildAdapterEnv(baseEnv []string, runtimeKind string, netCfg NetworkConfig, goos string) []string {
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	overrides := map[string]string{}
	if runtimeKind == RuntimePython {
		overrides["PYTHONUTF8"] = "1"
		overrides["PYTHONUNBUFFERED"] = "1"
	}
	if netCfg.HTTPProxy != "" {
		overrides["HTTP_PROXY"] = netCfg.HTTPProxy
		overrides["http_proxy"] = netCfg.HTTPProxy
	}
	if netCfg.HTTPSProxy != "" {
		overrides["HTTPS_PROXY"] = netCfg.HTTPSProxy
		overrides["https_proxy"] = netCfg.HTTPSProxy
	}
	if netCfg.NoProxy != "" {
		overrides["NO_PROXY"] = netCfg.NoProxy
		overrides["no_proxy"] = netCfg.NoProxy
	}
	if netCfg.CABundlePath != "" {
		overrides["SSL_CERT_FILE"] = netCfg.CABundlePath
		overrides["REQUESTS_CA_BUNDLE"] = netCfg.CABundlePath
		overrides["NODE_EXTRA_CA_CERTS"] = netCfg.CABundlePath
	}

	fold := goos == "windows"
	normKey := func(k string) string {
		if fold {
			return strings.ToUpper(k)
		}
		return k
	}
	overrideNorm := make(map[string]struct{}, len(overrides))
	for k := range overrides {
		overrideNorm[normKey(k)] = struct{}{}
	}

	out := make([]string, 0, len(baseEnv)+len(overrides))
	for _, entry := range baseEnv {
		k, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, replaced := overrideNorm[normKey(k)]; replaced {
				continue
			}
		}
		out = append(out, entry)
	}
	// Emit deterministic keys; on Windows avoid duplicate case-folded proxy keys.
	emitted := make(map[string]struct{}, len(overrides))
	orderedKeys := []string{
		"PYTHONUTF8",
		"PYTHONUNBUFFERED",
		"HTTP_PROXY",
		"http_proxy",
		"HTTPS_PROXY",
		"https_proxy",
		"NO_PROXY",
		"no_proxy",
		"SSL_CERT_FILE",
		"REQUESTS_CA_BUNDLE",
		"NODE_EXTRA_CA_CERTS",
	}
	for _, k := range orderedKeys {
		v, ok := overrides[k]
		if !ok {
			continue
		}
		nk := normKey(k)
		if _, dup := emitted[nk]; dup {
			continue
		}
		emitted[nk] = struct{}{}
		out = append(out, k+"="+v)
	}
	return out
}

func buildAdapterCommand(spec PluginSpec, netCfg NetworkConfig, opts launchEnvOptions) (*exec.Cmd, error) {
	if err := ValidatePluginID(spec.ID); err != nil {
		return nil, err
	}
	if !spec.TrustConsentValid {
		return nil, fmt.Errorf("%w: plugin %s", ErrTrustConsentRequired, spec.ID)
	}
	if strings.TrimSpace(spec.Dir) == "" {
		return nil, fmt.Errorf("plugin %s has empty directory", spec.ID)
	}
	absDir, err := filepath.Abs(spec.Dir)
	if err != nil {
		return nil, fmt.Errorf("resolve plugin %s directory: %w", spec.ID, err)
	}
	info, err := os.Stat(absDir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("plugin %s directory is not accessible", spec.ID)
	}

	var exe string
	var args []string
	switch spec.Runtime {
	case RuntimePython:
		if strings.TrimSpace(spec.Entrypoint) == "" {
			return nil, fmt.Errorf("plugin %s runtime python requires entrypoint", spec.ID)
		}
		entryPath, err := resolveContainedRelPath(absDir, spec.Entrypoint)
		if err != nil {
			return nil, fmt.Errorf("plugin %s entrypoint: %w", spec.ID, err)
		}
		if st, err := os.Stat(entryPath); err != nil || st.IsDir() {
			return nil, fmt.Errorf("plugin %s entrypoint %q is not a regular file", spec.ID, spec.Entrypoint)
		}
		pyExe, pyArgs, err := opts.resolvePython()
		if err != nil {
			return nil, err
		}
		exe = pyExe
		args = append(args, pyArgs...)
		args = append(args, entryPath)

	case RuntimeExec:
		if len(spec.Command) == 0 || strings.TrimSpace(spec.Command[0]) == "" {
			return nil, fmt.Errorf("plugin %s runtime exec requires command", spec.ID)
		}
		cmd0 := spec.Command[0]
		if strings.Contains(cmd0, "/") {
			resolved, err := resolveContainedRelPath(absDir, cmd0)
			if err != nil {
				return nil, fmt.Errorf("plugin %s command[0]: %w", spec.ID, err)
			}
			exe = resolved
		} else {
			resolved, err := opts.findExe(cmd0)
			if err != nil {
				return nil, fmt.Errorf("plugin %s command %q not found: %w", spec.ID, cmd0, err)
			}
			exe = resolved
		}
		args = append(args, spec.Command[1:]...)

	default:
		return nil, fmt.Errorf("plugin %s has unsupported runtime %q", spec.ID, spec.Runtime)
	}

	cmd := exec.Command(exe, args...)
	cmd.Dir = absDir
	cmd.Env = BuildAdapterEnv(opts.baseEnv, spec.Runtime, netCfg, opts.osName())
	return cmd, nil
}

func resolveContainedRelPath(baseDir, rel string) (string, error) {
	if strings.ContainsAny(rel, "\\\x00") || strings.HasPrefix(rel, "/") {
		return "", errors.New("path must be a clean relative path")
	}
	cleaned := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(rel)))
	relBack, err := filepath.Rel(baseDir, cleaned)
	if err != nil || relBack == "." || relBack == ".." || strings.HasPrefix(relBack, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes extension directory")
	}
	return cleaned, nil
}
