//go:build browser

package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const captureLegacyMain = "dashboard-d1b5d06d15df02796eafd68b.js"
const captureLegacyFrame = "dashboard-2b1f0e5ee9d303ed52fbe13d.js"
const captureLegacyMainSHA = "d1b5d06d15df02796eafd68b49a3d57eb9133b725f0ec8476855d94d5e54ca07"
const captureLegacyFrameSHA = "2b1f0e5ee9d303ed52fbe13da0f2c77c98ff6e2126361bb0cb6b0fec4fb76ce1"
const captureExpiryPNGSHA = "6b7fa434f92a8b80aab02d9bf1a12e49ffcae424e4013a1c4f68b67e3d2bbcd0"

// TestCaptureRecoveryLegacyCancelExpiry uses an explicitly supplied, immutable
// pre-feature renderer bundle with the current isolated Go server, not an old
// daemon. Missing inputs are fatal once legacy mode is selected.
func TestCaptureRecoveryLegacyCancelExpiry(t *testing.T) {
	bundle := os.Getenv("WS_CAMERA_LEGACY_BUNDLE")
	if bundle == "" {
		t.Skip("opt in with WS_CAMERA_LEGACY_BUNDLE containing the pinned 3de23e63b4 scripts")
	}
	if testing.Short() {
		t.Fatal("explicit legacy acceptance requires browser mode")
	}
	wstestutil.RequirePlaywright(t)
	for name, hash := range map[string]string{captureLegacyMain: captureLegacyMainSHA, captureLegacyFrame: captureLegacyFrameSHA} {
		body, err := os.ReadFile(filepath.Join(bundle, name))
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(body)) != hash {
			t.Fatalf("legacy script pin mismatch: %s", name)
		}
		if bytes.Contains(body, []byte("ws.dashboard.recovery.capture")) {
			t.Fatalf("legacy script knows protected recovery: %s", name)
		}
	}
	ensurePlaywrightBrowsersPath(t)
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	inbox := sessionInbox(f.dir, "livesession")
	config, err := json.Marshal(map[string]string{
		"base": f.base, "inbox": inbox, "bundle": bundle,
		"main": a.data.ScriptFile, "frame": a.data.FrameScriptFile,
		"oldMain": captureLegacyMain, "oldFrame": captureLegacyFrame,
		"oldMainSHA": captureLegacyMainSHA, "oldFrameSHA": captureLegacyFrameSHA,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/capture-recovery.browser.cjs", string(config))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var original, receipt, originalRef string
	var aged, swept, completed bool
	var protocolErr error
	encoder := json.NewEncoder(stdin)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		t.Log(line)
		var event struct {
			Control string `json:"control"`
			ID      string `json:"id"`
			Ref     string `json:"ref"`
			AckID   string `json:"ackID"`
			Case    string `json:"case"`
			Passed  bool   `json:"passed"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			protocolErr = fmt.Errorf("invalid fixture event: %w", err)
			continue
		}
		if event.Passed && event.Case == "legacy cancelled Desktop expiry" {
			completed = true
		}
		if event.Control == "" {
			continue
		}
		controlErr := func() error {
			if !wsinbox.ValidAttachmentName(event.Ref) || strings.ContainsAny(event.ID, "/\\") || event.ID == "" {
				return fmt.Errorf("invalid fixture attachment identity")
			}
			switch event.Control {
			case "register":
				if original != "" {
					return fmt.Errorf("duplicate original registration")
				}
				raw, err := os.ReadFile(filepath.Join(inbox, event.ID+".json"))
				if err != nil {
					return err
				}
				var entry wsinbox.Entry
				if err := json.Unmarshal(raw, &entry); err != nil {
					return err
				}
				if len(entry.Images) != 1 || len(entry.ImageNums) != 1 || entry.ImageNums[0] != 9 ||
					entry.Images[0] != filepath.Join(wsinbox.AttachmentsDir(inbox), event.Ref) {
					return fmt.Errorf("original entry attachment association mismatch")
				}
				original, receipt, originalRef = entry.Images[0], event.ID, event.Ref
			case "age":
				if original == "" || receipt != event.ID || originalRef != event.Ref || aged {
					return fmt.Errorf("age does not identify the registered cancellation")
				}
				if _, err := os.Stat(filepath.Join(inbox, receipt+".json")); !os.IsNotExist(err) {
					return fmt.Errorf("cancel did not remove original message: %v", err)
				}
			case "sweep":
				if !aged || swept || receipt != event.ID || originalRef != event.Ref ||
					event.AckID == "" || strings.ContainsAny(event.AckID, "/\\") {
					return fmt.Errorf("sweep does not identify the aged cancellation")
				}
				raw, err := os.ReadFile(filepath.Join(inbox, event.AckID+".json"))
				if err != nil {
					return err
				}
				var entry wsinbox.Entry
				if err := json.Unmarshal(raw, &entry); err != nil {
					return err
				}
				if len(entry.Parts) != 1 || entry.Parts[0] != "legacy unrelated text" || len(entry.Images) != 0 {
					return fmt.Errorf("legacy writer did not send only unrelated text")
				}
				if _, err := os.Stat(original); !os.IsNotExist(err) {
					return fmt.Errorf("old unrelated send did not sweep original PNG: %v", err)
				}
				swept = true
				return nil
			default:
				return fmt.Errorf("unknown fixture control")
			}
			data, err := os.ReadFile(original)
			if err != nil {
				return err
			}
			if len(data) != 70 || fmt.Sprintf("%x", sha256.Sum256(data)) != captureExpiryPNGSHA {
				return fmt.Errorf("registered original PNG bytes mismatch")
			}
			if event.Control == "age" {
				old := time.Now().Add(-25 * time.Hour)
				if err := os.Chtimes(original, old, old); err != nil {
					return err
				}
				info, err := os.Stat(original)
				if err != nil || !info.ModTime().Before(time.Now().Add(-24*time.Hour)) {
					return fmt.Errorf("PNG aging did not commit: %v", err)
				}
				aged = true
			}
			return nil
		}()
		if controlErr != nil && protocolErr == nil {
			protocolErr = controlErr
		}
		reply := map[string]any{"ok": controlErr == nil, "control": event.Control, "id": event.ID, "ref": event.Ref}
		if err := encoder.Encode(reply); err != nil && protocolErr == nil {
			protocolErr = err
		}
	}
	_ = stdin.Close()
	waitErr := cmd.Wait()
	if stderr.Len() > 0 {
		t.Log(stderr.String())
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if protocolErr != nil {
		t.Fatal(protocolErr)
	}
	if waitErr != nil {
		t.Fatalf("legacy cancellation expiry: %v", waitErr)
	}
	if !aged || !swept || !completed {
		t.Fatalf("legacy case incomplete: aged=%t swept=%t completed=%t", aged, swept, completed)
	}
}
