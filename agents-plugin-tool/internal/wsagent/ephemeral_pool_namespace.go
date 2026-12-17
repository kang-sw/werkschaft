package wsagent

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ephemeralNamespacePrefix names a per-pool scratch namespace under the
	// pool's ScratchRoot. Legacy ws-ephemeral-cwd-* and ws-ephemeral-state-*
	// directories live at the root and are never swept.
	ephemeralNamespacePrefix = "ws-ephemeral-pool-"
	// ephemeralNamespaceLockName is the OS lease lock file held for the pool's
	// lifetime. It is opened without creation when sweeping siblings.
	ephemeralNamespaceLockName = "owner.lock"
	// ephemeralNamespaceMarkerName is the unique ownership marker published
	// only after the owner holds the OS lock.
	ephemeralNamespaceMarkerName = "owner.marker"
	ephemeralNamespaceMarkerMax  = 256
)

// ephemeralNamespaceLease is the pool's held namespace lock plus its unique
// ownership token. The lock is held while the namespace is removed.
type ephemeralNamespaceLease struct {
	lock  *ephemeralFileLock
	token string
}

func (l *ephemeralNamespaceLease) release() {
	if l == nil || l.lock == nil {
		return
	}
	l.lock.release()
	l.lock = nil
}

func effectiveEphemeralScratchRoot(root string) string {
	if root != "" {
		return root
	}
	return os.TempDir()
}

func newEphemeralNamespaceToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// createEphemeralNamespace creates a private random namespace, acquires its OS
// lock, and only then publishes the unique ownership marker.
func createEphemeralNamespace(root string) (string, *ephemeralNamespaceLease, error) {
	dir, err := os.MkdirTemp(effectiveEphemeralScratchRoot(root), ephemeralNamespacePrefix+"*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }

	lockPath := filepath.Join(dir, ephemeralNamespaceLockName)
	lock, ok, err := tryLockEphemeralFile(lockPath, true)
	if err != nil || !ok {
		if err == nil {
			err = errors.New("ephemeral pool: namespace lock unavailable")
		}
		cleanup()
		return "", nil, err
	}
	token, err := newEphemeralNamespaceToken()
	if err != nil {
		cleanup()
		lock.release()
		return "", nil, err
	}
	markerPath := filepath.Join(dir, ephemeralNamespaceMarkerName)
	if err := writeEphemeralMarker(markerPath, token); err != nil {
		cleanup()
		lock.release()
		return "", nil, err
	}
	return dir, &ephemeralNamespaceLease{lock: lock, token: token}, nil
}

func writeEphemeralMarker(path, token string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("ephemeral pool: publish namespace marker: %w", err)
	}
	if _, err := io.WriteString(f, token+"\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("ephemeral pool: publish namespace marker: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("ephemeral pool: publish namespace marker: %w", err)
	}
	return nil
}

func isNormalDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeType == os.ModeDir
}

func isNormalRegularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeType == 0
}

// readEphemeralMarker reads a bounded non-empty ownership marker from a
// regular, non-symlink file.
func readEphemeralMarker(path string) (string, bool) {
	f, err := openEphemeralRegularFileRead(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, ephemeralNamespaceMarkerMax+1))
	if err != nil || len(data) == 0 || len(data) > ephemeralNamespaceMarkerMax {
		return "", false
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", false
	}
	return token, true
}

// sweepStaleEphemeralNamespaces removes sibling owned namespaces only when
// their OS lock is conclusively acquired. Unmarked, legacy, symlinked, and
// non-normal entries are skipped, and no lock or marker file is created.
func sweepStaleEphemeralNamespaces(root string) {
	root = effectiveEphemeralScratchRoot(root)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, ephemeralNamespacePrefix) {
			continue
		}
		sweepEphemeralNamespace(filepath.Join(root, name))
	}
}

func sweepEphemeralNamespace(dirPath string) {
	if !isNormalDirectory(dirPath) {
		return
	}
	lockPath := filepath.Join(dirPath, ephemeralNamespaceLockName)
	markerPath := filepath.Join(dirPath, ephemeralNamespaceMarkerName)
	if !isNormalRegularFile(lockPath) {
		return
	}
	if _, ok := readEphemeralMarker(markerPath); !ok {
		return
	}
	lock, ok, err := tryLockEphemeralFile(lockPath, false)
	if err != nil || !ok {
		return
	}
	defer lock.release()

	// Revalidate after acquiring the lock: a concurrent owner must never lose
	// its namespace, and a replaced/symlinked path must not be deleted.
	if !isNormalDirectory(dirPath) || !isNormalRegularFile(lockPath) {
		return
	}
	if _, ok := readEphemeralMarker(markerPath); !ok {
		return
	}
	_ = os.RemoveAll(dirPath)
}

// ensureScratchNamespaceLocked returns the pool's namespace, creating and
// leasing it lazily on first scratch or state-directory need. p.mu must be held.
func (p *EphemeralPool) ensureScratchNamespaceLocked() (string, error) {
	if p.scratchNamespace != "" {
		return p.scratchNamespace, nil
	}
	ns, lease, err := createEphemeralNamespace(p.scratchRoot)
	if err != nil {
		return "", fmt.Errorf("ephemeral pool: create scratch namespace: %w", err)
	}
	p.scratchNamespace = ns
	p.scratchLease = lease
	return ns, nil
}

func (p *EphemeralPool) ensureScratchNamespace() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ensureScratchNamespaceLocked()
}

// cleanupScratchNamespace removes the namespace while its lock is still held,
// then releases the lease. It is a no-op when no namespace was created.
func (p *EphemeralPool) cleanupScratchNamespace() {
	p.mu.Lock()
	ns := p.scratchNamespace
	lease := p.scratchLease
	p.scratchNamespace = ""
	p.scratchLease = nil
	p.mu.Unlock()
	if ns == "" {
		lease.release()
		return
	}
	_ = os.RemoveAll(ns)
	lease.release()
}
