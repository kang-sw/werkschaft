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
	desktopBinaryEnv = "WS_DESKTOP_ELECTRON_BINARY"
	desktopPathFile  = "electron-path"
	maxPathBytes     = 32 << 10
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

func (m *Manager) selectHost(root string) bool {
	desktop := os.Getenv(desktopBinaryEnv)
	if desktop != "" && m.validateHost(desktop, true) {
		rememberDesktop(root, desktop)
		return true
	}
	if path := readDesktop(root); path != "" && path != desktop && m.validateHost(path, true) {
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

func (m *Manager) validateHost(path string, electron bool) bool {
	if !filepath.IsAbs(path) || len(path) > maxPathBytes || strings.ContainsAny(path, "\r\n\x00") {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
		return false
	}
	if m.host.path == path && m.host.electron == electron && sameFile(m.host.info, info) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	version, err := m.opts.Probe(ctx, path, electron)
	if err != nil || ctx.Err() != nil || !supportedNode(version) {
		return false
	}
	after, err := os.Stat(path)
	if err != nil || !sameFile(info, after) {
		return false
	}
	m.host = validatedHost{path: path, electron: electron, info: after}
	return true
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
