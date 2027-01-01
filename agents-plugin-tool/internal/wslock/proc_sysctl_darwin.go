//go:build darwin

package wslock

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	darwinKernProc           = 14
	darwinKernProcAll        = 0
	darwinProcIdleSlots      = 2
	darwinProcBufferMaxBytes = 8 << 20
)

// darwinProcPool retains only idle scratch, never process-table results.
// Active leases do not wait for another capture or its consumers.
type darwinProcPool struct {
	sysctl func(buf []unix.KinfoProc, n *uintptr) error
	idle   chan *darwinProcLease
}

func newDarwinProcPool(sysctl func(buf []unix.KinfoProc, n *uintptr) error) *darwinProcPool {
	return &darwinProcPool{sysctl: sysctl, idle: make(chan *darwinProcLease, darwinProcIdleSlots)}
}

var darwinProcBuffers = newDarwinProcPool(darwinProcSysctl)

// acquire grants exclusive scratch ownership. Each caller must immediately
// defer lease.release() and finish deriving owned data before releasing.
func (p *darwinProcPool) acquire() *darwinProcLease {
	select {
	case lease := <-p.idle:
		return lease
	default:
		return &darwinProcLease{pool: p}
	}
}

type darwinProcLease struct {
	pool *darwinProcPool
	buf  []unix.KinfoProc
	n    uintptr // reusable oldlen storage for the native call
}

// release ends ownership exactly once; the lease must not be used afterward.
func (l *darwinProcLease) release() {
	if cap(l.buf) > darwinProcBufferMaxBytes/unix.SizeofKinfoProc {
		l.buf = nil
	} else {
		// KinfoProc includes pointer slots. Clear even records outside the
		// last returned view (including partial writes on error or panic)
		// before making this backing array available to another caller.
		clear(l.buf[:cap(l.buf)])
	}
	l.n = 0
	select {
	case l.pool.idle <- l:
	default:
	}
}

// snapshot is compatible with the injected snapshot provider signature.
// Its view expires on the next snapshot on this lease or on release.
// Every call probes and reads anew; only a read ENOMEM retries the probe.
func (l *darwinProcLease) snapshot() ([]unix.KinfoProc, error) {
	for {
		l.n = 0
		if err := l.pool.sysctl(nil, &l.n); err != nil {
			return nil, err
		}
		if l.n == 0 {
			return nil, nil
		}
		if l.n%unix.SizeofKinfoProc != 0 {
			return nil, fmt.Errorf("sysctl() returned a size of %d, which is not a multiple of %d", l.n, unix.SizeofKinfoProc)
		}

		probed := l.n
		count := probed / unix.SizeofKinfoProc
		if count > uintptr(cap(l.buf)) {
			l.buf = make([]unix.KinfoProc, count)
		} else {
			l.buf = l.buf[:count]
		}
		// oldlen is exactly the fresh probe, never the retained capacity.
		if err := l.pool.sysctl(l.buf, &l.n); err != nil {
			if err == unix.ENOMEM {
				continue
			}
			return nil, err
		}
		if l.n%unix.SizeofKinfoProc != 0 {
			return nil, fmt.Errorf("sysctl() returned a size of %d, which is not a multiple of %d", l.n, unix.SizeofKinfoProc)
		}
		if l.n > probed {
			return nil, fmt.Errorf("sysctl() returned a size of %d, which exceeds the probed size of %d", l.n, probed)
		}
		valid := l.n / unix.SizeofKinfoProc
		return l.buf[:valid:valid], nil
	}
}

// Read-only by convention. Darwin's kern.proc.all MIB is {CTL_KERN, 14, 0}.
var darwinProcMIB = [...]int32{unix.CTL_KERN, darwinKernProc, darwinKernProcAll}

func darwinProcSysctl(buf []unix.KinfoProc, n *uintptr) error {
	_, _, err := darwinProcCall(darwinProcSysctlAddr,
		uintptr(unsafe.Pointer(&darwinProcMIB[0])), uintptr(len(darwinProcMIB)),
		uintptr(unsafe.Pointer(unsafe.SliceData(buf))), uintptr(unsafe.Pointer(n)), 0, 0)
	runtime.KeepAlive(buf)
	runtime.KeepAlive(n)
	if err != 0 {
		return err
	}
	return nil
}

// Release builds are cgo-free; follow the libSystem syscall bridge rather
// than issuing a raw Darwin syscall or linking to x/sys's private wrapper.
//
//go:linkname darwinProcCall syscall.syscall6
//go:uintptrescapes
func darwinProcCall(fn, a1, a2, a3, a4, a5, a6 uintptr) (uintptr, uintptr, syscall.Errno)

//go:cgo_import_dynamic wslock_libc_sysctl sysctl "/usr/lib/libSystem.B.dylib"
var darwinProcSysctlAddr uintptr
