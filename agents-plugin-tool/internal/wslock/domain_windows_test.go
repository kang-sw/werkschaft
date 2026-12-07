//go:build windows

package wslock

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"
	"unsafe"

	"github.com/google/uuid"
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
