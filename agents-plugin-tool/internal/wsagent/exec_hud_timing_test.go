//go:build timing

package wsagent

import (
	"testing"
	"time"
)

func TestExecHUDIdleControlThroughProductionPaths(t *testing.T) {
	testExecHUDStopAndReads(t, func(measure func(string, func()) int64) {
		if measure("control: 2.2 s of nothing", func() { time.Sleep(2200 * time.Millisecond) }) == 0 {
			t.Fatal("idle control saw no harness heartbeat file operations")
		}
	})
}
