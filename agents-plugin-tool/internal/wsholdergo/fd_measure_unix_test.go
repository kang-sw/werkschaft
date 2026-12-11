//go:build linux || darwin

package wsholdergo

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// Opt-in suite instrumentation measures real descriptors without invoking GC:
// finalizers must not conceal missing explicit ownership cleanup.
func init() {
	measureHolderFDs = func(label string) func() {
		if os.Getenv("WS_HOLDER_MEASURE_FDS") == "" {
			return func() {}
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		ln.Close() // Initialize the runtime poller first.
		count := func() int {
			if runtime.GOOS == "darwin" {
				n := 0
				for fd := 0; fd < 10240; fd++ {
					if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
						n++
					}
				}
				return n
			}
			path := "/dev/fd"
			if runtime.GOOS == "linux" {
				path = "/proc/self/fd"
			}
			entries, err := os.ReadDir(path)
			if err != nil {
				panic(err)
			}
			return len(entries) - 1 // ReadDir's own descriptor.
		}
		before := count()
		var peak atomic.Int64
		peak.Store(int64(before))
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					n := int64(count())
					if n > peak.Load() {
						peak.Store(n)
					}
				}
			}
		}()
		return func() {
			close(stop)
			<-done
			after := count()
			fmt.Fprintf(os.Stderr, "holder FDs %s: before=%d after=%d net=%d sampled_peak=%d\n", label, before, after, after-before, peak.Load())
		}
	}
}
