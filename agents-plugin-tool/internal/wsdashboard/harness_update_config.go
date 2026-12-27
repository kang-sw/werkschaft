package wsdashboard

import "github.com/kang-sw/devenv/internal/wsconfig"

// ConfigKeyHarnessUpdateCheckEnabled gates every remote harness update check.
// It is global-only and defaults to true; false blocks all remote checks,
// including a forced one, while a local rescan stays available.
const ConfigKeyHarnessUpdateCheckEnabled = "dashboard.harness_update_check_enabled"

// harnessUpdateCheckEnabled reads the global-only setting on each call. A
// missing backend, missing key, or unreadable value keeps the default (true);
// only an explicit "false" opts out.
func harnessUpdateCheckEnabled(cfg *ConfigBackend) bool {
	if cfg == nil {
		return true
	}
	raw, ok := wsconfig.GlobalOverride(cfg.Options, ConfigKeyHarnessUpdateCheckEnabled)
	return !ok || raw != "false"
}
