package wsagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
)

var errPiModelRejected = errors.New("pi-rpc backend: model selection rejected")

type piModelRequest struct {
	requestID, provider, model string
	metadata                   *piModelMetadata
}

type piSelectedModel struct {
	Provider      string          `json:"provider"`
	ID            string          `json:"id"`
	ContextWindow int64           `json:"contextWindow"`
	Bundled       bool            `json:"wsBundled"`
	Metadata      json.RawMessage `json:"wsMetadata"`
	// Private host projections: the model's sanitized own endpoint and
	// raw SDK thinking levels (present on get_state/set_model), plus the
	// live level after clamping (set_model only). Absent on legacy hosts,
	// which leaves the effort identity unresolved and unfiltered.
	BaseURL          string   `json:"baseUrl"`
	WsThinkingLevels []string `json:"wsThinkingLevels"`
	WsThinkingLevel  string   `json:"wsThinkingLevel"`
}

func piModelTarget(provider, model string) string {
	if id := openRouterModelID(provider, model); id != "" {
		return "openrouter/" + id
	}
	return strings.TrimSpace(model)
}

// Identity is the provider plus the complete vendor slug. Older bridges
// sometimes put the vendor on the provider side of that same path.
func piModelIdentity(provider, model string) (string, string) {
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if vendor, ok := strings.CutPrefix(provider, "openrouter/"); ok {
		provider, model = "openrouter", vendor+"/"+model
	}
	if id := openRouterModelID(provider, model); id != "" {
		return "openrouter", id
	}
	return provider, model
}

func piProvisionalMetadata(id string) *piModelMetadata {
	return &piModelMetadata{Provider: "openrouter", ID: id, Source: "provisional",
		ContextWindow: piProvisionalWindow, MaxTokens: piProvisionalOutput}
}

// Seed before starting the reader. Replay can begin at a usage message
// with all earlier model responses lost. Never fetch or await an attach.
func (m *pirpcMapper) startSelection(spec StartSpec, metadata *piModelMetadata, attach bool) {
	m.managedSelection = true
	m.mixedStats = attach || spec.SessionID != "" || spec.SessionFile != ""
	id := openRouterModelID(spec.Provider, spec.Model)
	if id == "" {
		return
	}
	if !attach {
		m.launchModel = id
	}
	if metadata == nil {
		metadata = piProvisionalMetadata(id)
	}
	// Seed the effort identity unresolved: no endpoint or raw levels are
	// known until the host's get_state projection arrives (open() issues
	// it before the first prompt; reattach probes it the same way).
	m.notePiEffortIdentity("openrouter", id, "", nil, false)
	m.commitModel("openrouter", id, metadata, 0)
}

// A missing or malformed provenance marker cannot confer bundled trust.
// Reject incomplete rates too: decoding a missing field as a free rate
// would make partial pricing look authoritative.
func (s piSelectedModel) injection(id string) *piModelMetadata {
	if s.Bundled || len(s.Metadata) == 0 || len(s.Metadata) > 4096 {
		return nil
	}
	var metadata piModelMetadata
	d := json.NewDecoder(bytes.NewReader(s.Metadata))
	d.DisallowUnknownFields()
	if d.Decode(&metadata) != nil || !validPiModelMetadata(&metadata) || metadata.ID != id {
		return nil
	}
	// An explicit null thinkingLevelMap is indistinguishable from an absent
	// one after decoding; the host contract only permits a present object.
	var rawFields map[string]json.RawMessage
	if json.Unmarshal(s.Metadata, &rawFields) != nil {
		return nil
	}
	if raw, ok := rawFields["thinkingLevelMap"]; ok && string(raw) == "null" {
		return nil
	}
	if metadata.Cost != nil {
		var fields struct {
			Cost map[string]*float64 `json:"cost"`
		}
		if json.Unmarshal(s.Metadata, &fields) != nil || len(fields.Cost) != 4 ||
			fields.Cost["input"] == nil || fields.Cost["output"] == nil ||
			fields.Cost["cacheRead"] == nil || fields.Cost["cacheWrite"] == nil {
			return nil
		}
	}
	return &metadata
}

// Publish one immutable snapshot before waking the RPC caller. Session
// reads already hold the conversation lock and must not take the reader lock.
type piModelSnapshot struct {
	model   string
	window  int64
	warning ModelMetadataWarning
}

func (p *pirpcProcess) matchesWindow(spec AcquireSpec, window int64) bool {
	id := openRouterModelID(spec.Provider, spec.Model)
	selection := p.m.selection.Load()
	if id == "" {
		return selection == nil
	}
	return selection != nil && selection.model == id && selection.window == window && window > 0
}

func (p *pirpcProcess) needsModelRefresh() bool {
	selection := p.m.selection.Load()
	return selection != nil && selection.warning.Source != ""
}

func (m *pirpcMapper) commitModel(provider, id string, metadata *piModelMetadata, window int64) bool {
	var warning ModelMetadataWarning
	if metadata != nil {
		window = metadata.ContextWindow
		if metadata.Source == "provisional" {
			window = 0 // a safety limit is never a native window observation
		}
		if metadata.Source != "catalog" {
			output := metadata.MaxTokens
			if output == 0 {
				output = min(metadata.ContextWindow, piProvisionalOutput)
			}
			warning = ModelMetadataWarning{
				Model: "openrouter/" + id, Source: metadata.Source,
				ContextWindow: metadata.ContextWindow, MaxTokens: output, PricingKnown: metadata.Cost != nil,
			}
		}
	}
	m.provider, m.model, m.metadata, m.contextWindow = provider, id, metadata, window
	if provider != "openrouter" {
		return m.selection.Swap(nil) != nil
	}
	next := piModelSnapshot{model: id, window: window, warning: warning}
	if old := m.selection.Load(); old != nil && *old == next {
		return false
	}
	m.selection.Store(&next)
	return true
}

func (m *pirpcMapper) selectModel(s piSelectedModel, request *piModelRequest) (bool, error) {
	provider, id := piModelIdentity(s.Provider, s.ID)
	var fallback *piModelMetadata
	if request != nil {
		if provider == "" {
			provider = request.provider
		}
		if provider != request.provider || id != request.model {
			return false, errPiModelRejected
		}
		fallback = request.metadata
	} else if m.launchModel != "" {
		if id != m.launchModel || provider != "" && provider != "openrouter" {
			return false, errPiModelRejected
		}
		provider = "openrouter"
	} else if id == "" {
		return false, nil
	}
	if provider == "" && id == m.model {
		provider = m.provider
	}
	if provider != "openrouter" {
		if s.Bundled || len(s.Metadata) != 0 {
			return false, errPiModelRejected
		}
		m.legacySelection = false
		m.notePiEffortIdentity(provider, id, s.BaseURL, s.WsThinkingLevels, s.WsThinkingLevels != nil)
		return m.commitModel(provider, id, nil, s.ContextWindow), nil
	}
	if !validOpenRouterID(id) {
		return false, errPiModelRejected
	}
	metadata := s.injection(id)
	if len(s.Metadata) != 0 && metadata == nil && request != nil {
		return false, errPiModelRejected
	}
	m.notePiEffortIdentity(provider, id, s.BaseURL, s.WsThinkingLevels, s.WsThinkingLevels != nil)
	m.legacySelection = !s.Bundled && len(s.Metadata) == 0
	if s.Bundled && len(s.Metadata) == 0 {
		window := s.ContextWindow
		if window < 0 || window > piMaxTokens {
			window = 0
		}
		return m.commitModel(provider, id, nil, window), nil
	}
	if m.legacySelection {
		// Legacy hosts do not mark selections. Trust only the original
		// inventory or exact Go-side metadata, never the SDK clone.
		if choice, ok := bundledPiRPCModel(m.piHome, "openrouter/"+id); ok && choice.contextWindow > 0 && choice.contextWindow <= piMaxTokens {
			m.legacySelection = false
			endpoint, _ := piChoiceEffortEndpoint(choice)
			m.notePiEffortIdentity(provider, id, endpoint, choice.rawEfforts, choice.rawEffortsKnown)
			return m.commitModel(provider, id, nil, choice.contextWindow), nil
		}
		metadata = fallback
		if metadata == nil && provider == m.provider && id == m.model {
			metadata = m.metadata
		}
	}
	if metadata == nil {
		metadata = piProvisionalMetadata(id)
	}
	return m.commitModel(provider, id, metadata, 0), nil
}

func (m *pirpcMapper) matchesUsage(provider, model string) bool {
	provider, model = piModelIdentity(provider, model)
	if provider != "openrouter" && m.provider != "openrouter" {
		return true
	}
	return m.provider == "openrouter" && (provider == "" || provider == m.provider) && (model == "" || model == m.model)
}

// messageUsageCost projects one wire usage report onto the live status badge.
// A valid provider-actual total (including an explicit zero) is used alone and
// wins before the active-rate gate, so provisional/unknown metadata cannot drop
// it. Without provider provenance, a present total on metadata-less status is
// a Pi estimate, while metadata without trusted rates retains the existing
// unverified pricing guard instead of estimating from active rates.
func (m *pirpcMapper) messageUsageCost(u *pirpcUsage) *wslive.UsageCost {
	if u == nil {
		return nil
	}
	providerActual := u.Cost != nil && u.Cost.TotalFromProvider != nil && *u.Cost.TotalFromProvider
	totalPresent := u.Cost != nil && u.Cost.Total != nil
	var total float64
	if totalPresent {
		total = *u.Cost.Total
	}
	validTotal := totalPresent && !math.IsNaN(total) && !math.IsInf(total, 0) && total >= 0
	if providerActual {
		if !validTotal {
			return nil
		}
		return &wslive.UsageCost{USD: total}
	}
	if m.metadata != nil {
		c := m.metadata.Cost
		if c == nil {
			return nil
		}
		estimate := (float64(u.Input)*c.Input + float64(u.Output)*c.Output +
			float64(u.CacheRead)*c.CacheRead + float64(u.CacheWrite)*c.CacheWrite) / 1e6
		if estimate <= 0 || math.IsNaN(estimate) || math.IsInf(estimate, 0) {
			return nil
		}
		return &wslive.UsageCost{USD: estimate, Estimate: true}
	}
	if !validTotal {
		return nil
	}
	return &wslive.UsageCost{USD: total, Estimate: true}
}

func (m *pirpcMapper) usageCost(input, output, read, write int64, total float64, authoritative bool) *wslive.UsageCost {
	estimate := false
	if m.metadata != nil {
		c := m.metadata.Cost
		if c == nil {
			return nil
		}
		if !authoritative || total <= 0 {
			estimate = true
			total = (float64(input)*c.Input + float64(output)*c.Output +
				float64(read)*c.CacheRead + float64(write)*c.CacheWrite) / 1e6
		}
	}
	if total <= 0 || math.IsNaN(total) || math.IsInf(total, 0) {
		return nil
	}
	return &wslive.UsageCost{USD: total, Estimate: estimate}
}

// Explicit SessionStats callers receive the same guarded fields as live
// status. Keep unrelated SDK members (including future additions) intact.
func projectPiStats(raw json.RawMessage, status *Event) json.RawMessage {
	var data map[string]json.RawMessage
	if json.Unmarshal(raw, &data) != nil || data == nil {
		return nil
	}
	delete(data, "cost")
	if status != nil && status.Live.Cost != nil {
		data["cost"], _ = json.Marshal(status.Live.Cost.USD)
	}
	var usage map[string]json.RawMessage
	if json.Unmarshal(data["contextUsage"], &usage) == nil && usage != nil {
		delete(usage, "contextWindow")
		delete(usage, "percent")
		if status != nil && status.Live.Context != nil && status.Live.Context.Window > 0 {
			usage["contextWindow"], _ = json.Marshal(status.Live.Context.Window)
			usage["percent"], _ = json.Marshal(status.Live.Context.Percent)
		}
		data["contextUsage"], _ = json.Marshal(usage)
	}
	out, _ := json.Marshal(data)
	return out
}
