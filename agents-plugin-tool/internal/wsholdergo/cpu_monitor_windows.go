//go:build windows

package wsholdergo

import (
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
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err != nil {
		return false
	}
	// Preserve containment, breakaway and every unrelated existing limit.
	if limits.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS != 0 {
		switch limits.BasicLimitInformation.PriorityClass {
		case windows.IDLE_PRIORITY_CLASS, windows.BELOW_NORMAL_PRIORITY_CLASS:
			return true
		}
	}
	limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
	limits.BasicLimitInformation.PriorityClass = windows.BELOW_NORMAL_PRIORITY_CLASS
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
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
