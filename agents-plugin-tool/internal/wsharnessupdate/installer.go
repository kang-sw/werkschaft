package wsharnessupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// InstallTimeout bounds one non-interactive vendor installer.
const InstallTimeout = 5 * time.Minute

// InstallPreview is host-specific manual guidance. Execution always rebuilds
// its own command from the harness name. The dashboard owns viewer permissions.
type InstallPreview struct {
	HostOS  string `json:"host_os"`
	Shell   string `json:"shell"`
	Command string `json:"command"`
}

func installURL(name string) string {
	switch name {
	case "claude":
		return "https://claude.ai/install"
	case "codex":
		return "https://chatgpt.com/codex/install"
	case "agy":
		return "https://antigravity.google/cli/install"
	}
	return ""
}

// PreviewInstall returns server-owned guidance; it confers no execution permission.
func PreviewInstall(platform, name string) (InstallPreview, bool) {
	url := installURL(name)
	if url == "" {
		return InstallPreview{}, false
	}
	p := InstallPreview{HostOS: platform}
	switch platform {
	case "windows":
		p.Shell = "powershell"
		p.Command = "irm " + url + ".ps1 | iex"
		if name == "codex" {
			p.Command = `powershell -ExecutionPolicy ByPass -c "` + p.Command + `"`
		}
	case "darwin", "linux":
		p.Shell = "bash"
		shell := "bash"
		if name == "codex" {
			shell = "sh"
		}
		p.Command = "curl -fsSL " + url + ".sh | " + shell
	default:
		return InstallPreview{}, false
	}
	return p, true
}

type installerRunner struct {
	goos    string
	environ func() []string
	launch  launchFunc
	timeout time.Duration
}

func defaultInstallerRunner() installerRunner {
	return installerRunner{runtime.GOOS, os.Environ, launchInstall, InstallTimeout}
}

// RunInstall runs only the named allowlisted installer. emit receives serialized,
// sanitized, valid UTF-8 chunks; retaining a rolling tail is the caller's job.
func RunInstall(ctx context.Context, name string, emit func(string)) string {
	return defaultInstallerRunner().run(ctx, name, emit)
}

func (r installerRunner) run(ctx context.Context, name string, emit func(string)) string {
	if ctx.Err() != nil {
		return "cancelled"
	}
	c, secrets, err := r.plan(name)
	if err != nil {
		return "install_failed"
	}
	runCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	out := &installerOutput{emit: emit, secrets: secrets}
	code, err := r.launch(runCtx, c, out)
	out.flush()
	switch {
	case ctx.Err() != nil:
		return "cancelled"
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return "timeout"
	case err == nil && code == 0:
		return ""
	case out.prompt:
		return "prompt_required"
	case code == installDownloadFailed || out.network:
		return "network"
	default:
		return "install_failed"
	}
}

// A private wrapper exit status distinguishes failed downloads from vendor errors.
// Unix vendor failures are normalized to 1, so vendor exit 80 cannot masquerade
// as a failed curl.
const installDownloadFailed = 80

func (r installerRunner) plan(name string) (command, []string, error) {
	if _, ok := PreviewInstall(r.goos, name); !ok {
		return command{}, nil, errNotAllowlisted
	}
	base := r.environ()
	url := installURL(name)
	if r.goos == "windows" {
		env, secrets := childEnv(base, "")
		root := ""
		for _, e := range env {
			k, v, _ := strings.Cut(e, "=")
			if strings.EqualFold(k, "SystemRoot") {
				root = strings.TrimRight(v, `\/`)
			}
		}
		// Do not resolve powershell.exe from PATH or a workspace directory.
		if len(root) < 3 || root[1] != ':' || (root[2] != '\\' && root[2] != '/') {
			return command{}, nil, errNotAllowlisted
		}
		dir := root + `\System32`
		exe := dir + `\WindowsPowerShell\v1.0\powershell.exe`
		script := "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; " +
			"try { $installer=Invoke-RestMethod -Uri '" + url + ".ps1' -ErrorAction Stop } catch { Write-Output $_; exit 80 }; " +
			"$LASTEXITCODE=0; try { . ([scriptblock]::Create($installer)); " +
			"if (-not $? -or $LASTEXITCODE -ne 0) { exit 1 }; exit 0 } catch { Write-Output $_; exit 1 }"
		if name == "codex" {
			env = append(env, "CODEX_NON_INTERACTIVE=1")
		}
		return command{Path: exe, Args: []string{exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script}, Dir: dir, Env: env}, installerSecrets(base, secrets), nil
	}
	env, secrets := unixInstallEnv(base)
	if name == "codex" {
		env = append(env, "CODEX_NON_INTERACTIVE=1")
	}
	shell := "/bin/bash"
	if name == "codex" {
		shell = "/bin/sh"
	}
	// PIPESTATUS distinguishes a failed curl from a failed installer. -q blocks
	// a user's curlrc from adding credentials, redirects or output destinations.
	script := "curl -q -fsSL '" + url + ".sh' | " + shell +
		"; status=(\"${PIPESTATUS[@]}\"); if (( status[0] != 0 )); then exit 80; fi; " +
		"if (( status[1] != 0 )); then exit 1; fi; exit 0"
	return command{Path: "/bin/bash", Args: []string{"/bin/bash", "-o", "pipefail", "-c", script}, Dir: "/", Env: env}, secrets, nil
}

func unixInstallEnv(base []string) ([]string, []string) {
	allowed := map[string]bool{
		"HOME": true, "PATH": true, "TMPDIR": true, "TMP": true, "TEMP": true,
		"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true,
		"http_proxy": true, "https_proxy": true, "all_proxy": true, "no_proxy": true,
		"SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "CURL_CA_BUNDLE": true, "NODE_EXTRA_CA_CERTS": true,
		"LANG": true, "LC_ALL": true, "LC_CTYPE": true,
	}
	env := []string{}
	seen := map[string]bool{}
	for _, e := range base {
		key, val, ok := strings.Cut(e, "=")
		if !ok || !allowed[key] || seen[key] {
			continue
		}
		seen[key] = true
		if key == "PATH" {
			var dirs []string
			for _, dir := range strings.Split(val, ":") {
				if filepath.IsAbs(dir) {
					dirs = append(dirs, dir)
				}
			}
			val = strings.Join(dirs, ":")
		}
		env = append(env, key+"="+val)
	}
	if !seen["PATH"] {
		env = append(env, "PATH=/usr/local/bin:/usr/bin:/bin")
	}
	return env, installerSecrets(base, nil)
}
