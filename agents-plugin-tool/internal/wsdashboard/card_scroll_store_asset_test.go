package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestCardScrollStoreOptionalModule(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	_, missingErr := generatedAssetFrom(root, cardScrollStoreModule)
	assertMissingGeneratedModule(t, cardScrollStoreModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, err := read(cardScrollStoreModule)
	assertMissingOptionalModuleRead(t, cardScrollStoreModule, got, err)
	const body = "window.WsCardScrollStore = {};\n"
	if err := writeLiveAsset(t, filepath.Join(gen, cardScrollStoreModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(cardScrollStoreModule); err != nil || string(got) != body {
		t.Fatalf("live card scroll store = %q, %v", got, err)
	}
	if len(seen) != 0 {
		t.Fatalf("generated module reached wrapped reader: %v", seen)
	}
}

func TestCardScrollStorePagePlacement(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, cardScrollStoreModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("WsCardScrollStore =")) {
		t.Fatal("classic module must publish the store instance")
	}
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if string(a.data.CardScrollStoreScript) != string(raw) {
		t.Fatal("shell head must receive the generated module")
	}
	for label, bundle := range map[string]string{
		"CardsScript":     string(a.data.CardsScript),
		"FrameScriptFile": a.files[a.data.FrameScriptFile].body,
	} {
		storeAt := strings.Index(bundle, string(raw))
		if storeAt < 0 {
			t.Fatalf("%s lacks the store", label)
		}
		for _, file := range append([]string{"gallery.js"}, cardsScriptFiles...) {
			part, err := embeddedDashboardAsset(file)
			if err != nil {
				t.Fatal(err)
			}
			at := strings.Index(bundle, string(part))
			if at < storeAt+len(raw) {
				t.Fatalf("%s: %s must follow the store (store=%d fragment=%d)", label, file, storeAt, at)
			}
		}
	}
	f := startPageFixture(t)
	for _, path := range []string{"/", "/s/livesession"} {
		code, shell := get(t, f.base+path)
		if code != 200 {
			t.Fatalf("%s: status %d", path, code)
		}
		at := strings.Index(shell, string(raw))
		head := strings.Index(shell, "<head>")
		headEnd := strings.Index(shell, "</head>")
		frame := strings.Index(shell, "<iframe")
		if at <= head || at+len(raw) >= headEnd || frame <= headEnd {
			t.Fatalf("%s: store must be in head before session iframe: head=%d store=%d end=%d frame=%d", path, head, at, headEnd, frame)
		}
	}
}
