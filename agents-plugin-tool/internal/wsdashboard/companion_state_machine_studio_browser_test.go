//go:build browser

package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// companionSMStudioReplyID is the session the Studio co-author is bound to;
// the docked stage runs in alpha01, so the two never share a frame.
const companionSMStudioReplyID = "alpha02"

// TestCompanionStateMachineStudioBrowser drives Rig Studio's Event Simulator
// in headless Chromium against a local VRM pack with no state-machine.js:
// the built-in engine answers presets, custom JSON and the sequence table;
// "Start from built-in" PUTs the reference script; agent file edits plus
// Notify reach Studio over SSE, which smoke-tests each revision and posts the
// result into the binding (read back as <ws-studio-context>); a hostile
// script falls back to the watchdog; a NUL-byte file shows state-machine-error
// in the log; and the docked stage in another tab hot-swaps every revision
// over the BroadcastChannel. Screenshots land in WS_SM_STUDIO_SHOTS (default
// a temp dir) as studio-sim-dark.png and studio-sim-light.png.
func TestCompanionStateMachineStudioBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	wsdevassets.Revert()
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the state-machine Studio")
		}
		t.Skip("frontend build has not run")
	}
	if name, _ := companionRigStudioAuthorAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the Rig Studio simulator")
		}
		t.Skip("frontend build has not run")
	}
	fx := startCompanionVrmBrowserFixture(t, "sm-studio", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "sm-studio-vrm1"
		c.Preset = ""
	})
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: companionSMStudioReplyID, SessionKey: "browser-sm-studio-" + id}, nil
	})
	shots := os.Getenv("WS_SM_STUDIO_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	script := filepath.Join(fx.packs, fx.vrm1ID, companionStateMachineFile)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-state-machine-studio.browser.cjs", fx.base, fx.vrm1ID, shots)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr, transcript bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		transcript.WriteString(line + "\n")
		if !strings.HasPrefix(line, "QA ") {
			continue
		}
		var request struct {
			ID      int
			Op, Raw string
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "QA ")), &request); err != nil {
			t.Fatal(err)
		}
		var actionErr error
		// "agent" is the co-author's file write plus Notify, the path a real
		// agent edit takes; "context" only reads the binding back.
		if request.Op == "agent" {
			if actionErr = os.WriteFile(script, []byte(request.Raw), 0o644); actionErr == nil {
				actionErr = fx.d.NotifyCompanionStudioFiles(companionSMStudioReplyID)
			}
		}
		ack := map[string]any{"id": request.ID, "context": fx.d.CompanionStudioContext(companionSMStudioReplyID)}
		if actionErr != nil {
			ack["error"] = actionErr.Error()
		}
		if err := json.NewEncoder(input).Encode(ack); err != nil {
			t.Fatal(err)
		}
	}
	_ = input.Close()
	err = cmd.Wait()
	t.Log(transcript.String() + stderr.String())
	if scanErr := scanner.Err(); scanErr != nil {
		t.Fatal(scanErr)
	}
	if err != nil {
		t.Fatalf("state-machine Studio browser: %v", err)
	}
}
