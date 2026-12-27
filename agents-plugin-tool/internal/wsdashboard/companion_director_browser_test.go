//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
)

// Reuse the Puppeteer's live shell/VRM harness, but publish through the daemon
// so the test covers SSE delivery as well as the directed mixer and pop paths.
func TestCompanionDirectorLayersPopBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	fx := startCompanionVrmBrowserFixture(t, "director")
	// The dashboard shell reads the lock projection on load; without a bound
	// lock service /api/locks answers 503.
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
	if err := os.MkdirAll(filepath.Join(dir, "clips-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"schema": "ws-companion-vrm/v1", "id": fx.vrm1ID, "name": "Director fixture", "model": "model.vrm",
		"stateMachine": companionStateMachineFile,
		"clips_v2": map[string]any{"actions": []any{
			map[string]any{"key": "director_body", "expose": true},
			map[string]any{"key": "director_accent", "expose": true},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"pack.json": manifest,
		companionStateMachineFile: []byte(`let started = false;
export function update() {
  if (started) return null;
  started = true;
  return {base:{clip:"std:motion/idle"}};
}`),
		"clips-v2/director_body.clip2.json":   []byte(`{"schema":"ws-companion-clip/v2","key":"director_body","dur":6,"loop":true,"fade":[0,0],"steps":[["mark","entry"],["bone","head",8,0,0]]}`),
		"clips-v2/director_accent.clip2.json": []byte(`{"schema":"ws-companion-clip/v2","key":"director_accent","dur":6,"loop":true,"mask":"upper","blend":"add","fade":[0,0],"steps":[["bone","head",0,5,0]]}`),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fx.d.PublishCompanionCommand(CompanionCommand{
			SessionID: "alpha01", Clip: "director_body", Section: "entry", Overlay: "director_accent",
			Pop: &CompanionPop{ID: "sweat"}, TTLms: 10000,
		}) {
			http.Error(w, "command rejected", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-director.browser.cjs", fx.base, fx.vrm1ID, control.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Companion director browser verification: %v", err)
	}
}
