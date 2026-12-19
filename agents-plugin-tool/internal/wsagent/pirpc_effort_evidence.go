package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Terminal effort-rejection evidence for pi-rpc.
//
// Only one signal may authorize transparent effort fallback: the newest
// terminal assistant message_end of the logical agent run, when that exact
// message carries the host's authoritative wsHttpStatus stamp (400) and
// wsBaseUrl endpoint, is not a replay, and classifyPiEffort confirms an
// explicit effort rejection in its errorMessage. Extension
// provider_response notices (429/529 or any other status) never create
// evidence, and neither do message_update error deltas, agent_end
// diagnostics, compaction events, or replay reconstruction. Every later
// terminal message supersedes an earlier candidate — newest terminal wins,
// never first-error — so an earlier 400 followed by a terminal 401/403/5xx
// (or a success, or an auto-retry attempt) can neither teach the cache nor
// bypass the normal auth-recovery path. A superseding terminal repeated
// only in agent_end still preserves its diagnostic for auth recovery
// (even over an already-recorded turn error) while never creating
// evidence; the wsBaseUrl stamp is required and must match the selected
// endpoint strictly, because the host omits it on ambiguous,
// auth-overridden, or unsafe endpoints.
//
// Evidence is also ineligible once the logical run emitted anything —
// text, thinking, content blocks, tool calls, or other activity — including
// across SDK auto-retries: the latch is cleared only by a real agent_start
// or agent settlement, never by a retry boundary. Abort attribution and an
// active degeneration trip likewise veto. The resulting *piEffortFailure
// rides on the TurnEnd Event (Event.piEffortFailure) for the runner's
// fallback interceptor; Event.piSideEffects always reports the latch.

// piEffortFailure is the classified, correlated terminal effort rejection:
// the resolved (provider, endpoint, model) cache key, the actual rejected
// thinking level, and classifyPiEffort's supported list (nil when no list
// was parseable, non-nil empty when reasoning itself is unsupported).
type piEffortFailure struct {
	key       wsmeta.PiEffortKey
	level     string
	supported []string
}

// notePiEffortSideEffectLocked latches externally visible activity for the
// current logical agent run. m.mu must be held.
func (m *pirpcMapper) notePiEffortSideEffectLocked() {
	m.effortSideEffects = true
}

// clearPiEffortCandidateLocked drops the pending terminal candidate without
// touching the side-effect latch. m.mu must be held.
func (m *pirpcMapper) clearPiEffortCandidateLocked() {
	m.effortFailure = nil
}

// resetPiEffortEvidenceLocked clears all terminal evidence state for a new
// logical agent run or after settlement handed it to the TurnEnd event.
// m.mu must be held.
func (m *pirpcMapper) resetPiEffortEvidenceLocked() {
	m.effortFailure = nil
	m.effortTerminal = ""
	m.effortSideEffects = false
}

// piEffortTerminalID identifies one assistant terminal message across its
// message_end and the agent_end diagnostics repeat, so a genuinely newer
// terminal in agent_end can supersede the stamped message_end. The
// identity is deliberately stronger than responseId alone: a repeat that
// reuses the responseId but carries a different timestamp, stop reason,
// diagnostic, provider, model, or thinking level is a different terminal
// and must supersede (and drop) any candidate stamped for the earlier
// one. Every field used here is present on the message itself, so the
// agent_end repeat of the same message still matches.
func piEffortTerminalID(msg pirpcMessage) string {
	return fmt.Sprintf("resp:%q|ts:%d|stop:%q|err:%q|prov:%q|model:%q|think:%q",
		strings.TrimSpace(msg.ResponseID), msg.Timestamp, strings.TrimSpace(msg.StopReason),
		msg.ErrorMessage, strings.TrimSpace(msg.Provider), strings.TrimSpace(msg.Model),
		strings.TrimSpace(msg.ThinkingLevel))
}

// notePiTerminalDiagnosticLocked records a terminal assistant message_end
// error as the turn failure unless the abort attribution owns it. Unlike
// the first-error noteDiagnostic used by deltas and agent_end repeats, the
// newest terminal message_end wins, so auth recovery classifies the actual
// terminal failure rather than an earlier attempt's error. m.mu held.
func (m *pirpcMapper) notePiTerminalDiagnosticLocked(text string, at int64, evidence piAbortEvidence) {
	if text == "" {
		return
	}
	if piAbortAttribution(text, evidence.observed, evidence.replay) != "" {
		m.turnAbort = text
		return
	}
	m.turnErr, m.turnErrAt, m.turnErrInCut = text, at, evidence.replay
}

// notePiEffortTerminalLocked supersedes any earlier candidate with this
// assistant message_end and installs a new one only when every gate holds:
// non-replay, no abort evidence, no degeneration, no side effects (this
// message's own blocks included, latched by the caller beforehand), an
// authoritative stamped HTTP 400, a classified effort rejection, and a
// selection-correlated key/level. m.mu must be held.
func (m *pirpcMapper) notePiEffortTerminalLocked(env pirpcEnvelope, msg pirpcMessage, replaying bool, evidence piAbortEvidence) {
	m.effortTerminal = piEffortTerminalID(msg)
	m.effortFailure = nil
	if replaying || evidence.replay || evidence.observed || m.effortSideEffects || m.degeneration != nil {
		return
	}
	if msg.StopReason != "error" || env.WsHttpStatus != 400 {
		return
	}
	supported, rejected := classifyPiEffort(env.WsHttpStatus, msg.ErrorMessage)
	if !rejected {
		return
	}
	if failure, ok := m.resolvePiEffortFailureLocked(env, msg, supported); ok {
		m.effortFailure = failure
	}
}

// notePiEffortAgentEndLocked keeps agent_end diagnostics from resurrecting
// or silently carrying stale evidence: when agent_end's last assistant
// message is a different terminal than the stamped message_end, the newer
// terminal supersedes and the candidate is dropped (it carries no stamp of
// its own, so it can never create evidence). It returns that last
// assistant message, whether it superseded the tracked terminal, and
// whether any assistant message was found; the caller preserves the
// superseding terminal's diagnostic (newest terminal wins, even over an
// already-recorded turn error) while every non-superseding path keeps its
// prior first-error diagnostic rules. m.mu must be held.
func (m *pirpcMapper) notePiEffortAgentEndLocked(ev pirpcEnvelope) (pirpcMessage, bool, bool) {
	for i := len(ev.Messages) - 1; i >= 0; i-- {
		var msg pirpcMessage
		if json.Unmarshal(ev.Messages[i], &msg) == nil && msg.Role == "assistant" {
			if m.effortTerminal == "" {
				return msg, false, true
			}
			if piEffortTerminalID(msg) != m.effortTerminal {
				m.clearPiEffortCandidateLocked()
				return msg, true, true
			}
			return msg, false, true
		}
	}
	return pirpcMessage{}, false, false
}

// piEffortSelectionLocked returns the mapper's selected cache key and live
// thinking level from the published snapshot, falling back to the guarded
// identity fields when no snapshot was published yet. m.mu must be held
// (effortMu is only ever taken after m.mu on mapper paths, and the note*
// helpers that take effortMu alone never take m.mu).
func (m *pirpcMapper) piEffortSelectionLocked() (wsmeta.PiEffortKey, string) {
	if state := m.effort.Load(); state != nil {
		return state.key, state.live
	}
	m.effortMu.Lock()
	defer m.effortMu.Unlock()
	key, _ := resolvePiEffortKey(wsmeta.PiEffortKey{
		Provider: m.effortProvider, Endpoint: m.effortEndpoint, Model: m.effortModel,
	})
	return key, m.liveThinking
}

// resolvePiEffortFailureLocked correlates the stamped terminal message
// with the live selection and builds the failure. Any conflict — message
// provider/model against the selection, a missing, unusable, or
// conflicting wsBaseUrl endpoint stamp, or a message thinkingLevel
// against the live level — fails closed with no candidate. The host
// omits wsBaseUrl precisely when the request endpoint was ambiguous,
// auth-overridden, or otherwise unsafe to name, so an unstamped terminal
// never falls back to the selected endpoint: the stamp is required and
// must match the selection's endpoint strictly (after the shared
// canonicalization both sides already use). Provider-named model
// prefixes are preserved: a message model that still carries the
// provider prefix the selected model itself carries (for example
// openrouter/openrouter/auto against selection model openrouter/auto)
// matches either verbatim or with exactly that one provider prefix
// stripped, and any other shape fails closed.
func (m *pirpcMapper) resolvePiEffortFailureLocked(env pirpcEnvelope, msg pirpcMessage, supported []string) (*piEffortFailure, bool) {
	selKey, selLive := m.piEffortSelectionLocked()

	provider := strings.TrimSpace(msg.Provider)
	if selKey.Provider != "" && provider != "" && !strings.EqualFold(provider, selKey.Provider) {
		return nil, false
	}
	model := strings.TrimSpace(msg.Model)
	if selKey.Model != "" && model != "" {
		trimmed := model
		if selKey.Provider != "" {
			trimmed = strings.TrimPrefix(model, selKey.Provider+"/")
		}
		if !strings.EqualFold(model, selKey.Model) && !strings.EqualFold(trimmed, selKey.Model) {
			return nil, false
		}
		// Correlated: key the candidate by the selection's own model
		// spelling, whichever wire shape matched.
		model = selKey.Model
	} else if selKey.Provider != "" {
		model = strings.TrimPrefix(model, selKey.Provider+"/")
	}

	stamped := strings.TrimSpace(env.WsBaseUrl)
	if stamped == "" {
		return nil, false
	}
	canonical, ok := canonicalPiEffortEndpoint(stamped)
	if !ok {
		return nil, false
	}
	selEndpoint, selOK := canonicalPiEffortEndpoint(selKey.Endpoint)
	if !selOK || selEndpoint != canonical {
		return nil, false
	}
	endpoint := canonical
	if provider == "" {
		provider = selKey.Provider
	}
	if model == "" {
		model = selKey.Model
	}
	key, ok := resolvePiEffortKey(wsmeta.PiEffortKey{Provider: provider, Endpoint: endpoint, Model: model})
	if !ok {
		return nil, false
	}

	// The rejected level is the assistant message's actual thinkingLevel
	// where known; the live selection is only the fallback. A conflict
	// between the two fails closed rather than guessing which ran.
	level := canonicalPiEffortLevel(msg.ThinkingLevel)
	if level != "" && selLive != "" && level != selLive {
		return nil, false
	}
	if level == "" {
		level = selLive
	}
	// A classified off rejection still surfaces as evidence: the pure
	// retry selector never retries off, but the runner needs the event
	// to report the logical turn's first error once step-down retries
	// exhaust at off instead of this attempt's error.
	if level == "" || piEffortRank(level) < 0 {
		return nil, false
	}
	return &piEffortFailure{key: key, level: level, supported: clonePiEffortSlice(supported)}, true
}

// piEffortMessageHasBlocks reports whether an assistant message carries
// any content block beyond an empty list. A terminal error message with
// blocks already emitted output, so it latches side effects before its
// own evidence is judged.
func piEffortMessageHasBlocks(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var blocks []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		if strings.TrimSpace(b.Type) != "" {
			return true
		}
	}
	return false
}
