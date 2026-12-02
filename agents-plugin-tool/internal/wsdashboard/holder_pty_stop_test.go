//go:build linux || darwin || windows

package wsdashboard

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

func stopNativeFixture(t *testing.T) (*termFixture, *nativeLogBuffer) {
	t.Helper()
	h := newTermGoHub(t, filepath.Join(t.TempDir(), wsholder.DirName), 0)
	runtime := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	seedInstalledPiRuntime(t, runtime)
	registry := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(registry.Close)
	shell := terminalNativeShell(t)
	log := &nativeLogBuffer{}
	page := startPageFixture(t, withHolders(h), func(o *DaemonOptions) {
		o.Log = log
		o.PiRuntime = runtime
		o.AccountSlots = registry
		o.terminalShell = func() terminalShell { return shell }
		o.piLoginCommand = func(string) (string, []string, error) { return shell.Argv[0], shell.Argv[1:], nil }
	})
	return &termFixture{pageFixture: page, manager: h}, log
}

func TestHolderPTYStopAbsentAndRepeatedRoute(t *testing.T) {
	f, _ := stopNativeFixture(t)
	if code, body := f.do(t, http.MethodPost, "/holders/gp-absent/stop", ""); code != http.StatusNotFound {
		t.Fatalf("absent PTY Stop: %d %s", code, body)
	}
	info := f.create(t, "{}")
	for i, want := range []int{http.StatusNoContent, http.StatusNotFound} {
		if code, body := f.do(t, http.MethodPost, "/holders/"+info.ID+"/stop", ""); code != want {
			t.Fatalf("Stop %d: %d %s", i, code, body)
		}
	}
}

func TestTerminalPTYReapAfterExternalStop(t *testing.T) {
	f, log := stopNativeFixture(t)
	info := f.create(t, "{}")
	term := f.d.terminals.get(info.ID)
	hold := term.join(0)
	if hold == nil {
		t.Fatal("terminal already sealed")
	}
	defer term.leave(hold)
	// Direct hub retirement leaves registry cleanup to the actual reap path.
	if err := f.manager.Stop(info.ID); err != nil {
		t.Fatal(err)
	}
	nativeTermWait(t, "external Stop exit delivered", func() bool {
		term.mu.Lock()
		defer term.mu.Unlock()
		return term.exited
	})
	term.leave(hold)
	nativeTermWait(t, "reap marks stopped and synchronizes registry", func() bool {
		term.stopMu.Lock()
		stopped := term.stopped
		term.stopMu.Unlock()
		f.d.terminals.mu.Lock()
		_, present := f.d.terminals.byID[info.ID]
		f.d.terminals.mu.Unlock()
		return stopped && !present
	})
	if strings.Contains(log.String(), "reap terminal "+info.ID) {
		t.Fatalf("already retired child caused reap retry: %s", log.String())
	}
}

func TestPiLoginPTYCleanupAfterExternalStop(t *testing.T) {
	f, log := stopNativeFixture(t)
	status := nativePiStart(t, f, "external-stop")
	att := f.d.piLogin.activeByAttempt(status.Attempt)
	if att == nil {
		t.Fatal("missing login attempt")
	}
	viewer := dialPiLoginWS(t, f.base, f.d, status.WSPath)
	viewer.waitText(t, "READY")
	defer viewer.conn.Close()
	// Hold the controller's finalization boundary while an external owner reaps
	// the holder. Its exit callback waits here, just as a concurrent cancel does.
	f.d.piLogin.finalMu.Lock()
	defer f.d.piLogin.finalMu.Unlock()
	if err := f.manager.Stop(att.holderID); err != nil {
		t.Fatal(err)
	}
	final := f.d.finalizePiLoginLocked(att, "cancelled", "", nil, false, false)
	if final.State != "cancelled" || f.d.piLogin.activeByAttempt(status.Attempt) != nil {
		t.Fatalf("cleanup retained active attempt: %+v", final)
	}
	if _, err := os.Stat(att.dir); !os.IsNotExist(err) {
		t.Fatalf("cleanup retained staging directory: %v", err)
	}
	if strings.Contains(log.String(), "stop pi-login holder "+att.holderID) {
		t.Fatalf("already retired login caused cleanup error: %s", log.String())
	}
}
