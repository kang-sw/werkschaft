package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

type compactJSONResult struct {
	wsagent.CompactResult
	Warnings []string `json:"warnings,omitempty"`
}

func isCompactionKey(key string) bool { _, ok := wsconfig.CompactionDefaults[key]; return ok }
func isCompactionTuneKey(key string) bool {
	if isCompactionKey(key) {
		return true
	}
	switch key {
	case "agents.tier", wsconfig.ItemAgentTierRouting, wsconfig.ItemAgentTierAliases:
		return true
	// Retained name check: these are the harness-bucketed compaction config keys a
	// user's config may hold; registration data does not rename a stored key
	// (TestCompactionConfigGetTuneAndLegacy).
	case "claude.compaction_advisory_enabled",
		"claude.compaction_advisory_percent":
		return true
	}
	return false
}
func notifyCompactionTune(key string) {
	if isCompactionTuneKey(key) {
		wsagent.NotifyCompactionConfigChanged()
	}
}

var compactionLeadModeEnum = []string{wsconfig.CompactionModeNative, wsconfig.CompactionModeWS}

func compactionLeadModeEntry() configKeyEntry {
	return configKeyEntry{
		Key: wsconfig.ItemCompactionLeadMode, WriterTool: "config.tune", ResetTool: "config.tune",
		ResolverBacked: true, HarnessApplicable: true, NoAgentVisible: true,
		SelectorFields: []tuningField{
			{Name: "harness", Description: "Harness override; * writes the shared layer value.", Enum: promptHarnessEnum},
			{Name: "scope", Enum: wsconfig.ScopeSchemaEnum()},
		},
		ValueFields: []tuningField{
			{Name: "value", Description: "Hosted lead compaction mode: native (harness-native compaction) or ws (ws-managed checkpoint and session rotation).", Enum: compactionLeadModeEnum},
		},
	}
}

func compactionSummaryModeEntry() configKeyEntry {
	e := compactionLeadModeEntry()
	e.Key = wsconfig.ItemCompactionSummaryMode
	e.ValueFields = []tuningField{
		{Name: "value", Description: "Deprecated: compaction now always uses the dedicated pooled summarizer; stored \"self\" values remain accepted for compatibility and behave as pooled.", Enum: []string{wsconfig.CompactionSummarySelf, wsconfig.CompactionSummaryPooled}},
	}
	return e
}

func compactionWorkerModeEntry() configKeyEntry {
	e := compactionLeadModeEntry()
	e.Key = wsconfig.ItemCompactionWorkerMode
	e.ValueFields = []tuningField{
		{Name: "value", Description: "Hosted worker compaction mode: native (harness-native compaction) or ws (ws-managed checkpoint and session rotation).", Enum: compactionLeadModeEnum},
	}
	return e
}

func validateCompactionWorkerModeTarget(key, harness, value string, registries ...map[string]wsagent.BackendRegistration) error {
	if key != wsconfig.ItemCompactionWorkerMode || value != wsconfig.CompactionModeNative {
		return nil
	}
	if harness == "" || harness == "*" || harness == "all" {
		return nil
	}
	if wsagent.WorkerCompactionWSOnly(harness, registries...) {
		return fmt.Errorf("config.tune: %s.%s cannot be set to native because %s only supports ws-managed worker compaction", key, harness, harness)
	}
	return nil
}

func validateCompactionLeadModeTarget(key, harness, value string, registries ...map[string]wsagent.BackendRegistration) error {
	if key != wsconfig.ItemCompactionLeadMode || value != wsconfig.CompactionModeNative {
		return nil
	}
	if harness == "" || harness == "*" || harness == "all" {
		return nil
	}
	if wsagent.LeadCompactionWSOnly(harness, registries...) {
		return fmt.Errorf("config.tune: %s.%s cannot be set to native because %s only supports ws-managed lead compaction", key, harness, harness)
	}
	return nil
}

var compactionNativeFallbackPercentKey = declaredConfigKey{
	Key:          wsconfig.ItemCompactionNativeFallbackPercent,
	Type:         declaredTypeInteger,
	Minimum:      int64Ptr(100),
	DefaultScope: wsconfig.ScopeProject,
	Default:      strconv.Itoa(wsconfig.DefaultCompactionNativeFallbackPercent),
	DefaultValue: int64(wsconfig.DefaultCompactionNativeFallbackPercent),
}

func compactionNativeFallbackPercentEntry() configKeyEntry {
	return configKeyEntry{
		Key: wsconfig.ItemCompactionNativeFallbackPercent, WriterTool: "config.tune", ResetTool: "config.tune",
		ResolverBacked: true, HarnessApplicable: true, NoAgentVisible: true,
		SelectorFields: []tuningField{{Name: "harness", Description: "Harness override; * writes the shared layer value.", Enum: promptHarnessEnum}, {Name: "scope", Enum: wsconfig.ScopeSchemaEnum()}},
		ValueFields:    []tuningField{{Name: "value", Description: "Automatic native fallback threshold as a percentage of the lead hard compaction point; integer >= 100."}},
		Declared:       &compactionNativeFallbackPercentKey,
	}
}

func compactionKeyEntry(key string) configKeyEntry {
	return configKeyEntry{Key: key, WriterTool: "config.tune", ResetTool: "config.tune", ResolverBacked: true, HarnessApplicable: true, NoAgentVisible: true,
		SelectorFields: []tuningField{{Name: "harness", Description: "Harness override; * writes the shared layer value.", Enum: promptHarnessEnum}, {Name: "scope", Enum: wsconfig.ScopeSchemaEnum()}},
		ValueFields:    []tuningField{{Name: "value", Description: "Percent (1-100), tokens (150k, 1.5m), or one of each joined by |; whichever occurs first."}},
		Normalize:      func(value string) (string, error) { _, err := wsconfig.ParseThreshold(value); return value, err },
	}
}
func (s *Server) compactionValue(r *wsconfig.Resolver, key, item, harness string) (wsconfig.ResolvedValue, string, error) {
	return resolveCompactionValue(r, key, item, harness, s.agentBackends()...)
}
func resolveCompactionValue(r *wsconfig.Resolver, key, item, harness string, registries ...map[string]wsagent.BackendRegistration) (wsconfig.ResolvedValue, string, error) {
	rv, answered, err := r.Compaction(key, item, harness)
	if err == nil && item == wsconfig.ItemCompactionLeadMode {
		rv.Value = wsagent.EffectiveLeadCompactionMode(harness, rv.Value, registries...)
	}
	if err == nil && item == wsconfig.ItemCompactionWorkerMode {
		rv.Value = wsagent.EffectiveWorkerCompactionMode(harness, rv.Value, registries...)
	}
	return rv, answered, err
}

// compactTool is discoverable before use; an older daemon refuses the unknown
// tool. It never falls back to sending a slash prompt from a caller.
func compactTool() map[string]any { tool, _ := generatedToolDefByName("compact"); return tool }

// compactRunner carries the optional compactor hint whole: no length cap or
// truncation applies to it on any path.
type compactRunner interface {
	CompactWithHint(callerKey, target string, resume *bool, hint string) wsagent.CompactResult
}

func parseCompactAgendaUpdates(sessionKey, target string, raw any) ([]agendaUpdateOp, error) {
	if target != "" && target != sessionKey {
		return nil, fmt.Errorf("compact: agenda_updates is only allowed when compacting self")
	}
	updatesMap, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("compact: agenda_updates must be a JSON object")
	}
	rawKeys := make([]string, 0, len(updatesMap))
	for k := range updatesMap {
		rawKeys = append(rawKeys, k)
	}
	sort.Strings(rawKeys)

	// Every problem is collected so one retry can fix them all.
	var problems []string
	seen := make(map[string]bool, len(rawKeys))
	ops := make([]agendaUpdateOp, 0, len(rawKeys))
	for _, rawKey := range rawKeys {
		trimmed := strings.TrimSpace(rawKey)
		if trimmed == "" {
			problems = append(problems, "key must be non-empty")
			continue
		}
		if seen[trimmed] {
			problems = append(problems, fmt.Sprintf("duplicate key %q", trimmed))
			continue
		}
		seen[trimmed] = true

		entry := updatesMap[rawKey]
		if entry == nil {
			ops = append(ops, agendaUpdateOp{key: trimmed, clear: true})
			continue
		}
		obj, ok := entry.(map[string]any)
		if !ok {
			encoded, err := json.Marshal(entry)
			if err != nil {
				problems = append(problems, fmt.Sprintf("[%q] is not JSON-encodable: %v", trimmed, err))
				continue
			}
			ops = append(ops, agendaUpdateOp{key: trimmed, value: encoded})
			continue
		}
		_, hasValue := obj["value"]
		_, hasMerge := obj["merge"]
		if !hasValue && !hasMerge {
			encoded, err := json.Marshal(obj)
			if err != nil {
				problems = append(problems, fmt.Sprintf("[%q] is not JSON-encodable: %v", trimmed, err))
				continue
			}
			ops = append(ops, agendaUpdateOp{key: trimmed, value: encoded})
			continue
		}
		bad := false
		for _, field := range sortedKeys(obj) {
			if field != "value" && field != "merge" {
				problems = append(problems, fmt.Sprintf("[%q] has unknown field %q (allowed: value, merge)", trimmed, field))
				bad = true
			}
		}
		value, hasValue := obj["value"]
		if !hasValue {
			problems = append(problems, fmt.Sprintf("[%q].value is required", trimmed))
			bad = true
		}
		merge := false
		if rawMerge, present := obj["merge"]; present && rawMerge != nil {
			b, isBool := rawMerge.(bool)
			if !isBool {
				problems = append(problems, fmt.Sprintf("[%q].merge must be a boolean", trimmed))
				bad = true
			}
			merge = b
		}
		if _, isObj := value.(map[string]any); hasValue && merge && !isObj {
			problems = append(problems, fmt.Sprintf("[%q].value must be a JSON object when merge is true", trimmed))
			bad = true
		}
		if bad {
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			problems = append(problems, fmt.Sprintf("[%q].value is not JSON-encodable: %v", trimmed, err))
			continue
		}
		ops = append(ops, agendaUpdateOp{key: trimmed, value: encoded, merge: merge})
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("compact: agenda_updates has %d error(s): %s", len(problems), strings.Join(problems, "; "))
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].key < ops[j].key })
	return ops, nil
}

// compactExecutorRefusal gates a classified public executor: self only, no
// agenda_updates, and a live board binding on entry. Shared by dispatch
// preflight and handleCompact so neither can demote it to an ordinary caller.
func (s *Server) compactExecutorRefusal(key, target string, agendaPresent bool, entry sessionEntry) string {
	conn := s.connectionSessionKey()
	if target = strings.TrimSpace(target); key != conn || target != "" && target != conn {
		return "compact: target must be this session"
	}
	if agendaPresent {
		return "compact: whiteboard executor may not update agenda"
	}
	if !s.boardSidecarCaller(conn) {
		return "compact: whiteboard executor unavailable"
	}
	if _, ok := s.boardSidecarFor(conn, entry); !ok {
		return "compact: whiteboard executor unavailable"
	}
	return ""
}

// compactedSessionKey names the session an accepted compaction applies to, or
// "" when target is an address only the daemon can resolve. It never falls
// back to the caller's key; that session's restore bundle resets its ledger.
func (s *Server) compactedSessionKey(key, target string, out wsagent.CompactResult) string {
	if out.TargetSessionKey != "" {
		return out.TargetSessionKey
	}
	if target == "" || target == key {
		return key
	}
	if _, found := s.lookupSession(target); found {
		return target
	}
	return ""
}

func (s *Server) handleCompact(ctx context.Context, id json.RawMessage, args map[string]any) response {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	target, _ := args["target"].(string)
	target = strings.TrimSpace(target)
	executor := s.publicExecutorConnection()
	if executor && key == "" {
		key = s.connectionSessionKey()
	}
	entry, found := s.lookupSession(key)
	if !found {
		return toolTextResponse(id, "", fmt.Errorf("compact: unknown_session"))
	}
	if executor {
		raw, present := args["agenda_updates"]
		if refusal := s.compactExecutorRefusal(key, target, present && raw != nil, entry); refusal != "" {
			return toolTextResponse(id, "", errors.New(refusal))
		}
	}
	if s.sessionEntryForArgs(args).companionRole == CompanionRoleRigStudio && target != "" && target != key {
		return toolTextResponse(id, "", fmt.Errorf("compact: Rig Studio sessions may compact only themselves"))
	}
	var resume *bool
	if b, ok := args["resume"].(bool); ok {
		resume = &b
	}
	// Legacy summary and lead_summary inputs are accepted silently for T0
	// compatibility and ignored: compaction always uses the plain Compact path.
	// hint travels with the request to whichever session is compacted,
	// including a hidden-target descendant, and never touches agenda.
	hint, _ := args["hint"].(string)
	var agendaOps []agendaUpdateOp
	if rawUpdates, present := args["agenda_updates"]; present && rawUpdates != nil {
		var err error
		agendaOps, err = parseCompactAgendaUpdates(key, target, rawUpdates)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	out := wsagent.CompactResult{Status: "unsupported", Reason: "native compaction requires a hosted session"}
	if runner, ok := s.agents.(compactRunner); ok {
		out = runner.CompactWithHint(key, target, resume, hint)
	} else if s.workerForwards() {
		// The token route limits this request to the token's own key. A
		// hint-less call keeps the legacy body byte-identical.
		payload := map[string]any{"target": target, "resume": resume}
		if hint != "" {
			payload["hint"] = hint
		}
		if err := s.workerCall(ctx, "compact", payload, workerForwardTimeout, &out); err != nil {
			out = wsagent.CompactResult{Status: "error", Reason: err.Error()}
		}
	}
	queued := out.Status == "queued" || out.Status == "pending"
	if queued {
		if compacted := s.compactedSessionKey(key, target, out); compacted != "" {
			s.resetPrepareLedgerOrWarn(compacted, "")
		}
	}
	var agendaNote string
	if queued && len(agendaOps) > 0 {
		var err error
		agendaNote, err = s.sessions.applyAgendaUpdates(key, agendaOps)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("compact: agenda_updates: %w", err))
		}
		agendaNote = s.gatedAgendaSizeNote(key, agendaNote)
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, compactJSONResult{CompactResult: out}, nil)
	}
	text := fmt.Sprintf("%s: %s", out.Status, out.Reason)
	if agendaNote != "" {
		text += "\n" + agendaNote
	}
	return toolTextResponse(id, text, nil)
}

func compactionConfigEntries() []configKeyEntry {
	return []configKeyEntry{
		compactionLeadModeEntry(),
		compactionSummaryModeEntry(),
		compactionWorkerModeEntry(),
		compactionKeyEntry("compaction.lead_advisory"),
		compactionKeyEntry("compaction.lead_hard"),
		compactionKeyEntry("compaction.worker_advisory"),
		compactionKeyEntry("compaction.worker_hard"),
		compactionNativeFallbackPercentEntry(),
		compactionIdleNudgeTokensEntry(),
		compactionIdleNudgeSecondsEntry(),
	}
}

var compactionIdleNudgeTokensKey = declaredConfigKey{
	Key:  wsconfig.ItemCompactionIdleNudgeTokens,
	Type: declaredTypeInteger, Minimum: int64Ptr(0),
	DefaultScope: wsconfig.ScopeProject,
	Default:      wsconfig.CompactionDefaults[wsconfig.ItemCompactionIdleNudgeTokens],
	DefaultValue: int64(wsconfig.DefaultCompactionIdleNudgeTokens),
	Description:  "Context token threshold for an idle compaction suggestion; 0 disables the suggestion.",
}

func compactionIdleNudgeTokensEntry() configKeyEntry {
	e := compactionNativeFallbackPercentEntry()
	e.Key = wsconfig.ItemCompactionIdleNudgeTokens
	e.Declared = &compactionIdleNudgeTokensKey
	e.ValueFields = []tuningField{{Name: "value", Description: "Context token threshold for an idle compaction suggestion; 0 disables the suggestion."}}
	e.Normalize = func(value string) (string, error) {
		n, err := wsconfig.ParseIdleNudgeTokens(value)
		return strconv.Itoa(n), err
	}
	return e
}

var compactionIdleNudgeSecondsKey = declaredConfigKey{
	Key:  wsconfig.ItemCompactionIdleNudgeSeconds,
	Type: declaredTypeInteger, Minimum: int64Ptr(1), Maximum: int64Ptr(wsconfig.MaxCompactionIdleNudgeSeconds),
	DefaultScope: wsconfig.ScopeProject,
	Default:      wsconfig.CompactionDefaults[wsconfig.ItemCompactionIdleNudgeSeconds],
	DefaultValue: int64(wsconfig.DefaultCompactionIdleNudgeSeconds),
	Description:  "Idle duration in seconds before suggesting compaction; positive integer.",
}

func compactionIdleNudgeSecondsEntry() configKeyEntry {
	e := compactionNativeFallbackPercentEntry()
	e.Key = wsconfig.ItemCompactionIdleNudgeSeconds
	e.Declared = &compactionIdleNudgeSecondsKey
	e.ValueFields = []tuningField{{Name: "value", Description: "Idle duration in seconds before suggesting compaction; positive integer."}}
	e.Normalize = func(value string) (string, error) {
		n, err := wsconfig.ParseIdleNudgeSeconds(value)
		return strconv.FormatInt(n, 10), err
	}
	return e
}

func appendCompactionTuningKnobs(resolver *wsconfig.Resolver, sessionKey, harness string, appendKnob func(configKeyEntry, tuningKnob), registries ...map[string]wsagent.BackendRegistration) {

	{
		entry := registryEntryByKey(wsconfig.ItemCompactionLeadMode)
		rv, _, _ := resolveCompactionValue(resolver, sessionKey, entry.Key, harness, registries...)
		def := wsconfig.CompactionDefaults[entry.Key]
		appendKnob(entry, tuningKnob{
			ID:             entry.Key,
			Kind:           "workflow_preference",
			Description:    "Hosted lead compaction mode: native uses the harness's built-in compaction; ws uses ws-managed checkpoints and native session rotation. Backends without native compaction always run ws.",
			Writer:         tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": entry.Key}},
			Reset:          &tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": entry.Key, "reset": "true"}},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        tuningScopedValue{Value: rv.Value, Scope: string(rv.Scope)},
			Default:        &def,
		})
	}

	{
		entry := registryEntryByKey(wsconfig.ItemCompactionWorkerMode)
		rv, _, _ := resolveCompactionValue(resolver, sessionKey, entry.Key, harness, registries...)
		def := wsconfig.CompactionDefaults[entry.Key]
		appendKnob(entry, tuningKnob{
			ID:             entry.Key,
			Kind:           "workflow_preference",
			Description:    "Hosted worker compaction mode: native uses the harness's built-in compaction; ws uses ws-managed checkpoints and session rotation. Backends without native compaction always run ws.",
			Writer:         tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": entry.Key}},
			Reset:          &tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": entry.Key, "reset": "true"}},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        tuningScopedValue{Value: rv.Value, Scope: string(rv.Scope)},
			Default:        &def,
		})
	}

	for _, key := range []string{"compaction.lead_advisory", "compaction.lead_hard", "compaction.worker_advisory", "compaction.worker_hard"} {
		entry := registryEntryByKey(key)
		rv, _, _ := resolveCompactionValue(resolver, sessionKey, key, harness, registries...)
		def := wsconfig.CompactionDefaults[key]
		appendKnob(entry, tuningKnob{ID: key, Kind: "workflow_preference", Description: "Hosted native compaction threshold, checked at idle boundaries. Advisory asks for durable agenda state; hard queues native compaction. Read at process start and reloaded on config.tune before the next threshold check.", Writer: tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": key}}, Reset: &tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": key, "reset": "true"}}, SelectorFields: entry.SelectorFields, ValueFields: entry.ValueFields, Current: tuningScopedValue{Value: rv.Value, Scope: string(rv.Scope)}, Default: &def})
	}

	for _, key := range []string{wsconfig.ItemCompactionNativeFallbackPercent, wsconfig.ItemCompactionIdleNudgeTokens, wsconfig.ItemCompactionIdleNudgeSeconds} {
		entry := registryEntryByKey(key)
		rv, _, _ := resolveCompactionValue(resolver, sessionKey, entry.Key, harness, registries...)
		def := wsconfig.CompactionDefaults[entry.Key]
		appendKnob(entry, tuningKnob{ID: entry.Key, Kind: "workflow_preference", Description: entry.ValueFields[0].Description, Writer: tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": entry.Key}}, Reset: &tuningWriter{Tool: "config.tune", FixedArguments: map[string]string{"key": entry.Key, "reset": "true"}}, SelectorFields: entry.SelectorFields, ValueFields: entry.ValueFields, Current: tuningScopedValue{Value: rv.Value, Scope: string(rv.Scope)}, Default: &def})
	}

}
