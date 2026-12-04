package wsdashboard

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// The fixture generator is shared with the original Studio suite. Optional
// real avatars are read only into temporary pack storage, never the checkout.
func TestCompanionRigStudio4PaneBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	for _, alias := range [][2]string{{"WS_STUDIO_TEST_VRM_10", "WS_VRM1_SAMPLE"}, {"WS_STUDIO_TEST_VRM_0X", "WS_VRM0_SAMPLE"}} {
		if value := os.Getenv(alias[0]); value != "" {
			t.Setenv(alias[1], value)
		}
	}
	shots := os.Getenv("WS_STUDIO_CAPTURE_DIR")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_STUDIO_CAPTURE_DIR must be absolute")
	}
	fx := startCompanionVrmBrowserFixture(t, "fourpane", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "auto"
		c.Preset = ""
	})
	legacy := []byte(companionTestClipJSON("legacy_wave", false, ""))
	manifest := []byte(fmt.Sprintf(`{"schema":"ws-companion-vrm/v1","id":%q,"name":"Workbench local","model":"model.vrm","autoMatch":{"harnesses":["claude"]},"actions":[%s]}`,
		fx.vrm1ID, companionTestEntryJSON("legacy_wave", "clip", "Legacy wave", true, "")))
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	companionTestWriteFile(t, dir, "pack.json", manifest)
	companionTestWriteFile(t, dir, "clips/legacy_wave.clip.json", legacy)
	companionTestWriteFile(t, filepath.Join(fx.packs, fx.vrm0ID), companionSidecarName,
		[]byte(`{"source":"https://example.test/official.zip","kind":"zip","version":"1","installedAt":"2026-12-01T00:00:00Z"}`))
	fx.d.companionPacks.reload(fx.d.companionOptions())
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		reply := "alpha05"
		switch id {
		case fx.vrm1ID:
			reply = "alpha02"
		case "fourpane-import":
			reply = "alpha03"
		case fx.vrm0ID:
			reply = "alpha04"
		}
		return CompanionStudioSession{ReplyID: reply, SessionKey: "fourpane-" + id}, nil
	})
	// A real retained reply is rendered and sanitized by the conversation page.
	actions := `<ws:act name="studio.clip.focus" clip="legacy_wave" t="0.5">Focus seconds</ws:act>

<ws:act name="studio.clip.focus" clip="legacy_wave" frame="15">Focus frame</ws:act>

<ws:act name="studio.bone.select" gizmo="look" bone="head">Select head</ws:act>

<ws:act name="studio.bone.select" gizmo="prop" bone="smartphone">Select phone target</ws:act>

<ws:act name="studio.tab.open" tab="calibration" prop="laptop">Calibrate laptop</ws:act>

<ws:act name="studio.sm.focus" event="approval">Approval event</ws:act>

<ws:act name="studio.export.open">Export checklist</ws:act>

<ws:act name="other.unknown">Unknown action</ws:act>`
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(fx.page.dir, "alpha02")),
		[]wslive.RingEntry{{Kind: wslive.RingReply, Text: actions}}); err != nil {
		t.Fatal(err)
	}
	downloadDir := t.TempDir()
	legacyPath := filepath.Join(dir, "clips", "legacy_wave.clip.json")
	before := sha256.Sum256(legacy)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-4pane.browser.cjs",
		fx.base, fx.vrm0ID, fx.vrm1ID, fx.packs, downloadDir)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("4-pane browser: %v", err)
	}
	after, err := os.ReadFile(legacyPath)
	if err != nil || !bytes.Equal(after, legacy) {
		t.Fatalf("v1 backup changed: %v", err)
	}
	t.Logf("v1 backup preserved byte-for-byte SHA-256 %x", before)
	// Inspect the browser's downloaded archive rather than making another export.
	raw, err := os.ReadFile(filepath.Join(downloadDir, "export.zip"))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range archive.File {
		if f.Name == fx.vrm1ID+"/clips/legacy_wave.clip.json" {
			t.Fatal("uncatalogued v1 backup leaked into export")
		}
	}
	if _, err := companionPreparedExport(t, raw, fx.vrm1ID, companionCacheCap); err != nil {
		t.Fatalf("downloaded archive preparation: %v", err)
	}
	t.Log("downloaded archive: validated; uncatalogued v1 backup excluded")
}
