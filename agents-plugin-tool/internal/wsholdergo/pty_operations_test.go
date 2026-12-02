package wsholdergo

import (
	"context"
	"fmt"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPTYScopedFileOperations(t *testing.T) {
	root := t.TempDir()
	exe, _ := os.Executable()
	identity, err := HashExecutable(exe, nil)
	if err != nil {
		t.Fatal(err)
	}
	serviceCounts, launcherCounts := new(operationCounts), new(operationCounts)
	cr, cw := io.Pipe()
	rr, rw := io.Pipe()
	ended := make(chan error, 1)
	lifetime, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		cw.Close()
		rr.Close()
		select {
		case err := <-ended:
			if err != nil {
				t.Error(err)
			}
		case <-integrationContext(t).Done():
			t.Error("PTY service did not join")
		}
	})
	go func() {
		ended <- ServeHolder(lifetime, ServeOptions{Kind: "pty", CacheDir: root, Executable: identity, Observe: serviceCounts.observe, Bootstrap: &Bootstrap{Control: cr, Ready: rw}})
		rw.Close()
	}()
	var r Record
	if err = decodeTestBootstrap(t, rr, &r); err != nil {
		t.Fatal(err)
	}
	cw.Close()
	rr.Close()
	wantOperations(t, stateOperations(serviceCounts.snapshot()), stateOperations(coreColdOperations()))
	m, err := NewManager(EnsureOptions{Kind: "pty", CacheDir: root, Executable: identity, Observe: launcherCounts.observe})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	c := fixtureEnsure(t, m)
	ctx := integrationContext(t)
	t.Logf("PTY bootstrap cold wrappers=%v; cold manager=%v", serviceCounts.snapshot(), launcherCounts.snapshot())
	beforeFiles := namespaceFiles(t, root)
	record := func(name string, fn func()) {
		t.Helper()
		s, l := serviceCounts.snapshot(), launcherCounts.snapshot()
		fn()
		wantOperations(t, operationDelta(s, serviceCounts.snapshot()), map[string]int{})
		wantOperations(t, operationDelta(l, launcherCounts.snapshot()), map[string]int{})
		t.Logf("%s: holder-state wrappers=0, helper starts=0", name)
	}
	var child Status
	var log *eventLog
	record("warm_spawn", func() {
		log = collect(t, c)
		child = ptySpawn(t, c, "terminal", "interactive")
		waitPTYText(t, log, child.ChildID, "prompt>")
	})
	record("input_output", func() {
		if _, err = c.Stdin(ctx, child.ChildID, child.AttachmentEpoch, []byte("hello\n"), false); err != nil {
			t.Fatal(err)
		}
		waitPTYText(t, log, child.ChildID, "ECHO[hello]")
	})
	record("resize", func() {
		if err = c.Resize(ctx, child.ChildID, child.AttachmentEpoch, 44, 103); err != nil {
			t.Fatal(err)
		}
	})
	record("replay", func() {
		if _, err = c.Replay(ctx, child.ChildID, child.AttachmentEpoch, 0); err != nil {
			t.Fatal(err)
		}
	})
	record("reconnect", func() {
		c.Close()
		c = fixtureEnsure(t, m)
		log = collect(t, c)
		var f Fence
		f, err = c.Attach(ctx, child.ChildID, 0)
		if err != nil {
			t.Fatal(err)
		}
		child.AttachmentEpoch = f.AttachmentEpoch
		if f.Status.PID != child.PID {
			t.Fatal("PID changed")
		}
	})
	record("targeted_stop_exit", func() {
		if err = c.Stop(ctx, child.ChildID, child.AttachmentEpoch); err != nil {
			t.Fatal(err)
		}
		log.waitExit(t, child.ChildID)
	})
	record("ack", func() {
		if err = c.Ack(ctx, child.ChildID); err != nil {
			t.Fatal(err)
		}
	})
	if after := namespaceFiles(t, root); !reflect.DeepEqual(after, beforeFiles) {
		t.Fatalf("per-child files: %v -> %v", beforeFiles, after)
	}
	zero := int64(0)
	before := serviceCounts.snapshot()
	if _, err = c.Shutdown(ctx, ShutdownOptions{GraceMS: &zero}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "PTY retirement record unlinked", func() (bool, string) {
		delta := operationDelta(before, serviceCounts.snapshot())
		return delta["state/unlink"] == 1, fmt.Sprint(delta)
	})
	t.Logf("retirement wrappers=%v", operationDelta(before, serviceCounts.snapshot()))
}
