package mcp

import (
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
)

func builtinConfigDefaults() map[string]string {
	defaults := map[string]string{
		wsconfig.ItemCodexAppServerMultiplexer:            codexAppServerMultiplexerKey.Default,
		wsconfig.ComputerUsePathKey:                       computerUsePathKey.Default,
		wsconfig.ComputerUseMirrorKey:                     computerUseMirrorKey.Default,
		wsconfig.ItemCodeIndexEnabled:                     codeIndexEnabledKey.Default,
		wsconfig.ItemCodeIndexGrammarMirrorURL:            codeIndexGrammarMirrorURLKey.Default,
		wsconfig.ItemCodeIndexGrammarLocalDir:             codeIndexGrammarLocalDirKey.Default,
		wsconfig.ItemHostedLeadIdleTimeoutSeconds:         leadIdleTimeoutKey.Default,
		raceGroupMaxSiblingsKey.Key:                       raceGroupMaxSiblingsKey.Default,
		wsconfig.HostedPluginPackageKey:                   "wsflow",
		wsconfig.ItemWorkflowPreferSubagent:               "on",
		wsconfig.ItemWorkflowWhiteboardEnabled:            "off",
		wsconfig.ItemWorkflowPreferDiagram:                "off",
		wsconfig.ItemWorkflowWhiteboardLogEmoji:           "off",
		wsconfig.ItemWorkflowTrackerEnabled:               "off",
		wsconfig.ItemMCPCodeMode:                          "on",
		wsconfig.ItemExecNativeToolRemoval:                "on",
		wsconfig.ItemFSNativeToolRemoval:                  "on",
		wsconfig.ItemAgentQuotaContinuation:               "off",
		wsconfig.ItemAgentTierRoutingExpose:               "off",
		wsconfig.ItemAgentRejectBareSpawnTier:             "false",
		wsconfig.ItemAgentUserMessagePreRouter:            userMessagePreRouterKey.Default,
		wsconfig.ItemAgentTierRoutingDynamic:              tierRoutingDynamicKey.Default,
		wsconfig.ItemFSPipeEnabled:                        fsPipeEnabledKey.Default,
		wsconfig.ItemFSReadConfinement:                    fsReadConfinementKey.Default,
		wsconfig.ItemPrepareMode:                          prepareModeKey.Default,
		wsconfig.ItemPrepareTimeoutSec:                    prepareTimeoutSecKey.Default,
		wsconfig.ItemWorkflowProfile:                      "direct",
		wsconfig.ItemWorkflowMode:                         string(wsflowmode.DefaultID()),
		wsconfig.ItemSageReview:                           "auto",
		wsconfig.ItemSageReviewDesign:                     "auto",
		wsconfig.ItemTicketReviewAutoAck:                  "on",
		wsconfig.ItemReviewPhase:                          "lite",
		wsconfig.ItemBootstrapAlarm:                       "on",
		wsconfig.ItemWorktreePool:                         defaultWorktreePoolTemplate,
		wsconfig.ItemTicketAssigneeAware:                  "off",
		wsconfig.ItemWorktreeNudgeStaleDays:               worktreeNudgeStaleDaysKey.Default,
		wsconfig.ItemWorktreeNudgePreservedGB:             worktreeNudgePreservedGBKey.Default,
		wsconfig.ItemReviewWatermarkMode:                  reviewWatermarkModeKey.Default,
		wsconfig.ItemReviewWatermarkMerges:                reviewWatermarkMergesKey.Default,
		wsconfig.ItemReviewWatermarkLines:                 reviewWatermarkLinesKey.Default,
		wsconfig.ItemGitCommitProvenance:                  commitProvenanceOff,
		wsconfig.ItemGitMergeSizeSoftBytes:                gitMergeSizeSoftBytesKey.Default,
		wsconfig.ItemGitMergeSizeHardBytes:                gitMergeSizeHardBytesKey.Default,
		wsconfig.ItemGitMergeSizeSoftLines:                gitMergeSizeSoftLinesKey.Default,
		wsconfig.ItemGitMergeSizeHardLines:                gitMergeSizeHardLinesKey.Default,
		wsconfig.ItemGitMergeSizeExtensions:               gitMergeSizeExtensionsKey.Default,
		wsconfig.ItemAgentChildWaitingDays:                strconv.Itoa(wsagent.DefaultChildWaitingDays),
		wsconfig.ItemAgentDisabledHarnesses:               "",
		wsconfig.ItemAgentKeepAwakeDuringTurns:            keepAwakeDuringTurnsKey.Default,
		wsconfig.ItemWerkWebResearch:                      werkWebResearchKey.Default,
		wsconfig.ItemWerkWebResearchMaxUses:               werkWebResearchMaxUsesKey.Default,
		wsconfig.ItemWerkWebResearchSyncWindowSeconds:     werkWebResearchSyncWindowSecondsKey.Default,
		wsconfig.ItemWerkWebSearch:                        werkWebSearchKey.Default,
		wsconfig.ItemWerkWebSearchMaxUses:                 werkWebSearchMaxUsesKey.Default,
		wsconfig.ItemWerkWebSearchMaxResults:              werkWebSearchMaxResultsKey.Default,
		wsconfig.ItemWerkWebSearchEngine:                  werkWebSearchEngineKey.Default,
		wsconfig.ItemWerkWebSearchSIWC:                    werkWebSearchSIWCKey.Default,
		wsconfig.ItemAgentWorkerSupervisor:                "off",
		wsconfig.ItemAgentWorkerSupervisorCooldownMinutes: workerSupervisorCooldownKey.Default,
		wsconfig.ItemAgentWorkerSupervisorAlertCap:        workerSupervisorAlertCapKey.Default,
	}
	for key, value := range wsconfig.CompactionDefaults {
		defaults[key] = value
	}
	for key, value := range builtinReviewRuleDefaults() {
		defaults[key] = value
	}
	return defaults
}

func builtinConfigAndPromptDefaults() map[string]string {
	defaults := builtinConfigDefaults()
	for k, v := range builtinPromptOverrideDefaults() {
		defaults[k] = v
	}
	return defaults
}

// sessionConfigOptions anchors the committed repo scope at sessionKey's
// canonical worktree root. A keyless call or an unknown key leaves RepoRoot
// empty, so the repo scope drops out rather than erroring.
func (s *Server) sessionConfigOptions(sessionKey string) wsconfig.Options {
	opts := s.configOptions()
	if key := strings.TrimSpace(sessionKey); key != "" {
		if entry, found := s.lookupSession(key); found {
			opts.RepoRoot = entry.root
		}
	}
	return opts
}

// sessionResolver is the single constructor for a layered-config read made on
// behalf of sessionKey: session overrides through the session store, and the
// repo scope anchored by sessionConfigOptions. A reader whose keys are all
// global-only or not resolver-backed may skip it, since the repo layer never
// applies to those.
func (s *Server) sessionResolver(sessionKey string, builtins map[string]string) wsconfig.Resolver {
	adapter := sessionConfigAdapter{s: s.sessions}
	return wsconfig.NewResolver(s.sessionConfigOptions(sessionKey), builtins, adapter, adapter)
}

// resolveBucketedOverrideRows re-resolves the bare-key row of each
// harness-bucketed registry knob in the scoped overrides view for this
// session's harness. ScopedShow reads the bare key only, which for a bucketed
// knob is the legacy value or builtin; the effective value lives under the
// bucket keys. The per-bucket rows are left as ScopedShow reported them: they
// show where stored values live.
func (s *Server) resolveBucketedOverrideRows(resolver *wsconfig.Resolver, sessionKey string, view *wsconfig.View) error {
	for i := range view.ResolvedOverrides {
		item := &view.ResolvedOverrides[i]
		entry := registryEntryByKey(item.Key)
		if !entry.HarnessBucketed() {
			continue
		}
		rv, _, err := resolveHarnessBucketed(resolver, sessionKey, item.Key, s.playbookHarness())
		if err != nil {
			return err
		}
		item.Value, item.Scope = rv.Value, rv.Scope
	}
	return nil
}

// configListView is the combined config.list JSON payload (260814 Phase 2):
// the embedded wsconfig.View flattens config.show's path/config/
// resolved_overrides at the top level exactly as config.show emitted them, and
// Knobs carries config.tuning's per-key catalog under a new "knobs" key. Both
// contracts are preserved side by side rather than one subsuming the other.
type configListView struct {
	wsconfig.View
	Knobs []tuningKnob `json:"knobs"`
	// ManifestErrors names each adapter key manifest rejected at startup.
	ManifestErrors []string `json:"manifest_errors,omitempty"`
}

// resolveAgentTierResult is the config.resolve_agent JSON payload (260905
// Phase 3): the resolved backend/model/effort for a fixed tier under a
// harness, plus which alias bucket answered (Open Decisions #2) so a
// caller (the Pi adapter) can tell a real pi-bucket hit from a
// cross-harness fallback without re-deriving the resolution chain itself.
type resolveAgentTierResult struct {
	Backend      string `json:"backend"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	ResolvedFrom string `json:"resolved_from"`
	// Trace is the agent.tier_routing path of a role tier, alias, explicit
	// target, or bundle; empty for a bare size.
	Trace string `json:"trace,omitempty"`
}

// promptOverrideValue is one resolved override for a declared point: the harness
// bucket it applies to, the scope it resolved from, and the stored value.
type promptOverrideValue struct {
	Harness string `json:"harness"`
	Scope   string `json:"scope"`
	Value   string `json:"value"`
}

// promptOverridePoint is a declared override-point plus any current override
// values, shaped for the config.prompt JSON listing.
type promptOverridePoint struct {
	PointId   string                `json:"pointId"`
	Desc      string                `json:"desc"`
	Overrides []promptOverrideValue `json:"overrides"`
}

// buildPromptOverrideListing resolves the current override value+scope for each
// declared point across every harness bucket. Unset buckets (empty resolved
// value) are omitted. Session-scope values are only visible when sessionKey is
// non-empty (mirroring config.show).
func buildPromptOverrideListing(points []overridePointDecl, resolver *wsconfig.Resolver, sessionKey string) []promptOverridePoint {
	listing := make([]promptOverridePoint, 0, len(points))
	for _, p := range points {
		entry := promptOverridePoint{PointId: p.PointId, Desc: p.Desc, Overrides: []promptOverrideValue{}}
		for _, harness := range harnessBuckets {
			rv, _ := resolver.Get(sessionKey, harnessBucketKey("prompt."+p.PointId, harness))
			if strings.TrimSpace(rv.Value) == "" {
				continue
			}
			entry.Overrides = append(entry.Overrides, promptOverrideValue{
				Harness: harness,
				Scope:   string(rv.Scope),
				Value:   rv.Value,
			})
		}
		listing = append(listing, entry)
	}
	return listing
}

// formatPromptOverrideListing renders the canonical text view of the override
// listing: one block per point and a single trailing pointer to ws:lead-tune.
func formatPromptOverrideListing(listing []promptOverridePoint) string {
	var b strings.Builder
	for _, p := range listing {
		fmt.Fprintf(&b, "%s\n", p.PointId)
		if p.Desc != "" {
			fmt.Fprintf(&b, "  %s\n", p.Desc)
		}
		if len(p.Overrides) == 0 {
			b.WriteString("  (no overrides set)\n")
		} else {
			for _, o := range p.Overrides {
				fmt.Fprintf(&b, "  harness=%s scope=%s\n", o.Harness, o.Scope)
			}
		}
		b.WriteString("\n")
	}
	b.WriteString("Tuning manual & how-to: run the ws:lead-tune skill.\n")
	return b.String()
}

type tuningCatalog struct {
	Knobs []tuningKnob `json:"knobs"`
}

type tuningKnob struct {
	ID             string        `json:"id"`
	Kind           string        `json:"kind"`
	Description    string        `json:"description,omitempty"`
	Writer         tuningWriter  `json:"writer"`
	Reset          *tuningWriter `json:"reset,omitempty"`
	SelectorFields []tuningField `json:"selector_fields,omitempty"`
	ValueFields    []tuningField `json:"value_fields,omitempty"`
	Current        any           `json:"current"`
	// Default is the declared default of an adapter-declared knob; built-in
	// knobs state theirs in Description.
	Default *string `json:"default,omitempty"`
	// RepoScope reports whether the committed repo-scope file can set this
	// knob (configKeyEntry.RepoScoped).
	RepoScope bool `json:"repo_scope"`
	// RepoKey is the key a repo-scope file entry stores this knob under, set
	// only when RepoScope is true. It differs from ID for prompt.* knobs,
	// whose stored keys carry a harness bucket suffix.
	RepoKey string `json:"repo_key,omitempty"`
	// RepoMember names the config-file member RepoKey lives in when it is not
	// overrides: structured_overrides for a structured (object) knob.
	RepoMember string `json:"repo_member,omitempty"`
	// ValueSchema is the JSON Schema of a structured knob's value.
	ValueSchema any `json:"value_schema,omitempty"`
	// Error reports why Current could not be resolved (an invalid stored
	// value, naming its file and key); config.list still lists the knob so
	// the lead can fix it.
	Error string `json:"error,omitempty"`
}

type tuningWriter struct {
	Tool           string            `json:"tool"`
	FixedArguments map[string]string `json:"fixed_arguments,omitempty"`
}

type tuningField struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Required    bool     `json:"required,omitempty"`
}

type tuningScopedValue struct {
	Value string `json:"value"`
	Scope string `json:"scope"`
}

type tuningAgentTierCurrent struct {
	Provider string `json:"provider,omitempty"`
	Tier     string `json:"tier"`
	Harness  string `json:"harness"`
	Backend  string `json:"backend,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// hideConfigDiscovery applies the same visibility to the resolved view and
// its tuning catalog. lead-tune draws its entries from the latter.
// Clones Config.Overrides / Config.StructuredOverrides lazily on mutation so
// shared wsconfig RAM snapshots are never altered.
func hideConfigDiscovery(view *wsconfig.View, catalog *tuningCatalog) {
	var hidden map[string]bool
	for _, entry := range configRegistry {
		if entry.HiddenFromDiscovery() {
			if hidden == nil {
				hidden = make(map[string]bool)
			}
			hidden[entry.Key] = true
		}
	}
	if len(hidden) == 0 {
		return
	}
	var clonedOverrides, clonedStructured bool
	for key := range hidden {
		if _, ok := view.Config.Overrides[key]; ok {
			if !clonedOverrides {
				view.Config.Overrides = maps.Clone(view.Config.Overrides)
				clonedOverrides = true
			}
			delete(view.Config.Overrides, key)
		}
		if _, ok := view.Config.StructuredOverrides[key]; ok {
			if !clonedStructured {
				view.Config.StructuredOverrides = maps.Clone(view.Config.StructuredOverrides)
				clonedStructured = true
			}
			delete(view.Config.StructuredOverrides, key)
		}
	}
	view.ResolvedOverrides = slices.DeleteFunc(view.ResolvedOverrides, func(item wsconfig.ScopedItem) bool {
		return hidden[item.Key]
	})
	catalog.Knobs = slices.DeleteFunc(catalog.Knobs, func(knob tuningKnob) bool {
		return hidden[knob.ID]
	})
}

// hideRetiredConfigKeys omits retired keys from config.list display only.
// Stored overrides are never rewritten here; resolver reads and refused
// tunes leave the underlying files untouched. Maps are cloned lazily on
// mutation so shared wsconfig RAM snapshots are never altered.
func hideRetiredConfigKeys(view *wsconfig.View, catalog *tuningCatalog) {
	var clonedOverrides, clonedStructured bool
	for key := range view.Config.Overrides {
		if !isRetiredConfigKey(key) {
			continue
		}
		if !clonedOverrides {
			view.Config.Overrides = maps.Clone(view.Config.Overrides)
			clonedOverrides = true
		}
		delete(view.Config.Overrides, key)
	}
	for key := range view.Config.StructuredOverrides {
		if !isRetiredConfigKey(key) {
			continue
		}
		if !clonedStructured {
			view.Config.StructuredOverrides = maps.Clone(view.Config.StructuredOverrides)
			clonedStructured = true
		}
		delete(view.Config.StructuredOverrides, key)
	}
	view.ResolvedOverrides = slices.DeleteFunc(view.ResolvedOverrides, func(item wsconfig.ScopedItem) bool {
		return isRetiredConfigKey(item.Key)
	})
	catalog.Knobs = slices.DeleteFunc(catalog.Knobs, func(knob tuningKnob) bool {
		return isRetiredConfigKey(knob.ID)
	})
}

// harness selects the bucket a harness-bucketed knob's current value is
// resolved for (the session's detected harness; empty reads only all).
type agentsTierTuneResult struct {
	wsconfig.Config
	Warnings []string `json:"warnings"`
}

func tuneAgentsTier(opts wsconfig.Options, value any, harness string, scope wsconfig.Scope, reset bool) (agentsTierTuneResult, error) {
	cfg, removed, err := wsconfigservice.WriteTier(opts, value, harness, scope, reset)
	if err != nil {
		return agentsTierTuneResult{}, err
	}
	notifyCompactionTune("agents.tier")
	fields := value.(map[string]any)
	tier, _ := fields["tier"].(string)
	global := scope == wsconfig.ScopeGlobal
	result := agentsTierTuneResult{Config: cfg, Warnings: []string{}}
	if reset && !removed {
		result.Warnings = append(result.Warnings, "agents.tier leaf was absent in the selected scope; reset made no change")
	}
	if global {
		// Shadow detection is advisory: an unreadable project config cannot
		// prevent a successful write or reset of the selected global file.
		shadowed, shadowErr := wsconfig.HasProjectAgentsTierLeaf(opts, tier, harness)
		if shadowErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("could not check project scope for agents.tier shadowing: %v", shadowErr))
		} else if shadowed {
			result.Warnings = append(result.Warnings, "project scope stores this agents.tier tier/harness leaf and shadows the global value")
		}
	}
	return result, nil
}

// resolveReviewPhase resolves the review_phase knob under sessionKey; the
// session parent walk lets a lead's session value reach the worker keys it
// spawns, and the session's root anchors the committed repo scope so a team
// can commit the value. A read error is returned, never replaced by the
// builtin: a malformed committed file must not silently pick a review tier.
func (s *Server) resolveReviewPhase(sessionKey string) (string, error) {
	r := s.sessionResolver(sessionKey, builtinConfigDefaults())
	resolved, err := r.Get(sessionKey, wsconfig.ItemReviewPhase)
	if err != nil {
		return "", err
	}
	return resolved.Value, nil
}

// resolveSageReviewConfig resolves both Sage stage knobs under one session
// key: the design stage from sage_review_design and the completeness stage
// from sage_review. Each resolves independently — an old sage_review override
// never implies design review. A read error is returned: an empty value maps
// to a skipped posture, so swallowing it would silently bypass review.
func (s *Server) resolveSageReviewConfig(sessionKey string) (wsdoc.SageReviewConfig, error) {
	r := s.sessionResolver(sessionKey, builtinConfigDefaults())
	design, err := r.Get(sessionKey, wsconfig.ItemSageReviewDesign)
	if err != nil {
		return wsdoc.SageReviewConfig{}, err
	}
	completeness, err := r.Get(sessionKey, wsconfig.ItemSageReview)
	if err != nil {
		return wsdoc.SageReviewConfig{}, err
	}
	return wsdoc.SageReviewConfig{Design: design.Value, Completeness: completeness.Value}, nil
}

func currentWorkflowPreference(resolver *wsconfig.Resolver, sessionKey, itemKey string) tuningScopedValue {
	rv, _ := resolver.Get(sessionKey, itemKey)
	return tuningScopedValue{
		Value: rv.Value,
		Scope: string(rv.Scope),
	}
}

// currentHarnessBucketedValue is the catalog's current value of a
// harness-bucketed knob: the value that applies to harness.
func currentHarnessBucketedValue(resolver *wsconfig.Resolver, sessionKey, itemKey, harness string) tuningScopedValue {
	rv, _, _ := resolveHarnessBucketed(resolver, sessionKey, itemKey, harness)
	return tuningScopedValue{
		Value: rv.Value,
		Scope: string(rv.Scope),
	}
}

func currentAgentTierMappings(opts wsconfig.Options) ([]tuningAgentTierCurrent, error) {
	cfg, err := wsconfig.LoadAgentTierConfig(opts)
	if err != nil {
		return nil, err
	}
	rows := make([]tuningAgentTierCurrent, 0)
	for _, tier := range sortedAgentModelAliasKeys(cfg.Agents.ModelAliases) {
		byHarness := cfg.Agents.ModelAliases[tier]
		for _, harness := range sortedAgentTierKeys(byHarness) {
			value := byHarness[harness]
			rows = append(rows, tuningAgentTierCurrent{
				Tier:     tier,
				Harness:  harness,
				Provider: value.Provider,
				Backend:  value.Backend,
				Model:    value.Model,
				Effort:   value.Effort,
			})
		}
	}
	return rows, nil
}

func formatTuningCatalog(catalog tuningCatalog) string {
	var b strings.Builder
	for _, knob := range catalog.Knobs {
		fmt.Fprintf(&b, "%s (%s)\n", knob.ID, knob.Kind)
		if knob.Description != "" {
			fmt.Fprintf(&b, "  %s\n", knob.Description)
		}
		fmt.Fprintf(&b, "  writer: %s\n", knob.Writer.Tool)
		if len(knob.SelectorFields) > 0 {
			fmt.Fprintf(&b, "  selectors: %s\n", strings.Join(tuningFieldLabels(knob.SelectorFields), ", "))
		}
		if len(knob.ValueFields) > 0 {
			fmt.Fprintf(&b, "  values: %s\n", strings.Join(tuningFieldLabels(knob.ValueFields), ", "))
		}
		if current := formatTuningCurrent(knob.Current); current != "" {
			fmt.Fprintf(&b, "  current: %s\n", current)
		}
		if knob.Default != nil {
			fmt.Fprintf(&b, "  default: %s\n", *knob.Default)
		}
		fmt.Fprintf(&b, "  repo_scope: %s\n", yesNo(knob.RepoScope))
		if knob.RepoKey != "" {
			fmt.Fprintf(&b, "  repo_key: %s\n", knob.RepoKey)
		}
		if knob.RepoMember != "" {
			fmt.Fprintf(&b, "  repo_member: %s\n", knob.RepoMember)
		}
		if knob.ValueSchema != nil {
			fmt.Fprintf(&b, "  value_schema: %s\n", formatTuningCurrent(knob.ValueSchema))
		}
		if knob.Error != "" {
			fmt.Fprintf(&b, "  error: %s\n", knob.Error)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// formatManifestErrors renders the rejected adapter key manifests after the
// tuning catalog, so a lead reading config.list sees why declared keys are
// missing.
func formatManifestErrors(rejected []string) string {
	var b strings.Builder
	for _, msg := range rejected {
		fmt.Fprintf(&b, "config manifest rejected: %s\n", msg)
	}
	return b.String()
}

// effectiveConfigValue resolves the value of a resolver-backed knob that
// applies to sessionKey, through the session-anchored resolver with the
// declared and builtin defaults, and returns the stored key that answered. A
// harness-bucketed knob resolves for this server's session harness.
func (s *Server) effectiveConfigValue(entry configKeyEntry, sessionKey string) (wsconfig.ResolvedValue, string, error) {
	resolver := s.sessionResolver(sessionKey, s.declared.withDefaults(builtinConfigDefaults()))
	if isCompactionKey(entry.Key) {
		return s.compactionValue(&resolver, sessionKey, entry.Key, s.playbookHarness())
	}
	if entry.HarnessBucketed() {
		return resolveHarnessBucketed(&resolver, sessionKey, entry.Key, s.playbookHarness())
	}
	rv, err := resolver.Get(sessionKey, entry.Key)
	return rv, entry.Key, err
}

// resetEchoScope names the scope a config.tune reset removed the override from.
func resetEchoScope(explicitScope wsconfig.Scope, entry configKeyEntry) wsconfig.Scope {
	if explicitScope != "" {
		return explicitScope
	}
	return entry.DefaultScope()
}

func tuningFieldLabels(fields []tuningField) []string {
	labels := make([]string, 0, len(fields))
	for _, field := range fields {
		label := field.Name
		if len(field.Enum) > 0 {
			values := make([]string, 0, len(field.Enum))
			for _, value := range field.Enum {
				if value == "" {
					values = append(values, "<empty>")
				} else {
					values = append(values, value)
				}
			}
			label += "[" + strings.Join(values, "|") + "]"
		}
		labels = append(labels, label)
	}
	return labels
}

func formatTuningCurrent(current any) string {
	raw, err := json.Marshal(current)
	if err != nil || string(raw) == "null" {
		return ""
	}
	return string(raw)
}

func sortedAgentModelAliasKeys(values map[string]map[string]wsconfig.AgentTier) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedAgentTierKeys(values map[string]wsconfig.AgentTier) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// tuneStringValueRejection returns a type-accurate error when config.tune's
// value is present and non-null but not a string, for a key whose writer reads
// a string. Absent and explicit null values return nil and fall through to the
// key's existing empty-value handling, matching typedArrayRejection.
func tuneStringValueRejection(key string, value any, present bool) error {
	if !present || value == nil {
		return nil
	}
	if _, ok := value.(string); ok {
		return nil
	}
	return fmt.Errorf("config.tune: %s value must be a string; got %s", key, jsonValueTypeName(value))
}
