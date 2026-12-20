package wsconfigservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type TransferRow struct {
	TransferRecord
	Category   string          `json:"category"`
	Applicable bool            `json:"applicable"`
	Status     string          `json:"status"`
	Current    json.RawMessage `json:"current,omitempty"`
	Warnings   []string        `json:"warnings"`
}

type TransferPreview struct {
	Rows        []TransferRow        `json:"rows"`
	Revision    string               `json:"revision"`
	Diagnostics []TransferDiagnostic `json:"diagnostics"`
}

func sensitiveTransferMember(key string) bool {
	name := normalizeCredentialKey(key)
	for _, marker := range []string{"apikey", "accesskey", "privatekey", "token", "secret", "password", "authorization", "credential", "endpoint", "sourcedir", "sourcelist"} {
		if strings.Contains(name, marker) {
			return true
		}
	}
	return false
}

var absoluteMachinePath = regexp.MustCompile(`(?i)(^|[\s"'=])(?:[a-z]:[\\/]|\\\\|/(?:Users|home|private|var|etc|tmp|opt|mnt|Volumes)/)`)

// portableJSON rejects nested credential-shaped data and machine paths, including
// JSON encoded inside an ordinary string override. It never returns input text.
func portableJSON(raw json.RawMessage) bool {
	return portableJSONDepth(raw, 0)
}

func portableJSONDepth(raw json.RawMessage, depth int) bool {
	if depth > 64 {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var walk func(int) bool
	walk = func(level int) bool {
		if level > 64 {
			return false
		}
		token, err := dec.Token()
		if err != nil {
			return false
		}
		switch token := token.(type) {
		case json.Delim:
			switch token {
			case '{':
				seen := map[string]bool{}
				for dec.More() {
					field, err := dec.Token()
					if err != nil {
						return false
					}
					key, ok := field.(string)
					if !ok || seen[key] || sensitiveTransferMember(key) {
						return false
					}
					seen[key] = true
					if !walk(level + 1) {
						return false
					}
				}
				close, err := dec.Token()
				return err == nil && close == json.Delim('}')
			case '[':
				for dec.More() {
					if !walk(level + 1) {
						return false
					}
				}
				close, err := dec.Token()
				return err == nil && close == json.Delim(']')
			default:
				return false
			}
		case string:
			if strings.HasPrefix(token, "/") || strings.HasPrefix(token, "\\") || absoluteMachinePath.MatchString(token) {
				return false
			}
			trimmed := strings.TrimSpace(token)
			if (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)) {
				return portableJSONDepth([]byte(trimmed), level+1)
			}
		}
		return true
	}
	return walk(depth) && func() bool { _, err := dec.Token(); return err == io.EOF }()
}

func transferDecode(raw json.RawMessage, value any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(value); err != nil {
		return ErrInvalid
	}
	if dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}

// StoredTransfer reads only exact raw source scopes. Excluded/unknown records
// appear as diagnostics with no value, never as serialized configuration.
func (c *Catalog) StoredTransfer(opts wsconfig.Options) (TransferBundle, error) {
	bundle := TransferBundle{}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		cfg, _, err := wsconfig.ReadStoredConfig(opts, scope)
		if err != nil {
			return TransferBundle{}, err
		}
		known := map[string]bool{}
		add := func(key string, selectors map[string]string, value any) {
			raw, _ := json.Marshal(value)
			if stored, ok := value.(json.RawMessage); ok {
				raw = slices.Clone(stored)
			}
			r := TransferRecord{Scope: scope, Key: key, Selectors: selectors, Value: raw}
			r.ID = TransferRecordID(r)
			category, disposition := TransferClassification(key)
			if category == "" || disposition != "portable" || !portableJSON(raw) {
				code := "unknown_key"
				if disposition == "excluded" {
					code = "excluded"
				} else if disposition == "portable" {
					code = "unsafe_value"
				}
				bundle.Diagnostics = append(bundle.Diagnostics, TransferDiagnostic{Code: code, Key: key, Scope: scope})
				return
			}
			bundle.Records = append(bundle.Records, r)
		}
		// Private storage never crosses machines. A matching pair is projected
		// without its local identifier; even stale markers suppress the scalar.
		known[wsconfig.ItemCompanionWorkBinding] = true
		if wsconfig.IsCompanionWorkMarker(cfg.Overrides[wsconfig.ItemCompanionWorkTier]) {
			known[wsconfig.ItemCompanionWorkTier] = true
		}
		if scope == wsconfig.ScopeGlobal {
			if choice, active := wsconfig.ActiveCompanionWorkChoice(cfg); active {
				add(wsconfig.ItemCompanionWorkBinding, nil, choice)
			}
		}
		for _, key := range c.keys {
			if key == wsconfig.ItemCompanionWorkBinding || key == wsconfig.ItemCompanionWorkTier && known[key] {
				continue
			}
			rule := c.rules[key]
			if strings.HasSuffix(key, ".*") || key == "agents.tier" {
				continue
			}
			if rule.Structured {
				if raw, ok := cfg.StructuredOverrides[key]; ok {
					known[key] = true
					add(key, nil, raw)
				}
				continue
			}
			harnesses := rule.Harnesses
			if len(harnesses) == 0 {
				harnesses = []string{""}
			}
			// Bare historical values remain distinct and selectable, without being
			// confused with a synthesized wildcard value.
			if len(rule.Harnesses) > 0 && !slices.Contains(harnesses, "") {
				harnesses = append(slices.Clone(harnesses), "")
			}
			for _, harness := range harnesses {
				storedKey := rule.StoreKey(harness)
				if value, ok := cfg.Overrides[storedKey]; ok && !known[storedKey] {
					selectors := map[string]string{}
					if harness != "" {
						selectors["harness"] = harness
					}
					known[storedKey] = true
					add(key, selectors, value)
				}
			}
		}
		for key, value := range cfg.Overrides {
			if known[key] {
				continue
			}
			if wsconfig.ValidPreferenceKey(key) {
				known[key] = true
				add(key, nil, value)
				continue
			}
			category, disposition := TransferClassification(key)
			_ = category
			code := "unknown_key"
			if disposition == "excluded" {
				code = "excluded"
			}
			bundle.Diagnostics = append(bundle.Diagnostics, TransferDiagnostic{Code: code, Key: key, Scope: scope})
		}
		for key, raw := range cfg.StructuredOverrides {
			if strings.HasPrefix(key, wsconfig.HarnessInstructionsPrefix) {
				if _, ok := c.rule(key); ok && scope == wsconfig.ScopeGlobal {
					known[key] = true
					add(key, nil, raw)
				}
			}
			if known[key] {
				continue
			}
			_, disposition := TransferClassification(key)
			code := "unknown_key"
			if disposition == "excluded" {
				code = "excluded"
			}
			bundle.Diagnostics = append(bundle.Diagnostics, TransferDiagnostic{Code: code, Key: key, Scope: scope})
		}
		for tier, value := range cfg.Agents.Tiers {
			add("agents.tier", map[string]string{"tier": tier}, value)
		}
		for tier, buckets := range cfg.Agents.ModelAliases {
			for harness, value := range buckets {
				add("agents.model_aliases", map[string]string{"tier": tier, "harness": harness}, value)
			}
		}
	}
	// Stored keys may contain arbitrary text. Preserve the diagnostic without
	// exporting a key that the interchange token validator would reject.
	for i := range bundle.Diagnostics {
		if !transferToken(bundle.Diagnostics[i].Key) {
			bundle.Diagnostics[i].Key = ""
		}
	}
	slices.SortFunc(bundle.Records, func(a, b TransferRecord) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(bundle.Diagnostics, func(a, b TransferDiagnostic) int {
		return strings.Compare(string(a.Scope)+a.Key+a.Code, string(b.Scope)+b.Key+b.Code)
	})
	return bundle, nil
}

func (c *Catalog) prepareTransfer(scope wsconfig.Scope, r TransferRecord, current wsconfig.Config) (Mutation, TransferRecord, error) {
	_, disposition := TransferClassification(r.Key)
	if disposition != "portable" || !portableJSON(r.Value) {
		return Mutation{}, r, ErrInvalid
	}
	if scope != wsconfig.ScopeGlobal && scope != wsconfig.ScopeProject {
		return Mutation{}, r, ErrScope
	}
	if r.Key == wsconfig.ItemCompanionWorkBinding {
		if _, ok := c.rule(r.Key); !ok {
			return Mutation{}, r, ErrInvalid
		}
		choice, err := companionTransferChoice(scope, r)
		if err != nil {
			return Mutation{}, r, err
		}
		if c.ValidateCompanionChoice == nil {
			return Mutation{}, r, errCompanionTransferUnavailable
		}
		if err := c.ValidateCompanionChoice(choice); err != nil {
			return Mutation{}, r, errCompanionTransferUnavailable
		}
		return Mutation{StoredKey: r.Key, IsStructured: true}, r, nil
	}
	if r.Key == "agents.tier" || r.Key == "agents.model_aliases" {
		if len(r.Selectors) != 1 && r.Key == "agents.tier" {
			return Mutation{}, r, ErrInvalid
		}
		if r.Key == "agents.model_aliases" && len(r.Selectors) != 2 {
			return Mutation{}, r, ErrInvalid
		}
		tier, harness := r.Selectors["tier"], r.Selectors["harness"]
		if r.Key == "agents.tier" {
			harness = "default"
		}
		var value wsconfig.AgentTier
		if transferDecode(r.Value, &value) != nil || wsconfig.ValidateStoredTier(tier, harness, value) != nil {
			return Mutation{}, r, ErrInvalid
		}
		return Mutation{StoredKey: r.Key}, r, nil
	}
	rule, ok := c.rule(r.Key)
	if !ok {
		return Mutation{}, r, ErrInvalid
	}
	if rule.GlobalOnly && scope == wsconfig.ScopeProject && !rule.projectStored(scope) {
		return Mutation{}, r, ErrScope
	}
	if strings.HasPrefix(r.Key, wsconfig.HarnessInstructionsPrefix) {
		if scope != wsconfig.ScopeGlobal || r.Scope != wsconfig.ScopeGlobal {
			return Mutation{}, r, ErrScope
		}
		if len(r.Selectors) != 0 || wsconfig.ValidateHarnessInstructionsValue(strings.TrimPrefix(r.Key, wsconfig.HarnessInstructionsPrefix), r.Value) != nil {
			return Mutation{}, r, ErrInvalid
		}
		return Mutation{Operation: Operation{Key: r.Key, Action: "set"}, StoredKey: r.Key, IsStructured: true, Structured: r.Value}, r, nil
	}
	var value any
	if transferDecode(r.Value, &value) != nil {
		return Mutation{}, r, ErrInvalid
	}
	// Legacy bare records use the exact registered scalar validator without
	// changing the raw key into a wildcard/harness bucket.
	bare := len(r.Selectors) == 0 && len(rule.Harnesses) > 0
	validationSelectors := r.Selectors
	if bare {
		validationSelectors = map[string]string{"harness": "*"}
		if !slices.Contains(rule.Harnesses, "*") {
			validationSelectors = map[string]string{"harness": rule.Harnesses[0]}
		}
	}
	m, err := c.Validate(scope, Operation{Key: r.Key, Selectors: validationSelectors, Action: "set", Value: value})
	if err != nil {
		return Mutation{}, r, err
	}
	if bare {
		m.StoredKey = r.Key
	}
	if m.IsStructured {
		// Validate via the active parser; retain raw relative targets/JSON rather
		// than persisting NormalizeObject's reconstructed representation.
		m.Structured = r.Value
	} else {
		rawString, ok := value.(string)
		if !ok {
			return Mutation{}, r, ErrInvalid
		}
		m.Scalar = rawString
	}
	return m, r, nil
}

func transferCurrent(cfg wsconfig.Config, r TransferRecord, m Mutation) json.RawMessage {
	var value any
	switch r.Key {
	case wsconfig.ItemCompanionWorkBinding:
		return companionTransferCurrent(cfg)
	case wsconfig.ItemCompanionWorkTier:
		if wsconfig.IsCompanionWorkMarker(cfg.Overrides[r.Key]) {
			return nil
		}
		if value, ok := cfg.Overrides[r.Key]; ok {
			raw, _ := json.Marshal(value)
			return raw
		}
		return nil
	case "agents.tier":
		v, ok := cfg.Agents.Tiers[r.Selectors["tier"]]
		if !ok {
			return nil
		}
		value = v
	case "agents.model_aliases":
		v, ok := cfg.Agents.ModelAliases[r.Selectors["tier"]][r.Selectors["harness"]]
		if !ok {
			return nil
		}
		value = v
	default:
		if m.IsStructured {
			return cfg.StructuredOverrides[m.StoredKey]
		}
		v, ok := cfg.Overrides[m.StoredKey]
		if !ok {
			return nil
		}
		value = v
	}
	raw, _ := json.Marshal(value)
	return raw
}

func checkTransferRouting(opts wsconfig.Options, scope wsconfig.Scope, raw json.RawMessage, current wsconfig.Config) error {
	routing, err := wsconfig.ParseTierRouting(raw)
	if err != nil {
		return ErrInvalid
	}
	if err := wsconfig.ValidateTierRoutingScope(routing, scope); err != nil {
		return ErrInvalid
	}
	// Single-slot roles author only "*" on transfer too, under the same
	// changed-selector rule as the structured writers: unchanged legacy
	// per-size selectors against the destination prior are retained. A
	// Project destination storing nothing inherits Global, so Global is
	// its effective prior (first-edit copying). The Project branch below
	// always reads Global for its bundle checks; read it once here and
	// reuse that read for both. Its error is still reported at the same
	// point in the Project branch as before.
	priorForPointers, _ := wsconfig.ParseTierRouting(current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
	var global wsconfig.Config
	var globalErr error
	if scope == wsconfig.ScopeProject {
		global, _, globalErr = wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
		if globalErr == nil {
			if _, stored := current.StructuredOverrides[wsconfig.ItemAgentTierRouting]; !stored {
				priorForPointers, _ = wsconfig.ParseTierRouting(global.StructuredOverrides[wsconfig.ItemAgentTierRouting])
			}
		}
	}
	if err := wsconfig.ValidateSingleSlotPointers(routing, priorForPointers); err != nil {
		return err
	}
	if scope == wsconfig.ScopeProject {
		prior, _ := wsconfig.ParseTierRouting(current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
		for name, bundle := range routing.Bundles {
			old, ok := prior.Bundles[name]
			if !ok || !reflect.DeepEqual(old, bundle) {
				return errors.New("project_bundle")
			}
		}

		if globalErr != nil {
			return globalErr
		}
		globalRouting, err := wsconfig.ParseTierRouting(global.StructuredOverrides[wsconfig.ItemAgentTierRouting])
		if err != nil && len(global.StructuredOverrides[wsconfig.ItemAgentTierRouting]) != 0 {
			return errors.New("project_bundle")
		}
		for name := range routing.Bundles {
			if len(routing.BundleReferences(wsconfig.ScopeProject, name)) != 0 {
				if _, ok := globalRouting.Bundles[name]; !ok {
					return errors.New("project_bundle")
				}
			}
		}
	} else {
		prior, _ := wsconfig.ParseTierRouting(current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
		projectConfig, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeProject)
		if err != nil {
			return err
		}
		project, err := wsconfig.ParseTierRouting(projectConfig.StructuredOverrides[wsconfig.ItemAgentTierRouting])
		if err == nil {
			err = wsconfig.ValidateTierRoutingScope(project, wsconfig.ScopeProject)
		}
		if err != nil {
			return err
		}
		for name := range prior.Bundles {
			if _, ok := routing.Bundles[name]; !ok && !project.ShadowsBundle(name) && len(project.BundleReferences(wsconfig.ScopeProject, name)) != 0 {
				return errors.New("project_bundle")
			}
		}
	}
	return nil
}

func transferCandidate(r TransferRecord, scope wsconfig.Scope) (TransferRecord, bool) {
	if r.Key != wsconfig.ItemAgentTierRouting || r.Scope != wsconfig.ScopeProject || scope != wsconfig.ScopeGlobal {
		return r, false
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(r.Value, &value) != nil {
		return r, false
	}
	if _, ok := value["bare"]; !ok {
		return r, false
	}
	delete(value, "bare")
	r.Value, _ = json.Marshal(value)
	return r, true
}

func (c *Catalog) PreviewTransfer(opts wsconfig.Options, scope wsconfig.Scope, bundle TransferBundle) (TransferPreview, error) {
	cfg, revision, err := wsconfig.ReadStoredConfig(opts, scope)
	if err != nil {
		return TransferPreview{}, err
	}
	global, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		return TransferPreview{}, err
	}
	endpoints, _ := wsconfig.ParseWerkEndpoints(global.Overrides[wsconfig.ItemWerkEndpoints])
	preview := TransferPreview{Rows: []TransferRow{}, Revision: revision, Diagnostics: bundle.Diagnostics}
	if preview.Diagnostics == nil {
		preview.Diagnostics = []TransferDiagnostic{}
	}
	duplicates := duplicateHarnessTransferSources(bundle)
	for _, original := range bundle.Records {
		r, stripped := transferCandidate(original, scope)
		category, disposition := TransferClassification(r.Key)
		row := TransferRow{TransferRecord: r, Category: category, Warnings: []string{}}
		if stripped {
			row.Warnings = append(row.Warnings, "bare_stripped")
		}
		switch {
		case duplicates[TransferRecordID(r)]:
			row.Status = "conflicting_sources"
		case disposition == "excluded":
			row.Status = "excluded"
		case disposition != "portable" || !c.transferRegistered(r.Key):
			row.Status = "unknown_key"
		case !portableJSON(r.Value):
			row.Status = "unsafe_value"
		default:
			m, _, err := c.prepareTransfer(scope, r, cfg)
			if err != nil {
				row.Status = "invalid_value"
				if errors.Is(err, ErrScope) {
					row.Status = "global_only"
				}
				if err == errCompanionTransferUnavailable {
					row.Status = "companion_unavailable"
				}
			} else {
				if r.Key == wsconfig.ItemAgentTierRouting {
					err = checkTransferRouting(opts, scope, r.Value, cfg)
					if err == nil && m.checkObject != nil {
						err = m.checkObject(opts, scope, r.Value, cfg)
					}
				}
				if err != nil {
					row.Status = "project_bundle"
				} else {
					row.Applicable = true
					row.Status = "changed"
					row.Current = transferCurrent(cfg, r, m)
					candidate := r.Value
					if strings.HasPrefix(r.Key, wsconfig.HarnessInstructionsPrefix) {
						candidate, err = wsconfig.MergeHarnessInstructions(strings.TrimPrefix(r.Key, wsconfig.HarnessInstructionsPrefix), row.Current, r.Value)
						if err != nil {
							row.Applicable = false
							row.Status = "invalid_value"
						}
					}
					if err == nil && jsonEqual(row.Current, candidate) {
						row.Status = "unchanged"
					}
					if r.Key == "agents.tier" || r.Key == "agents.model_aliases" {
						var tier wsconfig.AgentTier
						_ = json.Unmarshal(r.Value, &tier)
						if wsconfig.IsLocalWerkProvider(tier.Provider) {
							if _, ok := endpoints[strings.TrimPrefix(tier.Provider, "local/")]; !ok {
								row.Warnings = append(row.Warnings, "missing_provider")
							}
						}
					}
				}
			}
		}
		if row.Status == "excluded" || row.Status == "unknown_key" || row.Status == "unsafe_value" {
			row.Value = nil
			row.Current = nil
		}
		if !row.Applicable && (r.Key == wsconfig.ItemCompanionWorkBinding || r.Key == wsconfig.ItemCompanionWorkTier) {
			row.Value, row.Current = nil, nil
		}
		// Destination values get the same redaction policy as imported values.
		if row.Current != nil && !portableJSON(row.Current) {
			row.Current = nil
		}
		preview.Rows = append(preview.Rows, row)
	}
	return preview, nil
}

func jsonEqual(a, b json.RawMessage) bool {
	var av, bv any
	return json.Unmarshal(a, &av) == nil && json.Unmarshal(b, &bv) == nil && reflect.DeepEqual(av, bv)
}

func (c *Catalog) selectedTransfer(bundle TransferBundle, selection []string) ([]TransferRecord, error) {
	duplicates := duplicateHarnessTransferSources(bundle)
	records := map[string]TransferRecord{}
	for _, r := range bundle.Records {
		records[r.ID] = r
	}
	out := []TransferRecord{}
	seen := map[string]bool{}
	target := map[string]TransferRecord{}
	for _, id := range selection {
		if seen[id] {
			return nil, ErrInvalid
		}
		seen[id] = true
		r, ok := records[id]
		if !ok {
			return nil, ErrInvalid
		}
		if duplicates[TransferRecordID(r)] {
			return nil, errors.New("conflicting_sources")
		}
		if strings.HasPrefix(r.Key, wsconfig.HarnessInstructionsPrefix) && r.Scope != wsconfig.ScopeGlobal {
			return nil, ErrScope
		}
		_, disposition := TransferClassification(r.Key)
		if disposition != "portable" {
			continue
		} // never confer authority
		identity := r
		identity.Scope = ""
		destination := TransferRecordID(identity)
		if prior, ok := target[destination]; ok {
			if !jsonEqual(prior.Value, r.Value) {
				return nil, errors.New("conflicting_sources")
			}
			continue
		}
		target[destination] = r
		out = append(out, r)
	}
	return out, nil
}

func (c *Catalog) ExportTransfer(opts wsconfig.Options, selection []string) ([]byte, error) {
	bundle, err := c.StoredTransfer(opts)
	if err != nil {
		return nil, err
	}
	records := []TransferRecord{}
	// Both source scopes intentionally remain distinct on export, even if
	// users choose differing values for the same destination key.
	records = nil
	selected := map[string]bool{}
	for _, id := range selection {
		selected[id] = true
	}
	for _, r := range bundle.Records {
		if selected[r.ID] {
			records = append(records, r)
			delete(selected, r.ID)
		}
	}
	if len(selected) != 0 {
		return nil, ErrInvalid
	}
	bundle.Records = records
	return EncodeTransferBundle(bundle)
}

func (c *Catalog) ApplyTransfer(opts wsconfig.Options, scope wsconfig.Scope, bundle TransferBundle, selection []string, revision string) (string, error) {
	selected, err := c.selectedTransfer(bundle, selection)
	if err != nil {
		return "", err
	}
	if len(selected) == 0 {
		return "", ErrInvalid
	}
	if err := checkCompanionTransferSelection(selected); err != nil {
		return "", err
	}
	return wsconfig.UpdateStoredConfigIf(opts, scope, revision, func(current *wsconfig.Config) error {
		priorRouting := current.StructuredOverrides[wsconfig.ItemAgentTierRouting]
		routingChanged := false
		var replacementBadges json.RawMessage
		var replacementTierBadges json.RawMessage
		prepared := make([]Mutation, 0, len(selected))
		destinations := map[string]json.RawMessage{}
		records := make([]TransferRecord, 0, len(selected))
		for _, original := range selected {
			r, _ := transferCandidate(original, scope)
			m, _, err := c.prepareTransfer(scope, r, *current)
			if err != nil {
				return err
			}
			if r.Key == wsconfig.ItemAgentTierRouting {
				if err := checkTransferRouting(opts, scope, r.Value, *current); err != nil {
					return err
				}
				if m.checkObject != nil {
					if err := m.checkObject(opts, scope, r.Value, *current); err != nil {
						return err
					}
				}
			}
			destination := m.StoredKey
			if r.Key == "agents.tier" || r.Key == "agents.model_aliases" {
				destination += ":" + r.Selectors["tier"] + ":" + r.Selectors["harness"]
			}
			if prior, ok := destinations[destination]; ok && !jsonEqual(prior, r.Value) {
				return errors.New("conflicting_sources")
			}
			destinations[destination] = r.Value
			prepared = append(prepared, m)
			records = append(records, r)
		}
		scalarKeys := []string{}
		for i, m := range prepared {
			r := records[i]
			switch r.Key {
			case wsconfig.ItemCompanionWorkBinding:
				choice, err := companionTransferChoice(scope, r)
				if err != nil {
					return err
				}
				if err := wsconfig.SetCompanionWorkChoice(current, choice); err != nil {
					return err
				}
			case "agents.tier":
				if current.Agents.Tiers == nil {
					current.Agents.Tiers = map[string]wsconfig.AgentTier{}
				}
				var value wsconfig.AgentTier
				_ = json.Unmarshal(r.Value, &value)
				current.Agents.Tiers[r.Selectors["tier"]] = value
			case "agents.model_aliases":
				if current.Agents.ModelAliases == nil {
					current.Agents.ModelAliases = map[string]map[string]wsconfig.AgentTier{}
				}
				tier, harness := r.Selectors["tier"], r.Selectors["harness"]
				if current.Agents.ModelAliases[tier] == nil {
					current.Agents.ModelAliases[tier] = map[string]wsconfig.AgentTier{}
				}
				var value wsconfig.AgentTier
				_ = json.Unmarshal(r.Value, &value)
				current.Agents.ModelAliases[tier][harness] = value
			default:
				if m.IsStructured {
					if current.StructuredOverrides == nil {
						current.StructuredOverrides = map[string]json.RawMessage{}
					}
					if m.StoredKey == wsconfig.ItemAgentTierRoutingBadges {
						replacementBadges = r.Value
					} else if m.StoredKey == wsconfig.ItemAgentTierRoutingTierBadges {
						replacementTierBadges = r.Value
					} else {
						if strings.HasPrefix(m.StoredKey, wsconfig.HarnessInstructionsPrefix) {
							merged, err := wsconfig.MergeHarnessInstructions(strings.TrimPrefix(m.StoredKey, wsconfig.HarnessInstructionsPrefix), current.StructuredOverrides[m.StoredKey], r.Value)
							if err != nil {
								return err
							}
							if merged == nil {
								delete(current.StructuredOverrides, m.StoredKey)
							} else {
								current.StructuredOverrides[m.StoredKey] = merged
							}
						} else {
							current.StructuredOverrides[m.StoredKey] = r.Value
						}
						routingChanged = routingChanged || m.StoredKey == wsconfig.ItemAgentTierRouting
					}
				} else {
					scalarKeys = append(scalarKeys, m.StoredKey)
					wsconfig.SetStoredOverride(current, m.StoredKey, m.Scalar)
					if m.StoredKey == wsconfig.ItemCompanionWorkTier {
						delete(current.StructuredOverrides, wsconfig.ItemCompanionWorkBinding)
					}
				}
			}
		}
		if scope == wsconfig.ScopeGlobal && routingChanged {
			wsconfig.SyncTierRoutingBadges(current.StructuredOverrides, priorRouting, nil)
		}
		if replacementBadges != nil {
			badges, err := wsconfig.ValidateTierRoutingBadgesForRouting(replacementBadges, current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
			if err != nil {
				return InvalidValue{Reason: err}
			}
			if len(badges) == 0 {
				delete(current.StructuredOverrides, wsconfig.ItemAgentTierRoutingBadges)
			} else {
				current.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges] = replacementBadges
			}
		}
		if replacementTierBadges != nil {
			if err := wsconfig.StoreTierRoutingTierBadges(current.StructuredOverrides, replacementTierBadges); err != nil {
				return InvalidValue{Reason: err}
			}
		}
		// Mirrored compatibility aliases cannot silently choose a conflicting
		// checked source. The resulting batch must satisfy every selected scalar.
		for i, m := range prepared {
			if m.IsStructured || records[i].Key == "agents.tier" || records[i].Key == "agents.model_aliases" {
				continue
			}
			if current.Overrides[m.StoredKey] != m.Scalar {
				return errors.New("conflicting_sources")
			}
		}
		return wsconfig.CheckStoredOverrides(*current, scalarKeys)
	})
}

// TransferSourceRows exposes the raw export selection without target
// transformations such as stripping Project bare routes for Global import.
func (c *Catalog) TransferSourceRows(bundle TransferBundle) TransferPreview {
	preview := TransferPreview{Rows: []TransferRow{}, Diagnostics: bundle.Diagnostics}
	for _, r := range bundle.Records {
		category, _ := TransferClassification(r.Key)
		var err error
		if r.Key == wsconfig.ItemCompanionWorkBinding {
			// Source projection never needs destination provider admission or
			// capability discovery, even when the source provider was removed.
			_, err = companionTransferChoice(r.Scope, r)
		} else {
			_, _, err = c.prepareTransfer(r.Scope, r, wsconfig.Config{})
		}
		row := TransferRow{TransferRecord: r, Category: category, Applicable: err == nil, Status: "stored", Warnings: []string{}}
		if err != nil {
			row.Status = "invalid_value"
			if r.Key == wsconfig.ItemCompanionWorkBinding || r.Key == wsconfig.ItemCompanionWorkTier {
				row.Value = nil
			}
		}
		preview.Rows = append(preview.Rows, row)
	}
	return preview
}

func (c *Catalog) transferRegistered(key string) bool {
	if key == "agents.tier" || key == "agents.model_aliases" {
		return true
	}
	_, ok := c.rule(key)
	return ok && !strings.HasSuffix(key, ".*")
}

// A source identity carries one value in the interchange format. Detect
// ambiguous in-memory bundles too, rather than silently taking their last row.
// Field merging is between an explicit source and the existing destination.
func duplicateHarnessTransferSources(bundle TransferBundle) map[string]bool {
	seen, duplicates := map[string]bool{}, map[string]bool{}
	for _, r := range bundle.Records {
		if !strings.HasPrefix(r.Key, wsconfig.HarnessInstructionsPrefix) {
			continue
		}
		id := TransferRecordID(r)
		if seen[id] {
			duplicates[id] = true
		}
		seen[id] = true
	}
	return duplicates
}
