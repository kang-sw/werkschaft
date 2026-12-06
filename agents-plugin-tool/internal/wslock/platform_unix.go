//go:build darwin || linux

package wslock

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
)

var (
	bootOnce   sync.Once
	bootCached string
	nsCached   uint64
	bootErr    error
)

func bootIdentity() (string, uint64, error) {
	bootOnce.Do(func() {
		bootCached, nsCached, bootErr = readBootIdentity()
	})
	return bootCached, nsCached, bootErr
}

// sanitizeBootID produces a compact lowercase alphanumeric token safe for
// underscore-delimited protocol filenames.
func sanitizeBootID(raw string) (string, error) {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	cleaned = strings.ReplaceAll(cleaned, "-", "")
	if cleaned == "" {
		return "", errors.New("wslock: empty boot identity")
	}
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z')) {
			return "", fmt.Errorf("wslock: invalid boot identity %q", raw)
		}
	}
	return cleaned, nil
}

// currentUser is injectable so both anchored paths fail closed on lookup errors.
var currentUser = user.Current

func anchoredHome() (string, error) {
	u, err := currentUser()
	if err != nil {
		return "", fmt.Errorf("wslock: resolve OS user home: %w", err)
	}
	if u == nil || u.HomeDir == "" {
		return "", errors.New("wslock: empty OS user home")
	}
	return u.HomeDir, nil
}

func defaultRoot() (string, error) {
	home, err := anchoredHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ws", "locks"), nil
}

func openReadFile(path string) (*os.File, error) {
	return os.Open(path)
}

func createPublication(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// publishFile atomically renames the open temporary file to target. On Unix
// the open descriptor stays bound to the moved inode for subsequent heartbeats.
func publishFile(file *os.File, target string) error {
	if file == nil {
		return errors.New("wslock: nil publication file")
	}
	return os.Rename(file.Name(), target)
}

func localFilesystem(path string) error {
	if path == "" {
		return errors.New("wslock: empty path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	existing, err := nearestExistingPath(abs)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return err
	}
	// Preserve the uncreated suffix (if any) when checking cloud-sync paths.
	rel, relErr := filepath.Rel(existing, abs)
	fullResolved := resolved
	if relErr == nil && rel != "." && rel != "" {
		fullResolved = filepath.Join(resolved, rel)
	}
	if isCloudSyncPath(abs) || isCloudSyncPath(fullResolved) {
		return fmt.Errorf("wslock: refusing cloud-synced path %q", path)
	}
	return localFilesystemStat(resolved, fullResolved)
}

func nearestExistingPath(abs string) (string, error) {
	cur := filepath.Clean(abs)
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			return cur, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		cur = parent
	}
}

// isCloudSyncPath rejects known user-space cloud-sync directories that sit on
// top of a local filesystem (APFS/ext4) yet replicate asynchronously.
func isCloudSyncPath(path string) bool {
	cleaned := strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	if strings.Contains(cleaned, "/library/cloudstorage/") || strings.HasSuffix(cleaned, "/library/cloudstorage") {
		return true
	}
	if strings.Contains(cleaned, "/library/mobile documents/") || strings.HasSuffix(cleaned, "/library/mobile documents") {
		return true
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == "onedrive" || strings.HasPrefix(seg, "onedrive - ") || strings.HasPrefix(seg, "onedrive-") {
			return true
		}
	}
	return false
}
