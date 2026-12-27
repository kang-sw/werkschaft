package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestTasksPanelLazyModule(t *testing.T) {
	wsdevassets.Revert()
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	name := a.data.TasksPanelFile
	if name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("missing compiled Tasks module")
		}
		return
	}
	raw, err := generatedAssetFrom(nil, tasksPanelModule)
	if err != nil || !bytes.Contains(raw, []byte("createTasksPanel")) {
		t.Fatalf("missing Tasks factory in %d bytes: %v", len(raw), err)
	}
	for _, script := range []string{string(a.data.CardsScript), a.files[a.data.FrameScriptFile].body} {
		if !strings.Contains(script, "installTasksDocking") || strings.Contains(script, "/api/tasks/snapshot") {
			t.Fatal("classic bundle must register Tasks without including the poller")
		}
	}
}

func TestTasksPanelModuleDevRootAndRoute(t *testing.T) {
	wsdevassets.Revert()
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	root, gen := dockingModuleRoot(t)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	const body = "export function createTasksPanel() {}"
	sum := sha256.Sum256([]byte(body))
	want := fmt.Sprintf("tasks-panel-%x.mjs", sum[:12])
	for _, present := range []bool{false, true} {
		if present {
			if err := writeLiveAsset(t, filepath.Join(gen, tasksPanelModule), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if raw, err := generatedAssetFrom(root, tasksPanelModule); err != nil || string(raw) != body {
				t.Fatalf("dev module = %q, %v", raw, err)
			}
		}
		name, raw, err := tasksPanelAssetFor(wsdevassets.Current())
		if !present {
			assertMissingOptionalModuleRead(t, tasksPanelModule, raw, err)
		}
		if (!present && name != "") || (present && (err != nil || name != want || string(raw) != body)) {
			t.Fatalf("present=%v: module %q, %d bytes, %v", present, name, len(raw), err)
		}
		data := a.data
		data.TasksPanelFile = name
		for page, model := range map[string]any{
			"session": sessionPageData{Assets: data, Frame: true},
			"shell":   shellPageData{Assets: data},
		} {
			var out bytes.Buffer
			if err := a.templateFor("en").ExecuteTemplate(&out, page, model); err != nil {
				t.Fatal(err)
			}
			_, tag, _ := strings.Cut(out.String(), "<html")
			tag, _, _ = strings.Cut(tag, ">")
			if strings.Contains(tag, "data-tasks-panel-module") != present ||
				(present && !strings.Contains(tag, `data-tasks-panel-module="/s/`+want+`"`)) {
				t.Fatalf("%s: present=%v, html tag %s", page, present, tag)
			}
		}
		request := authRequest("GET", "/s/"+want, "")
		request.Header.Set("Sec-Fetch-Mode", "cors")
		if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
			t.Fatalf("unguarded request: %d", got.Code)
		}
		request.AddCookie(authCookie(t, f.d))
		got := authServe(f.d, request)
		if !present {
			if got.Code != http.StatusNotFound {
				t.Fatalf("missing live module: %d", got.Code)
			}
			continue
		}
		if got.Code != http.StatusOK || got.Body.String() != body ||
			got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
			got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("module response: %d %v (%d bytes)", got.Code, got.Header(), got.Body.Len())
		}
	}
}
