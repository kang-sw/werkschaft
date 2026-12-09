package wsostelemetry

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	hostKernel           = windows.NewLazySystemDLL("kernel32.dll")
	getSystemTimes       = hostKernel.NewProc("GetSystemTimes")
	globalMemoryStatusEx = hostKernel.NewProc("GlobalMemoryStatusEx")
	hostPDH              = windows.NewLazySystemDLL("pdh.dll")
	pdhOpenQuery         = hostPDH.NewProc("PdhOpenQueryW")
	pdhAddCounter        = hostPDH.NewProc("PdhAddEnglishCounterW")
	pdhCollect           = hostPDH.NewProc("PdhCollectQueryData")
	pdhFormatted         = hostPDH.NewProc("PdhGetFormattedCounterValue")
	pdhCloseQuery        = hostPDH.NewProc("PdhCloseQuery")
)

const pdhFmtDouble = 0x00000200

type memoryStatus struct {
	Length, MemoryLoad                                 uint32
	TotalPhys, AvailPhys, TotalPageFile, AvailPageFile uint64
	TotalVirtual, AvailVirtual, AvailExtendedVirtual   uint64
}

func NewHostSampler() Sampler { return newWinHostSampler(realWinHostOps()) }

func filetimeTicks(f windows.Filetime) uint64 {
	return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime)
}

func realWinHostOps() winHostOps {
	return winHostOps{
		systemTimes: func() (uint64, uint64, uint64, bool) {
			var idle, kernel, user windows.Filetime
			ok, _, _ := getSystemTimes.Call(
				uintptr(unsafe.Pointer(&idle)),
				uintptr(unsafe.Pointer(&kernel)),
				uintptr(unsafe.Pointer(&user)),
			)
			if ok == 0 {
				return 0, 0, 0, false
			}
			return filetimeTicks(idle), filetimeTicks(kernel), filetimeTicks(user), true
		},
		memoryStatus: func() (uint64, uint64, bool) {
			mem := memoryStatus{Length: uint32(unsafe.Sizeof(memoryStatus{}))}
			ok, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem)))
			if ok == 0 {
				return 0, 0, false
			}
			return mem.TotalPhys, mem.AvailPhys, true
		},
		pdhAvailable: func() bool {
			for _, proc := range []*windows.LazyProc{pdhOpenQuery, pdhAddCounter, pdhCollect, pdhFormatted, pdhCloseQuery} {
				if proc.Find() != nil {
					return false
				}
			}
			return true
		},
		pdhOpen: func() (uintptr, bool) {
			var query uintptr
			status, _, _ := pdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&query)))
			if status != 0 {
				return 0, false
			}
			return query, true
		},
		pdhAddCounter: func(query uintptr, path string) (uintptr, bool) {
			name, err := windows.UTF16PtrFromString(path)
			if err != nil {
				return 0, false
			}
			var counter uintptr
			status, _, _ := pdhAddCounter.Call(query, uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&counter)))
			if status != 0 {
				return 0, false
			}
			return counter, true
		},
		pdhCollect: func(query uintptr) bool {
			status, _, _ := pdhCollect.Call(query)
			return status == 0
		},
		pdhFormatted: func(counter uintptr) (float64, bool) {
			var value struct {
				status  uint32
				padding uint32
				value   float64
			}
			status, _, _ := pdhFormatted.Call(counter, pdhFmtDouble, 0, uintptr(unsafe.Pointer(&value)))
			return value.value, status == 0 && value.status <= 1
		},
		pdhClose: func(query uintptr) {
			pdhCloseQuery.Call(query)
		},
	}
}
