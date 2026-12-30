//go:build browser

package wsdashboard

import (
	"encoding/binary"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func startOutsideBrowser(t *testing.T) *cardOpenFixture {
	t.Helper()
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	wsdevassets.Revert()
	if _, err := generatedAssetFrom(nil, cardOpenModule); err != nil {
		t.Fatalf("build the dashboard frontend first: %v", err)
	}
	return startCardOpenFixture(t)
}

func runOutsideBrowser(t *testing.T, f *cardOpenFixture, script, scenario string) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join("testdata", script+".browser.cjs"), f.base, f.away, scenario)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("%s: %v", script, err)
	}
}

func TestOutsideParityBrowser(t *testing.T) {
	f := startOutsideBrowser(t)
	writeFile(t, filepath.Join(f.away, "index.htm"), `<h1>Outside site</h1><img src="tile.png">`)
	writeFile(t, filepath.Join(f.away, "tile.png"), string(makeTestPNG(t, 13, 7)))
	writeFile(t, filepath.Join(f.away, "readme.md"), "![Tile](tile.png)\n\n[Details](details.txt)\n")
	writeFile(t, filepath.Join(f.away, "details.txt"), "outside relative destination")
	writeFile(t, filepath.Join(f.away, "sheet.pdf"), pdfBrowserDocument())
	// The meeting fixture's 100 Hz clock is below Chromium's audio range.
	wav := meetingTestWAV(80)
	binary.LittleEndian.PutUint32(wav[24:], 8000)
	binary.LittleEndian.PutUint32(wav[28:], 16000)
	writeFile(t, filepath.Join(f.away, "silent.wav"), string(wav))
	runOutsideBrowser(t, f, "outside-parity", "formats")
}

func TestOutsideGalleryBrowser(t *testing.T) {
	f := startOutsideBrowser(t)
	writeFile(t, filepath.Join(f.away, "private-note.txt"), "first line\noriginal outside content\n")
	runOutsideBrowser(t, f, "outside-parity", "gallery")
}
