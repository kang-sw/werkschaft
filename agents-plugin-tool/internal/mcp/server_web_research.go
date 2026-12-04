package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// WebResearchHost runs isolated research without granting delegation tools.
type WebResearchHost interface {
	RunWebResearch(context.Context, <-chan struct{}, wsagent.WebResearchRequest) (wsagent.WebResearchResult, error)
}

var _ WebResearchHost = (*wsagent.Runner)(nil)

func isWebResearchTool(name string) bool { return name == "web.research" }

// webResearchBackend checks trusted, memory-backed registration and authority
// before resolving any session configuration.
func (s *Server) webResearchBackend() bool {
	if s.conversation == "" {
		return false
	}
	if s.fileWrites != nil && s.fileWrites.CurrentAuthority != nil && !s.fileWrites.CurrentAuthority().Valid() {
		return false
	}
	backend := s.execCutover
	if s.callerBinding != nil {
		backend = s.agentAdmissionBackend()
	}
	return backend != "" && s.lifecycleOf(backend).WebResearchTool
}

func (s *Server) webResearchTools() bool {
	if !s.webResearchBackend() {
		s.webResearchListed.Store(false)
		return false
	}
	entry, _ := s.hostedSessionEntry()
	return s.webResearchToolsForRole(entry)
}

// The caller supplies already-resolved identity. Only explicit admission paths
// refresh configuration; Code Mode response projection reads the cached result.
func (s *Server) webResearchToolsForRole(entry sessionEntry) bool {
	allowed := s.resolveWebResearchTools(entry)
	s.webResearchListed.Store(allowed)
	return allowed
}

func (s *Server) webResearchResolver(entry sessionEntry, defaults map[string]string) wsconfig.Resolver {
	opts := s.configOptions()
	opts.RepoRoot = entry.root
	if opts.RepoRoot == "" {
		opts.RepoRoot = s.root
	}
	adapter := sessionConfigAdapter{s: s.sessions}
	return wsconfig.NewResolver(opts, defaults, adapter, adapter)
}

// webResearchSessionKey selects configuration identity, never hosted authority.
func (s *Server) webResearchSessionKey() string {
	if key := s.connectionSessionKey(); key != "" {
		return key
	}
	if s.recordReader != nil {
		if rec, ok := s.recordReader.RecordByReplyID(s.conversation); ok {
			return rec.WSKey
		}
	}
	return ""
}

func (s *Server) resolveWebResearchTools(entry sessionEntry) bool {
	if !s.webResearchBackend() || s.codeModeBypassEntry(entry) {
		return false
	}
	if s.recordReader != nil {
		if rec, ok := s.recordReader.RecordByReplyID(s.conversation); ok && (rec.WebResearchOnly || rec.CompanionRole == CompanionRoleRigStudio || rec.CompanionRole == CompanionRoleBody) {
			return false
		}
	}
	key := s.webResearchSessionKey()
	resolver := s.webResearchResolver(entry, wsconfig.WerkWebResearchDefaults())
	cfg := wsconfig.ResolveWerkWebResearch(&resolver, key)
	switch cfg.Mode {
	case "off":
		return false
	case "always":
		return true
	default:
		return !s.werkProviderSearchEligibleForRole(key, entry)
	}
}

func (s *Server) werkProviderSearchEligible(key string) bool {
	entry, _ := s.hostedSessionEntry()
	return s.werkProviderSearchEligibleForRole(key, entry)
}

func (s *Server) werkProviderSearchEligibleForRole(key string, entry sessionEntry) bool {
	provider := wsconfig.WerkDefaultProvider
	if s.recordReader != nil {
		if rec, ok := s.recordReader.RecordByReplyID(s.conversation); ok && rec.Provider != "" {
			provider = rec.Provider
		}
	}
	if wsconfig.IsLocalWerkProvider(provider) {
		return false
	}
	resolver := s.webResearchResolver(entry, wsconfig.WerkWebSearchDefaults())
	cfg := wsconfig.ResolveWerkWebSearch(&resolver, key)
	return cfg.Enabled && cfg.MaxUses > 0 && (provider == wsconfig.WerkDefaultProvider || provider == "openai" && cfg.SIWC)
}

func (s *Server) callWebResearch(ctx context.Context, id json.RawMessage, args map[string]any) response {
	prompt, _ := args["prompt"].(string)
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return toolTextResponse(id, "", fmt.Errorf("web.research: prompt is required"))
	}
	if s.webResearch == nil {
		return toolTextResponse(id, "", fmt.Errorf("web.research: isolated research is unavailable on this server"))
	}
	key := s.webResearchSessionKey()
	backend := s.agentAdmissionBackend()
	caller := wsagent.LeadCaller(s.conversation, s.root, backend, s.configOptions())
	caller.VerifiedBackend = backend
	caller.PolicyKey = key
	if s.getenv(wsagent.EnvPiToken) != "" {
		caller.Parent.Kind = wsagent.ParentConversation
	}
	if s.recordReader != nil {
		if rec, ok := s.recordReader.RecordByReplyID(s.conversation); ok {
			caller.Root, caller.WorkDir = rec.Root, rec.Cwd
			caller.RootLeadHarness = rec.RootLeadHarness
			if !rec.Lead {
				caller.Parent.Kind = wsagent.ParentConversation
			}
		}
	}
	caller.Config.RepoRoot = caller.Root
	if caller.WorkDir == "" {
		caller.WorkDir = caller.Root
	}
	resources, err := s.resolveRsrcRoot("")
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	profile, err := s.callerPlaybookProfile(key)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	overrides, err := buildOverrideLookup(s, key)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	lang, err := resolver.Get(key, wsconfig.ItemWorkflowLang)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	system, _, err := renderPlaybookBodyForCaller(s, key, profile, resources,
		wsagent.WebResearchPlaybookStem, nil, caller.Config, "", "", lang.Value, overrides, "", false)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	system = wsagent.PlaybookWebResearchOnlyMarker + "\n" + system
	// The bundled helper has no ambient conversation prompt. Apply the
	// language policy even when its resource does not declare WorkflowLang.
	if instruction := wsagent.WorkflowLanguageInstruction(lang.Value); instruction != "" && !strings.Contains(system, instruction) {
		system += "\n" + instruction
	}
	researchResolver := s.sessionResolver(key, wsconfig.WerkWebResearchDefaults())
	cfg := wsconfig.ResolveWerkWebResearch(&researchResolver, key)
	res, err := s.webResearch.RunWebResearch(ctx, s.drainContext().Done(), wsagent.WebResearchRequest{
		Owner: s.conversation, Caller: caller, Prompt: prompt, SystemPrompt: system,
		DeferPublication: hasPostWriteHook(ctx),
		MaxUses:          cfg.MaxUses, SyncWindow: time.Duration(cfg.SyncWindowSeconds) * time.Second,
	})
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("web.research: %w", err))
	}
	switch res.Outcome {
	case wsagent.WebResearchOutcomeDone:
		return toolTextResponse(id, res.Text, nil)
	case wsagent.WebResearchOutcomePromoted:
		if res.ReleasePublication != nil && !addPostWriteHook(ctx, res.ReleasePublication) {
			res.ReleasePublication()
		}
		payload, err := json.Marshal(map[string]string{
			"status": "running", "id": res.ID,
			"message": "Web research is still running in the background and will wake this session automatically with the cited result. Do not poll or sleep; end your turn now.",
		})
		return toolTextResponse(id, string(payload), err)
	default:
		return toolTextResponse(id, "", fmt.Errorf("web.research: unexpected research outcome %q", res.Outcome))
	}
}
