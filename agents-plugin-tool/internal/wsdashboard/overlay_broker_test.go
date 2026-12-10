package wsdashboard

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestOverlayBrokerModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const name = "ws-overlay-broker-classic.mjs"
	const body = "window.WsOverlayBroker = {registerFrame() {}};"
	if err := os.WriteFile(filepath.Join(gen, name), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, name); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	// The standalone viewer stays embedded even while the live broker differs.
	assets, err := wswhiteboard.ImageViewerAssets()
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Revert()
	embedded, err := wswhiteboard.ImageViewerAssets()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(assets.ViewerScript), []byte(body)) || assets != embedded {
		t.Fatal("standalone viewer followed the live broker")
	}
}
