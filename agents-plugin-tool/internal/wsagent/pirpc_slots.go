package wsagent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var (
	_ accountSlotContinuity  = PiRPCBackend{}
	_ accountSlotAuthChecker = PiRPCBackend{}
)

func (PiRPCBackend) slotAuthPreflight(configDir string) error {
	return pirpcSlotAuthPreflightForProvider(configDir, "")
}

func (PiRPCBackend) slotTargetAuthPreflight(rec Record, _, configDir string) error {
	provider := strings.TrimSpace(rec.Provider)
	if provider == "" {
		if p, _, ok := strings.Cut(strings.TrimSpace(rec.Model), "/"); ok {
			provider = strings.TrimSpace(p)
		}
	}
	return pirpcSlotAuthPreflightForProvider(configDir, provider)
}

// migrateSlotSession is a no-op for Pi RPC because session transcripts live
// under <convDir>/pi-sessions (--session-dir), independent of PI_CODING_AGENT_DIR.
func (PiRPCBackend) migrateSlotSession(_, _, _ string) error {
	return nil
}

func (PiRPCBackend) isSlot2aTurnRejection(err error) bool {
	return isPiRPC2aTurnRejection(err)
}

func pirpcAuthEntryHasCredential(entry map[string]any) bool {
	for k, v := range entry {
		if k == "type" {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

// pirpcSlotAuthPreflightForProvider verifies that configDir holds a readable,
// structurally valid auth.json with non-empty credentials (for provider when
// non-empty, otherwise for at least one provider). Never returns or logs raw
// token material.
func pirpcSlotAuthPreflightForProvider(configDir, provider string) error {
	configDir = strings.TrimSpace(configDir)
	if configDir == "" {
		return errors.New("pirpc_slot_home_unresolved")
	}
	raw, err := os.ReadFile(filepath.Join(configDir, "auth.json"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errors.New("pirpc_slot_unauthenticated")
		}
		return errors.New("pirpc_slot_auth_unreadable")
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return errors.New("pirpc_slot_auth_corrupt")
	}
	provider = strings.TrimSpace(provider)
	if provider != "" {
		for k, entry := range doc {
			if strings.EqualFold(strings.TrimSpace(k), provider) && pirpcAuthEntryHasCredential(entry) {
				return nil
			}
		}
		return errors.New("pirpc_slot_provider_unauthenticated")
	}
	for k, entry := range doc {
		if strings.TrimSpace(k) != "" && pirpcAuthEntryHasCredential(entry) {
			return nil
		}
	}
	return errors.New("pirpc_slot_unauthenticated")
}

// isPiRPC2aTurnRejection reports whether a post-resume Pi RPC turn error
// indicates an upstream auth, provider, or session rejection that should
// trigger the automatic 2a -> 2b rotateExternalSession fallback.
func isPiRPC2aTurnRejection(err error) bool {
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
		"authentication failed",
		"invalid_auth",
		"invalid api key",
		"no api key",
		"missing api key",
		"not logged in",
		"account mismatch",
		"session not found",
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
