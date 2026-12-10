//go:build windows

package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
)

// replaceFile renames tmp over path. On Windows the replace fails with
// ERROR_ACCESS_DENIED or ERROR_SHARING_VIOLATION while any other handle holds
// path without FILE_SHARE_DELETE: the dashboard reading a conversation's
// record or snapshot, or an AV scanner inspecting the previous write. Those
// holds are brief, so retry with back-off for about two seconds before giving
// up. Mirrors wsconfig.replaceConfigFile.
func replaceFile(tmp, path string) error {
	deadline := time.Now().Add(2 * time.Second)
	backoff := 5 * time.Millisecond
	for {
		wsstate.CountFileIO("atomic_replace")
		err := os.Rename(tmp, path)
		if err == nil || !isTransientReplaceError(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(backoff)
		if backoff < 200*time.Millisecond {
			backoff *= 2
		}
	}
}

func isTransientReplaceError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == windows.ERROR_ACCESS_DENIED || errno == windows.ERROR_SHARING_VIOLATION
}

// readFile reads path, retrying like replaceFile while a concurrent replace
// briefly holds it: on Windows an open racing the rename fails with
// ERROR_SHARING_VIOLATION or ERROR_ACCESS_DENIED.
func readFile(path string) ([]byte, error) {
	deadline := time.Now().Add(2 * time.Second)
	backoff := 5 * time.Millisecond
	for {
		raw, err := wsstate.ReadFileOnce(path)
		if err == nil || !isTransientReplaceError(err) || time.Now().After(deadline) {
			return raw, err
		}
		time.Sleep(backoff)
		if backoff < 200*time.Millisecond {
			backoff *= 2
		}
	}
}

// permissionMissBudget bounds how long a permission read retries a
// not-found while its session directory still exists. A Windows open racing
// a rename-over can report ERROR_FILE_NOT_FOUND even though the destination
// is immediately republished; a genuinely omitted permission sidecar keeps
// the fast not-found result because the parent directory is absent or the
// budget expires.
const permissionMissBudget = 250 * time.Millisecond

func readPermissionFile(path string) ([]byte, error) {
	missDeadline := time.Now().Add(permissionMissBudget)
	backoff := 5 * time.Millisecond
	for {
		raw, err := readFile(path)
		if err == nil {
			return raw, nil
		}
		if !errors.Is(err, os.ErrNotExist) || time.Now().After(missDeadline) {
			return raw, err
		}
		if _, statErr := os.Stat(filepath.Dir(path)); statErr != nil {
			return raw, err
		}
		time.Sleep(backoff)
		if backoff < 200*time.Millisecond {
			backoff *= 2
		}
	}
}

// readRecordFile reads sessionDir's agent.json. Besides the transient
// errors readFile retries, an open racing a rename-over can report
// ERROR_FILE_NOT_FOUND, which a cross-process reader must not take for "no
// such session". The not-found retry runs only on that error path (the happy
// path touches nothing extra), only while the session directory still
// exists, and on a short budget so a record that is truly gone reads
// not-found promptly.
func readRecordFile(sessionDir string) ([]byte, error) {
	return readRecordRetrying(sessionDir, wsstate.ReadFileOnce, isTransientReplaceError, nil)
}
