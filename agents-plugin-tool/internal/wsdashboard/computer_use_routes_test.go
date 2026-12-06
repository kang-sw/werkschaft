package wsdashboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsdevassets"
)

type computerUseSettingsTestHost struct {
	installs int
	err      error
}

func (*computerUseSettingsTestHost) Handler() http.Handler      { return http.NotFoundHandler() }
func (*computerUseSettingsTestHost) Start(func(string, string)) {}
func (*computerUseSettingsTestHost) InboxChanged(string)        {}
func (*computerUseSettingsTestHost) Close()                     {}
func (*computerUseSettingsTestHost) ComputerUseStatus(context.Context) wscomputeruse.Status {
	return wscomputeruse.Status{Available: true, Path: "/tool/gotto-hando", Version: "0.2.1"}
}
func (h *computerUseSettingsTestHost) InstallComputerUse(ctx context.Context) (wscomputeruse.Status, error) {
	h.installs++
	return h.ComputerUseStatus(ctx), h.err
}

func TestComputerUseSettingsRoutes(t *testing.T) {
	host := &computerUseSettingsTestHost{}
	d := &Daemon{agents: host}
	mux := http.NewServeMux()
	d.registerComputerUseRoutes(mux)
	for _, tc := range []struct {
		method, path, origin, remote string
		want                         int
	}{
		{"GET", "/api/computer-use", "", "127.0.0.1:1234", 200},
		{"GET", "/api/computer-use", "http://other.test", "127.0.0.1:1234", 403},
		{"GET", "/api/computer-use", "", "192.0.2.1:1234", 403},
		{"POST", "/api/computer-use/install", "http://localhost:9876", "127.0.0.1:1234", 200},
		{"POST", "/api/computer-use/install", "http://other.test", "127.0.0.1:1234", 403},
		{"POST", "/api/computer-use/install", "http://localhost:9876", "192.0.2.1:1234", 403},
		{"GET", "/api/computer-use/install", "", "127.0.0.1:1234", 405},
	} {
		r := httptest.NewRequest(tc.method, "http://localhost:9876"+tc.path, nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s origin=%s remote=%s: %d %s", tc.method, tc.path, tc.origin, tc.remote, w.Code, w.Body)
		}
	}
	if host.installs != 1 {
		t.Fatalf("untrusted request installed: %d", host.installs)
	}
	host.err = errors.New("checksum mismatch")
	r := httptest.NewRequest("POST", "http://localhost:9876/api/computer-use/install", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Origin", "http://localhost:9876")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 502 || !strings.Contains(w.Body.String(), "checksum mismatch") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestComputerUseGeneratedModuleFromDevRoot(t *testing.T) {
	root := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	moduleDir := filepath.Join(root, "internal", "wsdashboard", "assets", "generated")
	if err := os.MkdirAll(moduleDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "computer-use.mjs"), []byte("export const computerUse = true;"), 0644); err != nil {
		t.Fatal(err)
	}
	// Read through the generated-asset boundary without requiring a build.
	assets, err := wsdevassets.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := generatedAssetFrom(assets, "computer-use.mjs")
	if err != nil || !strings.Contains(string(data), "computerUse") {
		t.Fatalf("%s %v", data, err)
	}
}
