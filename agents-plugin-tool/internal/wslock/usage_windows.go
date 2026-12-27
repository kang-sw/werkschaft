//go:build windows

package wslock

import (
	"errors"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procUsageMemoryInfo = modKernel32.NewProc("K32GetProcessMemoryInfo")
	usagePIDBuffers     = sync.Pool{New: func() any {
		buf := make([]uintptr, 64)
		return &buf
	}}
)

func readUsage(peers []usagePeer, readings []UsageReading) {
	for i, p := range peers {
		if p.domain == nil {
			continue
		}
		d, ok := p.domain.(*windowsDomain)
		if !ok {
			readings[i].Unavailable = UsageUnsupported
			continue
		}
		r := d.readUsage()
		r.Attempt = p.attempt
		readings[i] = r
	}
}

// readUsage keeps the borrowed job handle under mu for ALL queries, including
// PID enumeration and working sets. Close zeroes job under the same mu before
// releasing it, so no query can race a closed or recycled handle. Peers open
// the named Job transiently and close it before mu is released.
func (d *windowsDomain) readUsage() UsageReading {
	d.mu.Lock()
	defer d.mu.Unlock()
	r := UsageReading{}
	job := d.job
	if d.peer && !d.closed {
		h, gone, err := d.openPeerJobLocked()
		if err != nil {
			r.Unavailable = jobUsageReason(err)
			return r
		}
		if !gone {
			defer windows.CloseHandle(h)
			job = h
		}
	}
	if job == 0 {
		r.Unavailable = UsageNoHandle
		return r
	}
	var accounting struct {
		User, Kernel, PeriodUser, PeriodKernel int64
		PageFaults, Total, Active, Terminated  uint32
		ReadOps, WriteOps, OtherOps            uint64
		ReadBytes, WriteBytes, OtherBytes      uint64
	}
	const jobBasicAndIO = 8
	err := windows.QueryInformationJobObject(job, jobBasicAndIO,
		uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
	available := err == nil
	if available {
		r.CPU = time.Duration(accounting.User+accounting.Kernel) * 100 * time.Nanosecond
		r.ReadBytes, r.WriteBytes = accounting.ReadBytes, accounting.WriteBytes
		r.Procs = int(accounting.Active)
	} else {
		r.Unavailable = jobUsageReason(err)
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err == nil {
		// Breakaway flags describe potentially partial accounting. Keep usable
		// counters and flag them rather than replacing them with job_breakaway.
		r.Breakaway = jobUsageBreakaway(limits.BasicLimitInformation.LimitFlags)
	}

	buf := usagePIDBuffers.Get().(*[]uintptr)
	defer func() { usagePIDBuffers.Put(buf) }()
	const jobBasicPIDList = 3
	// Bound retries if the job is forking faster than its PID list can be read.
	for retry := 0; retry < 8; retry++ {
		b := *buf
		err := windows.QueryInformationJobObject(job, jobBasicPIDList,
			uintptr(unsafe.Pointer(&b[0])), uint32(len(b)*int(unsafe.Sizeof(b[0]))), nil)
		header := (*struct{ Assigned, Listed uint32 })(unsafe.Pointer(&b[0]))
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			*buf = make([]uintptr, jobPIDBufferWords(len(b), int(header.Assigned), int(unsafe.Sizeof(b[0]))))
			continue
		}
		if err != nil {
			break
		}
		offset := 8 / int(unsafe.Sizeof(b[0]))
		count := min(int(header.Listed), len(b)-offset)
		if !available {
			r.Procs = count
		}
		available = true
		for _, pid := range b[offset : offset+count] {
			r.MemBytes += usageWorkingSet(uint32(pid))
		}
		break
	}
	if available {
		r.Unavailable = ""
	}
	return r
}

func usageWorkingSet(pid uint32) uint64 {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(process)
	if procUsageMemoryInfo.Find() != nil {
		return 0
	}
	var counters struct {
		Size, PageFaults                         uint32
		PeakWorkingSet, WorkingSet               uintptr
		QuotaPeakPagedPool, QuotaPagedPool       uintptr
		QuotaPeakNonPagedPool, QuotaNonPagedPool uintptr
		PagefileUsage, PeakPagefileUsage         uintptr
	}
	counters.Size = uint32(unsafe.Sizeof(counters))
	ok, _, _ := procUsageMemoryInfo.Call(uintptr(process),
		uintptr(unsafe.Pointer(&counters)), uintptr(counters.Size))
	if ok == 0 {
		return 0
	}
	return uint64(counters.WorkingSet)
}

// JobProcessIDs queries membership while holding the handle's lifecycle lock.
func (d *windowsDomain) JobProcessIDs() ([]uint32, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, os.ErrClosed
	}
	job := d.job
	if d.peer {
		h, gone, err := d.openPeerJobLocked()
		if err != nil {
			return nil, err
		}
		if !gone {
			defer windows.CloseHandle(h)
			job = h
		}
	}
	if job == 0 {
		return nil, os.ErrClosed
	}
	return jobProcessIDs(job)
}

// jobProcessIDs lists job's members. The caller keeps the handle open.
func jobProcessIDs(job windows.Handle) ([]uint32, error) {
	buf := make([]uintptr, 64)
	for retry := 0; retry < 8; retry++ {
		err := windows.QueryInformationJobObject(job, 3, uintptr(unsafe.Pointer(&buf[0])), uint32(len(buf)*int(unsafe.Sizeof(buf[0]))), nil)
		header := (*struct{ Assigned, Listed uint32 })(unsafe.Pointer(&buf[0]))
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			buf = make([]uintptr, jobPIDBufferWords(len(buf), int(header.Assigned), int(unsafe.Sizeof(buf[0]))))
			continue
		}
		if err != nil {
			return nil, err
		}
		offset := 8 / int(unsafe.Sizeof(buf[0]))
		ids := make([]uint32, min(int(header.Listed), len(buf)-offset))
		for i := range ids {
			ids[i] = uint32(buf[offset+i])
		}
		return ids, nil
	}
	return nil, windows.ERROR_MORE_DATA
}
