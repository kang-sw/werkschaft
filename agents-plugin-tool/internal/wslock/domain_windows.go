//go:build windows

package wslock

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	jobObjectQuery     = 0x0004
	jobObjectTerminate = 0x0008

	// NT FILE_INFORMATION_CLASS values for NtSetInformationFile.
	fileRenameInformationExClass = 65

	// Cloud Files API constants (CldApi.dll).
	cfSyncRootInfoBasic    = 0
	hresultInsufficientBuf = uintptr(0x8007007A)

	// Cloud / network reparse tags.
	ioReparseTagCloudMask       = 0xFFFF0000
	ioReparseTagCloudPrefix     = 0x90000000
	ioReparseTagOneDrive        = 0x80000021
	ioReparseTagFilePlaceholder = 0x80000015
	ioReparseTagNFS             = 0x80000014

	// Directory listing buffer size (64 KiB, matches Go stdlib on Windows).
	dirListBufSize = 64 * 1024
)

var (
	modKernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	procCreateJobObjectW           = modKernel32.NewProc("CreateJobObjectW")
	procOpenJobObjectW             = modKernel32.NewProc("OpenJobObjectW")
	procQueryUnbiasedInterruptTime = modKernel32.NewProc("QueryUnbiasedInterruptTime")

	modNtdll            = windows.NewLazySystemDLL("ntdll.dll")
	procNtResumeProcess = modNtdll.NewProc("NtResumeProcess")

	modCldAPI                   = windows.NewLazySystemDLL("cldapi.dll")
	procCfGetSyncRootInfoByPath = modCldAPI.NewProc("CfGetSyncRootInfoByPath")

	processStartTime = time.Now()

	dirBufPool = sync.Pool{
		New: func() any {
			buf := make([]byte, dirListBufSize)
			return &buf
		},
	}
)

// initializeSupervisor is a no-op on Windows: startDomain creates the
// supervisor suspended and assigns it to the named Job Object before resuming.
func initializeSupervisor() error {
	return nil
}

// gateScans returns 1 on Windows; NTFS directory enumeration does not require
// Darwin's double-scan mitigation.
func gateScans() int {
	return 1
}

// createPublication opens a brand-new staging file with DELETE access and full
// sharing so publishFile can atomically rename via the held handle without
// closing it, while peer openReadFile and G1/G2/G3 unlinks remain conflict-free.
func createPublication(path string) (*os.File, error) {
	namePtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	const (
		access    = windows.GENERIC_READ | windows.GENERIC_WRITE | windows.DELETE
		shareMode = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	)
	h, err := windows.CreateFile(
		namePtr,
		access,
		shareMode,
		nil,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// ntFileRenameInformation matches Windows _FILE_RENAME_INFORMATION for both
// FileRenameInformationEx (class 65) and classic FileRenameInformation (class 10).
// On little-endian Windows, Flags=1 sets ReplaceIfExists=TRUE in byte 0.
type ntFileRenameInformation struct {
	Flags          uint32
	RootDirectory  windows.Handle
	FileNameLength uint32
	FileName       [1]uint16
}

type ntSetInfoFn func(handle windows.Handle, iosb *windows.IO_STATUS_BLOCK, buf *byte, length uint32, class uint32) error

// publishFile atomically renames the already-open staging file into target via
// handle-relative FileRenameInformationEx (class 65) with POSIX semantics,
// falling back to classic FileRenameInformation (class 10) on older Windows
// builds or filesystems that report the extended class unsupported. The source
// handle is never closed prior to rename.
func publishFile(file *os.File, target string) error {
	if file == nil {
		return errors.New("wslock: nil publication file")
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	dirPath := filepath.Dir(absTarget)
	baseName := filepath.Base(absTarget)
	if !validTargetBaseName(baseName) {
		return &os.PathError{Op: "rename", Path: absTarget, Err: windows.ERROR_INVALID_NAME}
	}
	dirPtr, err := windows.UTF16PtrFromString(dirPath)
	if err != nil {
		return &os.PathError{Op: "open", Path: dirPath, Err: err}
	}
	const (
		dirAccess = windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES
		dirShare  = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	)
	dirHandle, err := windows.CreateFile(
		dirPtr,
		dirAccess,
		dirShare,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return &os.PathError{Op: "open", Path: dirPath, Err: err}
	}
	defer windows.CloseHandle(dirHandle)

	err = publishFileWith(windows.Handle(file.Fd()), dirHandle, baseName, absTarget, windows.NtSetInformationFile)
	runtime.KeepAlive(file)
	return err
}

func validTargetBaseName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `\/:`)
}

func isRenameExUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, windows.STATUS_INVALID_PARAMETER) ||
		errors.Is(err, windows.STATUS_NOT_SUPPORTED) ||
		errors.Is(err, windows.STATUS_INVALID_INFO_CLASS)
}

func publishFileWith(fileHandle, dirHandle windows.Handle, baseName, targetPath string, setInfo ntSetInfoFn) error {
	name16, err := windows.UTF16FromString(baseName)
	if err != nil {
		return &os.PathError{Op: "rename", Path: targetPath, Err: err}
	}
	headerSize := int(unsafe.Offsetof(ntFileRenameInformation{}.FileName))
	buf := make([]byte, headerSize+len(name16)*2)
	info := (*ntFileRenameInformation)(unsafe.Pointer(&buf[0]))
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.RootDirectory = dirHandle
	info.FileNameLength = uint32((len(name16) - 1) * 2)
	copy(unsafe.Slice(&info.FileName[0], len(name16)), name16)

	var iosb windows.IO_STATUS_BLOCK
	err = setInfo(fileHandle, &iosb, &buf[0], uint32(len(buf)), fileRenameInformationExClass)
	if err != nil && isRenameExUnsupported(err) {
		// Server 2016 / pre-RS1 fallback: classic class-10 FileRenameInformation.
		info.Flags = 1 // ReplaceIfExists = TRUE
		iosb = windows.IO_STATUS_BLOCK{}
		err = setInfo(fileHandle, &iosb, &buf[0], uint32(len(buf)), windows.FileRenameInformation)
	}
	runtime.KeepAlive(buf)
	if code, ok := err.(windows.NTStatus); ok {
		err = code.Errno()
	}
	if err != nil {
		return &os.PathError{Op: "rename", Path: targetPath, Err: err}
	}
	return nil
}

// touchFile updates the published record's mtime through the already-held
// handle with zero path lookups or opens.
func touchFile(file *os.File) error {
	if file == nil {
		return errors.New("wslock: nil file")
	}
	var ft windows.Filetime
	if windows.LoadGetSystemTimePreciseAsFileTime() == nil {
		windows.GetSystemTimePreciseAsFileTime(&ft)
	} else {
		windows.GetSystemTimeAsFileTime(&ft)
	}
	err := windows.SetFileTime(windows.Handle(file.Fd()), nil, nil, &ft)
	runtime.KeepAlive(file)
	if err != nil {
		return &os.PathError{Op: "chtimes", Path: file.Name(), Err: err}
	}
	return nil
}

// fileFullDirInfo matches Windows FILE_FULL_DIR_INFO.
type fileFullDirInfo struct {
	NextEntryOffset uint32
	FileIndex       uint32
	CreationTime    windows.Filetime
	LastAccessTime  windows.Filetime
	LastWriteTime   windows.Filetime
	ChangeTime      windows.Filetime
	EndOfFile       uint64
	AllocationSize  uint64
	FileAttributes  uint32
	FileNameLength  uint32
	EaSize          uint32
	FileName        [1]uint16
}

// directoryNames performs a fresh filename-only enumeration of the held
// directory handle using a 64 KiB buffer and FileFullDirectoryRestartInfo so
// repeated scans on the same *os.File always restart cleanly from entry 0.
func directoryNames(file *os.File) ([]string, error) {
	if file == nil {
		return nil, errors.New("wslock: nil directory handle")
	}
	bufPtr := dirBufPool.Get().(*[]byte)
	defer dirBufPool.Put(bufPtr)
	buf := *bufPtr

	handle := windows.Handle(file.Fd())
	class := uint32(windows.FileFullDirectoryRestartInfo)
	var names []string

	for {
		err := windows.GetFileInformationByHandleEx(handle, class, &buf[0], uint32(len(buf)))
		runtime.KeepAlive(file)
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && class == windows.FileFullDirectoryRestartInfo {
				break
			}
			return nil, &os.PathError{Op: "readdir", Path: file.Name(), Err: err}
		}
		class = windows.FileFullDirectoryInfo

		names, err = parseFullDirInfoBuffer(buf, names)
		if err != nil {
			return nil, &os.PathError{Op: "readdir", Path: file.Name(), Err: err}
		}
	}
	return names, nil
}

func parseFullDirInfoBuffer(buf []byte, dst []string) ([]string, error) {
	headerSize := int(unsafe.Offsetof(fileFullDirInfo{}.FileName))
	offset := 0
	for {
		if offset < 0 || offset+headerSize > len(buf) {
			return nil, errors.New("truncated directory entry header")
		}
		info := (*fileFullDirInfo)(unsafe.Pointer(&buf[offset]))
		nameBytes := int(info.FileNameLength)
		if nameBytes < 0 || nameBytes%2 != 0 || offset+headerSize+nameBytes > len(buf) {
			return nil, errors.New("invalid directory entry name length")
		}
		if nameBytes > 0 {
			u16 := unsafe.Slice(&info.FileName[0], nameBytes/2)
			if !(len(u16) == 1 && u16[0] == '.') && !(len(u16) == 2 && u16[0] == '.' && u16[1] == '.') {
				dst = append(dst, windows.UTF16ToString(u16))
			}
		}
		if info.NextEntryOffset == 0 {
			break
		}
		next := offset + int(info.NextEntryOffset)
		if next <= offset || next >= len(buf) {
			return nil, errors.New("invalid directory entry offset")
		}
		offset = next
	}
	return dst, nil
}

// monotonicNow returns awake-only monotonic time via QueryUnbiasedInterruptTime
// (excludes system sleep and hibernate).
func monotonicNow() time.Duration {
	var ticks100ns uint64
	ret, _, _ := procQueryUnbiasedInterruptTime.Call(uintptr(unsafe.Pointer(&ticks100ns)))
	if ret != 0 {
		const maxTicks = uint64(math.MaxInt64 / 100)
		if ticks100ns > maxTicks {
			ticks100ns %= maxTicks
		}
		return time.Duration(ticks100ns) * 100 * time.Nanosecond
	}
	return time.Since(processStartTime)
}

// systemBootEnvironmentInformation matches SYSTEM_BOOT_ENVIRONMENT_INFORMATION.
type systemBootEnvironmentInformation struct {
	BootIdentifier windows.GUID
	FirmwareType   uint32
	_              uint32
	BootFlags      uint64
}

// systemTimeOfDayInformation matches SYSTEM_TIMEOFDAY_INFORMATION.
type systemTimeOfDayInformation struct {
	BootTime      int64
	CurrentTime   int64
	TimeZoneBias  int64
	TimeZoneID    uint32
	Reserved      uint32
	BootTimeBias  uint64
	SleepTimeBias uint64
}

// bootIdentity returns a per-boot identifier without underscores (matching
// parseEntry's delimiter) and the OS PID namespace (0 on Windows).
func bootIdentity() (string, uint64, error) {
	var bootEnv systemBootEnvironmentInformation
	var retLen uint32
	if err := windows.NtQuerySystemInformation(
		windows.SystemBootEnvironmentInformation,
		unsafe.Pointer(&bootEnv),
		uint32(unsafe.Sizeof(bootEnv)),
		&retLen,
	); err == nil && bootEnv.BootIdentifier != (windows.GUID{}) {
		id := strings.ToLower(strings.Trim(bootEnv.BootIdentifier.String(), "{}"))
		if id != "" && !strings.Contains(id, "_") {
			return id, 0, nil
		}
	}

	var tod systemTimeOfDayInformation
	retLen = 0
	if err := windows.NtQuerySystemInformation(
		windows.SystemTimeOfDayInformation,
		unsafe.Pointer(&tod),
		uint32(unsafe.Sizeof(tod)),
		&retLen,
	); err != nil {
		return "", 0, fmt.Errorf("wslock: query Windows boot identity: %w", err)
	}
	if tod.BootTime == 0 {
		return "", 0, errors.New("wslock: empty Windows boot time")
	}
	return fmt.Sprintf("bt-%x", uint64(tod.BootTime)), 0, nil
}

// defaultRoot resolves the lock directory from FOLDERID_LocalAppData via
// SHGetKnownFolderPath (never reading %LOCALAPPDATA% or XDG env overrides).
func defaultRoot() (string, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", fmt.Errorf("wslock: resolve LocalAppData known folder: %w", err)
	}
	if strings.TrimSpace(base) == "" {
		return "", errors.New("wslock: empty LocalAppData known folder")
	}
	return filepath.Join(base, "ws", "locks"), nil
}

// localFilesystem rejects network drives, removable/virtual drives, non-local
// filesystems, and OneDrive / Cloud Files sync folders.
func localFilesystem(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("wslock: resolve lock path %q: %w", path, err)
	}
	resolved, err := resolveFinalPath(abs)
	if err != nil {
		return fmt.Errorf("wslock: inspect lock path %q: %w", path, err)
	}

	if isUNCOrNetworkPath(resolved) {
		return fmt.Errorf("wslock: network or UNC path rejected: %q", resolved)
	}

	volRoot, err := volumePathName(resolved)
	if err != nil {
		return fmt.Errorf("wslock: resolve volume root for %q: %w", resolved, err)
	}
	volRootPtr, err := windows.UTF16PtrFromString(volRoot)
	if err != nil {
		return err
	}
	driveType := windows.GetDriveType(volRootPtr)

	fsName, err := volumeFilesystemName(volRoot)
	if err != nil {
		return fmt.Errorf("wslock: query volume filesystem for %q: %w", volRoot, err)
	}

	syncRoot := isCloudSyncRoot(resolved)
	attrs, reparseTag, err := inspectAncestorsForCloud(resolved, volRoot)
	if err != nil {
		return fmt.Errorf("wslock: inspect attributes for %q: %w", resolved, err)
	}

	homeDir, _ := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DEFAULT)
	envRoots := []string{
		os.Getenv("OneDrive"),
		os.Getenv("OneDriveCommercial"),
		os.Getenv("OneDriveConsumer"),
	}

	return validateLocalFilesystem(windowsFSProbe{
		resolved:   resolved,
		volumeRoot: volRoot,
		driveType:  driveType,
		fsName:     fsName,
		syncRoot:   syncRoot,
		attrs:      attrs,
		reparseTag: reparseTag,
		envRoots:   envRoots,
		homeDir:    homeDir,
	})
}

type windowsFSProbe struct {
	resolved   string
	volumeRoot string
	driveType  uint32
	fsName     string
	syncRoot   bool
	attrs      uint32
	reparseTag uint32
	envRoots   []string
	homeDir    string
}

func validateLocalFilesystem(p windowsFSProbe) error {
	if isUNCOrNetworkPath(p.resolved) {
		return fmt.Errorf("wslock: network/UNC lock path rejected: %q", p.resolved)
	}
	if p.driveType != windows.DRIVE_FIXED {
		return fmt.Errorf("wslock: non-fixed drive type (%s) rejected for %q", driveTypeName(p.driveType), p.resolved)
	}
	if !strings.EqualFold(p.fsName, "NTFS") && !strings.EqualFold(p.fsName, "ReFS") {
		return fmt.Errorf("wslock: unsupported filesystem %q rejected for %q (require NTFS or ReFS)", p.fsName, p.resolved)
	}
	if p.syncRoot {
		return fmt.Errorf("wslock: cloud sync root rejected for %q", p.resolved)
	}
	const cloudAttrMask = windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_OFFLINE
	if p.attrs&cloudAttrMask != 0 {
		return fmt.Errorf("wslock: cloud/offline attribute (0x%x) rejected for %q", p.attrs, p.resolved)
	}
	if isCloudOrNetworkReparseTag(p.reparseTag) {
		return fmt.Errorf("wslock: cloud/network reparse tag (0x%x) rejected for %q", p.reparseTag, p.resolved)
	}
	if isSyncManagedPath(p.resolved, p.envRoots, p.homeDir) {
		return fmt.Errorf("wslock: OneDrive/sync-managed path rejected for %q", p.resolved)
	}
	return nil
}

func driveTypeName(dt uint32) string {
	switch dt {
	case windows.DRIVE_UNKNOWN:
		return "DRIVE_UNKNOWN"
	case windows.DRIVE_NO_ROOT_DIR:
		return "DRIVE_NO_ROOT_DIR"
	case windows.DRIVE_REMOVABLE:
		return "DRIVE_REMOVABLE"
	case windows.DRIVE_FIXED:
		return "DRIVE_FIXED"
	case windows.DRIVE_REMOTE:
		return "DRIVE_REMOTE"
	case windows.DRIVE_CDROM:
		return "DRIVE_CDROM"
	case windows.DRIVE_RAMDISK:
		return "DRIVE_RAMDISK"
	default:
		return fmt.Sprintf("DRIVE_%d", dt)
	}
}

func isUNCOrNetworkPath(path string) bool {
	u := strings.ToUpper(path)
	if strings.HasPrefix(u, `\\?\UNC\`) || strings.HasPrefix(u, `\\.\UNC\`) {
		return true
	}
	if strings.HasPrefix(u, `\\WSL$\`) || strings.HasPrefix(u, `\\WSL.LOCALHOST\`) {
		return true
	}
	if strings.HasPrefix(path, `\\`) && !strings.HasPrefix(path, `\\?\`) && !strings.HasPrefix(path, `\\.\`) {
		return true
	}
	return false
}

func isCloudOrNetworkReparseTag(tag uint32) bool {
	if tag == 0 {
		return false
	}
	if tag&ioReparseTagCloudMask == ioReparseTagCloudPrefix {
		return true
	}
	switch tag {
	case ioReparseTagOneDrive, ioReparseTagFilePlaceholder, ioReparseTagNFS:
		return true
	}
	return false
}

func stripExtendedDrivePrefix(path string) string {
	if strings.HasPrefix(path, `\\?\`) && !strings.HasPrefix(strings.ToUpper(path), `\\?\UNC\`) {
		rest := path[4:]
		if len(rest) >= 2 && rest[1] == ':' {
			return rest
		}
	}
	return path
}

func pathWithinRoot(path, root string) bool {
	cleanPath := strings.ToLower(filepath.Clean(stripExtendedDrivePrefix(path)))
	cleanRoot := strings.ToLower(filepath.Clean(stripExtendedDrivePrefix(root)))
	if cleanRoot == "" || cleanRoot == "." {
		return false
	}
	if cleanPath == cleanRoot {
		return true
	}
	if !strings.HasSuffix(cleanRoot, `\`) {
		cleanRoot += `\`
	}
	return strings.HasPrefix(cleanPath, cleanRoot)
}

func isSyncManagedPath(resolved string, envRoots []string, homeDir string) bool {
	for _, root := range envRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		if pathWithinRoot(resolved, root) {
			return true
		}
	}
	if strings.TrimSpace(homeDir) != "" && pathWithinRoot(resolved, homeDir) {
		cleanPath := strings.ToLower(filepath.Clean(stripExtendedDrivePrefix(resolved)))
		cleanHome := strings.ToLower(filepath.Clean(stripExtendedDrivePrefix(homeDir)))
		if !strings.HasSuffix(cleanHome, `\`) {
			cleanHome += `\`
		}
		if strings.HasPrefix(cleanPath, cleanHome) {
			rel := cleanPath[len(cleanHome):]
			first := rel
			if idx := strings.IndexByte(rel, '\\'); idx >= 0 {
				first = rel[:idx]
			}
			if first == "onedrive" || strings.HasPrefix(first, "onedrive - ") ||
				first == "dropbox" || first == "google drive" || first == "googledrive" ||
				first == "iclouddrive" || first == "icloud drive" {
				return true
			}
		}
	}
	return false
}

func resolveFinalPath(path string) (string, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(
		pathPtr,
		windows.FILE_READ_ATTRIBUTES,
		share,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_PATH+1)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return stripExtendedDrivePrefix(windows.UTF16ToString(buf[:n])), nil
		}
		buf = make([]uint16, n+1)
	}
}

func volumePathName(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, len(path)+windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf), nil
}

func volumeFilesystemName(volRoot string) (string, error) {
	p, err := windows.UTF16PtrFromString(volRoot)
	if err != nil {
		return "", err
	}
	fsBuf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &fsBuf[0], uint32(len(fsBuf))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(fsBuf), nil
}

func isCloudSyncRoot(path string) bool {
	if err := procCfGetSyncRootInfoByPath.Find(); err != nil {
		return false
	}
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var buf [256]byte
	var retLen uint32
	hr, _, _ := procCfGetSyncRootInfoByPath.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		cfSyncRootInfoBasic,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&retLen)),
	)
	// S_OK (0) or HRESULT_FROM_WIN32(ERROR_INSUFFICIENT_BUFFER) means the path
	// is inside an active Cloud Files sync root (OneDrive, etc.).
	return int32(hr) >= 0 || hr == hresultInsufficientBuf
}

func inspectAncestorsForCloud(resolved, volRoot string) (uint32, uint32, error) {
	cur := filepath.Clean(resolved)
	stop := strings.ToLower(filepath.Clean(volRoot))
	var combinedAttrs uint32
	for {
		p, err := windows.UTF16PtrFromString(cur)
		if err != nil {
			return 0, 0, err
		}
		attrs, err := windows.GetFileAttributes(p)
		if err != nil {
			return 0, 0, err
		}
		combinedAttrs |= attrs
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			var fd windows.Win32finddata
			h, findErr := windows.FindFirstFile(p, &fd)
			if findErr == nil {
				_ = windows.FindClose(h)
				if isCloudOrNetworkReparseTag(fd.Reserved0) {
					return combinedAttrs, fd.Reserved0, nil
				}
			}
		}
		if strings.ToLower(cur) == stop {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return combinedAttrs, 0, nil
}
