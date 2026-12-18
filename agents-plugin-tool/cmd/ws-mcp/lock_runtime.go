package main

import (
	"context"
	"errors"
	"golang.org/x/net/http/httpproxy"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// lockRuntime is one invocation's complete process context. Env is a complete
// block: even an empty block must never inherit the hosting daemon's environment.
type lockRuntime struct {
	// OnPayloadPID reports successful local admission for a lock or remote hold.
	OnPayloadPID    func(int)
	Env             []string
	Dir, Executable string
	// HostedInHolder means this lock runs in a holder: no ws-mcp child
	// processes are available, and sync always uses the tar sync transport.
	HostedInHolder bool
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Stops          <-chan os.Signal
	// Hosted invocations own forced cleanup independently of cooperative stops.
	Force *lockForce
}

func processLockRuntime() lockRuntime {
	dir, _ := os.Getwd()

	return lockRuntime{Env: append([]string{}, os.Environ()...), Dir: dir}
}
func selectLockRuntime(rts ...*lockRuntime) *lockRuntime {
	if len(rts) > 0 && rts[0] != nil {
		return rts[0]
	}
	rt := processLockRuntime()
	return &rt
}
func (o lockControllerOptions) lockRuntime() *lockRuntime {
	if o.Runtime != nil {
		return o.Runtime
	}
	rt := processLockRuntime()
	if o.Cwd != "" && o.Remote.Profile == "" {
		rt.Dir = o.Cwd
	}
	if o.Executable != "" {
		rt.Executable = o.Executable
	}
	return &rt
}

// Legacy direct options use ambient metadata/config but may supply a distinct
// complete child environment. An explicit Runtime owns both contexts at entry.
func (o lockControllerOptions) childRuntime() *lockRuntime {
	rt := *o.lockRuntime()
	if o.Env != nil {
		rt.Env = append([]string{}, o.Env...)
	}
	return &rt
}

func (r *lockRuntime) getenv(key string) string {
	value := ""
	for _, pair := range r.Env {
		k, v, ok := strings.Cut(pair, "=")
		if ok && (k == key || runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			value = v
		}
	}
	return value
}
func (r *lockRuntime) abs(path string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if !filepath.IsAbs(r.Dir) {
		return "", errors.New("lock runtime requires an absolute directory")
	}
	return filepath.Join(r.Dir, path), nil
}
func (r *lockRuntime) home() (string, error) {
	key := "HOME"
	if runtime.GOOS == "windows" {
		key = "USERPROFILE"
	}
	home := r.getenv(key)
	if home == "" {
		return "", errors.New("lock runtime home directory is missing")
	}
	return r.abs(home)
}
func (r *lockRuntime) userCache() (string, error) {
	if runtime.GOOS == "windows" {
		v := r.getenv("LOCALAPPDATA")
		if v == "" {
			return "", errors.New("lock runtime LOCALAPPDATA is missing")
		}
		return r.abs(v)
	}
	if runtime.GOOS != "darwin" {
		if v := r.getenv("XDG_CACHE_HOME"); v != "" {
			return r.abs(v)
		}
	}
	home, err := r.home()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Caches"), nil
	}
	return filepath.Join(home, ".cache"), nil
}
func (r *lockRuntime) cacheHome() string {
	if v := r.getenv("WS_CACHE_HOME"); v != "" {
		p, _ := r.abs(v)
		return p
	}
	h, e := r.home()
	if e != nil {
		return filepath.Join(r.Dir, ".lock-runtime-missing-home")
	}
	return filepath.Join(h, ".cache", wsstate.DefaultCacheDirName)
}
func (r *lockRuntime) configOptions() wsconfig.Options {
	home, _ := r.home()
	config := r.getenv("WS_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".ws")
	}
	config, _ = r.abs(config)
	return wsconfig.Options{Env: r.Env, CacheHome: r.cacheHome(), ConfigHome: config}
}
func (r *lockRuntime) profilePath() (string, error) {
	h, e := r.home()
	return filepath.Join(h, ".werkschaft", "sys_lock_profile.json"), e
}
func (r *lockRuntime) lockRoot() (string, error) {
	// Windows locks use the OS known folder, not an environment-selected root.
	if runtime.GOOS == "windows" {
		return wslock.Root()
	}
	h, e := r.home()
	return filepath.Join(h, ".ws", "locks"), e
}
func (r *lockRuntime) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	env := append([]string{}, r.Env...)
	if strings.ContainsAny(name, "/\\") && !filepath.IsAbs(name) {
		if p, e := r.abs(name); e == nil {
			name = p
		}
	}
	for i, pair := range env {
		k, v, ok := strings.Cut(pair, "=")
		if ok && strings.EqualFold(k, "PATH") {
			parts := filepath.SplitList(v)
			for j, p := range parts {
				if !filepath.IsAbs(p) {
					parts[j], _ = r.abs(p)
				}
			}
			env[i] = k + "=" + strings.Join(parts, string(os.PathListSeparator))
		}
	}
	cmd := wsexec.CommandContext(ctx, env, name, args...)
	cmd.Dir = r.Dir
	return cmd
}

func (r *lockRuntime) proxyConfig() *httpproxy.Config {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := r.getenv(k); v != "" {
				return v
			}
		}
		return ""
	}
	return &httpproxy.Config{HTTPProxy: first("HTTP_PROXY", "http_proxy"), HTTPSProxy: first("HTTPS_PROXY", "https_proxy"), NoProxy: first("NO_PROXY", "no_proxy"), CGI: r.getenv("REQUEST_METHOD") != ""}
}
