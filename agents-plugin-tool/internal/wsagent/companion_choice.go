package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var ErrCompanionChoiceStale = &requestError{status: http.StatusConflict, msg: "companion choice requires the current Brain"}

// CompanionWorkChoiceSource serializes a choice with Brain ensure before the
// runner enters its conversation loop. Implementations must not call back into
// the choice routes from apply. save runs only after admission and record commit.
type CompanionWorkChoiceSource interface {
	WithCompanionWorkChoice(id string, apply func(save func(string, *wsconfig.CompanionModelChoice) error) (State, error)) (State, error)
}

// companionChoiceAct leaves isolated runners and ordinary conversations on
// their existing path. The optional runtime owns the active Brain identity.
func (r *Runner) companionChoiceAct(id string, changing bool, fn func(*conv, func(string, *wsconfig.CompanionModelChoice) error) error) (State, error) {
	apply := func(save func(string, *wsconfig.CompanionModelChoice) error) (State, error) {
		return r.act(id, func(c *conv) error { return fn(c, save) })
	}
	if changing {
		if rec, ok := r.memoryRecordOf(id); ok && rec.CompanionRole == companionRoleWork {
			if source, ok := r.companionPromptSource().(CompanionWorkChoiceSource); ok {
				return source.WithCompanionWorkChoice(id, apply)
			}
		}
	}
	return apply(nil)
}

// ValidateCompanionModelChoice is safe within a config transaction: cached
// capability reads and lead admission only, with no model discovery or config
// writes. Backend availability may cold-check its executable.
func (r *Runner) ValidateCompanionModelChoice(choice wsconfig.CompanionModelChoice) error {
	if choice.Model == "" {
		return badRequest("choose a model or the auto preset")
	}
	if err := wsconfig.ValidateCompanionModelChoice(choice); err != nil {
		return badRequest("%v", err)
	}
	return r.validateCompanionChoice(choice, true)
}

func (r *Runner) validateCompanionChoice(choice wsconfig.CompanionModelChoice, requireEffort bool) error {
	if why := r.companionHarnessGap(choice.Harness); why != "" {
		return badRequest("%s", why)
	}
	backend := r.opts.Backends[choice.Harness].Backend
	if admitter, ok := backend.(leadProviderAdmitter); ok {
		if err := admitter.admitLeadProvider(choice.Provider, choice.Model); err != nil {
			return badRequest("%v", err)
		}
	} else if choice.Provider != "" {
		return badRequest("this harness does not take a provider selection")
	}
	known, supported := r.companionEffortSupported(choice)
	if choice.Effort != "" {
		if !known && requireEffort {
			return badRequest("supported efforts unavailable; refresh this harness's model choices")
		}
		if known && !supported {
			return badRequest("effort %q is not supported for %s/%s", choice.Effort, choice.Harness, choice.Model)
		}
	}
	return nil
}

func (r *Runner) companionEffortSupported(choice wsconfig.CompanionModelChoice) (bool, bool) {
	models, efforts, known := r.companionCachedChoices(choice.Harness)
	for _, model := range models {
		providerMatch := model.Provider == choice.Provider || (choice.Harness == BackendWerk && choice.Provider == "" && model.Provider == "openrouter")
		if model.ID != choice.Model || !providerMatch {
			continue
		}
		if model.Thinking != nil && !*model.Thinking {
			efforts, known = nil, true
		} else if model.Efforts != nil {
			efforts, known = model.Efforts, true
		}
		break
	}
	return known, choice.Effort == "" || slices.Contains(efforts, choice.Effort)
}

func (r *Runner) companionCachedChoices(harness string) ([]ModelChoice, []string, bool) {
	backend := r.opts.Backends[harness].Backend
	if src, ok := backend.(sessionChoiceLister); ok {
		if models, efforts := src.sessionChoices(); len(models) != 0 || efforts != nil {
			return models, efforts, true
		}
	}
	if support := r.companionChoices.Load(); support != nil {
		support.choicesMu.Lock()
		entry, ok := support.cache[harness]
		valid := ok && entry.slotContext == support.choiceContext(harness, backend) &&
			entry.revision == support.choiceRev[harness] && entry.binaryGeneration == binaryGeneration.Load()
		support.choicesMu.Unlock()
		if !valid {
			var revision uint64
			if source, ok := backend.(interface{ choiceRevision() uint64 }); ok {
				revision = source.choiceRevision()
			}
			support.pickerMu.Lock()
			entry, ok = support.pickerCache[harness]
			valid = ok && entry.revision == revision && entry.binaryGeneration == binaryGeneration.Load()
			support.pickerMu.Unlock()
		}
		if valid {
			models := entry.models
			if refresh, ok := backend.(interface {
				refreshModelEfforts([]ModelChoice) []ModelChoice
			}); ok {
				models = refresh.refreshModelEfforts(models)
			}
			return models, entry.efforts, true
		}
	}
	// Claude's vocabulary is static and performs no I/O.
	if b, ok := backend.(ClaudeBackend); ok {
		models, efforts, _ := b.Choices(context.Background())
		return models, efforts, true
	}
	return nil, nil, false
}

// prepareCompanionSettings validates before a mixed request changes independent
// session fields. Ordinary sessions retain their existing settings semantics.
func (c *conv) prepareCompanionSettings(model, effort *string, save func(string, *wsconfig.CompanionModelChoice) error) (func() error, error) {
	if save == nil || (model == nil && effort == nil) {
		if err := c.checkModelSetting(model); err != nil {
			return nil, err
		}
		return func() error { c.setSettings(model, effort); return nil }, nil
	}
	rec := c.record()
	choice := wsconfig.CompanionModelChoice{Harness: rec.Backend, Provider: rec.Provider, Model: rec.Model, Effort: rec.Effort}
	if model != nil {
		choice.Model = *model
	}
	if effort != nil {
		choice.Effort = *effort
	}
	// Empty model retains the generic return-to-profile-default behavior, but a
	// direct binding always stores the concrete default when one is available.
	if choice.Model == "" {
		rp, err := c.r.resolve(rec.Profile, rec.Root)
		if err != nil {
			return nil, err
		}
		choice.Model = rp.Definition.Model
	}
	if model != nil && choice.Model != rec.Model && effort == nil {
		if _, supported := c.r.companionEffortSupported(choice); !supported {
			choice.Effort = ""
		}
	}
	return c.prepareCompanionChoice(context.Background(), "", choice, save, true)
}

func (c *conv) prepareCompanionChoice(ctx context.Context, preset string, choice wsconfig.CompanionModelChoice, save func(string, *wsconfig.CompanionModelChoice) error, user bool) (func() error, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	rec := c.record()
	if rec.CompanionRole != companionRoleWork || !rec.Lead || c.r.isChildRecord(rec) {
		return nil, badRequest("companion choice requires the active Brain")
	}
	if c.switchBusy(rec) {
		return nil, ErrConversationBusy
	}
	if c.isForeign() || rec.handedOff() {
		return nil, errHandedOff
	}
	if preset == "" {
		if err := c.r.ValidateCompanionModelChoice(choice); err != nil {
			return nil, err
		}
	} else if err := c.r.validateCompanionChoice(choice, false); err != nil {
		return nil, err
	}
	persist := func() error {
		if preset != "" {
			return save(preset, nil)
		}
		return save("", &choice)
	}
	if choice.Harness != rec.Backend {
		spec := HarnessSwitchSpec{Backend: choice.Harness, Model: choice.Model, Effort: choice.Effort, Provider: choice.Provider}
		return func() error { return c.switchHarnessWithCommit(ctx, spec, user, persist) }, nil
	}
	return func() error {
		dirtyModel, dirtyEffort := c.dirtyModel, c.dirtyEffort
		c.wmu.Lock()
		rec := c.record()
		target := rec
		target.Model, target.Effort, target.Provider = choice.Model, choice.Effort, choice.Provider
		target.Tier, target.TierBundle = "", ""
		err := c.writeRecord(target)
		wrote := err == nil
		if err == nil {
			err = persist()
		}
		if err != nil {
			if wrote {
				restoreErr := c.writeRecord(rec)
				c.recordDirty = restoreErr != nil
				err = errors.Join(err, restoreErr)
			}
			c.wmu.Unlock()
			return err
		}
		// Publish only after both durable writes succeed. GET state continues
		// to show the previous accepted selection while save is blocked.
		c.mu.Lock()
		c.rec.Model, c.rec.Effort, c.rec.Provider = target.Model, target.Effort, target.Provider
		c.rec.Tier, c.rec.TierBundle = target.Tier, target.TierBundle
		c.syncStateLocked()
		c.mu.Unlock()
		c.recordDirty = false
		c.wmu.Unlock()
		c.dirtyModel = dirtyModel || rec.Model != choice.Model || rec.Provider != choice.Provider
		c.dirtyEffort = dirtyEffort || rec.Effort != choice.Effort
		if rec.Provider != choice.Provider {
			c.stopProcess("")
		}
		c.applySettings()
		c.changed(false)
		return nil
	}, nil
}

// companionChoiceRequest deliberately distinguishes absent and empty fields.
type companionChoiceRequest struct {
	Preset   *string `json:"preset"`
	Harness  *string `json:"harness"`
	Provider *string `json:"provider"`
	Model    *string `json:"model"`
	Effort   *string `json:"effort"`
}

func (r *Runner) setCompanionChoice(ctx context.Context, id string, req companionChoiceRequest, user bool) (State, error) {
	if r.IsChild(id) {
		return State{}, &requestError{status: http.StatusForbidden, msg: "child session settings are fixed at spawn"}
	}
	preset := ""
	var choice wsconfig.CompanionModelChoice
	if req.Preset != nil {
		if req.Harness != nil || req.Provider != nil || req.Model != nil || req.Effort != nil || *req.Preset == "" {
			return State{}, badRequest("choose either preset or harness/model/effort")
		}
		preset = *req.Preset
		if wsconfig.IsCompanionWorkMarker(preset) || !companionTierValue.MatchString(preset) {
			return State{}, badRequest("invalid companion preset")
		}
	} else {
		if req.Harness == nil || req.Model == nil {
			return State{}, badRequest("harness and model are required")
		}
		choice.Harness, choice.Model = *req.Harness, *req.Model
		if req.Provider != nil {
			choice.Provider = *req.Provider
		}
		if req.Effort != nil {
			choice.Effort = *req.Effort
		}
	}
	return r.companionChoiceAct(id, true, func(c *conv, save func(string, *wsconfig.CompanionModelChoice) error) error {
		if save == nil {
			return badRequest("companion choice requires the active Brain runtime")
		}
		if preset != "" {
			cfg := r.opts.Config
			cfg.RepoRoot, cfg.ProjectRoot = "", ""
			res := r.ResolveCompanionTier(cfg, preset, "medium")
			if !res.Available || res.FallbackReason != "" {
				return badRequest("unavailable companion preset %q", preset)
			}
			choice = wsconfig.CompanionModelChoice{Harness: res.Harness, Model: res.Model, Effort: res.Effort, Provider: res.Provider}
		}
		commit, err := c.prepareCompanionChoice(ctx, preset, choice, save, user)
		if err != nil {
			return err
		}
		return commit()
	})
}

// checkCompanionPermission preflights mixed Brain requests before the choice
// commit. Ordinary requests continue through the existing setters unchanged.
func (c *conv) checkCompanionPermission(body settingsRequest, level PermissionLevel, strategy ApprovalStrategy, ack, common bool) error {
	rec := c.record()
	if common {
		if !c.r.supportsLeadPermission(rec.Backend, level) {
			return badRequest("permission_level %q is not supported on %s", level, rec.Backend)
		}
		if strategy == ApprovalStrategyNativeAuto {
			return badRequest("approval_strategy native_auto applies to top-level lead sessions only")
		}
		current, _, err := c.r.leadPermission(rec, c.dir)
		if err != nil {
			return err
		}
		return authorizePermission(current, level, true, ack)
	}
	if body.PermissionMode == nil {
		return nil
	}
	mode := *body.PermissionMode
	if admitter, ok := c.r.opts.Backends[rec.Backend].Backend.(nativeModeAdmitter); ok {
		if err := admitter.admitNativeMode(rec, mode, true); err != nil {
			return err
		}
	}
	if c.r.supportsLeadPermission(rec.Backend, PermissionReadOnly) {
		current, source, err := c.r.leadPermission(rec, c.dir)
		if err != nil {
			return err
		}
		next := c.r.permissionPolicy(rec.Backend).legacyLevel(mode)
		if next == "" {
			return badRequest("native permission mode has no common intent mapping")
		}
		if source == "explicit" && next != current {
			return authorizePermission(current, next, true, false)
		}
	}
	return nil
}

// decodeCompanionChoice requires exact, unique string fields. This endpoint
// cannot accept ambiguous JSON that different clients interpret differently.
func decodeCompanionChoice(w http.ResponseWriter, req *http.Request, out *companionChoiceRequest) bool {
	var raw json.RawMessage
	if !decode(w, req, &raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		http.Error(w, "request requires a JSON object", http.StatusBadRequest)
		return false
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			http.Error(w, "duplicate or invalid choice field", http.StatusBadRequest)
			return false
		}
		seen[key] = true
		var value any
		if err := dec.Decode(&value); err != nil {
			http.Error(w, "invalid choice field", http.StatusBadRequest)
			return false
		}
		str, ok := value.(string)
		if !ok {
			http.Error(w, "choice fields must be strings", http.StatusBadRequest)
			return false
		}
		switch key {
		case "preset":
			out.Preset = &str
		case "harness":
			out.Harness = &str
		case "provider":
			out.Provider = &str
		case "model":
			out.Model = &str
		case "effort":
			out.Effort = &str
		default:
			http.Error(w, "unknown choice field: "+key, http.StatusBadRequest)
			return false
		}
	}
	return true
}
