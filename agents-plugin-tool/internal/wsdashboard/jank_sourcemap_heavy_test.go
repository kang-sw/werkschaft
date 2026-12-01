//go:build heavy

package wsdashboard

import (
	"testing"
)

func TestDevAssetsRecomputesSourceMap(t *testing.T) {
	if testing.Short() {
		t.Skip("rebuilds dev assets to verify source maps")
	}
	baseA, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	dash, _ := devSource(t)
	editFile(t, dash("dashboard-jank.js"), "THRESHOLD_MS: STALL_THRESHOLD_MS,", "/* dev-assets-sourcemap-marker */\n    THRESHOLD_MS: STALL_THRESHOLD_MS,")
	devA, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if devA.data.ScriptFile == baseA.data.ScriptFile || devA.data.FrameSourceMapFile == baseA.data.FrameSourceMapFile {
		t.Fatal("dev asset source map hash did not change after editing dashboard-jank.js")
	}
}
