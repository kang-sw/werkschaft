//go:build !windows

package wscomputeruse

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRemoteRejectsFIFOSeqFileBeforeSpawn(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	r := remoteRequest(t, "local", "-f", "pipe")
	if err := syscall.Mkfifo(filepath.Join(r.WorkDir, "pipe"), 0600); err != nil {
		t.Skipf("mkfifo unsupported: %v", err)
	}
	if _, err := m.Run(context.Background(), r); err == nil {
		t.Fatal("FIFO sequence file accepted")
	}
	if len(h.events) != 0 || len(f.opList()) != 0 {
		t.Fatalf("FIFO rejection spawned: events=%d ops=%q", len(h.events), f.opList())
	}
}
