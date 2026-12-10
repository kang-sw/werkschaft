//go:build browser

package wsdashboard

import "testing"

// The ShaderPack status overlay (GLSL errors for Dev packs, the quarantine
// reload banner for every pack) is shared by the Left stage and the gallery.
func TestShaderPackOverlayClient(t *testing.T) {
	runNodeTestSuite(t, "testdata/shader-pack-overlay.test.cjs")
}

// Settings > Appearance lists, adds, removes, and reloads ShaderPack dev
// folders and refreshes the shared feed only after a successful write.
func TestSettingsAppearanceShaderDevClient(t *testing.T) {
	runNodeTestSuite(t, "testdata/settings-shader-dev.test.cjs")
}
