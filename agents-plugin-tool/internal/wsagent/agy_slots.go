package wsagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsprivfile"
)

// agyFileTokenStorageEnv makes agy keep its OAuth token in a file under its
// gemini dir instead of the OS keychain, so a named account slot is fully
// isolated in its own directory.
const agyFileTokenStorageEnv = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"

// agySlotHome is the named account's authentication source, including for
// ephemeral launches. Launch arguments independently select the isolated state.
func agySlotHome(spec StartSpec) string {
	return normalizeAgySlotHome(spec.AccountConfigDir)
}

// agySeedEphemeralSlotAuth copies the CLI's opaque token blob (storage type 5)
// once at process startup. Only this file is needed for slot authentication;
// config/MCP settings, conversations, logs, databases and brain stay isolated.
// The pool owns the fresh state directory and removes it on failure or eviction.
// Token refreshes remain local to that directory; nothing is written back.
func agySeedEphemeralSlotAuth(spec StartSpec) error {
	home := agySlotHome(spec)
	if !spec.Ephemeral || home == "" {
		return nil
	}
	state := wscred.StripWindowsExtendedPrefix(strings.TrimSpace(spec.ephemeralStateDir))
	if state == "" {
		return errors.New("agy backend: named ephemeral account requires isolated state directory")
	}
	token, err := os.ReadFile(filepath.Join(wscred.AgyCLIDir(home), "antigravity-oauth-token"))
	if err != nil {
		return fmt.Errorf("agy backend: read named account token: %w", err)
	}
	dir := filepath.Join(state, "antigravity-cli")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("agy backend: create ephemeral auth directory: %w", err)
	}
	// Exclusive creation with an owner-only DACL at creation time prevents
	// following an existing destination symlink, overwriting the persistent
	// token if given the slot directory, or exposing an inherited Windows DACL.
	out, err := wsprivfile.CreateExclusive(filepath.Join(dir, "antigravity-oauth-token"))
	if err != nil {
		return fmt.Errorf("agy backend: create ephemeral account token: %w", err)
	}
	_, writeErr := out.Write(token)
	closeErr := out.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("agy backend: write ephemeral account token: %w", err)
	}
	return nil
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
