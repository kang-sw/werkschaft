//go:build browser

package wsdashboard

import (
	"bytes"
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

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// studioLayeredShotsOverride is captured before the package TestMain scrubs
// WS_* variables not on its allowlist, preserving this browser test's
// WS_STUDIO_LAYERED_SHOTS proof directory override.
var studioLayeredShotsOverride = os.Getenv("WS_STUDIO_LAYERED_SHOTS")

const studioLayeredDeskLoopClip = `{
  "schema": "ws-companion-clip/v2",
  "key": "desk_loop",
  "dur": 6.0,
  "loop": true,
  "steps": [
    ["bone", "spine", 0, 0, 0],
    ["at", 1.0],
    ["mark", "base_beat"],
    ["bone", "spine", 2, 0, 0],
    ["at", 3.0],
    ["bone", "spine", 0, 0, 0]
  ]
}
`

const studioLayeredWaveClip = `{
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

// studioLayeredUpdateScript exercises base/overlay layers, clip marks,
// TTL expiry, owner-change despawn, eviction, and live-only ephemeral memory
// in one deterministic smoke-timeline run. Smoke events arrive at fixed
// times: lead:tool_activity 0.30s, ui:idle 1.50s, session:switch 2.05s,
// clip:mark idle/done 2.10s. The clip marks fire wave_peak at ~0.55s and
// base_beat at ~1.00s.
const studioLayeredUpdateScript = `let initialized = false;
let elapsedMs = 0;
let baseSeq = 1;
let spawnSeq = 0;
let mode = "base";
let overlayEnd = -1;
let wroteMemory = false;
let memoryReady = false;
let memoryLeak = false;
let leakSpawned = false;
let switches = 0;

function build(spawns) {
  const st = {
    base: { clip: "desk_loop", loop: true, seq: baseSeq },
    expression: memoryReady ? "happy" : switches >= 2 ? "surprised" : switches === 1 ? "wink" : (mode === "overlay" ? "happy" : "relaxed"),
    gaze: "camera",
  };
  if (mode === "overlay" && elapsedMs <= overlayEnd) {
    st.overlays = [{ id: "greet", clip: "wave_hi", seq: 1, fadeInMs: 80, fadeOutMs: 80 }];
  }
  if (spawns && spawns.length) st.spawns = spawns;
  return st;
}

export function update(dtMs, events, ctx) {
  elapsedMs += dtMs;
  let spawns = [];
  let dirty = false;

  if (ctx.memory) {
    if (ctx.memory.value && ctx.memory.value.phase === "live") {
      if (!memoryReady) { memoryReady = true; dirty = true; }
    } else {
      memoryLeak = true;
    }
  }
  if (!wroteMemory && typeof ctx.setMemory === "function") {
    wroteMemory = true;
    ctx.setMemory({ schema: 1, value: { phase: "live", n: 1 }, ttlMs: 600000 });
  }
  if (memoryLeak && !leakSpawned) {
    leakSpawned = true;
    spawns.push({ id: "memory_leak", seq: ++spawnSeq, kind: "sticker", assetId: "qa_dot", anchor: "head#top", ttlMs: 5000 });
    dirty = true;
  }

  if (mode === "overlay" && elapsedMs >= overlayEnd) {
    mode = "base";
    dirty = true;
  }
  for (const ev of events) {
    if (ev.kind === "lead:tool_activity" && mode === "base") {
      mode = "overlay";
      overlayEnd = elapsedMs + 600;
      dirty = true;
    } else if (ev.kind === "clip:mark") {
      const p = ev.payload || {};
      if (p.mark === "wave_peak") {
        spawns.push({ id: "ttl_dot", seq: ++spawnSeq, kind: "sticker", assetId: "qa_dot", anchor: "palm_r", ttlMs: 700 });
        dirty = true;
      } else if (p.mark === "base_beat") {
        spawns.push({ id: "owner_spark", seq: ++spawnSeq, kind: "particle", assetId: "sparkle", anchor: "head#top", ttlMs: 5000 });
        dirty = true;
      } else if (p.clip === "idle" && p.mark === "done") {
        spawns.push({ id: "final_dot", seq: ++spawnSeq, kind: "sticker", assetId: "qa_dot", anchor: "palm_r", ttlMs: 900 });
        dirty = true;
      }
    } else if (ev.kind === "ui:idle") {
      for (let i = 0; i < 9; i++) {
        spawns.push({ id: "evict_" + i, seq: ++spawnSeq, kind: "sticker", assetId: "qa_dot", anchor: "head#top", ttlMs: 5000 });
      }
      dirty = true;
    } else if (ev.kind === "session:switch" && ev.payload && ev.payload.changed) {
      baseSeq++;
      switches++;
      mode = "base";
      dirty = true;
    }
  }
  if (!initialized) {
    initialized = true;
    return build(spawns);
  }
  if (!dirty) return null;
  return build(spawns);
}
`

func seedStudioLayeredPack(t *testing.T, packRoot, packID string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(packRoot, "clips-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.NRGBA{R: 20, G: 240, B: 40, A: 255})
		}
	}
	var dotPNG bytes.Buffer
	if err := png.Encode(&dotPNG, img); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.MarshalIndent(map[string]any{
		"schema":       "ws-companion-vrm/v1",
		"id":           packID,
		"name":         "Studio layered capture fixture",
		"model":        "model.vrm",
		"stateMachine": companionStateMachineFile,
		"expressionMap": map[string]any{
			"happy":     map[string]any{"preset": "happy"},
			"relaxed":   map[string]any{"preset": "relaxed"},
			"surprised": map[string]any{"preset": "surprised"},
			"wink":      map[string]any{"preset": "wink"},
		},
		"stickers": map[string]any{"qa_dot": map[string]any{"file": "dot.png", "layer": "scene"}},
		"clips_v2": map[string]any{"actions": []any{
			map[string]any{"key": "desk_loop", "loop": true, "duration_s": 6.0, "description": "Looping base with a base_beat mark at 1s"},
			map[string]any{"key": "wave_hi", "loop": false, "duration_s": 0.6, "description": "Masked upper-body wave overlay with a wave_peak mark"},
		}},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"pack.json":                     append(manifest, '\n'),
		"dot.png":                       dotPNG.Bytes(),
		companionStateMachineFile:       []byte(studioLayeredUpdateScript),
		"clips-v2/desk_loop.clip2.json": []byte(studioLayeredDeskLoopClip),
		"clips-v2/wave_hi.clip2.json":   []byte(studioLayeredWaveClip),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(packRoot, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCompanionRigStudioLayeredCaptureBrowser drives Rig Studio Mode D's
// layered replay capture end to end in headless Chromium against the real
// built bundles, state-machine update worker, VRM stage and daemon: clicking
// the Mode D layered-capture button produces a PNG contact sheet with
// deterministic layer/mark/spawn timelines (TTL expiry, owner change, sticker
// eviction) aligned to the sampled tiles, restores the live Studio/simulator
// state and leaves live stage RAM memory and the daemon memory slot untouched,
// and renders the local layered preview alongside a solo baseline. A real SSE
// studio-capture command held at sandbox readiness is bounded-cancelled by its
// deadline with no late upload, preview, mutation or state drift.
// Screenshots (mode-d-controls, layered-preview, layered-preview-events,
// solo-baseline and contact-sheet) land in WS_STUDIO_LAYERED_SHOTS or a
// per-test temp dir.
func TestCompanionRigStudioLayeredCaptureBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	wstestutil.RequirePlaywright(t)
	wsdevassets.Revert()
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing state-machine Studio layered capture")
		}
		t.Skip("frontend build has not run")
	}
	if name, _ := companionRigStudioAuthorAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing Rig Studio layered capture")
		}
		t.Skip("frontend build has not run")
	}
	shots := studioLayeredShotsOverride
	if shots == "" {
		shots = t.TempDir()
	}
	if !filepath.IsAbs(shots) {
		t.Fatal("WS_STUDIO_LAYERED_SHOTS must be absolute")
	}
	fx := startCompanionVrmBrowserFixture(t, "studio-layered", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "studio-layered-vrm1"
		c.Preset = ""
	})
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: "alpha02", SessionKey: "browser-studio-layered-" + id}, nil
	})
	seedStudioLayeredPack(t, filepath.Join(fx.packs, fx.vrm1ID), fx.vrm1ID)

	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/clients":
			_ = json.NewEncoder(w).Encode(map[string]int{"clients": fx.d.companionStudioClients(fx.vrm1ID)})
		case "/publish-layered":
			id := r.URL.Query().Get("capture_id")
			if id == "" {
				http.Error(w, "capture_id required", http.StatusBadRequest)
				return
			}
			deadlineCtx, cancel := wstestutil.ShortTimeoutContext(t, 1500*time.Millisecond)
			defer cancel()
			deadline, ok := deadlineCtx.Deadline()
			if !ok {
				http.Error(w, "deadline unavailable", http.StatusInternalServerError)
				return
			}
			opts := CompanionStudioCaptureOptions{
				Layered: true, LayeredPreset: "smoke", TimesSec: []float64{0, 1, 2, 3},
			}
			connected := fx.d.publishCompanionStudioCaptureAt(fx.vrm1ID, id, opts, "front_side", true, deadline)
			_ = json.NewEncoder(w).Encode(map[string]int{"connected": connected})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(control.Close)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "companion_rig_studio_layered_browser_test.mjs", fx.base, fx.vrm1ID, shots, control.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Rig Studio layered capture browser verification: %v", err)
	}
	for _, want := range []string{"mode-d-controls.png", "layered-preview.png", "layered-preview-events.png", "solo-baseline.png", "contact-sheet.png"} {
		info, statErr := os.Stat(filepath.Join(shots, want))
		if statErr != nil || info.Size() == 0 {
			t.Fatalf("expected screenshot %s in %s: %v", want, shots, statErr)
		}
	}
}
