package wsdashboard

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	// This bridge exists only in the browser fixture; production exposes capture
	// through MCP. It preserves the actual waiter, SSE, upload and result path.
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/replay" {
			issued := time.Now().UnixMilli()
			if r.URL.Query().Get("stale") == "1" {
				issued = 1
			}
			data, _ := json.Marshal(map[string]any{"capture_id": r.URL.Query().Get("id"), "issued_ms": issued, "hide_props": false})
			fx.d.companionStudioHub(fx.vrm1ID).publish(companionStudioCaptureEvent, data)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		q := r.URL.Query()
		opts := CompanionStudioCaptureOptions{HideProps: q.Get("hide_props") == "true", View: q.Get("view"), Overlay: q.Get("overlay"), TraceBones: q.Get("trace_bones")}
		for key, target := range map[string]any{"trace_steps": &opts.TraceSteps, "frames": &opts.Frames, "start_sec": &opts.StartSec, "end_sec": &opts.EndSec, "times_sec": &opts.TimesSec} {
			if q.Has(key) {
				if err := json.Unmarshal([]byte(q.Get(key)), target); err != nil {
					http.Error(w, key+": "+err.Error(), 400)
					return
				}
			}
		}
		result, err := fx.d.CompanionStudioCapture(r.Context(), "alpha02", opts)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if result.Captured {
			raw, err := os.ReadFile(result.AttachmentPath)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			image, err := png.Decode(bytes.NewReader(raw))
			if err != nil || image.Bounds().Dx() != result.Width || image.Bounds().Dy() != result.Height {
				http.Error(w, "capture PNG did not decode at reported dimensions", 500)
				return
			}
			if result.Overlay == "skeletal_trace" {
				ordinaryOpts := CompanionStudioCaptureOptions{View: result.View, HideProps: opts.HideProps}
				// Ordinary frames must use trace interval endpoints, not range boundaries.
				if result.Mode == "sequence" {
					ordinaryOpts.TimesSec = result.FrameTimesS
				}
				ordinary, err := fx.d.CompanionStudioCapture(r.Context(), "alpha02", ordinaryOpts)
				if err != nil || !ordinary.Captured {
					http.Error(w, fmt.Sprintf("ordinary comparison: %+v %v", ordinary, err), 500)
					return
				}
				ordinaryRaw, err := os.ReadFile(ordinary.AttachmentPath)
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				normal, err := png.Decode(bytes.NewReader(ordinaryRaw))
				if err != nil || normal.Bounds() != image.Bounds() {
					http.Error(w, "ordinary comparison dimensions", 500)
					return
				}
				rgb := func(x, y int, ordinary bool) [3]float64 {
					source := image
					if ordinary {
						source = normal
					}
					r, g, b, _ := source.At(x, y).RGBA()
					return [3]float64{float64(r >> 8), float64(g >> 8), float64(b >> 8)}
				}
				near := func(c, p [3]float64) bool {
					return math.Abs(c[0]-p[0]) <= 40 && math.Abs(c[1]-p[1]) <= 40 && math.Abs(c[2]-p[2]) <= 40
				}
				palette := [][3]float64{{56, 189, 248}, {251, 146, 60}, {226, 248, 240}, {244, 63, 94}, {12, 14, 18}}
				distance := func(a, b [3]float64) float64 { return math.Abs(a[0]-b[0]) + math.Abs(a[1]-b[1]) + math.Abs(a[2]-b[2]) }
				cols, blockW, blockH, tileH := 2, 512, 480, 456
				angles := 1
				if result.View == "front_side" {
					angles = 2
					blockW = 1024
					cols = 1
					if result.FrameCount > 3 {
						cols = 2
					}
				}
				if result.View == "quad" {
					angles = 4
					blockW = 1024
					blockH = 960
				}
				if result.Mode == "single" {
					cols = 1
					tileH = 464
				}
				for frame := 0; frame < result.FrameCount; frame++ {
					for angle := 0; angle < angles; angle++ {
						x, y := frame%cols*blockW, 48+frame/cols*blockH+24
						if result.View == "quad" {
							x += angle % 2 * 512
							y += angle / 2 * (tileH + 24)
						} else {
							x += angle * 512
						}
						bg := rgb(x, y, false)
						cyan, amber, ghost := 0, 0, 0
						ghostContrast, normalContrast := 0.0, 0.0
						for py := y; py < y+tileH; py++ {
							for px := x; px < x+512; px++ {
								c := rgb(px, py, false)
								if near(c, palette[0]) {
									cyan++
								}
								if near(c, palette[1]) {
									amber++
								}
								traceColor := false
								for _, p := range palette {
									if near(c, p) {
										traceColor = true
										break
									}
								}
								d := distance(c, bg)
								n := distance(rgb(px, py, true), bg)
								// Ignore backdrop noise and trace/halo colors. Ten RGB units
								// admit faint ghost fragments; compare identical pixel positions.
								if !traceColor && d > 10 && n > 40 {
									ghost++
									ghostContrast += d
									normalContrast += n
								}
							}
						}
						// Twenty pixels per side tolerates AA and side-view overlap.
						// A 1.5x contrast ratio conservatively tests the 22% ghost.
						if cyan < 20 || amber < 20 || ghost < 20 || normalContrast <= ghostContrast*1.5 {
							http.Error(w, fmt.Sprintf("trace frame %d angle %d: cyan=%d amber=%d ghost=%d contrast ghost=%.1f normal=%.1f", frame, angle, cyan, amber, ghost, ghostContrast, normalContrast), 500)
							return
						}
					}
				}
			}
			if result.Mode == "sequence" && result.FrameCount >= 2 {
				if result.Width > 2048 || result.Height > 2048 {
					http.Error(w, "sequence exceeds 2048px", 500)
					return
				}
				blockWidth := 512
				if result.View == "front_side" || result.View == "quad" {
					blockWidth = 1024
				}
				cols := result.Width / blockWidth
				digests := map[[32]byte]bool{}
				for frame := 0; frame < result.FrameCount; frame++ {
					x, y := frame%cols*blockWidth, 48+frame/cols*480+24
					hash := sha256.New()
					colors := map[[4]uint32]bool{}
					for py := y; py < y+456; py++ {
						for px := x; px < x+blockWidth; px++ {
							r, g, b, a := image.At(px, py).RGBA()
							colors[[4]uint32{r, g, b, a}] = true
							hash.Write([]byte{byte(r >> 8), byte(g >> 8), byte(b >> 8), byte(a >> 8)})
						}
					}
					if len(colors) < 2 {
						http.Error(w, "empty frame "+strconv.Itoa(frame), 500)
						return
					}
					var digest [32]byte
					copy(digest[:], hash.Sum(nil))
					digests[digest] = true
				}
				if len(digests) < 2 {
					http.Error(w, "sequence frame pixels do not vary", 500)
					return
				}
			}
		}
		writeJSON(w, http.StatusOK, result)
	}))
	defer bridge.Close()
	downloadDir := t.TempDir()
	legacyPath := filepath.Join(dir, "clips", "legacy_wave.clip.json")
	before := sha256.Sum256(legacy)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-4pane.browser.cjs",
		fx.base, fx.vrm0ID, fx.vrm1ID, fx.packs, downloadDir, bridge.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("4-pane browser: %v", err)
	}
	// Chromium has closed all Studio tabs. Observe SSE teardown before asking
	// for another capture; the unavailable result must not create an attachment.
	wstestutil.Wait(t, "Studio capture clients disconnected", func() (bool, string) {
		n := fx.d.companionStudioClients(fx.vrm1ID)
		return n == 0, fmt.Sprintf("connected clients: %d", n)
	})
	unavailable, captureErr := fx.d.CompanionStudioCapture(ctx, "alpha02", CompanionStudioCaptureOptions{})
	if captureErr != nil || unavailable.Connected || unavailable.Captured || unavailable.AttachmentURL != "" || unavailable.Note == "" {
		t.Fatalf("closed Studio capture = %+v, err=%v", unavailable, captureErr)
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
