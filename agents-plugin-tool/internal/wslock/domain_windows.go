//go:build windows

package wslock

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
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

// jobObjectName returns the strict R3 Global named Job Object path for id.
func jobObjectName(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `\/`+"\x00") {
		return "", fmt.Errorf("%w: invalid domain id %q", ErrProtocol, id)
	}
	return `Global\wslock-` + id, nil
}

// userOnlyJobDescriptor builds a protected DACL granting GENERIC_ALL strictly
// to the current user's SID (mapped by Windows to JOB_OBJECT_ALL_ACCESS).
func userOnlyJobDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("wslock: query current user SID: %w", err)
	}
	sddl := "D:P(A;;GA;;;" + user.User.Sid.String() + ")"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("wslock: build job security descriptor: %w", err)
	}
	return sd, nil
}

// createNamedJob creates a fresh Global\wslock-<id> Job Object with default
// options (user-SID DACL, KILL_ON_JOB_CLOSE, BELOW_NORMAL QoS, NO breakaway).
func createNamedJob(id string) (windows.Handle, error) {
	job, _, err := createNamedJobWithOptions(id, StartDomainOptions{})
	return job, err
}

// createNamedJobWithOptions creates a fresh Global\wslock-<id> Job Object with
// user-SID DACL, KILL_ON_JOB_CLOSE, paired BELOW_NORMAL + hybrid P-core limits
// (with fail-open fallback), and opt-in BREAKAWAY_OK when requested. Fails
// closed if the job already exists or if Global\ creation is denied.
func createNamedJobWithOptions(id string, opts StartDomainOptions) (windows.Handle, []string, error) {
	jobName, err := jobObjectName(id)
	if err != nil {
		return 0, nil, err
	}
	namePtr, err := windows.UTF16PtrFromString(jobName)
	if err != nil {
		return 0, nil, err
	}
	sd, err := userOnlyJobDescriptor()
	if err != nil {
		return 0, nil, err
	}
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
		InheritHandle:      0,
	}

	// Call CreateJobObjectW directly: x/sys/windows.CreateJobObject discards
	// ERROR_ALREADY_EXISTS when a non-zero handle is returned.
	r0, _, e1 := procCreateJobObjectW.Call(
		uintptr(unsafe.Pointer(&sa)),
		uintptr(unsafe.Pointer(namePtr)),
	)
	runtime.KeepAlive(sd)
	runtime.KeepAlive(namePtr)

	job := windows.Handle(r0)
	if job == 0 {
		return 0, nil, fmt.Errorf("wslock: create job object %s: %w", jobName, e1)
	}
	if errors.Is(e1, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(job)
		return 0, nil, fmt.Errorf("wslock: job object %s already exists: %w", jobName, windows.ERROR_ALREADY_EXISTS)
	}

	notices, err := applyJobLimits(opts, DetectPCoreMask, func(limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
		_, setErr := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)),
			uint32(unsafe.Sizeof(limits)),
		)
		return setErr
	})
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, notices, fmt.Errorf("wslock: configure job object %s limits: %w", jobName, err)
	}
	return job, notices, nil
}

func openNamedJob(id string) (windows.Handle, error) {
	jobName, err := jobObjectName(id)
	if err != nil {
		return 0, err
	}
	namePtr, err := windows.UTF16PtrFromString(jobName)
	if err != nil {
		return 0, err
	}
	const access = jobObjectQuery | jobObjectTerminate | windows.SYNCHRONIZE
	r0, _, e1 := procOpenJobObjectW.Call(
		uintptr(access),
		0, // do not inherit
		uintptr(unsafe.Pointer(namePtr)),
	)
	runtime.KeepAlive(namePtr)
	job := windows.Handle(r0)
	if job == 0 {
		return 0, e1
	}
	return job, nil
}

func processCreationTime(h windows.Handle) (uint64, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime), nil
}

func jobActiveProcesses(job windows.Handle) (uint32, error) {
	var accounting struct {
		User, Kernel, PeriodUser, PeriodKernel int64
		PageFaults, Total, Active, Terminated  uint32
	}
	err := windows.QueryInformationJobObject(
		job,
		windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&accounting)),
		uint32(unsafe.Sizeof(accounting)),
		nil,
	)
	return accounting.Active, err
}

// resumeSuspendedProcess resumes the suspended supervisor after job assignment.
// Primary path uses documented Toolhelp32 + OpenThread + ResumeThread; because
// the caller holds procHandle on the still-suspended process, PID cannot recycle.
// NtResumeProcess serves as fallback if thread enumeration finds nothing.
func resumeSuspendedProcess(pid uint32, procHandle windows.Handle) error {
	if resumed, err := resumeThreadsByToolhelp(pid); err == nil && resumed > 0 {
		return nil
	}
	if err := procNtResumeProcess.Find(); err != nil {
		return fmt.Errorf("wslock: resume supervisor %d: %w", pid, err)
	}
	r0, _, _ := procNtResumeProcess.Call(uintptr(procHandle))
	status := windows.NTStatus(r0)
	if status != 0 {
		return fmt.Errorf("wslock: NtResumeProcess(%d): %w", pid, status.Errno())
	}
	return nil
}

func resumeThreadsByToolhelp(pid uint32) (int, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snap)

	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	if err := windows.Thread32First(snap, &te); err != nil {
		return 0, err
	}
	resumed := 0
	for {
		if te.OwnerProcessID == pid {
			th, openErr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
			if openErr != nil {
				return resumed, openErr
			}
			_, resumeErr := windows.ResumeThread(th)
			_ = windows.CloseHandle(th)
			if resumeErr != nil {
				return resumed, resumeErr
			}
			resumed++
		}
		te.Size = uint32(unsafe.Sizeof(te))
		if err := windows.Thread32Next(snap, &te); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return resumed, err
		}
	}
	return resumed, nil
}

// windowsDomain manages a named Windows Job Object containing a separately
// launched supervisor and all its descendants. The controller remains outside
// the job so it can publish done after proving ActiveProcesses == 0.
type windowsDomain struct {
	identity Identity

	// notices is an immutable buffered channel created before starting the
	// IOCP watcher on owned domains (nil on peer domains opened via openDomain).
	notices chan string

	mu               sync.Mutex
	job              windows.Handle
	proc             windows.Handle
	watcher          *jobEcoQoSWatcher
	ecoQoSNotice     string
	elasticQoSNotice string
	jobGone          bool
	jobErr           error
	procDead         bool
	procUnknown      bool
	closed           bool
	emptyProven      bool
}

// Notices returns the domain's asynchronous notice channel (nil for peer
// domains opened via OpenDomain).
func (d *windowsDomain) Notices() <-chan string {
	return d.notices
}

func (d *windowsDomain) recordEcoQoSNotice(msg string) {
	if msg == "" {
		return
	}
	d.mu.Lock()
	if d.ecoQoSNotice != "" {
		d.mu.Unlock()
		return
	}
	d.ecoQoSNotice = msg
	notices := d.notices
	d.mu.Unlock()
	if notices != nil {
		select {
		case notices <- msg:
		default:
		}
	}
}

// Kept separate from EcoQoS deduplication so either control can report a failure.
func (d *windowsDomain) recordElasticQoSNotice(msg string) {
	if msg == "" {
		return
	}
	d.mu.Lock()
	if d.elasticQoSNotice != "" {
		d.mu.Unlock()
		return
	}
	d.elasticQoSNotice = msg
	notices := d.notices
	d.mu.Unlock()
	if notices != nil {
		select {
		case notices <- msg:
		default:
		}
	}
}

func (d *windowsDomain) stopWatcher() error {
	d.mu.Lock()
	w := d.watcher
	d.watcher = nil
	d.mu.Unlock()
	return w.stop()
}

// startDomain creates the named Global Job Object with default options.
func startDomain(cmd *exec.Cmd, id string) (Domain, error) {
	d, _, err := startDomainWithOptions(cmd, id, StartDomainOptions{})
	return d, err
}

// startDomainWithOptions creates the named Global Job Object, attaches IOCP
// descendant EcoQoS opt-out, launches cmd suspended at BELOW_NORMAL priority so
// no child code executes before containment, assigns the supervisor to the job,
// opts the supervisor out of EcoQoS, captures its exact FILETIME creation
// stamp, and then resumes it.
func startDomainWithOptions(cmd *exec.Cmd, id string, opts StartDomainOptions) (Domain, string, error) {
	if cmd == nil {
		return nil, "", errors.New("wslock: nil supervisor command")
	}
	if cmd.Process != nil {
		return nil, "", errors.New("wslock: supervisor command already started")
	}
	boot, ns, err := bootIdentity()
	if err != nil {
		return nil, "", err
	}
	job, notices, err := createNamedJobWithOptions(id, opts)
	if err != nil {
		return nil, strings.Join(notices, "; "), err
	}

	d := &windowsDomain{
		job:     job,
		notices: make(chan string, 2),
	}
	ecoQoSSupported := true
	if findErr := procSetProcessInformation.Find(); findErr != nil {
		ecoQoSSupported = false
		notices = append(notices, fmt.Sprintf("wslock: SetProcessInformation unavailable (%v); continuing without EcoQoS opt-out", findErr))
	} else {
		watcher, watchErr := startJobEcoQoSWatcher(job, d.recordEcoQoSNotice)
		if watchErr != nil {
			notices = append(notices, fmt.Sprintf("wslock: descendant EcoQoS IOCP unavailable (%v); continuing fail-open", watchErr))
		} else {
			d.watcher = watcher
		}
	}

	var sysAttr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		sysAttr = *cmd.SysProcAttr
	}
	// Always keep the supervisor itself inside the Job Object even when
	// opt-in job_breakaway permits child helpers to break away.
	sysAttr.CreationFlags &^= windows.CREATE_BREAKAWAY_FROM_JOB
	sysAttr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS
	sysAttr.HideWindow = true
	cmd.SysProcAttr = &sysAttr

	if err := cmd.Start(); err != nil {
		_ = d.stopWatcher()
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), fmt.Errorf("wslock: start suspended supervisor: %w", err)
	}
	pid := cmd.Process.Pid

	const procAccess = windows.PROCESS_SET_QUOTA |
		windows.PROCESS_SET_INFORMATION |
		windows.PROCESS_TERMINATE |
		windows.PROCESS_QUERY_LIMITED_INFORMATION |
		windows.SYNCHRONIZE |
		windows.PROCESS_SUSPEND_RESUME
	procHandle, err := windows.OpenProcess(procAccess, false, uint32(pid))
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = d.stopWatcher()
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), fmt.Errorf("wslock: open suspended supervisor %d: %w", pid, err)
	}

	abort := func(assigned bool, cause error) (Domain, string, error) {
		if assigned {
			_ = windows.TerminateJobObject(job, 1)
		} else {
			_ = windows.TerminateProcess(procHandle, 1)
		}
		_, _ = windows.WaitForSingleObject(procHandle, windows.INFINITE)
		_ = cmd.Wait()
		_ = d.stopWatcher()
		_ = windows.CloseHandle(procHandle)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), cause
	}

	startTime, err := processCreationTime(procHandle)
	if err != nil || startTime == 0 {
		if err == nil {
			err = errors.New("zero process creation FILETIME")
		}
		return abort(false, fmt.Errorf("wslock: read supervisor %d creation time: %w", pid, err))
	}

	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		return abort(false, fmt.Errorf("wslock: assign supervisor %d to job: %w", pid, err))
	}

	if ecoQoSSupported {
		if ecoErr := disableEcoQoS(procHandle); ecoErr != nil {
			notices = append(notices, fmt.Sprintf("wslock: supervisor EcoQoS opt-out failed (%v); continuing fail-open", ecoErr))
		}
	}

	if err := resumeSuspendedProcess(uint32(pid), procHandle); err != nil {
		return abort(true, err)
	}

	d.identity = Identity{
		PID:       pid,
		Start:     startTime,
		Boot:      boot,
		Namespace: ns,
		Domain:    id,
	}
	d.proc = procHandle
	return d, strings.Join(notices, "; "), nil
}

// openDomain attaches to an existing peer's named Global Job Object and opens a
// SYNCHRONIZE handle to its supervisor verified by exact raw FILETIME match.
func openDomain(identity Identity) (Domain, error) {
	if identity.PID <= 0 || identity.Start == 0 || identity.Domain == "" {
		return nil, fmt.Errorf("%w: incomplete Windows identity", ErrProtocol)
	}
	if _, err := jobObjectName(identity.Domain); err != nil {
		return nil, err
	}

	d := &windowsDomain{identity: identity}

	job, err := openNamedJob(identity.Domain)
	switch {
	case err == nil:
		d.job = job
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		d.jobGone = true
	default:
		d.jobErr = err
	}

	proc, err := windows.OpenProcess(
		windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE,
		false,
		uint32(identity.PID),
	)
	switch {
	case err == nil:
		actualStart, timeErr := processCreationTime(proc)
		if timeErr != nil {
			_ = windows.CloseHandle(proc)
			d.procUnknown = true
		} else if actualStart != identity.Start {
			// PID recycled by an unrelated process; original supervisor is dead.
			_ = windows.CloseHandle(proc)
			d.procDead = true
		} else {
			d.proc = proc
		}
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		d.procDead = true
	default:
		d.procUnknown = true
	}

	return d, nil
}

func (d *windowsDomain) Identity() Identity {
	return d.identity
}

func (d *windowsDomain) Probe() Liveness {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.probeLocked()
}

func (d *windowsDomain) probeLocked() Liveness {
	if d.procDead {
		return Dead
	}
	if d.closed || d.procUnknown || d.proc == 0 {
		return Unknown
	}
	state, err := windows.WaitForSingleObject(d.proc, 0)
	if err != nil {
		return Unknown
	}
	switch state {
	case uint32(windows.WAIT_TIMEOUT):
		return Alive
	case uint32(windows.WAIT_OBJECT_0):
		d.procDead = true
		return Dead
	default:
		return Unknown
	}
}

func (d *windowsDomain) Empty() (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.emptyProven {
		return true, nil
	}
	if d.closed {
		return false, os.ErrClosed
	}
	if d.job != 0 {
		active, err := jobActiveProcesses(d.job)
		if err != nil {
			return false, err
		}
		return active == 0, nil
	}
	if d.jobErr != nil {
		return false, d.jobErr
	}
	if d.jobGone && d.probeLocked() == Dead {
		d.emptyProven = true
		return true, nil
	}
	return false, ErrDomainNotEmpty
}

func (d *windowsDomain) Fence(ctx context.Context) error {
	return d.fence(ctx, windows.TerminateJobObject, d.Empty)
}

// fence keeps the kernel operations injectable so both rundown orderings can
// be exercised deterministically without changing process identity state.
func (d *windowsDomain) fence(ctx context.Context, terminate func(windows.Handle, uint32) error, emptyJob func() (bool, error)) (result error) {
	defer func() { result = classifyAccessDenied(result) }()
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return os.ErrClosed
	}
	if d.job == 0 {
		jobErr := d.jobErr
		jobGone := d.jobGone
		live := d.probeLocked()
		// Latch emptyProven only on proven exit (mirroring Darwin/Linux proveEmpty)
		// so a late Lease.ReleaseContext after Close reuses the proof.
		if jobErr == nil && jobGone && live == Dead {
			d.emptyProven = true
		}
		d.mu.Unlock()
		if jobErr != nil {
			return jobErr
		}
		if jobGone && live == Dead {
			_ = d.stopWatcher()
			return nil
		}
		return fmt.Errorf("wslock: cannot fence domain %s without job handle: %w", d.identity.Domain, ErrDomainNotEmpty)
	}
	termErr := terminate(d.job, 1)
	d.mu.Unlock()

	if termErr != nil {
		empty, emptyErr := emptyJob()
		if emptyErr != nil || !empty {
			return fmt.Errorf("wslock: terminate job %s: %w", d.identity.Domain, termErr)
		}
	}

	// Job accounting and process signaling can settle in either order. Verify
	// both on held handles; zero accounting alone does not prove Probe is Dead.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		empty, err := emptyJob()
		if err != nil {
			return err
		}
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			return os.ErrClosed
		}
		exited := true
		proven := d.procDead
		if d.proc != 0 {
			state, waitErr := windows.WaitForSingleObject(d.proc, 0)
			if waitErr != nil {
				d.mu.Unlock()
				return waitErr
			}
			exited = state == windows.WAIT_OBJECT_0
			if exited {
				proven = true
			}
		}
		// Latch emptyProven only when both empty and supervisor exit are proven
		// (mirroring Darwin/Linux proveEmpty) so a late Lease.ReleaseContext after
		// Close reuses the proof without trusting bare exited=true when proc==0.
		if empty && proven {
			d.emptyProven = true
		}
		d.mu.Unlock()
		if empty && exited {
			_ = d.stopWatcher()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (d *windowsDomain) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	proc := d.proc
	d.proc = 0
	job := d.job
	d.job = 0
	watcher := d.watcher
	d.watcher = nil
	d.mu.Unlock()

	var firstErr error
	if watcher != nil {
		if err := watcher.stop(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if proc != 0 {
		if err := windows.CloseHandle(proc); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if job != 0 {
		if err := windows.CloseHandle(job); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
