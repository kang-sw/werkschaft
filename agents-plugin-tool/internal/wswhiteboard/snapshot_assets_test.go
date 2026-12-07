package wswhiteboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestImageViewerAssetsPinnedEmbedded(t *testing.T) {
	old := generatedOverlayScript.Load()
	RegisterGeneratedOverlayScript(func() ([]byte, error) { return []byte("embedded-broker-marker"), nil })
	t.Cleanup(func() { generatedOverlayScript.Store(old) })
	wsdevassets.Revert()
	expected, err := ImageViewerAssets()
	if err != nil {
		t.Fatal(err)
	}
	devTree(t)
	root := wsdevassets.Current().Root
	path := filepath.Join(root.Dir(), "internal/wsdashboard/assets/generated/ws-overlay-broker-classic.mjs")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("live-broker-marker"), 0o644); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(string) { reads.Add(1) })
	defer restore()
	got, err := ImageViewerAssets()
	if err != nil {
		t.Fatal(err)
	}
	if got != expected || !strings.Contains(string(got.ViewerScript), "embedded-broker-marker") {
		t.Fatal("standalone viewer followed the live broker")
	}
	if reads.Load() != 0 {
		t.Fatalf("viewer made %d live reads", reads.Load())
	}
}

func TestGeneratedAssetsMissingLiveBrokerAndView(t *testing.T) {
	oldBroker, oldView := generatedOverlayScript.Load(), generatedViewScript.Load()
	t.Cleanup(func() { generatedOverlayScript.Store(oldBroker); generatedViewScript.Store(oldView) })
	RegisterGeneratedOverlayScript(func() ([]byte, error) { return []byte("broker"), nil })
	RegisterGeneratedViewScript(func() ([]byte, error) { return []byte("view"), nil })
	devTree(t)
	snap := wsdevassets.Current()
	for _, item := range []struct {
		rel      string
		provider *func() ([]byte, error)
	}{
		{"internal/wsdashboard/assets/generated/ws-overlay-broker-classic.mjs", generatedOverlayScript.Load()},
		{devGeneratedViewScript, generatedViewScript.Load()},
	} {
		_, err := readLiveGenerated(snap, item.rel, item.provider)
		if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), filepath.Base(item.rel)) {
			t.Fatalf("missing carried %s: %v", item.rel, err)
		}
	}
	if _, err := loadAssetsFor(snap); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("live page swallowed missing broker: %v", err)
	}
	missing := func() ([]byte, error) { return nil, fs.ErrNotExist }
	if _, err := readLiveGenerated(snap, devGeneratedViewScript, &missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("module absent from both should remain optional: %v", err)
	}
}
