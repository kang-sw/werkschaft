//go:build windows

package wsdirwatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
)

const (
	// Attribute-only changes (antivirus, archive bit) never change indexable
	// content, so leave them out to keep the shared kernel buffer for edits.
	subtreeNotifyFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME |
		windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE |
		windows.FILE_NOTIFY_CHANGE_LAST_WRITE

	// 64 KiB is the largest buffer ReadDirectoryChangesW accepts on every
	// local filesystem; overflow beyond it is reported, never dropped.
	subtreeBufferSize = 64 * 1024

	// Bounds one Drain under continuous churn. The first completed batch holds
	// changes up to its completion and the rearm returns the changes buffered
	// since, so two batches already cover everything before Drain began.
	maxDrainBatches = 4

	// Cloud Files API placeholder attributes (OneDrive and other sync roots).
	fileAttributePinned   = 0x00080000
	fileAttributeUnpinned = 0x00100000
	subtreeCloudAttrs     = windows.FILE_ATTRIBUTE_RECALL_ON_OPEN |
		windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS |
		fileAttributePinned | fileAttributeUnpinned
)

var oneDriveEnvKeys = []string{"OneDrive", "OneDriveCommercial", "OneDriveConsumer"}

// subtreeHooks reuses the Start I/O hooks; openParent is the plain
// FILE_LIST_DIRECTORY opener and opens the root, the only directory handle.
type subtreeHooks struct {
	windowsIOHooks
	fileInfo func(h windows.Handle, fi *windows.ByHandleFileInformation) error
	// finalPath resolves the opened handle's real target, following every
	// reparse point the open followed; it needs no second directory handle.
	finalPath func(h windows.Handle) (string, error)
	driveType func(rootPathName *uint16) uint32
	getenv    func(key string) string
}

func defaultSubtreeHooks() subtreeHooks {
	return subtreeHooks{
		windowsIOHooks: defaultWindowsIOHooks(),
		fileInfo: func(h windows.Handle, fi *windows.ByHandleFileInformation) error {
			wsstate.CountFileIO("stat")
			return windows.GetFileInformationByHandle(h, fi)
		},
		finalPath: finalWindowsHandlePath,
		driveType: windows.GetDriveType,
		getenv:    os.Getenv,
	}
}

func finalWindowsHandlePath(h windows.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}

type windowsSubtree struct {
	root string
	io   subtreeHooks

	// mu orders pending/handle state against cancellation and guards exited,
	// drainCh, and the lifetime of stopEvent/drainEvent for Close and Drain.
	mu      sync.Mutex
	stopped atomic.Bool
	exited  bool
	pending bool
	drainCh chan struct{}

	h          windows.Handle
	dirEvent   windows.Handle
	stopEvent  windows.Handle
	drainEvent windows.Handle
	buf        []byte
	overlap    *windows.Overlapped

	changed func([]string)
	failed  func(error)

	closeOnce sync.Once
	done      chan struct{}
}

func platformWatchSubtree(root string, changed func([]string), failed func(error)) (Subtree, error) {
	return startWindowsSubtree(root, changed, failed, defaultSubtreeHooks())
}

func startWindowsSubtree(root string, changed func([]string), failed func(error), hooks subtreeHooks) (Subtree, error) {
	root, err := admitWindowsSubtreeRoot(root, hooks)
	if err != nil {
		return nil, err
	}
	s := &windowsSubtree{
		root:       root,
		io:         hooks,
		h:          windows.InvalidHandle,
		dirEvent:   windows.InvalidHandle,
		stopEvent:  windows.InvalidHandle,
		drainEvent: windows.InvalidHandle,
		changed:    changed,
		failed:     failed,
		done:       make(chan struct{}),
	}
	ready := make(chan error, 1)
	go func() {
		// Same ownership rule as Start: submission, rearm, cancellation, and
		// draining stay on one locked thread so CancelIo only cancels this
		// thread's request and never waits on another thread's APC.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := s.open()
		ready <- err
		if err == nil {
			s.run()
		}
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return s, nil
}

func subtreeUnsupported(root, reason string) error {
	return fmt.Errorf("wsdirwatch: subtree %s: %s: %w", root, reason, ErrSubtreeUnsupported)
}

func isWindowsSeparator(c byte) bool { return c == '\\' || c == '/' }

// admitWindowsSubtreeRoot rejects roots whose change notifications are not
// reliable before touching the filesystem beyond one GetDriveType call.
func admitWindowsSubtreeRoot(root string, hooks subtreeHooks) (string, error) {
	// UNC (\\server\share, \\wsl$\..., \\wsl.localhost\...) and device
	// (\\?\, \\.\) paths: remote or redirector-backed notifications can drop.
	if len(root) >= 2 && isWindowsSeparator(root[0]) && isWindowsSeparator(root[1]) {
		return "", subtreeUnsupported(root, "UNC or device path")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if len(abs) >= 2 && isWindowsSeparator(abs[0]) && isWindowsSeparator(abs[1]) {
		return "", subtreeUnsupported(abs, "UNC or device path")
	}
	vol := filepath.VolumeName(abs)
	if len(vol) != 2 || vol[1] != ':' {
		return "", subtreeUnsupported(abs, "no drive letter")
	}
	if err := admitWindowsSubtreeLocation(abs, vol, hooks); err != nil {
		return "", err
	}
	return abs, nil
}

// admitWindowsSubtreeLocation applies the drive-type and OneDrive checks to a
// drive-letter path; it is shared by the requested root and the opened target.
func admitWindowsSubtreeLocation(abs, vol string, hooks subtreeHooks) error {
	volRoot, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return err
	}
	switch kind := hooks.driveType(volRoot); kind {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
	default:
		// DRIVE_REMOTE covers mapped network and WSL drives.
		return subtreeUnsupported(abs, fmt.Sprintf("drive type %d", kind))
	}
	for _, key := range oneDriveEnvKeys {
		if base := hooks.getenv(key); base != "" && windowsPathWithin(abs, base) {
			return subtreeUnsupported(abs, "inside "+key)
		}
	}
	return nil
}

// admitTarget validates where the opened handle really points. The open
// follows reparse points, so a symlink or junction at the root can land on UNC,
// a remote or cloud-synced volume that the path checks never saw.
func (s *windowsSubtree) admitTarget() error {
	final, err := s.io.finalPath(s.h)
	if err != nil {
		return subtreeUnsupported(s.root, fmt.Sprintf("final path unavailable: %v", err))
	}
	const dosPrefix = `\\?\`
	if !strings.HasPrefix(final, dosPrefix) {
		return subtreeUnsupported(s.root, "unrecognized final path "+final)
	}
	target := final[len(dosPrefix):]
	vol := filepath.VolumeName(target)
	if len(vol) != 2 || vol[1] != ':' {
		// \\?\UNC\server\share, \\?\Volume{...}, and other non-drive targets.
		return subtreeUnsupported(s.root, "target outside a local drive letter: "+final)
	}
	return admitWindowsSubtreeLocation(filepath.Clean(target), vol, s.io)
}

func windowsPathWithin(path, base string) bool {
	if !filepath.IsAbs(base) {
		return false
	}
	base = filepath.Clean(base)
	if len(path) < len(base) || !strings.EqualFold(path[:len(base)], base) {
		return false
	}
	return len(path) == len(base) || isWindowsSeparator(base[len(base)-1]) || isWindowsSeparator(path[len(base)])
}

// open runs on the owner thread and arms the recursive read before returning.
func (s *windowsSubtree) open() error {
	path, err := windows.UTF16PtrFromString(s.root)
	if err != nil {
		return err
	}
	h, err := s.io.openParent(path)
	if err != nil {
		return err
	}
	s.h = h
	var fi windows.ByHandleFileInformation
	if err := s.io.fileInfo(h, &fi); err != nil {
		s.closeResources()
		return err
	}
	switch {
	case fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0:
		s.closeResources()
		return fmt.Errorf("wsdirwatch: %s is not a directory", s.root)
	case fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0:
		s.closeResources()
		return subtreeUnsupported(s.root, "reparse point root")
	case fi.FileAttributes&subtreeCloudAttrs != 0:
		s.closeResources()
		return subtreeUnsupported(s.root, "cloud placeholder root")
	}
	if err := s.admitTarget(); err != nil {
		s.closeResources()
		return err
	}
	for _, event := range []*windows.Handle{&s.dirEvent, &s.stopEvent, &s.drainEvent} {
		if *event, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
			*event = windows.InvalidHandle
			s.closeResources()
			return err
		}
	}
	s.buf = make([]byte, subtreeBufferSize)
	s.overlap = &windows.Overlapped{HEvent: s.dirEvent}
	if err := s.arm(); err != nil && err != windows.ERROR_IO_PENDING {
		s.closeResources()
		return fmt.Errorf("wsdirwatch: arm subtree %s: %w", s.root, err)
	}
	return nil
}

func (s *windowsSubtree) arm() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped.Load() || !validHandle(s.h) {
		return windows.ERROR_OPERATION_ABORTED
	}
	_ = windows.ResetEvent(s.dirEvent)
	wsstate.CountFileIO("watch")
	err := s.io.readChanges(s.h, &s.buf[0], uint32(len(s.buf)), true, subtreeNotifyFilter, nil, s.overlap, 0)
	s.pending = err == nil || err == windows.ERROR_IO_PENDING
	return err
}

// cancelAndRelease cancels a submitted read and waits for its completion
// before closing the directory handle, so the kernel never writes into a
// released buffer or OVERLAPPED. Owner thread only; idempotent.
func (s *windowsSubtree) cancelAndRelease() {
	s.mu.Lock()
	drain := s.pending && validHandle(s.h)
	if drain {
		_ = s.io.cancelIO(s.h, s.overlap)
	}
	s.mu.Unlock()
	if drain {
		var n uint32
		_ = s.io.getOverlapped(s.h, s.overlap, &n, true)
		runtime.KeepAlive(s.buf)
		runtime.KeepAlive(s.overlap)
	}
	s.mu.Lock()
	s.pending = false
	if validHandle(s.h) {
		_ = s.io.closeHandle(s.h)
		s.h = windows.InvalidHandle
	}
	s.mu.Unlock()
}

// closeResources releases the handle and every event. Owner thread only.
func (s *windowsSubtree) closeResources() {
	s.cancelAndRelease()
	s.mu.Lock()
	s.exited = true
	for _, event := range []*windows.Handle{&s.dirEvent, &s.stopEvent, &s.drainEvent} {
		if validHandle(*event) {
			_ = s.io.closeHandle(*event)
			*event = windows.InvalidHandle
		}
	}
	waiters := s.drainCh
	s.drainCh = nil
	s.buf = nil
	s.overlap = nil
	s.mu.Unlock()
	if waiters != nil {
		close(waiters)
	}
}

func (s *windowsSubtree) fail(err error) {
	s.cancelAndRelease()
	if !s.stopped.Load() && s.failed != nil {
		s.failed(err)
	}
}

func (s *windowsSubtree) run() {
	defer func() {
		s.closeResources()
		close(s.done)
	}()
	// drainEvent precedes dirEvent so continuous ready batches cannot starve a
	// Drain; serveDrain's post-registration poll of dirEvent still dispatches
	// every completion signaled before it acknowledges, bounded by
	// maxDrainBatches.
	handles := []windows.Handle{s.stopEvent, s.drainEvent, s.dirEvent}
	for {
		ev, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil || ev == windows.WAIT_FAILED {
			if err == nil {
				err = errors.New("WAIT_FAILED")
			}
			s.fail(fmt.Errorf("wsdirwatch: subtree wait %s: %w", s.root, err))
			return
		}
		switch ev {
		case windows.WAIT_OBJECT_0:
			return
		case windows.WAIT_OBJECT_0 + 1:
			if !s.serveDrain() {
				return
			}
		case windows.WAIT_OBJECT_0 + 2:
			if !s.collect() {
				return
			}
		default:
			s.fail(fmt.Errorf("wsdirwatch: subtree wait %s: unexpected result %d", s.root, ev))
			return
		}
	}
}

// collect dispatches the signaled completion and rearms. It returns false
// after reporting a failure or observing Close.
func (s *windowsSubtree) collect() bool {
	var n uint32
	err := s.io.getOverlapped(s.h, s.overlap, &n, true)
	runtime.KeepAlive(s.buf)
	runtime.KeepAlive(s.overlap)
	s.mu.Lock()
	s.pending = false
	s.mu.Unlock()
	if s.stopped.Load() {
		return false
	}
	switch {
	case err == windows.ERROR_NOTIFY_ENUM_DIR || (err == nil && n == 0):
		s.fail(fmt.Errorf("wsdirwatch: subtree %s: kernel buffer overflow: %w", s.root, ErrSubtreeOverflow))
		return false
	case err != nil:
		s.fail(fmt.Errorf("wsdirwatch: subtree read %s: %w", s.root, err))
		return false
	case int(n) > len(s.buf):
		s.fail(fmt.Errorf("wsdirwatch: subtree %s: completion size %d exceeds buffer: %w", s.root, n, ErrSubtreeOverflow))
		return false
	}
	names, ok := parseSubtreeNotifyNames(s.buf[:n])
	if !ok {
		s.fail(fmt.Errorf("wsdirwatch: subtree %s: malformed notification buffer: %w", s.root, ErrSubtreeOverflow))
		return false
	}
	if err := s.arm(); err != nil && err != windows.ERROR_IO_PENDING {
		if s.stopped.Load() {
			return false
		}
		s.fail(fmt.Errorf("wsdirwatch: rearm subtree %s: %w", s.root, err))
		return false
	}
	if s.changed != nil && len(names) > 0 {
		s.changed(names)
	}
	return true
}

// serveDrain acknowledges every Drain call that registered before this point.
// Completions signaled after registration are dispatched before release.
func (s *windowsSubtree) serveDrain() bool {
	s.mu.Lock()
	_ = windows.ResetEvent(s.drainEvent)
	waiters := s.drainCh
	s.drainCh = nil
	s.mu.Unlock()
	if waiters != nil {
		defer close(waiters)
	}
	for range maxDrainBatches {
		ev, err := windows.WaitForSingleObject(s.dirEvent, 0)
		if err != nil {
			s.fail(fmt.Errorf("wsdirwatch: subtree poll %s: %w", s.root, err))
			return false
		}
		if ev != windows.WAIT_OBJECT_0 {
			break
		}
		if !s.collect() {
			return false
		}
	}
	return true
}

func (s *windowsSubtree) Drain() {
	s.mu.Lock()
	if s.exited || s.stopped.Load() {
		s.mu.Unlock()
		return
	}
	if s.drainCh == nil {
		s.drainCh = make(chan struct{})
	}
	waiters := s.drainCh
	_ = windows.SetEvent(s.drainEvent)
	s.mu.Unlock()
	select {
	case <-waiters:
	case <-s.done:
	}
}

func (s *windowsSubtree) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.stopped.Store(true)
		if !s.exited {
			// The owner wakes, cancels, and drains before closing resources.
			_ = windows.SetEvent(s.stopEvent)
		}
		s.mu.Unlock()
	})
	<-s.done
}

// parseSubtreeNotifyNames reuses the FILE_NOTIFY_INFORMATION walker and maps
// root-relative names to unique slash form. An empty name fails closed.
func parseSubtreeNotifyNames(buf []byte) ([]string, bool) {
	var names []string
	seen := make(map[string]struct{})
	valid := true
	ok := forEachWindowsNotify(buf, func(_ uint32, name string) bool {
		if name == "" {
			valid = false
			return false
		}
		name = strings.ReplaceAll(name, `\`, "/")
		if _, dup := seen[name]; !dup {
			seen[name] = struct{}{}
			names = append(names, name)
		}
		return true
	})
	if !ok || !valid {
		return nil, false
	}
	return names, true
}
