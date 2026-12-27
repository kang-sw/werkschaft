//go:build windows

package wslock

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// taskMembers holds mu for every query, as readUsage does, so Close cannot
// release the job handle under it.
func (d *windowsDomain) taskMembers() (members map[int]uint64, degraded bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	job := d.job
	if d.peer && !d.closed {
		h, gone, err := d.openPeerJobLocked()
		if err != nil {
			return nil, true
		}
		if !gone {
			defer windows.CloseHandle(h)
			job = h
		}
	}
	if job == 0 {
		// Same proof as Empty. It stays degraded because the breakaway flags
		// went with the job, so escaped helpers cannot be ruled out.
		if d.emptyProven || d.peer && !d.closed && d.probeLocked() == Dead {
			return map[int]uint64{}, true
		}
		return nil, true
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil)
	degraded = err != nil || jobUsageBreakaway(limits.BasicLimitInformation.LimitFlags)
	pids, err := jobProcessIDs(job)
	if err != nil {
		return nil, true
	}
	members, complete := verifiedMembers(pids, func(pid uint32) (uint64, error) {
		return jobMemberStart(job, pid)
	})
	return members, degraded || !complete
}

// jobMemberStart returns pid's creation time, or zero if it is no longer in job.
// The open process handle pins the pid, so the membership check and the creation
// time describe the same process even if the listed one has exited.
func jobMemberStart(job windows.Handle, pid uint32) (uint64, error) {
	if err := procIsProcessInJob.Find(); err != nil {
		return 0, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return 0, nil // exited since the listing
	}
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(process)
	member, err := isProcessInJob(process, job)
	if err != nil {
		return 0, err
	}
	if !member {
		return 0, nil // the pid was reused
	}
	start, err := processCreationTime(process)
	if err == nil && start == 0 {
		err = errors.New("wslock: zero process creation FILETIME")
	}
	return start, err
}
