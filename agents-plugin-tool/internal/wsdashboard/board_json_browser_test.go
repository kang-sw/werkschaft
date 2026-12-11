//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestBoardJSONPatcherBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	wsdevassets.Revert()
	modName, modData := boardJSONAsset()
	if modName == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("board-json.mjs missing when WS_REQUIRE_FRONTEND_BUILD=1")
		}
		t.Skip("frontend build has not run")
	}
	_, rendered := buildBoardJSONGoldenSteps(t)
	var goldenBuf bytes.Buffer
	enc := json.NewEncoder(&goldenBuf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rendered); err != nil {
		t.Fatalf("encode rendered steps: %v", err)
	}
	goldenData := goldenBuf.Bytes()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}

	const harnessHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Board JSON Patcher Harness</title></head>
<body><main id="board"></main></body>
</html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/harness.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(harnessHTML))
		case "/s/" + modName:
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(modData)
		case "/golden-steps.json":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write(goldenData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/board-json.browser.cjs", srv.URL, "/s/"+modName)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium board-json patcher: %v", err)
	}
}
