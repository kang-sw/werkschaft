//go:build timing && !windows

package mcp

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
)

// Linux RSS is supporting evidence only; never label missing Windows IO as zero.
func boardSearchBenchProcess(b testing.TB) boardSearchBenchCounters {
	b.Helper()
	if runtime.GOOS != "linux" {
		b.Skip("RSS sampler requires Linux or Windows")
	}
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		b.Fatal(err)
	}
	var virtual, resident int64
	if _, err := fmt.Fscan(strings.NewReader(string(raw)), &virtual, &resident); err != nil {
		b.Fatal(err)
	}
	return boardSearchBenchCounters{rss: resident * int64(os.Getpagesize())}
}
