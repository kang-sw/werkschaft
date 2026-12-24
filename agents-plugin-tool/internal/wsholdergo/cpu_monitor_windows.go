//go:build windows

package wsholdergo

import (
	"errors"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"golang.org/x/sys/windows"
)

func (p *windowsProcess) CPUResources() (cpubudget.Sampler, func() bool) {
	sampler, err := cpubudget.NewJobObjectSampler(p.job)
	if err != nil {
		return nil, nil
	}
	return sampler, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.closed || p.waited || p.pty {
			return false
		}
		return demoteWindowsJob(p.job)
	}
}

func demoteWindowsJob(job windows.Handle) bool {
	return demoteWindowsJobWith(job, cpuWindowsJobAPI{
		queryLimits: func(job windows.Handle, limits *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			return windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(limits)), uint32(unsafe.Sizeof(*limits)), nil)
		},
		queryMembers: func(job windows.Handle, members *cpuWindowsJobMembers) error {
			return windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(members)), uint32(unsafe.Sizeof(*members)), nil)
		},
		setLimits: func(job windows.Handle, limits *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(limits)), uint32(unsafe.Sizeof(*limits)))
			return err
		},
		open:     windows.OpenProcess,
		priority: windows.GetPriorityClass,
		close:    windows.CloseHandle,
	})
}

type cpuWindowsJobAPI struct {
	queryLimits  func(windows.Handle, *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error
	queryMembers func(windows.Handle, *cpuWindowsJobMembers) error
	setLimits    func(windows.Handle, *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error
	open         func(uint32, bool, uint32) (windows.Handle, error)
	priority     func(windows.Handle) (uint32, error)
	close        func(windows.Handle) error
}

type cpuWindowsJobMembers struct {
	Assigned, Listed uint32
	IDs              [64]uintptr
}

func demoteWindowsJobWith(job windows.Handle, api cpuWindowsJobAPI) bool {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := api.queryLimits(job, &limits); err != nil {
		return false
	}
	// Preserve containment, breakaway and every unrelated existing limit.
	if limits.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS != 0 {
		switch limits.BasicLimitInformation.PriorityClass {
		case windows.IDLE_PRIORITY_CLASS, windows.BELOW_NORMAL_PRIORITY_CLASS:
			return true
		}
	}
	// A Job without an IDLE limit can still contain explicitly IDLE members.
	// One bounded snapshot avoids raising those members or chasing a forking job.
	var members cpuWindowsJobMembers
	if err := api.queryMembers(job, &members); err != nil {
		return false
	}
	if members.Assigned != members.Listed || members.Listed > uint32(len(members.IDs)) {
		return false
	}
	for _, pid := range members.IDs[:members.Listed] {
		process, err := api.open(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_FOUND) {
			continue // The member exited after the snapshot.
		}
		if err != nil {
			return false
		}
		priority, err := api.priority(process)
		closeErr := api.close(process)
		if err != nil || closeErr != nil || priority == windows.IDLE_PRIORITY_CLASS {
			return false
		}
	}
	limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
	limits.BasicLimitInformation.PriorityClass = windows.BELOW_NORMAL_PRIORITY_CLASS
	err := api.setLimits(job, &limits)
	return err == nil
}

func (p *windowsProcess) CPUTimeAfterWait() time.Duration {
	// Job accounting retains exited descendants, including bursts entirely
	// between ticks. The handle is still owned until the monitor joins.
	sampler, err := cpubudget.NewJobObjectSampler(p.job)
	if err != nil {
		return 0
	}
	cpu, _ := sampler.CPUTime()
	return cpu
}
