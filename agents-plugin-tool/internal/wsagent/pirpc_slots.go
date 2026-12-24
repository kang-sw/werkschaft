package wsagent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

var (
	_ accountSlotContinuity  = PiRPCBackend{}
	_ accountSlotAuthChecker = PiRPCBackend{}
)

func (b PiRPCBackend) slotAuthPreflight(configDir string) error {
	return pirpcSlotAuthPreflightForProvider(configDir, "", b.hasSharedOpenRouterKey())
}

func (b PiRPCBackend) slotTargetAuthPreflight(rec Record, _, configDir string) error {
	provider := strings.TrimSpace(rec.Provider)
	if provider == "" {
		if p, _, ok := strings.Cut(strings.TrimSpace(rec.Model), "/"); ok {
			provider = strings.TrimSpace(p)
		}
	}
	return pirpcSlotAuthPreflightForProvider(configDir, provider, b.hasSharedOpenRouterKey())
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
	return wscred.PiAuthEntryHasCredential(entry)
}

// pirpcSlotAuthPreflightForProvider accepts shared auth only for OpenRouter
// (or an unselected provider); other providers still require native auth.json.
// Never returns or logs raw token material.
func pirpcSlotAuthPreflightForProvider(configDir, provider string, sharedOpenRouter ...bool) error {
	provider = strings.TrimSpace(provider)
	if len(sharedOpenRouter) > 0 && sharedOpenRouter[0] && (provider == "" || provider == "openrouter") {
		return nil
	}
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
