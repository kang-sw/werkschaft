package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wspackage"
	"golang.org/x/net/http/httpproxy"
)

var lockReleaseRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-canary\.[0-9]+)?$`)

func lockPublishedVersion(v string) bool { return lockReleaseRE.MatchString(v) }
func lockCachePath(hint string) string {
	if hint == "windows" {
		return ""
	}
	return "~/.cache/werkschaft/ws-mcp/" + version + "/ws-mcp"
}
func lockTarget(hint, probe string) (string, string, error) {
	osname, arch := "", ""
	fields := strings.Fields(strings.ToLower(probe))
	for _, f := range fields {
		switch f {
		case "windows_nt":
			osname = "windows"
		case "linux":
			osname = "linux"
		case "darwin":
			osname = "darwin"
		case "amd64", "x86_64":
			arch = "amd64"
		case "arm64", "aarch64":
			arch = "arm64"
		}
	}
	if hint != "" {
		osname = hint
	}
	if (osname != "windows" && osname != "linux" && osname != "darwin") || arch == "" {
		return "", "", fmt.Errorf("unsupported remote OS/architecture: %q", probe)
	}
	return osname, arch, nil
}
func lockAsset(osname, arch string) string {
	asset := "ws-mcp-" + osname + "-" + arch
	if osname == "windows" {
		asset += ".exe"
	}
	return asset
}
func lockHashOutput(output string) (string, error) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		// certutil prints a digest alone; Unix tools follow it with the filename.
		h := strings.ToLower(fields[0])
		if len(fields) > 1 && len(strings.Join(fields, "")) == 64 {
			h = strings.ToLower(strings.Join(fields, ""))
		}
		if len(h) == 64 {
			if _, err := hex.DecodeString(h); err == nil {
				return h, nil
			}
		}
	}
	return "", fmt.Errorf("remote hash command returned no SHA-256 digest")
}
func lockReleaseBase(rts ...*lockRuntime) (string, error) {
	if base := selectLockRuntime(rts...).getenv("WS_MCP_RELEASE_BASE_URL"); base != "" {
		return strings.TrimRight(base, "/"), nil
	}
	root, err := wspackage.Open("wsflow")
	if err != nil {
		return "", err
	}
	data, err := fs.ReadFile(root, "runtime.json")
	if err != nil {
		return "", err
	}
	var c struct {
		Repository string `json:"release_repository"`
		Tag        string `json:"release_tag"`
	}
	if err = json.Unmarshal(data, &c); err != nil {
		return "", err
	}
	if v := selectLockRuntime(rts...).getenv("WS_MCP_RELEASE_REPOSITORY"); v != "" {
		c.Repository = v
	}
	if v := selectLockRuntime(rts...).getenv("WS_MCP_RELEASE_TAG"); v != "" {
		c.Tag = v
	} else {
		c.Tag = "v" + version
	}
	if c.Repository == "" || c.Tag == "" {
		return "", fmt.Errorf("runtime.json has no release repository/tag")
	}
	return "https://github.com/" + c.Repository + "/releases/download/" + c.Tag, nil
}
func lockFetch(ctx context.Context, location string, limit int64, rts ...*lockRuntime) ([]byte, error) {
	u, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "file" {
		return lockReadFile(lockFileURLPath(u, runtime.GOOS), limit)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, err
	}
	rt := selectLockRuntime(rts...)
	proxy := (&httpproxy.Config{HTTPProxy: rt.getenv("HTTP_PROXY"), HTTPSProxy: rt.getenv("HTTPS_PROXY"), NoProxy: rt.getenv("NO_PROXY"), CGI: rt.getenv("REQUEST_METHOD") != ""}).ProxyFunc()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = func(req *http.Request) (*url.URL, error) { return proxy(req.URL) }
	defer transport.CloseIdleConnections()
	res, err := (&http.Client{Timeout: 2 * time.Minute, Transport: transport}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", location, res.StatusCode)
	}
	return lockReadBounded(res.Body, location, limit)
}

// lockReadFile reads a local path directly; building a file URL from a
// Windows path would not round-trip through url.Parse.
func lockReadFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return lockReadBounded(f, path, limit)
}
func lockReadBounded(r io.Reader, location string, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download %s exceeds %d bytes", location, limit)
	}
	return data, err
}

// lockFileURLPath maps file:///C:/dir and file://server/share to Windows
// paths; other systems use the URL path as is.
func lockFileURLPath(u *url.URL, goos string) string {
	if goos != "windows" {
		return u.Path
	}
	p := u.Path
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	} else if u.Host != "" && u.Host != "localhost" {
		p = "//" + u.Host + p
	}
	return strings.ReplaceAll(p, "/", `\`)
}
func lockDownload(ctx context.Context, base, asset string, rts ...*lockRuntime) (string, string, error) {
	sums, err := lockFetch(ctx, base+"/SHA256SUMS", 1<<20, rts...)
	if err != nil {
		return "", "", err
	}
	expected := ""
	// Same plain shasum manifest trust root and matching rules as wspiruntime.
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if strings.TrimPrefix(strings.TrimPrefix(f[1], "*"), "./") == asset {
			h := strings.ToLower(f[0])
			if len(h) == 64 {
				if _, e := hex.DecodeString(h); e == nil {
					expected = h
					break
				}
			}
		}
	}
	if expected == "" {
		return "", "", fmt.Errorf("SHA256SUMS has no matching line for %s", asset)
	}
	cache, err := selectLockRuntime(rts...).userCache()
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(cache, "werkschaft", "ws-mcp", version)
	dest := filepath.Join(dir, asset+"-"+expected)
	if b, e := lockReadFile(dest, 256<<20); e == nil && fmt.Sprintf("%x", sha256.Sum256(b)) == expected {
		return dest, expected, nil
	}
	b, err := lockFetch(ctx, base+"/"+asset, 256<<20, rts...)
	if err != nil {
		return "", "", err
	}
	if fmt.Sprintf("%x", sha256.Sum256(b)) != expected {
		return "", "", fmt.Errorf("checksum mismatch for %s", asset)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", "", err
	}
	f, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return "", "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), dest)
	}
	return dest, expected, err
}
func bootstrapLockRemote(ctx context.Context, opts *lockControllerOptions, p wslockremote.Profile) error {
	notice := func(s string) { fmt.Fprintln(opts.Stderr, "ws-mcp lock: notice: "+s) }
	ssh := opts.Remote.SSHProgram
	if ssh == "" {
		ssh = "ssh"
	}
	run := func(command string) (string, error) {
		cmd := opts.lockRuntime().command(ctx, ssh, p.SSHArgs(command)...)
		cmd.Env = opts.Env
		b, err := lockBootstrapOutput(cmd)
		if len(b) > 1<<20 {
			return "", fmt.Errorf("bootstrap output exceeds limit")
		}
		if err != nil {
			return "", fmt.Errorf("remote bootstrap command failed: %w: %s", err, strings.Join(strings.Fields(string(b)), " "))
		}
		return string(b), nil
	}
	notice("probing remote platform")
	var probe string
	var err error
	if p.OSHint == "windows" {
		probe, err = run(windowsProbeCommand())
	} else {
		probe, err = run("uname -sm")
		if p.OSHint == "" {
			detected, _, targetErr := lockTarget("", probe)
			if err != nil || targetErr != nil || detected == "windows" {
				probe, err = run(windowsProbeCommand())
			}
		}
	}
	if err != nil {
		return err
	}
	osname, arch, err := lockTarget(p.OSHint, probe)
	if err != nil {
		return err
	}
	base, err := lockReleaseBase(opts.lockRuntime())
	if err != nil {
		return err
	}
	notice("downloading and verifying " + lockAsset(osname, arch))
	local, digest, err := lockDownload(ctx, base, lockAsset(osname, arch), opts.lockRuntime())
	if err != nil {
		return err
	}
	target := lockCachePath(osname)
	temp := target + ".tmp-" + uuid.NewString()
	dir := strings.TrimSuffix(target, "/ws-mcp")
	mkdir := "mkdir -p " + dir
	hash := "sha256sum " + temp + " || shasum -a 256 " + temp
	install := "chmod 0755 " + temp + " && mv -f " + temp + " " + target
	cleanup := "rm -f " + temp
	cacheRoot := ""
	if osname == "windows" {
		cacheRoot, err = parseWindowsProbeCacheRoot(probe)
		if err != nil {
			return err
		}
		dir, target = windowsBootstrapCachePaths(cacheRoot, version)
		temp = target + ".tmp-" + uuid.NewString()
		mkdir, hash = windowsBootstrapMkdir(dir), windowsBootstrapHash(temp)
		install, cleanup = windowsBootstrapInstall(temp, target), windowsBootstrapCleanup(temp)
	}
	installed := false
	defer func() {
		if installed {
			return
		}
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := opts.lockRuntime().command(cleanCtx, ssh, p.SSHArgs(cleanup)...)
		cmd.Env = opts.Env
		_, _ = lockBootstrapOutput(cmd)
	}()
	notice("creating remote cache directory")
	if _, err = run(mkdir); err != nil {
		return err
	}
	notice("uploading verified binary")
	if osname == "windows" {
		if err := wslockremote.SFTPUploadFile(ctx, wslockremote.SyncPlan{Profile: p, Env: opts.Env, SSHProgram: ssh, SftpProgram: opts.Remote.SFTPProgram}, local, temp); err != nil {
			return fmt.Errorf("bootstrap sftp: %w", err)
		}
	} else {
		args := []string{"-O", "-q"}
		if p.Port != 0 {
			args = append(args, "-P", fmt.Sprint(p.Port))
		}
		if p.IdentityFile != "" {
			args = append(args, "-i", p.IdentityFile)
		}
		host := p.Host
		if p.User != "" {
			host = p.User + "@" + host
		}
		scp := opts.Remote.SCPProgram
		if scp == "" {
			scp = "scp"
		}
		cmd := opts.lockRuntime().command(ctx, scp, append(args, "--", local, host+":"+temp)...)
		cmd.Env = opts.Env
		if b, e := lockBootstrapOutput(cmd); e != nil {
			return fmt.Errorf("bootstrap scp: %w: %s", e, strings.Join(strings.Fields(string(b)), " "))
		}

	}
	notice("verifying remote SHA-256")
	out, err := run(hash)
	if err != nil {
		return err
	}
	got, err := lockHashOutput(out)
	if err != nil {
		return err
	}
	if got != digest {
		return fmt.Errorf("remote checksum mismatch after upload")
	}
	notice("installing remote worker")
	if _, err = run(install); err != nil {
		return err
	}
	installed = true
	opts.Remote.Binary = target
	opts.Remote.Platform = lockPlatformHint{OS: osname, Arch: arch, CacheRoot: cacheRoot}
	lockWritePlatform(p, opts.Remote.Platform, opts.lockRuntime())
	return nil
}

// Bounded subprocess capture retains diagnostics without buffering arbitrary
// login banners or tool output. CommandContext owns cancellation and Wait reaps
// the exact child; no name-based process termination is used.
type lockBootstrapBuffer struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *lockBootstrapBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := (1 << 20) - b.buffer.Len()
	if len(p) > remaining {
		b.overflow = true
		p = p[:remaining]
	}
	_, _ = b.buffer.Write(p)
	return n, nil
}
func lockBootstrapOutput(cmd *exec.Cmd) ([]byte, error) {
	var b lockBootstrapBuffer
	cmd.Stdout = &b
	cmd.Stderr = &b
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if b.overflow {
		err = errors.New("bootstrap output exceeds 1048576 bytes")
	}
	return b.buffer.Bytes(), err
}
