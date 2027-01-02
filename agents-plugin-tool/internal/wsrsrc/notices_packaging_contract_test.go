package wsrsrc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The release dist directory carries LICENSE and THIRD_PARTY_NOTICES.md next to
// the ws-mcp binaries; the canary asset-count guard must count them.
func TestReleaseAssetsStageLicenseAndNoticesOutsideChecksums(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "build-release-assets.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	_, afterDist, ok := strings.Cut(script, `rm -rf "$dist_dir"`)
	if !ok {
		t.Fatal("dist directory recreation missing")
	}
	for _, want := range []string{
		`cp "$tool_dir/../LICENSE" "$dist_dir/LICENSE"`,
		`cp "$tool_dir/../THIRD_PARTY_NOTICES.md" "$dist_dir/THIRD_PARTY_NOTICES.md"`,
	} {
		if !strings.Contains(afterDist, want) {
			t.Errorf("build-release-assets.sh must stage after dist is recreated: %s", want)
		}
	}
	for _, want := range []string{
		`write_sha256sums ws-mcp-* > "$tmp_sums"`,
		`mv -f "$tmp_sums" SHA256SUMS`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("SHA256SUMS must keep the ws-mcp-* glob and atomic rename: missing %q", want)
		}
	}
	if strings.Count(script, `"$dist_dir/LICENSE"`)+strings.Count(script, `"$dist_dir/THIRD_PARTY_NOTICES.md"`) != 2 {
		t.Error("exactly the two license files are staged beside the binaries")
	}

	canary, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-canary.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`-ne 35 ]`, "Expected exactly 35 release assets"} {
		if !strings.Contains(string(canary), want) {
			t.Errorf("ws-canary.yml missing %q", want)
		}
	}
}
