//go:build windows

package wslock

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestWindowsLocalFilesystemGuard(t *testing.T) {
	base := windowsFSProbe{
		resolved:   `C:\Users\alice\AppData\Local\ws\locks`,
		volumeRoot: `C:\`,
		driveType:  windows.DRIVE_FIXED,
		fsName:     "NTFS",
		homeDir:    `C:\Users\alice`,
		envRoots:   []string{`C:\Users\alice\OneDrive`},
	}

	cases := []struct {
		name    string
		mutate  func(*windowsFSProbe)
		wantErr bool
	}{
		{
			name:    "accept_local_ntfs",
			mutate:  func(*windowsFSProbe) {},
			wantErr: false,
		},
		{
			name: "accept_local_refs",
			mutate: func(p *windowsFSProbe) {
				p.fsName = "ReFS"
			},
			wantErr: false,
		},
		{
			name: "accept_local_mount_point_reparse",
			mutate: func(p *windowsFSProbe) {
				p.reparseTag = windows.IO_REPARSE_TAG_MOUNT_POINT
			},
			wantErr: false,
		},
		{
			name: "accept_sibling_prefix_not_onedrive",
			mutate: func(p *windowsFSProbe) {
				p.resolved = `C:\Users\alice\OneDriveBackup\locks`
			},
			wantErr: false,
		},
		{
			name: "reject_drive_remote",
			mutate: func(p *windowsFSProbe) {
				p.driveType = windows.DRIVE_REMOTE
			},
			wantErr: true,
		},
		{
			name: "reject_drive_removable",
			mutate: func(p *windowsFSProbe) {
				p.driveType = windows.DRIVE_REMOVABLE
			},
			wantErr: true,
		},
		{
			name: "reject_drive_cdrom",
			mutate: func(p *windowsFSProbe) {
				p.driveType = windows.DRIVE_CDROM
			},
			wantErr: true,
		},
		{
			name: "reject_drive_ramdisk",
			mutate: func(p *windowsFSProbe) {
				p.driveType = windows.DRIVE_RAMDISK
			},
			wantErr: true,
		},
		{
			name: "reject_drive_unknown",
			mutate: func(p *windowsFSProbe) {
				p.driveType = windows.DRIVE_UNKNOWN
			},
			wantErr: true,
		},
		{
			name: "reject_fat32",
			mutate: func(p *windowsFSProbe) {
				p.fsName = "FAT32"
			},
			wantErr: true,
		},
		{
			name: "reject_exfat",
			mutate: func(p *windowsFSProbe) {
				p.fsName = "exFAT"
			},
			wantErr: true,
		},
		{
			name: "reject_9p_fuse",
			mutate: func(p *windowsFSProbe) {
				p.fsName = "9p"
			},
			wantErr: true,
		},
		{
			name: "reject_winfsp_fuse",
			mutate: func(p *windowsFSProbe) {
				p.fsName = "WinFsp"
			},
			wantErr: true,
		},
		{
			name: "reject_unc_path",
			mutate: func(p *windowsFSProbe) {
				p.resolved = `\\fileserver\share\locks`
			},
			wantErr: true,
		},
		{
			name: "reject_extended_unc_path",
			mutate: func(p *windowsFSProbe) {
				p.resolved = `\\?\UNC\fileserver\share\locks`
			},
			wantErr: true,
		},
		{
			name: "reject_wsl_network_path",
			mutate: func(p *windowsFSProbe) {
				p.resolved = `\\wsl.localhost\Ubuntu\tmp\locks`
			},
			wantErr: true,
		},
		{
			name: "reject_cfapi_sync_root",
			mutate: func(p *windowsFSProbe) {
				p.syncRoot = true
			},
			wantErr: true,
		},
		{
			name: "reject_recall_on_data_access_attr",
			mutate: func(p *windowsFSProbe) {
				p.attrs = windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
			},
			wantErr: true,
		},
		{
			name: "reject_recall_on_open_attr",
			mutate: func(p *windowsFSProbe) {
				p.attrs = windows.FILE_ATTRIBUTE_RECALL_ON_OPEN
			},
			wantErr: true,
		},
		{
			name: "reject_offline_attr",
			mutate: func(p *windowsFSProbe) {
				p.attrs = windows.FILE_ATTRIBUTE_OFFLINE
			},
			wantErr: true,
		},
		{
			name: "reject_cloud_reparse_tag",
			mutate: func(p *windowsFSProbe) {
				p.reparseTag = 0x9000001A
			},
			wantErr: true,
		},
		{
			name: "reject_onedrive_reparse_tag",
			mutate: func(p *windowsFSProbe) {
				p.reparseTag = ioReparseTagOneDrive
			},
			wantErr: true,
		},
		{
			name: "reject_nfs_reparse_tag",
			mutate: func(p *windowsFSProbe) {
				p.reparseTag = ioReparseTagNFS
			},
			wantErr: true,
		},
		{
			name: "reject_onedrive_env_root",
			mutate: func(p *windowsFSProbe) {
				p.resolved = `c:\users\alice\onedrive\project\locks`
			},
			wantErr: true,
		},
		{
			name: "reject_onedrive_commercial_home_folder",
			mutate: func(p *windowsFSProbe) {
				p.envRoots = nil
				p.resolved = `C:\Users\alice\OneDrive - Contoso\locks`
			},
			wantErr: true,
		},
		{
			name: "reject_dropbox_home_folder",
			mutate: func(p *windowsFSProbe) {
				p.envRoots = nil
				p.resolved = `C:\Users\alice\Dropbox\locks`
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.mutate(&p)
			err := validateLocalFilesystem(p)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %+v, got nil", p)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %+v: %v", p, err)
			}
		})
	}

	t.Run("real_local_tempdir_accepted", func(t *testing.T) {
		dir := t.TempDir()
		if err := localFilesystem(dir); err != nil {
			t.Fatalf("localFilesystem(%q) failed: %v", dir, err)
		}
		l := testLock(t, dir, Options{})
		if l == nil {
			t.Fatal("expected non-nil Lock")
		}
	})
}

func TestWindowsPublishFileExAndClassicFallback(t *testing.T) {
	const (
		fakeFile = windows.Handle(0x1111)
		fakeDir  = windows.Handle(0x2222)
		baseName = "v1_boot_00000000000000000001_00000000-0000-0000-0000-000000000001_00000000000000000001_waiting"
		target   = `C:\locks\` + baseName
	)

	t.Run("ex_succeeds_directly", func(t *testing.T) {
		var calls []uint32
		setInfo := func(h windows.Handle, _ *windows.IO_STATUS_BLOCK, buf *byte, length uint32, class uint32) error {
			calls = append(calls, class)
			if h != fakeFile {
				t.Fatalf("unexpected handle: %v", h)
			}
			info := (*ntFileRenameInformation)(unsafe.Pointer(buf))
			if info.RootDirectory != fakeDir {
				t.Fatalf("unexpected RootDirectory: %v", info.RootDirectory)
			}
			wantFlags := uint32(windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS)
			if info.Flags != wantFlags {
				t.Fatalf("flags = 0x%x, want 0x%x", info.Flags, wantFlags)
			}
			if info.FileNameLength != uint32(len(baseName)*2) {
				t.Fatalf("FileNameLength = %d, want %d", info.FileNameLength, len(baseName)*2)
			}
			if length < uint32(unsafe.Offsetof(ntFileRenameInformation{}.FileName))+info.FileNameLength {
				t.Fatalf("buffer too small: %d", length)
			}
			gotName := windows.UTF16ToString(unsafe.Slice(&info.FileName[0], info.FileNameLength/2))
			if gotName != baseName {
				t.Fatalf("FileName = %q, want %q", gotName, baseName)
			}
			return nil
		}
		if err := publishFileWith(fakeFile, fakeDir, baseName, target, setInfo); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || calls[0] != fileRenameInformationExClass {
			t.Fatalf("calls = %v, want [%d]", calls, fileRenameInformationExClass)
		}
	})

	for _, fallbackErr := range []error{
		windows.STATUS_INVALID_INFO_CLASS,
		windows.STATUS_NOT_SUPPORTED,
		windows.STATUS_INVALID_PARAMETER,
		errors.ErrUnsupported,
	} {
		t.Run("fallback_on_"+fallbackErr.Error(), func(t *testing.T) {
			var calls []uint32
			var flagsSeen []uint32
			setInfo := func(_ windows.Handle, _ *windows.IO_STATUS_BLOCK, buf *byte, _ uint32, class uint32) error {
				info := (*ntFileRenameInformation)(unsafe.Pointer(buf))
				calls = append(calls, class)
				flagsSeen = append(flagsSeen, info.Flags)
				if class == fileRenameInformationExClass {
					return fallbackErr
				}
				return nil
			}
			if err := publishFileWith(fakeFile, fakeDir, baseName, target, setInfo); err != nil {
				t.Fatalf("expected fallback success, got %v", err)
			}
			if len(calls) != 2 || calls[0] != fileRenameInformationExClass || calls[1] != windows.FileRenameInformation {
				t.Fatalf("calls = %v, want [%d %d]", calls, fileRenameInformationExClass, windows.FileRenameInformation)
			}
			if flagsSeen[1] != 1 {
				t.Fatalf("classic fallback ReplaceIfExists flag = %d, want 1", flagsSeen[1])
			}
		})
	}

	t.Run("access_denied_does_not_fallback", func(t *testing.T) {
		var calls []uint32
		setInfo := func(_ windows.Handle, _ *windows.IO_STATUS_BLOCK, _ *byte, _ uint32, class uint32) error {
			calls = append(calls, class)
			return windows.STATUS_ACCESS_DENIED
		}
		err := publishFileWith(fakeFile, fakeDir, baseName, target, setInfo)
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("err = %v, want ERROR_ACCESS_DENIED", err)
		}
		if len(calls) != 1 {
			t.Fatalf("calls = %v, expected single attempt without fallback", calls)
		}
	})
}

func TestWindowsPublishWithHostileScannerHandle(t *testing.T) {
	dir := t.TempDir()
	tmpDir := filepath.Join(dir, ".tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tmpPath := filepath.Join(tmpDir, "stage-1")
	targetName := "v1_boot_00000000000000000001_" + uuid.NewString() + "_00000000000000000001_waiting"
	targetPath := filepath.Join(dir, targetName)

	pub, err := createPublication(tmpPath)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()

	payload := []byte(`{"version":1,"scanner":"ok"}`)
	if _, err := pub.Write(payload); err != nil {
		t.Fatal(err)
	}

	// Simulate an AV/scanner holding a concurrent read handle with full sharing
	// while the publication handle remains open.
	scanner, err := openReadFile(tmpPath)
	if err != nil {
		t.Fatalf("scanner open failed: %v", err)
	}
	defer scanner.Close()

	// Publish through the held handle without closing pub first.
	if err := publishFile(pub, targetPath); err != nil {
		t.Fatalf("publishFile failed while scanner handle open: %v", err)
	}

	// Heartbeat mtime update via held handle must succeed while scanner is open.
	if err := touchFile(pub); err != nil {
		t.Fatalf("touchFile failed while scanner handle open: %v", err)
	}

	// Peer openReadFile must read exact bytes while pub and scanner remain open.
	reader, err := openReadFile(targetPath)
	if err != nil {
		t.Fatalf("openReadFile(%q) failed while pub held: %v", targetPath, err)
	}
	got, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("read %q, want %q", got, payload)
	}

	// Repeated directoryNames on the SAME open directory handle must restart
	// from entry 0 on every call.
	dirFile, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer dirFile.Close()

	for scan := 1; scan <= 2; scan++ {
		names, err := directoryNames(dirFile)
		if err != nil {
			t.Fatalf("scan %d failed: %v", scan, err)
		}
		found := false
		for _, n := range names {
			if n == targetName {
				found = true
			}
		}
		if !found {
			t.Fatalf("scan %d missing %q in %v", scan, targetName, names)
		}
	}
}

func TestWindowsDefaultRootAndBootAndMonotonic(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "xdg-ignored"))
	t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "env-ignored"))

	root, err := defaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(root) || !strings.HasSuffix(strings.ToLower(root), strings.ToLower(filepath.Join("ws", "locks"))) {
		t.Fatalf("unexpected defaultRoot: %q", root)
	}
	if strings.Contains(strings.ToLower(root), "xdg-ignored") || strings.Contains(strings.ToLower(root), "env-ignored") {
		t.Fatalf("defaultRoot honored env override: %q", root)
	}

	boot1, ns1, err := bootIdentity()
	if err != nil {
		t.Fatal(err)
	}
	boot2, ns2, err := bootIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if boot1 == "" || strings.Contains(boot1, "_") || boot1 != boot2 || ns1 != 0 || ns2 != 0 {
		t.Fatalf("unexpected bootIdentity: (%q,%d) vs (%q,%d)", boot1, ns1, boot2, ns2)
	}

	t1 := monotonicNow()
	t2 := monotonicNow()
	if t1 <= 0 || t2 < t1 {
		t.Fatalf("monotonicNow regressed or non-positive: t1=%v t2=%v", t1, t2)
	}
	if gateScans() != 1 {
		t.Fatalf("gateScans() = %d, want 1", gateScans())
	}
}

func TestWindowsJobObjectDuplicateFailsAndLimits(t *testing.T) {
	id := uuid.NewString()
	job, err := createNamedJob(id)
	if err != nil {
		t.Fatalf("createNamedJob(%q) failed: %v", id, err)
	}
	defer windows.CloseHandle(job)

	// Duplicate named Global job must fail closed with ERROR_ALREADY_EXISTS.
	dup, err := createNamedJob(id)
	if dup != 0 {
		_ = windows.CloseHandle(dup)
		t.Fatal("duplicate createNamedJob returned non-zero handle")
	}
	if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		t.Fatalf("duplicate createNamedJob err = %v, want ERROR_ALREADY_EXISTS", err)
	}

	// Verify KILL_ON_JOB_CLOSE is set and neither breakaway flag is enabled.
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
		nil,
	); err != nil {
		t.Fatal(err)
	}
	flags := limits.BasicLimitInformation.LimitFlags
	if flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
		t.Fatalf("missing KILL_ON_JOB_CLOSE in 0x%x", flags)
	}
	if flags&(windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK|windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK) != 0 {
		t.Fatalf("breakaway unexpectedly permitted in 0x%x", flags)
	}

	// Verify protected user-SID DACL on the kernel job object.
	sd, err := windows.GetSecurityInfo(job, windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if ctrl&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("job DACL is not protected: control=0x%x", ctrl)
	}
}

func TestWindowsDomainLifecycleAndPeerFence(t *testing.T) {
	s := startSupervisor(t)
	id := s.domain.Identity()
	if id.PID <= 0 || id.Start == 0 || id.Domain == "" || id.Boot == "" {
		t.Fatalf("incomplete supervisor identity: %+v", id)
	}
	if s.domain.Probe() != Alive {
		t.Fatalf("owner Probe() = %v, want Alive", s.domain.Probe())
	}
	empty, err := s.domain.Empty()
	if err != nil || empty {
		t.Fatalf("owner Empty() = (%v, %v), want (false, nil)", empty, err)
	}

	peer, err := openDomain(id)
	if err != nil {
		t.Fatalf("openDomain failed: %v", err)
	}
	defer peer.Close()

	if peer.Probe() != Alive {
		t.Fatalf("peer Probe() = %v, want Alive", peer.Probe())
	}
	if empty, err := peer.Empty(); err != nil || empty {
		t.Fatalf("peer Empty() = (%v, %v), want (false, nil)", empty, err)
	}

	// Mismatched FILETIME on the same live PID must report Dead (PID reuse guard).
	wrongStart := id
	wrongStart.Start++
	reused, err := openDomain(wrongStart)
	if err != nil {
		t.Fatalf("openDomain(wrongStart) failed: %v", err)
	}
	defer reused.Close()
	if reused.Probe() != Dead {
		t.Fatalf("wrongStart Probe() = %v, want Dead", reused.Probe())
	}

	// Peer fences the job; controller stays outside the job and survives.
	if err := peer.Fence(testContext(t)); err != nil {
		t.Fatalf("peer.Fence failed: %v", err)
	}
	if empty, err := peer.Empty(); err != nil || !empty {
		t.Fatalf("peer Empty() after Fence = (%v, %v), want (true, nil)", empty, err)
	}
	if s.domain.Probe() != Dead {
		t.Fatalf("owner Probe() after Fence = %v, want Dead", s.domain.Probe())
	}
}

func TestWindowsParseFullDirInfoBuffer(t *testing.T) {
	headerSize := int(unsafe.Offsetof(fileFullDirInfo{}.FileName))
	encodeEntry := func(name string, hasNext bool) []byte {
		u16 := utf16.Encode([]rune(name))
		rawLen := headerSize + len(u16)*2
		padded := (rawLen + 7) &^ 7
		entry := make([]byte, padded)
		if hasNext {
			binary.LittleEndian.PutUint32(entry[0:4], uint32(padded))
		}
		binary.LittleEndian.PutUint32(entry[int(unsafe.Offsetof(fileFullDirInfo{}.FileNameLength)):], uint32(len(u16)*2))
		for i, c := range u16 {
			binary.LittleEndian.PutUint16(entry[headerSize+i*2:], c)
		}
		return entry
	}

	var buf []byte
	buf = append(buf, encodeEntry(".", true)...)
	buf = append(buf, encodeEntry("..", true)...)
	buf = append(buf, encodeEntry(".tmp", true)...)
	buf = append(buf, encodeEntry("v1_entry", false)...)

	names, err := parseFullDirInfoBuffer(buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != ".tmp" || names[1] != "v1_entry" {
		t.Fatalf("got %v, want [.tmp v1_entry]", names)
	}

	if _, err := parseFullDirInfoBuffer(buf[:4], nil); err == nil {
		t.Fatal("expected error for truncated buffer")
	}
}

// fenceBoundaryContext exposes the first blocking select, after Fence has
// checked both kernel states. It establishes ordering without a timing window.
type fenceBoundaryContext struct {
	context.Context
	once   sync.Once
	atWait func()
}

func (c *fenceBoundaryContext) Done() <-chan struct{} {
	c.once.Do(c.atWait)
	return c.Context.Done()
}

func TestWindowsFenceWaitsForSupervisorSignal(t *testing.T) {
	for _, termErr := range []error{nil, windows.ERROR_ACCESS_DENIED} {
		name := "normal"
		if termErr != nil {
			name = "already_empty_access_denied"
		}
		t.Run(name, func(t *testing.T) {
			// A manual-reset event has the same wait states as a process handle,
			// allowing zero job accounting before process signaling.
			proc, err := windows.CreateEvent(nil, 1, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(proc)
			d := &windowsDomain{job: 1, proc: proc}
			reached := false
			ctx := &fenceBoundaryContext{Context: testContext(t), atWait: func() {
				reached = true
				if d.Probe() != Alive {
					t.Fatal("supervisor must still be unsignaled at wait boundary")
				}
				if err := windows.SetEvent(proc); err != nil {
					t.Fatal(err)
				}
			}}
			err = d.fence(ctx, func(windows.Handle, uint32) error { return termErr },
				func() (bool, error) { return true, nil })
			if err != nil || !reached || d.Probe() != Dead {
				t.Fatalf("Fence = %v, waited = %v, Probe = %v", err, reached, d.Probe())
			}
		})
	}
}

func TestWindowsFenceRequiresDescendantDrainAndRespectsCancellation(t *testing.T) {
	for _, supervisorExited := range []bool{false, true} {
		name := "supervisor_alive"
		if supervisorExited {
			name = "descendant_survives"
		}
		t.Run(name, func(t *testing.T) {
			initial := uint32(0)
			if supervisorExited {
				initial = 1
			}
			proc, err := windows.CreateEvent(nil, 1, initial, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(proc)
			d := &windowsDomain{job: 1, proc: proc}
			base, cancel := context.WithCancel(testContext(t))
			defer cancel()
			reached := false
			ctx := &fenceBoundaryContext{Context: base, atWait: func() {
				reached = true
				cancel()
			}}
			err = d.fence(ctx, func(windows.Handle, uint32) error { return nil },
				func() (bool, error) { return !supervisorExited, nil })
			if !errors.Is(err, context.Canceled) || !reached {
				t.Fatalf("Fence = %v, waited = %v", err, reached)
			}
		})
	}
}

func TestWindowsBreakawayProcessHelper(t *testing.T) {
	switch os.Getenv("WSLOCK_BREAKAWAY_HELPER") {
	case "noop":
		os.Exit(0)
	case "sleeper":
		// Deliberate fixture blocking: stays alive until parent test cleanup terminates it
		// or stdin EOF arrives so Fence() can prove broken-away children are outside Empty().
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Scan()
		os.Exit(0)
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^TestWindowsBreakawayProcessHelper$")
		child.Env = append(os.Environ(), "WSLOCK_BREAKAWAY_HELPER=sleeper")
		child.Stdin = os.Stdin
		child.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.CREATE_NO_WINDOW,
		}
		if err := child.Start(); err != nil {
			var errno syscall.Errno
			if errors.As(err, &errno) {
				fmt.Printf("BREAKAWAY_ERR=%d\n", uint32(errno))
			} else {
				fmt.Printf("BREAKAWAY_ERR=%s\n", err.Error())
			}
		} else {
			fmt.Printf("BREAKAWAY_OK=%d\n", child.Process.Pid)
		}
		// Keep in-job parent alive until stdin closes or Fence terminates the Job Object.
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Scan()
		os.Exit(0)
	}
}

func probeAmbientBreakawayAllowed(t *testing.T) (bool, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsBreakawayProcessHelper$")
	cmd.Env = append(os.Environ(), "WSLOCK_BREAKAWAY_HELPER=noop")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return false, err
		}
		return false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 15*time.Second)))
	defer timer.Stop()
	select {
	case err := <-done:
		return err == nil, err
	case <-timer.C:
		_ = cmd.Process.Kill()
		<-done
		return false, errors.New("ambient breakaway probe timed out")
	}
}

func TestBreakawayDefaultDeniedAndOptInAllowed(t *testing.T) {
	ambientOK, ambientErr := probeAmbientBreakawayAllowed(t)

	t.Run("default_mode_denies_create_breakaway_from_job", func(t *testing.T) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsBreakawayProcessHelper$")
		cmd.Env = append(os.Environ(), "WSLOCK_BREAKAWAY_HELPER=parent")
		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr

		id := uuid.NewString()
		d, notice, err := StartDomainWithOptions(cmd, id, StartDomainOptions{JobBreakaway: false})
		if err != nil {
			t.Fatalf("StartDomainWithOptions failed: %v", err)
		}
		waited := make(chan error, 1)
		go func() { waited <- cmd.Wait() }()
		t.Cleanup(func() {
			_ = stdinPipe.Close()
			_ = d.Fence(testContext(t))
			<-waited
			_ = d.Close()
		})
		if strings.Contains(notice, "job_breakaway") {
			t.Fatalf("unexpected breakaway notice in default mode: %q", notice)
		}

		line := readHelperLine(t, bufio.NewReader(stdoutPipe), d)
		wantLine := fmt.Sprintf("BREAKAWAY_ERR=%d", uint32(windows.ERROR_ACCESS_DENIED))
		if line != wantLine {
			t.Fatalf("default mode breakaway result = %q, want %q", line, wantLine)
		}
		if err := d.Fence(testContext(t)); err != nil {
			t.Fatalf("Fence failed: %v", err)
		}
		if empty, err := d.Empty(); err != nil || !empty {
			t.Fatalf("Empty after Fence = (%v, %v), want (true, nil)", empty, err)
		}
	})

	t.Run("opt_in_job_breakaway_allows_child_and_fences_in_job_parent", func(t *testing.T) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsBreakawayProcessHelper$")
		cmd.Env = append(os.Environ(), "WSLOCK_BREAKAWAY_HELPER=parent")
		// Even if caller passes CREATE_BREAKAWAY_FROM_JOB on supervisor cmd,
		// startDomainWithOptions must strip it so the supervisor stays in-job.
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB,
		}
		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr

		id := uuid.NewString()
		d, notice, err := StartDomainWithOptions(cmd, id, StartDomainOptions{JobBreakaway: true})
		if err != nil {
			t.Fatalf("StartDomainWithOptions(JobBreakaway=true) failed: %v", err)
		}
		waited := make(chan error, 1)
		go func() { waited <- cmd.Wait() }()
		t.Cleanup(func() {
			_ = stdinPipe.Close()
			_ = d.Fence(testContext(t))
			<-waited
			_ = d.Close()
		})

		if !strings.Contains(notice, jobBreakawayNotice) {
			t.Fatalf("notice %q missing required breakaway boundary notice %q", notice, jobBreakawayNotice)
		}

		// Verify kernel JobObject flags directly regardless of ambient outer job.
		job, err := openNamedJob(id)
		if err != nil {
			t.Fatalf("openNamedJob failed: %v", err)
		}
		defer windows.CloseHandle(job)
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if err := windows.QueryInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)),
			uint32(unsafe.Sizeof(limits)),
			nil,
		); err != nil {
			t.Fatal(err)
		}
		flags := limits.BasicLimitInformation.LimitFlags
		if flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
			t.Fatalf("missing KILL_ON_JOB_CLOSE: 0x%x", flags)
		}
		if flags&windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK == 0 {
			t.Fatalf("missing BREAKAWAY_OK under job_breakaway=true: 0x%x", flags)
		}
		if flags&windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK != 0 {
			t.Fatalf("SILENT_BREAKAWAY_OK must never be set: 0x%x", flags)
		}

		line := readHelperLine(t, bufio.NewReader(stdoutPipe), d)
		if !ambientOK {
			if err := d.Fence(testContext(t)); err != nil {
				t.Fatalf("Fence failed: %v", err)
			}
			if empty, err := d.Empty(); err != nil || !empty {
				t.Fatalf("Empty after Fence = (%v, %v), want (true, nil)", empty, err)
			}
			t.Skipf("ambient parent JobObject forbids CREATE_BREAKAWAY_FROM_JOB (%v); verified BREAKAWAY_OK job flag, notice, and Fence cleanup (helper reported %q)", ambientErr, line)
		}

		if !strings.HasPrefix(line, "BREAKAWAY_OK=") {
			t.Fatalf("opt-in job_breakaway child failed: got %q, want BREAKAWAY_OK=<pid>", line)
		}
		childPID, err := strconv.Atoi(strings.TrimPrefix(line, "BREAKAWAY_OK="))
		if err != nil || childPID <= 0 {
			t.Fatalf("invalid broken-away child pid: %q %v", line, err)
		}
		// Ensure broken-away child is always terminated and reaped in test cleanup.
		childHandle, openErr := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(childPID))
		if openErr != nil {
			t.Fatalf("OpenProcess(broken-away child %d) failed: %v", childPID, openErr)
		}
		t.Cleanup(func() {
			_ = windows.TerminateProcess(childHandle, 0)
			_, _ = windows.WaitForSingleObject(childHandle, 5000)
			_ = windows.CloseHandle(childHandle)
		})

		// Fence must still terminate the in-job parent cleanly and prove Empty()
		// while the broken-away child remains alive outside the JobObject.
		if err := d.Fence(testContext(t)); err != nil {
			t.Fatalf("Fence failed under job_breakaway=true: %v", err)
		}
		if empty, err := d.Empty(); err != nil || !empty {
			t.Fatalf("Empty after Fence = (%v, %v), want (true, nil)", empty, err)
		}
		state, waitErr := windows.WaitForSingleObject(childHandle, 0)
		if waitErr != nil || state != uint32(windows.WAIT_TIMEOUT) {
			t.Fatalf("broken-away child %d must remain alive after Fence: state=0x%x err=%v", childPID, state, waitErr)
		}
	})
}

func TestWindowsDomainPeerHandlePinsUntilExplicitFence(t *testing.T) {
	s := startSupervisor(t)
	id := s.domain.Identity()
	pin, err := openNamedJob(id.Domain)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(pin)
	if err := s.domain.Close(); err != nil {
		t.Fatal(err)
	}
	peer, err := openDomain(id)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if empty, err := peer.Empty(); err != nil || empty {
		t.Fatalf("pinned domain empty=%v err=%v", empty, err)
	}
	if err := peer.Fence(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if empty, err := peer.Empty(); err != nil || !empty {
		t.Fatalf("fenced domain empty=%v err=%v", empty, err)
	}
}

// observerPeer caches the peer for identity in observer exactly as the daemon
// projector does: through Lock.Snapshot -> loadPeer.
func observerPeer(t *testing.T, observer *Lock, identity Identity) *windowsDomain {
	t.Helper()
	snap, err := observer.Snapshot(testContext(t))
	if err != nil {
		t.Fatalf("observer Snapshot: %v", err)
	}
	for _, a := range snap.Attempts {
		if a.Identity.Domain != identity.Domain {
			continue
		}
		if a.Liveness != Alive {
			t.Fatalf("observer attempt liveness = %v, want Alive", a.Liveness)
		}
		observer.peersMu.Lock()
		p := observer.peers[a.ID]
		observer.peersMu.Unlock()
		if p == nil {
			t.Fatalf("observer did not cache peer %s", a.ID)
		}
		d, ok := p.domain.(*windowsDomain)
		if !ok || !d.peer {
			t.Fatalf("cached peer domain = %T (peer=%v), want peer *windowsDomain", p.domain, ok && d.peer)
		}
		return d
	}
	t.Fatalf("observer snapshot lacks domain %s: %+v", identity.Domain, snap.Attempts)
	return nil
}

func waitPeerDiesAndProvesEmpty(t *testing.T, peer *windowsDomain) {
	t.Helper()
	wstestutil.Wait(t, "owner kill-on-close terminates supervisor despite cached observer peer", func() (bool, string) {
		live := peer.Probe()
		return live == Dead, fmt.Sprintf("probe=%v", live)
	})
	wstestutil.Wait(t, "observer peer proves domain empty", func() (bool, string) {
		empty, err := peer.Empty()
		return err == nil && empty, fmt.Sprintf("empty=%v err=%v", empty, err)
	})
}

func TestWindowsObserverPeerDoesNotPinSupervisorOnOwnerClose(t *testing.T) {
	dir := t.TempDir()
	s := startSupervisor(t)
	id := s.domain.Identity()
	owner := testLock(t, dir, Options{})
	lease, err := owner.Acquire(testContext(t), s.domain)
	if err != nil {
		t.Fatalf("owner Acquire: %v", err)
	}
	t.Cleanup(func() { _ = lease.Abandon() })
	observer := testLock(t, dir, Options{})
	peer := observerPeer(t, observer, id)

	// Peer telemetry and membership still read the live Job, transiently.
	readings := ReadUsage([]*Lock{observer})
	if len(readings) != 1 || readings[0].Unavailable != "" || readings[0].Procs < 1 {
		t.Fatalf("live peer usage = %+v, want accounting with >=1 process", readings)
	}
	pids, err := peer.JobProcessIDs()
	if err != nil || !slices.Contains(pids, uint32(id.PID)) {
		t.Fatalf("peer JobProcessIDs = (%v, %v), want supervisor %d", pids, err, id.PID)
	}
	if empty, err := peer.Empty(); err != nil || empty {
		t.Fatalf("live peer Empty() = (%v, %v), want (false, nil)", empty, err)
	}

	// The owner closes its (last) Job handle without fencing: KILL_ON_JOB_CLOSE
	// alone must terminate the supervisor while the observer keeps its peer.
	if err := s.domain.Close(); err != nil {
		t.Fatalf("owner domain Close: %v", err)
	}
	waitPeerDiesAndProvesEmpty(t, peer)
	if err := peer.Fence(testContext(t)); err != nil {
		t.Fatalf("observer peer Fence after owner close: %v", err)
	}
	if empty, err := peer.Empty(); err != nil || !empty {
		t.Fatalf("observer peer Empty() after Fence = (%v, %v), want (true, nil)", empty, err)
	}
}

// TestWindowsPeerPinControllerHelper is the controller process of
// TestWindowsObserverPeerDoesNotPinSupervisorOnControllerKill: it owns a
// supervisor-shape domain, publishes it as a lock holder, and waits to be killed.
func TestWindowsPeerPinControllerHelper(t *testing.T) {
	dir := os.Getenv("WSLOCK_PEER_PIN_DIR")
	if dir == "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	sup := exec.Command(exe, "-test.run=^TestWindowsAnchorHelperProcess$")
	sup.Env = append(os.Environ(), "WSLOCK_ANCHOR_TEST_HELPER=1", "WSLOCK_ANCHOR_HELPER_MODE=sleep_forever")
	d, err := startDomain(sup, uuid.NewString())
	if err != nil {
		os.Exit(3)
	}
	l, err := New(dir, Options{})
	if err != nil {
		os.Exit(4)
	}
	if _, err := l.Acquire(context.Background(), d); err != nil {
		os.Exit(5)
	}
	fmt.Printf("%d\n", d.Identity().PID)
	// Stay alive until the test kills this controller.
	_, _ = windows.WaitForSingleObject(windows.CurrentProcess(), windows.INFINITE)
	os.Exit(6)
}

func TestWindowsObserverPeerDoesNotPinSupervisorOnControllerKill(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	controller := exec.Command(exe, "-test.run=^TestWindowsPeerPinControllerHelper$")
	controller.Env = isolatedAnchorTestEnv(t, "WSLOCK_PEER_PIN_DIR="+dir)
	controller.Stderr = os.Stderr
	stdout, err := controller.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.Start(); err != nil {
		t.Fatalf("start controller helper: %v", err)
	}
	defer func() {
		_ = controller.Process.Kill()
		_ = controller.Wait()
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read controller helper output: %v", err)
	}
	supPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || supPID <= 0 {
		t.Fatalf("invalid supervisor pid %q: %v", line, err)
	}
	// A process handle never pins the Job; it only guarantees teardown if the
	// regression returns and the supervisor survives the controller.
	supHandle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(supPID))
	if err != nil {
		t.Fatalf("OpenProcess supervisor %d: %v", supPID, err)
	}
	t.Cleanup(func() {
		_ = windows.TerminateProcess(supHandle, 1)
		_ = windows.CloseHandle(supHandle)
	})

	observer := testLock(t, dir, Options{})
	snap, err := observer.Snapshot(testContext(t))
	if err != nil || len(snap.Attempts) != 1 || snap.Attempts[0].Identity.PID != supPID {
		t.Fatalf("observer snapshot = %+v, %v; want supervisor %d", snap.Attempts, err, supPID)
	}
	peer := observerPeer(t, observer, snap.Attempts[0].Identity)

	if err := controller.Process.Kill(); err != nil {
		t.Fatalf("kill controller: %v", err)
	}
	_ = controller.Wait()
	waitPeerDiesAndProvesEmpty(t, peer)
}

func TestWindowsObserverPeerFenceHoldsLastJobHandleAfterOwnerClose(t *testing.T) {
	s := startSupervisor(t)
	id := s.domain.Identity()
	pin, err := openNamedJob(id.Domain)
	if err != nil {
		t.Fatal(err)
	}
	var pinOnce sync.Once
	releasePin := func() { pinOnce.Do(func() { _ = windows.CloseHandle(pin) }) }
	defer releasePin()
	if err := s.domain.Close(); err != nil {
		t.Fatal(err)
	}
	pd, err := openDomain(id)
	if err != nil {
		t.Fatal(err)
	}
	defer pd.Close()
	peer := pd.(*windowsDomain)
	if peer.Probe() != Alive {
		t.Fatalf("pinned supervisor Probe() = %v, want Alive", peer.Probe())
	}
	// Drop the external pin right after Fence opens its transient handle, so
	// that handle is the Job's last one for terminate and the drain loop.
	opens := 0
	peer.mu.Lock()
	peer.openJob = func(name string) (windows.Handle, error) {
		opens++
		h, openErr := openNamedJob(name)
		releasePin()
		return h, openErr
	}
	peer.mu.Unlock()

	if err := peer.Fence(testContext(t)); err != nil {
		t.Fatalf("peer Fence holding the last Job handle: %v", err)
	}
	if empty, err := peer.Empty(); err != nil || !empty {
		t.Fatalf("peer Empty() after Fence = (%v, %v), want (true, nil)", empty, err)
	}
	if opens != 1 {
		t.Fatalf("transient Job opens = %d, want exactly 1 across Fence and latched Empty", opens)
	}
	// Fence closed its transient handle: nothing keeps the Job alive.
	if h, err := openNamedJob(id.Domain); !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		t.Fatalf("openNamedJob after peer Fence err = %v, want ERROR_FILE_NOT_FOUND", err)
	}
}

func peerJobOpenErr(err error) func(string) (windows.Handle, error) {
	return func(string) (windows.Handle, error) { return 0, err }
}

func TestWindowsPeerFenceJobGonePendsUntilSupervisorExit(t *testing.T) {
	proc, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(proc)
	d := &windowsDomain{peer: true, identity: Identity{Domain: "gone"}, proc: proc,
		openJob: peerJobOpenErr(windows.ERROR_FILE_NOT_FOUND)}
	if empty, err := d.Empty(); empty || !errors.Is(err, ErrDomainNotEmpty) {
		t.Fatalf("job-gone live peer Empty() = (%v, %v), want (false, ErrDomainNotEmpty)", empty, err)
	}
	reached := false
	ctx := &fenceBoundaryContext{Context: testContext(t), atWait: func() {
		reached = true
		if d.Probe() != Alive {
			t.Fatal("supervisor must still be unsignaled at wait boundary")
		}
		if err := windows.SetEvent(proc); err != nil {
			t.Fatal(err)
		}
	}}
	terminated := false
	err = d.fence(ctx, func(windows.Handle, uint32) error { terminated = true; return nil }, nil)
	if err != nil || !reached || terminated {
		t.Fatalf("fence = %v, waited = %v, terminated = %v; want pending then nil without terminate", err, reached, terminated)
	}
	if empty, err := d.Empty(); err != nil || !empty {
		t.Fatalf("Empty() after job-gone fence = (%v, %v), want latched (true, nil)", empty, err)
	}
}

func TestWindowsPeerFenceJobGoneUnprovableExitFailsClosed(t *testing.T) {
	d := &windowsDomain{peer: true, identity: Identity{Domain: "gone"}, procUnknown: true,
		openJob: peerJobOpenErr(windows.ERROR_FILE_NOT_FOUND)}
	base, cancel := context.WithCancel(testContext(t))
	defer cancel()
	reached := false
	ctx := &fenceBoundaryContext{Context: base, atWait: func() {
		reached = true
		cancel()
	}}
	err := d.Fence(ctx)
	if !reached || !errors.Is(err, ErrDomainNotEmpty) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Fence = %v, waited = %v; want pending until ctx, then ErrDomainNotEmpty joined with context.Canceled", err, reached)
	}
	d.mu.Lock()
	proven := d.emptyProven
	d.mu.Unlock()
	if proven {
		t.Fatal("unprovable supervisor exit must not latch emptyProven")
	}
}

func TestWindowsDomainEmptyAfterCloseOnceProven(t *testing.T) {
	s := startSupervisor(t)
	if err := s.domain.Fence(testContext(t)); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	if err := s.domain.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if empty, err := s.domain.Empty(); err != nil || !empty {
		t.Fatalf("Empty() after Fence+Close = (%v, %v), want (true, nil)", empty, err)
	}
}

func TestWindowsDomainEmptyAfterCloseUnproven(t *testing.T) {
	s := startSupervisor(t)
	if err := s.domain.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	empty, err := s.domain.Empty()
	if empty || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Empty() after unproven Close = (%v, %v), want (false, os.ErrClosed)", empty, err)
	}
}

func TestWindowsLeaseReleaseAfterDomainCloseOnceProven(t *testing.T) {
	dir := t.TempDir()
	s := startSupervisor(t)
	l, err := New(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var lease *Lease
	closed := false
	t.Cleanup(func() {
		if !closed {
			if lease != nil {
				_ = lease.Abandon()
			}
			_ = l.Close()
		}
	})

	ctx := testContext(t)
	lease, err = l.Acquire(ctx, s.domain)
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if err := s.domain.Fence(ctx); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	if err := s.domain.Close(); err != nil {
		t.Fatalf("domain.Close failed: %v", err)
	}
	if err := lease.ReleaseContext(ctx); err != nil {
		t.Fatalf("ReleaseContext after domain Fence+Close failed: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != ".tmp" {
			t.Fatalf("unexpected entry %q remaining in lane dir after ReleaseContext", entry.Name())
		}
	}

	closed = true
	if err := l.Close(); err != nil {
		t.Fatalf("Lock.Close failed: %v", err)
	}
}

func TestWindowsFenceLatchesEmptyProvenOnlyOnProvenExit(t *testing.T) {
	cases := []struct {
		name      string
		withEvent bool
		procDead  bool
		wantLatch bool
	}{
		{
			name:      "signaled_proc_handle",
			withEvent: true,
			wantLatch: true,
		},
		{
			name:      "zero_proc_handle_unproven",
			wantLatch: false,
		},
		{
			name:      "proc_dead_already_set",
			procDead:  true,
			wantLatch: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var proc windows.Handle
			if tc.withEvent {
				ev, err := windows.CreateEvent(nil, 1, 1, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(ev)
				proc = ev
			}
			d := &windowsDomain{
				job:      1,
				proc:     proc,
				procDead: tc.procDead,
			}
			err := d.fence(testContext(t), func(windows.Handle, uint32) error { return nil }, func() (bool, error) { return true, nil })
			if err != nil {
				t.Fatalf("fence failed: %v", err)
			}
			d.mu.Lock()
			proven := d.emptyProven
			d.mu.Unlock()
			if proven != tc.wantLatch {
				t.Fatalf("emptyProven = %v, want %v", proven, tc.wantLatch)
			}
		})
	}
}
