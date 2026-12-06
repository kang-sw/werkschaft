package wscomputeruse

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

type binaryKey struct {
	configured, path string
	size             int64
	mtime            time.Time
	mode             os.FileMode
}
type versionEntry struct {
	version string
	err     error
}

func assetName(goos, goarch string) string {
	s := "gotto-hando-" + goos + "-" + goarch
	if goos == "windows" {
		s += ".exe"
	}
	return s
}
func cachedPath(root string) string {
	return filepath.Join(root, "tools", "gotto-hando", PinnedVersion, assetName(runtime.GOOS, runtime.GOARCH))
}

// Resolve validates one chosen candidate: an invalid configured/cached binary
// is an actionable error, never silently replaced by a lower-priority binary.
// Every resolution stats its candidate; an unchanged candidate spawns nothing.
func (m *Manager) Resolve(ctx context.Context, binaryPath, cacheRoot string) (Binary, error) {
	m.init()
	m.resolveMu.Lock()
	defer m.resolveMu.Unlock()
	b := Binary{Path: binaryPath, Source: "configured"}
	if binaryPath != "" {
		if !filepath.IsAbs(binaryPath) {
			return b, fmt.Errorf("computer_use.gotto_hando_path must be absolute")
		}
	} else {
		b.Path = ""
		if cacheRoot != "" {
			p := cachedPath(cacheRoot)
			if _, err := os.Stat(p); err == nil {
				b.Path = p
				b.Source = "cache"
			} else if !os.IsNotExist(err) {
				return b, err
			}
		}
		if b.Path == "" {
			b.Source = "PATH"
			p, err := exec.LookPath("gotto-hando")
			if err != nil {
				return b, fmt.Errorf("gotto-hando not found; set computer_use.gotto_hando_path or install from Settings")
			}
			b.Path = p
		}
	}
	p, err := filepath.Abs(b.Path)
	if err != nil {
		return b, err
	}
	b.Path = p
	info, err := os.Stat(p)
	if err != nil {
		return b, fmt.Errorf("computer_use.gotto_hando_path %s: %w", p, err)
	}
	if !info.Mode().IsRegular() {
		return b, fmt.Errorf("gotto-hando binary must be a regular file: %s", p)
	}
	b.key = binaryKey{binaryPath, p, info.Size(), info.ModTime(), info.Mode()}
	m.mu.Lock()
	entry, ok := m.versions[b.key]
	m.mu.Unlock()
	if ok {
		b.Version = entry.version
		return b, entry.err
	}
	probeTimeout := m.probeTimeout
	if probeTimeout <= 0 {
		probeTimeout = 5 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out := m.execute(probeCtx, p, "", []string{"--version"})
	err = out.err
	if err == nil && probeCtx.Err() != nil {
		err = context.Cause(probeCtx)
	}
	if err == nil && out.code != 0 {
		err = fmt.Errorf("gotto-hando --version exited %d: %s", out.code, out.text)
	}
	if err == nil {
		b.Version, err = parseVersion(out.text)
	}
	// Transient cancellation must not poison subsequent resolutions.
	if ctx.Err() == nil && probeCtx.Err() == nil {
		m.mu.Lock()
		if len(m.versions) >= 32 {
			clear(m.versions)
		}
		m.versions[b.key] = versionEntry{b.Version, err}
		m.mu.Unlock()
	}
	return b, err
}
