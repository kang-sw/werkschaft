// mcp_config_file.go creates private per-launch temporary MCP config files
// under a daemon-scoped private subdirectory, tracks idempotent unlink cleanup,
// and sweeps orphaned files from earlier runner instances at startup.
package wsagent

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsprivfile"
)

const (
	mcpConfigTempDirName = "mcp-config-tmp"
	mcpConfigFilePrefix  = "mcp-cfg-"
	mcpConfigFileSuffix  = ".json"
)

func mcpConfigTempDir(baseDir string) string {
	if strings.TrimSpace(baseDir) == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(baseDir), mcpConfigTempDirName)
}

func formatMCPConfigFileName(instance, randHex string) string {
	tag := sanitizeMCPConfigInstanceTag(instance)
	if tag == "" {
		tag = "direct"
	}
	return mcpConfigFilePrefix + tag + "-" + randHex + mcpConfigFileSuffix
}

func sanitizeMCPConfigInstanceTag(instance string) string {
	if instance == "" {
		return ""
	}
	for i := 0; i < len(instance); i++ {
		c := instance[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return ""
		}
	}
	return instance
}

func isMCPConfigTempFileName(name string) bool {
	if !strings.HasPrefix(name, mcpConfigFilePrefix) || !strings.HasSuffix(name, mcpConfigFileSuffix) {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	return len(name) > len(mcpConfigFilePrefix)+len(mcpConfigFileSuffix)
}

// mcpConfigFileHandle owns one temporary MCP config file and provides
// mutex-guarded, idempotent unlink cleanup with retry on transient errors.
type mcpConfigFileHandle struct {
	path   string
	log    io.Writer
	remove func(string) error

	mu      sync.Mutex
	removed bool
}

// Cleanup removes the temporary config file. It only marks the handle removed
// when removal succeeds or the file is already gone (os.ErrNotExist); transient
// errors emit a token-free diagnostic so subsequent lifecycle hooks retry.
func (h *mcpConfigFileHandle) Cleanup(trigger string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.removed || h.path == "" {
		return
	}
	rm := h.remove
	if rm == nil {
		rm = os.Remove
	}
	err := rm(h.path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		h.removed = true
		return
	}
	if h.log != nil {
		fmt.Fprintf(h.log, "agent mcp-config temp file cleanup (%s) failed for %s: %v\n", trigger, filepath.Base(h.path), err)
	}
}

// ensurePrivateMCPConfigDir resolves the parent directory (the daemon state
// directory, which may be relocated through a symlink or junction), creates
// dir beneath it with owner-only permissions/DACL when missing, and verifies
// symlink, ownership, and permission/DACL invariants on dir itself. It returns
// dir anchored at the resolved parent. Any violation fails closed.
func ensurePrivateMCPConfigDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", errors.New("private mcp-config directory is empty")
	}
	dir = filepath.Clean(dir)
	base := filepath.Base(dir)
	if dir == "." || base == "." || base == string(filepath.Separator) {
		return "", errors.New("private mcp-config directory is empty")
	}
	parent := filepath.Dir(dir)
	if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) {
		if mkErr := os.MkdirAll(parent, 0o700); mkErr != nil {
			return "", fmt.Errorf("create private mcp-config parent directory: %w", mkErr)
		}
	} else if err != nil {
		return "", fmt.Errorf("inspect private mcp-config parent directory: %w", err)
	}
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", fmt.Errorf("resolve private mcp-config parent directory: %w", err)
	}
	pInfo, err := os.Stat(resolvedParent)
	if err != nil {
		return "", fmt.Errorf("inspect private mcp-config parent directory: %w", err)
	}
	if !pInfo.IsDir() {
		return "", errors.New("mcp-config parent path is not a directory")
	}

	resolvedDir := filepath.Join(resolvedParent, base)
	_, err = os.Lstat(resolvedDir)
	if errors.Is(err, os.ErrNotExist) {
		if mkErr := createPrivateMCPConfigDir(resolvedDir); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
			return "", fmt.Errorf("create private mcp-config directory: %w", mkErr)
		}
	} else if err != nil {
		return "", fmt.Errorf("inspect private mcp-config directory: %w", err)
	}
	if err := verifyPrivateMCPConfigDir(resolvedDir); err != nil {
		return "", err
	}
	return resolvedDir, nil
}

// writePrivateMCPConfigFile atomically creates an owner-only temporary MCP
// config file under dir, verifies private permissions/DACL before writing any
// sensitive bytes, and returns a cleanup handle. All errors are token-free.
func writePrivateMCPConfigFile(dir, instance string, data []byte, log io.Writer) (*mcpConfigFileHandle, error) {
	resolvedDir, err := ensurePrivateMCPConfigDir(dir)
	if err != nil {
		return nil, err
	}
	var (
		f    *os.File
		path string
	)
	for range 3 {
		var buf [16]byte
		if _, err = rand.Read(buf[:]); err != nil {
			return nil, fmt.Errorf("generate private mcp-config filename: %w", err)
		}
		path = filepath.Join(resolvedDir, formatMCPConfigFileName(instance, hex.EncodeToString(buf[:])))
		f, err = wsprivfile.CreateExclusive(path)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		break
	}
	if err != nil {
		return nil, fmt.Errorf("create private mcp-config file: %w", err)
	}
	fail := func(cause error) (*mcpConfigFileHandle, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, cause
	}
	if err := verifyPrivateMCPConfigFileBeforeWrite(f, path); err != nil {
		return fail(err)
	}
	if _, err := f.Write(data); err != nil {
		return fail(fmt.Errorf("write private mcp-config file: %w", err))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("close private mcp-config file: %w", err)
	}
	return &mcpConfigFileHandle{path: path, log: log}, nil
}

// sweepOrphanMCPConfigFiles removes leftover temporary MCP config files from
// runnerDir's private subdirectory while preserving any file tagged with
// currentInstance (so concurrent fresh launches during startup are untouched).
func sweepOrphanMCPConfigFiles(runnerDir, currentInstance string, log io.Writer) {
	if strings.TrimSpace(runnerDir) == "" {
		return
	}
	parent := filepath.Clean(runnerDir)
	skipped := func(what string, err error) {
		if log != nil {
			fmt.Fprintf(log, "agent mcp-config orphan sweep skipped: inspect %s: %v\n", what, err)
		}
	}
	if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) {
		return
	} else if err != nil {
		skipped("parent directory", err)
		return
	}
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		if log != nil {
			fmt.Fprintf(log, "agent mcp-config orphan sweep refused: resolve parent directory: %v\n", err)
		}
		return
	}
	if pInfo, err := os.Stat(resolvedParent); err != nil || !pInfo.IsDir() {
		if log != nil {
			fmt.Fprintf(log, "agent mcp-config orphan sweep refused: unsafe parent directory\n")
		}
		return
	}
	dir := filepath.Join(resolvedParent, mcpConfigTempDirName)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return
	} else if err != nil {
		skipped("directory", err)
		return
	}
	if err := verifyPrivateMCPConfigDir(dir); err != nil {
		if log != nil {
			fmt.Fprintf(log, "agent mcp-config orphan sweep refused: %v\n", err)
		}
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if log != nil {
			fmt.Fprintf(log, "agent mcp-config orphan sweep failed to read directory: %v\n", err)
		}
		return
	}
	keepPrefix := ""
	if tag := sanitizeMCPConfigInstanceTag(currentInstance); tag != "" {
		keepPrefix = mcpConfigFilePrefix + tag + "-"
	}
	for _, entry := range entries {
		name := entry.Name()
		if !isMCPConfigTempFileName(name) {
			continue
		}
		if keepPrefix != "" && strings.HasPrefix(name, keepPrefix) {
			continue
		}
		path := filepath.Join(dir, name)
		fi, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if isMCPConfigLink(fi) || !fi.Mode().IsRegular() {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) && log != nil {
			fmt.Fprintf(log, "agent mcp-config orphan sweep failed for %s: %v\n", name, err)
		}
	}
}
