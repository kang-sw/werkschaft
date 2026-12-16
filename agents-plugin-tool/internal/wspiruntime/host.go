package wspiruntime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

const (
	desktopBinaryEnv   = "WS_DESKTOP_ELECTRON_BINARY"
	desktopPathFile    = "electron-path"
	maxPathBytes       = 32 << 10
	maxDesktopFailures = 2
)

var errNoHost = errors.New("Pi requires Node.js >= 22.19.0: start the daemon from Desktop or install a supported node executable on PATH")

// Env applies host settings after the caller has built its session or login
// environment. Match case variants even when building a foreign environment.
func (st RuntimeStatus) Env(env []string) []string {
	out := make([]string, 0, len(env)+1)
	for _, pair := range env {
		name, _, _ := strings.Cut(pair, "=")
		name = strings.ToUpper(name)
		switch name {
		case desktopBinaryEnv, "NODE_OPTIONS", "NODE_PATH", "NODE_CHANNEL_FD", "NODE_CHANNEL_SERIALIZATION_MODE",
			"NODE_ICU_DATA", "NODE_REPL_EXTERNAL_MODULE", "NODE_COMPILE_CACHE",
			"OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES",
			"NODE_V8_COVERAGE", "NODE_REDIRECT_WARNINGS", "NODE_DEBUG", "NODE_DEBUG_NATIVE",
			"PI_OFFLINE", "WS_HOSTED_SESSION", "LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT":
			continue
		}
		if strings.HasPrefix(name, "ELECTRON_") || strings.HasPrefix(name, "DYLD_") ||
			strings.HasPrefix(name, "WS_HOSTED_SESSION_") || strings.HasPrefix(name, "WS_MCP_") {
			continue
		}
		out = append(out, pair)
	}
	if st.Electron {
		out = append(out, "ELECTRON_RUN_AS_NODE=1")
	}
	return out
}

type validatedHost struct {
	path     string
	electron bool
	info     os.FileInfo
}

type desktopProbe struct {
	path       string
	done       chan struct{}
	cancel     context.CancelFunc
	root       string
	info       os.FileInfo
	valid      bool
	retryAfter time.Time
}

// Share a recent failure with the first request so it can fall back
// immediately. A changed executable always gets a fresh probe.
func (p *desktopProbe) matches(root, path string) bool {
	<-p.done
	if p.path != path || p.root != root || p.info == nil || !p.valid && !time.Now().Before(p.retryAfter) {
		return false
	}
	info := hostInfo(path)
	return info != nil && sameFile(p.info, info)
}

// A failed Desktop probe stays cached briefly while the same file remains
// unchanged. Identity, mode, size and mtime all invalidate it.
type desktopFailure struct {
	path       string
	info       os.FileInfo
	retryAfter time.Time
}

func (f desktopFailure) matches(path string) bool {
	if f.path != path || f.info == nil || !time.Now().Before(f.retryAfter) {
		return false
	}
	info := hostInfo(path)
	return info != nil && sameFile(f.info, info)
}

// Keep one entry per candidate source (environment and persisted path) so
// alternating broken binaries neither grow memory nor reprobe each other.
func (m *Manager) rememberDesktopFailure(path string, info os.FileInfo, retryAfter time.Time) {
	if path == "" || info == nil {
		return
	}
	for i := range m.failed {
		if m.failed[i].path == path {
			m.failed[i] = desktopFailure{path: path, info: info, retryAfter: retryAfter}
			return
		}
	}
	if len(m.failed) >= maxDesktopFailures {
		copy(m.failed, m.failed[1:])
		m.failed = m.failed[:len(m.failed)-1]
	}
	m.failed = append(m.failed, desktopFailure{path: path, info: info, retryAfter: retryAfter})
}

func (m *Manager) desktopFailed(path string) bool {
	for i := 0; i < len(m.failed); {
		f := m.failed[i]
		if f.path != path {
			i++
			continue
		}
		if f.matches(path) {
			return true
		}
		m.failed = append(m.failed[:i], m.failed[i+1:]...)
	}
	return false
}

func (m *Manager) validateDesktop(path string) bool {
	if path == "" || m.desktopFailed(path) {
		return false
	}
	return m.validateHost(path, true)
}

func (m *Manager) selectDesktop(root, path string) bool {
	p := m.startup
	m.startup = nil
	if p != nil && p.matches(root, path) {
		if p.valid {
			m.host = validatedHost{path: path, electron: true, info: p.info}
			return true
		}
		m.rememberDesktopFailure(path, p.info, p.retryAfter)
		return false
	}
	if !m.validateDesktop(path) {
		return false
	}
	rememberDesktop(root, path)
	return true
}

func (m *Manager) selectHost(root string) bool {
	desktop := os.Getenv(desktopBinaryEnv)
	if m.selectDesktop(root, desktop) {
		return true
	}
	if path := readDesktop(root); path != "" && path != desktop && m.validateDesktop(path) {
		return true
	}
	if m.opts.LookPath != nil {
		if path, err := m.opts.LookPath("node"); err == nil && m.validateHost(path, false) {
			return true
		}
	}
	m.host = validatedHost{}
	return false
}

func hostInfo(path string) os.FileInfo {
	if !filepath.IsAbs(path) || len(path) > maxPathBytes || strings.ContainsAny(path, "\r\n\x00") {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
		return nil
	}
	return info
}

func (m *Manager) validateHost(path string, electron bool) bool {
	info := hostInfo(path)
	if info == nil {
		return false
	}
	if m.host.path == path && m.host.electron == electron && sameFile(m.host.info, info) {
		return true
	}
	if !m.probeVersion(context.Background(), path, electron, info) {
		if electron {
			m.rememberDesktopFailure(path, info, time.Now().Add(statusTTL))
		}
		return false
	}
	m.host = validatedHost{path: path, electron: electron, info: info}
	return true
}

func (m *Manager) probeVersion(parent context.Context, path string, electron bool, info os.FileInfo) bool {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	version, err := m.opts.Probe(ctx, path, electron)
	if err != nil || ctx.Err() != nil || !supportedNode(version) {
		return false
	}
	after, err := os.Stat(path)
	return err == nil && sameFile(info, after)
}

func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func supportedNode(version string) bool {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(version), "v"), ".")
	if len(parts) != 3 {
		return false
	}
	var numbers [3]uint64
	for i, part := range parts {
		v, err := strconv.ParseUint(part, 10, 32)
		if err != nil || len(part) > 1 && part[0] == '0' {
			return false
		}
		numbers[i] = v
	}
	return numbers[0] > 22 || numbers[0] == 22 && numbers[1] >= 19
}

// Ask for the actual Node version (an Electron release number is ambiguous).
// Neither inherited loader hooks nor credentials belong in a version probe.
func probeHost(ctx context.Context, binary string, electron bool) (string, error) {
	expression := "process.versions.node"
	if electron {
		expression = "process.versions.electron && process.versions.node"
	}
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, binary, "-p", expression))
	cmd.Dir = filepath.Dir(binary)
	cmd.Env = (RuntimeStatus{Electron: electron}).Env(nil)
	cmd.WaitDelay = time.Second
	var output versionBuffer
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return output.buf.String(), nil
}

type versionBuffer struct{ buf bytes.Buffer }

func (b *versionBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 64 {
		return 0, errors.New("oversized Node version")
	}
	return b.buf.Write(p)
}

func readDesktop(root string) string {
	if !plainDir(filepath.Dir(root)) || !plainDir(root) {
		return ""
	}
	path := filepath.Join(root, desktopPathFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPathBytes ||
		runtime.GOOS != "windows" && info.Mode().Perm()&0o022 != 0 {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPathBytes+1))
	if err != nil || len(data) > maxPathBytes {
		return ""
	}
	return string(data)
}

// A failed hint write must not disable an otherwise usable Desktop host.
func rememberDesktop(root, path string) {
	if readDesktop(root) == path || prepareRoot(root) != nil {
		return
	}
	_ = atomicWrite(filepath.Join(root, desktopPathFile), func(w io.Writer) error {
		_, err := io.WriteString(w, path)
		return err
	})
}
