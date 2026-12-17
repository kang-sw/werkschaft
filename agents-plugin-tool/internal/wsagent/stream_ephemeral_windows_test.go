//go:build windows

package wsagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	minJobProcessSlots = 8
	maxJobProcessSlots = 256
)

type jobProcessIDListHeader struct {
	Assigned uint32
	Listed   uint32
}

// queryJobProcessIDs grows an aligned JobObjectBasicProcessIdList buffer on
// ERROR_MORE_DATA until it holds the complete member list.
func queryJobProcessIDs() ([]uintptr, error) {
	headerBytes := int(unsafe.Sizeof(uint32(0)) * 2)
	pidBytes := int(unsafe.Sizeof(uintptr(0)))
	slots := minJobProcessSlots
	for {
		words := make([]uintptr, (headerBytes+slots*pidBytes+pidBytes-1)/pidBytes)
		size := uint32(headerBytes + slots*pidBytes)
		err := windows.QueryInformationJobObject(0, windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&words[0])), size, nil)
		if err != nil {
			if errors.Is(err, windows.ERROR_MORE_DATA) && slots < maxJobProcessSlots {
				slots *= 2
				if slots > maxJobProcessSlots {
					slots = maxJobProcessSlots
				}
				continue
			}
			return nil, fmt.Errorf("query writer job members (slots %d): %w", slots, err)
		}
		header := (*jobProcessIDListHeader)(unsafe.Pointer(&words[0]))
		if header.Listed != header.Assigned || int(header.Assigned) > slots {
			return nil, fmt.Errorf("incomplete writer job member list: assigned %d, listed %d, slots %d",
				header.Assigned, header.Listed, slots)
		}
		listed := unsafe.Slice((*uintptr)(unsafe.Add(unsafe.Pointer(&words[0]), headerBytes)), int(header.Listed))
		pids := make([]uintptr, len(listed))
		copy(pids, listed)
		return pids, nil
	}
}

func snapshotProcessNames() (map[uint32]string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("create process snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, fmt.Errorf("first process entry: %w", err)
	}
	names := make(map[uint32]string)
	for {
		names[entry.ProcessID] = windows.UTF16ToString(entry.ExeFile[:])
		if err := windows.Process32Next(snap, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return names, nil
			}
			return nil, fmt.Errorf("next process entry: %w", err)
		}
	}
}

func formatJobMembers(pids []uintptr, names map[uint32]string) string {
	members := make([]string, len(pids))
	for i, pid := range pids {
		name, ok := names[uint32(pid)]
		if !ok {
			name = "<missing from snapshot>"
		}
		members[i] = fmt.Sprintf("%d(%s)", pid, name)
	}
	return "[" + strings.Join(members, ", ") + "]"
}

// A null job handle queries this process's immediate job. A runner's
// enclosing job would also contain the launcher, so require exactly
// the ephemeral root and this writer in the kill-on-close job, plus at
// most one hidden conhost.exe created by CREATE_NO_WINDOW.
func checkEphemeralWriterContainment(t *testing.T) {
	t.Helper()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(0, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err != nil {
		t.Fatalf("query writer job limits: %v", err)
	}
	if flags := limits.BasicLimitInformation.LimitFlags; flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
		t.Fatalf("writer job lacks kill-on-close, flags %#x", flags)
	}
	pids, err := queryJobProcessIDs()
	if err != nil {
		t.Fatal(err)
	}
	names, err := snapshotProcessNames()
	if err != nil {
		t.Fatalf("writer job members %s: %v", formatJobMembers(pids, nil), err)
	}
	members := formatJobMembers(pids, names)
	root := uintptr(os.Getppid())
	writer := uintptr(os.Getpid())
	var hasRoot, hasWriter bool
	var extras []uintptr
	for _, pid := range pids {
		if _, ok := names[uint32(pid)]; !ok {
			t.Fatalf("writer job members %s: PID %d missing from process snapshot (exited or unknown)", members, pid)
		}
		switch pid {
		case root:
			hasRoot = true
		case writer:
			hasWriter = true
		default:
			extras = append(extras, pid)
		}
	}
	if !hasRoot || !hasWriter || len(extras) > 1 {
		t.Fatalf("writer job members %s, want root %d, writer %d, and at most one conhost.exe",
			members, root, writer)
	}
	if len(extras) == 0 {
		return
	}
	extra := extras[0]
	extraName := names[uint32(extra)]
	if !strings.EqualFold(filepath.Base(extraName), "conhost.exe") {
		t.Fatalf("writer job members %s: unexpected extra PID %d (%q), want only conhost.exe",
			members, extra, extraName)
	}
}

func TestEphemeralWindowsJobExplicitStop(t *testing.T) {
	t.Parallel()
	testEphemeralWindowsJob(t, true)
}

func TestEphemeralWindowsJobNaturalExit(t *testing.T) {
	t.Parallel()
	testEphemeralWindowsJob(t, false)
}

func testEphemeralWindowsJob(t *testing.T, explicitStop bool) {
	t.Helper()
	cmd := testEphemeralStreamTree(t, explicitStop)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_SUSPENDED == 0 {
		t.Fatal("root did not start suspended for job assignment")
	}
}
