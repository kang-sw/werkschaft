package wsfspipe

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type guardedVFS struct {
	inv *invocation
	dir string

	// Only stock AWK's command-local copy sets these. File getline must see
	// -1 before the command latches a guard denial. All resource failures and
	// cancellation still act immediately through the original invocation.
	guard            Guard
	deferGuardDenial bool
}

var _ VFS = (*guardedVFS)(nil)

func (v *guardedVFS) Dir() string { return v.dir }

// normalizeWindowsDrivePrefix converts shell /c/foo syntax to C:/foo. It
// deliberately does not touch separators or path segments, so shell glob
// backslash escapes and link/.. survive unchanged.
func normalizeWindowsDrivePrefix(path string) string {
	if len(path) >= 2 && path[0] == '/' && driveLetter(path[1]) &&
		(len(path) == 2 || path[2] == '/') {
		path = strings.ToUpper(path[1:2]) + ":" + path[2:]
		if len(path) == 2 {
			path += "/"
		}
	}
	return path
}

// normalizeWindowsPath accepts shell /c/foo as well as native drive paths.
// It is platform-independent for tests; callers apply it only on Windows,
// before absolute-path validation or joining. It never cleans link/.. .
func normalizeWindowsPath(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	path = normalizeWindowsDrivePrefix(path)
	if len(path) >= 2 && driveLetter(path[0]) && path[1] == ':' {
		path = strings.ToUpper(path[:1]) + path[1:]
	}
	return path
}

// NativePath keeps native Windows spelling and converts shell /c/foo syntax
// only on Windows. It does not clean link/.. or change native drive casing.
func NativePath(path string) string {
	if runtime.GOOS != "windows" {
		return path
	}
	return nativeWindowsPath(path)
}

// nativeWindowsPath keeps VFS cwd and relative operands in native spelling.
// Only shell drive syntax needs normalization; do not clean link/.. or change
// the drive casing of an already-native path.
func nativeWindowsPath(path string) string {
	if strings.HasPrefix(path, "/") {
		path = normalizeWindowsPath(path)
	}
	return strings.ReplaceAll(path, "/", "\\")
}

func driveLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func (v *guardedVFS) commandGuard() Guard {
	if v.guard != nil {
		return v.guard
	}
	return v.inv.guard
}

func (v *guardedVFS) guardDenied() error {
	if !v.deferGuardDenial {
		v.inv.Fail("")
	}
	return errGuardDenied
}

func (v *guardedVFS) absolute(raw string) (string, error) {
	if runtime.GOOS == "windows" {
		raw = NativePath(raw)
		// Drive-relative paths depend on process drive state and root-relative
		// paths depend on the host drive. Neither is a command-scoped path.
		if !filepath.IsAbs(raw) && (filepath.VolumeName(raw) != "" || strings.HasPrefix(raw, "\\")) {
			return "", fs.ErrInvalid
		}
	}
	if raw == "" || strings.IndexByte(raw, 0) >= 0 {
		return "", fs.ErrInvalid
	}
	if filepath.IsAbs(raw) {
		return raw, nil
	}
	// filepath.Join cleans links followed by '..', changing what the OS opens.
	separators := string(os.PathSeparator)
	if runtime.GOOS == "windows" {
		separators = "/\\"
	}
	return strings.TrimRight(v.dir, separators) + string(os.PathSeparator) + raw, nil
}

func (v *guardedVFS) checkPath(path string) error {
	i := v.inv
	if err := i.active(); err != nil {
		return err
	}
	i.callbacks.Lock()
	if err := i.ctx.Err(); err != nil {
		i.callbacks.Unlock()
		return err
	}
	err := v.commandGuard().CheckPath(path)
	i.callbacks.Unlock()
	if err != nil {
		return v.guardDenied()
	}
	if err := platformPathError(path); err != nil {
		i.Fail(reasonSpecialFile)
		return errSpecialFile
	}
	return i.active()
}

// openChecked checks before Stat (which follows symlinks), checks the opened
// handle, and never hands out an unverified handle or host error text.
func (v *guardedVFS) openChecked(path string) (*os.File, fs.FileInfo, string, error) {
	i := v.inv
	if err := v.checkPath(path); err != nil {
		return nil, nil, "", err
	}
	if err := i.reserveHandle(); err != nil {
		return nil, nil, "", err
	}
	before, err := os.Stat(path)
	if err != nil {
		i.releaseReservation()
		return nil, nil, "", safeFSError(err)
	}
	if !before.Mode().IsRegular() && !before.IsDir() {
		i.releaseReservation()
		i.Fail(reasonSpecialFile)
		return nil, nil, "", errSpecialFile
	}
	if err := i.active(); err != nil {
		i.releaseReservation()
		return nil, nil, "", err
	}
	f, err := openReadOnly(path)
	if err != nil {
		i.releaseReservation()
		return nil, nil, "", safeFSError(err)
	}
	if err := i.trackHandle(f); err != nil {
		return nil, nil, "", err
	}
	info, err := f.Stat()
	if err != nil {
		i.closeHandle(f)
		return nil, nil, "", safeFSError(err)
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		i.closeHandle(f)
		i.Fail(reasonSpecialFile)
		return nil, nil, "", errSpecialFile
	}
	i.callbacks.Lock()
	if err := i.ctx.Err(); err != nil {
		i.callbacks.Unlock()
		i.closeHandle(f)
		return nil, nil, "", err
	}
	opened, err := v.commandGuard().CheckOpened(f, info)
	i.callbacks.Unlock()
	if err != nil {
		i.closeHandle(f)
		return nil, nil, "", v.guardDenied()
	}
	if err := i.active(); err != nil {
		i.closeHandle(f)
		return nil, nil, "", err
	}
	return f, info, opened, nil
}

func safeFSError(err error) error {
	for _, known := range []error{fs.ErrNotExist, fs.ErrPermission, fs.ErrExist, fs.ErrInvalid, os.ErrClosed, io.EOF} {
		if errors.Is(err, known) {
			return known
		}
	}
	return errors.New("filesystem operation failed")
}

func (v *guardedVFS) Open(raw string) (io.ReadCloser, error) {
	path, err := v.absolute(raw)
	if err != nil {
		return nil, err
	}
	f, info, _, err := v.openChecked(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		v.inv.closeHandle(f)
		return nil, fs.ErrInvalid
	}
	return &meteredReader{inv: v.inv, file: f}, nil
}

func (v *guardedVFS) Stat(raw string) (fs.FileInfo, error) {
	path, err := v.absolute(raw)
	if err != nil {
		return nil, err
	}
	f, info, _, err := v.openChecked(path)
	if err != nil {
		return nil, err
	}
	defer v.inv.closeHandle(f)
	return info, nil
}

func (v *guardedVFS) ReadDir(raw string) ([]Entry, error) {
	path, err := v.absolute(raw)
	if err != nil {
		return nil, err
	}
	f, info, opened, err := v.openChecked(path)
	if err != nil {
		return nil, err
	}
	defer v.inv.closeHandle(f)
	if !info.IsDir() {
		return nil, fs.ErrInvalid
	}
	var entries []Entry
	for {
		if err := v.inv.active(); err != nil {
			return nil, err
		}
		batch, readErr := f.ReadDir(64)
		for _, entry := range batch {
			// Charge every encountered entry, including hidden entries, so a
			// huge protected directory cannot consume unbounded scan work.
			if err := v.inv.chargeDirectory(len(entry.Name()) + 64); err != nil {
				return nil, err
			}
			v.inv.callbacks.Lock()
			if err := v.inv.ctx.Err(); err != nil {
				v.inv.callbacks.Unlock()
				return nil, err
			}
			hide := v.inv.guard.HideEntry(path, opened, entry)
			v.inv.callbacks.Unlock()
			if !hide {
				entries = append(entries, Entry{Name: entry.Name(), Type: entry.Type()})
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				return nil, safeFSError(readErr)
			}
			break
		}
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].Name < entries[b].Name })
	if err := v.inv.active(); err != nil {
		return nil, err
	}
	return entries, nil
}

// changeDir verifies a directory before deriving a new immutable command cwd.
// The original VFS and all other stages keep their own cwd and shared budgets.
func changeDir(vfs VFS, raw string) (VFS, error) {
	v, ok := vfs.(*guardedVFS)
	if !ok || v == nil {
		return nil, errors.New("unsupported pipeline filesystem")
	}
	path, err := v.absolute(raw)
	if err != nil {
		return nil, err
	}
	f, info, _, err := v.openChecked(path)
	if err != nil {
		return nil, err
	}
	defer v.inv.closeHandle(f)
	if !info.IsDir() {
		return nil, fs.ErrInvalid
	}
	return &guardedVFS{inv: v.inv, dir: path}, nil
}

func (i *invocation) chargeDirectory(n int) error {
	if err := i.active(); err != nil {
		return err
	}
	i.inputMu.Lock()
	overflow := n > MaxInput-i.dirBytes
	if !overflow {
		i.dirBytes += n
	}
	i.inputMu.Unlock()
	if overflow {
		i.Fail(reasonInputLimit)
		return errInputLimit
	}
	return nil
}

type meteredReader struct {
	inv      *invocation
	file     *os.File
	once     sync.Once
	closeErr error
}

func (r *meteredReader) Close() error {
	r.once.Do(func() { r.closeErr = r.inv.closeHandle(r.file) })
	return r.closeErr
}

func (r *meteredReader) Read(p []byte) (int, error) {
	i := r.inv
	if err := i.active(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	// Serialize reads, including the final-byte probe, across all stages.
	i.inputMu.Lock()
	if err := i.active(); err != nil {
		i.inputMu.Unlock()
		return 0, err
	}
	room := MaxInput - i.input
	if room == 0 {
		// Exact-budget inputs succeed. Probe at most one byte to distinguish
		// EOF from overflow; this byte is never returned to the interpreter.
		var probe [1]byte
		n, err := r.file.Read(probe[:])
		i.inputMu.Unlock()
		if n > 0 {
			i.Fail(reasonInputLimit)
			return 0, errInputLimit
		}
		if err != nil {
			return 0, safeFSError(err)
		}
		return 0, nil
	}
	n, err := r.file.Read(p[:min(len(p), room)])
	i.input += n
	i.inputMu.Unlock()
	if err != nil {
		err = safeFSError(err)
	}
	return n, err
}
