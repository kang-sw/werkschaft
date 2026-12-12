//go:build darwin || linux

package wslock

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// resolveAnchorPath is LookPath with an explicit environment and working
// directory. It never temporarily changes the multithreaded holder's globals.
func resolveAnchorPath(name, dir string, env []string) (string, error) {
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	absolute := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	find := func(p string) error {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			return syscall.EISDIR
		}
		err = unix.Faccessat(unix.AT_FDCWD, p, unix.X_OK, unix.AT_EACCESS)
		if err == nil || (err != syscall.ENOSYS && err != syscall.EPERM) {
			return err
		}
		if st.Mode()&0111 != 0 {
			return nil
		}
		return syscall.EACCES
	}
	if strings.Contains(name, "/") {
		p := absolute(name)
		if err := find(p); err != nil {
			// Stat ran relative to the supplied Dir, but LookPath reports the
			// caller's spelling in its PathError rather than the absolute probe.
			if pe, ok := err.(*os.PathError); ok {
				copied := *pe
				copied.Path = name
				err = &copied
			}
			return "", &exec.Error{Name: name, Err: err}
		}
		return name, nil
	}
	for _, d := range filepath.SplitList(anchorEnv(env, "PATH")) {
		if d == "" {
			d = "."
		}
		candidate := filepath.Join(d, name)
		if find(absolute(candidate)) == nil {
			if !filepath.IsAbs(candidate) {
				return candidate, &exec.Error{Name: name, Err: exec.ErrDot}
			}
			return candidate, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func anchorProcessNice(pid int) (int, error) {
	raw, err := unix.Getpriority(unix.PRIO_PROCESS, pid)
	if err != nil {
		return 0, err
	}
	return anchorSignedNice(raw), nil
}
