package wsagent

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	ephemeralNamespacePrefix     = "ws-ephemeral-pool-"
	ephemeralNamespaceLockName   = "owner.lock"
	ephemeralNamespaceMarkerName = "owner.marker"
	ephemeralNamespaceTokenBytes = 16
)

// id is the device/volume and file index from the opened handle.
type ephemeralEntry struct {
	*os.File
	id string
}

type ephemeralNamespaceLease struct {
	lock  *ephemeralEntry
	dirID string
	token string
}

func (l *ephemeralNamespaceLease) release() {
	if l != nil && l.lock != nil {
		_ = l.lock.Close()
		l.lock = nil
	}
}

func effectiveEphemeralScratchRoot(root string) string {
	if root != "" {
		return root
	}
	return os.TempDir()
}

// Bind both identities so even a lock replaced before startup cannot authorize
// sweeping a live pool whose owner still holds the original lock.
func (l *ephemeralNamespaceLease) marker() string {
	return "ws-ephemeral-pool/v1 " + l.token + " " + l.dirID + " " + l.lock.id + "\n"
}

func createEphemeralNamespace(root string) (string, *ephemeralNamespaceLease, error) {
	var raw [ephemeralNamespaceTokenBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", nil, err
	}
	token := hex.EncodeToString(raw[:])
	path := filepath.Join(effectiveEphemeralScratchRoot(root), ephemeralNamespacePrefix+token)
	if err := os.Mkdir(path, 0o700); err != nil {
		return "", nil, err
	}
	lease, err := leaseEphemeralNamespace(path, token, true)
	if err != nil {
		return "", nil, err
	}
	return path, lease, nil
}

func leaseEphemeralNamespace(path, token string, create bool) (*ephemeralNamespaceLease, error) {
	dir, err := openEphemeralDir(path, false)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	lock, err := openEphemeralFile(dir, ephemeralNamespaceLockName, create)
	if err != nil {
		return nil, err
	}
	lease := &ephemeralNamespaceLease{lock: lock, dirID: dir.id, token: token}
	if !create && !lease.marked(dir) {
		lease.release()
		return nil, errors.New("ephemeral pool: invalid namespace marker")
	}
	if err := lockEphemeralFile(lock); err != nil {
		lease.release()
		return nil, err
	}
	if create {
		if err := lease.publish(dir); err != nil {
			lease.release()
			return nil, fmt.Errorf("ephemeral pool: publish namespace marker: %w", err)
		}
	}
	return lease, nil
}

func (l *ephemeralNamespaceLease) publish(dir *ephemeralEntry) error {
	f, err := openEphemeralFile(dir, ephemeralNamespaceMarkerName, true)
	if err != nil {
		return err
	}
	_, err = f.WriteString(l.marker())
	return errors.Join(err, f.Close())
}

func (l *ephemeralNamespaceLease) marked(dir *ephemeralEntry) bool {
	f, err := openEphemeralFile(dir, ephemeralNamespaceMarkerName, false)
	if err != nil {
		return false
	}
	defer f.Close()
	want := l.marker()
	data, err := io.ReadAll(io.LimitReader(f, int64(len(want)+1)))
	return err == nil && string(data) == want
}

func sweepStaleEphemeralNamespaces(root string) {
	root = effectiveEphemeralScratchRoot(root)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ephemeralNamespacePrefix) {
			sweepEphemeralNamespace(filepath.Join(root, entry.Name()))
		}
	}
}

func sweepEphemeralNamespace(path string) {
	token, ok := strings.CutPrefix(filepath.Base(path), ephemeralNamespacePrefix)
	if !ok || len(token) != 2*ephemeralNamespaceTokenBytes {
		return
	}
	if _, err := hex.DecodeString(token); err != nil || strings.ToLower(token) != token {
		return
	}
	lease, err := leaseEphemeralNamespace(path, token, false)
	if err == nil {
		lease.remove(path)
	}
}

// Recheck the exact marker and the paths under the held lock. A no-follow
// directory handle anchors deletion even if the namespace is renamed.
func (l *ephemeralNamespaceLease) owns(dir *ephemeralEntry) bool {
	if !l.marked(dir) {
		return false
	}
	lock, err := openEphemeralFile(dir, ephemeralNamespaceLockName, false)
	if err != nil {
		return false
	}
	defer lock.Close()
	current, err := openEphemeralDir(dir.Name(), false)
	if err != nil {
		return false
	}
	defer current.Close()
	return current.id == dir.id && lock.id == l.lock.id
}

func (l *ephemeralNamespaceLease) remove(path string) {
	if l == nil || l.lock == nil {
		return
	}
	defer l.release()
	if filepath.Base(path) != ephemeralNamespacePrefix+l.token {
		return
	}
	dir, err := openEphemeralDir(path, true)
	if err != nil {
		return
	}
	defer dir.Close()
	if dir.id != l.dirID {
		return
	}
	names, err := dir.Readdirnames(-1)
	// Require the published spelling even on case-insensitive filesystems.
	if err != nil || !slices.Contains(names, ephemeralNamespaceMarkerName) ||
		!slices.Contains(names, ephemeralNamespaceLockName) || !l.owns(dir) {
		return
	}
	// Leave both proofs intact for a later startup if payload cleanup fails.
	for _, name := range names {
		if name == ephemeralNamespaceLockName || name == ephemeralNamespaceMarkerName {
			continue
		}
		if err := removeEphemeralTree(dir, name); err != nil {
			return
		}
	}
	if !l.owns(dir) || removeEphemeralFile(dir, ephemeralNamespaceMarkerName) != nil ||
		removeEphemeralFile(dir, ephemeralNamespaceLockName) != nil {
		return
	}
	l.removeEmptyDir(dir)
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

// cleanupScratchNamespace retires the namespace after the last pool user exits.
func (p *EphemeralPool) cleanupScratchNamespace() {
	p.mu.Lock()
	ns := p.scratchNamespace
	lease := p.scratchLease
	p.scratchNamespace = ""
	p.scratchLease = nil
	p.mu.Unlock()
	lease.remove(ns)
}
