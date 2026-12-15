package wsagent

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

const (
	claudeSlotUnauthenticated = "claude_slot_unauthenticated"
	claudeSlotAuthUnreadable  = "claude_slot_auth_unreadable"
	claudeSlotAuthCorrupt     = "claude_slot_auth_corrupt"
	claudeSlotHomeUnresolved  = "claude_slot_home_unresolved"
)

var (
	_ accountSlotContinuity  = ClaudeBackend{}
	_ accountSlotAuthChecker = ClaudeBackend{}
	_ strictSlotAdmitter     = ClaudeBackend{}
)

func (ClaudeBackend) strictSlotAdmission() bool { return true }

func (ClaudeBackend) slotTargetAuthPreflight(_ Record, target, configDir string) error {
	if target != wscred.DefaultAccountSlotID {
		return claudeSlotAuthPreflight(configDir)
	}
	if strings.TrimSpace(configDir) == "" {
		return errors.New(claudeSlotHomeUnresolved)
	}
	return claudeSlotAuthError(wscred.ClaudeDefaultSlotAuthStatus(configDir))
}

func (ClaudeBackend) slotAuthPreflight(configDir string) error {
	return claudeSlotAuthPreflight(configDir)
}

func (ClaudeBackend) migrateSlotSession(srcConfigDir, dstConfigDir, sessionID string) error {
	return copyClaudeTranscript(srcConfigDir, dstConfigDir, sessionID)
}

func (ClaudeBackend) isSlot2aTurnRejection(err error) bool {
	return isClaude2aTurnRejection(err)
}

// claudeSlotAuthPreflight verifies that configDir holds readable, valid
// credentials (from .credentials.json or, on macOS, the slot-scoped Keychain
// item) with non-empty OAuth tokens before attempting cross-slot --resume (D2).
// Never returns or logs raw token material.
func claudeSlotAuthPreflight(configDir string) error {
	if strings.TrimSpace(configDir) == "" {
		return errors.New(claudeSlotHomeUnresolved)
	}
	return claudeSlotAuthError(wscred.InspectClaudeSlotCredentials(configDir).Status)
}

func claudeSlotAuthError(status wscred.ClaudeSlotAuthStatus) error {
	switch status {
	case wscred.ClaudeSlotAuthReady:
		return nil
	case wscred.ClaudeSlotAuthUnreadable:
		return errors.New(claudeSlotAuthUnreadable)
	case wscred.ClaudeSlotAuthCorrupt:
		return errors.New(claudeSlotAuthCorrupt)
	default:
		return errors.New(claudeSlotUnauthenticated)
	}
}

// copyClaudeTranscript copies only the session transcript JSONL for sessionID
// from srcConfigDir/projects/... into dstConfigDir/projects/..., preserving its
// relative path. It never copies .credentials.json, .claude.json, or settings
// files (Phase 3 D2 / D14).
func copyClaudeTranscript(srcConfigDir, dstConfigDir, sessionID string) error {
	srcConfigDir = strings.TrimSpace(srcConfigDir)
	dstConfigDir = strings.TrimSpace(dstConfigDir)
	sessionID = strings.TrimSpace(sessionID)
	if srcConfigDir == "" || dstConfigDir == "" || sessionID == "" {
		return errors.New("claude_transcript_missing_args")
	}
	if filepath.Clean(srcConfigDir) == filepath.Clean(dstConfigDir) {
		return nil
	}
	srcProjects := filepath.Join(srcConfigDir, "projects")
	exactName := sessionID + ".jsonl"
	var foundRel string
	err := filepath.WalkDir(srcProjects, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.Name() == exactName {
			rel, relErr := filepath.Rel(srcProjects, p)
			if relErr == nil {
				foundRel = rel
				return filepath.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("scan claude projects: %w", err)
	}
	if foundRel == "" {
		return errors.New("claude_transcript_not_found")
	}
	srcPath := filepath.Join(srcProjects, foundRel)
	dstPath := filepath.Join(dstConfigDir, "projects", foundRel)
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return fmt.Errorf("create target claude projects dir: %w", err)
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open claude transcript: %w", err)
	}
	defer in.Close()
	data, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read claude transcript: %w", err)
	}
	if err := writeFileAtomic(dstPath, data, 0o600); err != nil {
		return fmt.Errorf("write target claude transcript: %w", err)
	}
	return nil
}

// isClaude2aTurnRejection reports whether a post-resume Claude turn error
// indicates an upstream auth or cross-account session rejection that should
// trigger the automatic 2a -> 2b rotateExternalSession fallback (D2).
func isClaude2aTurnRejection(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"unauthorized",
		"forbidden",
		"401",
		"403",
		"authentication_error",
		"authentication_failed",
		"failed to authenticate",
		"oauth session expired",
		"invalid_grant",
		"invalid_auth",
		"not logged in",
		"please run /login",
		"account mismatch",
		"session not found",
		"no conversation found",
		"invalid session",
		"does not belong to",
		"not owned by",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
