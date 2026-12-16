package mcp

import (
	"reflect"
	"sort"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// The daemon.ui open_settings section enum must equal the daemon's allowlist.
func TestDaemonUIOpenSettingsEnumMatchesAllowlist(t *testing.T) {
	t.Parallel()

	for _, tool := range daemonCoreTools() {
		if tool["name"] != daemonUITool {
			continue
		}
		props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		enum := append([]string(nil), props["section"].(map[string]any)["enum"].([]string)...)
		sort.Strings(enum)
		if want := wsdashboard.AllowedUISettingsSections(); !reflect.DeepEqual(enum, want) {
			t.Fatalf("open_settings enum %v != allowlist %v", enum, want)
		}
		return
	}
	t.Fatal("daemon.ui tool not found")
}
