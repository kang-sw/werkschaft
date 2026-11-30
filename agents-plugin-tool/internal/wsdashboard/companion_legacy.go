package wsdashboard

import (
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Release 0.51.0 shipped the companion as dashboard.companion_mode
// (off | visual | full) and dashboard.companion_director
// (rules | sidecar | lead-tool). Later releases replaced them with
// dashboard.companion_enabled and the director values rules | agent. An older
// binary, and any script written against 0.51.0, still reads and writes the
// shipped strings, so they stay a deprecated alias:
//
//   - companion_mode stays a declared global-only key. A write of either key
//     writes the other in the same locked file rewrite (the mirror), and a
//     global read takes the legacy value as the enabled state when one is
//     stored (the reconcile), so an older writer's change is honoured and an
//     older reader sees a value that matches what the companion does.
//   - sidecar and lead-tool are accepted values of companion_director and mean
//     rules.
//
// 0.51.0 showed the companion for visual and for full alike and read no director
// value anywhere, so the mapping that keeps its visible behaviour is
// off -> disabled, visual and full -> enabled, sidecar and lead-tool -> rules.
// Neither starts the agent director, which would spend model calls 0.51.0
// never made.

const (
	// CompanionModeKey is the deprecated 0.51.0 key kept as an alias of
	// CompanionEnabledKey.
	CompanionModeKey = "dashboard.companion_mode"

	// CompanionLegacyEnabledMode is the legacy value the mirror writes when the
	// companion is enabled and the stored legacy value is not already visual
	// or full.
	CompanionLegacyEnabledMode = "visual"
)

// companionLegacyDirectors maps a removed companion_director value to the
// value that replaced it.
var companionLegacyDirectors = map[string]string{
	"sidecar":   "rules",
	"lead-tool": "rules",
}

// CompanionLegacyDirector reports the current director value a removed
// 0.51.0 companion_director value stands for.
func CompanionLegacyDirector(value string) (string, bool) {
	current, ok := companionLegacyDirectors[strings.TrimSpace(value)]
	return current, ok
}

// CompanionModeEnabled reports whether a 0.51.0 companion_mode value shows the
// companion, and whether the value is one 0.51.0 accepted.
func CompanionModeEnabled(mode string) (enabled, valid bool) {
	switch strings.TrimSpace(mode) {
	case "off":
		return false, true
	case "visual", "full":
		return true, true
	}
	return false, false
}

// A later release replaced the binary companion_enabled with the three-state
// dashboard.companion_level (off | messenger | avatar). Releases 0.51.0-0.54
// read and write only companion_enabled and companion_mode and keep the unknown
// companion_level string in the overrides map on every rewrite, so all three
// keys form one alias set:
//
//   - A write of any of them rewrites the other two in the same locked file
//     rewrite (mirrorCompanionOverrides): off <-> false <-> off, and an on
//     legacy write keeps a stored messenger or avatar level, else picks avatar
//     when a pack is stored and messenger without one.
//   - A reset of any of them removes all three, so every key falls back to its
//     default (the companion off).
//   - A global read (reconcileCompanionOverrides) treats the legacy pair as
//     the truth when it disagrees with the level: the mirror keeps them equal,
//     so a difference means an older binary toggled the companion.

// companionOnLevel is the level an enabled legacy state stands for: a stored
// messenger or avatar level is kept, otherwise a stored pack means avatar.
func companionOnLevel(overrides map[string]string) string {
	switch level, _ := CompanionLevelValid(overrides[CompanionLevelKey]); level {
	case CompanionLevelMessenger, CompanionLevelAvatar:
		return level
	}
	if strings.TrimSpace(overrides[CompanionPackKey]) != "" {
		return CompanionLevelAvatar
	}
	return CompanionLevelMessenger
}

// setCompanionLegacyMode writes the companion_mode value for an on or off
// state, keeping a stored full when it already says on.
func setCompanionLegacyMode(overrides map[string]string, enabled bool) {
	if !enabled {
		overrides[CompanionModeKey] = "off"
		return
	}
	if on, _ := CompanionModeEnabled(overrides[CompanionModeKey]); !on {
		overrides[CompanionModeKey] = CompanionLegacyEnabledMode
	}
}

// setCompanionLevelFromLegacy writes the level an on or off legacy state
// stands for.
func setCompanionLevelFromLegacy(overrides map[string]string, enabled bool) {
	if !enabled {
		overrides[CompanionLevelKey] = CompanionLevelOff
		return
	}
	overrides[CompanionLevelKey] = companionOnLevel(overrides)
}

// mirrorCompanionOverrides keeps companion_level, companion_enabled and
// companion_mode equal inside one config rewrite. The key just written wins; a
// reset of any of them resets all three (the default of each is the companion
// off). A value that does not parse is left alone: the write that carried it
// is refused or ignored on read.
func mirrorCompanionOverrides(key string, overrides map[string]string, removed bool) {
	if removed {
		delete(overrides, CompanionLevelKey)
		delete(overrides, CompanionEnabledKey)
		delete(overrides, CompanionModeKey)
		return
	}
	switch key {
	case CompanionLevelKey:
		level, valid := CompanionLevelValid(overrides[key])
		if !valid {
			return
		}
		enabled := level != CompanionLevelOff
		overrides[CompanionEnabledKey] = strconv.FormatBool(enabled)
		setCompanionLegacyMode(overrides, enabled)
	case CompanionEnabledKey:
		enabled, err := strconv.ParseBool(strings.TrimSpace(overrides[key]))
		if err != nil {
			return
		}
		setCompanionLegacyMode(overrides, enabled)
		setCompanionLevelFromLegacy(overrides, enabled)
	case CompanionModeKey:
		enabled, valid := CompanionModeEnabled(overrides[key])
		if !valid {
			return
		}
		overrides[CompanionEnabledKey] = strconv.FormatBool(enabled)
		setCompanionLevelFromLegacy(overrides, enabled)
	}
}

// reconcileCompanionOverrides applies the stored legacy values to a freshly
// read global overrides map. A valid companion_mode decides companion_enabled
// (a 0.51.0 binary wrote companion_mode alone); a stored companion_enabled then
// decides whether companion_level is off, keeping a stored messenger or avatar
// level while it agrees (a 0.51.0-0.54 binary toggled the companion without
// knowing the level, or the level was never stored); and a removed director
// value becomes its successor. Nothing is added when none of the three keys is
// stored, so a fresh install keeps reading every default.
func reconcileCompanionOverrides(overrides map[string]string) {
	if mode, stored := overrides[CompanionModeKey]; stored {
		if enabled, valid := CompanionModeEnabled(mode); valid {
			overrides[CompanionEnabledKey] = strconv.FormatBool(enabled)
		}
	}
	if raw, stored := overrides[CompanionEnabledKey]; stored {
		if enabled, err := strconv.ParseBool(strings.TrimSpace(raw)); err == nil {
			level, valid := CompanionLevelValid(overrides[CompanionLevelKey])
			if !valid || (level != CompanionLevelOff) != enabled {
				setCompanionLevelFromLegacy(overrides, enabled)
			}
		}
	}
	if director, stored := overrides[CompanionDirectorKey]; stored {
		if current, legacy := CompanionLegacyDirector(director); legacy {
			overrides[CompanionDirectorKey] = current
		}
	}
}

func init() {
	wsconfig.RegisterOverrideMirror([]string{CompanionLevelKey, CompanionEnabledKey, CompanionModeKey}, mirrorCompanionOverrides)
	wsconfig.RegisterGlobalReconcile(reconcileCompanionOverrides)
}
