package wsagent

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

// agyFileTokenStorageEnv makes agy keep its OAuth token in a file under its
// gemini dir instead of the OS keychain, so a named account slot is fully
// isolated in its own directory.
const agyFileTokenStorageEnv = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"

// agySlotHome is the named account slot home of a non-ephemeral launch, or ""
// for the default account (and for ephemeral launches, which keep their own
// isolated state dir on the default account).
func agySlotHome(spec StartSpec) string {
	if spec.Ephemeral {
		return ""
	}
	return wscred.StripWindowsExtendedPrefix(strings.TrimSpace(spec.AccountConfigDir))
}

// agyLaunchArgs is the full `agy acp` argv for spec after the resolver's
// leading args. An ephemeral slot runs one shared process per slot under its
// isolated --gemini-dir; otherwise the process is per session, and a named
// account slot adds its own gemini dir. The default account keeps the exact
// historical argv.
func agyLaunchArgs(pre []string, spec StartSpec) []string {
	args := append(slices.Clone(pre), "acp")
	if spec.Ephemeral {
		if dir := wscred.StripWindowsExtendedPrefix(strings.TrimSpace(spec.ephemeralStateDir)); dir != "" {
			args = append(args, "--gemini-dir", dir)
		}
		return args
	}
	args = append(args, "--process-per-session")
	return append(args, agySlotArgs(agySlotHome(spec))...)
}

// agySlotArgs returns the extra `agy acp` arguments binding a named account
// slot: the slot's gemini dir. Empty slotHome adds nothing.
func agySlotArgs(slotHome string) []string {
	slotHome = wscred.StripWindowsExtendedPrefix(strings.TrimSpace(slotHome))
	if slotHome == "" {
		return nil
	}
	return []string{"--gemini-dir", wscred.AgyGeminiDir(slotHome)}
}

// agyApplySlotEnv forces the file token store for a named account slot,
// replacing any inherited spelling of the variable (case-insensitively when
// fold is set, as on Windows). HOME and USERPROFILE are never touched: a hosted
// ACP session keeps the user's real home. Empty slotHome returns env as is.
func agyApplySlotEnv(env []string, slotHome string, fold bool) []string {
	if slotHome == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name == agyFileTokenStorageEnv || fold && strings.EqualFold(name, agyFileTokenStorageEnv) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, agyFileTokenStorageEnv+"=1")
}

// agyLogDirFor is the directory agy writes its per-conversation worker logs
// to: a named slot's own <gemini dir>/antigravity-cli/log, else the user's
// default.
func agyLogDirFor(slotHome string) string {
	if slotHome == "" {
		return agyDefaultLogDir()
	}
	return filepath.Join(wscred.AgyCLIDir(slotHome), "log")
}
