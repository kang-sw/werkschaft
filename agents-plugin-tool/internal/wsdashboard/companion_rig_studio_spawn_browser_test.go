//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const studioMarkSpawnScript = `let base = null, seq = 0;
export function update(dt, events, ctx) {
  let spawns, dirty = false;
  for (const e of events) {
    if (e.kind === "lead:tool_activity") { base = {clip:"mark_qa",seq:++seq}; dirty = true; }
    if (e.kind === "clip:mark" && e.payload.mark === "m1") {
      spawns = [{id:"scripted_dot",seq:++seq,kind:"sticker",assetId:"qa_dot",anchor:"palm_r",ttlMs:3000}];
      dirty = true;
    }
  }
  return dirty ? {base,spawns} : null;
}
`

func TestCompanionRigStudioSpawnBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the headless Studio fixture")
	}
	wsdevassets.Revert()
	if name, _ := companionRigStudioAuthorAsset(); name == "" {
		t.Skip("build the frontend before running the Studio fixture")
	}
	fx := startCompanionVrmBrowserFixture(t, "studio-spawn")
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.NRGBA{R: 230, G: 40, B: 90, A: 255})
		}
	}
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, img); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "clips-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"schema": "ws-companion-vrm/v1", "id": fx.vrm1ID, "name": "Studio spawn fixture", "model": "model.vrm",
		"stateMachine": companionStateMachineFile,
		"stickers":     map[string]any{"qa_dot": map[string]any{"file": "dot.png", "layer": "scene"}},
		"clips_v2":     map[string]any{"actions": []any{map[string]any{"key": "mark_qa", "expose": true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"pack.json": manifest, "dot.png": pngBytes.Bytes(), companionStateMachineFile: []byte(studioMarkSpawnScript),
		"clips-v2/mark_qa.clip2.json": []byte(clipMarkSpawnClip),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-spawn.browser.cjs", fx.base, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Studio mark/spawn browser verification: %v", err)
	}
}
