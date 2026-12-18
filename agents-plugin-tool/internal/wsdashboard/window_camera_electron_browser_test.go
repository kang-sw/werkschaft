//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// The package TestMain removes unknown WS_* variables. Retain only this
// harness's opt-in controls before that isolation, then pass them only to its
// subprocess; do not widen the shared environment allowlist.
var cameraElectronEnv = map[string]string{
	"WS_ELECTRON_ACCEPTANCE": os.Getenv("WS_ELECTRON_ACCEPTANCE"),
	"WS_ELECTRON_BINARY":     os.Getenv("WS_ELECTRON_BINARY"),
	"WS_ELECTRON_EVIDENCE":   os.Getenv("WS_ELECTRON_EVIDENCE"),
	"WS_ELECTRON_NO_SANDBOX": os.Getenv("WS_ELECTRON_NO_SANDBOX"),
}

// Run from agents-plugin-tool after building frontend and installing desktop:
//
//	WS_REQUIRE_FRONTEND_BUILD=1 WS_ELECTRON_ACCEPTANCE=1 go test -tags browser -count=1 -timeout 6m \
//	  ./internal/wsdashboard -run '^TestWindowCameraElectronAcceptance$' -v
//
// WS_ELECTRON_EVIDENCE optionally selects the parent of fresh evidence folders.
// Exercises real shortcut entry, shell review and pinned Apply with the current
// preload, then the arm-only preload and the historical rect-capture peers.
// This starts only an isolated page fixture, never the installed Desktop/daemon.
func TestWindowCameraElectronAcceptance(t *testing.T) {
	runWindowElectronAcceptance(t, false)
}

// Exercise the production path bridge even on hosts without native window focus.
func TestComposerFileDropElectronAcceptance(t *testing.T) {
	runWindowElectronAcceptance(t, true)
}

func runWindowElectronAcceptance(t *testing.T, composerOnly bool) {
	t.Helper()
	if cameraElectronEnv["WS_ELECTRON_ACCEPTANCE"] != "1" {
		t.Skip("set WS_ELECTRON_ACCEPTANCE=1 for real Electron acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	script, err := filepath.Abs("../../desktop/test/acceptance/window-camera.electron.cjs")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, script, f.base)
	if composerOnly {
		cmd.Args = append(cmd.Args, "--composer-file-drop-only")
	}
	link, err := f.d.LoginLink("/s/livesession")
	if err != nil {
		t.Fatal(err)
	}
	// Exchange the isolated fixture's one-use login link just as Desktop does.
	// Keep it out of argv, evidence and process output.
	cmd.Stdin = strings.NewReader(link)
	cmd.Env = os.Environ()
	for key, value := range cameraElectronEnv {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	out, err := cmd.CombinedOutput()
	// Even a failed navigation can include the one-use login URL.
	log := strings.ReplaceAll(string(out), link, "[fixture login]")
	t.Log(log)
	if err != nil {
		t.Fatalf("real Electron acceptance: %v", err)
	}
	if !strings.Contains(log, "\nPASS composer.binary-drop-local-mention {") {
		t.Fatal("missing Electron composer file drop PASS")
	}
	if composerOnly != strings.Contains(log, "ACCEPTANCE PASS 1 named checks;") {
		t.Fatal("Electron acceptance ran the wrong check set")
	}
}
