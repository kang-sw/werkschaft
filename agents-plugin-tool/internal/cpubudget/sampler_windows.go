package cpubudget

import (
	"golang.org/x/sys/windows"
	"time"
	"unsafe"
)

// JobObjectSampler borrows a held handle. Its owner must keep it open until Watch returns.
type JobObjectSampler struct{ job windows.Handle }

func NewJobObjectSampler(job windows.Handle) (*JobObjectSampler, error) {
	s := &JobObjectSampler{job}
	_, err := s.CPUTime()
	return s, err
}
func (s *JobObjectSampler) CPUTime() (time.Duration, error) {
	var a struct {
		TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
		TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
	}
	err := windows.QueryInformationJobObject(s.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&a)), uint32(unsafe.Sizeof(a)), nil)
	if err != nil {
		return 0, err
	}
	return time.Duration(a.TotalUserTime+a.TotalKernelTime) * 100 * time.Nanosecond, nil
}
