package wsrsrc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopPackagingMatrixAndLaunchContract(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	workflow := read("werkschaft-tauri-build.yml")
	for _, required := range []string{
		"os: macos-latest\n            platform: darwin\n            arch: arm64",
		"os: windows-latest\n            platform: win32\n            arch: x64",
		"os: ubuntu-latest\n            platform: linux\n            arch: x64",
		"binary: ws-mcp-linux-amd64", "runtime: linux-amd64", "runtime_format: tar.gz",
		"WERKSCHAFT_APPIMAGETOOL=", "WERKSCHAFT_APPIMAGE_RUNTIME=",
		"--app \"${{ runner.temp }}/tauri-output/Werkschaft-darwin-arm64.dmg\"",
		"--app \"${{ runner.temp }}/tauri-output/Werkschaft-win32-x64-portable.zip\"",
		"--app \"${{ runner.temp }}/tauri-output/Werkschaft-linux-x64.AppImage\"",
		"xvfb-run -a node scripts/smoke-electron.cjs",
		"[Diagnostics.FileVersionInfo]::GetVersionInfo($file)",
		"Werkschaft/resources/daemon/ws-mcp.exe", "Werkschaft/werkschaft-desktop.exe",
		"sha256sum -c Werkschaft-SHA256SUMS", "sha256sum -c ws-mcp-runtime-SHA256SUMS",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("packaging matrix/launch contract missing %q", required)
		}
	}
	if strings.Contains(workflow, "--no-sandbox") {
		t.Error("CI AppImage smoke must exercise AppRun's userns probe instead of bypassing it with --no-sandbox")
	}
	for name, text := range map[string]string{"werkschaft-tauri-build.yml": workflow, "ws-canary.yml": read("ws-canary.yml")} {
		for _, platform := range []string{"darwin-arm64", "windows-amd64", "linux-amd64"} {
			if !strings.Contains(text, "--archive \""+platform+"=") {
				t.Errorf("%s omits runtime verification for %s", name, platform)
			}
		}
	}
	if !strings.Contains(read("ws-mcp-ci.yml"), "os: [macos-15-intel, windows-latest, ubuntu-latest]") {
		t.Fatal("shell tests must run on every desktop target")
	}
}

func TestWindowsReleaseResourcesPrecedeMetadataHash(t *testing.T) {
	// Release builds Windows executables only through build-release-assets.sh, where ordering is checked.
	for _, file := range []string{
		filepath.Join("scripts", "build-release-assets.sh"),
		filepath.Join("..", ".github", "workflows", "ws-canary.yml"),
	} {
		data, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		stamp, metadata := strings.Index(text, "windows-version-info.cjs"), strings.Index(text, "write-runtime-metadata.py")
		if stamp < 0 || metadata < stamp {
			t.Errorf("%s must stamp VERSIONINFO before metadata hashes final executable bytes", file)
		}
	}
}
