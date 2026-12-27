package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const prepareTool = "prepare"

// prepareModeMemo is the last resolved prepare.mode of one session and the
// config generation it was read at.
type prepareModeMemo struct {
	mode       string
	generation uint64
}

// prepareMode resolves prepare.mode for sessionKey and remembers it for
// prepareListed. An empty key means the connection's own session, as in
// tools/list. An unreadable or unknown value is off, so a config error never
// exposes the tool.
func (s *Server) prepareMode(sessionKey string) string {
	generation := webResearchConfigGeneration.Load()
	mode := s.resolvePrepareMode(sessionKey)
	s.codeCatalog.mu.Lock()
	defer s.codeCatalog.mu.Unlock()
	if s.codeCatalog.prepareModes == nil {
		s.codeCatalog.prepareModes = map[string]prepareModeMemo{}
	}
	s.codeCatalog.prepareModes[strings.TrimSpace(sessionKey)] = prepareModeMemo{mode: mode, generation: generation}
	return mode
}

func (s *Server) resolvePrepareMode(sessionKey string) string {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		key = s.connectionSessionKey()
	}
	opts := s.sessionConfigOptions(key)
	if opts.RepoRoot == "" && s.root != "" && s.root != "." {
		opts.RepoRoot = s.root
	}
	adapter := sessionConfigAdapter{s: s.sessions}
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), adapter, adapter)
	resolved, err := resolver.Get(key, wsconfig.ItemPrepareMode)
	if err != nil {
		return PrepareModeOff
	}
	switch mode := strings.ToLower(strings.TrimSpace(resolved.Value)); mode {
	case PrepareModeShadow, PrepareModeEnforce:
		return mode
	default:
		return PrepareModeOff
	}
}

func (s *Server) prepareEnabled(sessionKey string) bool {
	return s.prepareMode(sessionKey) != PrepareModeOff
}

// prepareListed answers prepareEnabled from memory for catalog projection,
// which runs on every response. It resolves only on a first read or after a
// config write in this daemon; admission paths refresh it otherwise.
func (s *Server) prepareListed(sessionKey string) bool {
	s.codeCatalog.mu.RLock()
	memo, ok := s.codeCatalog.prepareModes[strings.TrimSpace(sessionKey)]
	s.codeCatalog.mu.RUnlock()
	if ok && memo.generation == webResearchConfigGeneration.Load() {
		return memo.mode != PrepareModeOff
	}
	return s.prepareEnabled(sessionKey)
}

// prepareDisabledRefusal is the off-mode refusal for a prepare call, or "".
func (s *Server) prepareDisabledRefusal(args map[string]any) string {
	key, _ := args["session_key"].(string)
	if s.prepareEnabled(key) {
		return ""
	}
	return fmt.Sprintf("prepare_disabled: %s/prepare is off for this session. A lead can turn it on by setting prepare.mode to shadow with config.tune.", s.runtimeNamespace())
}

// handlePrepare answers a prepare call. Dispatch already refuses it in off
// mode; the check here covers direct callers.
func (s *Server) handlePrepare(_ context.Context, id json.RawMessage, args map[string]any) response {
	if refusal := s.prepareDisabledRefusal(args); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	return toolErrorTextResponse(id, "prepare_unavailable: the prepare engine is not available in this build; continue without it.")
}
