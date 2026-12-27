//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
)

// The pack script answers clip:mark and mail:received events through the update
// contract: m1 spawns a scene sticker on palm_r and a sparkle on the palm
// midpoint, m_end swaps the base clip so the script's own spawns lose their
// owner, and mail:received spawns the pack-owned mail_new cue on laptop#top.
const clipMarkSpawnScript = `let cur = { clip: "mark_qa", seq: 1 }, last = null, n = 0;
export function update(dtMs, events, ctx) {
  const spawns = [];
  for (const e of events || []) {
    if (e.kind === "clip:mark") {
      if (e.payload.mark === "m1") {
        n++;
        spawns.push(
          { id: "palm", seq: n, kind: "sticker", assetId: "qa_dot", anchor: "palm_r", ttlMs: 9000 },
          { id: "mid", seq: n, kind: "particle", assetId: "sparkle", anchor: ["midpoint", "palm_l", "palm_r"], ttlMs: 9000 },
        );
      }
      if (e.payload.mark === "m_end") cur = { clip: "std:motion/nod", seq: 2 };
    } else if (e.kind === "mail:received") {
      if (ctx?.notifications?.autoCues === false || ctx?.notifications?.disabled?.includes("mail_new")) continue;
      n++;
      spawns.push({ id: "cue_mail_new", seq: n, kind: "particle", assetId: "mail_new", anchor: "laptop#top", ttlMs: 2400 });
    }
  }
  if (!spawns.length && cur === last) return null;
  last = cur;
  return spawns.length ? { base: cur, spawns } : { base: cur };
}
`

const clipMarkSpawnClip = `{"schema":"ws-companion-clip/v2","key":"mark_qa","dur":5,"steps":[["at",0],["blend","std:motion/wave",{"dur":2.68}],["at",0.4],["mark","m1"],["at",4.6],["mark","m_end"]]}`

// TestCompanionClipV2BrowserSpawn drives the live clip-mark spawn path in
// Chromium: a Clip V2 clip with marks, an update-contract pack script, a pack
// sticker and a midpoint preset. It asserts anchor following, depth testing,
// pop() and owner cleanup, and with WS_CLIP_V2_QA_SHOTS captures the 14 presets
// on dark and light stages next to the approved mockup.
func TestCompanionClipV2BrowserSpawn(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	shots := os.Getenv("WS_CLIP_V2_QA_SHOTS")
	if shots != "" && (!filepath.IsAbs(shots) || os.Getenv("WS_VRM0_SAMPLE") == "" || os.Getenv("WS_VRM1_SAMPLE") == "") {
		t.Fatal("WS_CLIP_V2_QA_SHOTS requires an absolute directory and both real VRM fixtures")
	}
	fx := startCompanionVrmBrowserFixture(t, "mark-spawn")
	// The dashboard shell reads the lock projection on load.
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		fx.d.SetLockService(nil)
		if err := projection.Close(); err != nil {
			t.Error(err)
		}
	})
	fx.d.SetLockService(wakeLockService{projection})
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if dx, dy := x-32, y-32; dx*dx+dy*dy <= 30*30 {
				img.Set(x, y, color.NRGBA{R: 230, G: 40, B: 90, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "clips-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"dot.png":                     buf.Bytes(),
		companionStateMachineFile:     []byte(clipMarkSpawnScript),
		"clips-v2/mark_qa.clip2.json": []byte(clipMarkSpawnClip),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := json.Marshal(map[string]any{
		"schema": "ws-companion-vrm/v1", "id": fx.vrm1ID, "name": "VRM 1 Fixture", "model": "model.vrm",
		"stateMachine": companionStateMachineFile,
		"stickers":     map[string]any{"qa_dot": map[string]any{"file": "dot.png", "size_m": 0.08, "layer": "scene"}},
		"clips_v2":     map[string]any{"actions": []any{map[string]any{"key": "mark_qa", "expose": true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	mockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261206", "companion-pop-stickers", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fx.d.PublishCompanionBrainStateKeyed("brain_mail_recv", "alpha01", "cue-mail")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-clip-mark-spawn.browser.cjs", fx.base, shots, fx.vrm1ID, mockup, control.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Companion clip-mark spawn browser verification: %v", err)
	}
}
