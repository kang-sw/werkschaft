package wsdashboard

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const studioMixerDeskLoopClip = `{
  "schema": "ws-companion-clip/v2",
  "key": "desk_loop",
  "dur": 2.0,
  "loop": true,
  "steps": [
    ["mark", "intro"],
    ["bone", "spine", 0, 0, 0],
    ["at", 0.5],
    ["mark", "groove"],
    ["bone", "spine", 3, 0, 0],
    ["at", 1.5],
    ["mark", "outro"],
    ["bone", "spine", -2, 0, 0]
  ]
}
`

const studioMixerWaveOverlayClip = `{
  "schema": "ws-companion-clip/v2",
  "key": "wave_hi",
  "dur": 0.6,
  "loop": false,
  "fade": [0.08, 0.08],
  "mask": "upper",
  "steps": [
    ["bone", "rightUpperArm", 0, 0, -20],
    ["at", 0.25],
    ["mark", "wave_peak"],
    ["bone", "rightUpperArm", 0, 0, -60],
    ["at", 0.6],
    ["bone", "rightUpperArm", 0, 0, -20]
  ]
}
`

const studioMixerUpdateScript = `let initialized = false;
let overlaySeq = 0;

export function update(dtMs, events, ctx) {
  let dirty = false;
  let mode = null;
  for (const ev of events) {
    if (ev.kind === "lead:tool_activity") {
      overlaySeq++;
      mode = "overlay";
      dirty = true;
    } else if (ev.kind === "lead:state_change" && ev.payload && ev.payload.phase === "replying") {
      mode = "section";
      dirty = true;
    } else if (ev.kind === "session:switch" && ev.payload && ev.payload.changed) {
      if (ctx.pendingLaptopSwap) ctx.swapLaptop();
      mode = "base";
      dirty = true;
    } else if (ev.kind === "clip:mark" && ev.payload && ev.payload.mark === "wave_peak") {
      mode = "marked";
      dirty = true;
    }
  }
  if (!initialized) {
    initialized = true;
    return { base: { clip: "desk_loop", loop: true }, expression: "relaxed", gaze: "camera" };
  }
  if (!dirty) return null;
  if (mode === "overlay") {
    return {
      base: { clip: "desk_loop", loop: true },
      overlays: [{ id: "greet", clip: "wave_hi", seq: overlaySeq, fadeInMs: 80, fadeOutMs: 80 }],
      expression: "happy",
    };
  }
  if (mode === "section") {
    return { base: { clip: "desk_loop", section: "groove", loop: true, crossfadeMs: 120 } };
  }
  if (mode === "marked") {
    return {
      base: { clip: "desk_loop", loop: true },
      overlays: [{ id: "greet", clip: "wave_hi", seq: overlaySeq, fadeInMs: 80, fadeOutMs: 80 }],
      expression: "surprised",
    };
  }
  return { base: { clip: "desk_loop", loop: true }, expression: "relaxed" };
}
`

func seedStudioMixerPack(t *testing.T, packRoot string) {
	t.Helper()
	clipsDir := filepath.Join(packRoot, "clips-v2")
	if err := os.MkdirAll(clipsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clipsDir, "desk_loop.clip2.json"), []byte(studioMixerDeskLoopClip), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clipsDir, "wave_hi.clip2.json"), []byte(studioMixerWaveOverlayClip), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packRoot, companionStateMachineFile), []byte(studioMixerUpdateScript), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(packRoot, "pack.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["stateMachine"] = companionStateMachineFile
	clipsV2, _ := manifest["clips_v2"].(map[string]any)
	if clipsV2 == nil {
		clipsV2 = map[string]any{}
	}
	existing, _ := clipsV2["actions"].([]any)
	actions := append(existing,
		map[string]any{"key": "desk_loop", "loop": true, "duration_s": 2.0, "description": "Looping base with named groove section"},
		map[string]any{"key": "wave_hi", "loop": false, "duration_s": 0.6, "description": "Masked upper-body one-shot wave overlay"},
	)
	clipsV2["actions"] = actions
	manifest["clips_v2"] = clipsV2
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, append(encoded, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCompanionRigStudioMixerBrowser verifies Rig Studio simulator parity in
// headless Chromium against a local VRM pack with a declarative `update`
// state-machine script: looping base layer, masked one-shot overlay re-triggered
// by seq, named section playback, zero Worker update-result traffic on holds,
// clip:mark + pendingLaptopSwap/swapLaptop round-trip, and untouched Studio
// selection/playhead/play state during and after simulator playback.
func TestCompanionRigStudioMixerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	SetDevAssets(nil)
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the Rig Studio mixer")
		}
		t.Skip("frontend build has not run")
	}
	if name, _ := companionRigStudioAuthorAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the Rig Studio mixer")
		}
		t.Skip("frontend build has not run")
	}
	fx := startCompanionVrmBrowserFixture(t, "studio-mixer", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "studio-mixer-vrm1"
		c.Preset = ""
	})
	seedStudioMixerPack(t, filepath.Join(fx.packs, fx.vrm1ID))

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-mixer.browser.cjs", fx.base, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Rig Studio layered mixer browser verification: %v", err)
	}
}
